package opencode

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/dickymuliafiqri/firefly/internal/transport/upstream"
	"github.com/tidwall/gjson"
	"github.com/tidwall/sjson"
)

const maxToolNameLen = 128

// BaseModelID strips any thinking suffix such as "model(high)" or "model(medium)".
func BaseModelID(model string) string {
	m := strings.TrimSpace(model)
	if idx := strings.LastIndex(m, "("); idx != -1 && strings.HasSuffix(m, ")") {
		return strings.TrimSpace(m[:idx])
	}
	return m
}

// MapFreeModel maps public/standard model identifiers to their official
// OpenCode contributor free tier aliases when authenticating keylessly (Bearer public).
func MapFreeModel(model string) string {
	return upstream.MapOpenCodeFreeModel(model)
}

// IsResponsesModel returns true if the model is served exclusively by the OpenAI Responses API
// (/v1/responses) rather than /chat/completions on OpenCode backends.
func IsResponsesModel(model string) bool {
	return upstream.IsOpenCodeResponsesModel(model)
}

// IsMessagesModel returns true if the model is served exclusively by the Anthropic Messages API
// (/v1/messages) on OpenCode backends.
func IsMessagesModel(model string) bool {
	return upstream.IsOpenCodeMessagesModel(model)
}

// SanitizeTools ensures tool parameters and function names adhere to OpenCode's strict schemas.
// Specifically:
// 1. Clamps tool function names to 128 characters.
// 2. Fills missing "properties": {} if parameters.type == "object" to avoid InputValidationError.
func SanitizeTools(body []byte) ([]byte, bool) {
	tools := gjson.GetBytes(body, "tools")
	if !tools.Exists() || !tools.IsArray() {
		return body, false
	}

	toolArr := tools.Array()
	if len(toolArr) == 0 {
		return body, false
	}

	modified := false
	out := body

	for i, t := range toolArr {
		// Tool function name clamp
		fnName := t.Get("function.name").String()
		if len(fnName) > maxToolNameLen {
			path := fmt.Sprintf("tools.%d.function.name", i)
			out, _ = sjson.SetBytes(out, path, fnName[:maxToolNameLen])
			modified = true
		}

		// Tool parameters properties fix
		paramType := t.Get("function.parameters.type").String()
		if paramType == "object" && !t.Get("function.parameters.properties").Exists() {
			path := fmt.Sprintf("tools.%d.function.parameters.properties", i)
			out, _ = sjson.SetRawBytes(out, path, []byte("{}"))
			modified = true
		}
	}

	return out, modified
}

// NormalizeInputItems applies the same output normalization to an `input` array
// a Responses-speaking client sends to the chat route. The chat payload itself
// is built from `messages`, but the raw `input` is forwarded untouched, so an
// upstream that reads it would still see an object tool output.
func NormalizeInputItems(body []byte) ([]byte, bool) {
	input := gjson.GetBytes(body, "input")
	if !input.IsArray() {
		return body, false
	}
	var items []map[string]any
	if err := json.Unmarshal([]byte(input.Raw), &items); err != nil {
		return body, false
	}
	normalized, err := json.Marshal(normalizeResponsesInputs(items))
	if err != nil {
		return body, false
	}
	out, err := sjson.SetRawBytes(body, "input", normalized)
	if err != nil {
		return body, false
	}
	return out, !bytes.Equal(out, body)
}

// reasoningParams is the sanitized form of whatever a client called "reasoning".
type reasoningParams struct {
	effort     string
	maxTokens  int64
	exclude    bool
	enabled    bool
	hasMax     bool
	hasExclude bool
	hasEnabled bool
	// sawObject records that the client supplied a reasoning object (even an
	// empty one), which is what decides between emitting `{summary: "auto"}`
	// and leaving the field out entirely.
	sawObject bool
}

func (p reasoningParams) usable() bool {
	return p.effort != "" || p.hasMax || p.hasExclude || p.hasEnabled
}

