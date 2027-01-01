package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"

	"ai-subscriptions/internal/providers"
	"ai-subscriptions/internal/providers/seeddata"
	scriptrunner "ai-subscriptions/internal/script"
)

// ProviderCatalog is the read-only provider directory the store depends on
// (ADR-0020). *Store implements it over the SQLite provider tables; tests can
// inject a fixture through WithProviderCatalog. Keeping the dependency behind
// an interface avoids the providers package ever importing the store.
type ProviderCatalog interface {
	Providers() ([]providers.Provider, error)
	ProviderByID(id string) (providers.Provider, bool)
}

// WithProviderCatalog replaces the read-only provider directory used for
// subscription plan resolution. Production leaves the default (the store's own
// SQLite-backed catalogue).
func WithProviderCatalog(catalog ProviderCatalog) Option {
	return func(s *Store) { s.catalog = catalog }
}

// Provider errors carry the messages the HTTP layer surfaces verbatim.
var (
	ErrProviderIDRequired           = errors.New("Provider id is required")
	ErrProviderIDInvalid            = errors.New("Provider id must be 1-64 characters of letters, digits, '-' or '_'")
	ErrProviderNameRequired         = errors.New("Provider name is required")
	ErrProviderWebsiteInvalid       = errors.New("Provider website must be a valid HTTP or HTTPS URL")
	ErrProviderModelsURLInvalid     = errors.New("Provider modelsApiUrl must be a valid HTTP or HTTPS URL")
	ErrProviderExists               = errors.New("Provider id already exists")
	ErrProviderNotFound             = errors.New("Provider not found")
	ErrProviderNotBuiltin           = errors.New("Only built-in providers can be restored")
	ErrProviderDeclarationsReadOnly = errors.New("Built-in provider declarations are read-only")
	ErrSubscriptionTypesRequired    = errors.New("Provider must support at least one subscription type")
	ErrSubscriptionTypeInvalid      = errors.New("Invalid subscription type")
	ErrSubscriptionTypeDuplicate    = errors.New("Duplicate subscription type")
	ErrCredentialFieldKeyInvalid    = errors.New("Credential field key is invalid")
	ErrCredentialFieldKeyDuplicate  = errors.New("Duplicate credential field key")
	ErrCredentialFieldLabelRequired = errors.New("Credential field label is required")
	ErrCredentialFieldTypeInvalid   = errors.New("Credential field type must be text or password")
	ErrCapabilityAdapterInvalid     = errors.New("Unsupported capability adapter")
	ErrModelsCapabilityWithoutURL   = errors.New("Models query requires modelsApiUrl")
	ErrSubscriptionTypeNotSupported = errors.New("Subscription type is not supported by provider")
	ErrProviderScriptInvalid        = errors.New("Invalid provider script")
	ErrProviderScriptTooLong        = errors.New("Provider script exceeds maximum length")
	ErrProviderScriptTimeoutInvalid = errors.New("Provider scriptTimeoutSeconds must be 0 (use default) or between 1 and 300")
	ErrProviderScriptMemoryInvalid  = errors.New("Provider scriptMemoryMiB must be 0 (use default) or between 16 and 512")
	ErrProviderConfigInvalid        = errors.New("Provider config must be an object of 1-64 non-empty string keys with at most 64 entries")
)

