package langfuse

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/relaykit/types"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tidwall/gjson"
	"go.opentelemetry.io/otel/attribute"
)

func TestOutputViewReassemblesStreams(t *testing.T) {
	tests := []struct {
		name     string
		format   types.RelayFormat
		stream   string
		expected string
	}{
		{
			name:   "openai text",
			format: types.RelayFormatOpenAI,
			stream: "data: {\"choices\":[{\"delta\":{\"role\":\"assistant\",\"content\":\"Hel\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{},\"finish_reason\":\"stop\"}]}\n\n" +
				"data: [DONE]\n\n",
			expected: `{"role":"assistant","content":"Hello","finish_reason":"stop"}`,
		},
		{
			name:   "openai tool call",
			format: types.RelayFormatOpenAI,
			stream: "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\"," +
				"\"function\":{\"name\":\"get\",\"arguments\":\"{\\\"a\\\"\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"function\":{\"arguments\":\"1}\"}}]}}]}\n\n",
			expected: `{"tool_calls":[{"id":"call_1","name":"get","arguments":"{\"a\"1}","type":"function","index":0}]}`,
		},
		{
			name:   "openai tool call without arguments keeps its fields",
			format: types.RelayFormatOpenAI,
			stream: "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call_1\"," +
				"\"function\":{\"name\":\"ping\",\"arguments\":\"\"}}]}}]}\n\n",
			expected: `{"tool_calls":[{"id":"call_1","name":"ping","arguments":"","type":"function","index":0}]}`,
		},
		{
			name:   "openai parallel tool calls without index",
			format: types.RelayFormatOpenAI,
			stream: "data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"call_1\"," +
				"\"function\":{\"name\":\"a\",\"arguments\":\"{}\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"function\":{\"arguments\":\"{\\\"x\\\":1}\"}}]}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"id\":\"call_2\"," +
				"\"function\":{\"name\":\"b\",\"arguments\":\"{}\"}}]}}]}\n\n",
			expected: `{"tool_calls":[{"id":"call_1","name":"a","arguments":"{}{\"x\":1}","type":"function","index":0},` +
				`{"id":"call_2","name":"b","arguments":"{}","type":"function","index":1}]}`,
		},
		{
			name:   "claude text and stop reason",
			format: types.RelayFormatClaude,
			stream: "event: content_block_delta\n" +
				"data: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi\"}}\n\n" +
				"event: message_delta\n" +
				"data: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"}}\n\n",
			expected: `{"content":"Hi","finish_reason":"end_turn"}`,
		},
		{
			name:   "claude tool use",
			format: types.RelayFormatClaude,
			stream: "data: {\"type\":\"content_block_start\",\"index\":1,\"content_block\":" +
				"{\"type\":\"tool_use\",\"id\":\"toolu_1\",\"name\":\"get\"}}\n\n" +
				"data: {\"type\":\"content_block_delta\",\"index\":1,\"delta\":" +
				"{\"type\":\"input_json_delta\",\"partial_json\":\"{\\\"a\\\":1}\"}}\n\n",
			expected: `{"tool_calls":[{"id":"toolu_1","name":"get","arguments":"{\"a\":1}","type":"function","index":1}]}`,
		},
		{
			name:   "gemini parts",
			format: types.RelayFormatGemini,
			stream: "data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"A\"}]}}]}\n\n" +
				"data: {\"candidates\":[{\"content\":{\"parts\":[{\"text\":\"B\"}]},\"finishReason\":\"STOP\"}]}\n\n",
			expected: `{"content":"AB","finish_reason":"STOP"}`,
		},
		{
			name:   "responses completed event wins",
			format: types.RelayFormatOpenAIResponses,
			stream: "data: {\"type\":\"response.output_text.delta\",\"delta\":\"par\"}\n\n" +
				"data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\"," +
				"\"output\":[{\"content\":[{\"text\":\"part\"}]}]}}\n\n",
			expected: `{"content":"part","finish_reason":"completed"}`,
		},
		{
			name:   "gemini function call",
			format: types.RelayFormatGemini,
			stream: "data: {\"candidates\":[{\"content\":{\"parts\":[{\"functionCall\":" +
				"{\"name\":\"get\",\"args\":{\"a\":1}}}]}}]}\n\n",
			expected: `{"tool_calls":[{"id":"","name":"get","arguments":"{\"a\":1}","type":"function","index":0}]}`,
		},
		{
			name:   "responses function call",
			format: types.RelayFormatOpenAIResponses,
			stream: "data: {\"type\":\"response.completed\",\"response\":{\"status\":\"completed\",\"output\":[" +
				"{\"type\":\"function_call\",\"call_id\":\"call_1\",\"name\":\"get\",\"arguments\":\"{\\\"a\\\":1}\"}]}}\n\n",
			expected: `{"tool_calls":[{"id":"call_1","name":"get","arguments":"{\"a\":1}","type":"function","index":0}],` +
				`"finish_reason":"completed"}`,
		},
		{
			name:     "unknown events stay as they are",
			format:   types.RelayFormatOpenAI,
			stream:   "data: {\"foo\":1}\n\n",
			expected: `[{"data":{"foo":1}}]`,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			view, _ := OutputView(test.format, "text/event-stream", []byte(test.stream), false, true)
			assert.Equal(t, test.expected, view)
		})
	}
}

