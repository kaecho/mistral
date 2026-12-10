package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/config"
)

const (
	// WhoamiPath returns plan_type ("CHAT", "API", "MISTRAL_CODE") on console.mistral.ai.
	WhoamiPath = "/api/vibe/whoami"
	// RequestTimeout bounds one billing API read.
	RequestTimeout = 8 * time.Second
	// ExhaustedPercent is the threshold at which a monthly allowance is considered spent.
	ExhaustedPercent = 100.0
	// WhoamiCacheTTL is how long a credential's plan_type lookup is cached.
	WhoamiCacheTTL = 6 * time.Hour
	// SuspectTTL bounds how long a 402 suspect block holds if billing cannot be re-read.
	SuspectTTL = 10 * time.Minute
)

// HTTPGetter executes a single GET request for billing reads.
type HTTPGetter func(ctx context.Context, current config.Settings, cred config.Credential, callbackID, url string) (status int, body []byte, err error)

// QuotaBudget represents one included monthly allowance (API or Vibe Code).
type QuotaBudget struct {
	UsagePercentage float64   `json:"usage_percentage"`
	InitialBudget   float64   `json:"initial_budget"`
	Currency        string    `json:"currency,omitempty"`
	ResetAt         time.Time `json:"reset_at,omitempty"`
	PaygEnabled     bool      `json:"payg_enabled,omitempty"`
}

// Exhausted reports whether this allowance cannot fund more usage until ResetAt.
func (b *QuotaBudget) Exhausted(now time.Time) bool {
	if b == nil || b.PaygEnabled {
		return false
	}
	if b.UsagePercentage < ExhaustedPercent {
		return false
	}
	if !b.ResetAt.IsZero() && !now.Before(b.ResetAt) {
		return false
	}
	return true
}

// QuotaSnapshot is the cached billing state for one credential (and the on-disk
// schema of plugin-data/mistral/quota.json).
type QuotaSnapshot struct {
	PlanName        string       `json:"plan_name,omitempty"`
	PlanType        string       `json:"plan_type,omitempty"`
	Applicable      string       `json:"applicable,omitempty"`
	WhoamiFetchedAt time.Time    `json:"whoami_fetched_at,omitempty"`
	Enterprise      bool         `json:"enterprise,omitempty"`
	Currency        string       `json:"currency,omitempty"`
	API             *QuotaBudget `json:"api,omitempty"`
	Vibe            *QuotaBudget `json:"vibe,omitempty"`
	FetchedAt       time.Time    `json:"fetched_at"`
	Error           string       `json:"error,omitempty"`
}

// Clone returns a deep copy of the snapshot so callers cannot mutate shared pointers.
func (s QuotaSnapshot) Clone() QuotaSnapshot {
	cp := s
	if s.API != nil {
		b := *s.API
		cp.API = &b
	}
	if s.Vibe != nil {
		b := *s.Vibe
		cp.Vibe = &b
	}
	return cp
}

// ResolveApplicable dynamically resolves which bucket applies for the given
// vibeBilling setting ("vibe", "api", or "" when the selected bucket is absent).
func (s QuotaSnapshot) ResolveApplicable(vibeBilling bool) string {
	if vibeBilling {
		if s.Vibe != nil {
			return "vibe"
		}
		return ""
	}
	if s.API != nil {
		return "api"
	}
	return ""
}

// ApplicableBudgetFor returns the active budget for the given vibeBilling mode.
func (s QuotaSnapshot) ApplicableBudgetFor(vibeBilling bool) *QuotaBudget {
	if vibeBilling {
		return s.Vibe
	}
	return s.API
}

// AutoDisabledFor dynamically reports whether the credential's active allowance
// for the current vibeBilling setting is spent.
func (s QuotaSnapshot) AutoDisabledFor(vibeBilling bool, now time.Time) bool {
	return s.ApplicableBudgetFor(vibeBilling).Exhausted(now)
}

// ApplicableResetFor returns the reset timestamp for the active allowance.
func (s QuotaSnapshot) ApplicableResetFor(vibeBilling bool) time.Time {
	if b := s.ApplicableBudgetFor(vibeBilling); b != nil {
		return b.ResetAt
	}
	return time.Time{}
}

