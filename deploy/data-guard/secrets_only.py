"""Decide a chat request for a project whose policy inspects secrets only.

Such a project's requests skip the privacy model and redaction: a GitHub
review of public code is mostly public identifiers that the model mislabels,
and inspecting it can take longer than the request may wait. Only the secret
patterns run (credential formats and private key headers), and the project's
tenant names and terms still apply. A match refuses the whole request,
because nothing is rewritten in this mode.

The patterns run over the raw request, over every string in it, decoded,
including JSON documents held in a string (tool arguments and results),
across adjacent decoded fields and repeated value fields, and
over what each long base64 run decodes to, so a base64 private key in a
Kubernetes Secret is found. A JSON escape such as \\n can put a letter right
before a key in the raw text, where the pattern's word boundary would not
match. Anything this cannot read completely is refused: invalid JSON, nesting
deeper than MAX_DEPTH, duplicate object keys, and media.
"""
import base64
import binascii
import json
import re
from collections import Counter, defaultdict

from chat import DATA_URL, PROVIDER_TOKEN, ciphertext, scrambled, unique
from detector import MAX_BYTES, PATTERNS

# Deeper JSON than this is refused.
MAX_DEPTH = 32
# A provider's own reasoning token, which goes back unread (chat.ProviderToken).
TOKEN_FIELDS = {("thinking", "signature"), ("redacted_thinking", "data"), ("reasoning", "encrypted_content")}
# A run long enough to hide a key once base64 decoded.
BASE64_RUN = re.compile(r"[A-Za-z0-9+/]{40,}={0,2}|[A-Za-z0-9_-]{40,}={0,2}")
# How many times base64 is decoded inside base64: a Kubernetes Secret's
# .dockerconfigjson holds base64 JSON whose "auth" is base64 again.
BASE64_DEPTH = 3
# Provider content blocks that carry media, which cannot be read for secrets.
MEDIA_TYPES = {"image", "document", "input_image", "input_file", "input_audio", "image_url", "file"}
MEDIA_KEYS = {"inline_data", "inlineData", "file_data", "fileData"}
# The first bytes of media formats, found by decoding a base64 run.
MEDIA_MAGIC = (b"\x89PNG\r\n\x1a\n", b"\xff\xd8\xff", b"GIF87a", b"GIF89a", b"%PDF-")


def reject():
    raise ValueError("unsupported chat payload")


class Token(str):
    """A provider token: checked for secret patterns, never decoded as text."""


class FieldValue(str):
    """A decoded value with its field name, separate from object keys."""

    def __new__(cls, value, field):
        result = super().__new__(cls, value)
        result.field = field
        return result


def loads(text):
    # Numbers stay as their text, so a name or term written as one is checked.
    return json.loads(text, object_pairs_hook=unique, parse_int=str, parse_float=str)


def load(text):
    try:
        return loads(text)
    except RecursionError:
        reject()


def strings(value, depth=0, nested=False, field=None):
    """Every string in a JSON value: object keys, values, and the strings of
    a JSON document held in a string. Fails closed on depth and duplicates,
    and on a media block of the provider request itself (not of a JSON
    document a tool returned, where "type": "file" is ordinary data)."""
    if depth > MAX_DEPTH:
        reject()
    if isinstance(value, dict):
        kind = value.get("type") if isinstance(value.get("type"), str) else None
        if not nested and (kind in MEDIA_TYPES or MEDIA_KEYS & value.keys()
                           or (isinstance(value.get("source"), dict) and value["source"].get("type") == "base64")):
            reject()
        for key, item in value.items():
            yield key
            if (kind, key) in TOKEN_FIELDS:
                if type(item) is not str or not PROVIDER_TOKEN.fullmatch(item) or not ciphertext(item) or not scrambled(item):
                    reject()
                yield Token(item)
                continue
            yield from strings(item, depth + 1, nested, key)
    elif isinstance(value, list):
        for item in value:
            yield from strings(item, depth + 1, nested, field)
    elif isinstance(value, str):
        yield FieldValue(value, field)
        if value.lstrip().startswith(("{", "[")):
            try:
                inner = loads(value)
            except json.JSONDecodeError:
                return  # Text that only starts like JSON stays text.
            except RecursionError:
                reject()
            yield from strings(inner, depth + 1, True)


