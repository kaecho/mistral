package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// CPA's management center renders any provider that registers the
// quota_provider capability. This plugin keeps its credentials in the plugin
// config instead of auth files, so the host's quota.fetch identifies the one
// auth document ("mistral"), not a key: the response describes the credential
// the scheduler would pick, and names the other keys by prefix when there is
// more than one.
const quotaProviderDisplayName = "Mistral"

// quotaProviderTTL bounds how stale a cached billing read may be before a
// quota.fetch goes back to Mistral. The background monitor refreshes every
// quota-refresh-seconds, so the page normally reads the cache and returns
// immediately.
const quotaProviderTTL = 5 * time.Minute

type quotaFetchRequest struct {
	AuthID         string `json:"auth_id"`
	Provider       string `json:"provider"`
	HostCallbackID string `json:"host_callback_id"`
}

func quotaDescribeJSON() []byte {
	return mustOK(map[string]any{
		"supported_providers": []string{pluginConfigKey},
		"display_name":        quotaProviderDisplayName,
		"supports_reset":      false,
	})
}

// quotaFetchJSON answers CPA's Quota Management page for the Mistral auth
// document. It never fails the page: an unconfigured plugin returns an empty
// response, and a failed billing read keeps whatever the snapshot knows.
func quotaFetchJSON(request []byte) []byte {
	var req quotaFetchRequest
	_ = json.Unmarshal(request, &req)
	current := loadSettings()
	cred, ok := quotaCredentialFor(current, req.AuthID)
	if !ok {
		return mustOK(map[string]any{})
	}
	snapshot, cached := quotaSnapshotFor(cred.ID)
	if !cached || !snapshot.haveBudgets() || time.Since(snapshot.FetchedAt) > quotaProviderTTL {
		snapshot = refreshQuotaCredential(current, cred, req.HostCallbackID)
	}
	return mustOK(quotaFetchResponse(current, cred, snapshot))
}

// quotaCredentialFor maps the auth document CPA knows about onto a configured
// credential. The auth document is shared by every key, so an auth_id that
// names a credential wins (useful when the console or a test sends one) and
// the scheduler's first choice is the fallback.
func quotaCredentialFor(current settings, authID string) (credential, bool) {
	authID = strings.TrimSpace(authID)
	if authID != "" {
		for _, item := range current.Credentials {
			if item.ID == authID {
				return item, true
			}
		}
	}
	return current.pick()
}

func quotaFetchResponse(current settings, cred credential, snapshot quotaSnapshot) map[string]any {
	response := map[string]any{}
	// The management center labels the plan with tierName first and falls back
	// to plan, while other clients read plan first. Both therefore carry the
	// human plan name; tierId keeps the key scope (CHAT / API / CODE) for
	// consumers that need it. Sending PlanType as tierName used to make the
	// CPA quota card show "CHAT" instead of the actual plan.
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
	summary := make([]map[string]any, 0, 2)
	groups := make([]map[string]any, 0, 2)
	prefix := ""
	if len(current.Credentials) > 1 {
		prefix = cred.Label + " · "
	}
	for _, item := range []struct {
		name   string
		key    string
		budget *quotaBudget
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
				"remainingFraction": remainingFraction(item.budget),
				"resetTime":         formatTime(item.budget.ResetAt),
				"description":       quotaBucketDescription(item.budget, item.key, snapshot.Applicable),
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

// remainingFraction is what the management center draws: 1 is untouched, 0 is
// spent. Pay-as-you-go lets usage pass 100%, which clamps to 0.
func remainingFraction(budget *quotaBudget) float64 {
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

// quotaBucketDescription reads like "USD 3.46 of USD 15.00 used · billed".
// The trailing marker names the allowance this plugin's traffic is actually
// booked against, which can be either one depending on vibe-billing.
func quotaBucketDescription(budget *quotaBudget, key, applicable string) string {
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