// HaveBudgets reports whether either API or Vibe allowance data is populated.
func (s QuotaSnapshot) HaveBudgets() bool {
	return s.API != nil || s.Vibe != nil
}

// QuotaBudgetView is the JSON view of one monthly budget in PublicState.
type QuotaBudgetView struct {
	UsagePercentage float64 `json:"usage_percentage"`
	InitialBudget   float64 `json:"initial_budget"`
	Currency        string  `json:"currency"`
	Used            float64 `json:"used"`
	Remaining       float64 `json:"remaining"`
	PaygEnabled     bool    `json:"payg_enabled"`
	ResetAt         string  `json:"reset_at"`
	Exhausted       bool    `json:"exhausted"`
}

// QuotaView is the JSON view of a credential's quota state in PublicState.
type QuotaView struct {
	Plan         string           `json:"plan"`
	Scope        string           `json:"scope"`
	Applicable   string           `json:"applicable"`
	Enterprise   bool             `json:"enterprise"`
	Currency     string           `json:"currency"`
	Monitoring   bool             `json:"monitoring"`
	FetchedAt    string           `json:"fetched_at"`
	AgeSeconds   int              `json:"age_seconds"`
	API          *QuotaBudgetView `json:"api"`
	Vibe         *QuotaBudgetView `json:"vibe"`
	AutoDisabled bool             `json:"auto_disabled"`
	ResetAt      string           `json:"reset_at"`
	Error        string           `json:"error,omitempty"`
	SuspectUntil string           `json:"suspect_until,omitempty"`
}

type budgetJSON struct {
	UsagePercentage *float64        `json:"usage_percentage"`
	InitialBudget   *float64        `json:"initial_budget"`
	Currency        string          `json:"currency"`
	ResetAt         json.RawMessage `json:"reset_at"`
	PaygEnabled     *bool           `json:"payg_enabled"`
}

type budgetEnvelopeJSON struct {
	PlanName        string          `json:"plan_name"`
	PaygEnabled     *bool           `json:"payg_enabled"`
	VibePaygEnabled *bool           `json:"vibe_payg_enabled"`
	Enterprise      bool            `json:"enterprise"`
	VibeBudget      *budgetJSON     `json:"vibe_budget"`
	APIBudget       *budgetJSON     `json:"api_budget"`
	UsagePercentage *float64        `json:"usage_percentage"`
	InitialBudget   *float64        `json:"initial_budget"`
	Currency        string          `json:"currency"`
	ResetAt         json.RawMessage `json:"reset_at"`
}

type whoamiJSON struct {
	PlanType string `json:"plan_type"`
	PlanName string `json:"plan_name"`
}

type subscriptionJSON struct {
	PlanName        string `json:"plan_name"`
	PaygEnabled     *bool  `json:"payg_enabled"`
	VibePaygEnabled *bool  `json:"vibe_payg_enabled"`
	Enterprise      bool   `json:"enterprise"`
}

