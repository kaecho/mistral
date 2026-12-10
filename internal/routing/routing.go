package routing

import (
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/config"
)

const (
	// MaxFailoverAttempts caps how many distinct credentials one request tries.
	MaxFailoverAttempts = 3
	// MaxUpstreamAttempts bounds retries on a single credential for transient faults.
	MaxUpstreamAttempts = 2
	// UpstreamRetryBackoff is the pause before an immediate same-credential retry.
	UpstreamRetryBackoff = 500 * time.Millisecond
	// UpstreamRetryAfterSecs is the Retry-After hint returned to CPA on transient exhaustion.
	UpstreamRetryAfterSecs = 20
)

// HealthState classifies the current operational state of a credential.
type HealthState string

const (
	StateHealthy     HealthState = "healthy"
	StateCooling     HealthState = "cooling"
	StateQuotaPaused HealthState = "quota_paused"
	StateDisabled    HealthState = "disabled"
	StateNoKey       HealthState = "no_key"
)

// CredentialHealth tracks per-credential failure cooldown and success metrics.
type CredentialHealth struct {
	Failures      int
	TotalFailures int
	Successes     int
	CooldownUntil time.Time
	LastError     string
	LastStatus    int
	LastChecked   time.Time
	LastLatencyMs int64
	LastSuccess   time.Time
}

// HealthView is the JSON representation of credential health in PublicState.
type HealthView struct {
	State               HealthState `json:"state"`
	Failures            int         `json:"failures"`
	CooldownUntil       string      `json:"cooldown_until"`
	CooldownLeftSeconds int         `json:"cooldown_left_seconds"`
	LastError           string      `json:"last_error"`
	LastStatus          int         `json:"last_status"`
	LastChecked         string      `json:"last_checked"`
	LastLatencyMs       int64       `json:"last_latency_ms"`
	Successes           int         `json:"successes"`
	TotalFailures       int         `json:"total_failures"`
	LastSuccess         string      `json:"last_success"`
}

// Tracker manages per-credential health, exponential cooldowns, and candidate
// ordering (priority or round-robin within priority tiers) for a single runtime.
type Tracker struct {
	mu      sync.Mutex
	health  map[string]CredentialHealth
	rrIndex atomic.Uint64
	now     func() time.Time
}

// NewTracker constructs an isolated credential health tracker.
func NewTracker() *Tracker {
	return &Tracker{
		health: map[string]CredentialHealth{},
		now:    time.Now,
	}
}

// SetClock overrides the time source for deterministic unit tests.
func (t *Tracker) SetClock(now func() time.Time) {
	t.mu.Lock()
	if now == nil {
		t.now = time.Now
	} else {
		t.now = now
	}
	t.mu.Unlock()
}

