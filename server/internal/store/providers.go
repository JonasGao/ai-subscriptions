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
	ErrProviderIDRequired     = errors.New("Provider id is required")
	ErrProviderIDInvalid      = errors.New("Provider id must be 1-64 characters of letters, digits, '-' or '_'")
	ErrProviderNameRequired   = errors.New("Provider name is required")
	ErrProviderWebsiteInvalid = errors.New("Provider website must be a valid HTTP or HTTPS URL")
	ErrProviderExists         = errors.New("Provider id already exists")
	ErrProviderNotFound       = errors.New("Provider not found")
	ErrProviderNotBuiltin     = errors.New("Only built-in providers can be restored")
)

// providerIDPattern keeps ids safe as DATA_DIR/providers/<id>/ directory names
// (#55) while allowing existing camelCase built-in ids such as byteDance.
var providerIDPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]{0,63}$`)

// ProviderInput is the writable part of a provider on create. Only display
// fields are accepted for custom providers in #52; declarations arrive later.
type ProviderInput struct {
	ID          string
	Name        string
	Description string
	Website     string
}

// ProviderUpdates is a partial update: nil fields are left unchanged. Enabled
// toggles participation in new subscription/tool provider options.
type ProviderUpdates struct {
	Name        *string
	Description *string
	Website     *string
	Enabled     *bool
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

const providerSelectColumns = `id, name, description, website, balance_api_url, usage_api_url,
	models_api_url, models_require_credentials, enabled, is_builtin, deleted_at`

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
		       models_require_credentials
		FROM provider_plans
		ORDER BY provider_id, sort_order, rowid`)
	if err != nil {
		return nil, fmt.Errorf("list provider plans: %w", err)
	}
	for planRows.Next() {
		var providerID string
		var plan providers.PlanDefinition
		var modelsRequireCredentials sql.NullInt64
		if err := planRows.Scan(
			&providerID,
			&plan.ID,
			&plan.Name,
			&plan.UsageAPIURL,
			&plan.ModelsAPIURL,
			&modelsRequireCredentials,
		); err != nil {
			planRows.Close()
			return nil, fmt.Errorf("scan provider plan: %w", err)
		}
		plan.ModelsRequireCredentials = nullBoolPtr(modelsRequireCredentials)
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
		SELECT provider_id, key, label, type
		FROM provider_credential_fields
		ORDER BY provider_id, sort_order, rowid`)
	if err != nil {
		return nil, fmt.Errorf("list provider credential fields: %w", err)
	}
	for fieldRows.Next() {
		var providerID string
		var field providers.CredentialField
		if err := fieldRows.Scan(&providerID, &field.Key, &field.Label, &field.Type); err != nil {
			fieldRows.Close()
			return nil, fmt.Errorf("scan provider credential field: %w", err)
		}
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

func scanProviderRow(rows *sql.Rows) (providers.Provider, error) {
	var provider providers.Provider
	var modelsRequireCredentials sql.NullInt64
	var enabled, isBuiltin int
	var deletedAt string
	if err := rows.Scan(
		&provider.ID,
		&provider.Name,
		&provider.Description,
		&provider.Website,
		&provider.BalanceAPIURL,
		&provider.UsageAPIURL,
		&provider.ModelsAPIURL,
		&modelsRequireCredentials,
		&enabled,
		&isBuiltin,
		&deletedAt,
	); err != nil {
		return providers.Provider{}, err
	}
	provider.ModelsRequireCredentials = nullBoolPtr(modelsRequireCredentials)
	provider.Enabled = boolPointer(enabled != 0)
	provider.IsBuiltin = boolPointer(isBuiltin != 0)
	provider.Deleted = deletedAt != ""
	return provider, nil
}

func boolPointer(value bool) *bool { return &value }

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
		SELECT id, name, usage_api_url, models_api_url, models_require_credentials
		FROM provider_plans
		WHERE provider_id = ?
		ORDER BY sort_order, rowid`, id)
	if err != nil {
		return providers.Provider{}, false
	}
	for planRows.Next() {
		var plan providers.PlanDefinition
		var planModelsRequireCredentials sql.NullInt64
		if err := planRows.Scan(
			&plan.ID,
			&plan.Name,
			&plan.UsageAPIURL,
			&plan.ModelsAPIURL,
			&planModelsRequireCredentials,
		); err != nil {
			planRows.Close()
			return providers.Provider{}, false
		}
		plan.ModelsRequireCredentials = nullBoolPtr(planModelsRequireCredentials)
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
		SELECT key, label, type
		FROM provider_credential_fields
		WHERE provider_id = ?
		ORDER BY sort_order, rowid`, id)
	if err != nil {
		return providers.Provider{}, false
	}
	for fieldRows.Next() {
		var field providers.CredentialField
		if err := fieldRows.Scan(&field.Key, &field.Label, &field.Type); err != nil {
			fieldRows.Close()
			return providers.Provider{}, false
		}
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

	now := s.nowISO()
	ctx := context.Background()
	err := s.withTx(ctx, func(tx *sql.Tx) error {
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
				models_api_url, models_require_credentials, enabled, is_builtin,
				sort_order, deleted_at, created_at, updated_at
			) VALUES(?, ?, ?, ?, '', '', '', NULL, 1, 0, ?, '', ?, ?)`,
			input.ID, name, description, website, sortOrder, now, now,
		); err != nil {
			return fmt.Errorf("insert provider: %w", err)
		}
		return nil
	})
	if err != nil {
		return providers.Provider{}, err
	}
	return providers.Provider{
		ID:          input.ID,
		Name:        name,
		Description: description,
		Website:     website,
		Enabled:     boolPointer(true),
		IsBuiltin:   boolPointer(false),
	}, nil
}

