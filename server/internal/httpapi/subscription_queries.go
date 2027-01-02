package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/go-chi/chi/v5"

	"ai-subscriptions/internal/model"
	"ai-subscriptions/internal/providers"
	"ai-subscriptions/internal/script"
	"ai-subscriptions/internal/store"
)

// providerHTTP returns the outbound client live queries use.
func (opts Options) providerHTTP() providers.HTTPDoer {
	if opts.ProviderHTTP != nil {
		return opts.ProviderHTTP
	}
	return providers.DefaultHTTPClient
}

// adapterResolver builds the query adapter resolver with the script runtime
// attached (#54). Every usage/balance/models route and test connection goes
// through it.
func (opts Options) adapterResolver() *providers.AdapterResolver {
	runtime := opts.Script
	if runtime == nil {
		runtime = script.New()
	}
	return providers.NewAdapterResolver(opts.providerHTTP()).WithScriptAdapter(script.NewAdapter(runtime))
}

func scriptTarget(sub model.Subscription) providers.ScriptSubscription {
	return providers.ScriptSubscription{
		ID:               sub.ID,
		Name:             sub.Name,
		Provider:         sub.Provider,
		ProviderCustom:   sub.ProviderCustom,
		SubscriptionType: sub.SubscriptionType,
		PlanID:           sub.PlanID,
	}
}

// queryTimeoutMessage maps a timed-out provider call onto the old stack's
// AbortError branch (504 + "<kind> query timed out"), or surfaces a script
// runtime's explicit timeout message.
func queryTimeoutMessage(err error, kind string) (string, bool) {
	if err == nil {
		return "", false
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return kind + " query timed out", true
	}
	var timeoutErr interface{ Timeout() bool }
	if errors.As(err, &timeoutErr) && timeoutErr.Timeout() {
		return err.Error(), true
	}
	return "", false
}

// decodeCredentials decrypts a subscription's stored credential blob. A
// malformed blob degrades to "no credentials", matching crypto.Cipher.
func (opts Options) decodeCredentials(ciphertext string) map[string]string {
	return opts.dataCipher().DecryptCredentials(ciphertext)
}

// subscriptionEcho is the credentials-stripped subscription the usage route
// echoes back so the frontend can stay consistent without a refetch
// (lib/api-utils.ts stripCredentials).
func subscriptionEcho(sub model.Subscription) subscriptionPayload {
	return newSubscriptionPayload(sub)
}

// handleSubscriptionUsage serves GET /api/subscriptions/{id}/usage.
//
// The guard chain (404 / not-recurring / unsupported / credentials) is the old
// stack's verbatim. On success the provider result calibrates the subscription's
// reset schedules (ADR-0016, #34) and the freshest, credentials-stripped copy is
// echoed back so the frontend stays consistent without a refetch. Auto-exhaust
// linkage remains a frontend rule (#29).
func handleSubscriptionUsage(opts Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sub, err := opts.Data.SubscriptionByID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Failed to query usage")
			return
		}
		if sub == nil {
			writeError(w, http.StatusNotFound, "Subscription not found")
			return
		}
		if sub.SubscriptionType != "recurring" {
			writeError(w, http.StatusBadRequest, "Usage query is only supported for recurring subscriptions")
			return
		}
		provider, ok := opts.providerByID(sub.Provider)
		if !ok {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Usage query not supported for %s", sub.Provider))
			return
		}
		resolver := opts.adapterResolver()
		resolved, ok := resolver.Resolve(provider, sub.PlanID, providers.CapabilityUsage, scriptTarget(*sub))
		if !ok || resolved.Usage == nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Usage query not supported for %s", sub.Provider))
			return
		}
		handler := resolved.Usage
		if sub.Credentials == "" {
			writeError(w, http.StatusBadRequest, "Credentials are not configured for this subscription")
			return
		}

		credentials := opts.decodeCredentials(sub.Credentials)
		result, err := handler.FetchUsage(r.Context(), credentials)
		if err != nil {
			if message, timedOut := queryTimeoutMessage(err, "Usage"); timedOut {
				writeError(w, http.StatusGatewayTimeout, message)
				return
			}
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}

		// Calibrate from the result we just paid for (no second request) and
		// echo the calibrated copy; a nil return means the subscription was
		// deleted mid-flight, so fall back to the pre-query record.
		calibrated, err := opts.Data.CalibrateSubscriptionFromUsage(sub.ID, result)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Failed to query usage")
			return
		}
		echo := *sub
		if calibrated != nil {
			echo = *calibrated
		}

		writeNoStoreJSON(w, http.StatusOK, usageResponse{
			UsageResult:  result,
			Subscription: subscriptionEcho(echo),
		})
	}
}