// ParseQuotaSnapshot merges subscription, budget, and whoami JSON payloads.
func ParseQuotaSnapshot(subscriptionBody, budgetBody, whoamiBody []byte, fetchedAt time.Time) QuotaSnapshot {
	snapshot := QuotaSnapshot{FetchedAt: fetchedAt}
	var subscription subscriptionJSON
	if len(subscriptionBody) > 0 && json.Unmarshal(subscriptionBody, &subscription) == nil {
		snapshot.PlanName = strings.TrimSpace(subscription.PlanName)
		snapshot.Enterprise = subscription.Enterprise
	}
	var whoami whoamiJSON
	if len(whoamiBody) > 0 && json.Unmarshal(whoamiBody, &whoami) == nil {
		snapshot.PlanType = strings.TrimSpace(whoami.PlanType)
		if snapshot.PlanName == "" {
			snapshot.PlanName = strings.TrimSpace(whoami.PlanName)
		}
	}
	var envelope budgetEnvelopeJSON
	if len(budgetBody) == 0 || json.Unmarshal(budgetBody, &envelope) != nil {
		return snapshot
	}
	snapshot.Currency = envelope.Currency
	payg := false
	if subscription.PaygEnabled != nil {
		payg = *subscription.PaygEnabled
	} else if envelope.PaygEnabled != nil {
		payg = *envelope.PaygEnabled
	}
	if envelope.APIBudget != nil {
		snapshot.API = makeBudget(envelope.APIBudget, envelope.Currency, payg)
	} else if envelope.UsagePercentage != nil || envelope.InitialBudget != nil {
		snapshot.API = makeBudget(&budgetJSON{
			UsagePercentage: envelope.UsagePercentage,
			InitialBudget:   envelope.InitialBudget,
			Currency:        envelope.Currency,
			ResetAt:         envelope.ResetAt,
			PaygEnabled:     envelope.PaygEnabled,
		}, envelope.Currency, payg)
	}
	vibePayg := payg
	if subscription.VibePaygEnabled != nil {
		vibePayg = *subscription.VibePaygEnabled
	}
	if envelope.VibeBudget != nil {
		snapshot.Vibe = makeBudget(envelope.VibeBudget, envelope.Currency, vibePayg)
	}
	snapshot.Applicable = snapshot.ResolveApplicable(false)
	return snapshot
}

func makeBudget(raw *budgetJSON, fallbackCurrency string, fallbackPayg bool) *QuotaBudget {
	if raw == nil {
		return nil
	}
	budget := &QuotaBudget{Currency: raw.Currency, PaygEnabled: fallbackPayg}
	if budget.Currency == "" {
		budget.Currency = fallbackCurrency
	}
	if raw.UsagePercentage != nil {
		budget.UsagePercentage = *raw.UsagePercentage
	}
	if raw.InitialBudget != nil {
		budget.InitialBudget = *raw.InitialBudget
	}
	if raw.PaygEnabled != nil {
		budget.PaygEnabled = *raw.PaygEnabled
	}
	budget.ResetAt = parseResetRaw(raw.ResetAt)
	return budget
}

// ParseResetTime parses RFC3339, bare timestamps, dates, or unix timestamps.
func ParseResetTime(value string) time.Time {
	value = strings.TrimSpace(value)
	if value == "" {
		return time.Time{}
	}
	for _, layout := range []string{time.RFC3339Nano, time.RFC3339, "2006-01-02T15:04:05", "2006-01-02"} {
		if parsed, err := time.Parse(layout, value); err == nil {
			return parsed
		}
	}
	if unix, err := json.Number(value).Float64(); err == nil && unix > 0 {
		return time.Unix(int64(unix), 0)
	}
	return time.Time{}
}

func parseResetRaw(raw json.RawMessage) time.Time {
	if len(raw) == 0 {
		return time.Time{}
	}
	var text string
	if json.Unmarshal(raw, &text) == nil {
		return ParseResetTime(text)
	}
	var number float64
	if json.Unmarshal(raw, &number) == nil && number > 0 {
		return time.Unix(int64(number), 0)
	}
	return time.Time{}
}

// Manager owns quota snapshots, 402 suspect marks, lock-free atomic quota.json
// persistence, and the cancellable background monitor loop.
type Manager struct {
	mu          sync.Mutex
	snapshots   map[string]QuotaSnapshot
	suspects    map[string]time.Time
	cacheLoaded bool

	saveMu sync.Mutex

	cachePath func() string
	getter    HTTPGetter
	now       func() time.Time

	monitorMu     sync.Mutex
	monitorCancel context.CancelFunc
	monitorWG     sync.WaitGroup
	wake          chan struct{}
}

// NewManager creates an isolated billing Manager.
func NewManager(cachePath func() string, getter HTTPGetter) *Manager {
	return &Manager{
		snapshots: map[string]QuotaSnapshot{},
		suspects:  map[string]time.Time{},
		cachePath: cachePath,
		getter:    getter,
		now:       time.Now,
		wake:      make(chan struct{}, 1),
	}
}

