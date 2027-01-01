package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"ai-subscriptions/internal/providers"
	"ai-subscriptions/internal/script"
	"ai-subscriptions/internal/store"
)

// ProviderRefSource supplies the subscription/tool references that enrich the
// provider catalogue (reference counts on /api/providers). The storage
// tickets (#23/#26) provide the real implementation; a nil source means "no
// references" (fresh install).
type ProviderRefSource interface {
	SubscriptionRefs() []providers.ProviderRef
	ToolRefs() []providers.ProviderRef
}

// ProviderCatalog is the read-only provider directory (ADR-0020). The SQLite
// store implements it; tests can inject a stub.
type ProviderCatalog interface {
	Providers() ([]providers.Provider, error)
	ProviderByID(id string) (providers.Provider, bool)
}

// ProviderAdmin is the provider-management surface (#52, ADR-0020): create
// custom providers, edit display fields, enable/disable, delete and restore
// built-ins to their seed definition. The SQLite store implements it.
type ProviderAdmin interface {
	CreateProvider(input store.ProviderInput) (providers.Provider, error)
	UpdateProvider(id string, updates store.ProviderUpdates) (providers.Provider, error)
	DeleteProvider(id string) error
	RestoreProvider(id string) (providers.Provider, error)
	ProvidersIncludingDeleted() ([]providers.Provider, error)
}

func (opts Options) providerByID(id string) (providers.Provider, bool) {
	if opts.Providers == nil {
		return providers.Provider{}, false
	}
	return opts.Providers.ProviderByID(id)
}

func (opts Options) providerRefs() (subscriptions, tools []providers.ProviderRef) {
	if opts.ProviderRefs == nil {
		return nil, nil
	}
	return opts.ProviderRefs.SubscriptionRefs(), opts.ProviderRefs.ToolRefs()
}

// enrichedProvider wraps a single provider in the /api/providers wire shape
// (derived capability flags + reference counts) for mutation responses.
func (opts Options) enrichedProvider(provider providers.Provider) providers.EnrichedProvider {
	subscriptions, tools := opts.providerRefs()
	return providers.EnrichProviders([]providers.Provider{provider}, subscriptions, tools)[0]
}

// handleProviders serves GET /api/providers: the database-backed provider
// catalogue enriched with capability flags and reference counts (ADR-0020).
// ?includeDeleted=1 is the management listing: tombstoned built-ins are
// included (marked deleted) so the page can offer restore-default.
func handleProviders(opts Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		includeParam := r.URL.Query().Get("includeDeleted")
		includeDeleted := includeParam == "1" || includeParam == "true"
		var catalogue []providers.Provider
		if includeDeleted && opts.ProviderAdmin != nil {
			var err error
			catalogue, err = opts.ProviderAdmin.ProvidersIncludingDeleted()
			if err != nil {
				writeError(w, http.StatusInternalServerError, "Failed to load providers")
				return
			}
		} else if opts.Providers != nil {
			var err error
			catalogue, err = opts.Providers.Providers()
			if err != nil {
				writeError(w, http.StatusInternalServerError, "Failed to load providers")
				return
			}
		}
		subscriptions, tools := opts.providerRefs()
		writeJSONAligned(w, http.StatusOK, providers.EnrichProviders(
			catalogue, subscriptions, tools,
		))
	}
}

// handleCreateProvider serves POST /api/providers (#52): create a custom
// provider from id, name and optional description/website.
func handleCreateProvider(opts Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		body, err := decodeObjectBody(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, "Invalid JSON in request body")
			return
		}
		id, _ := body["id"].(string)
		name, _ := body["name"].(string)
		description, _ := body["description"].(string)
		website, _ := body["website"].(string)
		input := store.ProviderInput{
			ID:          id,
			Name:        name,
			Description: description,
			Website:     website,
		}
		if status, message := decodeProviderDeclarations(body, &input.SubscriptionTypes, &input.CredentialFields, &input.Capabilities, &input.ModelsAPIURL); status != 0 {
			writeError(w, status, message)
			return
		}
		if status, message := decodeProviderScriptCreate(body, &input); status != 0 {
			writeError(w, status, message)
			return
		}
		provider, err := opts.ProviderAdmin.CreateProvider(input)
		if err != nil {
			writeProviderError(w, err, "Failed to create provider")
			return
		}
		writeJSONAligned(w, http.StatusCreated, opts.enrichedProvider(provider))
	}
}