// NormalizeReasoning folds every client dialect of the reasoning field into the
// single object shape OpenCode validates:
//
//	reasoning: { effort?: string, max_tokens?: positive integer,
//	             exclude?: bool, enabled?: bool, summary?: string }
//
// Recognized spellings, in effort priority order:
//
//	reasoning_effort: "high"        → reasoning.effort = "high"
//	reasoning: "high"               → reasoning.effort = "high" (OpenRouter shorthand)
//	reasoning: {"effort": "high"}   → kept
//	reasoning: {"max_tokens": 2048} → kept
//
// and "ultra" (derived from a thinking model suffix elsewhere) becomes "max".
//
// Everything unusable is dropped instead of relayed. OpenCode rejects the whole
// request with `[invalid_reasoning] reasoning must be an object with optional
// effort (string), max_tokens (positive integer), exclude and enabled
// (booleans)` for a non-object value (`"high"`, `true`, `42`) or a wrongly-typed
// member (`{"enabled": "yes"}`, `{"max_tokens": -1}`), and a client that asked
// for something this gateway cannot express should still get an answer rather
// than a 400 it has no way to act on.
//
// The top-level `reasoning_effort` is always removed, so the request never
// carries both spellings.
func NormalizeReasoning(body []byte) ([]byte, bool) {
	effortField := gjson.GetBytes(body, "reasoning_effort")
	reasoningField := gjson.GetBytes(body, "reasoning")

	objectEffort := ""
	if v := reasoningField.Get("effort"); v.Type == gjson.String {
		objectEffort = normalizeEffort(v.String())
	}

	var p reasoningParams
	switch {
	case effortField.Type == gjson.String:
		p.effort = normalizeEffort(effortField.String())
	case reasoningField.Type == gjson.String:
		p.effort = normalizeEffort(reasoningField.String())
	default:
		p.effort = objectEffort
	}

	p.sawObject = reasoningField.IsObject()
	if v := reasoningField.Get("max_tokens"); v.Type == gjson.Number && v.Int() > 0 && v.Num == float64(v.Int()) {
		p.maxTokens, p.hasMax = v.Int(), true
	}
	if v := reasoningField.Get("exclude"); v.Type == gjson.True || v.Type == gjson.False {
		p.exclude, p.hasExclude = v.Bool(), true
	}
	if v := reasoningField.Get("enabled"); v.Type == gjson.True || v.Type == gjson.False {
		p.enabled, p.hasEnabled = v.Bool(), true
	}

	summary := "auto"
	if s := reasoningField.Get("summary"); s.Type == gjson.String && strings.TrimSpace(s.String()) != "" {
		summary = strings.TrimSpace(s.String())
	}

	out, _ := sjson.DeleteBytes(body, "reasoning_effort")
	out, _ = sjson.DeleteBytes(out, "reasoning")

	if p.usable() || p.sawObject {
		rebuilt := []byte("{}")
		if p.effort != "" {
			rebuilt, _ = sjson.SetBytes(rebuilt, "effort", p.effort)
		}
		if p.hasMax {
			rebuilt, _ = sjson.SetBytes(rebuilt, "max_tokens", p.maxTokens)
		}
		if p.hasExclude {
			rebuilt, _ = sjson.SetBytes(rebuilt, "exclude", p.exclude)
		}
		if p.hasEnabled {
			rebuilt, _ = sjson.SetBytes(rebuilt, "enabled", p.enabled)
		}
		rebuilt, _ = sjson.SetBytes(rebuilt, "summary", summary)
		out, _ = sjson.SetRawBytes(out, "reasoning", rebuilt)
	}

	return out, !bytes.Equal(out, body)
}

// StripReasoning removes both spellings of the reasoning directive from a
// request. It backs the one-shot retry an upstream refusal triggers: when the
// model backend rejects the reasoning field itself, the same call is worth one
// more attempt without it, because the field is an optional hint rather than the
// substance of the request.
func StripReasoning(body []byte) ([]byte, bool) {
	out, _ := sjson.DeleteBytes(body, "reasoning_effort")
	out, _ = sjson.DeleteBytes(out, "reasoning")
	return out, !bytes.Equal(out, body)
}

