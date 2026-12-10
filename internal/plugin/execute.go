package plugin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/kaecho/mistral/internal/abi"
	"github.com/kaecho/mistral/internal/cache"
	"github.com/kaecho/mistral/internal/protocol"
	"github.com/kaecho/mistral/internal/routing"
	"github.com/kaecho/mistral/internal/telemetry"
	"github.com/kaecho/mistral/internal/transport"
)

// Execute handles both executor.execute (stream=false) and
// executor.execute_stream (stream=true) with single-pass request conversion,
// hardened HTTP/2 transport, 402 failover, and opt-in bounded first-byte retry
// with fresh-connection + sticky-pod x-affinity escape.
func (r *Runtime) Execute(request []byte, stream bool) []byte {
	var req struct {
		Model           string              `json:"Model"`
		Format          string              `json:"Format"`
		SourceFormat    string              `json:"SourceFormat"`
		Payload         []byte              `json:"Payload"`
		OriginalRequest []byte              `json:"OriginalRequest"`
		Metadata        map[string]any      `json:"Metadata"`
		Headers         map[string][]string `json:"Headers"`
		StreamID        string              `json:"stream_id"`
		HostCallbackID  string              `json:"host_callback_id"`
	}
	if err := json.Unmarshal(request, &req); err != nil {
		return abi.ErrorEnvelope("bad_request", err.Error(), http.StatusBadRequest)
	}

	current := r.Config.Get()
	if !current.Configured() {
		return abi.ErrorEnvelope("not_configured", "add a Mistral credential and a model mapping in the Mistral console", http.StatusBadRequest)
	}

	upstream, forcedReasoning := current.Upstream(req.Model)
	available := r.Routing.Candidates(current, false)
	candidates := r.Routing.AvailableCandidates(current, func(id string) bool {
		return r.Billing.ExhaustedFor(current, id)
	}, true)
	if len(candidates) == 0 {
		if len(available) > 0 {
			return r.Billing.ExhaustedEnvelope(current)
		}
		return abi.ErrorEnvelope("not_configured", "add a Mistral credential with an API key in the Mistral console", http.StatusBadRequest)
	}
	if !current.Failover {
		candidates = candidates[:1]
	}
	if len(candidates) > routing.MaxFailoverAttempts {
		candidates = candidates[:routing.MaxFailoverAttempts]
	}

	chatURL, compat := current.ChatEndpoint()
	prepared, ok := protocol.PrepareRequest(protocol.PrepareInput{
		Payload:         req.Payload,
		OriginalRequest: req.OriginalRequest,
		SourceFormat:    req.SourceFormat,
		UpstreamModel:   upstream,
		ForcedReasoning: forcedReasoning,
		Stream:          stream,
		Compat:          compat,
		VibeBilling:     current.VibeBilling,
		Metadata:        req.Metadata,
		Headers:         req.Headers,
	})
	if !ok {
		return abi.ErrorEnvelope("bad_request", "unsupported request body", http.StatusBadRequest)
	}

	r.Transport.RecordRequest()

	started := time.Now()
	transportMode := "host_bridge"
	if current.IgnoreProxy {
		transportMode = "direct"
	}
	entry := telemetry.RequestLog{
		Model:               req.Model,
		Upstream:            upstream,
		Stream:              stream,
		Billing:             protocol.BillingLabel(current.VibeBilling),
		CacheKeySource:      prepared.Cache.KeySource,
		CacheKey:            cache.ShortHash(prepared.Cache.Key),
		CacheAffinity:       cache.ShortHash(prepared.Cache.Affinity),
		CacheAffinitySource: prepared.Cache.AffinitySource,
		PrefixHash:          prepared.PrefixHash,
		Endpoint:            chatURL,
		Transport:           transportMode,
	}

	firstByteBudget := time.Duration(current.FirstByteSeconds) * time.Second
	allowFirstByteRetry := current.FirstByteRetries > 0 && current.FirstByteSeconds > 0 && current.FirstByteSeconds <= 90
	baseAffinity := prepared.Cache.Affinity
	sameKeyAsAffinity := prepared.Cache.Key != "" && baseAffinity != "" &&
		(prepared.Cache.Key == baseAffinity || cache.AffinityHeaderValue(prepared.Cache.Key) == baseAffinity)
	rotateAffinity := current.AffinityRotateOnTimeout && baseAffinity != "" && r.AffinityEpochs != nil
	rotatedPayloads := map[int][]byte{}

	var lastStatus int
	var lastErr string
	var lastTrace transport.TraceInfo
	attempts := 0
	requestScoped := false
	firstByteRetriesUsed := 0

attempts:
	for index, cred := range candidates {
		if index > 0 {
			r.Transport.RecordFailover()
		}
		entry.Credential = cred.Label
		baseHeaders := map[string][]string{
			"Authorization": {"Bearer " + cred.APIKey},
			"Content-Type":  {"application/json"},
			"Accept":        {"application/json"},
		}
		if stream {
			baseHeaders["Accept"] = []string{"text/event-stream"}
		}
		if baseAffinity != "" {
			baseHeaders[cache.PromptCacheAffinityHeader] = []string{baseAffinity}
		}

		forceFreshConn := false
		dropAffinity := false
		maxAttempts := routing.MaxUpstreamAttempts

		for attempt := 0; attempt < maxAttempts; attempt++ {
			if attempt > 0 && !forceFreshConn {
				r.Transport.RecordUpstreamRetry()
				if r.retryBackoff > 0 {
					time.Sleep(r.retryBackoff)
				}
			}
			attempts++
			entry.Attempts = attempts

			headers := cloneHeaders(baseHeaders)
			attemptPayload := prepared.Payload

			epoch := 0
			if rotateAffinity {
				epoch = r.AffinityEpochs.Epoch(baseAffinity)
			}
			entry.AffinityEpoch = epoch

			if rotateAffinity && epoch > 0 {
				effectiveAffinity := cache.ApplyAffinityEpoch(baseAffinity, epoch)
				headers[cache.PromptCacheAffinityHeader] = []string{effectiveAffinity}
				entry.CacheAffinity = cache.ShortHash(effectiveAffinity)
				if sameKeyAsAffinity {
					cachedPayload, ok := rotatedPayloads[epoch]
					if !ok {
						cachedPayload = cache.ReplacePromptCacheKey(prepared.Payload, effectiveAffinity)
						rotatedPayloads[epoch] = cachedPayload
					}
					attemptPayload = cachedPayload
					entry.CacheKey = cache.ShortHash(effectiveAffinity)
					entry.PrefixHash = cache.PayloadPrefixHash(attemptPayload)
				} else {
					entry.CacheKey = cache.ShortHash(prepared.Cache.Key)
					entry.PrefixHash = prepared.PrefixHash
				}
				entry.AffinityDropped = dropAffinity
			} else {
				entry.CacheAffinity = cache.ShortHash(baseAffinity)
				entry.CacheKey = cache.ShortHash(prepared.Cache.Key)
				entry.PrefixHash = prepared.PrefixHash
				entry.AffinityDropped = dropAffinity && baseAffinity != ""
				if entry.AffinityDropped {
					delete(headers, cache.PromptCacheAffinityHeader)
				}
			}

			if stream {
				status, traceInfo, err := r.streamFunc(transport.StreamOptions{
					CallbackID:      req.HostCallbackID,
					StreamID:        req.StreamID,
					URL:             chatURL,
					Headers:         headers,
					Payload:         attemptPayload,
					Started:         started,
					Entry:           entry,
					Direct:          current.IgnoreProxy,
					FirstByteBudget: firstByteBudget,
					StreamIdleSecs:  current.StreamIdleSeconds,
					H2PingInterval:  current.H2PingIntervalSeconds,
					IdleConnTimeout: current.IdleConnTimeoutSeconds,
					ForceFreshConn:  forceFreshConn,
					RedactSecret:    cred.APIKey,
					OnLog:           r.Telemetry.Append,
				})
				lastTrace = traceInfo
				if err == nil {
					r.Routing.RecordSuccess(cred.ID)
					return abi.MustOK(map[string]any{
						"headers": map[string][]string{"content-type": {"text/event-stream"}},
					})
				}
				lastStatus = status
				lastErr = abi.RedactSecret(err.Error(), cred.APIKey)

				if errors.Is(err, transport.ErrDownstreamGone) {
					lastStatus = transport.StatusClientGone
					requestScoped = true
					break attempts
				}
				if errors.Is(err, transport.ErrFirstByteTimeout) {
					if rotateAffinity {
						newEpoch := r.AffinityEpochs.Rotate(baseAffinity)
						r.Transport.RecordAffinityRotation()
						entry.AffinityEpoch = newEpoch
					}
					if allowFirstByteRetry && firstByteRetriesUsed < current.FirstByteRetries && !r.Transport.IsDownstreamDone(req.HostCallbackID) {
						firstByteRetriesUsed++
						r.Transport.RecordUpstreamRetry()
						if baseAffinity != "" {
							r.Transport.RecordAffinityEscape()
						}
						r.Transport.ResetPools()
						forceFreshConn = true
						dropAffinity = true
						if attempt+1 >= maxAttempts {
							maxAttempts = attempt + 2
						}
						continue
					}
					lastStatus = http.StatusGatewayTimeout
					requestScoped = true
					break attempts
				}
			} else {
				res, err := r.doFunc(context.Background(), transport.DoOptions{
					CallbackID:      req.HostCallbackID,
					IgnoreProxy:     current.IgnoreProxy,
					Method:          http.MethodPost,
					URL:             chatURL,
					Headers:         headers,
					Body:            attemptPayload,
					FirstByteBudget: firstByteBudget,
					H2PingInterval:  current.H2PingIntervalSeconds,
					IdleConnTimeout: current.IdleConnTimeoutSeconds,
					ForceFreshConn:  forceFreshConn,
					RedactSecret:    cred.APIKey,
				})
				lastTrace = res.Trace
				if res.Transport != "" {
					entry.Transport = res.Transport
				}
				if err == nil && transport.UpstreamStatusOK(res.StatusCode) {
					r.Routing.RecordSuccess(cred.ID)
					rewritten := res.Body
					if value, ok := protocol.RewriteResponseBody(res.Body); ok {
						rewritten = value
					}
					entry.Status = res.StatusCode
					entry.DurationMs = time.Since(started).Milliseconds()
					entry.TTFBMs = entry.DurationMs
					transport.ApplyTrace(&entry, res.Trace)
					entry.ApplyUsage(protocol.UsageFromJSON(res.Body), entry.DurationMs)
					r.Telemetry.Append(entry)
					return abi.MustOK(map[string]any{
						"Payload": rewritten,
						"Headers": map[string][]string{"content-type": {"application/json"}},
					})
				}
				if err != nil {
					lastErr = abi.RedactSecret(err.Error(), cred.APIKey)
					if errors.Is(err, transport.ErrDownstreamGone) {
						lastStatus = transport.StatusClientGone
						requestScoped = true
						break attempts
					}
					if errors.Is(err, transport.ErrFirstByteTimeout) {
						if rotateAffinity {
							newEpoch := r.AffinityEpochs.Rotate(baseAffinity)
							r.Transport.RecordAffinityRotation()
							entry.AffinityEpoch = newEpoch
						}
						if allowFirstByteRetry && firstByteRetriesUsed < current.FirstByteRetries && !r.Transport.IsDownstreamDone(req.HostCallbackID) {
							firstByteRetriesUsed++
							r.Transport.RecordUpstreamRetry()
							if baseAffinity != "" {
								r.Transport.RecordAffinityEscape()
							}
							r.Transport.ResetPools()
							forceFreshConn = true
							dropAffinity = true
							if attempt+1 >= maxAttempts {
								maxAttempts = attempt + 2
							}
							continue
						}
						lastStatus = http.StatusGatewayTimeout
						requestScoped = true
						break attempts
					}
					lastStatus = 0
				} else {
					lastStatus = res.StatusCode
					lastErr = abi.TruncateText(abi.RedactSecret(string(res.Body), cred.APIKey), 800)
					if lastErr == "" {
						lastErr = fmt.Sprintf("upstream status %d", res.StatusCode)
					}
				}
			}

			// Reset one-shot flags if a non-first-byte transient retry occurs.
			forceFreshConn = false
			if !routing.TransientUpstreamStatus(lastStatus) {
				break
			}
		}

		if lastStatus == http.StatusPaymentRequired && current.QuotaMonitoring {
			r.Billing.MarkSuspect(cred.ID)
			r.Billing.WakeMonitor()
		}
		if routing.RetryableStatus(lastStatus) {
			r.Routing.RecordFailure(cred.ID, lastStatus, lastErr, current.CooldownSeconds)
		}
		if !routing.RetryableStatus(lastStatus) || index == len(candidates)-1 {
			break
		}
	}

	status := lastStatus
	if status == 0 {
		status = http.StatusBadGateway
	}
	entry.Status = status
	entry.DurationMs = time.Since(started).Milliseconds()
	entry.Error = lastErr
	transport.ApplyTrace(&entry, lastTrace)
	r.Telemetry.Append(entry)

	if requestScoped {
		return abi.RequestScopedEnvelope(lastErr, status)
	}
	retryAfter := 0
	if routing.TransientUpstreamStatus(status) || status == http.StatusTooManyRequests {
		retryAfter = routing.UpstreamRetryAfterSecs
	}
	return abi.UpstreamErrorEnvelope(lastErr, status, retryAfter)
}

func cloneHeaders(src map[string][]string) map[string][]string {
	dst := make(map[string][]string, len(src))
	for k, v := range src {
		dst[k] = append([]string(nil), v...)
	}
	return dst
}
