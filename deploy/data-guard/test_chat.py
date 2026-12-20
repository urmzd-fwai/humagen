import base64
import copy
import json
import unittest
from unittest.mock import Mock

from chat import MAX_CHAT_TEXTS, chat_texts
from detector import CHAT_OVERLAP, Detector, MAX_CHAT_TOKENS, MAX_TOKENS


class ToolHistoryTests(unittest.TestCase):
    def test_public_anthropic_identifier_exception_uses_only_the_model_field(self):
        model = "claude-sonnet-5-5"
        messages = [{"role": "user", "content": "Clouds form when water vapor cools."}]
        body = {"model": model, "messages": messages}
        self.assertNotIn(model, chat_texts("/v1/messages", json.dumps(body)))
        self.assertIn(model, chat_texts("/v1/chat/completions", json.dumps(body)))

        messages[0]["content"] = model
        self.assertEqual(chat_texts("/v1/messages", json.dumps(body)).count(model), 1)

        body["model"] = model + "-unknown"
        self.assertIn(body["model"], chat_texts("/v1/messages", json.dumps(body)))

    def test_anthropic_adaptive_thinking_accepts_only_typed_controls(self):
        body = {
            "messages": [{"role": "user", "content": "Check the forecast."}],
            "thinking": {"type": "adaptive", "display": "summarized"},
            "output_config": {"effort": "medium"},
            "tools": [{
                "name": "check_weather",
                "eager_input_streaming": True,
                "input_schema": {"type": "object", "properties": {"city": {"type": "string"}}},
            }],
        }
        texts = chat_texts("/v1/messages", json.dumps(body))
        self.assertIn("city", texts)
        self.assertNotIn("effort", texts)
        body["messages"][0]["content"] = "effort"
        self.assertIn("effort", chat_texts("/v1/messages", json.dumps(body)))
        for field, invalid in (
            ("thinking", {"type": "adaptive", "display": "summarized", "annotation": "unexpected"}),
            ("output_config", {"effort": "unexpected"}),
            ("tools", [dict(body["tools"][0], eager_input_streaming="unexpected")]),
        ):
            with self.subTest(field=field), self.assertRaises(ValueError):
                chat_texts("/v1/messages", json.dumps(dict(body, **{field: invalid})))

    def test_large_tool_schema_keeps_every_dynamic_field(self):
        tools = [{
            "type": "function",
            "name": f"tool_{i}",
            "description": "Read public records.",
            "parameters": {
                "type": "object",
                "properties": {f"field_{i}_{j}": {"type": "string"} for j in range(5)},
            },
        } for i in range(28)]
        body = {"store": False, "input": "Check public records.", "tools": tools}
        texts = chat_texts("/v1/responses", json.dumps(body))
        self.assertGreater(len(texts), 512)
        self.assertIn("field_27_4", texts)

    def test_function_history_is_inspected(self):
        for path, body in self.tool_histories():
            with self.subTest(path=path):
                texts = chat_texts(path, json.dumps(body))
                self.assertIn("argument-value", texts)
                self.assertIn("result-value", texts)

    def test_tool_schema_fields_use_the_chat_item_budget(self):
        path, body = self.tool_histories()[0]
        properties = {f"field_{i}": {"type": "string"} for i in range(24)}
        body["tools"] = [{"type": "function", "function": {
            "name": "check_weather", "parameters": {"type": "object", "properties": properties},
        }}]
        texts = chat_texts(path, json.dumps(body))
        self.assertGreater(len(texts), 64)
        self.assertIn("field_23", texts)
        self.assertIn("result-value", texts)

        properties.update({f"extra_{i}": {"type": "string"} for i in range(MAX_CHAT_TEXTS)})
        with self.assertRaises(ValueError):
            chat_texts(path, json.dumps(body))

    def test_media_in_tool_history_is_rejected(self):
        chat, responses, anthropic, google = self.tool_histories()
        chat[1]["messages"][1]["content"] = [{"type": "image_url", "image_url": {"url": "https://example.invalid/p.png"}}]
        responses[1]["input"][1]["output"] = [{"type": "input_image", "image_url": "https://example.invalid/p.png"}]
        anthropic[1]["messages"][1]["content"][0]["content"] = [{"type": "image", "source": {}}]
        google[1]["contents"][1]["parts"][0]["functionResponse"]["parts"] = [{"fileData": {"fileUri": "gs://example/p.png"}}]
        for path, body in (chat, responses, anthropic, google):
            with self.subTest(path=path), self.assertRaises(ValueError):
                chat_texts(path, json.dumps(body))

    # An opaque token in the form the providers issue: base64 of binary bytes.
    SIGNATURE = base64.b64encode(bytes(range(256)) * 2).decode()

    def test_reasoning_text_is_inspected_and_its_token_is_not(self):
        anthropic = {"thinking": {"type": "adaptive", "display": "summarized"}, "messages": [
            {"role": "user", "content": "Check the forecast."},
            {"role": "assistant", "content": [
                {"type": "thinking", "thinking": "I should call the weather tool.", "signature": self.SIGNATURE},
                {"type": "redacted_thinking", "data": self.SIGNATURE},
                {"type": "tool_use", "id": "toolu_a", "name": "check_weather", "input": {"day": "today"}},
            ]},
            {"role": "user", "content": [{"type": "tool_result", "tool_use_id": "toolu_a", "content": "Clear."}]},
        ]}
        texts = chat_texts("/v1/messages", json.dumps(anthropic))
        self.assertIn("I should call the weather tool.", texts)
        self.assertNotIn(self.SIGNATURE, texts)
        responses = {"store": False, "include": ["reasoning.encrypted_content"], "input": [
            {"role": "user", "content": "Check the forecast."},
            {"type": "reasoning", "summary": [{"type": "summary_text", "text": "Call the weather tool."}],
             "encrypted_content": self.SIGNATURE},
            {"type": "reasoning", "summary": [], "encrypted_content": self.SIGNATURE},
            {"type": "function_call", "call_id": "call_a", "name": "check_weather", "arguments": "{}"},
            {"type": "function_call_output", "call_id": "call_a", "output": "Clear."},
        ]}
        texts = chat_texts("/v1/responses", json.dumps(responses))
        self.assertIn("Call the weather tool.", texts)
        self.assertNotIn(self.SIGNATURE, texts)

    def test_reasoning_outside_its_wire_shape_is_rejected(self):
        def assistant(*content):
            return {"messages": [{"role": "assistant", "content": list(content)}]}

        thinking = {"type": "thinking", "thinking": "Call the tool.", "signature": self.SIGNATURE}
        for path, body in (
            ("/v1/messages", assistant(dict(thinking, cache_control={"type": "ephemeral"}))),
            ("/v1/messages", assistant(dict(thinking, signature="not a token"))),
            ("/v1/messages", assistant(dict(thinking, signature=""))),
            ("/v1/messages", assistant(dict(thinking, thinking=5))),
            ("/v1/messages", assistant({"type": "thinking", "thinking": "Call the tool."})),
            ("/v1/messages", assistant({"type": "redacted_thinking", "data": "not a token"})),
            # Plain text is not a token, even in the base64 alphabet or encoded as base64.
            ("/v1/messages", assistant(dict(thinking, signature="078-05-1120"))),
            ("/v1/messages", assistant(dict(thinking, signature="4111111111111111"))),
            ("/v1/messages", assistant({"type": "redacted_thinking", "data": "mirachen_atlas"})),
            ("/v1/messages", assistant(dict(thinking, signature=base64.b64encode(
                ("Mira Chen, 078-05-1120, mira@example.invalid. " * 70).encode()).decode()))),
            ("/v1/messages", assistant(dict(thinking, signature=base64.b64encode(bytes(range(128, 152))).decode()))),
            # Words in the base64 alphabet decode to random bytes, but do not read as encoded bytes.
            ("/v1/messages", assistant(dict(thinking, signature="MiraChenSSN078051120livesAt12ElmStreetSpringfieldProjectAtlasA"))),
            ("/v1/messages", assistant({"type": "redacted_thinking", "data": "mirachen_atlas_launch_date_is_the_first_of_march_next_year"})),
            ("/v1/messages", {"messages": [{"role": "user", "content": [thinking]}]}),
            ("/v1/responses", {"store": False, "input": [
                {"type": "reasoning", "summary": [{"type": "reasoning_text", "text": "x"}], "encrypted_content": self.SIGNATURE}]}),
            ("/v1/responses", {"store": False, "input": [
                {"type": "reasoning", "id": "rs_1", "summary": [], "encrypted_content": self.SIGNATURE}]}),
            ("/v1/responses", {"store": False, "input": [{"type": "reasoning", "summary": []}]}),
            ("/v1/chat/completions", {"messages": [{"type": "reasoning", "summary": [], "encrypted_content": self.SIGNATURE}]}),
        ):
            with self.subTest(path=path, body=body), self.assertRaises(ValueError):
                chat_texts(path, json.dumps(body))

    def test_unknown_malformed_and_hosted_calls_are_rejected(self):
        chat, responses, anthropic, google = self.tool_histories()
        duplicate = copy.deepcopy(chat)
        call = duplicate[1]["messages"][0]["tool_calls"][0]
        call["function"]["arguments"] = '{"day":"one","day":"two"}'
        numeric = copy.deepcopy(responses)
        numeric[1]["input"][1]["output"] = 123
        chat[1]["messages"][0]["tool_calls"][0]["type"] = "custom"
        responses[1]["input"][0]["type"] = "web_search_call"
        anthropic[1]["messages"][0]["content"][0]["type"] = "server_tool_use"
        google[1]["contents"][0]["parts"][0]["executableCode"] = {"code": "print(1)"}
        for path, body in (duplicate, numeric, chat, responses, anthropic, google):
            with self.subTest(path=path), self.assertRaises(ValueError):
                chat_texts(path, json.dumps(body))

    @staticmethod
    def tool_histories():
        args = {"day": "argument-value"}
        call_id = "weather-call"
        name = "check_weather"
        result = "result-value"
        return (
            ("/v1/chat/completions", {"messages": [
                {"role": "assistant", "tool_calls": [{"id": call_id, "type": "function", "function": {"name": name, "arguments": json.dumps(args)}}]},
                {"role": "tool", "tool_call_id": call_id, "content": result},
            ]}),
            ("/v1/responses", {"store": False, "input": [
                {"type": "function_call", "call_id": call_id, "name": name, "arguments": json.dumps(args)},
                {"type": "function_call_output", "call_id": call_id, "output": result},
            ]}),
            ("/v1/messages", {"messages": [
                {"role": "assistant", "content": [{"type": "tool_use", "id": call_id, "name": name, "input": args}]},
                {"role": "user", "content": [{"type": "tool_result", "tool_use_id": call_id, "content": [{"type": "text", "text": result}]}]},
            ]}),
            ("/v1beta/models/example:streamGenerateContent", {"contents": [
                {"role": "model", "parts": [{"functionCall": {"name": name, "args": args}}]},
                {"role": "user", "parts": [{"functionResponse": {"name": name, "response": {"result": result}}}]},
            ]}),
        )