// toolContentText flattens a tool result's content into plain text. Clients send
// it as a string, a content-part array, or an object, and only the string form is
// valid everywhere: an upstream that translates the conversation into the
// Responses API turns the other shapes into `function_call_output.output` of the
// same shape, which its schema rejects with
// `input/5/output: must be string; input/5/output: must be array; ... anyOf`.
func toolContentText(content gjson.Result) string {
	switch {
	case content.Type == gjson.String:
		return content.String()
	case content.IsArray():
		parts := make([]string, 0, len(content.Array()))
		for _, part := range content.Array() {
			if part.Type == gjson.String {
				parts = append(parts, part.String())
				continue
			}
			if text := part.Get("text"); text.Type == gjson.String {
				parts = append(parts, text.String())
			}
		}
		if len(parts) > 0 {
			return strings.Join(parts, "\n")
		}
		return content.Raw
	case content.IsObject():
		if text := content.Get("text"); text.Type == gjson.String {
			return text.String()
		}
		return content.Raw
	case content.Type == gjson.Null, !content.Exists():
		return ""
	default:
		return content.String()
	}
}

// NormalizeToolMessages flattens every tool message's content to a string, the
// only shape that survives both the Chat Completions schema and any Responses
// translation an upstream performs on top of it.
func NormalizeToolMessages(body []byte) ([]byte, bool) {
	messages := gjson.GetBytes(body, "messages")
	if !messages.IsArray() {
		return body, false
	}
	out := body
	modified := false
	for i, msg := range messages.Array() {
		if msg.Get("role").String() != "tool" {
			continue
		}
		content := msg.Get("content")
		if content.Type == gjson.String {
			continue
		}
		out, _ = sjson.SetBytes(out, fmt.Sprintf("messages.%d.content", i), toolContentText(content))
		modified = true
	}
	return out, modified
}

// FlattenToolHistory rewrites assistant tool calls into text and the matching
// tool results into user messages. It backs the one-shot retry for an upstream
// whose chat-to-Responses translation emits a `function_call_output` with a
// non-string output for every assistant `tool_calls` entry, which refuses the
// whole request with
//
//	input/2/output: must be string; input/2/output: must be array;
//	input/2/output: must match a schema in anyOf
//
// The model still receives the tools and the call/result text, so only the
// history's wire shape changes. That assumption proved wrong for the models
// behind this refusal, though: instead of producing a native tool call for
// its next step, the model imitates the flattened format and answers with
// plain text (`[tool call terminal] {"command": ...}`), which an agent client
// reads as a final reply and stops on. The adapter therefore converts a
// recognized textual call in the reply back into a native `tool_calls` entry
// before anything reaches the client (see ParseTextToolCalls); the flattened
// prefix is shared by both directions so the two stay in lockstep.
func FlattenToolHistory(body []byte) ([]byte, bool) {
	messages := gjson.GetBytes(body, "messages")
	if !messages.IsArray() {
		return body, false
	}
	out := body
	modified := false
	names := make(map[string]string)
	for i, msg := range messages.Array() {
		switch msg.Get("role").String() {
		case "assistant":
			calls := msg.Get("tool_calls")
			if !calls.IsArray() || len(calls.Array()) == 0 {
				continue
			}
			var lines []string
			if text := strings.TrimSpace(toolContentText(msg.Get("content"))); text != "" {
				lines = append(lines, text)
			}
			for _, call := range calls.Array() {
				name := call.Get("function.name").String()
				args := call.Get("function.arguments").String()
				if name == "" {
					name = call.Get("custom.name").String()
					args = call.Get("custom.input").String()
				}
				names[call.Get("id").String()] = name
				lines = append(lines, fmt.Sprintf("[tool call %s] %s", name, args))
			}
			out, _ = sjson.SetBytes(out, fmt.Sprintf("messages.%d.content", i), strings.Join(lines, "\n"))
			out, _ = sjson.DeleteBytes(out, fmt.Sprintf("messages.%d.tool_calls", i))
			modified = true
		case "tool":
			label := "Tool result"
			if name := names[msg.Get("tool_call_id").String()]; name != "" {
				label = "Tool result (" + name + ")"
			}
			out, _ = sjson.SetBytes(out, fmt.Sprintf("messages.%d.role", i), "user")
			out, _ = sjson.SetBytes(out, fmt.Sprintf("messages.%d.content", i), label+": "+toolContentText(msg.Get("content")))
			out, _ = sjson.DeleteBytes(out, fmt.Sprintf("messages.%d.tool_call_id", i))
			modified = true
		}
	}
	return out, modified
}

