package httpapi

import (
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"ai-subscriptions/internal/auth"
	"ai-subscriptions/internal/crypto"
	"ai-subscriptions/internal/store"
)

func TestCreateOneTimeSubscriptionPersistsInitialTopUp(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	created := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"Prepaid","category":"官方订阅","provider":"other","subscriptionType":"one-time","price":125,"balance":90}`, session)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d, want 201 (body=%q)", created.Code, created.Body.String())
	}
	sub := decodeSubscription(t, created.Body.Bytes())
	if sub["price"] != float64(125) {
		t.Fatalf("price = %v, want cumulative top-up amount 125", sub["price"])
	}
	entries := sub["topUps"].([]any)
	if len(entries) != 1 {
		t.Fatalf("topUps length = %d, want one initial entry", len(entries))
	}
	entry := entries[0].(map[string]any)
	if entry["amount"] != float64(125) {
		t.Fatalf("initial top-up amount = %v, want 125", entry["amount"])
	}
	if entry["occurredAt"] != sub["createdAt"] {
		t.Fatalf("occurredAt = %v, want subscription creation time %v", entry["occurredAt"], sub["createdAt"])
	}

	recurring := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"Monthly","category":"官方订阅","provider":"other","subscriptionType":"recurring","billingCycle":"monthly","startDate":"2026-01-01","renewalDate":"2026-02-01","price":25}`, session)
	if recurring.Code != http.StatusCreated {
		t.Fatalf("create recurring status = %d (body=%q)", recurring.Code, recurring.Body.String())
	}
	if _, exists := decodeSubscription(t, recurring.Body.Bytes())["topUps"]; exists {
		t.Fatalf("recurring subscription unexpectedly has topUps: %s", recurring.Body.String())
	}

	dbPath := db.Path()
	if err := db.Close(); err != nil {
		t.Fatalf("close database: %v", err)
	}
	reopened, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen database: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	srv, session = routerForTopUpStore(t, reopened)
	read := request(t, srv, http.MethodGet, "/api/subscriptions/"+sub["id"].(string), "", session)
	if read.Code != http.StatusOK {
		t.Fatalf("read after restart status = %d (body=%q)", read.Code, read.Body.String())
	}
	persisted := decodeSubscription(t, read.Body.Bytes())
	if persisted["price"] != float64(125) || len(persisted["topUps"].([]any)) != 1 {
		t.Fatalf("persisted subscription = %#v, want one 125 entry", persisted)
	}
}