// SetClock overrides the time source for deterministic unit tests.
func (m *Manager) SetClock(now func() time.Time) {
	m.mu.Lock()
	if now == nil {
		m.now = time.Now
	} else {
		m.now = now
	}
	m.mu.Unlock()
}

func (m *Manager) currentTime() time.Time {
	m.mu.Lock()
	fn := m.now
	m.mu.Unlock()
	if fn == nil {
		return time.Now()
	}
	return fn()
}

func (m *Manager) ensureLoaded() {
	m.mu.Lock()
	if m.cacheLoaded {
		m.mu.Unlock()
		return
	}
	path := ""
	if m.cachePath != nil {
		path = m.cachePath()
	}
	m.mu.Unlock()

	// Perform disk read outside m.mu so hot callers don't stall on I/O.
	var loaded map[string]QuotaSnapshot
	if path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			var doc struct {
				Snapshots map[string]QuotaSnapshot `json:"snapshots"`
			}
			if json.Unmarshal(raw, &doc) == nil && len(doc.Snapshots) > 0 {
				loaded = doc.Snapshots
			}
		}
	}

	m.mu.Lock()
	if !m.cacheLoaded {
		m.cacheLoaded = true
		for id, snap := range loaded {
			if _, exists := m.snapshots[id]; !exists {
				m.snapshots[id] = snap
			}
		}
	}
	m.mu.Unlock()
}

// SnapshotFor returns a cloned snapshot for credentialID.
func (m *Manager) SnapshotFor(credentialID string) (QuotaSnapshot, bool) {
	m.ensureLoaded()
	m.mu.Lock()
	defer m.mu.Unlock()
	snap, ok := m.snapshots[credentialID]
	if !ok {
		return QuotaSnapshot{}, false
	}
	return snap.Clone(), true
}

// SetSnapshot updates the cached snapshot for credentialID and writes
// quota.json atomically WITHOUT holding m.mu during disk I/O.
func (m *Manager) SetSnapshot(credentialID string, snapshot QuotaSnapshot) {
	m.ensureLoaded()
	m.mu.Lock()
	m.snapshots[credentialID] = snapshot.Clone()
	if snapshot.Error == "" {
		if markedAt, marked := m.suspects[credentialID]; !marked || !snapshot.FetchedAt.Before(markedAt) {
			delete(m.suspects, credentialID)
		}
	}
	copyForDisk := m.cloneSnapshotsLocked()
	path := ""
	if m.cachePath != nil {
		path = m.cachePath()
	}
	m.mu.Unlock()

	m.writeCacheToDisk(path, copyForDisk)
}

// DropSnapshot removes cached quota and suspect state for credentialID.
func (m *Manager) DropSnapshot(credentialID string) {
	m.ensureLoaded()
	m.mu.Lock()
	delete(m.snapshots, credentialID)
	delete(m.suspects, credentialID)
	copyForDisk := m.cloneSnapshotsLocked()
	path := ""
	if m.cachePath != nil {
		path = m.cachePath()
	}
	m.mu.Unlock()

	m.writeCacheToDisk(path, copyForDisk)
}

func (m *Manager) cloneSnapshotsLocked() map[string]QuotaSnapshot {
	out := make(map[string]QuotaSnapshot, len(m.snapshots))
	for id, snap := range m.snapshots {
		out[id] = snap.Clone()
	}
	return out
}

func (m *Manager) writeCacheToDisk(path string, snapshots map[string]QuotaSnapshot) {
	if path == "" {
		return
	}
	m.saveMu.Lock()
	defer m.saveMu.Unlock()

	raw, err := json.Marshal(map[string]any{
		"snapshots": snapshots,
		"saved_at":  m.currentTime().UTC(),
	})
	if err != nil {
		return
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(dir, ".quota.json.*.tmp")
	if err != nil {
		return
	}
	tmpPath := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()
	if _, err := tmp.Write(raw); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return
	}
	if err := tmp.Close(); err != nil {
		return
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return
	}
	cleanup = false
}