// providerIDPattern keeps ids safe as DATA_DIR/providers/<id>/ directory names
// (#55) while allowing existing camelCase built-in ids such as byteDance.
var providerIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// credentialFieldKeyPattern keeps credential keys valid JSON keys and
// identifier-like for scripts (#54): letters, digits, '_' or '-', starting
// with a letter or '_'.
var credentialFieldKeyPattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_-]{0,63}$`)

// ProviderInput is the writable part of a provider on create.
type ProviderInput struct {
	ID                string
	Name              string
	Description       string
	Website           string
	SubscriptionTypes []string
	CredentialFields  []providers.CredentialField
	// Capabilities is optional; nil means every capability is unsupported.
	Capabilities *providers.Capabilities
	// ModelsAPIURL is the OpenAI-compatible model list endpoint. A non-empty
	// value enables the models capability with the OpenAI-compatible adapter.
	ModelsAPIURL string
	// Script is the provider's script adapter source (#54). Saving compiles it
	// for syntax only and never executes it.
	Script               string
	Config               map[string]string
	ScriptTimeoutSeconds int
	ScriptMemoryMiB      int
}

// ProviderUpdates is a partial update: nil fields are left unchanged. Enabled
// toggles participation in new subscription/tool provider options. Built-in
// providers reject declaration updates (credential fields, capabilities,
// modelsApiUrl); subscription types stay editable.
type ProviderUpdates struct {
	Name              *string
	Description       *string
	Website           *string
	Enabled           *bool
	SubscriptionTypes *[]string
	CredentialFields  *[]providers.CredentialField
	Capabilities      *providers.Capabilities
	ModelsAPIURL      *string
	// Script, Config and the script limits are user-editable on any provider;
	// built-ins restore them to empty/0 defaults.
	Script               *string
	Config               *map[string]string
	ScriptTimeoutSeconds *int
	ScriptMemoryMiB      *int
}

// ProviderReference names a subscription or tool that references a provider.
type ProviderReference struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ProviderInUseError refuses deletion of a referenced provider and lists the
// referencing subscriptions and tools (ADR-0020).
type ProviderInUseError struct {
	Subscriptions []ProviderReference
	Tools         []ProviderReference
}

func (e *ProviderInUseError) Error() string {
	return "Provider is referenced by subscriptions or tools"
}

// ProviderSubscriptionConflictError refuses narrowing a provider's
// subscription type declaration when existing subscriptions fall outside the
// new declaration, listing those subscriptions.
type ProviderSubscriptionConflictError struct {
	Subscriptions []ProviderReference
}

func (e *ProviderSubscriptionConflictError) Error() string {
	return "Provider subscription types do not cover existing subscriptions"
}

const providerSelectColumns = `id, name, description, website, balance_api_url, usage_api_url,
	models_api_url, models_require_credentials, subscription_types, usage_adapter,
	balance_adapter, models_adapter, script, config, script_timeout_seconds,
	script_memory_mib, enabled, is_builtin, deleted_at`

// Providers returns the active (non-deleted) provider catalogue in seed/display
// order, with plans and credential fields attached. Disabled providers stay in
// the list so existing subscriptions still resolve them; callers hide them from
// new-record options. Tombstoned built-ins are excluded unless requested
// through ProvidersIncludingDeleted.
func (s *Store) Providers() ([]providers.Provider, error) {
	return s.listProviders(context.Background(), s.db, false)
}

// ProvidersIncludingDeleted returns the management listing: the active
// catalogue plus tombstoned built-in rows marked Deleted so the management page
// can offer restore-default.
func (s *Store) ProvidersIncludingDeleted() ([]providers.Provider, error) {
	return s.listProviders(context.Background(), s.db, true)
}

type providerQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

type rowScanner interface {
	Scan(dest ...any) error
}

func (s *Store) listProviders(ctx context.Context, q providerQueryer, includeDeleted bool) ([]providers.Provider, error) {
	where := "WHERE deleted_at = ''"
	if includeDeleted {
		where = ""
	}
	rows, err := q.QueryContext(ctx, `SELECT `+providerSelectColumns+`
		FROM providers `+where+`
		ORDER BY sort_order, rowid`)
	if err != nil {
		return nil, fmt.Errorf("list providers: %w", err)
	}
	list := make([]providers.Provider, 0)
	for rows.Next() {
		provider, err := scanProviderRow(rows)
		if err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan provider: %w", err)
		}
		list = append(list, provider)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, fmt.Errorf("iterate providers: %w", err)
	}
	if err := rows.Close(); err != nil {
		return nil, fmt.Errorf("close providers: %w", err)
	}

	index := make(map[string]int, len(list))
	for i := range list {
		index[list[i].ID] = i
	}

	planRows, err := q.QueryContext(ctx, `
		SELECT provider_id, id, name, usage_api_url, models_api_url,
		       models_require_credentials,
		       usage_supported, usage_adapter,
		       balance_supported, balance_adapter,
		       models_supported, models_adapter
		FROM provider_plans
		ORDER BY provider_id, sort_order, rowid`)
	if err != nil {
		return nil, fmt.Errorf("list provider plans: %w", err)
	}
	for planRows.Next() {
		var providerID string
		var plan providers.PlanDefinition
		var modelsRequireCredentials sql.NullInt64
		var usageSupported, balanceSupported, modelsSupported sql.NullInt64
		var usageAdapter, balanceAdapter, planModelsAdapter string
		if err := planRows.Scan(
			&providerID,
			&plan.ID,
			&plan.Name,
			&plan.UsageAPIURL,
			&plan.ModelsAPIURL,
			&modelsRequireCredentials,
			&usageSupported, &usageAdapter,
			&balanceSupported, &balanceAdapter,
			&modelsSupported, &planModelsAdapter,
		); err != nil {
			planRows.Close()
			return nil, fmt.Errorf("scan provider plan: %w", err)
		}
		plan.ModelsRequireCredentials = nullBoolPtr(modelsRequireCredentials)
		plan.Capabilities = planCapabilitiesFromColumns(
			usageSupported, usageAdapter,
			balanceSupported, balanceAdapter,
			modelsSupported, planModelsAdapter,
		)
		if position, ok := index[providerID]; ok {
			list[position].Plans = append(list[position].Plans, plan)
		}
	}
	if err := planRows.Err(); err != nil {
		planRows.Close()
		return nil, fmt.Errorf("iterate provider plans: %w", err)
	}
	if err := planRows.Close(); err != nil {
		return nil, fmt.Errorf("close provider plans: %w", err)
	}

	fieldRows, err := q.QueryContext(ctx, `
		SELECT provider_id, key, label, type, required
		FROM provider_credential_fields
		ORDER BY provider_id, sort_order, rowid`)
	if err != nil {
		return nil, fmt.Errorf("list provider credential fields: %w", err)
	}
	for fieldRows.Next() {
		var providerID string
		var field providers.CredentialField
		var required int
		if err := fieldRows.Scan(&providerID, &field.Key, &field.Label, &field.Type, &required); err != nil {
			fieldRows.Close()
			return nil, fmt.Errorf("scan provider credential field: %w", err)
		}
		field.Required = required != 0
		if position, ok := index[providerID]; ok {
			list[position].CredentialFields = append(list[position].CredentialFields, field)
		}
	}
	if err := fieldRows.Err(); err != nil {
		fieldRows.Close()
		return nil, fmt.Errorf("iterate provider credential fields: %w", err)
	}
	if err := fieldRows.Close(); err != nil {
		return nil, fmt.Errorf("close provider credential fields: %w", err)
	}
	return list, nil
}

func scanProviderRow(scanner rowScanner) (providers.Provider, error) {
	var provider providers.Provider
	var modelsRequireCredentials sql.NullInt64
	var subscriptionTypesJSON string
	var usageAdapter, balanceAdapter, modelsAdapter string
	var configJSON string
	var enabled, isBuiltin int
	var deletedAt string
	if err := scanner.Scan(
		&provider.ID,
		&provider.Name,
		&provider.Description,
		&provider.Website,
		&provider.BalanceAPIURL,
		&provider.UsageAPIURL,
		&provider.ModelsAPIURL,
		&modelsRequireCredentials,
		&subscriptionTypesJSON,
		&usageAdapter,
		&balanceAdapter,
		&modelsAdapter,
		&provider.Script,
		&configJSON,
		&provider.ScriptTimeoutSeconds,
		&provider.ScriptMemoryMiB,
		&enabled,
		&isBuiltin,
		&deletedAt,
	); err != nil {
		return providers.Provider{}, err
	}
	provider.Config = decodeProviderConfig(configJSON)
	subscriptionTypes, err := decodeSubscriptionTypes(subscriptionTypesJSON)
	if err != nil {
		return providers.Provider{}, err
	}
	provider.SubscriptionTypes = subscriptionTypes
	provider.Capabilities = providers.Capabilities{
		Usage:   capabilityFromAdapter(usageAdapter),
		Balance: capabilityFromAdapter(balanceAdapter),
		Models:  capabilityFromAdapter(modelsAdapter),
	}
	provider.ModelsRequireCredentials = nullBoolPtr(modelsRequireCredentials)
	provider.Enabled = boolPointer(enabled != 0)
	provider.IsBuiltin = boolPointer(isBuiltin != 0)
	provider.Deleted = deletedAt != ""
	return provider, nil
}

func capabilityFromAdapter(adapter string) providers.CapabilityDeclaration {
	if adapter == "" {
		return providers.CapabilityDeclaration{}
	}
	return providers.CapabilityDeclaration{Supported: true, Adapter: adapter}
}

func adapterFromCapability(declaration providers.CapabilityDeclaration) string {
	if !declaration.Supported {
		return ""
	}
	return declaration.Adapter
}

func planCapabilitiesFromColumns(
	usageSupported sql.NullInt64, usageAdapter string,
	balanceSupported sql.NullInt64, balanceAdapter string,
	modelsSupported sql.NullInt64, modelsAdapter string,
) *providers.PlanCapabilities {
	var capabilities providers.PlanCapabilities
	any := false
	if usageSupported.Valid {
		any = true
		capabilities.Usage = overrideFromColumns(usageSupported, usageAdapter)
	}
	if balanceSupported.Valid {
		any = true
		capabilities.Balance = overrideFromColumns(balanceSupported, balanceAdapter)
	}
	if modelsSupported.Valid {
		any = true
		capabilities.Models = overrideFromColumns(modelsSupported, modelsAdapter)
	}
	if !any {
		return nil
	}
	return &capabilities
}

func overrideFromColumns(supported sql.NullInt64, adapter string) *providers.CapabilityDeclaration {
	if !supported.Valid || supported.Int64 == 0 {
		return &providers.CapabilityDeclaration{}
	}
	return &providers.CapabilityDeclaration{Supported: true, Adapter: adapter}
}

func planCapabilityArgs(override *providers.CapabilityDeclaration) (any, string) {
	if override == nil {
		return nil, ""
	}
	if !override.Supported {
		return 0, ""
	}
	return 1, override.Adapter
}

func decodeSubscriptionTypes(raw string) ([]string, error) {
	if strings.TrimSpace(raw) == "" {
		return providers.DefaultSubscriptionTypes(), nil
	}
	var types []string
	if err := json.Unmarshal([]byte(raw), &types); err != nil {
		return nil, fmt.Errorf("decode provider subscription types: %w", err)
	}
	if len(types) == 0 {
		return providers.DefaultSubscriptionTypes(), nil
	}
	return types, nil
}

func encodeSubscriptionTypes(types []string) string {
	encoded, err := json.Marshal(types)
	if err != nil {
		return `["recurring","one-time"]`
	}
	return string(encoded)
}

func boolPointer(value bool) *bool { return &value }

func decodeProviderConfig(raw string) map[string]string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	var config map[string]string
	if err := json.Unmarshal([]byte(raw), &config); err != nil {
		return nil
	}
	if len(config) == 0 {
		return nil
	}
	return config
}

func encodeProviderConfig(config map[string]string) string {
	if len(config) == 0 {
		return "{}"
	}
	encoded, err := json.Marshal(config)
	if err != nil {
		return "{}"
	}
	return string(encoded)
}

func normalizeProviderScript(raw string) (string, error) {
	if len(raw) > providers.MaxScriptBytes {
		return "", fmt.Errorf("%w: %d bytes exceeds %d", ErrProviderScriptTooLong, len(raw), providers.MaxScriptBytes)
	}
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	if err := scriptrunner.ValidateSource(raw); err != nil {
		return "", fmt.Errorf("%w: %v", ErrProviderScriptInvalid, err)
	}
	return raw, nil
}

func normalizeProviderConfig(input map[string]string) (map[string]string, error) {
	if len(input) == 0 {
		return nil, nil
	}
	if len(input) > 64 {
		return nil, fmt.Errorf("%w: too many entries", ErrProviderConfigInvalid)
	}
	normalized := make(map[string]string, len(input))
	totalBytes := 0
	for rawKey, value := range input {
		key := strings.TrimSpace(rawKey)
		if key == "" || len(key) > 64 {
			return nil, fmt.Errorf("%w: invalid key %q", ErrProviderConfigInvalid, rawKey)
		}
		if _, exists := normalized[key]; exists {
			return nil, fmt.Errorf("%w: duplicate key %q", ErrProviderConfigInvalid, key)
		}
		totalBytes += len(key) + len(value)
		if totalBytes > 64*1024 {
			return nil, fmt.Errorf("%w: too large", ErrProviderConfigInvalid)
		}
		normalized[key] = value
	}
	return normalized, nil
}

func normalizeScriptTimeoutSeconds(value int) (int, error) {
	if value == 0 {
		return 0, nil
	}
	if value < providers.MinScriptTimeoutSeconds || value > providers.MaxScriptTimeoutSeconds {
		return 0, ErrProviderScriptTimeoutInvalid
	}
	return value, nil
}

func normalizeScriptMemoryMiB(value int) (int, error) {
	if value == 0 {
		return 0, nil
	}
	if value < providers.MinScriptMemoryMiB || value > providers.MaxScriptMemoryMiB {
		return 0, ErrProviderScriptMemoryInvalid
	}
	return value, nil
}

// ProviderByID returns one active provider with its plans and credential
// fields. Unknown and tombstoned ids report ok=false; disabled providers are
// still returned so existing subscriptions keep resolving and querying them.
// Read errors degrade the same way so query guards keep their "not supported"
// behaviour.
func (s *Store) ProviderByID(id string) (providers.Provider, bool) {
	ctx := context.Background()
	rows, err := s.db.QueryContext(ctx, `SELECT `+providerSelectColumns+`
		FROM providers
		WHERE id = ? AND deleted_at = ''`, id)
	if err != nil {
		return providers.Provider{}, false
	}
	if !rows.Next() {
		rows.Close()
		return providers.Provider{}, false
	}
	provider, err := scanProviderRow(rows)
	if err != nil {
		rows.Close()
		return providers.Provider{}, false
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return providers.Provider{}, false
	}
	if err := rows.Close(); err != nil {
		return providers.Provider{}, false
	}

	planRows, err := s.db.QueryContext(ctx, `
		SELECT id, name, usage_api_url, models_api_url, models_require_credentials,
		       usage_supported, usage_adapter,
		       balance_supported, balance_adapter,
		       models_supported, models_adapter
		FROM provider_plans
		WHERE provider_id = ?
		ORDER BY sort_order, rowid`, id)
	if err != nil {
		return providers.Provider{}, false
	}
	for planRows.Next() {
		var plan providers.PlanDefinition
		var planModelsRequireCredentials sql.NullInt64
		var usageSupported, balanceSupported, modelsSupported sql.NullInt64
		var usageAdapter, balanceAdapter, planModelsAdapter string
		if err := planRows.Scan(
			&plan.ID,
			&plan.Name,
			&plan.UsageAPIURL,
			&plan.ModelsAPIURL,
			&planModelsRequireCredentials,
			&usageSupported, &usageAdapter,
			&balanceSupported, &balanceAdapter,
			&modelsSupported, &planModelsAdapter,
		); err != nil {
			planRows.Close()
			return providers.Provider{}, false
		}
		plan.ModelsRequireCredentials = nullBoolPtr(planModelsRequireCredentials)
		plan.Capabilities = planCapabilitiesFromColumns(
			usageSupported, usageAdapter,
			balanceSupported, balanceAdapter,
			modelsSupported, planModelsAdapter,
		)
		provider.Plans = append(provider.Plans, plan)
	}
	if err := planRows.Err(); err != nil {
		planRows.Close()
		return providers.Provider{}, false
	}
	// Close before the next query: the store runs on a single connection.
	if err := planRows.Close(); err != nil {
		return providers.Provider{}, false
	}

	fieldRows, err := s.db.QueryContext(ctx, `
		SELECT key, label, type, required
		FROM provider_credential_fields
		WHERE provider_id = ?
		ORDER BY sort_order, rowid`, id)
	if err != nil {
		return providers.Provider{}, false
	}
	for fieldRows.Next() {
		var field providers.CredentialField
		var required int
		if err := fieldRows.Scan(&field.Key, &field.Label, &field.Type, &required); err != nil {
			fieldRows.Close()
			return providers.Provider{}, false
		}
		field.Required = required != 0
		provider.CredentialFields = append(provider.CredentialFields, field)
	}
	if err := fieldRows.Err(); err != nil {
		fieldRows.Close()
		return providers.Provider{}, false
	}
	if err := fieldRows.Close(); err != nil {
		return providers.Provider{}, false
	}
	return provider, true
}

// validateSubscriptionType rejects creating or updating a subscription whose
// type falls outside the provider's declared subscription types. Unknown
// providers (no catalogue record) are left to the existing plan rules.
func (s *Store) validateSubscriptionType(providerID, subscriptionType string) error {
	if s.catalog == nil {
		return nil
	}
	provider, ok := s.catalog.ProviderByID(providerID)
	if !ok {
		return nil
	}
	if !providers.ProviderSupportsSubscriptionType(provider, subscriptionType) {
		return fmt.Errorf("%w: %q (%s)", ErrSubscriptionTypeNotSupported, subscriptionType, providerID)
	}
	return nil
}

// loadProviderTx reads the full current provider row inside a transaction.
func loadProviderTx(ctx context.Context, tx *sql.Tx, id string) (providers.Provider, error) {
	row := tx.QueryRowContext(ctx, `SELECT `+providerSelectColumns+`
		FROM providers WHERE id = ?`, id)
	provider, err := scanProviderRow(row)
	if errors.Is(err, sql.ErrNoRows) {
		return providers.Provider{}, ErrProviderNotFound
	}
	if err != nil {
		return providers.Provider{}, fmt.Errorf("load provider: %w", err)
	}
	if provider.Deleted {
		return providers.Provider{}, ErrProviderNotFound
	}
	return provider, nil
}

func normalizeSubscriptionTypes(input []string) ([]string, error) {
	if len(input) == 0 {
		return nil, ErrSubscriptionTypesRequired
	}
	seen := make(map[string]bool, len(input))
	normalized := make([]string, 0, len(input))
	for _, raw := range input {
		value := strings.TrimSpace(raw)
		if value != "recurring" && value != "one-time" {
			return nil, fmt.Errorf("%w: %s", ErrSubscriptionTypeInvalid, raw)
		}
		if seen[value] {
			return nil, fmt.Errorf("%w: %s", ErrSubscriptionTypeDuplicate, value)
		}
		seen[value] = true
		normalized = append(normalized, value)
	}
	return normalized, nil
}

func normalizeCredentialFields(input []providers.CredentialField) ([]providers.CredentialField, error) {
	seen := make(map[string]bool, len(input))
	normalized := make([]providers.CredentialField, 0, len(input))
	for _, raw := range input {
		key := strings.TrimSpace(raw.Key)
		label := strings.TrimSpace(raw.Label)
		fieldType := strings.TrimSpace(raw.Type)
		if key == "" || !credentialFieldKeyPattern.MatchString(key) {
			return nil, fmt.Errorf("%w: %s", ErrCredentialFieldKeyInvalid, raw.Key)
		}
		if seen[key] {
			return nil, fmt.Errorf("%w: %s", ErrCredentialFieldKeyDuplicate, key)
		}
		if label == "" {
			return nil, fmt.Errorf("%w: %s", ErrCredentialFieldLabelRequired, key)
		}
		if fieldType != "text" && fieldType != "password" {
			return nil, fmt.Errorf("%w: %s", ErrCredentialFieldTypeInvalid, fieldType)
		}
		seen[key] = true
		normalized = append(normalized, providers.CredentialField{
			Key: key, Label: label, Type: fieldType, Required: raw.Required,
		})
	}
	return normalized, nil
}

// normalizeCapabilities validates adapter names and derives the models
// capability from the OpenAI-compatible models endpoint: a non-empty URL
// enables models with the OpenAI-compatible adapter, clearing it disables the
// capability. Unsupported capabilities carry no adapter.
func normalizeCapabilities(caps providers.Capabilities, modelsAPIURL string) (providers.Capabilities, error) {
	for _, kind := range []providers.CapabilityKind{providers.CapabilityUsage, providers.CapabilityBalance} {
		declaration := capabilityPtr(&caps, kind)
		if !declaration.Supported {
			declaration.Adapter = ""
			continue
		}
		adapter := strings.TrimSpace(declaration.Adapter)
		if adapter == "" {
			return providers.Capabilities{}, ErrCapabilityAdapterInvalid
		}
		if adapter != providers.AdapterScript && !providers.HasBuiltinAdapter(kind, adapter) {
			return providers.Capabilities{}, fmt.Errorf("%w: %s", ErrCapabilityAdapterInvalid, adapter)
		}
		declaration.Adapter = adapter
	}
	if modelsAPIURL == "" {
		if caps.Models.Supported {
			return providers.Capabilities{}, ErrModelsCapabilityWithoutURL
		}
		caps.Models = providers.CapabilityDeclaration{}
		return caps, nil
	}
	if caps.Models.Supported && caps.Models.Adapter != "" &&
		caps.Models.Adapter != providers.AdapterOpenAICompatible {
		return providers.Capabilities{}, fmt.Errorf("%w: %s", ErrCapabilityAdapterInvalid, caps.Models.Adapter)
	}
	caps.Models = providers.CapabilityDeclaration{
		Supported: true,
		Adapter:   providers.AdapterOpenAICompatible,
	}
	return caps, nil
}

func capabilityPtr(caps *providers.Capabilities, kind providers.CapabilityKind) *providers.CapabilityDeclaration {
	switch kind {
	case providers.CapabilityUsage:
		return &caps.Usage
	case providers.CapabilityBalance:
		return &caps.Balance
	case providers.CapabilityModels:
		return &caps.Models
	}
	return nil
}

func validateModelsAPIURL(raw string) error {
	if raw == "" {
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ErrProviderModelsURLInvalid
	}
	return nil
}

// CreateProvider adds a custom (non-built-in) provider. The id is immutable
// after creation and must not collide with any row, including a tombstoned
// built-in (restore-default is the way back for those).
func (s *Store) CreateProvider(input ProviderInput) (providers.Provider, error) {
	if input.ID == "" {
		return providers.Provider{}, ErrProviderIDRequired
	}
	if !providerIDPattern.MatchString(input.ID) {
		return providers.Provider{}, ErrProviderIDInvalid
	}
	name := strings.TrimSpace(input.Name)
	if name == "" {
		return providers.Provider{}, ErrProviderNameRequired
	}
	description := strings.TrimSpace(input.Description)
	website := strings.TrimSpace(input.Website)
	if err := validateProviderWebsite(website); err != nil {
		return providers.Provider{}, err
	}
	modelsAPIURL := strings.TrimSpace(input.ModelsAPIURL)
	if err := validateModelsAPIURL(modelsAPIURL); err != nil {
		return providers.Provider{}, err
	}
	subscriptionTypes := input.SubscriptionTypes
	if subscriptionTypes == nil {
		subscriptionTypes = providers.DefaultSubscriptionTypes()
	}
	subscriptionTypes, err := normalizeSubscriptionTypes(subscriptionTypes)
	if err != nil {
		return providers.Provider{}, err
	}
	fields, err := normalizeCredentialFields(input.CredentialFields)
	if err != nil {
		return providers.Provider{}, err
	}
	caps := providers.Capabilities{}
	if input.Capabilities != nil {
		caps = *input.Capabilities
	}
	caps, err = normalizeCapabilities(caps, modelsAPIURL)
	if err != nil {
		return providers.Provider{}, err
	}
	script, err := normalizeProviderScript(input.Script)
	if err != nil {
		return providers.Provider{}, err
	}
	config, err := normalizeProviderConfig(input.Config)
	if err != nil {
		return providers.Provider{}, err
	}
	timeoutSeconds, err := normalizeScriptTimeoutSeconds(input.ScriptTimeoutSeconds)
	if err != nil {
		return providers.Provider{}, err
	}
	memoryMiB, err := normalizeScriptMemoryMiB(input.ScriptMemoryMiB)
	if err != nil {
		return providers.Provider{}, err
	}

	now := s.nowISO()
	ctx := context.Background()
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		var existing int
		if err := tx.QueryRowContext(ctx,
			"SELECT COUNT(*) FROM providers WHERE id = ?", input.ID).Scan(&existing); err != nil {
			return fmt.Errorf("check provider id: %w", err)
		}
		if existing > 0 {
			return ErrProviderExists
		}
		var sortOrder int
		if err := tx.QueryRowContext(ctx,
			"SELECT COALESCE(MAX(sort_order) + 1, 0) FROM providers").Scan(&sortOrder); err != nil {
			return fmt.Errorf("read provider sort order: %w", err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO providers(
				id, name, description, website, balance_api_url, usage_api_url,
				models_api_url, models_require_credentials, subscription_types,
				usage_adapter, balance_adapter, models_adapter,
				script, config, script_timeout_seconds, script_memory_mib,
				enabled, is_builtin, sort_order, deleted_at, created_at, updated_at
			) VALUES(?, ?, ?, ?, '', '', ?, NULL, ?, ?, ?, ?, ?, ?, ?, ?, 1, 0, ?, '', ?, ?)`,
			input.ID, name, description, website, modelsAPIURL,
			encodeSubscriptionTypes(subscriptionTypes),
			adapterFromCapability(caps.Usage), adapterFromCapability(caps.Balance), adapterFromCapability(caps.Models),
			script, encodeProviderConfig(config), timeoutSeconds, memoryMiB,
			sortOrder, now, now,
		); err != nil {
			return fmt.Errorf("insert provider: %w", err)
		}
		for position, field := range fields {
			if err := insertCredentialField(ctx, tx, input.ID, field, position); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return providers.Provider{}, err
	}
	provider, ok := s.ProviderByID(input.ID)
	if !ok {
		return providers.Provider{}, ErrProviderNotFound
	}
	return provider, nil
}