func TestOneTimeTopUpCRUDUpdatesCumulativeAmountAndKnownBalance(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	created := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"Prepaid","category":"官方订阅","provider":"other","subscriptionType":"one-time","price":100,"balance":40}`, session)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d (body=%q)", created.Code, created.Body.String())
	}
	sub := decodeSubscription(t, created.Body.Bytes())
	id := sub["id"].(string)
	initial := sub["topUps"].([]any)[0].(map[string]any)

	added := request(t, srv, http.MethodPost, "/api/subscriptions/"+id+"/top-ups",
		`{"amount":25,"occurredAt":"2026-02-03T04:05:00.000Z"}`, session)
	if added.Code != http.StatusCreated {
		t.Fatalf("append status = %d (body=%q)", added.Code, added.Body.String())
	}
	updated := decodeSubscription(t, added.Body.Bytes())
	initialID := initial["id"].(string)
	entriesAfterAppend := updated["topUps"].([]any)
	entryID := ""
	for _, raw := range entriesAfterAppend {
		candidate := raw.(map[string]any)
		if candidate["id"] != initialID {
			entryID = candidate["id"].(string)
		}
	}
	if updated["price"] != float64(125) || updated["balance"] != float64(65) {
		t.Fatalf("after append = %#v, want price 125 and balance 65", updated)
	}
	if got := persistedSubscriptionPrice(t, db, id); got != 125 {
		t.Fatalf("persisted price after append = %v, want 125", got)
	}

	edited := request(t, srv, http.MethodPut, "/api/subscriptions/"+id+"/top-ups/"+entryID,
		`{"amount":50,"occurredAt":"2025-12-03T04:05:00.000Z"}`, session)
	if edited.Code != http.StatusOK {
		t.Fatalf("edit status = %d (body=%q)", edited.Code, edited.Body.String())
	}
	updated = decodeSubscription(t, edited.Body.Bytes())
	entries := updated["topUps"].([]any)
	if updated["price"] != float64(150) || updated["balance"] != float64(65) {
		t.Fatalf("after edit = %#v, want price 150 and unchanged balance 65", updated)
	}
	if got := persistedSubscriptionPrice(t, db, id); got != 150 {
		t.Fatalf("persisted price after edit = %v, want 150", got)
	}
	if entries[0].(map[string]any)["id"] != entryID || entries[1].(map[string]any)["id"] != initialID {
		t.Fatalf("edited entries are not ordered by occurredAt: %#v", entries)
	}

	deleted := request(t, srv, http.MethodDelete, "/api/subscriptions/"+id+"/top-ups/"+initialID, "", session)
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete status = %d (body=%q)", deleted.Code, deleted.Body.String())
	}
	updated = decodeSubscription(t, deleted.Body.Bytes())
	if updated["price"] != float64(50) || updated["balance"] != float64(65) || len(updated["topUps"].([]any)) != 1 || updated["topUps"].([]any)[0].(map[string]any)["id"] != entryID {
		t.Fatalf("after delete = %#v, want one edited entry and unchanged balance 65", updated)
	}
	if got := persistedSubscriptionPrice(t, db, id); got != 50 {
		t.Fatalf("persisted price after delete = %v, want 50", got)
	}

	deleted = request(t, srv, http.MethodDelete, "/api/subscriptions/"+id+"/top-ups/"+entryID, "", session)
	if deleted.Code != http.StatusOK {
		t.Fatalf("delete final top-up status = %d (body=%q)", deleted.Code, deleted.Body.String())
	}
	updated = decodeSubscription(t, deleted.Body.Bytes())
	entries, hasEntries := updated["topUps"].([]any)
	if updated["price"] != float64(0) || updated["balance"] != float64(65) || (hasEntries && len(entries) != 0) {
		t.Fatalf("after deleting final top-up = %#v, want zero price, no entries, and balance 65", updated)
	}
	if got := persistedSubscriptionPrice(t, db, id); got != 0 {
		t.Fatalf("persisted price after deleting final top-up = %v, want 0", got)
	}

	unknown := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"Unknown balance","category":"官方订阅","provider":"other","subscriptionType":"one-time","price":10}`, session)
	unknownID := decodeSubscription(t, unknown.Body.Bytes())["id"].(string)
	added = request(t, srv, http.MethodPost, "/api/subscriptions/"+unknownID+"/top-ups",
		`{"amount":7,"occurredAt":"2026-02-03T04:05:00.000Z"}`, session)
	updated = decodeSubscription(t, added.Body.Bytes())
	if updated["price"] != float64(17) || updated["balance"] != float64(7) {
		t.Fatalf("unknown balance append = %#v, want price 17 and initial balance 7", updated)
	}
}

func persistedSubscriptionPrice(t *testing.T, db *store.Store, subscriptionID string) float64 {
	t.Helper()
	var price float64
	if err := db.DB().QueryRow(
		"SELECT price FROM subscriptions WHERE id = ?",
		subscriptionID,
	).Scan(&price); err != nil {
		t.Fatalf("read persisted subscription price: %v", err)
	}
	return price
}

func TestTopUpFailuresLeaveSubscriptionUnchangedAndRecurringHasNoTopUps(t *testing.T) {
	srv, session, _ := newSubscriptionRouter(t)
	created := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"Prepaid","category":"官方订阅","provider":"other","subscriptionType":"one-time","price":100,"balance":40}`, session)
	sub := decodeSubscription(t, created.Body.Bytes())
	id := sub["id"].(string)
	entryID := sub["topUps"].([]any)[0].(map[string]any)["id"].(string)

	bad := request(t, srv, http.MethodPost, "/api/subscriptions/"+id+"/top-ups",
		`{"amount":-2,"occurredAt":"2026-02-03T04:05:00.000Z"}`, session)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid append status = %d, want 400", bad.Code)
	}
	bad = request(t, srv, http.MethodPut, "/api/subscriptions/"+id+"/top-ups/"+entryID,
		`{"amount":-1,"occurredAt":"2026-02-03T04:05:00.000Z"}`, session)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("invalid edit status = %d, want 400", bad.Code)
	}
	read := request(t, srv, http.MethodGet, "/api/subscriptions/"+id, "", session)
	unchanged := decodeSubscription(t, read.Body.Bytes())
	if unchanged["price"] != float64(100) || unchanged["balance"] != float64(40) || len(unchanged["topUps"].([]any)) != 1 {
		t.Fatalf("after failed writes = %#v, want original record and totals", unchanged)
	}

	recurring := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"Monthly","category":"官方订阅","provider":"other","subscriptionType":"recurring","billingCycle":"monthly","startDate":"2026-01-01","renewalDate":"2026-02-01","price":25}`, session)
	recurringID := decodeSubscription(t, recurring.Body.Bytes())["id"].(string)
	bad = request(t, srv, http.MethodPost, "/api/subscriptions/"+recurringID+"/top-ups",
		`{"amount":5,"occurredAt":"2026-02-03T04:05:00.000Z"}`, session)
	if bad.Code != http.StatusBadRequest {
		t.Fatalf("recurring top-up status = %d, want 400", bad.Code)
	}
}

