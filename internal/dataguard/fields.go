package dataguard

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"unicode"

	sdktypes "github.com/urmzd/humagen-sdk/agent/types"
)

// The guard reads a chat request as separate text fields and refuses one
// with more than MAX_CHAT_TEXTS of them (collect in chat_document,
// deploy/data-guard/chat.py). It counts each object key and each string
// and number (the guard reads numbers as text), and again the keys,
// strings and numbers of a key or a string that holds a JSON document,
// such as a tool result. It does not count a fixed role ("role": "user"),
// a boolean or a null; the provider tokens it checks as ciphertext (an
// Anthropic thinking signature and redacted thinking in an assistant
// message, a Responses reasoning item's encrypted content); nor, in an
// Anthropic request, a public model's name or output_config. It adds two
// when the text is split into fragments, as a chat request always is.

// fieldRoles are the role values the guard does not count, with their key.
var fieldRoles = map[string]bool{"user": true, "assistant": true, "system": true, "developer": true, "tool": true, "model": true}

// publicAnthropicModels are the guard's PUBLIC_ANTHROPIC_MODELS, whose name
// it does not count in the model field (deploy/data-guard/chat.py).
var publicAnthropicModels = map[string]bool{"claude-sonnet-4-6": true, "claude-sonnet-5-5": true}

// providerTokenValue stands for a provider token in a decoded request: the
// guard counts its key and not the token.
type providerTokenValue struct{}

// chatFields counts the text fields of a chat request's body, sent to path,
// as the guard does. Zero for a body that is not one JSON object.
func chatFields(path string, body []byte) int {
	total, _ := chatFieldParts(path, body)
	return total
}

// chatFieldParts is chatFields with the share of it the conversation's
// messages take: the rest (the model and its settings, the tool
// definitions, and in some formats the instructions) is the same however
// the conversation is folded.
func chatFieldParts(path string, body []byte) (total, messages int) {
	root, ok := decodeJSON(string(body))
	obj, isObj := root.(map[string]any)
	if !ok || !isObj {
		return 0, 0
	}
	key := "messages"
	switch {
	case strings.HasSuffix(path, "/messages"):
		if m, _ := obj["model"].(string); publicAnthropicModels[m] {
			delete(obj, "model")
		}
		delete(obj, "output_config")
		for _, m := range asList(obj["messages"]) {
			msg, _ := m.(map[string]any)
			if msg["role"] != "assistant" {
				continue
			}
			for _, b := range asList(msg["content"]) {
				block, _ := b.(map[string]any)
				switch block["type"] {
				case "thinking":
					markToken(block, "signature")
				case "redacted_thinking":
					markToken(block, "data")
				}
			}
		}
	case strings.HasSuffix(path, "/responses"):
		key = "input"
		for _, item := range asList(obj["input"]) {
			if it, _ := item.(map[string]any); it["type"] == "reasoning" {
				markToken(it, "encrypted_content")
			}
		}
	case strings.HasSuffix(path, ":streamGenerateContent"):
		key = "contents"
	}
	total = jsonFields(obj, 0)
	if textFragments(path, obj) > 1 {
		total += 2
	}
	return total, jsonFields(obj[key], 1)
}

