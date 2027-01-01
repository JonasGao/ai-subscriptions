-- Schema 0006: configurable providers (ADR-0020).
--
-- Built-in providers are initialization data written by the store on startup;
-- the rows in these tables are the single source of truth for plan resolution,
-- query routing, test connection, calibration and /api/providers.
--
-- is_builtin marks the seeded definitions so later tickets can restore them to
-- their initial state. deleted_at is the deletion tombstone: a deleted built-in
-- keeps its row so seeding never resurrects it on restart or upgrade.
-- models_require_credentials is tri-state: NULL inherits the provider default,
-- 0 opts out (public endpoint), 1 requires credentials.

CREATE TABLE providers (
    id                         TEXT PRIMARY KEY,
    name                       TEXT    NOT NULL,
    description                TEXT    NOT NULL DEFAULT '',
    website                    TEXT    NOT NULL DEFAULT '',
    balance_api_url            TEXT    NOT NULL DEFAULT '',
    usage_api_url              TEXT    NOT NULL DEFAULT '',
    models_api_url             TEXT    NOT NULL DEFAULT '',
    models_require_credentials INTEGER,
    is_builtin                 INTEGER NOT NULL DEFAULT 0,
    sort_order                 INTEGER NOT NULL DEFAULT 0,
    deleted_at                 TEXT    NOT NULL DEFAULT '',
    created_at                 TEXT    NOT NULL DEFAULT '',
    updated_at                 TEXT    NOT NULL DEFAULT ''
);

CREATE TABLE provider_plans (
    provider_id                TEXT    NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    id                         TEXT    NOT NULL,
    name                       TEXT    NOT NULL,
    usage_api_url              TEXT    NOT NULL DEFAULT '',
    models_api_url             TEXT    NOT NULL DEFAULT '',
    models_require_credentials INTEGER,
    sort_order                 INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (provider_id, id)
);

CREATE TABLE provider_credential_fields (
    provider_id TEXT    NOT NULL REFERENCES providers (id) ON DELETE CASCADE,
    key         TEXT    NOT NULL,
    label       TEXT    NOT NULL,
    type        TEXT    NOT NULL,
    sort_order  INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (provider_id, key)
);