// handleUpdateProvider serves PUT /api/providers/{id} (#52): partial update of
// display fields and the enabled flag. The id is immutable.
func handleUpdateProvider(opts Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		pathID := chi.URLParam(r, "id")
		body, err := decodeObjectBody(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, "Invalid JSON in request body")
			return
		}
		if rawID, present := body["id"]; present {
			id, ok := rawID.(string)
			if !ok || id != pathID {
				writeError(w, http.StatusBadRequest, "Provider id cannot be changed")
				return
			}
		}
		var updates store.ProviderUpdates
		if raw, present := body["name"]; present {
			name, ok := raw.(string)
			if !ok {
				writeError(w, http.StatusBadRequest, "Provider name must be a string")
				return
			}
			updates.Name = &name
		}
		if raw, present := body["description"]; present {
			description, ok := raw.(string)
			if !ok {
				writeError(w, http.StatusBadRequest, "Provider description must be a string")
				return
			}
			updates.Description = &description
		}
		if raw, present := body["website"]; present {
			website, ok := raw.(string)
			if !ok {
				writeError(w, http.StatusBadRequest, "Provider website must be a string")
				return
			}
			updates.Website = &website
		}
		if raw, present := body["enabled"]; present {
			enabled, ok := raw.(bool)
			if !ok {
				writeError(w, http.StatusBadRequest, "Provider enabled must be a boolean")
				return
			}
			updates.Enabled = &enabled
		}
		if status, message := decodeProviderUpdateDeclarations(body, &updates); status != 0 {
			writeError(w, status, message)
			return
		}
		if status, message := decodeProviderScriptUpdate(body, &updates); status != 0 {
			writeError(w, status, message)
			return
		}
		provider, err := opts.ProviderAdmin.UpdateProvider(pathID, updates)
		if err != nil {
			writeProviderError(w, err, "Failed to update provider")
			return
		}
		writeJSONAligned(w, http.StatusOK, opts.enrichedProvider(provider))
	}
}

// handleDeleteProvider serves DELETE /api/providers/{id} (#52). Referenced
// providers are refused with 409 and the referencing subscriptions/tools.
func handleDeleteProvider(opts Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		err := opts.ProviderAdmin.DeleteProvider(chi.URLParam(r, "id"))
		if err != nil {
			writeProviderError(w, err, "Failed to delete provider")
			return
		}
		writeJSONAligned(w, http.StatusOK, map[string]bool{"success": true})
	}
}

// handleRestoreProvider serves POST /api/providers/{id}/restore (#52): reset a
// built-in provider to its seed definition. Custom providers are refused.
func handleRestoreProvider(opts Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		provider, err := opts.ProviderAdmin.RestoreProvider(chi.URLParam(r, "id"))
		if err != nil {
			writeProviderError(w, err, "Failed to restore provider")
			return
		}
		writeJSONAligned(w, http.StatusOK, opts.enrichedProvider(provider))
	}
}

// decodeProviderDeclarations decodes the #53 declaration fields shared by the
// create body: subscriptionTypes, credentialFields, capabilities and the
// custom OpenAI-compatible modelsApiUrl.
func decodeProviderDeclarations(
	body map[string]any,
	subscriptionTypes *[]string,
	credentialFields *[]providers.CredentialField,
	capabilities **providers.Capabilities,
	modelsAPIURL *string,
) (int, string) {
	if raw, present := body["subscriptionTypes"]; present {
		var types []string
		if err := remarshal(raw, &types); err != nil {
			return http.StatusBadRequest, "Provider subscriptionTypes must be an array of strings"
		}
		*subscriptionTypes = types
	}
	if raw, present := body["credentialFields"]; present {
		var fields []providers.CredentialField
		if err := remarshal(raw, &fields); err != nil {
			return http.StatusBadRequest, "Invalid provider credentialFields"
		}
		*credentialFields = fields
	}
	if raw, present := body["capabilities"]; present {
		var caps providers.Capabilities
		if err := remarshal(raw, &caps); err != nil {
			return http.StatusBadRequest, "Invalid provider capabilities"
		}
		*capabilities = &caps
	}
	if raw, present := body["modelsApiUrl"]; present {
		value, ok := raw.(string)
		if !ok {
			return http.StatusBadRequest, "Provider modelsApiUrl must be a string"
		}
		*modelsAPIURL = value
	}
	return 0, ""
}