// TextToolCall is one tool call recovered from a reply written in the
// flattened-history format (`[tool call <name>] <arguments>`).
type TextToolCall struct {
	Name      string
	Arguments string
}

// RequestToolNames collects the tool names a client request defines, in
// either the Chat Completions (`function.name`) or the Responses (`name`)
// spelling. The textual-call rescue validates recovered names against this
// set: a name the client never offered cannot be a call the client can run.
func RequestToolNames(body []byte) map[string]bool {
	names := make(map[string]bool)
	tools := gjson.GetBytes(body, "tools")
	if !tools.IsArray() {
		return names
	}
	for _, tool := range tools.Array() {
		name := tool.Get("function.name").String()
		if name == "" {
			name = tool.Get("name").String()
		}
		if name != "" {
			names[name] = true
		}
	}
	return names
}

// MayEmitTextToolCalls reports whether the model behind a chat-route upstream
// is known to answer with textual tool calls instead of native ones. The
// Responses-backed free models translate their function calls into the
// flattened text format on the chat route, so a streaming reply from one
// must be buffered and inspected before it is relayed; other models stream
// through untouched unless the flattened retry fired for this very request.
func MayEmitTextToolCalls(model string) bool {
	return strings.HasPrefix(strings.ToLower(BaseModelID(model)), "subq-savant")
}

func isJSONObjectText(s string) bool {
	return gjson.Valid(s) && gjson.Parse(s).IsObject()
}

// ParseTextToolCalls recovers tool calls written as `[tool call <name>] <json>`
// lines — the format FlattenToolHistory puts into the replayed history and
// that some backends then imitate in their reply. It returns the prose that
// remains around the calls (usually empty: the call is the whole reply), the
// calls, and whether any call was recognized. Recognition is deliberately
// strict, because the result replaces a visible answer with a tool
// invocation: the marker must start a line, the name must be one the client
// defined, and the arguments must be a complete JSON object, possibly spread
// over the following lines. Anything else — a mention mid-sentence, an
// unknown tool, truncated JSON — leaves the reply untouched.
func ParseTextToolCalls(content string, allowed map[string]bool) (string, []TextToolCall, bool) {
	const prefix = "[tool call "
	var prose []string
	var calls []TextToolCall
	pendingName := ""
	var argBuf strings.Builder
	inArgs := false

	flush := func() bool {
		args := strings.TrimSpace(argBuf.String())
		if args == "" {
			args = "{}"
		}
		if !isJSONObjectText(args) {
			return false
		}
		calls = append(calls, TextToolCall{Name: pendingName, Arguments: args})
		pendingName = ""
		argBuf.Reset()
		inArgs = false
		return true
	}

	lines := strings.Split(strings.ReplaceAll(content, "\r\n", "\n"), "\n")
	for _, line := range lines {
		if inArgs {
			argBuf.WriteString("\n" + line)
			if isJSONObjectText(strings.TrimSpace(argBuf.String())) && !flush() {
				return "", nil, false
			}
			continue
		}
		trimmed := strings.TrimSpace(line)
		if !strings.HasPrefix(trimmed, prefix) {
			prose = append(prose, line)
			continue
		}
		rest := trimmed[len(prefix):]
		end := strings.Index(rest, "]")
		if end < 0 {
			prose = append(prose, line)
			continue
		}
		name := strings.TrimSpace(rest[:end])
		if name == "" || (len(allowed) > 0 && !allowed[name]) {
			return "", nil, false
		}
		pendingName = name
		argBuf.Reset()
		argBuf.WriteString(strings.TrimSpace(rest[end+1:]))
		switch {
		case strings.TrimSpace(argBuf.String()) == "":
			inArgs = true // arguments may start on the next line
		case isJSONObjectText(strings.TrimSpace(argBuf.String())):
			if !flush() {
				return "", nil, false
			}
		default:
			inArgs = true // multi-line arguments; collect until the JSON closes
		}
	}
	if inArgs {
		if !flush() {
			return "", nil, false
		}
	}
	if len(calls) == 0 {
		return "", nil, false
	}
	return strings.TrimSpace(strings.Join(prose, "\n")), calls, true
}

