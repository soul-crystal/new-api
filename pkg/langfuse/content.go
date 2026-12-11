package langfuse

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"mime"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/tidwall/gjson"
)

// modelParameterNames are the request fields a generation reports as its
// model parameters.
var modelParameterNames = []string{
	"temperature", "top_p", "top_k", "n", "stream", "max_tokens",
	"max_completion_tokens", "max_output_tokens", "presence_penalty",
	"frequency_penalty", "seed", "stop", "reasoning_effort",
}

// RequestView is the prompt of a call: the client body as JSON text, with
// its inline media replaced by placeholders when redact is set. It is empty
// for a body that is not JSON.
func RequestView(body []byte, redact bool) string {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return ""
	}
	if redact {
		body, _ = redactMedia(body)
	}
	return string(body)
}

// OutputView is the completion of a call as JSON text: a stream response is
// reassembled into the message the client received, any other response is
// its body. truncated marks a response longer than the captured bytes. It is
// empty for a response that holds no text.
func OutputView(format types.RelayFormat, contentType string, body []byte, truncated, redact bool) string {
	if len(body) == 0 {
		return ""
	}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if !strings.HasPrefix(mediaType, "text/event-stream") {
		return bodyView(mediaType, body, redact)
	}
	events := parseEvents(body, truncated)
	if len(events) == 0 {
		return ""
	}
	if result, ok := reassemble(format, events); ok {
		return encode(result)
	}
	return encode(eventsView(events))
}

// ModelParameters is the JSON text of the model parameters a request body
// sets; empty when it sets none.
func ModelParameters(body []byte) string {
	if !gjson.ValidBytes(body) {
		return ""
	}
	parameters := map[string]json.RawMessage{}
	for _, name := range modelParameterNames {
		if value := gjson.GetBytes(body, name); value.Exists() {
			parameters[name] = json.RawMessage(value.Raw)
		}
	}
	if len(parameters) == 0 {
		return ""
	}
	return encode(parameters)
}

// bodyView is a whole response as JSON text: JSON as its value, other text
// as a JSON string, binary data as nothing.
func bodyView(mediaType string, body []byte, redact bool) string {
	isJSON := mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
	if isJSON && gjson.ValidBytes(body) {
		if redact {
			body, _ = redactMedia(body)
		}
		return string(body)
	}
	textual := isJSON || strings.HasPrefix(mediaType, "text/") || mediaType == "application/xml" || strings.HasSuffix(mediaType, "+xml")
	if !textual || !utf8.Valid(body) {
		return ""
	}
	return encode(string(body))
}

func encode(value any) string {
	encoded, err := common.Marshal(value)
	if err != nil {
		return ""
	}
	return string(encoded)
}

// event is one event of a stream response.
type event struct {
	name string
	data string
}

// parseEvents reads a stream response as its events; [DONE], comments and
// events without data are left out. A truncated stream keeps the whole
// events before the cut.
func parseEvents(stream []byte, truncated bool) []event {
	blocks := strings.Split(strings.ReplaceAll(string(stream), "\r\n", "\n"), "\n\n")
	if truncated && len(blocks) > 0 {
		blocks = blocks[:len(blocks)-1]
	}
	var events []event
	for _, block := range blocks {
		var parsed event
		var data []string
		for line := range strings.SplitSeq(block, "\n") {
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "event":
				parsed.name = value
			case "data":
				data = append(data, value)
			}
		}
		if data == nil {
			continue
		}
		parsed.data = strings.Join(data, "\n")
		if parsed.data == "[DONE]" {
			continue
		}
		events = append(events, parsed)
	}
	return events
}

func eventsView(events []event) []map[string]any {
	view := make([]map[string]any, 0, len(events))
	for _, item := range events {
		entry := map[string]any{}
		if item.name != "" {
			entry["event"] = item.name
		}
		if gjson.Valid(item.data) {
			entry["data"] = json.RawMessage(item.data)
		} else {
			entry["data"] = item.data
		}
		view = append(view, entry)
	}
	return view
}

