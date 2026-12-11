package langfuse_setting

import (
	"net/url"
	"strconv"
	"strings"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/setting/config"
)

// OptionKeyPrefix is the prefix of every option this module stores.
const OptionKeyPrefix = "langfuse_setting."

// KeyConfiguredOptionKey is a read-only option that tells the console whether
// a secret key is stored, without sending the key itself.
const KeyConfiguredOptionKey = "LangfuseKeyConfigured"

// LangfuseSetting configures the OpenTelemetry export of model calls to
// Langfuse. It is a layered config: registering it gives it database
// persistence, hot reload through the option sync and exposure through
// /api/option without any option map entry.
type LangfuseSetting struct {
	Enabled bool `json:"enabled"`
	// Host is the Langfuse base URL, without the OTLP path.
	Host string `json:"host"`
	// PublicKey and SecretKey authenticate a Langfuse v3 endpoint, which takes
	// them as HTTP basic credentials.
	PublicKey string `json:"public_key"`
	// SecretKey authenticates a Langfuse v4 endpoint as a bearer token.
	SecretKey string `json:"secret_key"`
	// ProjectId is the project a v4 endpoint ingests into.
	ProjectId string `json:"project_id"`
	// IngestionVersion is the Langfuse ingestion API version: 4 sends a bearer
	// token and the project id, 3 sends basic credentials.
	IngestionVersion int `json:"ingestion_version"`
	// SampleRatio is the share of traces to export, from 0 to 1.
	SampleRatio float64 `json:"sample_ratio"`
	// IncludeUserId exports the requesting user and token names as the trace's
	// user and metadata. It is off by default because it identifies users.
	IncludeUserId bool `json:"include_user_id"`
	// CaptureContent exports the prompt and the completion of a call.
	CaptureContent bool `json:"capture_content"`
	// CaptureContentOnError also exports them for a request that failed.
	CaptureContentOnError bool `json:"capture_content_on_error"`
	// MaxRequestBytes is how much of the request body a trace keeps.
	MaxRequestBytes int `json:"max_request_bytes"`
	// MaxResponseBytes is how much of the response a trace keeps.
	MaxResponseBytes int `json:"max_response_bytes"`
	// RedactMedia drops the parts that carry inline base64 media, instead of
	// exporting the payload.
	RedactMedia bool `json:"redact_media"`
	// ContentBudgetMB bounds the captured content waiting to be exported.
	ContentBudgetMB int `json:"content_budget_mb"`
	// Environment and Release are the trace's deployment environment and
	// version.
	Environment string `json:"environment"`
	Release     string `json:"release"`
	// Tags are comma separated trace tags added to every trace.
	Tags string `json:"tags"`
	// BatchTimeoutMs is how long a batch waits before it is exported.
	BatchTimeoutMs int `json:"batch_timeout_ms"`
	// MaxQueueSize is how many spans wait to be exported before new spans are
	// dropped.
	MaxQueueSize int `json:"max_queue_size"`
}

var langfuseSetting = LangfuseSetting{
	Host:             "https://cloud.langfuse.com",
	IngestionVersion: 4,
	SampleRatio:      1,
	MaxRequestBytes:  256 << 10,
	MaxResponseBytes: 256 << 10,
	RedactMedia:      true,
	ContentBudgetMB:  64,
	BatchTimeoutMs:   5000,
	MaxQueueSize:     512,
}

func init() {
	config.GlobalConfig.Register("langfuse_setting", &langfuseSetting)
}

// GetSetting returns the current settings.
func GetSetting() LangfuseSetting {
	return langfuseSetting
}

// TagList returns the configured tags, without the empty ones.
func (s LangfuseSetting) TagList() []string {
	var tags []string
	for tag := range strings.SplitSeq(s.Tags, ",") {
		if tag = strings.TrimSpace(tag); tag != "" {
			tags = append(tags, tag)
		}
	}
	return tags
}

// TraceEndpoint is the OTLP traces endpoint of the configured host.
func (s LangfuseSetting) TraceEndpoint() string {
	return strings.TrimSuffix(s.Host, "/") + "/api/public/otel/v1/traces"
}

// CredentialsConfigured reports whether the keys the configured ingestion
// version needs are stored.
func (s LangfuseSetting) CredentialsConfigured() bool {
	if s.IngestionVersion >= 4 {
		return strings.TrimSpace(s.SecretKey) != "" && strings.TrimSpace(s.ProjectId) != ""
	}
	return strings.TrimSpace(s.PublicKey) != "" && strings.TrimSpace(s.SecretKey) != ""
}

// ValidateLangfuseOption checks one option of this module.
func ValidateLangfuseOption(key, value string) error {
	field, ok := strings.CutPrefix(key, OptionKeyPrefix)
	if !ok {
		return nil
	}
	switch field {
	case "host":
		if value == "" {
			return nil
		}
		parsed, err := url.Parse(value)
		if err != nil || parsed.Host == "" || parsed.Scheme != "http" && parsed.Scheme != "https" {
			return common.NewMessage("Langfuse host must be an http or https URL")
		}
	case "sample_ratio":
		ratio, err := strconv.ParseFloat(value, 64)
		if err != nil || ratio < 0 || ratio > 1 {
			return common.NewMessage("Langfuse sample ratio must be between 0 and 1")
		}
	case "ingestion_version":
		version, err := strconv.Atoi(value)
		if err != nil || version != 3 && version != 4 {
			return common.NewMessage("Langfuse ingestion version must be 3 or 4")
		}
	case "max_request_bytes", "max_response_bytes":
		size, err := strconv.Atoi(value)
		if err != nil || size < 0 {
			return common.NewMessage("Langfuse content limit must not be negative")
		}
	case "content_budget_mb", "batch_timeout_ms", "max_queue_size":
		size, err := strconv.Atoi(value)
		if err != nil || size < 0 {
			return common.NewMessage("Langfuse export setting must not be negative")
		}
	}
	return nil
}