func (t *Tracker) currentTime() time.Time {
	t.mu.Lock()
	fn := t.now
	t.mu.Unlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

// Candidates orders enabled credentials with API keys (healthy before cooling).
// When advanceRR is true and routing strategy is round-robin, each priority tier
// rotates cleanly across calls.
func (t *Tracker) Candidates(s config.Settings, advanceRR bool) []config.Credential {
	healthy := make([]config.Credential, 0, len(s.Credentials))
	cooling := make([]config.Credential, 0, len(s.Credentials))
	now := t.currentTime()

	t.mu.Lock()
	for _, item := range s.Credentials {
		if item.Disabled || strings.TrimSpace(item.APIKey) == "" {
			continue
		}
		h := t.health[item.ID]
		if !h.CooldownUntil.IsZero() && now.Before(h.CooldownUntil) {
			cooling = append(cooling, item)
		} else {
			healthy = append(healthy, item)
		}
	}
	t.mu.Unlock()

	sortCredentials(healthy)
	sortCredentials(cooling)

	if config.NormalizeRoutingStrategy(s.RoutingStrategy) == config.RoutingRoundRobin {
		var offset uint64
		if advanceRR {
			offset = t.rrIndex.Add(1) - 1
		} else {
			offset = t.rrIndex.Load()
		}
		rotatePriorityTiers(healthy, offset)
		rotatePriorityTiers(cooling, offset)
	}

	return append(healthy, cooling...)
}

// AvailableCandidates returns ordered credentials filtered by quota availability.
func (t *Tracker) AvailableCandidates(s config.Settings, isExhausted func(credID string) bool, advanceRR bool) []config.Credential {
	items := t.Candidates(s, advanceRR)
	if !s.QuotaMonitoring || isExhausted == nil {
		return items
	}
	filtered := make([]config.Credential, 0, len(items))
	for _, item := range items {
		if isExhausted(item.ID) {
			continue
		}
		filtered = append(filtered, item)
	}
	return filtered
}

// SelectCredential picks a specific credential by ID (if non-empty) or the
// highest-ranked usable candidate.
func (t *Tracker) SelectCredential(s config.Settings, id string) (config.Credential, bool) {
	if id = strings.TrimSpace(id); id != "" {
		for _, item := range s.Credentials {
			if item.ID == id {
				return item, strings.TrimSpace(item.APIKey) != ""
			}
		}
		return config.Credential{}, false
	}
	items := t.Candidates(s, false)
	if len(items) == 0 {
		return config.Credential{}, false
	}
	return items[0], true
}

func sortCredentials(items []config.Credential) {
	sort.SliceStable(items, func(i, j int) bool {
		return items[i].Priority > items[j].Priority
	})
}

// rotatePriorityTiers rotates items sharing the same Priority value so
// round-robin distributes load evenly across equal-priority keys while still
// honoring explicit priority tiers.
func rotatePriorityTiers(items []config.Credential, offset uint64) {
	n := len(items)
	for start := 0; start < n; {
		end := start + 1
		for end < n && items[end].Priority == items[start].Priority {
			end++
		}
		tierLen := end - start
		if tierLen > 1 {
			shift := int(offset % uint64(tierLen))
			if shift > 0 {
				tier := items[start:end]
				buf := make([]config.Credential, tierLen)
				copy(buf, tier[shift:])
				copy(buf[tierLen-shift:], tier[:shift])
				copy(tier, buf)
			}
		}
		start = end
	}
}

// IsCooling reports whether credential id is currently inside its cooldown window.
func (t *Tracker) IsCooling(id string) bool {
	now := t.currentTime()
	t.mu.Lock()
	defer t.mu.Unlock()
	item := t.health[id]
	return !item.CooldownUntil.IsZero() && now.Before(item.CooldownUntil)
}

// Snapshot returns the raw CredentialHealth record for id.
func (t *Tracker) Snapshot(id string) CredentialHealth {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.health[id]
}

// View builds the HealthView DTO for a credential including its derived state.
func (t *Tracker) View(cred config.Credential, quotaPaused bool) HealthView {
	now := t.currentTime()
	h := t.Snapshot(cred.ID)
	cooling := !h.CooldownUntil.IsZero() && now.Before(h.CooldownUntil)
	left := 0
	if cooling {
		rem := h.CooldownUntil.Sub(now)
		if rem > 0 {
			left = int(rem.Round(time.Second) / time.Second)
		}
	}
	state := StateHealthy
	switch {
	case cred.Disabled:
		state = StateDisabled
	case strings.TrimSpace(cred.APIKey) == "":
		state = StateNoKey
	case quotaPaused:
		state = StateQuotaPaused
	case cooling:
		state = StateCooling
	}
	return HealthView{
		State:               state,
		Failures:            h.Failures,
		CooldownUntil:       abi.FormatTime(h.CooldownUntil),
		CooldownLeftSeconds: left,
		LastError:           h.LastError,
		LastStatus:          h.LastStatus,
		LastChecked:         abi.FormatTime(h.LastChecked),
		LastLatencyMs:       h.LastLatencyMs,
		Successes:           h.Successes,
		TotalFailures:       h.TotalFailures,
		LastSuccess:         abi.FormatTime(h.LastSuccess),
	}
}

// RecordSuccess resets consecutive failures and cooldown for id and increments successes.
func (t *Tracker) RecordSuccess(id string) {
	if id == "" {
		return
	}
	now := t.currentTime()
	t.mu.Lock()
	defer t.mu.Unlock()
	item := t.health[id]
	item.Failures = 0
	item.Successes++
	item.CooldownUntil = time.Time{}
	item.LastError = ""
	item.LastStatus = http.StatusOK
	item.LastSuccess = now
	t.health[id] = item
}

// RecordFailure records a failed call and applies exponential backoff cooldown
// when status is retryable and baseCooldownSeconds > 0.
func (t *Tracker) RecordFailure(id string, status int, message string, baseCooldownSeconds int) {
	if id == "" {
		return
	}
	now := t.currentTime()
	t.mu.Lock()
	defer t.mu.Unlock()
	item := t.health[id]
	item.Failures++
	item.TotalFailures++
	item.LastStatus = status
	item.LastError = abi.TruncateText(message, 400)
	if RetryableStatus(status) {
		if baseCooldownSeconds <= 0 {
			item.CooldownUntil = time.Time{}
		} else {
			multiplier := 1 << min(item.Failures-1, 4)
			seconds := baseCooldownSeconds * multiplier
			if seconds > 900 {
				seconds = 900
			}
			item.CooldownUntil = now.Add(time.Duration(seconds) * time.Second)
		}
	}
	t.health[id] = item
}

// RecordProbe records the outcome and latency of an active probe.
func (t *Tracker) RecordProbe(id string, status int, latency time.Duration, message string, baseCooldownSeconds int) {
	if id == "" {
		return
	}
	if status >= 200 && status < 400 {
		t.RecordSuccess(id)
	} else {
		t.RecordFailure(id, status, message, baseCooldownSeconds)
	}
	t.RecordLatency(id, latency)
}

// RecordLatency updates LastChecked and LastLatencyMs for id.
func (t *Tracker) RecordLatency(id string, latency time.Duration) {
	if id == "" {
		return
	}
	now := t.currentTime()
	t.mu.Lock()
	item := t.health[id]
	item.LastChecked = now
	item.LastLatencyMs = latency.Milliseconds()
	t.health[id] = item
	t.mu.Unlock()
}

// Reset clears health state for one credential, or all credentials when id is empty.
func (t *Tracker) Reset(id string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if strings.TrimSpace(id) == "" {
		t.health = map[string]CredentialHealth{}
		return
	}
	delete(t.health, id)
}

// DropMissing removes tracked health entries for credentials no longer in settings.
func (t *Tracker) DropMissing(s config.Settings) {
	known := make(map[string]bool, len(s.Credentials))
	for _, item := range s.Credentials {
		known[item.ID] = true
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	for id := range t.health {
		if !known[id] {
			delete(t.health, id)
		}
	}
}

// CredentialFaultStatus reports upstream statuses that warrant failing over to
// another credential. Includes 402 Payment Required so a spent credential fails
// over to the next key on the current request.
func CredentialFaultStatus(status int) bool {
	switch status {
	case 0, http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusForbidden,
		http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests:
		return true
	}
	return status >= 500
}

// RetryableStatus reports whether a status triggers failover and cooldown.
func RetryableStatus(status int) bool {
	return CredentialFaultStatus(status)
}

// TransientUpstreamStatus reports failures worth one immediate retry on the
// same credential. Auth/billing/rate-limit statuses (401/402/403/429) are
// excluded so failover switches credentials immediately instead.
func TransientUpstreamStatus(status int) bool {
	switch status {
	case 0, http.StatusRequestTimeout:
		return true
	}
	return status >= 500
}
