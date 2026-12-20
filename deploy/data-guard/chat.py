"""Read the text-bearing subset of each chat API. Unknown wire formats stop here."""
import base64
import binascii
import json
import re
from urllib.parse import urlsplit


# Tool declarations and approved result histories contain many short fields.
# The detector checks each field and still bounds the combined token budget.
MAX_CHAT_TEXTS = 1024

# These exact public identifiers can resemble a person's name to the detector.
PUBLIC_ANTHROPIC_MODELS = ("claude-sonnet-4-6", "claude-sonnet-5-5")


def reject():
    raise ValueError("unsupported chat payload")


DATA_URL = re.compile(r"data:[^\s,]{0,128};base64,", re.I)
ENCODED_RUN = re.compile(r"[A-Za-z0-9+/_=-]{96,}")


def scrambled(segment):
    # Encoded bytes switch between upper case, lower case and digits about
    # every second character. Words, identifiers and hex hashes do not.
    if len(segment) < 16 or segment.lower() == segment or segment.upper() == segment:
        return False
    kinds = [2 if c.isdigit() else 1 if c.isupper() else 0 for c in segment]
    switches = sum(a != b for a, b in zip(kinds, kinds[1:]))
    return switches >= 0.4 * (len(segment) - 1)


def path_like(run):
    # A file or URL path: segments split by "/" that read as names.
    if "/" not in run or "+" in run or "=" in run:
        return False
    segments = run.strip("/").split("/")
    # Separators must not turn an encoded run into a series of apparently
    # harmless short names. Keep the ordinary path exception narrow.
    if any(not segment for segment in segments) or sum(len(segment) < 4 for segment in segments) > 8:
        return False
    return (not scrambled("".join(segments))
            and all(len(segment) <= 64 and not scrambled(segment) for segment in segments))


def encoded(value):
    """Media and encoded payloads cannot be inspected, so they never leave."""
    return bool(DATA_URL.search(value)) or any(not path_like(m.group()) for m in ENCODED_RUN.finditer(value))


def unique(pairs):
    obj = {}
    for key, value in pairs:
        if key in obj:
            reject()
        obj[key] = value
    return obj


def fields(obj, allowed):
    if not isinstance(obj, dict) or not obj.keys() <= allowed:
        reject()


def array(value):
    if not isinstance(value, list):
        reject()
    return value


class JSONNumber(str):
    """Keep the original token for inspection without treating it as a wire string."""


class TextField(str):
    """Decoded text in a field where redaction preserves the provider protocol."""

    decoded = None
    # The tool whose call arguments or result hold this text, if any.
    call = None


class ToolNumber(JSONNumber):
    """A number in a tool call's arguments or result, with its tool and key."""

    call = None
    key = None


class ToolKey(str):
    """An object key in a tool call's arguments or result, with its tool."""

    call = None


class CallReference(str):
    """A provider history ID whose call and result can be renamed together."""


class ToolField(str):
    """A protocol field in an optional tool definition, which cannot be rewritten."""

    def __new__(cls, value, tool):
        text = super().__new__(cls, value)
        text.tool = tool
        return text


class FixedText(str):
    """A model's own reasoning, sent back to the provider that wrote it.

    The detector inspects it, but no rewrite may change it: the provider's
    signature covers the text, and a changed text is refused. A finding in
    it stops delivery.
    """


class ProviderToken(str):
    """An opaque token the provider issued with its reasoning: an Anthropic
    thinking signature, redacted thinking, or OpenAI encrypted reasoning.

    It goes back unchanged. The detector does not read it, because it is
    ciphertext only the provider can read. It must read as encoded bytes and
    decode to bytes that are not UTF-8 text, and the pattern checks still run
    on it (redaction.inspect). Text that was compressed or re-encoded before
    base64 cannot be told apart from ciphertext.
    """


# A provider token is base64 or base64url, and never longer than the guard's
# chat document limit.
PROVIDER_TOKEN = re.compile(r"[A-Za-z0-9+/=_-]{1,65536}")
# The least a token decodes to. Real ones are hundreds of bytes or more.
MIN_TOKEN_BYTES = 32


def ciphertext(value):
    """Whether value decodes as base64 or base64url to bytes that are not text."""
    try:
        raw = base64.b64decode(value.replace("-", "+").replace("_", "/") + "=" * (-len(value) % 4), validate=True)
    except (binascii.Error, ValueError):
        return False
    if len(raw) < MIN_TOKEN_BYTES:
        return False
    try:
        raw.decode("utf-8")
    except UnicodeDecodeError:
        return True
    return False


def fixed_text(parent, key):
    if type(parent.get(key)) is not str:
        reject()
    parent[key] = FixedText(parent[key])