// UpdateProvider edits a provider's display fields and enabled flag. The id is
// part of the path, never a mutable field.
func (s *Store) UpdateProvider(id string, updates ProviderUpdates) (providers.Provider, error) {
	ctx := context.Background()
	err := s.withTx(ctx, func(tx *sql.Tx) error {
		var name, description, website, deletedAt string
		var enabled int
		err := tx.QueryRowContext(ctx, `
			SELECT name, description, website, enabled, deleted_at
			FROM providers WHERE id = ?`, id).Scan(
			&name, &description, &website, &enabled, &deletedAt,
		)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrProviderNotFound
		}
		if err != nil {
			return fmt.Errorf("load provider: %w", err)
		}
		if deletedAt != "" {
			return ErrProviderNotFound
		}
		if updates.Name != nil {
			trimmed := strings.TrimSpace(*updates.Name)
			if trimmed == "" {
				return ErrProviderNameRequired
			}
			name = trimmed
		}
		if updates.Description != nil {
			description = strings.TrimSpace(*updates.Description)
		}
		if updates.Website != nil {
			trimmed := strings.TrimSpace(*updates.Website)
			if err := validateProviderWebsite(trimmed); err != nil {
				return err
			}
			website = trimmed
		}
		if updates.Enabled != nil {
			if *updates.Enabled {
				enabled = 1
			} else {
				enabled = 0
			}
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE providers
			SET name = ?, description = ?, website = ?, enabled = ?, updated_at = ?
			WHERE id = ?`,
			name, description, website, enabled, s.nowISO(), id); err != nil {
			return fmt.Errorf("update provider: %w", err)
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
// its initial seed definition: display fields, plans and credential fields,
// cleared tombstone and enabled state. Custom providers have no initial data
// and are refused.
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
		if _, err := tx.ExecContext(ctx, `
			UPDATE providers SET
				name = ?, description = ?, website = ?,
				balance_api_url = ?, usage_api_url = ?, models_api_url = ?,
				models_require_credentials = ?, enabled = 1, deleted_at = '',
				updated_at = ?
			WHERE id = ?`,
			seed.Name, seed.Description, seed.Website,
			seed.BalanceAPIURL, seed.UsageAPIURL, seed.ModelsAPIURL,
			boolPtrValue(seed.ModelsRequireCredentials), now, id,
		); err != nil {
			return fmt.Errorf("restore provider %q: %w", id, err)
		}
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM provider_plans WHERE provider_id = ?", id); err != nil {
			return fmt.Errorf("clear provider plans %q: %w", id, err)
		}
		for position, plan := range seed.Plans {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO provider_plans(
					provider_id, id, name, usage_api_url, models_api_url,
					models_require_credentials, sort_order
				) VALUES(?, ?, ?, ?, ?, ?, ?)`,
				id, plan.ID, plan.Name, plan.UsageAPIURL, plan.ModelsAPIURL,
				boolPtrValue(plan.ModelsRequireCredentials), position,
			); err != nil {
				return fmt.Errorf("restore plan %q/%q: %w", id, plan.ID, err)
			}
		}
		if _, err := tx.ExecContext(ctx,
			"DELETE FROM provider_credential_fields WHERE provider_id = ?", id); err != nil {
			return fmt.Errorf("clear provider credential fields %q: %w", id, err)
		}
		for position, field := range seed.CredentialFields {
			if _, err := tx.ExecContext(ctx, `
				INSERT INTO provider_credential_fields(
					provider_id, key, label, type, sort_order
				) VALUES(?, ?, ?, ?, ?)`,
				id, field.Key, field.Label, field.Type, position,
			); err != nil {
				return fmt.Errorf("restore credential field %q/%q: %w", id, field.Key, err)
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
// Existing rows (including user-edited and tombstoned built-ins) are never
// touched.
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
// provider's plans and credential fields are written only with its new row, so
// re-seeding never overwrites or extends a provider the user may have changed.
func (s *Store) seedProviders(ctx context.Context, definitions []providers.Provider) error {
	now := s.nowISO()
	return s.withTx(ctx, func(tx *sql.Tx) error {
		for position, provider := range definitions {
			result, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO providers(
					id, name, description, website, balance_api_url, usage_api_url,
					models_api_url, models_require_credentials, enabled, is_builtin,
					sort_order, deleted_at, created_at, updated_at
				) VALUES(?, ?, ?, ?, ?, ?, ?, ?, 1, 1, ?, '', ?, ?)`,
				provider.ID,
				provider.Name,
				provider.Description,
				provider.Website,
				provider.BalanceAPIURL,
				provider.UsageAPIURL,
				provider.ModelsAPIURL,
				boolPtrValue(provider.ModelsRequireCredentials),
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
				continue
			}
			for planPosition, plan := range provider.Plans {
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO provider_plans(
						provider_id, id, name, usage_api_url, models_api_url,
						models_require_credentials, sort_order
					) VALUES(?, ?, ?, ?, ?, ?, ?)`,
					provider.ID,
					plan.ID,
					plan.Name,
					plan.UsageAPIURL,
					plan.ModelsAPIURL,
					boolPtrValue(plan.ModelsRequireCredentials),
					planPosition,
				); err != nil {
					return fmt.Errorf("seed plan %q/%q: %w", provider.ID, plan.ID, err)
				}
			}
			for fieldPosition, field := range provider.CredentialFields {
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO provider_credential_fields(
						provider_id, key, label, type, sort_order
					) VALUES(?, ?, ?, ?, ?)`,
					provider.ID, field.Key, field.Label, field.Type, fieldPosition,
				); err != nil {
					return fmt.Errorf("seed credential field %q/%q: %w", provider.ID, field.Key, err)
				}
			}
		}
		return nil
	})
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
