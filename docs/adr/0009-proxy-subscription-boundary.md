# Proxy Subscriptions Have an Independent Boundary

Proxy Subscriptions are stored and managed as a separate entity from AI Subscriptions, including a separate JSON data file, API surface, status vocabulary, and tag vocabulary. This preserves the existing AI Subscription invariants (providers, quota schedules, usage queries, and stable AI tags) while allowing proxy access to use its own manually maintained lifecycle and expiration-date model.

The proxy record persists only its expiration date; the optional start-date plus duration input is a form-level calculation that writes the inclusive expiration date (`start + days - 1`).

## Revision · Automatic expiration

The application uses the Beijing calendar date. At midnight following the expiration date, an In Use subscription with a date becomes Expired. Editing the expiration date on an Expired subscription leaves it Expired unless the user also selects a different status. Expiration notices continue to show the time remaining for In Use subscriptions.

The API applies the date boundary when reading and saving subscriptions. The service persists overdue transitions at startup and on the existing five-minute tick. This keeps reads current at midnight and records the transition even when nobody opens the ledger. An open ledger refreshes at the date boundary.
