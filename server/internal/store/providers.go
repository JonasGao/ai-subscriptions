package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"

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

// Providers returns the active (non-deleted) provider catalogue in seed/display
// order, with plans and credential fields attached. Store seeding writes the
// built-in definitions; later tickets add custom providers.
func (s *Store) Providers() ([]providers.Provider, error) {
	ctx := context.Background()
	rows, err := s.db.QueryContext(ctx, `
		SELECT id, name, description, website, balance_api_url, usage_api_url,
		       models_api_url, models_require_credentials
		FROM providers
		WHERE deleted_at = ''
		ORDER BY sort_order, rowid`)
	if err != nil {
		return nil, fmt.Errorf("list providers: %w", err)
	}
	list := make([]providers.Provider, 0)
	for rows.Next() {
		var provider providers.Provider
		var modelsRequireCredentials sql.NullInt64
		if err := rows.Scan(
			&provider.ID,
			&provider.Name,
			&provider.Description,
			&provider.Website,
			&provider.BalanceAPIURL,
			&provider.UsageAPIURL,
			&provider.ModelsAPIURL,
			&modelsRequireCredentials,
		); err != nil {
			rows.Close()
			return nil, fmt.Errorf("scan provider: %w", err)
		}
		provider.ModelsRequireCredentials = nullBoolPtr(modelsRequireCredentials)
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

	planRows, err := s.db.QueryContext(ctx, `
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

	fieldRows, err := s.db.QueryContext(ctx, `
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

// ProviderByID returns one active provider with its plans and credential
// fields. Unknown and tombstoned ids report ok=false; read errors degrade the
// same way so query guards keep their "not supported" behaviour.
func (s *Store) ProviderByID(id string) (providers.Provider, bool) {
	ctx := context.Background()
	var provider providers.Provider
	var modelsRequireCredentials sql.NullInt64
	err := s.db.QueryRowContext(ctx, `
		SELECT id, name, description, website, balance_api_url, usage_api_url,
		       models_api_url, models_require_credentials
		FROM providers
		WHERE id = ? AND deleted_at = ''`, id).Scan(
		&provider.ID,
		&provider.Name,
		&provider.Description,
		&provider.Website,
		&provider.BalanceAPIURL,
		&provider.UsageAPIURL,
		&provider.ModelsAPIURL,
		&modelsRequireCredentials,
	)
	if err != nil {
		return providers.Provider{}, false
	}
	provider.ModelsRequireCredentials = nullBoolPtr(modelsRequireCredentials)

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
					models_api_url, models_require_credentials, is_builtin,
					sort_order, deleted_at, created_at, updated_at
				) VALUES(?, ?, ?, ?, ?, ?, ?, ?, 1, ?, '', ?, ?)`,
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