func decodeProviderUpdateDeclarations(body map[string]any, updates *store.ProviderUpdates) (int, string) {
	if raw, present := body["subscriptionTypes"]; present {
		var types []string
		if err := remarshal(raw, &types); err != nil {
			return http.StatusBadRequest, "Provider subscriptionTypes must be an array of strings"
		}
		updates.SubscriptionTypes = &types
	}
	if raw, present := body["credentialFields"]; present {
		var fields []providers.CredentialField
		if err := remarshal(raw, &fields); err != nil {
			return http.StatusBadRequest, "Invalid provider credentialFields"
		}
		updates.CredentialFields = &fields
	}
	if raw, present := body["capabilities"]; present {
		var caps providers.Capabilities
		if err := remarshal(raw, &caps); err != nil {
			return http.StatusBadRequest, "Invalid provider capabilities"
		}
		updates.Capabilities = &caps
	}
	if raw, present := body["modelsApiUrl"]; present {
		value, ok := raw.(string)
		if !ok {
			return http.StatusBadRequest, "Provider modelsApiUrl must be a string"
		}
		updates.ModelsAPIURL = &value
	}
	return 0, ""
}

func decodeProviderScriptCreate(body map[string]any, input *store.ProviderInput) (int, string) {
	if raw, present := body["script"]; present {
		text, ok := raw.(string)
		if !ok {
			return http.StatusBadRequest, "Provider script must be a string"
		}
		input.Script = text
	}
	if raw, present := body["config"]; present {
		var config map[string]string
		if err := remarshal(raw, &config); err != nil {
			return http.StatusBadRequest, "Provider config must be an object mapping strings to strings"
		}
		input.Config = config
	}
	if raw, present := body["scriptTimeoutSeconds"]; present {
		value, ok := decodeInteger(raw)
		if !ok {
			return http.StatusBadRequest, "Provider scriptTimeoutSeconds must be an integer"
		}
		input.ScriptTimeoutSeconds = value
	}
	if raw, present := body["scriptMemoryMiB"]; present {
		value, ok := decodeInteger(raw)
		if !ok {
			return http.StatusBadRequest, "Provider scriptMemoryMiB must be an integer"
		}
		input.ScriptMemoryMiB = value
	}
	return 0, ""
}

func decodeProviderScriptUpdate(body map[string]any, updates *store.ProviderUpdates) (int, string) {
	if raw, present := body["script"]; present {
		text, ok := raw.(string)
		if !ok {
			return http.StatusBadRequest, "Provider script must be a string"
		}
		updates.Script = &text
	}
	if raw, present := body["config"]; present {
		var config map[string]string
		if err := remarshal(raw, &config); err != nil {
			return http.StatusBadRequest, "Provider config must be an object mapping strings to strings"
		}
		updates.Config = &config
	}
	if raw, present := body["scriptTimeoutSeconds"]; present {
		value, ok := decodeInteger(raw)
		if !ok {
			return http.StatusBadRequest, "Provider scriptTimeoutSeconds must be an integer"
		}
		updates.ScriptTimeoutSeconds = &value
	}
	if raw, present := body["scriptMemoryMiB"]; present {
		value, ok := decodeInteger(raw)
		if !ok {
			return http.StatusBadRequest, "Provider scriptMemoryMiB must be an integer"
		}
		updates.ScriptMemoryMiB = &value
	}
	return 0, ""
}

func decodeInteger(raw any) (int, bool) {
	value, ok := raw.(float64)
	if !ok || math.IsNaN(value) || math.IsInf(value, 0) || value != math.Trunc(value) {
		return 0, false
	}
	if value < math.MinInt32 || value > math.MaxInt32 {
		return 0, false
	}
	return int(value), true
}