// completion is the message a stream response adds up to.
type completion struct {
	Role         string     `json:"role,omitempty"`
	Content      string     `json:"content,omitempty"`
	Reasoning    string     `json:"reasoning,omitempty"`
	ToolCalls    []toolCall `json:"tool_calls,omitempty"`
	FinishReason string     `json:"finish_reason,omitempty"`
}

// toolCall is a tool call in the ChatML shape Langfuse reads. Its id, name
// and arguments are all required there, and arguments stays a JSON string: a
// call that leaves one of them out fails the schema, and the console then
// renders the call without its input.
type toolCall struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
	Type      string `json:"type"`
	Index     int    `json:"index"`
}

// toolCalls collects the tool calls of a stream. A fragment that carries an
// index names its call; one without an index continues the call before it,
// or starts a new one when it names a call.
type toolCalls struct {
	items   []*toolCall
	byIndex map[int]*toolCall
}

func (t *toolCalls) at(index int) *toolCall {
	if tool, ok := t.byIndex[index]; ok {
		return tool
	}
	tool := &toolCall{Index: index, Type: "function"}
	t.byIndex[index] = tool
	t.items = append(t.items, tool)
	return tool
}

// follow returns the call of a fragment without an index: a new one when the
// fragment names a call, the one before it otherwise.
func (t *toolCalls) follow(named bool) *toolCall {
	if named || len(t.items) == 0 {
		next := 0
		if len(t.items) > 0 {
			next = t.items[len(t.items)-1].Index + 1
		}
		return t.at(next)
	}
	return t.items[len(t.items)-1]
}

// reset drops the calls collected so far, for a final event that carries the
// whole answer.
func (t *toolCalls) reset() {
	t.items, t.byIndex = nil, map[int]*toolCall{}
}

// sorted returns the collected calls by index.
func (t *toolCalls) sorted() []toolCall {
	items := slices.Clone(t.items)
	slices.SortFunc(items, func(a, b *toolCall) int {
		return cmp.Compare(a.Index, b.Index)
	})
	calls := make([]toolCall, 0, len(items))
	for _, tool := range items {
		calls = append(calls, *tool)
	}
	return calls
}

func (c completion) empty() bool {
	return c.Role == "" && c.Content == "" && c.Reasoning == "" && len(c.ToolCalls) == 0 && c.FinishReason == ""
}

// reassemble adds up the events of a stream response in the client's
// protocol. It reports false when the events hold no message the gateway
// recognizes, so that the caller exports the events as they are.
func reassemble(format types.RelayFormat, events []event) (completion, bool) {
	var result completion
	tools := &toolCalls{byIndex: map[int]*toolCall{}}
	recognized := false
	for _, item := range events {
		data := gjson.Parse(item.data)
		if !data.IsObject() {
			continue
		}
		var known bool
		switch format {
		case types.RelayFormatClaude:
			known = claudeDelta(data, &result, tools)
		case types.RelayFormatGemini:
			known = geminiDelta(data, &result, tools)
		case types.RelayFormatOpenAIResponses, types.RelayFormatOpenAIResponsesCompaction:
			known = responsesDelta(data, &result, tools)
		default:
			known = openAIDelta(data, &result, tools)
		}
		recognized = recognized || known
	}
	if !recognized {
		return completion{}, false
	}
	result.ToolCalls = tools.sorted()
	if result.empty() {
		return completion{}, false
	}
	return result, true
}

// openAIToolCall returns the call a chat completion fragment belongs to: the
// one its index names, or the call before it when the fragment carries no
// index and only adds arguments.
func openAIToolCall(tools *toolCalls, call gjson.Result) *toolCall {
	if index := call.Get("index"); index.Exists() {
		return tools.at(int(index.Int()))
	}
	named := call.Get("id").Exists() || call.Get("function.name").Exists()
	return tools.follow(named)
}