def provider_token(parent, key, fragments):
    value = parent.get(key)
    # Ciphertext switches between letter cases and digits as encoded bytes
    # do; words written in the base64 alphabet do not.
    if type(value) is not str or not PROVIDER_TOKEN.fullmatch(value) or not ciphertext(value) or not scrambled(value):
        reject()
    parent[key] = ProviderToken(value)
    fragments.tokens.append(parent[key])


class TextFragments(list):
    def __init__(self):
        super().__init__()
        self.groups = []
        # Each call reference seen so far, with the tool it called.
        self.calls = {}
        # Each provider token, which only the pattern checks read.
        self.tokens = []

    def complete(self, start):
        if len(self) > start + 1:
            self.groups.append(tuple(self[start:]))


def read_json(value):
    return json.loads(value, object_pairs_hook=unique, parse_int=JSONNumber, parse_float=JSONNumber, parse_constant=lambda _: reject())


def required_strings(obj, *names):
    if any(type(obj.get(name)) is not str or not obj[name] for name in names):
        reject()


def function_arguments(obj):
    required_strings(obj, "name", "arguments")
    decoded = read_json(obj["arguments"])
    if decoded is not None and not isinstance(decoded, dict):
        reject()
    mark_text(obj, "arguments", call=obj["name"])


def mark_text(parent, key, fragments=None, call=None):
    text = TextField(parent[key])
    text.call = call
    parent[key] = text
    if fragments is not None:
        fragments.append(text)


def mark_reference(parent, key):
    required_strings(parent, key)
    parent[key] = CallReference(parent[key])


def tool_key(name, call):
    if call is None:
        return name
    key = ToolKey(name)
    key.call = call
    return key


def mark_data(value, call=None, key=None):
    if type(value) is str:
        text = TextField(value)
        text.call = call
        return text
    if call is not None and type(value) is JSONNumber:
        number = ToolNumber(value)
        number.call, number.key = call, key
        return number
    if isinstance(value, dict):
        return {tool_key(name, call): mark_data(item, call, name) for name, item in value.items()}
    if isinstance(value, list):
        return [mark_data(item, call, key) for item in value]
    return value


def cache_policy(obj):
    if "cache_control" in obj and obj["cache_control"] not in (
        {"type": "ephemeral"}, {"type": "ephemeral", "ttl": "5m"}, {"type": "ephemeral", "ttl": "1h"}
    ):
        reject()


def blocks(parent, key, fragments, call=None):
    value = parent.get(key)
    if type(value) is str:
        mark_text(parent, key, fragments, call)
        return
    start = len(fragments)
    for part in array(value):
        text_block(part, fragments, call)
    fragments.complete(start)


def text_block(part, fragments, call=None):
    fields(part, {"type", "text", "cache_control"})
    if part.get("type") not in ("text", "input_text", "output_text") or type(part.get("text")) is not str:
        reject()
    mark_text(part, "text", fragments, call)
    cache_policy(part)


def messages(value, fragments, *, chat=False, responses=False):
    for msg in array(value):
        if responses and isinstance(msg, dict):
            if msg.get("type") == "function_call":
                fields(msg, {"type", "call_id", "name", "arguments"})
                mark_reference(msg, "call_id")
                function_arguments(msg)
                fragments.calls[msg["call_id"]] = msg["name"]
                continue
            if msg.get("type") == "function_call_output":
                fields(msg, {"type", "call_id", "output"})
                mark_reference(msg, "call_id")
                if type(msg.get("output")) is not str:
                    reject()
                mark_text(msg, "output", fragments, fragments.calls.get(msg["call_id"]))
                continue
            if msg.get("type") == "reasoning":
                # A reasoning item the API produced, replayed as the Humagen
                # SDK replays it: its summary and its encrypted content.
                fields(msg, {"type", "summary", "encrypted_content"})
                provider_token(msg, "encrypted_content", fragments)
                for part in array(msg.get("summary")):
                    fields(part, {"type", "text"})
                    if part.get("type") != "summary_text":
                        reject()
                    fixed_text(part, "text")
                continue
        allowed = {"role", "type", "content", "tool_call_id", "name"}
        fields(msg, allowed | {"tool_calls"} if chat else allowed)
        if msg.get("role") not in ("system", "developer", "user", "assistant", "tool") or msg.get("type", "message") != "message":
            reject()
        result_of = None
        if chat and msg["role"] == "tool" and "tool_call_id" in msg:
            mark_reference(msg, "tool_call_id")
            result_of = fragments.calls.get(msg["tool_call_id"])
        if chat and "tool_calls" in msg:
            if msg["role"] != "assistant" or not array(msg["tool_calls"]):
                reject()
            for call in msg["tool_calls"]:
                fields(call, {"id", "type", "function"})
                mark_reference(call, "id")
                if call.get("type") != "function":
                    reject()
                fn = call.get("function")
                fields(fn, {"name", "arguments"})
                function_arguments(fn)
                fragments.calls[call["id"]] = fn["name"]
            if msg.get("content") is None:
                continue
        if chat or responses:
            blocks(msg, "content", fragments, result_of)
        else:
            anthropic_content(msg, fragments)


