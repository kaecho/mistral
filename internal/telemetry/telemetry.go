package telemetry

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/protocol"
)

const trimBytesPerLineHint = 1024

// RequestLog records one completed or failed upstream request in requests.jsonl.
// All v0.7.4 fields are preserved verbatim; v0.8.0 observability fields are
// strictly additive and omitempty for backward compatibility.
type RequestLog struct {
	Time                string  `json:"time"`
	Model               string  `json:"model"`
	Upstream            string  `json:"upstream"`
	Credential          string  `json:"credential"`
	Status              int     `json:"status"`
	TTFBMs              int64   `json:"ttfb_ms"`
	DurationMs          int64   `json:"duration_ms"`
	Stream              bool    `json:"stream"`
	Billing             string  `json:"billing,omitempty"`
	Attempts            int     `json:"attempts,omitempty"`
	PromptTokens        int64   `json:"prompt_tokens,omitempty"`
	CompletionTokens    int64   `json:"completion_tokens,omitempty"`
	CachedTokens        int64   `json:"cached_tokens,omitempty"`
	TokensPerSecond     float64 `json:"tokens_per_second,omitempty"`
	CacheHitRate        float64 `json:"cache_hit_rate,omitempty"`
	CacheKeySource      string  `json:"cache_key_source,omitempty"`
	CacheKey            string  `json:"cache_key,omitempty"`
	CacheAffinitySource string  `json:"cache_affinity_source,omitempty"`
	CacheAffinity       string  `json:"cache_affinity,omitempty"`
	PrefixHash          string  `json:"prefix_hash,omitempty"`
	Probe               bool    `json:"probe,omitempty"`
	Error               string  `json:"error,omitempty"`

	// Additive v0.8.0 observability & httptrace fields.
	Endpoint          string `json:"endpoint,omitempty"`
	Transport         string `json:"transport,omitempty"`
	Protocol          string `json:"protocol,omitempty"`
	ReusedConn        *bool  `json:"reused_conn,omitempty"`
	ConnIdleMs        int64  `json:"conn_idle_ms,omitempty"`
	DialMs            int64  `json:"dial_ms,omitempty"`
	WroteRequestMs    int64  `json:"wrote_request_ms,omitempty"`
	RemoteAddr        string `json:"remote_addr,omitempty"`
	UpstreamRequestID string `json:"upstream_request_id,omitempty"`
	AffinityDropped   bool   `json:"affinity_dropped,omitempty"`
	AffinityEpoch     int    `json:"affinity_epoch,omitempty"`
	ReasoningTokens   int64  `json:"reasoning_tokens,omitempty"`
}

// ApplyUsage populates token counts, throughput, and cache hit rate on entry.
func (entry *RequestLog) ApplyUsage(usage protocol.UsageInfo, durationMs int64) {
	if usage.Prompt > 0 {
		entry.PromptTokens = usage.Prompt
	}
	if usage.Completion > 0 {
		entry.CompletionTokens = usage.Completion
	}
	if usage.Cached > 0 {
		entry.CachedTokens = usage.Cached
	}
	if usage.Reasoning > 0 {
		entry.ReasoningTokens = usage.Reasoning
	}
	generation := durationMs - entry.TTFBMs
	if generation <= 0 {
		generation = durationMs
	}
	if entry.CompletionTokens > 0 && generation > 0 {
		entry.TokensPerSecond = roundRate(float64(entry.CompletionTokens) * 1000 / float64(generation))
	}
	if entry.PromptTokens > 0 && entry.CachedTokens > 0 {
		entry.CacheHitRate = roundRate(float64(entry.CachedTokens) / float64(entry.PromptTokens))
	}
}

// StatusCounts groups status codes for analytics visualizations.
type StatusCounts struct {
	TwoXX  int `json:"2xx"`
	FourXX int `json:"4xx"`
	Four99 int `json:"499"`
	Five04 int `json:"504"`
	FiveXX int `json:"5xx"`
}