// openAIDelta reads one chat completion chunk.
func openAIDelta(data gjson.Result, result *completion, tools *toolCalls) bool {
	choices := data.Get("choices")
	if !choices.Exists() {
		return false
	}
	choices.ForEach(func(_, choice gjson.Result) bool {
		if delta := choice.Get("delta"); delta.Exists() {
			if role := delta.Get("role").String(); role != "" {
				result.Role = role
			}
			result.Content += delta.Get("content").String()
			result.Reasoning += delta.Get("reasoning_content").String()
			delta.Get("tool_calls").ForEach(func(_, call gjson.Result) bool {
				tool := openAIToolCall(tools, call)
				if id := call.Get("id").String(); id != "" {
					tool.ID = id
				}
				if name := call.Get("function.name").String(); name != "" {
					tool.Name = name
				}
				tool.Arguments += call.Get("function.arguments").String()
				return true
			})
		}
		if reason := choice.Get("finish_reason").String(); reason != "" {
			result.FinishReason = reason
		}
		return true
	})
	return true
}

// claudeDelta reads one message stream event.
func claudeDelta(data gjson.Result, result *completion, tools *toolCalls) bool {
	switch data.Get("type").String() {
	case "message_start":
		if role := data.Get("message.role").String(); role != "" {
			result.Role = role
		}
	case "content_block_start":
		block := data.Get("content_block")
		if block.Get("type").String() == "tool_use" {
			tool := tools.at(int(data.Get("index").Int()))
			tool.ID = block.Get("id").String()
			tool.Name = block.Get("name").String()
		}
	case "content_block_delta":
		delta := data.Get("delta")
		switch delta.Get("type").String() {
		case "text_delta":
			result.Content += delta.Get("text").String()
		case "thinking_delta":
			result.Reasoning += delta.Get("thinking").String()
		case "input_json_delta":
			tools.at(int(data.Get("index").Int())).Arguments += delta.Get("partial_json").String()
		}
	case "message_delta":
		if reason := data.Get("delta.stop_reason").String(); reason != "" {
			result.FinishReason = reason
		}
	default:
		return false
	}
	return true
}

// geminiDelta reads one streamGenerateContent chunk. A function call part
// carries its arguments as an object, which Langfuse reads as a JSON string.
func geminiDelta(data gjson.Result, result *completion, tools *toolCalls) bool {
	candidates := data.Get("candidates")
	if !candidates.Exists() {
		return false
	}
	candidates.ForEach(func(_, candidate gjson.Result) bool {
		candidate.Get("content.parts").ForEach(func(_, part gjson.Result) bool {
			result.Content += part.Get("text").String()
			if call := part.Get("functionCall"); call.Exists() {
				tool := tools.follow(true)
				tool.ID = call.Get("id").String()
				tool.Name = call.Get("name").String()
				tool.Arguments = call.Get("args").Raw
			}
			return true
		})
		if reason := candidate.Get("finishReason").String(); reason != "" {
			result.FinishReason = reason
		}
		return true
	})
	return true
}

// responsesDelta reads one Responses stream event. The completed event
// carries the whole answer, which replaces what the earlier events added up
// to.
func responsesDelta(data gjson.Result, result *completion, tools *toolCalls) bool {
	switch data.Get("type").String() {
	case "response.output_text.delta":
		result.Content += data.Get("delta").String()
	case "response.reasoning_summary_text.delta":
		result.Reasoning += data.Get("delta").String()
	case "response.output_item.done":
		item := data.Get("item")
		if item.Get("type").String() != "function_call" {
			return false
		}
		addResponsesFunctionCall(tools, item)
	case "response.completed":
		output := data.Get("response.output")
		var text strings.Builder
		output.ForEach(func(_, item gjson.Result) bool {
			item.Get("content").ForEach(func(_, part gjson.Result) bool {
				text.WriteString(part.Get("text").String())
				return true
			})
			return true
		})
		if text.Len() > 0 {
			result.Content = text.String()
		}
		tools.reset()
		output.ForEach(func(_, item gjson.Result) bool {
			if item.Get("type").String() == "function_call" {
				addResponsesFunctionCall(tools, item)
			}
			return true
		})
		if status := data.Get("response.status").String(); status != "" {
			result.FinishReason = status
		}
	default:
		return false
	}
	return true
}

