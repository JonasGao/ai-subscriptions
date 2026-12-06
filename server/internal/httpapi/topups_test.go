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