// writeProviderError maps store provider errors to the HTTP contract shared by
// the provider management routes.
func writeProviderError(w http.ResponseWriter, err error, fallback string) {
	var inUse *store.ProviderInUseError
	var typeConflict *store.ProviderSubscriptionConflictError
	switch {
	case errors.Is(err, store.ErrProviderNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrProviderExists):
		writeError(w, http.StatusConflict, err.Error())
	case errors.As(err, &typeConflict):
		writeJSONAligned(w, http.StatusConflict, struct {
			Error         string                    `json:"error"`
			Subscriptions []store.ProviderReference `json:"subscriptions"`
		}{
			Error:         err.Error(),
			Subscriptions: nonNilProviderRefs(typeConflict.Subscriptions),
		})
	case errors.As(err, &inUse):
		writeJSONAligned(w, http.StatusConflict, struct {
			Error         string                    `json:"error"`
			Subscriptions []store.ProviderReference `json:"subscriptions"`
			Tools         []store.ProviderReference `json:"tools"`
		}{
			Error:         err.Error(),
			Subscriptions: nonNilProviderRefs(inUse.Subscriptions),
			Tools:         nonNilProviderRefs(inUse.Tools),
		})
	case errors.Is(err, store.ErrProviderIDRequired),
		errors.Is(err, store.ErrProviderIDInvalid),
		errors.Is(err, store.ErrProviderNameRequired),
		errors.Is(err, store.ErrProviderWebsiteInvalid),
		errors.Is(err, store.ErrProviderModelsURLInvalid),
		errors.Is(err, store.ErrProviderNotBuiltin),
		errors.Is(err, store.ErrProviderDeclarationsReadOnly),
		errors.Is(err, store.ErrSubscriptionTypesRequired),
		errors.Is(err, store.ErrSubscriptionTypeInvalid),
		errors.Is(err, store.ErrSubscriptionTypeDuplicate),
		errors.Is(err, store.ErrCredentialFieldKeyInvalid),
		errors.Is(err, store.ErrCredentialFieldKeyDuplicate),
		errors.Is(err, store.ErrCredentialFieldLabelRequired),
		errors.Is(err, store.ErrCredentialFieldTypeInvalid),
		errors.Is(err, store.ErrCapabilityAdapterInvalid),
		errors.Is(err, store.ErrModelsCapabilityWithoutURL),
		errors.Is(err, store.ErrProviderScriptInvalid),
		errors.Is(err, store.ErrProviderScriptTooLong),
		errors.Is(err, store.ErrProviderScriptTimeoutInvalid),
		errors.Is(err, store.ErrProviderScriptMemoryInvalid),
		errors.Is(err, store.ErrProviderConfigInvalid):
		writeError(w, http.StatusBadRequest, err.Error())
	default:
		writeError(w, http.StatusInternalServerError, fallback)
	}
}

func nonNilProviderRefs(refs []store.ProviderReference) []store.ProviderReference {
	if refs == nil {
		return []store.ProviderReference{}
	}
	return refs
}

// scriptDryRunResponse is the dry-run endpoint body: the validated result or
// error plus any console.log output from the script.
type scriptDryRunResponse struct {
	Result any      `json:"result"`
	Error  *string  `json:"error"`
	Logs   []string `json:"logs"`
}