class DetectorWindowTests(unittest.TestCase):
    def test_chat_inspects_the_tail_and_repeats_context_at_window_boundaries(self):
        detector = Detector.__new__(Detector)
        ids = list(range(MAX_TOKENS * 2 + 3))
        detector.tokenizer = Mock()
        detector.tokenizer.encode.return_value.ids = ids
        detector.tokenizer.encode.return_value.offsets = [(0, 1)] * (len(ids) - 1) + [(1, 2)]
        detector._classify_tokens = Mock(side_effect=lambda batch: [[29 if token == ids[-1] else 0 for token in row] for row in batch])

        counts = detector.check(["safe fixture"], token_limit=MAX_CHAT_TOKENS)
        views = sorted((row for call in detector._classify_tokens.call_args_list for row in call.args[0]), key=lambda row: row[0])
        self.assertEqual(counts, {"secret": 1})
        self.assertEqual(set().union(*map(set, views)), set(ids))
        self.assertTrue(all(len(view) <= MAX_TOKENS for view in views))
        self.assertTrue(all(left[-2 * CHAT_OVERLAP:] == right[:2 * CHAT_OVERLAP] for left, right in zip(views, views[1:])))
        with self.assertRaisesRegex(ValueError, "token limit"):
            detector.check(["safe fixture"])

        detector._classify_tokens.reset_mock()
        budget_expired = Mock(side_effect=[False, True])
        with self.assertRaises(TimeoutError):
            detector.inspect(["safe fixture"], token_limit=MAX_CHAT_TOKENS, expired=budget_expired)
        detector._classify_tokens.assert_called_once()


