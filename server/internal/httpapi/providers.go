package httpapi

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"ai-subscriptions/internal/providers"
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
		provider, err := opts.ProviderAdmin.CreateProvider(store.ProviderInput{
			ID:          id,
			Name:        name,
			Description: description,
			Website:     website,
		})
		if err != nil {
			writeProviderError(w, err, "Failed to create provider")
			return
		}
		writeJSONAligned(w, http.StatusCreated, provider)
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
		provider, err := opts.ProviderAdmin.UpdateProvider(pathID, updates)
		if err != nil {
			writeProviderError(w, err, "Failed to update provider")
			return
		}
		writeJSONAligned(w, http.StatusOK, provider)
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
		writeJSONAligned(w, http.StatusOK, provider)
	}
}

// writeProviderError maps store provider errors to the HTTP contract shared by
// the provider management routes.
func writeProviderError(w http.ResponseWriter, err error, fallback string) {
	var inUse *store.ProviderInUseError
	switch {
	case errors.Is(err, store.ErrProviderNotFound):
		writeError(w, http.StatusNotFound, err.Error())
	case errors.Is(err, store.ErrProviderExists):
		writeError(w, http.StatusConflict, err.Error())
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
		errors.Is(err, store.ErrProviderNotBuiltin):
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