// handleProviderScriptDryRun serves POST /api/providers/{id}/script/dry-run
// (#54). It runs the provider's script (or the editor's unsaved script/config
// override) with temporary credentials and returns the result, error and
// console output. Temporary credentials are never persisted.
func handleProviderScriptDryRun(opts Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id := chi.URLParam(r, "id")
		provider, ok := opts.providerByID(id)
		if !ok {
			writeError(w, http.StatusNotFound, "Provider not found")
			return
		}
		body, err := decodeObjectBody(r)
		if err != nil {
			writeError(w, http.StatusBadRequest, "Invalid JSON in request body")
			return
		}
		kind, _ := body["kind"].(string)
		if kind != "usage" && kind != "balance" {
			writeError(w, http.StatusBadRequest, `Script kind must be "usage" or "balance"`)
			return
		}
		credentials, status, message := decodeDryRunCredentials(body)
		if status != 0 {
			writeError(w, status, message)
			return
		}
		scriptSource := provider.Script
		if raw, present := body["script"]; present {
			text, ok := raw.(string)
			if !ok {
				writeError(w, http.StatusBadRequest, "Provider script must be a string")
				return
			}
			scriptSource = text
		}
		if len(scriptSource) > providers.MaxScriptBytes {
			writeError(w, http.StatusBadRequest,
				fmt.Sprintf("Script exceeds maximum length of %d bytes", providers.MaxScriptBytes))
			return
		}
		config := provider.Config
		if raw, present := body["config"]; present {
			var override map[string]string
			if err := remarshal(raw, &override); err != nil {
				writeError(w, http.StatusBadRequest, "Provider config must be an object mapping strings to strings")
				return
			}
			config = override
		}
		planID := ""
		if raw, present := body["planId"]; present {
			text, ok := raw.(string)
			if !ok {
				writeError(w, http.StatusBadRequest, "Provider planId must be a string")
				return
			}
			planID = text
		}
		if config == nil {
			config = map[string]string{}
		}
		subscriptionType := "recurring"
		if kind == "balance" {
			subscriptionType = "one-time"
		}
		runtime := opts.Script
		if runtime == nil {
			runtime = script.New()
		}
		result, runErr := runtime.Run(r.Context(), script.RunRequest{
			Script: scriptSource,
			Kind:   kind,
			Subscription: script.SubscriptionInput{
				Provider:         provider.ID,
				SubscriptionType: subscriptionType,
				PlanID:           planID,
				Credentials:      credentials,
			},
			Provider: script.ProviderInput{
				ID:      provider.ID,
				Name:    provider.Name,
				Website: provider.Website,
				Config:  config,
			},
			Timeout:   time.Duration(provider.EffectiveScriptTimeoutSeconds()) * time.Second,
			MemoryMiB: provider.EffectiveScriptMemoryMiB(),
		})
		logs := result.Logs
		if logs == nil {
			logs = []string{}
		}
		response := scriptDryRunResponse{Logs: logs}
		if runErr != nil {
			message := runErr.Error()
			response.Error = &message
		} else if kind == "usage" {
			response.Result = result.Usage
		} else {
			response.Result = result.Balance
		}
		writeNoStoreJSON(w, http.StatusOK, response)
	}
}

func decodeDryRunCredentials(body map[string]any) (map[string]string, int, string) {
	credentials := map[string]string{}
	raw, present := body["credentials"]
	if !present || raw == nil {
		return credentials, 0, ""
	}
	values, ok := raw.(map[string]any)
	if !ok {
		return nil, http.StatusBadRequest, "Credentials must be an object"
	}
	for key, value := range values {
		text, ok := value.(string)
		if !ok {
			return nil, http.StatusBadRequest, "Credentials values must be strings"
		}
		credentials[key] = text
	}
	return credentials, 0, ""
}

// handleUnregisteredProviders serves GET /api/providers/unregistered: distinct
// in-use providerCustom names with counts.
func handleUnregisteredProviders(opts Options) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		subscriptions, tools := opts.providerRefs()
		names := providers.UnregisteredProviderNames(subscriptions, tools)
		if names == nil {
			names = []providers.UnregisteredProviderName{}
		}
		writeJSONAligned(w, http.StatusOK, names)
	}
}

// writeJSONAligned writes the payload the way the old stack's NextResponse.json
// does: HTML characters are NOT escaped (fangzhou's model URLs contain raw "&"),
// and the body has no trailing newline. Byte alignment is an acceptance
// criterion for the API surface.
func writeJSONAligned(w http.ResponseWriter, status int, payload any) {
	body, err := marshalAligned(payload)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "encode response"})
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// marshalAligned encodes payload the way JSON.stringify does for the old
// stack: raw HTML characters and no trailing newline.
func marshalAligned(payload any) ([]byte, error) {
	var buf bytes.Buffer
	encoder := json.NewEncoder(&buf)
	encoder.SetEscapeHTML(false)
	if err := encoder.Encode(payload); err != nil {
		return nil, err
	}
	return bytes.TrimRight(buf.Bytes(), "\n"), nil
}