// MarkSuspect marks credentialID as temporarily quota-paused after a 402.
func (m *Manager) MarkSuspect(credentialID string) {
	if strings.TrimSpace(credentialID) == "" {
		return
	}
	m.ensureLoaded()
	now := m.currentTime()
	m.mu.Lock()
	m.suspects[credentialID] = now
	m.mu.Unlock()
}

// ClearSuspect clears 402 suspect state for one credential, or all when empty.
func (m *Manager) ClearSuspect(credentialID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if strings.TrimSpace(credentialID) == "" {
		m.suspects = map[string]time.Time{}
		return
	}
	delete(m.suspects, credentialID)
}

// SuspectUntil returns the suspect expiry time if credentialID is currently
// 402-suspect-blocked, or zero time otherwise.
func (m *Manager) SuspectUntil(credentialID string) time.Time {
	if strings.TrimSpace(credentialID) == "" {
		return time.Time{}
	}
	m.ensureLoaded()
	now := m.currentTime()
	m.mu.Lock()
	defer m.mu.Unlock()
	markedAt, ok := m.suspects[credentialID]
	if !ok {
		return time.Time{}
	}
	until := markedAt.Add(SuspectTTL)
	if !now.Before(until) {
		delete(m.suspects, credentialID)
		return time.Time{}
	}
	if snap, found := m.snapshots[credentialID]; found && snap.Error == "" && !snap.FetchedAt.Before(markedAt) {
		delete(m.suspects, credentialID)
		return time.Time{}
	}
	return until
}

// SuspectBlocked reports whether credentialID is currently blocked due to a recent 402.
func (m *Manager) SuspectBlocked(credentialID string) bool {
	return !m.SuspectUntil(credentialID).IsZero()
}

// ExhaustedFor dynamically checks whether credentialID's active monthly
// allowance (resolved against current.VibeBilling) is spent.
func (m *Manager) ExhaustedFor(current config.Settings, credentialID string) bool {
	if !current.QuotaMonitoring {
		return false
	}
	if m.SuspectBlocked(credentialID) {
		return true
	}
	snapshot, ok := m.SnapshotFor(credentialID)
	if !ok || snapshot.Error != "" || !snapshot.HaveBudgets() {
		return false
	}
	return snapshot.AutoDisabledFor(current.VibeBilling, m.currentTime())
}

// FetchSnapshot queries subscription, budget, and optional whoami endpoints
// for one credential, redacting API keys from any error output.
func (m *Manager) FetchSnapshot(ctx context.Context, current config.Settings, cred config.Credential, callbackID string, previous QuotaSnapshot) QuotaSnapshot {
	started := m.currentTime()
	base := strings.TrimRight(current.BaseURL, "/")
	var subscriptionBody, budgetBody, whoamiBody []byte
	var subscriptionErr, budgetErr error

	status, body, err := m.httpGet(ctx, current, cred, callbackID, base+"/billing/subscription")
	switch {
	case err != nil:
		subscriptionErr = fmt.Errorf("%s", abi.RedactSecret(err.Error(), cred.APIKey))
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound:
		subscriptionErr = fmt.Errorf("billing subscription unavailable (HTTP %d)", status)
	case status < 200 || status >= 400:
		subscriptionErr = fmt.Errorf("billing subscription HTTP %d: %s", status, abi.TruncateText(abi.RedactSecret(string(body), cred.APIKey), 200))
	default:
		subscriptionBody = body
	}

	status, body, err = m.httpGet(ctx, current, cred, callbackID, base+"/billing/budget")
	switch {
	case err != nil:
		budgetErr = fmt.Errorf("%s", abi.RedactSecret(err.Error(), cred.APIKey))
	case status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusNotFound:
		budgetErr = fmt.Errorf("billing budget unavailable (HTTP %d)", status)
	case status < 200 || status >= 400:
		budgetErr = fmt.Errorf("billing budget HTTP %d: %s", status, abi.TruncateText(abi.RedactSecret(string(body), cred.APIKey), 200))
	default:
		budgetBody = body
	}

	console := strings.TrimRight(strings.TrimSpace(current.ConsoleURL), "/")
	whoamiAttempted := m.currentTime()
	needWhoami := previous.WhoamiFetchedAt.IsZero() || whoamiAttempted.Sub(previous.WhoamiFetchedAt) >= WhoamiCacheTTL
	if console != "" && needWhoami {
		if status, body, err = m.httpGet(ctx, current, cred, callbackID, console+WhoamiPath); err == nil && status >= 200 && status < 400 {
			whoamiBody = body
		}
	}

	snapshot := ParseQuotaSnapshot(subscriptionBody, budgetBody, whoamiBody, started)
	if snapshot.PlanType == "" {
		snapshot.PlanType = previous.PlanType
	}
	if needWhoami {
		snapshot.WhoamiFetchedAt = whoamiAttempted
	} else {
		snapshot.WhoamiFetchedAt = previous.WhoamiFetchedAt
	}
	snapshot.Applicable = snapshot.ResolveApplicable(current.VibeBilling)

	switch {
	case snapshot.HaveBudgets():
	case budgetErr != nil:
		snapshot.Error = budgetErr.Error()
	case subscriptionErr != nil:
		snapshot.Error = subscriptionErr.Error()
	default:
		snapshot.Error = "billing returned no allowance data"
	}
	return snapshot
}

