-- Schema 0009: provider script adapter fields (#54, ADR-0020).
--
-- script holds the JS function source; config is a JSON object of user-defined
-- string key/value pairs passed to the script as provider.config. Timeout and
-- memory overrides default to 0 (use the host defaults).

ALTER TABLE providers ADD COLUMN script TEXT NOT NULL DEFAULT '';
ALTER TABLE providers ADD COLUMN config TEXT NOT NULL DEFAULT '{}';
ALTER TABLE providers ADD COLUMN script_timeout_seconds INTEGER NOT NULL DEFAULT 0;
ALTER TABLE providers ADD COLUMN script_memory_mib INTEGER NOT NULL DEFAULT 0;
