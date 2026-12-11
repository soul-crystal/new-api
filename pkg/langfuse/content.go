package langfuse

import (
	"bytes"
	"cmp"
	"encoding/json"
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

// MediaInfo is the inline media a redaction removed from a body.
type MediaInfo struct {
	Count int
	Bytes int
}

// RequestView is the prompt of a call: the client body as JSON text, without
// the parts that carry inline media when redact is set. It is empty for a
// body that is not JSON.
func RequestView(body []byte, redact bool) (string, MediaInfo) {
	if len(body) == 0 || !gjson.ValidBytes(body) {
		return "", MediaInfo{}
	}
	if redact {
		redacted, info := redactMedia(body)
		return string(redacted), info
	}
	return string(body), MediaInfo{}
}

// OutputView is the completion of a call as JSON text: a stream response is
// reassembled into the message the client received, any other response is
// its body. truncated marks a response longer than the captured bytes. It is
// empty for a response that holds no text.
func OutputView(format types.RelayFormat, contentType string, body []byte, truncated, redact bool) (string, MediaInfo) {
	if len(body) == 0 {
		return "", MediaInfo{}
	}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if !strings.HasPrefix(mediaType, "text/event-stream") {
		return bodyView(mediaType, body, redact)
	}
	events := parseEvents(body, truncated)
	if len(events) == 0 {
		return "", MediaInfo{}
	}
	if result, ok := reassemble(format, events); ok {
		return encode(result), MediaInfo{}
	}
	return redactedJSON(encode(eventsView(events)), redact)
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
func bodyView(mediaType string, body []byte, redact bool) (string, MediaInfo) {
	isJSON := mediaType == "application/json" || strings.HasSuffix(mediaType, "+json")
	if isJSON && gjson.ValidBytes(body) {
		return redactedJSON(string(body), redact)
	}
	textual := isJSON || strings.HasPrefix(mediaType, "text/") || mediaType == "application/xml" || strings.HasSuffix(mediaType, "+xml")
	if !textual || !utf8.Valid(body) {
		return "", MediaInfo{}
	}
	return encode(string(body)), MediaInfo{}
}

// redactedJSON drops the inline media of an encoded JSON value.
func redactedJSON(encoded string, redact bool) (string, MediaInfo) {
	if !redact || encoded == "" {
		return encoded, MediaInfo{}
	}
	body, info := redactMedia([]byte(encoded))
	return string(body), info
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

// mediaPayloadMembers are the members that hold an inline media payload.
var mediaPayloadMembers = map[string]bool{
	"url": true, "data": true, "b64_json": true, "file_data": true,
	"image_url": true, "imageUrl": true,
}

// mediaWrapperMembers are the members whose object wraps an inline media
// payload: a chat image part, a Claude source, a Gemini inline data part, a
// chat audio part or a file part.
var mediaWrapperMembers = map[string]bool{
	"image_url": true, "imageUrl": true, "source": true,
	"inlineData": true, "inline_data": true, "input_audio": true, "file": true,
}

// mimeMembers name the sibling that declares the media type of a data member.
var mimeMembers = []string{"media_type", "mimeType", "mime_type", "format"}

// redactMedia returns a JSON body without the parts that carry an inline
// media payload, and what it removed. Langfuse reads a media field as a URL,
// a media reference or a base64 data URL, so a part left with a placeholder
// fails its check and renders as undefined; dropping the part keeps the rest
// of the body readable.
func redactMedia(body []byte) ([]byte, MediaInfo) {
	markers := []string{"base64", "nlineData", "nline_data", "input_audio", "b64_json"}
	if !slices.ContainsFunc(markers, func(marker string) bool {
		return bytes.Contains(body, []byte(marker))
	}) {
		return body, MediaInfo{}
	}
	var view bytes.Buffer
	view.Grow(len(body))
	var info MediaInfo
	if !writeRedacted(gjson.ParseBytes(body), &view, &info) {
		// The whole body is one media part: nothing of it is left to show.
		return []byte("{}"), info
	}
	if info.Count == 0 {
		return body, MediaInfo{}
	}
	return view.Bytes(), info
}

// writeRedacted writes value without the parts that carry an inline media
// payload; it reports whether the value itself is kept.
func writeRedacted(value gjson.Result, view *bytes.Buffer, info *MediaInfo) bool {
	switch {
	case value.IsObject():
		if size, count := objectMedia(value); count > 0 {
			info.Count += count
			info.Bytes += size
			return false
		}
		view.WriteByte('{')
		first := true
		value.ForEach(func(name, member gjson.Result) bool {
			var memberView bytes.Buffer
			if !writeRedacted(member, &memberView, info) {
				return true
			}
			if !first {
				view.WriteByte(',')
			}
			first = false
			view.WriteString(name.Raw)
			view.WriteByte(':')
			view.Write(memberView.Bytes())
			return true
		})
		view.WriteByte('}')
		return true
	case value.IsArray():
		view.WriteByte('[')
		index := 0
		value.ForEach(func(_, item gjson.Result) bool {
			var itemView bytes.Buffer
			if writeRedacted(item, &itemView, info) {
				if index > 0 {
					view.WriteByte(',')
				}
				index++
				view.Write(itemView.Bytes())
			}
			return true
		})
		view.WriteByte(']')
		return true
	case value.Type == gjson.String:
		if size, ok := dataURLSize(value.Str); ok {
			info.Count++
			info.Bytes += size
			return false
		}
		view.WriteString(value.Raw)
		return true
	default:
		view.WriteString(value.Raw)
		return true
	}
}

// objectMedia returns the size and the number of the inline media payloads
// an object carries itself, or through a member that wraps one. It stays
// shallow on purpose: a message keeps its text, and only the media part
// inside it goes.
func objectMedia(value gjson.Result) (size, count int) {
	value.ForEach(func(name, member gjson.Result) bool {
		memberName := name.String()
		switch {
		case member.Type == gjson.String && mediaPayloadMembers[memberName]:
			if payload, ok := mediaPayloadSize(memberName, member.Str, value); ok {
				size += payload
				count++
			}
		case member.IsObject() && mediaWrapperMembers[memberName]:
			if wrappedSize, wrappedCount := objectMedia(member); wrappedCount > 0 {
				size += wrappedSize
				count += wrappedCount
			}
		}
		return true
	})
	return size, count
}

// mediaPayloadSize returns the decoded size of the media payload a member
// holds; a data member counts only next to a sibling that declares its type.
func mediaPayloadSize(name, payload string, parent gjson.Result) (int, bool) {
	if size, ok := dataURLSize(payload); ok {
		return size, true
	}
	if name == "b64_json" || name == "file_data" {
		return base64Size(payload), true
	}
	if name == "data" && hasMimeMember(parent) {
		return base64Size(payload), true
	}
	return 0, false
}

func hasMimeMember(value gjson.Result) bool {
	if value.Get("type").Str == "base64" {
		return true
	}
	for _, name := range mimeMembers {
		if value.Get(name).Type == gjson.String {
			return true
		}
	}
	return false
}

// dataURLSize returns the decoded size of a base64 data URL.
func dataURLSize(value string) (int, bool) {
	header, payload, found := strings.Cut(value, ",")
	if !found || payload == "" || !strings.HasPrefix(header, "data:") || !strings.HasSuffix(header, ";base64") {
		return 0, false
	}
	return base64Size(payload), true
}

func base64Size(payload string) int {
	return len(payload)*3/4 - strings.Count(payload[max(0, len(payload)-2):], "=")
}
