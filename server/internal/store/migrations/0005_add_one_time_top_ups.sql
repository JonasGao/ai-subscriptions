CREATE TABLE top_up_entries (
    id              TEXT PRIMARY KEY,
    subscription_id TEXT    NOT NULL REFERENCES subscriptions (id) ON DELETE CASCADE,
    amount          REAL    NOT NULL CHECK (amount >= 0),
    occurred_at     TEXT    NOT NULL
);

CREATE INDEX top_up_entries_subscription_time_idx
    ON top_up_entries (subscription_id, occurred_at);

INSERT INTO top_up_entries(id, subscription_id, amount, occurred_at)
SELECT lower(hex(randomblob(16))), id, price, COALESCE(NULLIF(created_at, ''), updated_at, '')
FROM subscriptions
WHERE subscription_type = 'one-time';
