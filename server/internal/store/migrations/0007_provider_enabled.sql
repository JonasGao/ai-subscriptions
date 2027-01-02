-- Schema 0007: provider enable/disable (#52, ADR-0020).
--
-- Disabled providers stay in the catalogue so existing subscriptions and tools
-- keep resolving their name, plan and queries; forms hide them when creating
-- new records. Built-in providers seeded before this migration start enabled.

ALTER TABLE providers ADD COLUMN enabled INTEGER NOT NULL DEFAULT 1;