// UpdateProvider edits display fields, enabled, subscription types and (for
// custom providers only) credential fields, capabilities and modelsApiUrl.
// The id is part of the path, never a mutable field.
func (s *Store) UpdateProvider(id string, updates ProviderUpdates) (providers.Provider, error) {
	ctx := context.Background()
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		current, err := loadProviderTx(ctx, tx, id)
		if err != nil {
			return err
		}
		isBuiltin := current.IsBuiltin != nil && *current.IsBuiltin
		if isBuiltin && (updates.CredentialFields != nil || updates.Capabilities != nil || updates.ModelsAPIURL != nil) {
			return ErrProviderDeclarationsReadOnly
		}

		name := current.Name
		if updates.Name != nil {
			trimmed := strings.TrimSpace(*updates.Name)
			if trimmed == "" {
				return ErrProviderNameRequired
			}
			name = trimmed
		}
		description := current.Description
		if updates.Description != nil {
			description = strings.TrimSpace(*updates.Description)
		}
		website := current.Website
		if updates.Website != nil {
			trimmed := strings.TrimSpace(*updates.Website)
			if err := validateProviderWebsite(trimmed); err != nil {
				return err
			}
			website = trimmed
		}
		enabled := current.Enabled == nil || *current.Enabled
		if updates.Enabled != nil {
			enabled = *updates.Enabled
		}
		subscriptionTypes := current.SubscriptionTypes
		if updates.SubscriptionTypes != nil {
			normalized, err := normalizeSubscriptionTypes(*updates.SubscriptionTypes)
			if err != nil {
				return err
			}
			conflicts, err := providerSubscriptionTypeConflicts(ctx, tx, id, normalized)
			if err != nil {
				return err
			}
			if len(conflicts) > 0 {
				return &ProviderSubscriptionConflictError{Subscriptions: conflicts}
			}
			subscriptionTypes = normalized
		}
		modelsAPIURL := current.ModelsAPIURL
		if updates.ModelsAPIURL != nil {
			trimmed := strings.TrimSpace(*updates.ModelsAPIURL)
			if err := validateModelsAPIURL(trimmed); err != nil {
				return err
			}
			modelsAPIURL = trimmed
		}
		capabilities := current.Capabilities
		if updates.Capabilities != nil {
			capabilities = *updates.Capabilities
		}
		if updates.Capabilities == nil && updates.ModelsAPIURL != nil {
			// Clearing the OpenAI-compatible URL disables the models capability;
			// setting it enables the OpenAI-compatible adapter. Other
			// capabilities stay untouched.
			capabilities.Models = providers.CapabilityDeclaration{}
			if modelsAPIURL != "" {
				capabilities.Models = providers.CapabilityDeclaration{
					Supported: true,
					Adapter:   providers.AdapterOpenAICompatible,
				}
			}
		} else if updates.Capabilities != nil || updates.ModelsAPIURL != nil {
			capabilities, err = normalizeCapabilities(capabilities, modelsAPIURL)
			if err != nil {
				return err
			}
		}
		var fields []providers.CredentialField
		if updates.CredentialFields != nil {
			fields, err = normalizeCredentialFields(*updates.CredentialFields)
			if err != nil {
				return err
			}
		}
		script := current.Script
		if updates.Script != nil {
			script, err = normalizeProviderScript(*updates.Script)
			if err != nil {
				return err
			}
		}
		config := current.Config
		if updates.Config != nil {
			config, err = normalizeProviderConfig(*updates.Config)
			if err != nil {
				return err
			}
		}
		timeoutSeconds := current.ScriptTimeoutSeconds
		if updates.ScriptTimeoutSeconds != nil {
			timeoutSeconds, err = normalizeScriptTimeoutSeconds(*updates.ScriptTimeoutSeconds)
			if err != nil {
				return err
			}
		}
		memoryMiB := current.ScriptMemoryMiB
		if updates.ScriptMemoryMiB != nil {
			memoryMiB, err = normalizeScriptMemoryMiB(*updates.ScriptMemoryMiB)
			if err != nil {
				return err
			}
		}

		if _, err := tx.ExecContext(ctx, `
			UPDATE providers
			SET name = ?, description = ?, website = ?, models_api_url = ?,
			    subscription_types = ?, usage_adapter = ?, balance_adapter = ?,
			    models_adapter = ?, script = ?, config = ?,
			    script_timeout_seconds = ?, script_memory_mib = ?,
			    enabled = ?, updated_at = ?
			WHERE id = ?`,
			name, description, website, modelsAPIURL,
			encodeSubscriptionTypes(subscriptionTypes),
			adapterFromCapability(capabilities.Usage),
			adapterFromCapability(capabilities.Balance),
			adapterFromCapability(capabilities.Models),
			script, encodeProviderConfig(config), timeoutSeconds, memoryMiB,
			boolInt(enabled), s.nowISO(), id); err != nil {
			return fmt.Errorf("update provider: %w", err)
		}
		if updates.CredentialFields != nil {
			if _, err := tx.ExecContext(ctx,
				"DELETE FROM provider_credential_fields WHERE provider_id = ?", id); err != nil {
				return fmt.Errorf("clear provider credential fields: %w", err)
			}
			for position, field := range fields {
				if err := insertCredentialField(ctx, tx, id, field, position); err != nil {
					return err
				}
			}
		}
		return nil
	})
	if err != nil {
		return providers.Provider{}, err
	}
	provider, ok := s.ProviderByID(id)
	if !ok {
		return providers.Provider{}, ErrProviderNotFound
	}
	return provider, nil
}