func TestOutputViewDropsCutEvent(t *testing.T) {
	// The stream was cut inside its last event, which never ended.
	stream := "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n" +
		"data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}]}"
	view, _ := OutputView(types.RelayFormatOpenAI, "text/event-stream", []byte(stream), true, true)
	assert.Equal(t, `{"content":"Hel"}`, view)
}

func TestOutputViewOfWholeResponse(t *testing.T) {
	tests := []struct {
		name        string
		contentType string
		body        string
		expected    string
	}{
		{name: "json", contentType: "application/json", body: `{"a":1}`, expected: `{"a":1}`},
		{name: "json with charset", contentType: "application/json; charset=utf-8", body: `{"a":1}`, expected: `{"a":1}`},
		{name: "text", contentType: "text/plain", body: "hi", expected: `"hi"`},
		{name: "binary", contentType: "application/octet-stream", body: "\x00\x01", expected: ""},
		{name: "empty", contentType: "application/json", body: "", expected: ""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			view, _ := OutputView(types.RelayFormatOpenAI, test.contentType, []byte(test.body), false, true)
			assert.Equal(t, test.expected, view)
		})
	}
}

func TestRequestView(t *testing.T) {
	view, media := RequestView([]byte(`{"model":"gpt-4o"}`), true)
	assert.Equal(t, `{"model":"gpt-4o"}`, view)
	assert.Zero(t, media.Count)

	invalid, _ := RequestView([]byte("not json"), true)
	assert.Empty(t, invalid)

	none, _ := RequestView(nil, true)
	assert.Empty(t, none)
}

func TestRedactMediaDropsMediaParts(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		expected string
		count    int
		bytes    int
	}{
		{
			name:     "openai image part",
			body:     `{"messages":[{"content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`,
			expected: `{"messages":[{"content":[]}]}`,
			count:    1,
			bytes:    3,
		},
		{
			name:     "claude source",
			body:     `{"source":{"type":"base64","media_type":"image/jpeg","data":"AAAA"}}`,
			expected: `{}`,
			count:    1,
			bytes:    3,
		},
		{
			name:     "gemini inline data",
			body:     `{"inlineData":{"mimeType":"image/png","data":"AAAA"}}`,
			expected: `{}`,
			count:    1,
			bytes:    3,
		},
		{
			name:     "input audio",
			body:     `{"input_audio":{"format":"wav","data":"AAAA"}}`,
			expected: `{}`,
			count:    1,
			bytes:    3,
		},
		{
			name:     "generated image",
			body:     `{"data":[{"b64_json":"AAAA"}]}`,
			expected: `{"data":[]}`,
			count:    1,
			bytes:    3,
		},
		{
			name: "a message keeps its text",
			body: `{"messages":[{"role":"user","content":[{"type":"text","text":"hi"},` +
				`{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`,
			expected: `{"messages":[{"role":"user","content":[{"type":"text","text":"hi"}]}]}`,
			count:    1,
			bytes:    3,
		},
		{
			name:     "a data url outside a media part",
			body:     `{"role":"user","content":"data:image/png;base64,AAAA"}`,
			expected: `{"role":"user"}`,
			count:    1,
			bytes:    3,
		},
		{
			name:     "an image url is not media",
			body:     `{"image_url":{"url":"https://example.com/a.png"}}`,
			expected: `{"image_url":{"url":"https://example.com/a.png"}}`,
			count:    0,
			bytes:    0,
		},
		{
			name:     "no media",
			body:     `{"messages":[{"content":"hello"}]}`,
			expected: `{"messages":[{"content":"hello"}]}`,
			count:    0,
			bytes:    0,
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			view, media := redactMedia([]byte(test.body))
			assert.Equal(t, test.expected, string(view))
			assert.Equal(t, MediaInfo{Count: test.count, Bytes: test.bytes}, media)
			assert.True(t, gjson.ValidBytes(view), "the redacted body stays valid JSON")
		})
	}
}