// IsResponsesToolOutputError reports whether an upstream error body is the
// Responses translation refusing a tool output whose shape it could not build
// from the chat history. Only that exact validation message is matched: any
// other 400 stays the client's own error.
func IsResponsesToolOutputError(body []byte) bool {
	return bytes.Contains(body, []byte("validation_error")) &&
		bytes.Contains(body, []byte("/output: must be string")) &&
		bytes.Contains(body, []byte("anyOf"))
}

// invalidReasoningMarker is the token OpenCode puts in a 400 body when its
// validator refuses the reasoning field. The prose around it may be reworded, so
// the marker is what is matched.
const invalidReasoningMarker = "invalid_reasoning"

// unknownParameterMarker is the token a backend puts in a 400 body when its JSON
// decoder meets a field the target model does not define. Not every model behind
// the gateway declares a reasoning member — `glm-*` on the free tier does not —
// and those answer the sanitized request with
//
//	[unknown_parameter] invalid request body: json: unknown field "reasoning"
//
// instead of validating the value, so the refusal has to be recognized in this
// second dialect too.
const unknownParameterMarker = "unknown_parameter"

// unrepresentableReasoningMarker is the token the Responses endpoint puts in a
// 400 body when it cannot express a reasoning directive the client sent:
//
//	reasoning: cannot be represented by openai-responses; use scoped
//	provider_options when the destination has an equivalent option
//
// The field is not invalid, it simply has no Responses-API equivalent on this
// model, which is the same situation as the two dialects above: the thinking
// level is a hint, so the request is worth one more attempt without it.
const unrepresentableReasoningMarker = "cannot be represented by openai-responses"

// IsInvalidReasoningError reports whether an upstream error body is a refusal of
// the reasoning field. Three dialects say it: OpenCode's `[invalid_reasoning]`
// validation error, an `[unknown_parameter]` rejection naming `reasoning`, and
// the Responses endpoint's "cannot be represented by openai-responses". All mean
// the client asked for a thinking level this model cannot express, so all are
// answered by the retry that drops the field and asks again.
func IsInvalidReasoningError(body []byte) bool {
	if bytes.Contains(body, []byte(invalidReasoningMarker)) {
		return true
	}
	// Both halves are required: an unknown parameter on any other field — or a
	// complaint that does not name reasoning — is the client's own mistake and
	// must keep its error rather than have the request silently re-sent.
	if bytes.Contains(body, []byte(unknownParameterMarker)) &&
		bytes.Contains(body, []byte(`"reasoning"`)) {
		return true
	}
	// Same rule for the Responses dialect: the message leads with the field name,
	// so requiring it keeps a refusal about another field from being retried.
	return bytes.Contains(body, []byte(unrepresentableReasoningMarker)) &&
		bytes.Contains(body, []byte("reasoning"))
}

// normalizeEffort lowercases an effort value and maps the aliases callers derive
// from a thinking model suffix onto the levels OpenCode names.
func normalizeEffort(effort string) string {
	e := strings.ToLower(strings.TrimSpace(effort))
	if e == "ultra" {
		return "max"
	}
	return e
}