def anthropic_content(msg, fragments):
    value, role = msg.get("content"), msg["role"]
    if type(value) is str:
        mark_text(msg, "content", fragments)
        return
    start = len(fragments)
    for part in array(value):
        if isinstance(part, dict) and role == "assistant" and part.get("type") == "tool_use":
            fields(part, {"type", "id", "name", "input", "cache_control"})
            mark_reference(part, "id")
            required_strings(part, "name")
            if not isinstance(part.get("input"), dict):
                reject()
            part["input"] = mark_data(part["input"], part["name"])
            fragments.calls[part["id"]] = part["name"]
            cache_policy(part)
        elif isinstance(part, dict) and role == "user" and part.get("type") == "tool_result":
            fields(part, {"type", "tool_use_id", "content", "is_error", "cache_control"})
            mark_reference(part, "tool_use_id")
            if "is_error" in part and not isinstance(part["is_error"], bool):
                reject()
            blocks(part, "content", fragments, fragments.calls.get(part["tool_use_id"]))
            cache_policy(part)
        elif isinstance(part, dict) and role == "assistant" and part.get("type") == "thinking":
            # The model's thinking, which the API requires back unchanged on
            # the turn after a tool call.
            fields(part, {"type", "thinking", "signature"})
            fixed_text(part, "thinking")
            provider_token(part, "signature", fragments)
        elif isinstance(part, dict) and role == "assistant" and part.get("type") == "redacted_thinking":
            fields(part, {"type", "data"})
            provider_token(part, "data", fragments)
        else:
            text_block(part, fragments)
    fragments.complete(start)


def google_content(msg, fragments, *, tools=True):
    fields(msg, {"role", "parts"})
    start = len(fragments)
    for part in array(msg.get("parts")):
        if tools and msg.get("role") == "model" and isinstance(part, dict) and "functionCall" in part:
            fields(part, {"functionCall"})
            call = part["functionCall"]
            fields(call, {"name", "args"})
            required_strings(call, "name")
            if "args" in call and not isinstance(call["args"], dict):
                reject()
            if "args" in call:
                call["args"] = mark_data(call["args"], call["name"])
        elif tools and msg.get("role") == "user" and isinstance(part, dict) and "functionResponse" in part:
            fields(part, {"functionResponse"})
            result = part["functionResponse"]
            fields(result, {"name", "response"})
            required_strings(result, "name")
            response = result.get("response")
            if not isinstance(response, dict):
                reject()
            for key in ("result", "error"):
                if type(response.get(key)) is str:
                    mark_text(response, key, fragments, result["name"])
            for key in response.keys() - {"result", "error"}:
                response[key] = mark_data(response[key], result["name"], key)
        else:
            fields(part, {"text"})
            if type(part.get("text")) is not str:
                reject()
            mark_text(part, "text", fragments)
    fragments.complete(start)


def function_schema(fn, schema_field, *, anthropic=False):
    allowed = {"name", "description", schema_field, "strict", "type", "cache_control"}
    if anthropic:
        allowed.add("eager_input_streaming")
    fields(fn, allowed)
    if not isinstance(fn.get("name"), str) or not isinstance(fn.get(schema_field), dict):
        reject()
    if "eager_input_streaming" in fn and not isinstance(fn["eager_input_streaming"], bool):
        reject()
    if type(fn.get("description")) is str:
        mark_text(fn, "description")
    mark_annotations(fn[schema_field])
    cache_policy(fn)


def mark_annotations(value):
    if isinstance(value, dict):
        for key, item in value.items():
            if key in ("description", "title") and type(item) is str:
                mark_text(value, key)
            else:
                mark_annotations(item)
    elif isinstance(value, list):
        for item in value:
            mark_annotations(item)


def adaptive_thinking(root):
    if "thinking" in root:
        config = root["thinking"]
        fields(config, {"type", "display"})
        if config.get("type") != "adaptive" or config.get("display", "summarized") != "summarized":
            reject()
    if "output_config" in root:
        config = root["output_config"]
        fields(config, {"effort"})
        if config.get("effort") not in ("low", "medium", "high", "xhigh", "max"):
            reject()