// ModelBreakdown aggregates request metrics for a single model alias.
type ModelBreakdown struct {
	Model            string `json:"model"`
	Requests         int    `json:"requests"`
	Errors           int    `json:"errors"`
	AvgTTFBMs        int64  `json:"avg_ttfb_ms"`
	AvgDurationMs    int64  `json:"avg_duration_ms"`
	PromptTokens     int64  `json:"prompt_tokens"`
	CachedTokens     int64  `json:"cached_tokens"`
	CompletionTokens int64  `json:"completion_tokens"`
}

// CredentialBreakdown aggregates request metrics for a single credential label.
type CredentialBreakdown struct {
	Credential string `json:"credential"`
	Requests   int    `json:"requests"`
	Errors     int    `json:"errors"`
	AvgTTFBMs  int64  `json:"avg_ttfb_ms"`
}

// LogSummary holds aggregate statistics over non-probe request logs.
type LogSummary struct {
	Requests         int                   `json:"requests"`
	Success          int                   `json:"success"`
	Errors           int                   `json:"errors"`
	Streams          int                   `json:"streams"`
	PromptTokens     int64                 `json:"prompt_tokens"`
	CompletionTokens int64                 `json:"completion_tokens"`
	CachedTokens     int64                 `json:"cached_tokens"`
	SuccessRate      *float64              `json:"success_rate,omitempty"`
	AvgTTFBMs        *int64                `json:"avg_ttfb_ms,omitempty"`
	AvgDurationMs    *int64                `json:"avg_duration_ms,omitempty"`
	TokensPerSecond  *float64              `json:"tokens_per_second,omitempty"`
	CacheHitRate     *float64              `json:"cache_hit_rate,omitempty"`
	P50TTFBMs        *int64                `json:"p50_ttfb_ms,omitempty"`
	P95TTFBMs        *int64                `json:"p95_ttfb_ms,omitempty"`
	P95DurationMs    *int64                `json:"p95_duration_ms,omitempty"`
	StatusCounts     StatusCounts          `json:"status_counts"`
	ByModel          []ModelBreakdown      `json:"by_model"`
	ByCredential     []CredentialBreakdown `json:"by_credential"`
}

// LogFilter defines server-side filtering parameters for the logs action.
type LogFilter struct {
	Limit         int
	StatusClass   string
	Credential    string
	Model         string
	Billing       string
	IncludeProbes *bool
	Query         string
}

// FiltersAvailable lists distinct models and credentials present in stored logs.
type FiltersAvailable struct {
	Models      []string `json:"models"`
	Credentials []string `json:"credentials"`
}

// LogQueryResult is the response payload for the logs management action.
type LogQueryResult struct {
	Logs             []RequestLog     `json:"logs"`
	Summary          LogSummary       `json:"summary"`
	TotalStored      int              `json:"total_stored"`
	TotalMatched     int              `json:"total_matched"`
	FiltersAvailable FiltersAvailable `json:"filters_available"`
}

// Store manages append-only requests.jsonl persistence, atomic retention
// trimming, server-side filtered queries, and log clearing.
type Store struct {
	mu        sync.Mutex
	logPath   func() string
	retention func() int
}

// NewStore constructs an isolated telemetry Store.
func NewStore(logPath func() string, retention func() int) *Store {
	return &Store{
		logPath:   logPath,
		retention: retention,
	}
}