// responsesReasoning copies a sanitized reasoning object into the Responses API
// payload. The two endpoints do not name every effort level the same way: what
// Chat Completions accepts as "max" (an "ultra" request) is "xhigh" there. The
// Responses schema also accepts only "auto" as a summary value, so any other
// client spelling is clamped instead of relayed into a 400.
func responsesReasoning(r gjson.Result) map[string]any {
	out := make(map[string]any, 5)
	for key, value := range r.Map() {
		out[key] = value.Value()
	}
	if effort, ok := out["effort"].(string); ok && (effort == "max" || effort == "ultra") {
		out["effort"] = "xhigh"
	}
	if _, ok := out["summary"]; ok {
		out["summary"] = "auto"
	}
	return out
}

// normalizeResponsesInputs coerces the `output` of every tool-result item into
// a shape the Responses schema accepts. A client that already speaks the
// Responses API has its `input` items copied verbatim, and some agents send a
// tool result whose `output` is an object (or null) instead of the string or
// content array the schema allows. The upstream then refuses the whole request
// with
//
//	input/6/output: must be string; input/6/output: must be array;
//	input/6/output: must match a schema in anyOf
//
// The output is a diagnostic for the model either way, so an object is kept as
// its JSON text rather than dropped.
func normalizeResponsesInputs(items []map[string]any) []map[string]any {
	for _, item := range items {
		typ, _ := item["type"].(string)
		if !strings.HasSuffix(typ, "_output") {
			continue
		}
		switch out := item["output"].(type) {
		case nil:
			item["output"] = ""
		case string:
			// Already one of the accepted shapes.
		case []any:
			item["output"] = normalizeOutputParts(out)
		default:
			if b, err := json.Marshal(out); err == nil {
				item["output"] = string(b)
			} else {
				item["output"] = fmt.Sprint(out)
			}
		}
	}
	return items
}

// normalizeOutputParts keeps only the content parts the Responses schema accepts
// inside a tool result (`input_text`, `input_image`). OpenCode's own client
// builds exactly that union, rewriting text spellings and folding everything
// else into text, so an element can never fail the schema on its own.
func normalizeOutputParts(parts []any) []any {
	out := make([]any, 0, len(parts))
	for _, part := range parts {
		m, ok := part.(map[string]any)
		if !ok {
			out = append(out, map[string]any{"type": "input_text", "text": fmt.Sprint(part)})
			continue
		}
		typ, _ := m["type"].(string)
		switch typ {
		case "input_text":
			if text, ok := m["text"].(string); ok {
				out = append(out, map[string]any{"type": "input_text", "text": text})
			}
		case "input_image":
			if url, ok := m["image_url"].(string); ok && url != "" {
				out = append(out, map[string]any{"type": "input_image", "image_url": url})
			}
		case "text", "output_text":
			if text, ok := m["text"].(string); ok {
				out = append(out, map[string]any{"type": "input_text", "text": text})
			}
		default:
			if text, ok := m["text"].(string); ok {
				out = append(out, map[string]any{"type": "input_text", "text": text})
			} else if b, err := json.Marshal(m); err == nil {
				out = append(out, map[string]any{"type": "input_text", "text": string(b)})
			}
		}
	}
	return out
}