def chat_document(destination, document, *, track_tools=False):
    if not isinstance(document, str):
        reject()
    root = read_json(document)
    fragments = TextFragments()
    path = urlsplit(destination).path
    common = {"model", "stream", "temperature", "top_p", "max_tokens"}
    if path.endswith(("/chat/completions", "/responses", "/messages")):
        chat = path.endswith("/chat/completions")
        responses = path.endswith("/responses")
        extra = {"messages", "stream_options", "tools", "max_completion_tokens", "parallel_tool_calls"} if chat else (
            {"input", "instructions", "include", "tools", "max_output_tokens", "store", "parallel_tool_calls"} if responses else
            {"messages", "system", "tools", "top_k", "thinking", "output_config"})
        fields(root, common | extra)
        if not chat and not responses:
            adaptive_thinking(root)
        if "include" in root and root["include"] != ["reasoning.encrypted_content"]:
            reject()
        if responses and isinstance(root.get("input"), str):
            mark_text(root, "input", fragments)
        else:
            messages(root.get("input" if responses else "messages"), fragments, chat=chat, responses=responses)
        if "instructions" in root:
            if not isinstance(root["instructions"], str):
                reject()
            mark_text(root, "instructions", fragments)
        if "system" in root:
            blocks(root, "system", fragments)
        for tool in array(root.get("tools", [])):
            if chat:
                fields(tool, {"type", "function"})
                if tool.get("type") != "function":
                    reject()
                function_schema(tool.get("function"), "parameters")
            elif responses:
                if tool.get("type") != "function":
                    reject()
                function_schema(tool, "parameters")
            else:
                if "type" in tool:
                    reject()
                function_schema(tool, "input_schema", anthropic=True)
        if responses and root.get("store") is not False:
            reject()
    elif path.endswith(":streamGenerateContent"):
        fields(root, {"contents", "systemInstruction", "generationConfig", "tools"})
        for msg in array(root.get("contents")):
            google_content(msg, fragments)
        if "systemInstruction" in root:
            google_content(root["systemInstruction"], fragments, tools=False)
        fields(root.get("generationConfig", {}), {"temperature", "topP", "topK", "maxOutputTokens"})
        for tool in array(root.get("tools", [])):
            fields(tool, {"functionDeclarations"})
            for fn in array(tool.get("functionDeclarations")):
                function_schema(fn, "parameters")
    else:
        reject()

    # Include dynamic property names, descriptions, numeric arguments, and
    # decoded string values. Never inspect a truncated prefix.
    texts = []
    tool_rows = {id(tool): i for i, tool in enumerate(root.get("tools", []))} if track_tools else {}

    def collect(value, depth, tool=None):
        if depth > 24:
            reject()
        if isinstance(value, dict):
            tool = tool_rows.get(id(value), tool)
            for key, item in value.items():
                # The Anthropic model field selects a public model.
                # Apply the match only to this field, preserving content checks.
                if depth == 0 and path.endswith("/messages") and key == "model" and item in PUBLIC_ANTHROPIC_MODELS:
                    continue
                # Anthropic's validated output control is an effort enum.
                # The detector can mistake the fixed key for a person's name.
                if depth == 0 and path.endswith("/messages") and key == "output_config":
                    continue
                # Fixed wire roles carry no caller data. The detector flags
                # the isolated role label "user" as a secret.
                if key == "role" and isinstance(item, str) and item in ("user", "assistant", "system", "developer", "tool", "model"):
                    continue
                collect(key, depth + 1, tool)
                collect(item, depth + 1, tool)
        elif isinstance(value, list):
            for item in value:
                collect(item, depth + 1, tool)
        elif isinstance(value, str):
            if isinstance(value, ProviderToken):
                return
            if encoded(value):
                reject()
            texts.append(ToolField(value, tool) if tool is not None and not isinstance(value, TextField) else value)
            # Tool results can contain a second JSON document as text. Text
            # that only starts like one stays text and is inspected as text.
            if value.lstrip().startswith(("{", "[")):
                try:
                    decoded = read_json(value)
                except ValueError:
                    return
                if isinstance(value, TextField):
                    value.decoded = mark_data(decoded, value.call)
                    decoded = value.decoded
                collect(decoded, depth + 1, tool)
        elif type(value) in (int, float):
            texts.append(ToolField(value, tool) if tool is not None else str(value))
        if len(texts) > MAX_CHAT_TEXTS:
            reject()
    collect(root, 0)
    if len(texts) + (2 if len(fragments) > 1 else 0) > MAX_CHAT_TEXTS:
        reject()
    return root, texts, fragments


def chat_texts(destination, document):
    _, texts, fragments = chat_document(destination, document)
    if len(fragments) > 1:
        texts.extend(("".join(fragments), " ".join(fragments)))
    return texts