// textFragments counts, up to two, the texts the guard reads as fragments
// of the conversation (mark_text with fragments in chat.py): it adds two
// fields when there is more than one.
func textFragments(path string, obj map[string]any) int {
	n := 0
	text := func(v any) {
		switch x := v.(type) {
		case string:
			n++
		case []any:
			for _, b := range x {
				if block, ok := b.(map[string]any); ok {
					if _, ok := block["text"].(string); ok && block["type"] != "thinking" {
						n++
					}
				}
			}
		}
	}
	switch {
	case strings.HasSuffix(path, "/messages"):
		text(obj["system"])
		for _, m := range asList(obj["messages"]) {
			msg, _ := m.(map[string]any)
			text(msg["content"])
			for _, b := range asList(msg["content"]) {
				if block, _ := b.(map[string]any); block["type"] == "tool_result" {
					text(block["content"])
				}
			}
		}
	case strings.HasSuffix(path, "/chat/completions"):
		for _, m := range asList(obj["messages"]) {
			msg, _ := m.(map[string]any)
			text(msg["content"])
		}
	case strings.HasSuffix(path, "/responses"):
		if s, ok := obj["input"].(string); ok {
			text(s)
		}
		if s, ok := obj["instructions"].(string); ok {
			text(s)
		}
		for _, item := range asList(obj["input"]) {
			it, _ := item.(map[string]any)
			switch it["type"] {
			case "function_call", "reasoning":
			case "function_call_output":
				text(it["output"])
			default:
				text(it["content"])
			}
		}
	case strings.HasSuffix(path, ":streamGenerateContent"):
		contents := asList(obj["contents"])
		if sys, ok := obj["systemInstruction"]; ok {
			contents = append(contents, sys)
		}
		for _, c := range contents {
			content, _ := c.(map[string]any)
			for _, p := range asList(content["parts"]) {
				part, _ := p.(map[string]any)
				if _, ok := part["text"].(string); ok {
					n++
				}
				if fr, ok := part["functionResponse"].(map[string]any); ok {
					response, _ := fr["response"].(map[string]any)
					for _, k := range []string{"result", "error"} {
						if _, ok := response[k].(string); ok {
							n++
						}
					}
				}
			}
		}
	}
	return n
}

func asList(v any) []any { l, _ := v.([]any); return l }

func markToken(obj map[string]any, key string) {
	if _, ok := obj[key].(string); ok {
		obj[key] = providerTokenValue{}
	}
}

// maxFieldDepth is as deep as the guard reads.
const maxFieldDepth = 24

func jsonFields(v any, depth int) int {
	if depth > maxFieldDepth {
		return 0
	}
	switch x := v.(type) {
	case map[string]any:
		n := 0
		for k, item := range x {
			if s, ok := item.(string); ok && k == "role" && fieldRoles[s] {
				continue
			}
			n += jsonFields(k, depth+1) + jsonFields(item, depth+1)
		}
		return n
	case []any:
		n := 0
		for _, item := range x {
			n += jsonFields(item, depth+1)
		}
		return n
	case string:
		return 1 + embeddedFields(x, depth)
	case json.Number, float64:
		return 1
	}
	return 0
}

// embeddedFields counts the fields of a JSON document held in a string,
// which the guard reads too: a string that starts with { or [ once leading
// space is left out, and parses whole as JSON with no key twice.
func embeddedFields(s string, depth int) int {
	t := strings.TrimLeftFunc(s, unicode.IsSpace)
	if t == "" || (t[0] != '{' && t[0] != '[') {
		return 0
	}
	v, ok := decodeJSON(s)
	if !ok {
		return 0
	}
	return jsonFields(v, depth+1)
}

// decodeJSON parses s as one JSON value, as the guard's read_json does: a
// key repeated in an object, or anything after the value, is not JSON.
func decodeJSON(s string) (any, bool) {
	dec := json.NewDecoder(strings.NewReader(s))
	dec.UseNumber()
	v, err := decodeValue(dec)
	if err != nil {
		return nil, false
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, false
	}
	return v, true
}

var errDuplicateKey = errors.New("duplicate key")

func decodeValue(dec *json.Decoder) (any, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, err
	}
	switch t := tok.(type) {
	case json.Delim:
		switch t {
		case '{':
			obj := map[string]any{}
			for dec.More() {
				kt, err := dec.Token()
				if err != nil {
					return nil, err
				}
				k, _ := kt.(string)
				if _, seen := obj[k]; seen {
					return nil, errDuplicateKey
				}
				if obj[k], err = decodeValue(dec); err != nil {
					return nil, err
				}
			}
			_, err := dec.Token()
			return obj, err
		case '[':
			list := []any{}
			for dec.More() {
				item, err := decodeValue(dec)
				if err != nil {
					return nil, err
				}
				list = append(list, item)
			}
			_, err := dec.Token()
			return list, err
		}
		return nil, errors.New("unexpected delimiter")
	default:
		return t, nil
	}
}