func (m *Manager) httpGet(ctx context.Context, current config.Settings, cred config.Credential, callbackID, url string) (int, []byte, error) {
	if m.getter == nil {
		return 0, nil, fmt.Errorf("billing HTTP getter not configured")
	}
	reqCtx, cancel := context.WithTimeout(ctx, RequestTimeout)
	defer cancel()
	return m.getter(reqCtx, current, cred, callbackID, url)
}

// RefreshCredential fetches and persists a fresh billing snapshot for one credential.
func (m *Manager) RefreshCredential(ctx context.Context, current config.Settings, cred config.Credential, callbackID string) QuotaSnapshot {
	if strings.TrimSpace(cred.APIKey) == "" {
		return QuotaSnapshot{Error: "credential has no API key", FetchedAt: m.currentTime()}
	}
	previous, _ := m.SnapshotFor(cred.ID)
	snapshot := m.FetchSnapshot(ctx, current, cred, callbackID, previous)
	m.SetSnapshot(cred.ID, snapshot)
	return snapshot
}

// RefreshQuotas refreshes billing for all credentials (or one when id is set).
func (m *Manager) RefreshQuotas(ctx context.Context, current config.Settings, callbackID, id string) int {
	reads := 0
	for _, cred := range current.Credentials {
		if id != "" && cred.ID != id {
			continue
		}
		if strings.TrimSpace(cred.APIKey) == "" {
			continue
		}
		m.RefreshCredential(ctx, current, cred, callbackID)
		reads++
	}
	return reads
}

// StartMonitor starts the cancellable background quota refresh loop (idempotent).
func (m *Manager) StartMonitor(getSettings func() config.Settings) {
	m.monitorMu.Lock()
	if m.monitorCancel != nil {
		m.monitorMu.Unlock()
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	m.monitorCancel = cancel
	m.monitorWG.Add(1)
	m.monitorMu.Unlock()

	go func() {
		defer m.monitorWG.Done()
		m.monitorLoop(ctx, getSettings)
	}()
}

// WakeMonitor triggers an immediate background refresh cycle.
func (m *Manager) WakeMonitor() {
	select {
	case m.wake <- struct{}{}:
	default:
	}
}

// Shutdown cleanly cancels the background quota monitor and waits for it to exit.
func (m *Manager) Shutdown() {
	m.monitorMu.Lock()
	cancel := m.monitorCancel
	m.monitorCancel = nil
	m.monitorMu.Unlock()
	if cancel != nil {
		cancel()
		m.monitorWG.Wait()
	}
}

func (m *Manager) monitorLoop(ctx context.Context, getSettings func() config.Settings) {
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case <-m.wake:
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
		}
		if ctx.Err() != nil {
			return
		}
		m.refreshForMonitor(ctx, getSettings())
		if ctx.Err() != nil {
			return
		}
		interval := time.Duration(abi.ClampInt(getSettings().QuotaRefreshSeconds, 10, 3600)) * time.Second
		timer.Reset(interval)
	}
}