func providerSubscriptionTypeConflicts(ctx context.Context, tx *sql.Tx, providerID string, allowed []string) ([]ProviderReference, error) {
	allowedSet := make(map[string]bool, len(allowed))
	for _, subscriptionType := range allowed {
		allowedSet[subscriptionType] = true
	}
	rows, err := tx.QueryContext(ctx,
		"SELECT id, name, subscription_type FROM subscriptions WHERE provider = ? ORDER BY rowid",
		providerID)
	if err != nil {
		return nil, fmt.Errorf("load provider subscriptions: %w", err)
	}
	defer rows.Close()
	conflicts := make([]ProviderReference, 0)
	for rows.Next() {
		var ref ProviderReference
		var subscriptionType string
		if err := rows.Scan(&ref.ID, &ref.Name, &subscriptionType); err != nil {
			return nil, fmt.Errorf("scan provider subscription: %w", err)
		}
		if !allowedSet[subscriptionType] {
			conflicts = append(conflicts, ref)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("iterate provider subscriptions: %w", err)
	}
	return conflicts, nil
}

func insertCredentialField(ctx context.Context, tx *sql.Tx, providerID string, field providers.CredentialField, position int) error {
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO provider_credential_fields(
			provider_id, key, label, type, required, sort_order
		) VALUES(?, ?, ?, ?, ?, ?)`,
		providerID, field.Key, field.Label, field.Type, boolInt(field.Required), position,
	); err != nil {
		return fmt.Errorf("insert credential field %q/%q: %w", providerID, field.Key, err)
	}
	return nil
}

func insertProviderPlan(ctx context.Context, tx *sql.Tx, providerID string, plan providers.PlanDefinition, position int) error {
	var usageSupported, balanceSupported, modelsSupported any
	var usageAdapter, balanceAdapter, modelsAdapter string
	if plan.Capabilities != nil {
		usageSupported, usageAdapter = planCapabilityArgs(plan.Capabilities.Usage)
		balanceSupported, balanceAdapter = planCapabilityArgs(plan.Capabilities.Balance)
		modelsSupported, modelsAdapter = planCapabilityArgs(plan.Capabilities.Models)
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO provider_plans(
			provider_id, id, name, usage_api_url, models_api_url,
			models_require_credentials,
			usage_supported, usage_adapter,
			balance_supported, balance_adapter,
			models_supported, models_adapter,
			sort_order
		) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		providerID, plan.ID, plan.Name, plan.UsageAPIURL, plan.ModelsAPIURL,
		boolPtrValue(plan.ModelsRequireCredentials),
		usageSupported, usageAdapter,
		balanceSupported, balanceAdapter,
		modelsSupported, modelsAdapter,
		position,
	); err != nil {
		return fmt.Errorf("insert plan %q/%q: %w", providerID, plan.ID, err)
	}
	return nil
}

// DeleteProvider removes an unreferenced provider. Custom providers are hard
// deleted so their id can be reused; built-in providers leave a tombstone so
// startup seeding never resurrects them (they come back only via
// RestoreProvider). A provider referenced by subscriptions or tools is refused
// with a *ProviderInUseError listing those references.
func (s *Store) DeleteProvider(id string) error {
	ctx := context.Background()
	return s.withTx(ctx, func(tx *sql.Tx) error {
		var isBuiltin int
		var deletedAt string
		err := tx.QueryRowContext(ctx,
			"SELECT is_builtin, deleted_at FROM providers WHERE id = ?", id).Scan(&isBuiltin, &deletedAt)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrProviderNotFound
		}
		if err != nil {
			return fmt.Errorf("load provider: %w", err)
		}
		if deletedAt != "" {
			return ErrProviderNotFound
		}

		subscriptions, err := loadProviderReferences(ctx, tx,
			"SELECT id, name FROM subscriptions WHERE provider = ? ORDER BY rowid", id)
		if err != nil {
			return fmt.Errorf("load subscription references: %w", err)
		}
		tools, err := loadProviderReferences(ctx, tx,
			"SELECT id, name FROM tools WHERE provider = ? ORDER BY rowid", id)
		if err != nil {
			return fmt.Errorf("load tool references: %w", err)
		}
		if len(subscriptions) > 0 || len(tools) > 0 {
			return &ProviderInUseError{Subscriptions: subscriptions, Tools: tools}
		}

		if isBuiltin != 0 {
			now := s.nowISO()
			_, err = tx.ExecContext(ctx, `
				UPDATE providers SET deleted_at = ?, updated_at = ? WHERE id = ?`,
				now, now, id)
		} else {
			_, err = tx.ExecContext(ctx, "DELETE FROM providers WHERE id = ?", id)
		}
		if err != nil {
			return fmt.Errorf("delete provider: %w", err)
		}
		return nil
	})
}

func loadProviderReferences(ctx context.Context, tx *sql.Tx, query, id string) ([]ProviderReference, error) {
	rows, err := tx.QueryContext(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := make([]ProviderReference, 0)
	for rows.Next() {
		var ref ProviderReference
		if err := rows.Scan(&ref.ID, &ref.Name); err != nil {
			return nil, err
		}
		refs = append(refs, ref)
	}
	return refs, rows.Err()
}

// RestoreProvider resets a built-in provider (active, disabled or deleted) to
// its initial seed definition: display fields, subscription type declaration,
// plans with their capability overrides and credential fields, cleared
// tombstone and enabled state. Custom providers have no initial data and are
// refused.
func (s *Store) RestoreProvider(id string) (providers.Provider, error) {
	ctx := context.Background()
	var isBuiltin int
	err := s.db.QueryRowContext(ctx,
		"SELECT is_builtin FROM providers WHERE id = ?", id).Scan(&isBuiltin)
	if errors.Is(err, sql.ErrNoRows) {
		return providers.Provider{}, ErrProviderNotFound
	}
	if err != nil {
		return providers.Provider{}, fmt.Errorf("load provider: %w", err)
	}
	if isBuiltin == 0 {
		return providers.Provider{}, ErrProviderNotBuiltin
	}

	definitions, err := builtinProviders()
	if err != nil {
		return providers.Provider{}, err
	}
	var seed *providers.Provider
	for i := range definitions {
		if definitions[i].ID == id {
			seed = &definitions[i]
			break
		}
	}
	if seed == nil {
		return providers.Provider{}, fmt.Errorf("built-in provider %q has no seed definition", id)
	}

	now := s.nowISO()
	err = s.withTx(ctx, func(tx *sql.Tx) error {
		subscriptionTypes := seed.SubscriptionTypes
		if len(subscriptionTypes) == 0 {
			subscriptionTypes = providers.DefaultSubscriptionTypes()
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE providers SET
				name = ?, description = ?, website = ?,
				balance_api_url = ?, usage_api_url = ?, models_api_url = ?,
				models_require_credentials = ?,
				subscription_types = ?, usage_adapter = ?, balance_adapter = ?,
				models_adapter = ?, script = '', config = '{}',
				script_timeout_seconds = 0, script_memory_mib = 0,
				enabled = 1, deleted_at = '',
				updated_at = ?
			WHERE id = ?`,
			seed.Name, seed.Description, seed.Website,
			seed.BalanceAPIURL, seed.UsageAPIURL, seed.ModelsAPIURL,
			boolPtrValue(seed.ModelsRequireCredentials),
			encodeSubscriptionTypes(subscriptionTypes),
			adapterFromCapability(seed.Capabilities.Usage),
			adapterFromCapability(seed.Capabilities.Balance),
			adapterFromCapability(seed.Capabilities.Models),
			now, id,
		); err != nil {
			return fmt.Errorf("restore provider %q: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM provider_plans WHERE provider_id = ?", id); err != nil {
			return fmt.Errorf("clear provider plans %q: %w", id, err)
		}
		for position, plan := range seed.Plans {
			if err := insertProviderPlan(ctx, tx, id, plan, position); err != nil {
				return err
			}
		}
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM provider_credential_fields WHERE provider_id = ?", id); err != nil {
			return fmt.Errorf("clear provider credential fields %q: %w", id, err)
		}
		for position, field := range seed.CredentialFields {
			if err := insertCredentialField(ctx, tx, id, field, position); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return providers.Provider{}, err
	}
	provider, ok := s.ProviderByID(id)
	if !ok {
		return providers.Provider{}, ErrProviderNotFound
	}
	return provider, nil
}

