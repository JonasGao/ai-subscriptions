-- Schema 0008: provider declarations (#53, ADR-0020).
--
-- Providers declare supported subscription types (JSON array) and the adapter
-- bound to each query capability (empty adapter = unsupported). Plans may
-- override a capability declaration (supported NULL = inherit the provider
-- declaration; usage/balance/models overrides are read-only for built-ins).
-- Credential fields gain a required flag.

ALTER TABLE providers ADD COLUMN subscription_types TEXT NOT NULL DEFAULT '["recurring","one-time"]';
ALTER TABLE providers ADD COLUMN usage_adapter TEXT NOT NULL DEFAULT '';
ALTER TABLE providers ADD COLUMN balance_adapter TEXT NOT NULL DEFAULT '';
ALTER TABLE providers ADD COLUMN models_adapter TEXT NOT NULL DEFAULT '';

ALTER TABLE provider_credential_fields ADD COLUMN required INTEGER NOT NULL DEFAULT 0;

ALTER TABLE provider_plans ADD COLUMN usage_supported INTEGER;
ALTER TABLE provider_plans ADD COLUMN usage_adapter TEXT NOT NULL DEFAULT '';
ALTER TABLE provider_plans ADD COLUMN balance_supported INTEGER;
ALTER TABLE provider_plans ADD COLUMN balance_adapter TEXT NOT NULL DEFAULT '';
ALTER TABLE provider_plans ADD COLUMN models_supported INTEGER;
ALTER TABLE provider_plans ADD COLUMN models_adapter TEXT NOT NULL DEFAULT '';
