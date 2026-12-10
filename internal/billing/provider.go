package billing

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/config"
)

const (
	// ProviderDisplayName is shown on CPA's Quota Management page.
	ProviderDisplayName = "Mistral"
	// ProviderTTL bounds cached freshness for CPA quota.fetch calls.
	ProviderTTL = 5 * time.Minute
)

// QuotaFetchRequest is the request payload for CPA's quota.fetch method.
type QuotaFetchRequest struct {
	AuthID         string `json:"auth_id"`
	Provider       string `json:"provider"`
	HostCallbackID string `json:"host_callback_id"`
}

// DescribeJSON answers CPA's quota.describe method.
func DescribeJSON() []byte {
	return abi.MustOK(map[string]any{
		"supported_providers": []string{abi.PluginConfigKey},
		"display_name":        ProviderDisplayName,
		"supports_reset":      false,
	})
}

// ResetJSON answers CPA's quota.reset method.
func ResetJSON() []byte {
	return abi.MustOK(map[string]any{
		"success": false,
		"message": "the Mistral allowance resets on the billing cycle; nothing to reset",
	})
}

// FetchJSON answers CPA's quota.fetch method using pickFallback when auth_id
// does not match an explicit credential ID.
func (m *Manager) FetchJSON(ctx context.Context, request []byte, current config.Settings, pickFallback func() (config.Credential, bool)) []byte {
	var req QuotaFetchRequest
	_ = json.Unmarshal(request, &req)
	cred, ok := CredentialFor(current, req.AuthID, pickFallback)
	if !ok {
		return abi.MustOK(map[string]any{})
	}
	snapshot, cached := m.SnapshotFor(cred.ID)
	if !cached || !snapshot.HaveBudgets() || m.currentTime().Sub(snapshot.FetchedAt) > ProviderTTL {
		snapshot = m.RefreshCredential(ctx, current, cred, req.HostCallbackID)
	}
	return abi.MustOK(FetchResponse(current, cred, snapshot))
}

// CredentialFor resolves the credential described by quota.fetch.
func CredentialFor(current config.Settings, authID string, pickFallback func() (config.Credential, bool)) (config.Credential, bool) {
	authID = strings.TrimSpace(authID)
	if authID != "" {
		for _, item := range current.Credentials {
			if item.ID == authID {
				return item, true
			}
		}
	}
	if pickFallback != nil {
		return pickFallback()
	}
	for _, item := range current.Credentials {
		if !item.Disabled && strings.TrimSpace(item.APIKey) != "" {
			return item, true
		}
	}
	return config.Credential{}, false
}

// FetchResponse builds the CPA Quota Management payload with dynamically
// resolved applicable billing attribution.
func FetchResponse(current config.Settings, cred config.Credential, snapshot QuotaSnapshot) map[string]any {
	response := map[string]any{}
	planName := strings.TrimSpace(snapshot.PlanName)
	planType := strings.TrimSpace(snapshot.PlanType)
	planLabel := planName
	if planLabel == "" {
		planLabel = planType
	}
	if planLabel != "" || planType != "" {
		subscription := map[string]any{}
		if planLabel != "" {
			subscription["plan"] = planLabel
			subscription["tierName"] = planLabel
		}
		if planType != "" {
			subscription["tierId"] = planType
		}
		response["subscription"] = subscription
	}

	applicable := snapshot.ResolveApplicable(current.VibeBilling)
	summary := make([]map[string]any, 0, 2)
	groups := make([]map[string]any, 0, 2)
	prefix := ""
	if len(current.Credentials) > 1 {
		prefix = cred.Label + " · "
	}
	for _, item := range []struct {
		name   string
		key    string
		budget *QuotaBudget
	}{
		{"API allowance", "api", snapshot.API},
		{"Vibe Code allowance", "vibe", snapshot.Vibe},
	} {
		if item.budget == nil {
			continue
		}
		used := item.budget.InitialBudget * item.budget.UsagePercentage / 100
		summary = append(summary, map[string]any{
			"key":      item.key + "_used",
			"label":    item.name + " used",
			"value":    used,
			"format":   "currency",
			"currency": item.budget.Currency,
		})
		groups = append(groups, map[string]any{
			"displayName": prefix + item.name,
			"buckets": []map[string]any{{
				"window":            "monthly",
				"remainingFraction": RemainingFraction(item.budget),
				"resetTime":         abi.FormatTime(item.budget.ResetAt),
				"description":       QuotaBucketDescription(item.budget, item.key, applicable),
			}},
		})
	}
	if len(summary) > 0 {
		response["summary"] = summary
	}
	if len(groups) > 0 {
		response["groups"] = groups
	}
	return response
}

// RemainingFraction returns [0, 1] remaining budget fraction for CPA UI bars.
func RemainingFraction(budget *QuotaBudget) float64 {
	if budget == nil {
		return 0
	}
	fraction := 1 - budget.UsagePercentage/100
	if fraction < 0 {
		return 0
	}
	if fraction > 1 {
		return 1
	}
	return fraction
}

// QuotaBucketDescription formats the human summary line for one CPA quota bucket.
func QuotaBucketDescription(budget *QuotaBudget, key, applicable string) string {
	if budget == nil {
		return ""
	}
	used := budget.InitialBudget * budget.UsagePercentage / 100
	parts := []string{fmt.Sprintf("%s of %s used",
		quotaMoney(used, budget.Currency),
		quotaMoney(budget.InitialBudget, budget.Currency))}
	if budget.PaygEnabled {
		parts = append(parts, "pay-as-you-go")
	}
	if key == applicable {
		parts = append(parts, "billed")
	}
	return strings.Join(parts, " · ")
}

func quotaMoney(value float64, currency string) string {
	code := strings.ToUpper(strings.TrimSpace(currency))
	if code == "" || code == "USD" {
		return fmt.Sprintf("$%.2f", value)
	}
	return fmt.Sprintf("%s %.2f", code, value)
}