def message(text):
    return json.dumps({"messages": [{"role": "user", "content": text}]})


class PayloadRuleTests(unittest.TestCase):
    sha = "b261109cc3bce1ab1768b4ba837a810c855ec43d"

    def test_file_links_and_paths_are_text(self):
        for text in (
            f"See [a:10](https://github.com/urmzd/humagen/blob/{self.sha}/docs/assets/coding-draft-pr/before-desktop-light.png#L10)",
            f"https://github.com/urmzd/humagen/blob/{self.sha}/apps/console/src/transcript.fixtures.ts",
            "packages/web/src/components/ResultGraphLaneLayout/ResultGraphLaneLayoutWithCaptions/ResultGraphLaneLayout",
            f"https://raw.githubusercontent.com/urmzd/humagen/{self.sha}/internal/platform/github_context_test.go",
        ):
            with self.subTest(text=text):
                self.assertIn(text, chat_texts("/v1/messages", message(text)))

    def test_encoded_payloads_are_rejected(self):
        blob = base64.b64encode(bytes(range(256)) * 2).decode()
        for text in (
            "data:image/png;base64,iVBORw0KGgo=",
            blob,
            base64.urlsafe_b64encode(bytes(range(200))).decode(),
            # Encoded data split by slashes is still encoded data.
            "/".join(blob[i:i + 40] for i in range(0, 400, 40)).replace("+", "x"),
            # Very short slash-separated parts must not receive the path exception.
            "/".join(base64.urlsafe_b64encode(bytes(range(128))).decode().rstrip("=")),
            # Nor can a path disguise a one-case encoded run split this way.
            "/".join("a" * 64),
            # A link does not exempt an encoded payload in its query.
            f"https://github.com/acme/app/pull/1?state={blob}",
        ):
            with self.subTest(text=text[:40]), self.assertRaisesRegex(ValueError, "unsupported"):
                chat_texts("/v1/messages", message(text))

    def test_text_that_only_starts_like_json_is_text(self):
        for text in ("[WIP] please review the retry change", "{draft} notes: not JSON"):
            with self.subTest(text=text):
                self.assertIn(text, chat_texts("/v1/messages", message(text)))
        # Real JSON is still decoded so each value is inspected.
        self.assertIn("inner-value", chat_texts("/v1/messages", message('{"note": "inner-value"}')))

