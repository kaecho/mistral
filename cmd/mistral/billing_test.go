package main

import (
	"encoding/json"
	"testing"
	"time"
)

func decodeChatDoc(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatalf("decode payload: %v", err)
	}
	return doc
}

func TestVibeBillingStampsCallType(t *testing.T) {
	body := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`)
	raw, ok := toMistralChat(body, nil, "openai", "glm-5.3", false, true, true)
	if !ok {
		t.Fatal("payload rejected")
	}
	doc := decodeChatDoc(t, raw)
	metadata, _ := doc["metadata"].(map[string]any)
	if metadata[vibeAttributionField] != vibeAttributionValue {
		t.Fatalf("metadata = %#v", doc["metadata"])
	}
}

func TestVibeBillingOffByDefault(t *testing.T) {
	body := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}]}`)
	raw, ok := toMistralChat(body, nil, "openai", "glm-5.3", false, true, false)
	if !ok {
		t.Fatal("payload rejected")
	}
	doc := decodeChatDoc(t, raw)
	if _, exists := doc["metadata"]; exists {
		t.Fatalf("metadata must stay absent: %#v", doc["metadata"])
	}
}

func TestVibeBillingKeepsClientCallTypeAndMetadata(t *testing.T) {
	body := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}],
		"metadata":{"call_type":"secondary_call","session_id":"abc","user_plan":"EDU"}}`)
	raw, ok := toMistralChat(body, nil, "openai", "glm-5.3", false, true, true)
	if !ok {
		t.Fatal("payload rejected")
	}
	doc := decodeChatDoc(t, raw)
	metadata, _ := doc["metadata"].(map[string]any)
	if metadata["call_type"] != "secondary_call" {
		t.Fatalf("client call_type overwritten: %#v", metadata)
	}
	if metadata["session_id"] != "abc" || metadata["user_plan"] != "EDU" {
		t.Fatalf("client metadata dropped: %#v", metadata)
	}
}

// A client that sends a non-object metadata value must not be able to break
// the marker: the field is replaced with the map Mistral expects.
func TestVibeBillingReplacesNonObjectMetadata(t *testing.T) {
	body := []byte(`{"model":"glm-5.3","messages":[{"role":"user","content":"hi"}],"metadata":"x"}`)
	raw, ok := toMistralChat(body, nil, "openai", "glm-5.3", false, true, true)
	if !ok {
		t.Fatal("payload rejected")
	}
	doc := decodeChatDoc(t, raw)
	metadata, ok := doc["metadata"].(map[string]any)
	if !ok || metadata[vibeAttributionField] != vibeAttributionValue {
		t.Fatalf("metadata = %#v", doc["metadata"])
	}
}

func TestVibeBillingSettingRoundTrip(t *testing.T) {
	if !parseSettings(nil).VibeBilling {
		t.Fatal("vibe-billing must default on")
	}
	on := parseSettings([]byte("vibe-billing: true\n"))
	if !on.VibeBilling {
		t.Fatal("vibe-billing true was not parsed")
	}
	off := parseSettings([]byte("vibe-billing: false\n"))
	if off.VibeBilling {
		t.Fatal("vibe-billing false was not parsed")
	}
	if !stringsContains(renderPluginBlock(on), "vibe-billing: true") {
		t.Fatalf("render lost the setting:\n%s", renderPluginBlock(on))
	}
	if !stringsContains(renderPluginBlock(off), "vibe-billing: false") {
		t.Fatalf("render lost the setting:\n%s", renderPluginBlock(off))
	}
}

func TestVibeBillingQuotaFollowsVibeAllowance(t *testing.T) {
	reset := time.Now().Add(48 * time.Hour)
	snapshot := quotaSnapshot{
		API:  &quotaBudget{UsagePercentage: 100, InitialBudget: 15},
		Vibe: &quotaBudget{UsagePercentage: 0.5, InitialBudget: 150, ResetAt: reset},
	}
	snapshot.resolveApplicable(true)
	if snapshot.Applicable != "vibe" {
		t.Fatalf("applicable = %q, want vibe", snapshot.Applicable)
	}
	if snapshot.autoDisabled() {
		t.Fatal("a spent API allowance must not pause Vibe-billed traffic")
	}

	spent := quotaSnapshot{
		API:  &quotaBudget{UsagePercentage: 10, InitialBudget: 15},
		Vibe: &quotaBudget{UsagePercentage: 100, InitialBudget: 150, ResetAt: reset},
	}
	spent.resolveApplicable(true)
	if !spent.autoDisabled() {
		t.Fatal("a spent Vibe allowance must pause Vibe-billed traffic")
	}

	// No Vibe budget: the destination is unknown, so the key is not paused on
	// the API number either.
	unknown := quotaSnapshot{API: &quotaBudget{UsagePercentage: 100, InitialBudget: 15}}
	unknown.resolveApplicable(true)
	if unknown.Applicable != "" || unknown.autoDisabled() {
		t.Fatalf("unknown destination: applicable=%q disabled=%t", unknown.Applicable, unknown.autoDisabled())
	}
}
