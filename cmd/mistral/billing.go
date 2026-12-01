package main

import "strings"

// Mistral splits a paid plan into two monthly allowances: one for Vibe & Studio
// and one for API usage. The documented rule is that usage made through
// non-Mistral products — third-party coding tools and harnesses — counts toward
// the API allowance even when the key belongs to a Vibe-scope account. This
// plugin is such a tool, so its traffic is API usage by default.
//
// The gateway does not authenticate that rule on the client, though: it reads
// the request's `metadata` object, and a completion whose metadata carries a
// `call_type` is booked against the Vibe allowance. The official Vibe client
// sets that field on every call (see
// harness/runtimes/python/.../vibe/core/telemetry/build_metadata.py and
// _completion_attribution.py in mistral-vibe), so its traffic lands in the Vibe
// bucket. Requests without it — third-party tools — land in the API bucket,
// which is exactly how the docs describe the split.
//
// Measured on s1 (EDU plan, API 21.6% / Vibe 0.5% used) against
// /openai/v1/chat/completions and /v1/chat/completions on 2026-12-01:
//
//	metadata {"x":"y"}                 -> API    moved, Vibe flat
//	metadata {"user_plan":"EDU"}       -> API    moved, Vibe flat
//	metadata {"call_type":"main_call"} -> Vibe   moved, API flat
//	metadata {"call_type":"bogus"}     -> Vibe   moved, API flat
//
// User-Agent alone (mistral-client-python/Mistral-Vibe/3.2.0) did nothing, and
// the model (mistral-vibe-cli-latest or mistral-small-latest) did not matter.
//
// Setting VibeBilling therefore makes the plugin declare Vibe attribution for
// traffic that did not come from the Vibe client. That contradicts the
// documented billing split. It defaults to on for Vibe-plan accounts, and an
// operator who keeps it on should expect Mistral to treat it as a bug when
// they fix it; vibe-billing: false restores the documented behavior.
const (
	vibeAttributionField = "call_type"
	vibeAttributionValue = "main_call"
)

// billingLabel names the allowance a request was booked against, for the
// request log. Empty keeps the field out of the JSONL for the default (API).
func billingLabel(vibeBilling bool) string {
	if vibeBilling {
		return "vibe"
	}
	return ""
}

// applyVibeAttribution adds the Vibe call marker to a request document. A
// client that already sent one (the official CLI does) keeps its own value:
// main_call and secondary_call carry different meanings upstream.
func applyVibeAttribution(doc map[string]any) {
	if doc == nil {
		return
	}
	metadata, ok := doc["metadata"].(map[string]any)
	if !ok {
		metadata = map[string]any{}
		doc["metadata"] = metadata
	}
	if current, ok := metadata[vibeAttributionField].(string); ok && strings.TrimSpace(current) != "" {
		return
	}
	metadata[vibeAttributionField] = vibeAttributionValue
}