func validateProviderWebsite(raw string) error {
	if raw == "" {
		return nil
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		return ErrProviderWebsiteInvalid
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return ErrProviderWebsiteInvalid
	}
	return nil
}

// seedBuiltinProviders writes the built-in initialization definitions into a
// fresh database and fills in ids that are missing from an upgraded database.
// Existing rows (including user-edited and tombstoned built-ins) keep their
// display/enabled/subscription-type edits; built-in declaration columns
// (adapters, plan capability overrides, credential required flags) are synced
// from the built-in definitions because they are read-only.
func (s *Store) seedBuiltinProviders(ctx context.Context) error {
	definitions, err := builtinProviders()
	if err != nil {
		return err
	}
	return s.seedProviders(ctx, definitions)
}

func builtinProviders() ([]providers.Provider, error) {
	var definitions []providers.Provider
	if err := json.Unmarshal(seeddata.JSON(), &definitions); err != nil {
		return nil, fmt.Errorf("parse built-in provider seed data: %w", err)
	}
	return definitions, nil
}

// seedProviders inserts every definition whose id is not already present. A
// provider's plans and credential fields are written only with its new row;
// existing built-in rows receive only the read-only declaration columns added
// in #53 so upgrades preserve query behaviour.
func (s *Store) seedProviders(ctx context.Context, definitions []providers.Provider) error {
	now := s.nowISO()
	return s.withTx(ctx, func(tx *sql.Tx) error {
		for position, provider := range definitions {
			subscriptionTypes := provider.SubscriptionTypes
			if len(subscriptionTypes) == 0 {
				subscriptionTypes = providers.DefaultSubscriptionTypes()
			}
			result, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO providers(
					id, name, description, website, balance_api_url, usage_api_url,
					models_api_url, models_require_credentials,
					subscription_types, usage_adapter, balance_adapter, models_adapter,
					enabled, is_builtin, sort_order, deleted_at, created_at, updated_at
				) VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1, 1, ?, '', ?, ?)`,
				provider.ID,
				provider.Name,
				provider.Description,
				provider.Website,
				provider.BalanceAPIURL,
				provider.UsageAPIURL,
				provider.ModelsAPIURL,
				boolPtrValue(provider.ModelsRequireCredentials),
				encodeSubscriptionTypes(subscriptionTypes),
				adapterFromCapability(provider.Capabilities.Usage),
				adapterFromCapability(provider.Capabilities.Balance),
				adapterFromCapability(provider.Capabilities.Models),
				position,
				now,
				now,
			)
			if err != nil {
				return fmt.Errorf("seed provider %q: %w", provider.ID, err)
			}
			affected, err := result.RowsAffected()
			if err != nil {
				return fmt.Errorf("seed provider %q rows: %w", provider.ID, err)
			}
			if affected == 0 {
				if err := syncBuiltinDeclarations(ctx, tx, provider); err != nil {
					return err
				}
				continue
			}
			for planPosition, plan := range provider.Plans {
				if err := insertProviderPlan(ctx, tx, provider.ID, plan, planPosition); err != nil {
					return err
				}
			}
			for fieldPosition, field := range provider.CredentialFields {
				if err := insertCredentialField(ctx, tx, provider.ID, field, fieldPosition); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// syncBuiltinDeclarations refreshes the read-only declaration columns of an
// existing built-in provider row (and its plans/credential fields) without
// touching user-editable fields.
func syncBuiltinDeclarations(ctx context.Context, tx *sql.Tx, provider providers.Provider) error {
	if _, err := tx.ExecContext(ctx, `
		UPDATE providers SET
			usage_adapter = ?, balance_adapter = ?, models_adapter = ?
		WHERE id = ? AND is_builtin = 1`,
		adapterFromCapability(provider.Capabilities.Usage),
		adapterFromCapability(provider.Capabilities.Balance),
		adapterFromCapability(provider.Capabilities.Models),
		provider.ID,
	); err != nil {
		return fmt.Errorf("sync provider declarations %q: %w", provider.ID, err)
	}
	for _, plan := range provider.Plans {
		var usageSupported, balanceSupported, modelsSupported any
		var usageAdapter, balanceAdapter, modelsAdapter string
		if plan.Capabilities != nil {
			usageSupported, usageAdapter = planCapabilityArgs(plan.Capabilities.Usage)
			balanceSupported, balanceAdapter = planCapabilityArgs(plan.Capabilities.Balance)
			modelsSupported, modelsAdapter = planCapabilityArgs(plan.Capabilities.Models)
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE provider_plans SET
				usage_supported = ?, usage_adapter = ?,
				balance_supported = ?, balance_adapter = ?,
				models_supported = ?, models_adapter = ?
			WHERE provider_id = ? AND id = ?`,
			usageSupported, usageAdapter,
			balanceSupported, balanceAdapter,
			modelsSupported, modelsAdapter,
			provider.ID, plan.ID,
		); err != nil {
			return fmt.Errorf("sync plan declarations %q/%q: %w", provider.ID, plan.ID, err)
		}
	}
	for _, field := range provider.CredentialFields {
		if _, err := tx.ExecContext(ctx, `
			UPDATE provider_credential_fields SET required = ?
			WHERE provider_id = ? AND key = ?`,
			boolInt(field.Required), provider.ID, field.Key,
		); err != nil {
			return fmt.Errorf("sync credential field %q/%q: %w", provider.ID, field.Key, err)
		}
	}
	return nil
}

func nullBoolPtr(value sql.NullInt64) *bool {
	if !value.Valid {
		return nil
	}
	result := value.Int64 != 0
	return &result
}

func boolPtrValue(value *bool) any {
	if value == nil {
		return nil
	}
	if *value {
		return 1
	}
	return 0
}