// Fields a request takes beyond its messages, as the most field-heavy
// provider format (Anthropic Messages) writes them: the model, the output
// cap, the thinking and output settings, the message, system and tool
// keys, the cache markers, and the guard's two for fragments.
const requestFieldBase = 32

// requestFields is how many text fields msgs, req's tools and req's
// schema take as the most field-heavy provider format writes them: close
// to, and rather over, what chatFields counts on the wire.
func requestFields(msgs []sdktypes.Message, req sdktypes.Request) int {
	n := requestFieldBase
	for _, m := range msgs {
		n += messageFields(m)
	}
	for _, t := range req.Tools {
		// name, its value, description, its value, input_schema.
		n += 5 + valueFields(t.Parameters)
	}
	if req.Schema != nil {
		n += 8 + valueFields(req.Schema)
	}
	return n
}

// toolFieldsMargin is what a chat request's tools take beyond their own
// definitions in some format: Anthropic's cache marker on the last tool
// (cache_control, ttl and its value, type and its value) and one more.
const toolFieldsMargin = 6

// ToolFields is how many text fields tool definitions take in a chat
// request in the heaviest format the guard reads for them, so it is never
// under what the guard counts whichever provider a run's model is behind.
// OpenAI Chat Completions and Responses write 8 fields a tool around its
// parameters (type and its value, function or strict, name and its value,
// description and its value, parameters); Anthropic Messages writes 5 and
// Gemini 5, with a few more for the whole request (toolFieldsMargin).
func ToolFields(tools []sdktypes.ToolDef) int {
	if len(tools) == 0 {
		return 0
	}
	n := toolFieldsMargin
	for _, t := range tools {
		n += 8 + embeddedFields(t.Name, 0) + embeddedFields(t.Description, 0) + valueFields(t.Parameters)
	}
	return n
}

// messagesFields is the measured fields of msgs.
func messagesFields(msgs []sdktypes.Message) int {
	n := 0
	for _, m := range msgs {
		n += messageFields(m)
	}
	return n
}

// messageFields is a message's fields: its content key and its blocks.
func messageFields(m sdktypes.Message) int {
	n := 1
	for _, p := range partsOf(m) {
		n += partFields(p)
	}
	return n
}

// partFields is one block's fields as Anthropic writes it.
func partFields(p sdktypes.Part) int {
	switch v := p.(type) {
	case sdktypes.TextPart:
		// type, "text", text, its value.
		return 4 + embeddedFields(v.Text, 0)
	case sdktypes.JSONPart:
		return 4 + embeddedFields(string(v.JSON), 0)
	case sdktypes.ThinkingPart:
		if v.Redacted {
			// type, "redacted_thinking", data.
			return 3
		}
		// type, "thinking", thinking, its value, signature.
		return 5
	case sdktypes.ToolCallPart:
		// type, "tool_use", id, its value, name, its value, input.
		return 7 + valueFields(v.Arguments)
	case sdktypes.ToolResultPart:
		// type, "tool_result", tool_use_id, its value, content.
		n := 5
		if v.IsError {
			n++
		}
		for _, o := range v.Parts {
			n += partFields(o)
		}
		return n
	}
	// Any other block: as its JSON.
	return valueFields(p)
}

// valueFields counts v's fields as the guard would read its JSON.
func valueFields(v any) int {
	raw, err := json.Marshal(v)
	if err != nil {
		return 0
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var decoded any
	if dec.Decode(&decoded) != nil {
		return 0
	}
	return jsonFields(decoded, 0)
}
