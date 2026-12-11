package langfuse

import (
	"context"
	"slices"
	"strconv"
	"time"

	"github.com/QuantumNous/new-api/common"
	relaycommon "github.com/QuantumNous/new-api/relay/common"
	"github.com/QuantumNous/new-api/relaykit/types"
	"github.com/QuantumNous/new-api/setting/langfuse_setting"

	"github.com/gin-gonic/gin"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

// usageDetailNames map the token counts a consume log keeps in its other
// field to the names of a Langfuse usage breakdown.
var usageDetailNames = map[string]string{
	"cache_tokens":          "cache_read",
	"cache_write_tokens":    "cache_write",
	"cache_creation_tokens": "cache_creation",
	"audio_input":           "audio_input",
	"audio_output":          "audio_output",
	"image_count":           "image_count",
}

// Usage is what a request settled: the token counts and the quota of its
// consume log. The caller reads it, so that this package stays independent
// of the model layer.
type Usage struct {
	PromptTokens     int
	CompletionTokens int
	Quota            int
	Other            map[string]any
}

// Trace is the span tree of one client request: the root span and one
// generation observation per upstream attempt.
type Trace struct {
	ctx     context.Context
	tracer  trace.Tracer
	span    trace.Span
	setting langfuse_setting.LangfuseSetting
	budget  *contentBudget
	format  types.RelayFormat
	capture *Capture
	// shared are the trace level attributes, which every span of the trace
	// carries so that Langfuse can filter and aggregate on them.
	shared []attribute.KeyValue
	body   []byte
	// bodyRead marks a body that was read, or that was too large to read.
	bodyRead bool
}

// Attempt is the generation observation of one upstream call.
type Attempt struct {
	root *Trace
	span trace.Span
}

// StartRequest begins the trace of a relay request. It returns nil when
// export is off, which leaves the request untouched.
func StartRequest(c *gin.Context, format types.RelayFormat) *Trace {
	current := active.Load()
	if current == nil {
		return nil
	}
	name := c.Request.Method + " " + c.Request.URL.Path
	ctx, span := current.tracer.Start(c.Request.Context(), name)
	if !span.IsRecording() {
		// The trace is not sampled: nothing is exported, so the request keeps
		// its writer and its body unread.
		span.End()
		return nil
	}
	setting := current.setting
	root := &Trace{
		ctx:     ctx,
		tracer:  current.tracer,
		span:    span,
		setting: setting,
		budget:  current.budget,
		format:  format,
		shared: []attribute.KeyValue{
			attribute.String("langfuse.trace.name", name),
			attribute.String("langfuse.trace.metadata.request_id", c.GetString(common.RequestIdKey)),
			attribute.String("langfuse.trace.metadata.relay_format", string(format)),
			attribute.StringSlice("langfuse.trace.tags", append([]string{string(format)}, setting.TagList()...)),
		},
	}
	if setting.Environment != "" {
		root.shared = append(root.shared, attribute.String("langfuse.environment", setting.Environment))
	}
	if setting.Release != "" {
		root.shared = append(root.shared, attribute.String("langfuse.release", setting.Release))
	}
	if setting.IncludeUserId {
		if username := c.GetString("username"); username != "" {
			root.shared = append(root.shared, attribute.String("langfuse.user.id", username))
		}
		if tokenName := c.GetString("token_name"); tokenName != "" {
			root.shared = append(root.shared, attribute.String("langfuse.trace.metadata.token_name", tokenName))
		}
	}
	span.SetAttributes(root.shared...)
	// A Realtime session answers on its socket, which the writer does not see.
	if setting.CaptureContent && format != types.RelayFormatOpenAIRealtime {
		root.capture = StartCapture(c, setting.MaxResponseBytes)
	}
	return root
}

// StartAttempt begins the generation observation of one upstream attempt.
// The attempt's channel is only known once its handler ran, so the
// observation is described when it ends.
func (t *Trace) StartAttempt() *Attempt {
	if t == nil {
		return nil
	}
	_, span := t.tracer.Start(t.ctx, "generation", trace.WithSpanKind(trace.SpanKindClient))
	span.SetAttributes(t.shared...)
	span.SetAttributes(attribute.String("langfuse.observation.type", "generation"))
	return &Attempt{root: t, span: span}
}

// Finish ends the trace of the request, once it has settled.
func (t *Trace) Finish(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError, usage Usage) {
	if t == nil {
		return
	}
	if info != nil {
		t.span.SetAttributes(
			attribute.String("langfuse.trace.metadata.model", info.OriginModelName),
			attribute.String("langfuse.trace.metadata.group", info.UsingGroup),
			attribute.String("langfuse.trace.metadata.stream", strconv.FormatBool(info.IsStream)),
			attribute.String("langfuse.trace.metadata.attempts", strconv.Itoa(info.RetryIndex+1)),
		)
	}
	t.setInput(t.span, c, apiErr)
	t.setOutput(t.span, c, apiErr)
	setError(t.span, c, apiErr)
	t.span.End()
}

// Finish ends the generation observation of the attempt. final marks the
// attempt whose response the client received, which is the only one that has
// a completion: the bytes a failed attempt wrote are part of what the next
// attempt or the error response went on with.
func (a *Attempt) Finish(c *gin.Context, info *relaycommon.RelayInfo, apiErr *types.NewAPIError, usage Usage, final bool) {
	if a == nil {
		return
	}
	if info != nil {
		a.span.SetAttributes(
			attribute.String("langfuse.observation.model.name", info.GetUpstreamModelName()),
			attribute.String("gen_ai.request.model", info.GetUpstreamModelName()),
			attribute.String("langfuse.observation.metadata.attempt", strconv.Itoa(info.RetryIndex)),
			attribute.String("langfuse.observation.metadata.billing_model", info.GetBillingModelName()),
		)
		if info.HasChannelMeta() {
			a.span.SetAttributes(
				attribute.String("langfuse.observation.metadata.channel_id", strconv.Itoa(info.ChannelId)),
				attribute.String("langfuse.observation.metadata.channel_type", strconv.Itoa(info.ChannelType)),
			)
		}
	}
	a.span.SetAttributes(usageAttributes(usage)...)
	if info != nil && info.HasSendResponse() {
		a.span.SetAttributes(attribute.String("langfuse.observation.completion_start_time",
			info.FirstResponseTime.UTC().Format(time.RFC3339Nano)))
	}
	if parameters := a.root.modelParameters(c); parameters != "" {
		a.span.SetAttributes(attribute.String("langfuse.observation.model.parameters", parameters))
	}
	if final {
		a.root.setInput(a.span, c, apiErr)
		a.root.setOutput(a.span, c, apiErr)
	}
	setError(a.span, c, apiErr)
	a.span.End()
}

// contentEnabled reports whether the prompt and the completion of a request
// that ended with apiErr are exported.
func (t *Trace) contentEnabled(apiErr *types.NewAPIError) bool {
	return t.setting.CaptureContent && (apiErr == nil || t.setting.CaptureContentOnError)
}

// requestBody returns the client body, or nil when it is larger than the
// configured limit: reading it would load the whole body into memory.
func (t *Trace) requestBody(c *gin.Context) []byte {
	if t.bodyRead {
		return t.body
	}
	t.bodyRead = true
	storage, err := common.GetBodyStorage(c)
	if err != nil || storage == nil || storage.Size() > int64(t.setting.MaxRequestBytes) {
		return nil
	}
	body, err := storage.Bytes()
	if err != nil {
		return nil
	}
	t.body = slices.Clone(body)
	return t.body
}

func (t *Trace) modelParameters(c *gin.Context) string {
	if !t.setting.CaptureContent {
		return ""
	}
	return ModelParameters(t.requestBody(c))
}

func (t *Trace) setInput(span trace.Span, c *gin.Context, apiErr *types.NewAPIError) {
	if !t.contentEnabled(apiErr) {
		return
	}
	input, media := RequestView(t.requestBody(c), t.setting.RedactMedia)
	if input == "" {
		return
	}
	if !t.budget.reserve(int64(len(input))) {
		span.SetAttributes(attribute.String("langfuse.observation.metadata.content_dropped", "true"))
		return
	}
	setMediaAttributes(span, media)
	span.SetAttributes(attribute.String(attrInput, input))
}

func (t *Trace) setOutput(span trace.Span, c *gin.Context, apiErr *types.NewAPIError) {
	if !t.contentEnabled(apiErr) {
		return
	}
	kept, written := t.capture.Snapshot()
	if len(kept) == 0 {
		return
	}
	truncated := written > int64(len(kept))
	output, media := OutputView(t.format, c.Writer.Header().Get("Content-Type"), kept, truncated, t.setting.RedactMedia)
	if output == "" {
		return
	}
	if !t.budget.reserve(int64(len(output))) {
		span.SetAttributes(attribute.String("langfuse.observation.metadata.content_dropped", "true"))
		return
	}
	if truncated {
		span.SetAttributes(attribute.String("langfuse.observation.metadata.output_truncated", "true"))
	}
	setMediaAttributes(span, media)
	span.SetAttributes(attribute.String(attrOutput, output))
}

// setMediaAttributes records the inline media the redaction removed, so that
// a prompt without its images still says that it had some.
func setMediaAttributes(span trace.Span, media MediaInfo) {
	if media.Count == 0 {
		return
	}
	span.SetAttributes(
		attribute.String("langfuse.observation.metadata.media_count", strconv.Itoa(media.Count)),
		attribute.String("langfuse.observation.metadata.media_bytes", strconv.Itoa(media.Bytes)),
	)
}

// usageAttributes are the token counts and the cost of a settled request.
func usageAttributes(usage Usage) []attribute.KeyValue {
	if usage.PromptTokens == 0 && usage.CompletionTokens == 0 && usage.Quota == 0 {
		return nil
	}
	details := map[string]any{
		"input":  usage.PromptTokens,
		"output": usage.CompletionTokens,
		"total":  usage.PromptTokens + usage.CompletionTokens,
	}
	for name, key := range usageDetailNames {
		switch value := usage.Other[name].(type) {
		case int:
			details[key] = value
		case int32:
			details[key] = value
		case int64:
			details[key] = value
		case float64:
			details[key] = value
		}
	}
	attributes := []attribute.KeyValue{
		attribute.String("langfuse.observation.usage_details", encode(details)),
		attribute.Int("gen_ai.usage.input_tokens", usage.PromptTokens),
		attribute.Int("gen_ai.usage.output_tokens", usage.CompletionTokens),
	}
	if usage.Quota > 0 {
		cost := map[string]any{"total": float64(usage.Quota) / common.QuotaPerUnit}
		attributes = append(attributes, attribute.String("langfuse.observation.cost_details", encode(cost)))
	}
	return attributes
}

// setError marks a span as failed with the error the client received.
func setError(span trace.Span, c *gin.Context, apiErr *types.NewAPIError) {
	if apiErr == nil {
		return
	}
	message := apiErr.MaskSensitiveError(common.UpstreamAddresses(c)...)
	span.SetStatus(codes.Error, message)
	span.SetAttributes(
		attribute.String("langfuse.observation.level", "ERROR"),
		attribute.String("langfuse.observation.status_message", message),
		attribute.String("langfuse.observation.metadata.error_code", string(apiErr.GetErrorCode())),
		attribute.Int("http.response.status_code", apiErr.StatusCode),
	)
}