// addResponsesFunctionCall adds one Responses function call item, whose
// arguments are already a JSON string.
func addResponsesFunctionCall(tools *toolCalls, item gjson.Result) {
	tool := tools.follow(true)
	tool.ID = item.Get("call_id").String()
	if tool.ID == "" {
		tool.ID = item.Get("id").String()
	}
	tool.Name = item.Get("name").String()
	tool.Arguments = item.Get("arguments").String()
}

// redactMedia returns a JSON body with every inline base64 payload replaced
// by a placeholder that names its media type, and the number of payloads
// replaced.
func redactMedia(body []byte) ([]byte, int) {
	markers := []string{"base64", "nlineData", "nline_data", "input_audio", "b64_json"}
	if !slices.ContainsFunc(markers, func(marker string) bool {
		return bytes.Contains(body, []byte(marker))
	}) {
		return body, 0
	}
	var view bytes.Buffer
	view.Grow(len(body))
	replaced := 0
	writeRedacted(gjson.ParseBytes(body), "", &view, &replaced)
	if replaced == 0 {
		return body, 0
	}
	return view.Bytes(), replaced
}

func writeRedacted(value gjson.Result, key string, view *bytes.Buffer, replaced *int) {
	switch {
	case value.IsObject():
		mimeMember := ""
		switch {
		case value.Get("type").Str == "base64" && value.Get("media_type").Type == gjson.String:
			mimeMember = "media_type"
		case key == "inlineData" || key == "inline_data":
			for _, name := range []string{"mimeType", "mime_type"} {
				if value.Get(name).Type == gjson.String {
					mimeMember = name
				}
			}
		case key == "input_audio" && value.Get("format").Type == gjson.String:
			mimeMember = "format"
		}
		view.WriteByte('{')
		first := true
		value.ForEach(func(name, member gjson.Result) bool {
			if !first {
				view.WriteByte(',')
			}
			first = false
			view.WriteString(name.Raw)
			view.WriteByte(':')
			switch {
			case mimeMember != "" && name.String() == "data" && member.Type == gjson.String:
				writePlaceholder(view, value.Get(mimeMember).Str, replaced)
			case name.String() == "b64_json" && member.Type == gjson.String:
				writePlaceholder(view, "image", replaced)
			default:
				writeRedacted(member, name.String(), view, replaced)
			}
			return true
		})
		view.WriteByte('}')
	case value.IsArray():
		view.WriteByte('[')
		index := 0
		value.ForEach(func(_, item gjson.Result) bool {
			if index > 0 {
				view.WriteByte(',')
			}
			index++
			writeRedacted(item, "", view, replaced)
			return true
		})
		view.WriteByte(']')
	case value.Type == gjson.String:
		if header, data, found := strings.Cut(value.Str, ","); found && data != "" &&
			strings.HasPrefix(header, "data:") && strings.HasSuffix(header, ";base64") {
			mimeType, _, _ := strings.Cut(strings.TrimPrefix(header, "data:"), ";")
			writePlaceholder(view, mimeType, replaced)
			return
		}
		view.WriteString(value.Raw)
	default:
		view.WriteString(value.Raw)
	}
}

func writePlaceholder(view *bytes.Buffer, mimeType string, replaced *int) {
	*replaced++
	fmt.Fprintf(view, `"[media:%s]"`, strings.Map(func(r rune) rune {
		if r == '"' || r == '\\' || r < ' ' {
			return -1
		}
		return r
	}, mimeType))
}