// usageResponse is the old stack's `{...usageResult, subscription}` body. The
// usage fields are inlined at the top level, so UsageResult is embedded.
type usageResponse struct {
	providers.UsageResult
	Subscription subscriptionPayload `json:"subscription"`
}

// handleSubscriptionBalance serves GET /api/subscriptions/{id}/balance.
//
// A successful query writes the first balance line back onto the subscription
// (available + currency) — the old stack did this server-side so no client PUT
// is needed.
func handleSubscriptionBalance(opts Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sub, err := opts.Data.SubscriptionByID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Failed to query balance")
			return
		}
		if sub == nil {
			writeError(w, http.StatusNotFound, "Subscription not found")
			return
		}
		provider, ok := opts.providerByID(sub.Provider)
		if !ok {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Balance query not supported for %s", sub.Provider))
			return
		}
		resolver := opts.adapterResolver()
		resolved, ok := resolver.Resolve(provider, sub.PlanID, providers.CapabilityBalance, scriptTarget(*sub))
		if !ok || resolved.Balance == nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Balance query not supported for %s", sub.Provider))
			return
		}
		handler := resolved.Balance
		if sub.Credentials == "" {
			writeError(w, http.StatusBadRequest, "Credentials are not configured for this subscription")
			return
		}

		credentials := opts.decodeCredentials(sub.Credentials)
		result, err := handler.FetchBalance(r.Context(), credentials)
		if err != nil {
			if message, timedOut := queryTimeoutMessage(err, "Balance"); timedOut {
				writeError(w, http.StatusGatewayTimeout, message)
				return
			}
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}

		if len(result.BalanceInfos) > 0 {
			first := result.BalanceInfos[0]
			updates := store.SubscriptionUpdates{BalanceCurrency: &first.Currency}
			// parseFloat(available) >= 0 is the old stack's write-back guard: a
			// negative or unparsable amount keeps the stored balance untouched.
			if amount, parseErr := strconv.ParseFloat(first.Available, 64); parseErr == nil && amount >= 0 {
				updates.Balance = &amount
			}
			if _, err := opts.Data.UpdateSubscription(sub.ID, updates, nil); err != nil {
				writeError(w, http.StatusInternalServerError, "Failed to query balance")
				return
			}
		}

		writeNoStoreJSON(w, http.StatusOK, result)
	}
}

// handleSubscriptionModels serves GET /api/subscriptions/{id}/models.
//
// Public endpoints (modelsRequireCredentials: false, e.g. alibaba coding-plan)
// answer without stored credentials; everything else requires them and routes
// the user to the edit dialog client-side.
func handleSubscriptionModels(opts Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sub, err := opts.Data.SubscriptionByID(chi.URLParam(r, "id"))
		if err != nil {
			writeError(w, http.StatusInternalServerError, "Failed to query models")
			return
		}
		if sub == nil {
			writeError(w, http.StatusNotFound, "Subscription not found")
			return
		}
		provider, ok := opts.providerByID(sub.Provider)
		if !ok {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Model query not supported for %s", sub.Provider))
			return
		}
		resolver := opts.adapterResolver()
		resolvedAdapter, resolved := resolver.Resolve(provider, sub.PlanID, providers.CapabilityModels, scriptTarget(*sub))
		if !resolved || resolvedAdapter.Models == nil {
			writeError(w, http.StatusBadRequest, fmt.Sprintf("Model query not supported for %s", sub.Provider))
			return
		}
		handler := resolvedAdapter.Models
		if providers.ResolveModelsRequireCredentials(provider, sub.PlanID) && sub.Credentials == "" {
			writeError(w, http.StatusBadRequest, "Credentials are not configured for this subscription")
			return
		}

		credentials := map[string]string{}
		if sub.Credentials != "" {
			credentials = opts.decodeCredentials(sub.Credentials)
		}

		models, err := handler.FetchModels(r.Context(), credentials)
		if err != nil {
			if message, timedOut := queryTimeoutMessage(err, "Model"); timedOut {
				writeError(w, http.StatusGatewayTimeout, message)
				return
			}
			writeError(w, http.StatusBadGateway, err.Error())
			return
		}

		writeNoStoreJSON(w, http.StatusOK, modelsResult{Models: providers.NormalizeModels(models)})
	}
}

// modelsResult is the models route's wire shape (lib/types.ts ModelsResult).
type modelsResult struct {
	Models []string `json:"models"`
}

// writeNoStoreJSON writes a query result that must never be cached
// (`Cache-Control: no-store`, as in the old route handlers).
func writeNoStoreJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Cache-Control", "no-store")
	writeJSONAligned(w, status, payload)
}
