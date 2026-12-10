// Package langfuse exports the model calls of the gateway to Langfuse as
// OpenTelemetry spans: one trace per client request, one generation
// observation per upstream attempt.
package langfuse

import (
	"context"
	"encoding/base64"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/langfuse_setting"

	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

// Attribute keys of the captured content. The exporter wrapper reads them to
// release the bytes a span holds from the content budget.
const (
	attrInput  = "langfuse.observation.input"
	attrOutput = "langfuse.observation.output"
)

const (
	tracerName        = "new-api/relay"
	maxExportBatch    = 16
	defaultQueueSize  = 512
	defaultBatchDelay = 5 * time.Second
	stopTimeout       = 10 * time.Second
)

// exporter is the span pipeline built from one settings snapshot. Requests
// read it without locking, so a settings change swaps the whole pipeline.
type exporter struct {
	tracer  trace.Tracer
	setting langfuse_setting.LangfuseSetting
	budget  *contentBudget
	stop    func(context.Context) error
}

var active atomic.Pointer[exporter]

// Init builds the exporter from the current settings.
func Init() {
	Reload()
}

// Reload rebuilds the exporter when the settings changed. It is called after
// the options were loaded or updated; an unchanged settings snapshot keeps
// the running pipeline.
func Reload() {
	setting := langfuse_setting.GetSetting()
	if !setting.Enabled {
		replace(nil)
		return
	}
	if current := active.Load(); current != nil && current.setting == setting {
		return
	}
	next, err := build(setting)
	if err != nil {
		common.SysError(common.LogText("langfuse export failed to start: %s", err.Error()))
		return
	}
	replace(next)
}

// Shutdown flushes and stops the exporter.
func Shutdown(ctx context.Context) {
	if previous := active.Swap(nil); previous != nil {
		if err := previous.stop(ctx); err != nil {
			common.SysError(common.LogText("langfuse export failed to stop: %s", err.Error()))
		}
	}
}

func replace(next *exporter) {
	previous := active.Swap(next)
	if previous == nil {
		return
	}
	// A pipeline still holds spans that wait for export; it stops on its own
	// so that a settings change does not block the request that triggered it.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), stopTimeout)
		defer cancel()
		if err := previous.stop(ctx); err != nil {
			common.SysError(common.LogText("langfuse export failed to stop: %s", err.Error()))
		}
	}()
}

func build(setting langfuse_setting.LangfuseSetting) (*exporter, error) {
	client, err := otlptracehttp.New(context.Background(),
		otlptracehttp.WithEndpointURL(setting.TraceEndpoint()),
		otlptracehttp.WithHeaders(authHeaders(setting)),
		otlptracehttp.WithCompression(otlptracehttp.GzipCompression),
	)
	if err != nil {
		return nil, err
	}
	budget := &contentBudget{max: int64(setting.ContentBudgetMB) << 20}
	provider := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(&budgetExporter{SpanExporter: client, budget: budget},
			sdktrace.WithBatchTimeout(batchDelay(setting.BatchTimeoutMs)),
			sdktrace.WithMaxQueueSize(queueSize(setting.MaxQueueSize)),
			sdktrace.WithMaxExportBatchSize(maxExportBatch),
		),
		sdktrace.WithSampler(sampler(setting.SampleRatio)),
		sdktrace.WithResource(resource.NewSchemaless(attribute.String("service.name", "new-api"))),
	)
	return &exporter{
		tracer:  provider.Tracer(tracerName),
		setting: setting,
		budget:  budget,
		stop:    provider.Shutdown,
	}, nil
}

// authHeaders are the headers the configured Langfuse ingestion version
// authenticates with.
func authHeaders(setting langfuse_setting.LangfuseSetting) map[string]string {
	if setting.IngestionVersion < 4 {
		credentials := setting.PublicKey + ":" + setting.SecretKey
		return map[string]string{"Authorization": "Basic " + base64.StdEncoding.EncodeToString([]byte(credentials))}
	}
	return map[string]string{
		"Authorization":                "Bearer " + setting.SecretKey,
		"langfuse-project-id":          setting.ProjectId,
		"x-langfuse-ingestion-version": strconv.Itoa(setting.IngestionVersion),
	}
}

func batchDelay(milliseconds int) time.Duration {
	if milliseconds <= 0 {
		return defaultBatchDelay
	}
	return time.Duration(milliseconds) * time.Millisecond
}

func queueSize(size int) int {
	if size <= 0 {
		return defaultQueueSize
	}
	return size
}

func sampler(ratio float64) sdktrace.Sampler {
	switch {
	case ratio >= 1:
		return sdktrace.AlwaysSample()
	case ratio <= 0:
		return sdktrace.NeverSample()
	default:
		return sdktrace.TraceIDRatioBased(ratio)
	}
}

// contentBudget bounds the captured prompts and completions that wait for
// export. A request over the budget exports its metadata without its content.
type contentBudget struct {
	max     int64
	used    atomic.Int64
	dropped atomic.Int64
	// warned is when the last drop warning was written, in Unix nanoseconds.
	warned atomic.Int64
}

const dropWarningInterval = int64(time.Minute)

func (b *contentBudget) reserve(size int64) bool {
	if b == nil || b.max <= 0 {
		return true
	}
	if b.used.Add(size) <= b.max {
		return true
	}
	b.used.Add(-size)
	b.drop()
	return false
}

func (b *contentBudget) release(size int64) {
	if b != nil {
		b.used.Add(-size)
	}
}

// drop counts a request whose content was left out and, at most once a
// minute, writes a warning with the number dropped since the last one.
func (b *contentBudget) drop() {
	b.dropped.Add(1)
	now, last := time.Now().UnixNano(), b.warned.Load()
	if now-last < dropWarningInterval || !b.warned.CompareAndSwap(last, now) {
		return
	}
	common.SysError(common.LogText("langfuse content budget is full; %d requests were exported without content", b.dropped.Swap(0)))
}

// budgetExporter releases the content bytes of the spans a batch exported.
// A batch the processor hands over is exported once, whether it succeeds or
// not, so the bytes it held are free either way.
type budgetExporter struct {
	sdktrace.SpanExporter
	budget *contentBudget
}

func (e *budgetExporter) ExportSpans(ctx context.Context, spans []sdktrace.ReadOnlySpan) error {
	var released int64
	for i := range spans {
		for _, attr := range spans[i].Attributes() {
			if attr.Key == attrInput || attr.Key == attrOutput {
				released += int64(len(attr.Value.AsString()))
			}
		}
	}
	e.budget.release(released)
	return e.SpanExporter.ExportSpans(ctx, spans)
}