// Append writes one RequestLog line to requests.jsonl (mode 0o600) and
// triggers an amortized atomic trim when the file outgrows retention.
func (s *Store) Append(entry RequestLog) {
	if entry.Time == "" {
		entry.Time = time.Now().Format(time.RFC3339)
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		return
	}
	// Resolve path & retention BEFORE locking s.mu to prevent lock-order inversions.
	path := ""
	if s.logPath != nil {
		path = s.logPath()
	}
	if path == "" {
		return
	}
	keep := 200
	if s.retention != nil {
		if r := s.retention(); r > 0 {
			keep = r
		}
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	_, _ = f.Write(append(raw, '\n'))
	_ = f.Close()

	s.trimSoftLocked(path, keep)
}

func (s *Store) trimSoftLocked(path string, keep int) {
	if keep <= 0 {
		keep = 200
	}
	info, err := os.Stat(path)
	if err != nil || info.Size() == 0 {
		return
	}
	if info.Size() < int64(keep)*trimBytesPerLineHint {
		return
	}
	s.trimLocked(path, keep)
}

// Trim enforces the exact retention limit atomically.
func (s *Store) Trim(keep int) {
	if s.logPath == nil {
		return
	}
	path := s.logPath()
	if path == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.trimLocked(path, keep)
}

func (s *Store) trimLocked(path string, keep int) {
	if keep <= 0 {
		keep = 200
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	lines := SplitLines(string(raw))
	if len(lines) <= keep {
		return
	}
	lines = lines[len(lines)-keep:]
	_ = writeFileAtomic(path, []byte(JoinLines(lines)), 0o600)
}

// Recent returns up to limit most recent RequestLog entries (newest first).
func (s *Store) Recent(limit int) []RequestLog {
	if limit <= 0 || limit > 5000 {
		limit = 50
	}
	all := s.readAllNewestFirst()
	if len(all) > limit {
		all = all[:limit]
	}
	return all
}

// Query filters stored logs server-side and computes aggregate analytics.
func (s *Store) Query(filter LogFilter) LogQueryResult {
	limit := filter.Limit
	if limit <= 0 {
		limit = 100
	}
	limit = abi.ClampInt(limit, 1, 1000)

	includeProbes := true
	if filter.IncludeProbes != nil {
		includeProbes = *filter.IncludeProbes
	}
	statusClass := strings.ToLower(strings.TrimSpace(filter.StatusClass))
	credFilter := strings.TrimSpace(filter.Credential)
	modelFilter := strings.TrimSpace(filter.Model)
	billingFilter := strings.ToLower(strings.TrimSpace(filter.Billing))
	query := strings.ToLower(strings.TrimSpace(filter.Query))

	all := s.readAllNewestFirst()

	modelSet := map[string]struct{}{}
	credSet := map[string]struct{}{}
	matched := make([]RequestLog, 0, len(all))

	for _, entry := range all {
		if entry.Model != "" {
			modelSet[entry.Model] = struct{}{}
		}
		if entry.Credential != "" {
			credSet[entry.Credential] = struct{}{}
		}
		if !includeProbes && entry.Probe {
			continue
		}
		if !matchesStatusClass(entry.Status, statusClass) {
			continue
		}
		if credFilter != "" && !strings.EqualFold(entry.Credential, credFilter) {
			continue
		}
		if modelFilter != "" && entry.Model != modelFilter && entry.Upstream != modelFilter {
			continue
		}
		if billingFilter != "" {
			entryBilling := strings.ToLower(strings.TrimSpace(entry.Billing))
			switch billingFilter {
			case "vibe":
				if entryBilling != "vibe" {
					continue
				}
			case "api":
				if entryBilling != "" && entryBilling != "api" {
					continue
				}
			}
		}
		if query != "" && !matchesQuery(entry, query) {
			continue
		}
		matched = append(matched, entry)
	}

	summary := Summarize(matched)
	page := matched
	if len(page) > limit {
		page = page[:limit]
	}

	return LogQueryResult{
		Logs:         page,
		Summary:      summary,
		TotalStored:  len(all),
		TotalMatched: len(matched),
		FiltersAvailable: FiltersAvailable{
			Models:      sortedKeys(modelSet),
			Credentials: sortedKeys(credSet),
		},
	}
}

// Clear atomically truncates requests.jsonl and returns how many entries were cleared.
func (s *Store) Clear() (int, error) {
	if s.logPath == nil {
		return 0, nil
	}
	path := s.logPath()
	if path == "" {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	cleared := 0
	if raw, err := os.ReadFile(path); err == nil {
		cleared = len(SplitLines(string(raw)))
	} else if os.IsNotExist(err) {
		return 0, nil
	}
	if err := writeFileAtomic(path, nil, 0o600); err != nil {
		return 0, err
	}
	return cleared, nil
}

func (s *Store) readAllNewestFirst() []RequestLog {
	if s.logPath == nil {
		return []RequestLog{}
	}
	path := s.logPath()
	if path == "" {
		return []RequestLog{}
	}
	s.mu.Lock()
	raw, err := os.ReadFile(path)
	s.mu.Unlock()
	if err != nil {
		return []RequestLog{}
	}
	lines := SplitLines(string(raw))
	out := make([]RequestLog, 0, len(lines))
	for i := len(lines) - 1; i >= 0; i-- {
		var entry RequestLog
		if json.Unmarshal([]byte(lines[i]), &entry) == nil {
			out = append(out, entry)
		}
	}
	return out
}

func matchesStatusClass(status int, class string) bool {
	switch class {
	case "", "all":
		return true
	case "success":
		return status >= 200 && status < 400
	case "2xx":
		return status >= 200 && status < 300
	case "error":
		return status < 200 || status >= 400
	case "4xx":
		return status >= 400 && status < 500
	case "5xx":
		return status >= 500
	case "499":
		return status == 499
	case "504":
		return status == 504
	default:
		return true
	}
}

func matchesQuery(entry RequestLog, q string) bool {
	for _, field := range []string{
		entry.Model,
		entry.Upstream,
		entry.Credential,
		entry.Error,
		entry.CacheKey,
		entry.CacheAffinity,
		entry.PrefixHash,
		entry.Endpoint,
		entry.Protocol,
		entry.RemoteAddr,
		entry.UpstreamRequestID,
		entry.Transport,
	} {
		if field != "" && strings.Contains(strings.ToLower(field), q) {
			return true
		}
	}
	return false
}

func sortedKeys(m map[string]struct{}) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Summarize computes aggregate KPIs, percentiles, status counts, and
// per-model/per-credential breakdowns over non-probe entries.
func Summarize(logs []RequestLog) LogSummary {
	var summary LogSummary
	var ttfbTotal, durationTotal, generationMs int64
	ttfbSamples := make([]int64, 0, len(logs))
	durationSamples := make([]int64, 0, len(logs))

	type modelAgg struct {
		ModelBreakdown
		ttfbTotal     int64
		durationTotal int64
	}
	type credAgg struct {
		CredentialBreakdown
		ttfbTotal int64
	}
	byModel := map[string]*modelAgg{}
	byCred := map[string]*credAgg{}

	for _, entry := range logs {
		if entry.Probe {
			continue
		}
		summary.Requests++
		if entry.Stream {
			summary.Streams++
		}
		isSuccess := entry.Status >= 200 && entry.Status < 400
		if isSuccess {
			summary.Success++
		} else {
			summary.Errors++
		}

		switch {
		case entry.Status == 499:
			summary.StatusCounts.Four99++
		case entry.Status == 504:
			summary.StatusCounts.Five04++
		case entry.Status >= 200 && entry.Status < 400:
			summary.StatusCounts.TwoXX++
		case entry.Status >= 400 && entry.Status < 500:
			summary.StatusCounts.FourXX++
		default:
			summary.StatusCounts.FiveXX++
		}

		if entry.TTFBMs > 0 {
			ttfbTotal += entry.TTFBMs
			ttfbSamples = append(ttfbSamples, entry.TTFBMs)
		}
		if entry.DurationMs > 0 {
			durationTotal += entry.DurationMs
			durationSamples = append(durationSamples, entry.DurationMs)
		}

		summary.PromptTokens += entry.PromptTokens
		summary.CompletionTokens += entry.CompletionTokens
		summary.CachedTokens += entry.CachedTokens

		if entry.CompletionTokens > 0 && entry.DurationMs > 0 {
			generation := entry.DurationMs - entry.TTFBMs
			if generation <= 0 {
				generation = entry.DurationMs
			}
			generationMs += generation
		}

		if entry.Model != "" {
			agg, ok := byModel[entry.Model]
			if !ok {
				agg = &modelAgg{ModelBreakdown: ModelBreakdown{Model: entry.Model}}
				byModel[entry.Model] = agg
			}
			agg.Requests++
			if !isSuccess {
				agg.Errors++
			}
			if entry.TTFBMs > 0 {
				agg.ttfbTotal += entry.TTFBMs
			}
			if entry.DurationMs > 0 {
				agg.durationTotal += entry.DurationMs
			}
			agg.PromptTokens += entry.PromptTokens
			agg.CachedTokens += entry.CachedTokens
			agg.CompletionTokens += entry.CompletionTokens
		}

		if entry.Credential != "" {
			agg, ok := byCred[entry.Credential]
			if !ok {
				agg = &credAgg{CredentialBreakdown: CredentialBreakdown{Credential: entry.Credential}}
				byCred[entry.Credential] = agg
			}
			agg.Requests++
			if !isSuccess {
				agg.Errors++
			}
			if entry.TTFBMs > 0 {
				agg.ttfbTotal += entry.TTFBMs
			}
		}
	}

	if summary.Requests > 0 {
		sr := roundRate(float64(summary.Success) / float64(summary.Requests))
		avgTTFB := ttfbTotal / int64(summary.Requests)
		avgDur := durationTotal / int64(summary.Requests)
		summary.SuccessRate = &sr
		summary.AvgTTFBMs = &avgTTFB
		summary.AvgDurationMs = &avgDur
	}
	if generationMs > 0 {
		tps := roundRate(float64(summary.CompletionTokens) * 1000 / float64(generationMs))
		summary.TokensPerSecond = &tps
	}
	if summary.PromptTokens > 0 {
		chr := roundRate(float64(summary.CachedTokens) / float64(summary.PromptTokens))
		summary.CacheHitRate = &chr
	}
	if len(ttfbSamples) > 0 {
		p50 := percentileInt64(ttfbSamples, 0.50)
		p95 := percentileInt64(ttfbSamples, 0.95)
		summary.P50TTFBMs = &p50
		summary.P95TTFBMs = &p95
	}
	if len(durationSamples) > 0 {
		p95Dur := percentileInt64(durationSamples, 0.95)
		summary.P95DurationMs = &p95Dur
	}

	summary.ByModel = make([]ModelBreakdown, 0, len(byModel))
	for _, agg := range byModel {
		if agg.Requests > 0 {
			agg.AvgTTFBMs = agg.ttfbTotal / int64(agg.Requests)
			agg.AvgDurationMs = agg.durationTotal / int64(agg.Requests)
		}
		summary.ByModel = append(summary.ByModel, agg.ModelBreakdown)
	}
	sort.Slice(summary.ByModel, func(i, j int) bool {
		if summary.ByModel[i].Requests != summary.ByModel[j].Requests {
			return summary.ByModel[i].Requests > summary.ByModel[j].Requests
		}
		return summary.ByModel[i].Model < summary.ByModel[j].Model
	})

	summary.ByCredential = make([]CredentialBreakdown, 0, len(byCred))
	for _, agg := range byCred {
		if agg.Requests > 0 {
			agg.AvgTTFBMs = agg.ttfbTotal / int64(agg.Requests)
		}
		summary.ByCredential = append(summary.ByCredential, agg.CredentialBreakdown)
	}
	sort.Slice(summary.ByCredential, func(i, j int) bool {
		if summary.ByCredential[i].Requests != summary.ByCredential[j].Requests {
			return summary.ByCredential[i].Requests > summary.ByCredential[j].Requests
		}
		return summary.ByCredential[i].Credential < summary.ByCredential[j].Credential
	})

	return summary
}

func percentileInt64(samples []int64, p float64) int64 {
	if len(samples) == 0 {
		return 0
	}
	sorted := append([]int64(nil), samples...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	rank := int(float64(len(sorted)-1)*p + 0.5)
	if rank < 0 {
		rank = 0
	}
	if rank >= len(sorted) {
		rank = len(sorted) - 1
	}
	return sorted[rank]
}

func roundRate(value float64) float64 {
	return float64(int64(value*10000+0.5)) / 10000
}

// SplitLines splits LF-separated non-empty lines.
func SplitLines(text string) []string {
	var lines []string
	start := 0
	for i := 0; i < len(text); i++ {
		if text[i] == '\n' {
			if i > start {
				lines = append(lines, text[start:i])
			}
			start = i + 1
		}
	}
	if start < len(text) {
		lines = append(lines, text[start:])
	}
	return lines
}

// JoinLines joins lines with trailing newlines.
func JoinLines(lines []string) string {
	var builder strings.Builder
	size := 0
	for _, line := range lines {
		size += len(line) + 1
	}
	builder.Grow(size)
	for _, line := range lines {
		builder.WriteString(line)
		builder.WriteByte('\n')
	}
	return builder.String()
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if len(data) > 0 {
		if _, err := tmp.Write(data); err != nil {
			_ = tmp.Close()
			return err
		}
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