func TestMediaIsKeptWithoutRedaction(t *testing.T) {
	body := []byte(`{"messages":[{"content":[{"type":"image_url","image_url":{"url":"data:image/png;base64,AAAA"}}]}]}`)

	input, inputMedia := RequestView(body, false)
	assert.Equal(t, string(body), input)
	assert.Zero(t, inputMedia.Count)

	output, outputMedia := OutputView(types.RelayFormatOpenAI, "application/json", body, false, false)
	assert.Equal(t, string(body), output)
	assert.Zero(t, outputMedia.Count)
}

func TestModelParameters(t *testing.T) {
	assert.Equal(t, `{"stream":true,"temperature":0.7,"top_p":1}`,
		ModelParameters([]byte(`{"model":"gpt-4o","temperature":0.7,"top_p":1,"stream":true}`)))
	assert.Empty(t, ModelParameters([]byte(`{"model":"gpt-4o"}`)))
	assert.Empty(t, ModelParameters([]byte("not json")))
}

func TestCapturePassesWritesThrough(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	writer := c.Writer

	capture := StartCapture(c, 8)
	require.NotNil(t, capture)
	require.Equal(t, http.ResponseWriter(capture), c.Writer)

	n, err := c.Writer.Write([]byte("0123456789"))
	require.NoError(t, err)
	assert.Equal(t, 10, n)
	n, err = c.Writer.WriteString("abc")
	require.NoError(t, err)
	assert.Equal(t, 3, n)

	kept, written := capture.Snapshot()
	assert.Equal(t, "01234567", string(kept))
	assert.Equal(t, int64(13), written)
	assert.Equal(t, "0123456789abc", recorder.Body.String())
	assert.Equal(t, http.ResponseWriter(writer), capture.Unwrap())
}

func TestCaptureIsOptional(t *testing.T) {
	gin.SetMode(gin.TestMode)
	recorder := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(recorder)
	writer := c.Writer

	assert.Nil(t, StartCapture(c, 0))
	assert.Equal(t, http.ResponseWriter(writer), c.Writer)

	var missing *Capture
	kept, written := missing.Snapshot()
	assert.Nil(t, kept)
	assert.Zero(t, written)
}

func TestContentBudget(t *testing.T) {
	budget := &contentBudget{max: 10}
	assert.True(t, budget.reserve(6))
	assert.False(t, budget.reserve(6), "a request over the budget is refused")
	assert.Equal(t, int64(6), budget.used.Load())

	budget.release(6)
	assert.True(t, budget.reserve(6))

	var missing *contentBudget
	assert.True(t, missing.reserve(1<<20), "a budget that is not configured holds everything")
}

func TestUsageAttributes(t *testing.T) {
	attributes := usageAttributes(Usage{
		PromptTokens:     10,
		CompletionTokens: 5,
		Quota:            int(common.QuotaPerUnit),
		Other:            map[string]any{"cache_tokens": 3, "model_ratio": 1.5},
	})
	require.NotNil(t, attributes)

	usage := attributeValue(t, attributes, "langfuse.observation.usage_details")
	var details map[string]any
	require.NoError(t, common.UnmarshalJsonStr(usage, &details))
	assert.Equal(t, map[string]any{"input": float64(10), "output": float64(5), "total": float64(15), "cache_read": float64(3)}, details)

	cost := attributeValue(t, attributes, "langfuse.observation.cost_details")
	var costs map[string]any
	require.NoError(t, common.UnmarshalJsonStr(cost, &costs))
	assert.Equal(t, map[string]any{"total": float64(1)}, costs)

	assert.Nil(t, usageAttributes(Usage{}))
}

func attributeValue(t *testing.T, attributes []attribute.KeyValue, key string) string {
	t.Helper()
	for _, item := range attributes {
		if string(item.Key) == key {
			return item.Value.AsString()
		}
	}
	t.Fatalf("attribute %s is missing", key)
	return ""
}