func TestTopUpAggregateWriteFailuresRollBackLedgerChanges(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	created := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"Prepaid","category":"官方订阅","provider":"other","subscriptionType":"one-time","price":100,"balance":40}`, session)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d (body=%q)", created.Code, created.Body.String())
	}
	subscription := decodeSubscription(t, created.Body.Bytes())
	subscriptionID := subscription["id"].(string)
	entryID := subscription["topUps"].([]any)[0].(map[string]any)["id"].(string)

	if _, err := db.DB().Exec(`CREATE TRIGGER reject_subscription_price_update
		BEFORE UPDATE OF price ON subscriptions
		BEGIN
			SELECT RAISE(ABORT, 'price aggregate write rejected');
		END`); err != nil {
		t.Fatalf("create aggregate failure trigger: %v", err)
	}

	assertUnchanged := func() {
		t.Helper()
		read := request(t, srv, http.MethodGet, "/api/subscriptions/"+subscriptionID, "", session)
		if read.Code != http.StatusOK {
			t.Fatalf("read after failed write status = %d (body=%q)", read.Code, read.Body.String())
		}
		unchanged := decodeSubscription(t, read.Body.Bytes())
		entries := unchanged["topUps"].([]any)
		if unchanged["price"] != float64(100) || unchanged["balance"] != float64(40) || len(entries) != 1 || entries[0].(map[string]any)["amount"] != float64(100) {
			t.Fatalf("subscription after failed write = %#v, want original top-up and balance", unchanged)
		}
		if got := persistedSubscriptionPrice(t, db, subscriptionID); got != 100 {
			t.Fatalf("persisted price after failed write = %v, want 100", got)
		}
	}

	added := request(t, srv, http.MethodPost, "/api/subscriptions/"+subscriptionID+"/top-ups",
		`{"amount":25,"occurredAt":"2026-02-03T04:05:00.000Z"}`, session)
	if added.Code < http.StatusBadRequest {
		t.Fatalf("append with rejected aggregate status = %d, want an error", added.Code)
	}
	assertUnchanged()

	edited := request(t, srv, http.MethodPut, "/api/subscriptions/"+subscriptionID+"/top-ups/"+entryID,
		`{"amount":50,"occurredAt":"2026-02-03T04:05:00.000Z"}`, session)
	if edited.Code < http.StatusBadRequest {
		t.Fatalf("edit with rejected aggregate status = %d, want an error", edited.Code)
	}
	assertUnchanged()

	deleted := request(t, srv, http.MethodDelete, "/api/subscriptions/"+subscriptionID+"/top-ups/"+entryID, "", session)
	if deleted.Code < http.StatusBadRequest {
		t.Fatalf("delete with rejected aggregate status = %d, want an error", deleted.Code)
	}
	assertUnchanged()
}

func TestSQLiteMigrationBackfillsLegacyOneTimeTopUp(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "legacy.db")
	db, err := store.Open(dbPath, store.WithoutLegacyImport())
	if err != nil {
		t.Fatalf("open initial database: %v", err)
	}
	_, err = db.DB().Exec(`INSERT INTO subscriptions(
		id, name, category, provider, subscription_type, price, balance, balance_currency,
		created_at, updated_at
	) VALUES('legacy-sqlite', 'Old prepaid', '官方订阅', 'other', 'one-time', 320, 27, 'CNY',
		'2024-01-02T03:04:05.000Z', '2024-01-02T03:04:05.000Z')`)
	if err != nil {
		t.Fatalf("seed legacy subscription: %v", err)
	}
	if _, err := db.DB().Exec("DROP TABLE top_up_entries"); err != nil {
		t.Fatalf("remove new table: %v", err)
	}
	// Also remove everything added by later migrations so reopening really
	// replays migrations 5 and 6 from a version-4 schema.
	for _, table := range []string{"provider_credential_fields", "provider_plans", "providers"} {
		if _, err := db.DB().Exec("DROP TABLE " + table); err != nil {
			t.Fatalf("remove table %s: %v", table, err)
		}
	}
	if _, err := db.DB().Exec("PRAGMA user_version = 4"); err != nil {
		t.Fatalf("prepare old schema: %v", err)
	}
	if err := db.Close(); err != nil {
		t.Fatalf("close old database: %v", err)
	}

	upgraded, err := store.Open(dbPath, store.WithoutLegacyImport())
	if err != nil {
		t.Fatalf("upgrade database: %v", err)
	}
	t.Cleanup(func() { _ = upgraded.Close() })
	srv, session := routerForTopUpStore(t, upgraded)
	read := request(t, srv, http.MethodGet, "/api/subscriptions/legacy-sqlite", "", session)
	if read.Code != http.StatusOK {
		t.Fatalf("read upgraded subscription status = %d (body=%q)", read.Code, read.Body.String())
	}
	sub := decodeSubscription(t, read.Body.Bytes())
	entries := sub["topUps"].([]any)
	if len(entries) != 1 || sub["price"] != float64(320) || sub["balance"] != float64(27) {
		t.Fatalf("upgraded subscription = %#v, want historical 320 entry and preserved balance 27", sub)
	}
	if got := entries[0].(map[string]any)["occurredAt"]; got != "2024-01-02T03:04:05.000Z" {
		t.Fatalf("historical occurredAt = %v", got)
	}
}

func TestLegacyJSONImportCreatesHistoricalTopUpAndDoesNotRepeat(t *testing.T) {
	dir := t.TempDir()
	fixture := `{"subscriptions":[{"id":"legacy-json","name":"Imported prepaid","category":"官方订阅","provider":"other","subscriptionType":"one-time","price":240,"balance":35,"createdAt":"2023-06-07T08:09:10.000Z","updatedAt":"2023-06-07T08:09:10.000Z"}],"categories":["官方订阅"]}`
	if err := os.WriteFile(filepath.Join(dir, "subscriptions.json"), []byte(fixture), 0o600); err != nil {
		t.Fatalf("write legacy file: %v", err)
	}
	db, err := store.Open(filepath.Join(dir, "app.db"))
	if err != nil {
		t.Fatalf("open importing database: %v", err)
	}
	srv, session := routerForTopUpStore(t, db)
	read := request(t, srv, http.MethodGet, "/api/subscriptions/legacy-json", "", session)
	if read.Code != http.StatusOK {
		t.Fatalf("read imported subscription status = %d (body=%q)", read.Code, read.Body.String())
	}
	sub := decodeSubscription(t, read.Body.Bytes())
	if len(sub["topUps"].([]any)) != 1 || sub["price"] != float64(240) || sub["balance"] != float64(35) {
		t.Fatalf("imported subscription = %#v, want one 240 entry and balance 35", sub)
	}
	dbPath := db.Path()
	if err := db.Close(); err != nil {
		t.Fatalf("close imported database: %v", err)
	}
	reopened, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("reopen imported database: %v", err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	srv, session = routerForTopUpStore(t, reopened)
	read = request(t, srv, http.MethodGet, "/api/subscriptions/legacy-json", "", session)
	if read.Code != http.StatusOK {
		t.Fatalf("read reopened import status = %d", read.Code)
	}
	reopenedSub := decodeSubscription(t, read.Body.Bytes())
	if len(reopenedSub["topUps"].([]any)) != 1 {
		t.Fatalf("reopened import topUps = %#v, want one entry", reopenedSub["topUps"])
	}
}

func routerForTopUpStore(t *testing.T, db *store.Store) (http.Handler, *http.Cookie) {
	t.Helper()
	svc := auth.New(db, "route-test-secret")
	login, err := svc.Authenticate(auth.SeedUsername, auth.SeedPassword, "203.0.113.30")
	if err != nil {
		t.Fatalf("authenticate test user: %v", err)
	}
	return New(Options{
		Auth:         svc,
		Data:         db,
		ProviderRefs: db,
		Tools:        db,
		Cipher:       crypto.New("route-test-secret"),
	}), &http.Cookie{Name: authCookieName, Value: login.Token}
}