func (m *Manager) refreshForMonitor(ctx context.Context, current config.Settings) {
	if !current.QuotaMonitoring {
		return
	}
	interval := time.Duration(abi.ClampInt(current.QuotaRefreshSeconds, 10, 3600)) * time.Second
	now := m.currentTime()
	for _, cred := range current.Credentials {
		if ctx.Err() != nil {
			return
		}
		if strings.TrimSpace(cred.APIKey) == "" {
			continue
		}
		if snap, ok := m.SnapshotFor(cred.ID); ok && snap.Error == "" && now.Sub(snap.FetchedAt) < interval && !m.SuspectBlocked(cred.ID) {
			continue
		}
		m.RefreshCredential(ctx, current, cred, "")
	}
}

// View builds the QuotaView DTO dynamically resolved against the current vibeBilling setting.
func (m *Manager) View(credentialID string, monitoring, vibeBilling bool) *QuotaView {
	snapshot, ok := m.SnapshotFor(credentialID)
	if !ok {
		return nil
	}
	now := m.currentTime()
	applicable := snapshot.ResolveApplicable(vibeBilling)
	suspectUntil := m.SuspectUntil(credentialID)
	autoDisabled := monitoring && (snapshot.AutoDisabledFor(vibeBilling, now) || !suspectUntil.IsZero())
	age := max(int(now.Sub(snapshot.FetchedAt).Seconds()), 0)

	return &QuotaView{
		Plan:         snapshot.PlanName,
		Scope:        snapshot.PlanType,
		Applicable:   applicable,
		Enterprise:   snapshot.Enterprise,
		Currency:     snapshot.Currency,
		Monitoring:   monitoring,
		FetchedAt:    abi.FormatTime(snapshot.FetchedAt),
		AgeSeconds:   age,
		API:          quotaBudgetView(snapshot.API, now),
		Vibe:         quotaBudgetView(snapshot.Vibe, now),
		AutoDisabled: autoDisabled,
		ResetAt:      abi.FormatTime(snapshot.ApplicableResetFor(vibeBilling)),
		Error:        snapshot.Error,
		SuspectUntil: abi.FormatTime(suspectUntil),
	}
}

func quotaBudgetView(budget *QuotaBudget, now time.Time) *QuotaBudgetView {
	if budget == nil {
		return nil
	}
	used := budget.UsagePercentage / 100 * budget.InitialBudget
	remaining := max(budget.InitialBudget-used, 0.0)
	return &QuotaBudgetView{
		UsagePercentage: budget.UsagePercentage,
		InitialBudget:   budget.InitialBudget,
		Currency:        budget.Currency,
		Used:            used,
		Remaining:       remaining,
		PaygEnabled:     budget.PaygEnabled,
		ResetAt:         abi.FormatTime(budget.ResetAt),
		Exhausted:       budget.Exhausted(now),
	}
}

// ExhaustedEnvelope builds a 429 quota_exhausted ABI envelope naming the
// earliest reset timestamp across paused credentials.
func (m *Manager) ExhaustedEnvelope(current config.Settings) []byte {
	now := m.currentTime()
	var reset time.Time
	var plan string
	for _, cred := range current.Credentials {
		snapshot, ok := m.SnapshotFor(cred.ID)
		if !ok || !snapshot.AutoDisabledFor(current.VibeBilling, now) {
			continue
		}
		credReset := snapshot.ApplicableResetFor(current.VibeBilling)
		if !credReset.IsZero() && (reset.IsZero() || credReset.Before(reset)) {
			reset = credReset
		}
		if plan == "" {
			plan = snapshot.PlanName
		}
	}
	message := "all Mistral credentials have spent their included monthly allowance and are paused"
	if plan != "" {
		message += " (" + plan + ")"
	}
	if !reset.IsZero() {
		message += "; they resume automatically after " + reset.Local().Format("2006-01-02 15:04")
	}
	return abi.ErrorEnvelope("quota_exhausted", message, http.StatusTooManyRequests)
}