def decoded_runs(text, depth=0):
    """The bytes each long base64 or base64url run in text decodes to, and
    the bytes base64 inside those decodes to, up to BASE64_DEPTH levels. In
    the request's own text a run is also decoded from its next three
    characters, so a diff's "+" or a letter glued in front cannot shift it."""
    if depth >= BASE64_DEPTH:
        return
    for match in BASE64_RUN.finditer(text):
        whole = match.group().rstrip("=")
        for start in range(4 if depth == 0 else 1):
            run = whole[start:]
            if len(run) % 4 == 1:
                continue
            try:
                raw = base64.b64decode(run.replace("-", "+").replace("_", "/") + "=" * (-len(run) % 4))
            except (binascii.Error, ValueError):
                continue
            yield raw
            yield from decoded_runs(raw.decode("latin-1"), depth + 1)


def der_private_key(raw):
    """Whether bytes start as an ASN.1 private key with no PEM header: a
    SEQUENCE whose first element is INTEGER 0 or 1, then a SEQUENCE (PKCS #8),
    an INTEGER (PKCS #1 RSA) or an OCTET STRING (SEC 1 EC). A certificate or a
    public key starts its SEQUENCE with another SEQUENCE, so neither matches."""
    if len(raw) < 16 or raw[0] != 0x30:
        return False
    if raw[1] & 0x80:
        size = raw[1] & 0x7F
        if not 0 < size <= 3:
            return False
        i = 2 + size
    else:
        i = 2
    return raw[i:i + 3] in (b"\x02\x01\x00", b"\x02\x01\x01") and len(raw) > i + 3 and raw[i + 3] in (0x30, 0x02, 0x04)


def split_secret(fields):
    """Exact secret patterns on field fragments, with and without a boundary.

    The receiving model may concatenate them. At each field start, check a
    bounded prefix as well, so an unrelated preceding word cannot suppress
    a credential pattern's word boundary. The longest fixed credential
    pattern needs fewer than 64 characters to identify a match; the full
    concatenation also covers variable length private key headers.
    """
    if len(fields) < 2:
        return False
    pattern = PATTERNS["secret"]
    joined = "".join(fields)
    if pattern.search(joined) or pattern.search(" ".join(fields)):
        return True
    offset = 0
    for field in fields:
        if pattern.match(joined[offset:offset + 64]):
            return True
        offset += len(field)
    return False


def inspect_secrets(document):
    """The secret pattern matches in a chat request, and the decoded texts the
    project's tenant names and terms are checked against."""
    if not isinstance(document, str) or len(document.encode("utf-8")) > MAX_BYTES:
        raise ValueError("chat document limit")
    try:
        root = load(document)
    except json.JSONDecodeError:
        reject()
    # Names and terms are checked on the decoded strings, which hold all of
    # the request's text; the raw request would also expose provider tokens.
    texts, scanned = [], [document]
    counts = Counter()
    values = []
    by_field = defaultdict(list)
    for text in strings(root):
        scanned.append(text)
        if isinstance(text, Token):
            continue
        if DATA_URL.search(text):
            reject()  # Media cannot be read for secrets.
        texts.append(text)
        if isinstance(text, FieldValue):
            values.append(text)
            by_field[text.field].append(text)
        for raw in decoded_runs(text):
            if raw.startswith(MEDIA_MAGIC):
                reject()
            if der_private_key(raw):
                counts["secret"] += 1
            scanned.append(raw.decode("latin-1"))
    for text in scanned:
        found = sum(1 for _ in PATTERNS["secret"].finditer(text))
        if found:
            counts["secret"] += found
    # Keys and provider metadata can separate value fragments in the JSON
    # walk. Inspect both value order and repeated fields (e.g. text blocks)
    # in addition to the raw decoded field order. Opaque provider tokens are
    # not joined. The total work is bounded by the request and nesting limits.
    if not counts["secret"] and (split_secret(texts) or split_secret(values)
                                  or any(split_secret(group) for group in by_field.values())):
        counts["secret"] = 1
    return counts, texts