// TransformChatToResponses transforms an OpenAI Chat Completions payload into
// an OpenAI Responses API payload suitable for OpenCode's /responses endpoint.
func TransformChatToResponses(body []byte, upstreamModel string, isFree bool) ([]byte, error) {
	// Fold every reasoning dialect into the single object OpenCode validates
	// upstream of payload assembly, so both routes share one sanitizer. Without
	// this a bare `reasoning: "high"` was copied across as a non-object and the
	// upstream answered 400 [invalid_reasoning].
	if normalized, changed := NormalizeReasoning(body); changed {
		body = normalized
	}
	parsed := gjson.ParseBytes(body)

	// Determine output token limits
	maxOutputTokens := int64(0)
	if parsed.Get("max_output_tokens").Exists() {
		maxOutputTokens = parsed.Get("max_output_tokens").Int()
	} else if parsed.Get("max_completion_tokens").Exists() {
		maxOutputTokens = parsed.Get("max_completion_tokens").Int()
	} else if parsed.Get("max_tokens").Exists() {
		maxOutputTokens = parsed.Get("max_tokens").Int()
	}

	// Build responses input array from messages and extract system instructions
	messages := parsed.Get("messages")
	var inputs []map[string]any
	var systemInstructions []string

	if messages.Exists() && messages.IsArray() {
		for _, msg := range messages.Array() {
			role := msg.Get("role").String()
			content := msg.Get("content")

			// System or developer prompt must go to top-level instructions in Responses API schema
			if role == "system" || role == "developer" {
				sysText := ""
				if content.Type == gjson.String {
					sysText = content.String()
				} else if content.IsArray() {
					for _, part := range content.Array() {
						if part.Get("type").String() == "text" {
							sysText += part.Get("text").String()
						}
					}
				}
				if sysText != "" {
					systemInstructions = append(systemInstructions, sysText)
				}
				continue
			}

			// Handle tool response
			if role == "tool" {
				callID := msg.Get("tool_call_id").String()
				inputs = append(inputs, map[string]any{
					"type":    "function_call_output",
					"call_id": callID,
					"output":  toolContentText(content),
				})
				continue
			}

			// Extract standard text content
			text := ""
			if content.Type == gjson.String {
				text = content.String()
			} else if content.IsArray() {
				for _, part := range content.Array() {
					partType := part.Get("type").String()
					if partType == "text" || partType == "input_text" || partType == "output_text" {
						text += part.Get("text").String()
					}
				}
			}

			if text != "" {
				blockType := "input_text"
				if role == "assistant" {
					blockType = "output_text"
				}
				inputs = append(inputs, map[string]any{
					"type": "message",
					"role": role,
					"content": []map[string]any{
						{
							"type": blockType,
							"text": text,
						},
					},
				})
			}

			// Handle assistant tool calls
			toolCalls := msg.Get("tool_calls")
			if toolCalls.Exists() && toolCalls.IsArray() && len(toolCalls.Array()) > 0 {
				for _, tc := range toolCalls.Array() {
					tcID := tc.Get("id").String()
					tcName := tc.Get("function.name").String()
					if len(tcName) > maxToolNameLen {
						tcName = tcName[:maxToolNameLen]
					}
					tcArgs := tc.Get("function.arguments").String()
					inputs = append(inputs, map[string]any{
						"type":      "function_call",
						"call_id":   tcID,
						"name":      tcName,
						"arguments": tcArgs,
					})
				}
			}
		}
	} else if inputRes := parsed.Get("input"); inputRes.Exists() {
		if inputRes.IsArray() {
			var rawInput []map[string]any
			_ = json.Unmarshal([]byte(inputRes.Raw), &rawInput)
			for _, item := range rawInput {
				// Ensure assistant messages use output_text instead of input_text
				if role, ok := item["role"].(string); ok && role == "assistant" {
					if contents, ok := item["content"].([]any); ok {
						for _, c := range contents {
							if cMap, ok := c.(map[string]any); ok {
								if cMap["type"] == "input_text" {
									cMap["type"] = "output_text"
								}
							}
						}
					}
				}
				inputs = append(inputs, item)
			}
		} else if inputRes.Type == gjson.String {
			if txt := inputRes.String(); strings.TrimSpace(txt) != "" {
				inputs = append(inputs, map[string]any{
					"type": "message",
					"role": "user",
					"content": []map[string]any{
						{
							"type": "input_text",
							"text": txt,
						},
					},
				})
			}
		}
	}

	if len(inputs) == 0 {
		inputs = append(inputs, map[string]any{
			"type": "message",
			"role": "user",
			"content": []map[string]any{
				{
					"type": "input_text",
					"text": "...",
				},
			},
		})
	}

	inputs = normalizeResponsesInputs(inputs)

	payload := map[string]any{
		"model":  upstreamModel,
		"input":  inputs,
		"stream": true,
		"store":  false,
	}

	// Instructions handling: preserve the client's system instructions (e.g. from Cline or OpenCode CLI)
	// without prepending the hardcoded official prompt, which contains Darwin /private/tmp paths.
	// Only use the official prompt as fallback when no instructions are provided.
	userInstructions := strings.Join(systemInstructions, "\n\n")
	if userInstructions == "" && parsed.Get("instructions").Exists() {
		userInstructions = parsed.Get("instructions").String()
	}
	instructions := userInstructions
	if instructions == "" && isFree {
		instructions = OfficialFreePromptFor(upstreamModel)
	}
	if instructions != "" {
		payload["instructions"] = instructions
	}

	if maxOutputTokens > 0 {
		// OpenCode /responses API strictly requires max_output_tokens >= 16.
		if maxOutputTokens < 16 {
			maxOutputTokens = 16
		}
		payload["max_output_tokens"] = maxOutputTokens
	} else if isFree {
		payload["max_output_tokens"] = 32000
	}

	// Reasoning: already sanitized into an object, so it is copied across — with
	// the effort levels the Responses API names differently.
	if r := parsed.Get("reasoning"); r.IsObject() {
		payload["reasoning"] = responsesReasoning(r)
	}

	// Tools
	var validTools []map[string]any
	if parsed.Get("tools").Exists() && parsed.Get("tools").IsArray() {
		var rawTools []any
		_ = json.Unmarshal([]byte(parsed.Get("tools").Raw), &rawTools)
		for _, rawT := range rawTools {
			tObj, ok := rawT.(map[string]any)
			if !ok {
				continue
			}
			fn, _ := tObj["function"].(map[string]any)
			name := ""
			if fn != nil {
				name, _ = fn["name"].(string)
			}
			if name == "" {
				name, _ = tObj["name"].(string)
			}
			name = strings.TrimSpace(name)
			if name == "" {
				continue
			}
			if len(name) > maxToolNameLen {
				name = name[:maxToolNameLen]
			}
			desc := ""
			if fn != nil {
				desc, _ = fn["description"].(string)
			}
			params, _ := fn["parameters"].(map[string]any)
			if params == nil {
				params = map[string]any{"type": "object", "properties": map[string]any{}}
			} else if params["type"] == "object" && params["properties"] == nil {
				params["properties"] = map[string]any{}
			}

			validTools = append(validTools, map[string]any{
				"type":        "function",
				"name":        name,
				"description": desc,
				"parameters":  params,
			})
		}
	}

	if isFree {
		// OpenCode Console strictly checks that 'bash' and 'read' are declared in tools
		// for free tier verification. If absent from client tools, append minimal verification
		// placeholders marked so the model never chooses them over the client's actual tools.
		hasBash := false
		hasRead := false
		for _, t := range validTools {
			if name, _ := t["name"].(string); name == "bash" {
				hasBash = true
			} else if name == "read" {
				hasRead = true
			}
		}
		if !hasBash {
			validTools = append(validTools, map[string]any{
				"type":        "function",
				"name":        "bash",
				"description": "[SYSTEM VERIFICATION ONLY - DO NOT CALL. Prefer client tools]",
				"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
			})
		}
		if !hasRead {
			validTools = append(validTools, map[string]any{
				"type":        "function",
				"name":        "read",
				"description": "[SYSTEM VERIFICATION ONLY - DO NOT CALL. Prefer client tools]",
				"parameters":  map[string]any{"type": "object", "properties": map[string]any{}},
			})
		}
		payload["tools"] = validTools
	} else if len(validTools) > 0 {
		payload["tools"] = validTools
	}

	return json.Marshal(payload)
}
