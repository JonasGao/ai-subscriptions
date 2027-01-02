package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"ai-subscriptions/internal/store"
)

func mustExec(t *testing.T, db *store.Store, query string, args ...any) {
	t.Helper()
	if _, err := db.DB().Exec(query, args...); err != nil {
		t.Fatalf("exec %q: %v", query, err)
	}
}

// TestProvidersRouteReadsDatabase replaces the old static-registry expectation:
// /api/providers now serialises the SQLite provider catalogue, so edits,
// tombstones and new rows are reflected immediately.
func TestProvidersRouteReadsDatabase(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	mustExec(t, db, `UPDATE providers SET name = 'OpenAI 自建' WHERE id = 'openai'`)
	mustExec(t, db, `UPDATE providers SET deleted_at = '2026-01-01T00:00:00.000Z' WHERE id = 'google'`)
	mustExec(t, db, `INSERT INTO providers(id, name, description, website, sort_order) VALUES('custom-one', '自建中转', '', '', 25)`)
	mustExec(t, db, `INSERT INTO provider_plans(provider_id, id, name, sort_order) VALUES('custom-one', 'standard', 'Standard', 0)`)

	rec := getJSON(t, srv, "/api/providers", session)
	var body []struct {
		ID    string `json:"id"`
		Name  string `json:"name"`
		Plans []struct {
			ID string `json:"id"`
		} `json:"plans"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v (body=%q)", err, rec.Body.String())
	}

	index := make(map[string]int, len(body))
	for i, provider := range body {
		index[provider.ID] = i
	}
	if _, exists := index["google"]; exists {
		t.Error("tombstoned provider google still returned")
	}
	openaiIndex, ok := index["openai"]
	if !ok {
		t.Fatal("openai missing from response")
	}
	if body[openaiIndex].Name != "OpenAI 自建" {
		t.Errorf("openai name = %q, want database edit", body[openaiIndex].Name)
	}
	customIndex, ok := index["custom-one"]
	if !ok {
		t.Fatal("custom provider inserted into database missing from response")
	}
	if len(body[customIndex].Plans) != 1 || body[customIndex].Plans[0].ID != "standard" {
		t.Errorf("custom-one plans = %+v", body[customIndex].Plans)
	}
	if customIndex != len(body)-1 {
		t.Errorf("custom-one index = %d, want last (%d)", customIndex, len(body)-1)
	}
}

func TestQueryRoutesReadDatabaseProviderRecords(t *testing.T) {
	t.Run("usage route stops when the database plan disables its usage declaration", func(t *testing.T) {
		f := newSubscriptionQueryFixture(t, `{}`)
		id := seedOneTimeSubscription(t, f, store.SubscriptionInput{
			Provider: "moonshot", PlanID: "kimi-code", SubscriptionType: "recurring", BillingCycle: "monthly",
			Credentials: f.encrypt(t, map[string]string{"apiKey": "key"}),
		})
		mustExec(t, f.db, `UPDATE provider_plans SET usage_supported = 0, usage_adapter = '' WHERE provider_id = 'moonshot' AND id = 'kimi-code'`)

		rec := request(t, f.srv, http.MethodGet, "/api/subscriptions/"+id+"/usage", "", f.cookie)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "Usage query not supported for moonshot") {
			t.Errorf("body = %q", rec.Body.String())
		}
		if len(f.client.requests) != 0 {
			t.Errorf("outbound requests = %d, want 0", len(f.client.requests))
		}
	})

	t.Run("balance route stops when the database provider has no balance declaration", func(t *testing.T) {
		f := newSubscriptionQueryFixture(t, `{}`)
		id := seedOneTimeSubscription(t, f, store.SubscriptionInput{
			Provider: "deepseek", SubscriptionType: "one-time",
			Credentials: f.encrypt(t, map[string]string{"apiKey": "key"}),
		})
		mustExec(t, f.db, `UPDATE providers SET balance_adapter = '' WHERE id = 'deepseek'`)

		rec := request(t, f.srv, http.MethodGet, "/api/subscriptions/"+id+"/balance", "", f.cookie)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "Balance query not supported for deepseek") {
			t.Errorf("body = %q", rec.Body.String())
		}
		if len(f.client.requests) != 0 {
			t.Errorf("outbound requests = %d, want 0", len(f.client.requests))
		}
	})

	t.Run("models route dispatches to the database models URL", func(t *testing.T) {
		f := newSubscriptionQueryFixture(t, `{"data":[{"id":"db-model"}]}`)
		id := seedOneTimeSubscription(t, f, store.SubscriptionInput{
			Provider: "deepseek", SubscriptionType: "one-time",
			Credentials: f.encrypt(t, map[string]string{"apiKey": "key"}),
		})
		mustExec(t, f.db, `UPDATE providers SET models_api_url = 'https://db.example/models' WHERE id = 'deepseek'`)

		rec := request(t, f.srv, http.MethodGet, "/api/subscriptions/"+id+"/models", "", f.cookie)
		if rec.Code != http.StatusOK {
			t.Fatalf("status = %d, want 200 (body %s)", rec.Code, rec.Body.String())
		}
		if got := decodeModels(t, rec.Body.Bytes()); len(got) != 1 || got[0] != "db-model" {
			t.Errorf("models = %v, want [db-model]", got)
		}
		if len(f.client.requests) != 1 || f.client.requests[0].URL.String() != "https://db.example/models" {
			t.Errorf("requests = %+v, want database URL", f.client.requests)
		}
	})

	t.Run("models route rejects a provider whose database models endpoint was removed", func(t *testing.T) {
		f := newSubscriptionQueryFixture(t, `{}`)
		id := seedOneTimeSubscription(t, f, store.SubscriptionInput{
			Provider: "deepseek", SubscriptionType: "one-time",
			Credentials: f.encrypt(t, map[string]string{"apiKey": "key"}),
		})
		mustExec(t, f.db, `UPDATE providers SET models_api_url = '' WHERE id = 'deepseek'`)

		rec := request(t, f.srv, http.MethodGet, "/api/subscriptions/"+id+"/models", "", f.cookie)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "Model query not supported for deepseek") {
			t.Errorf("body = %q", rec.Body.String())
		}
	})

	t.Run("test connection rejects a provider removed from the database", func(t *testing.T) {
		f := newSubscriptionQueryFixture(t, `{}`)
		mustExec(t, f.db, `UPDATE providers SET deleted_at = '2026-01-01T00:00:00.000Z' WHERE id = 'deepseek'`)

		rec := request(t, f.srv, http.MethodPost, "/api/test-connection",
			`{"provider":"deepseek","credentials":{"apiKey":"key"}}`, f.cookie)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("status = %d, want 400 (body %s)", rec.Code, rec.Body.String())
		}
		if !strings.Contains(rec.Body.String(), "Test connection not supported for deepseek") {
			t.Errorf("body = %q", rec.Body.String())
		}
		if len(f.client.requests) != 0 {
			t.Errorf("outbound requests = %d, want 0", len(f.client.requests))
		}
	})
}

func TestSubscriptionPlanResolutionReadsDatabasePlans(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	mustExec(t, db, `INSERT INTO provider_plans(provider_id, id, name, sort_order) VALUES('moonshot', 'pro', 'Pro', 1)`)

	missing := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"Monthly","category":"官方订阅","provider":"moonshot","subscriptionType":"recurring","billingCycle":"monthly","price":10,"startDate":"2026-01-01","renewalDate":"2026-02-01"}`,
		session)
	if missing.Code != http.StatusBadRequest {
		t.Fatalf("create without planId status = %d, want 400 (body %s)", missing.Code, missing.Body.String())
	}
	if !strings.Contains(missing.Body.String(), "has multiple plans; planId is required") {
		t.Errorf("body = %q", missing.Body.String())
	}

	created := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"Monthly pro","category":"官方订阅","provider":"moonshot","planId":"pro","subscriptionType":"recurring","billingCycle":"monthly","price":10,"startDate":"2026-01-01","renewalDate":"2026-02-01"}`,
		session)
	if created.Code != http.StatusCreated {
		t.Fatalf("create with database plan status = %d, want 201 (body %s)", created.Code, created.Body.String())
	}
	if sub := decodeSubscription(t, created.Body.Bytes()); sub["planId"] != "pro" {
		t.Errorf("planId = %v, want pro", sub["planId"])
	}
}
