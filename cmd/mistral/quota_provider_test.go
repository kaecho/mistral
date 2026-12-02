package main

import (
	"encoding/json"
	"testing"
	"time"
)

func quotaTestSettings() settings {
	return settings{
		Credentials: []credential{
			{ID: "primary", Label: "s1", APIKey: "k1", Priority: 20},
			{ID: "backup", Label: "s2", APIKey: "k2", Priority: 10},
		},
	}
}

func TestQuotaCredentialForPrefersAuthID(t *testing.T) {
	current := quotaTestSettings()
	cred, ok := quotaCredentialFor(current, "backup")
	if !ok || cred.ID != "backup" {
		t.Fatalf("credential = %#v ok=%v", cred, ok)
	}
	// The auth document carries no key id, so the scheduler's first choice is
	// the fallback.
	cred, ok = quotaCredentialFor(current, "mistral")
	if !ok || cred.ID != "primary" {
		t.Fatalf("fallback = %#v ok=%v", cred, ok)
	}
	// A disabled key is never picked.
	current.Credentials[0].Disabled = true
	cred, ok = quotaCredentialFor(current, "")
	if !ok || cred.ID != "backup" {
		t.Fatalf("disabled fallback = %#v ok=%v", cred, ok)
	}
	if _, ok := quotaCredentialFor(settings{}, ""); ok {
		t.Fatal("empty settings must not resolve a credential")
	}
}

func TestQuotaFetchResponseDescribesBothAllowances(t *testing.T) {
	current := quotaTestSettings()
	snapshot := quotaSnapshot{
		PlanName:   "EDU",
		PlanType:   "CHAT",
		Applicable: "vibe",
		API: &quotaBudget{
			UsagePercentage: 50, InitialBudget: 15, Currency: "USD",
			ResetAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		},
		Vibe: &quotaBudget{
			UsagePercentage: 20, InitialBudget: 150, Currency: "USD",
			ResetAt: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC),
		},
	}
	response := quotaFetchResponse(current, current.Credentials[0], snapshot)
	raw, err := json.Marshal(response)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Subscription struct {
			Plan     string `json:"plan"`
			TierName string `json:"tierName"`
			TierID   string `json:"tierId"`
		} `json:"subscription"`
		Summary []struct {
			Key    string  `json:"key"`
			Value  float64 `json:"value"`
			Format string  `json:"format"`
		} `json:"summary"`
		Groups []struct {
			DisplayName string `json:"displayName"`
			Buckets     []struct {
				Window            string  `json:"window"`
				RemainingFraction float64 `json:"remainingFraction"`
				ResetTime         string  `json:"resetTime"`
				Description       string  `json:"description"`
			} `json:"buckets"`
		} `json:"groups"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	// The management center reads tierName first, so the human plan name must
	// win there; the key scope stays available as tierId.
	if decoded.Subscription.Plan != "EDU" || decoded.Subscription.TierName != "EDU" {
		t.Fatalf("subscription = %#v", decoded.Subscription)
	}
	if decoded.Subscription.TierID != "CHAT" {
		t.Fatalf("subscription scope = %#v", decoded.Subscription)
	}
	if len(decoded.Summary) != 2 {
		t.Fatalf("summary = %#v", decoded.Summary)
	}
	if decoded.Summary[0].Value != 7.5 || decoded.Summary[0].Format != "currency" {
		t.Fatalf("api summary = %#v", decoded.Summary[0])
	}
	if len(decoded.Groups) != 2 {
		t.Fatalf("groups = %#v", decoded.Groups)
	}
	// Two credentials: the group names carry the label so the page can tell
	// the selected key from its siblings.
	if decoded.Groups[0].DisplayName != "s1 · API allowance" {
		t.Fatalf("group name = %q", decoded.Groups[0].DisplayName)
	}
	apiBucket := decoded.Groups[0].Buckets[0]
	if apiBucket.Window != "monthly" || apiBucket.RemainingFraction != 0.5 {
		t.Fatalf("api bucket = %#v", apiBucket)
	}
	if apiBucket.Description != "$7.50 of $15.00 used" {
		t.Fatalf("api description = %q", apiBucket.Description)
	}
	vibeBucket := decoded.Groups[1].Buckets[0]
	if vibeBucket.RemainingFraction != 0.8 {
		t.Fatalf("vibe remaining = %v", vibeBucket.RemainingFraction)
	}
	if vibeBucket.Description != "$30.00 of $150.00 used · billed" {
		t.Fatalf("vibe description = %q", vibeBucket.Description)
	}
}

func TestQuotaFetchResponseSingleCredentialAndPayg(t *testing.T) {
	current := settings{Credentials: []credential{{ID: "primary", Label: "s1", APIKey: "k1", Priority: 10}}}
	snapshot := quotaSnapshot{
		API: &quotaBudget{UsagePercentage: 120, InitialBudget: 15, Currency: "USD", PaygEnabled: true},
	}
	response := quotaFetchResponse(current, current.Credentials[0], snapshot)
	groups, _ := response["groups"].([]map[string]any)
	if len(groups) != 1 {
		t.Fatalf("groups = %#v", groups)
	}
	if groups[0]["displayName"] != "API allowance" {
		t.Fatalf("group name = %q", groups[0]["displayName"])
	}
	buckets, _ := groups[0]["buckets"].([]map[string]any)
	if len(buckets) != 1 {
		t.Fatalf("buckets = %#v", buckets)
	}
	if buckets[0]["remainingFraction"] != 0.0 {
		t.Fatalf("remaining = %v, want clamped 0", buckets[0]["remainingFraction"])
	}
	if buckets[0]["description"] != "$18.00 of $15.00 used · pay-as-you-go" {
		t.Fatalf("description = %q", buckets[0]["description"])
	}
	if _, exists := response["subscription"]; exists {
		t.Fatal("empty plan must not produce a subscription")
	}
}

func TestQuotaProviderRegistration(t *testing.T) {
	var wrapper struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(registrationJSON(), &wrapper); err != nil {
		t.Fatal(err)
	}
	var registration struct {
		Capabilities map[string]any `json:"capabilities"`
	}
	if err := json.Unmarshal(wrapper.Result, &registration); err != nil {
		t.Fatal(err)
	}
	if registration.Capabilities["quota_provider"] != true {
		t.Fatalf("capabilities = %#v", registration.Capabilities)
	}

	var describe struct {
		Supported []string `json:"supported_providers"`
		Reset     bool     `json:"supports_reset"`
	}
	if err := json.Unmarshal(describeResult(t), &describe); err != nil {
		t.Fatal(err)
	}
	if len(describe.Supported) != 1 || describe.Supported[0] != "mistral" || describe.Reset {
		t.Fatalf("describe = %#v", describe)
	}
}

// describeResult unwraps the plugin envelope around quota.describe.
func describeResult(t *testing.T) []byte {
	t.Helper()
	var envelope struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err := json.Unmarshal(quotaDescribeJSON(), &envelope); err != nil {
		t.Fatal(err)
	}
	if !envelope.OK {
		t.Fatalf("describe not ok: %s", quotaDescribeJSON())
	}
	return envelope.Result
}
