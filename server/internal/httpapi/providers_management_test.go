package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"ai-subscriptions/internal/store"
)

func decodeProvider(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatalf("unmarshal provider: %v (body=%q)", err, raw)
	}
	return body
}

func listProvidersByID(t *testing.T, srv http.Handler, path string, session *http.Cookie) map[string]map[string]any {
	t.Helper()
	rec := request(t, srv, http.MethodGet, path, "", session)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET %s status = %d (body=%q)", path, rec.Code, rec.Body.String())
	}
	var rows []map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &rows); err != nil {
		t.Fatalf("unmarshal providers: %v (body=%q)", err, rec.Body.String())
	}
	index := make(map[string]map[string]any, len(rows))
	for _, row := range rows {
		index[row["id"].(string)] = row
	}
	return index
}

func TestCreateProviderValidatesAndPersists(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)

	for _, tc := range []struct {
		name       string
		body       string
		wantStatus int
		wantError  string
	}{
		{"invalid json", `{`, http.StatusBadRequest, "Invalid JSON in request body"},
		{"missing id", `{"name":"中转"}`, http.StatusBadRequest, "Provider id is required"},
		{"invalid id", `{"id":"bad/id","name":"中转"}`, http.StatusBadRequest, "Provider id must be"},
		{"blank name", `{"id":"my-relay","name":"  "}`, http.StatusBadRequest, "Provider name is required"},
		{"invalid website", `{"id":"my-relay","name":"中转","website":"not-a-url"}`, http.StatusBadRequest, "Provider website must be a valid HTTP or HTTPS URL"},
		{"duplicate builtin id", `{"id":"openai","name":"另一个 OpenAI"}`, http.StatusConflict, "Provider id already exists"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(t, srv, http.MethodPost, "/api/providers", tc.body, session)
			if rec.Code != tc.wantStatus {
				t.Fatalf("status = %d, want %d (body=%q)", rec.Code, tc.wantStatus, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), tc.wantError) {
				t.Errorf("body = %q, want error %q", rec.Body.String(), tc.wantError)
			}
		})
	}

	created := request(t, srv, http.MethodPost, "/api/providers",
		`{"id":"My-Relay_2","name":" 我的中转 ","description":" 自建 API ","website":"https://relay.example.com"}`, session)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d (body=%q)", created.Code, created.Body.String())
	}
	if ct := created.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("Content-Type = %q", ct)
	}
	provider := decodeProvider(t, created.Body.Bytes())
	if provider["id"] != "My-Relay_2" || provider["name"] != "我的中转" ||
		provider["description"] != "自建 API" || provider["website"] != "https://relay.example.com" {
		t.Errorf("created = %#v", provider)
	}
	if provider["enabled"] != true || provider["isBuiltin"] != false {
		t.Errorf("created flags = %#v, want enabled true isBuiltin false", provider)
	}

	// Persisted: visible through the listing and after reopening the database.
	listed := listProvidersByID(t, srv, "/api/providers", session)
	if listed["My-Relay_2"]["name"] != "我的中转" {
		t.Errorf("listing missing created provider: %#v", listed["My-Relay_2"])
	}
	if _, ok := db.ProviderByID("My-Relay_2"); !ok {
		t.Error("created provider missing from store")
	}
}

func TestUpdateProviderDisplayInfoAndImmutableID(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	if _, err := db.CreateProvider(store.ProviderInput{ID: "relay", Name: "原名称"}); err != nil {
		t.Fatalf("seed custom provider: %v", err)
	}

	updated := request(t, srv, http.MethodPut, "/api/providers/relay",
		`{"name":" 新名称 ","description":"新描述","website":"https://new.example.com"}`, session)
	if updated.Code != http.StatusOK {
		t.Fatalf("update status = %d (body=%q)", updated.Code, updated.Body.String())
	}
	provider := decodeProvider(t, updated.Body.Bytes())
	if provider["id"] != "relay" || provider["name"] != "新名称" ||
		provider["description"] != "新描述" || provider["website"] != "https://new.example.com" {
		t.Errorf("updated = %#v", provider)
	}
	if provider["enabled"] != true || provider["isBuiltin"] != false {
		t.Errorf("updated flags = %#v", provider)
	}

	// Built-in display fields are editable too.
	builtin := request(t, srv, http.MethodPut, "/api/providers/openai", `{"name":"OpenAI 自建"}`, session)
	if builtin.Code != http.StatusOK {
		t.Fatalf("update builtin status = %d (body=%q)", builtin.Code, builtin.Body.String())
	}
	if got := decodeProvider(t, builtin.Body.Bytes()); got["name"] != "OpenAI 自建" || got["isBuiltin"] != true {
		t.Errorf("builtin update = %#v", got)
	}

	// The id is immutable.
	changedID := request(t, srv, http.MethodPut, "/api/providers/relay", `{"id":"other-id","name":"改名"}`, session)
	if changedID.Code != http.StatusBadRequest || !strings.Contains(changedID.Body.String(), "Provider id cannot be changed") {
		t.Fatalf("id change status = %d body = %q", changedID.Code, changedID.Body.String())
	}
	sameID := request(t, srv, http.MethodPut, "/api/providers/relay", `{"id":"relay","name":"改名"}`, session)
	if sameID.Code != http.StatusOK {
		t.Fatalf("same id update status = %d body = %q", sameID.Code, sameID.Body.String())
	}

	listed := listProvidersByID(t, srv, "/api/providers", session)
	if _, ok := listed["other-id"]; ok {
		t.Error("provider id changed")
	}
	if listed["relay"]["name"] != "改名" {
		t.Errorf("relay name = %v, want 改名", listed["relay"]["name"])
	}

	for _, tc := range []struct {
		name       string
		path       string
		body       string
		wantStatus int
		wantError  string
	}{
		{"unknown id", "/api/providers/missing", `{"name":"x"}`, http.StatusNotFound, "Provider not found"},
		{"blank name", "/api/providers/relay", `{"name":"  "}`, http.StatusBadRequest, "Provider name is required"},
		{"invalid website", "/api/providers/relay", `{"website":"ftp://x"}`, http.StatusBadRequest, "Provider website must be a valid HTTP or HTTPS URL"},
		{"invalid json", "/api/providers/relay", `{`, http.StatusBadRequest, "Invalid JSON in request body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(t, srv, http.MethodPut, tc.path, tc.body, session)
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantError) {
				t.Errorf("status = %d body = %q, want %d %q", rec.Code, rec.Body.String(), tc.wantStatus, tc.wantError)
			}
		})
	}
}

func TestProviderEnableDisable(t *testing.T) {
	f := newSubscriptionQueryFixture(t, `{"fiveHour":{"limit":"10","used":"1","remaining":"9","resetTime":null},"weekly":null,"monthly":null}`)
	sub := seedSubscription(t, f.db, store.SubscriptionInput{
		Name: "Kimi", Category: "官方订阅", Provider: "moonshot", PlanID: "kimi-code",
		SubscriptionType: "recurring", BillingCycle: "monthly", Price: 20,
		Credentials: f.encrypt(t, map[string]string{"apiKey": "key"}),
	})

	disabled := request(t, f.srv, http.MethodPut, "/api/providers/moonshot", `{"enabled":false}`, f.cookie)
	if disabled.Code != http.StatusOK {
		t.Fatalf("disable status = %d (body=%q)", disabled.Code, disabled.Body.String())
	}
	if got := decodeProvider(t, disabled.Body.Bytes()); got["enabled"] != false {
		t.Errorf("enabled = %v, want false", got["enabled"])
	}

	// Disabled providers stay listed so existing cards/names resolve, but are
	// flagged for new-subscription/new-tool option filtering.
	listed := listProvidersByID(t, f.srv, "/api/providers", f.cookie)
	if listed["moonshot"]["enabled"] != false {
		t.Errorf("listed moonshot = %#v, want enabled false", listed["moonshot"])
	}

	// Existing subscriptions keep querying a disabled provider.
	usage := request(t, f.srv, http.MethodGet, "/api/subscriptions/"+sub.ID+"/usage", "", f.cookie)
	if usage.Code != http.StatusOK {
		t.Fatalf("usage for disabled provider status = %d (body=%q)", usage.Code, usage.Body.String())
	}
	// Editing an existing subscription can keep the disabled provider as its
	// current value.
	edited := request(t, f.srv, http.MethodPut, "/api/subscriptions/"+sub.ID,
		`{"name":"Kimi 改名","provider":"moonshot","planId":"kimi-code","subscriptionType":"recurring"}`, f.cookie)
	if edited.Code != http.StatusOK {
		t.Fatalf("edit with disabled provider status = %d (body=%q)", edited.Code, edited.Body.String())
	}
	if decodeSubscription(t, edited.Body.Bytes())["provider"] != "moonshot" {
		t.Error("disabled provider not saved on edit")
	}

	enabled := request(t, f.srv, http.MethodPut, "/api/providers/moonshot", `{"enabled":true}`, f.cookie)
	if enabled.Code != http.StatusOK || decodeProvider(t, enabled.Body.Bytes())["enabled"] != true {
		t.Errorf("enable status = %d body = %q", enabled.Code, enabled.Body.String())
	}
}

func TestDeleteProviderRefusesWhenReferenced(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	sub := seedSubscription(t, db, store.SubscriptionInput{
		Name: "我的 DeepSeek", Category: "官方订阅", Provider: "deepseek",
		SubscriptionType: "one-time", Price: 20,
	})
	tool, err := db.CreateTool(store.ToolInput{
		Name: "DeepSeek 工具", Category: "中转站", Provider: "deepseek",
	})
	if err != nil {
		t.Fatalf("seed tool: %v", err)
	}

	refused := request(t, srv, http.MethodDelete, "/api/providers/deepseek", "", session)
	if refused.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body=%q)", refused.Code, refused.Body.String())
	}
	var body struct {
		Error         string `json:"error"`
		Subscriptions []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"subscriptions"`
		Tools []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"tools"`
	}
	if err := json.Unmarshal(refused.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v (body=%q)", err, refused.Body.String())
	}
	if body.Error == "" {
		t.Error("conflict response missing error message")
	}
	if len(body.Subscriptions) != 1 || body.Subscriptions[0].ID != sub.ID || body.Subscriptions[0].Name != "我的 DeepSeek" {
		t.Errorf("subscriptions = %+v", body.Subscriptions)
	}
	if len(body.Tools) != 1 || body.Tools[0].ID != tool.ID || body.Tools[0].Name != "DeepSeek 工具" {
		t.Errorf("tools = %+v", body.Tools)
	}
	if _, ok := db.ProviderByID("deepseek"); !ok {
		t.Error("referenced provider was removed")
	}

	// A tool alone also blocks deletion.
	if _, err := db.CreateTool(store.ToolInput{Name: "Google 工具", Category: "中转站", Provider: "google"}); err != nil {
		t.Fatalf("seed tool: %v", err)
	}
	refusedByTool := request(t, srv, http.MethodDelete, "/api/providers/google", "", session)
	if refusedByTool.Code != http.StatusConflict || !strings.Contains(refusedByTool.Body.String(), "Google 工具") {
		t.Errorf("tool reference status = %d body = %q", refusedByTool.Code, refusedByTool.Body.String())
	}

	// Unreferenced providers delete cleanly.
	removed := request(t, srv, http.MethodDelete, "/api/providers/baidu", "", session)
	if removed.Code != http.StatusOK || removed.Body.String() != `{"success":true}` {
		t.Errorf("delete status = %d body = %q", removed.Code, removed.Body.String())
	}
	listed := listProvidersByID(t, srv, "/api/providers", session)
	if _, ok := listed["baidu"]; ok {
		t.Error("deleted provider still listed")
	}
	missing := request(t, srv, http.MethodDelete, "/api/providers/baidu", "", session)
	if missing.Code != http.StatusNotFound {
		t.Errorf("delete missing status = %d, want 404", missing.Code)
	}
}

func TestDeleteAndRestoreBuiltinProvider(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	if _, err := db.CreateProvider(store.ProviderInput{ID: "custom-relay", Name: "自定义中转"}); err != nil {
		t.Fatalf("seed custom: %v", err)
	}

	// Edit then delete a built-in provider.
	if rec := request(t, srv, http.MethodPut, "/api/providers/alibaba",
		`{"name":"改过的阿里","description":"改过","enabled":false}`, session); rec.Code != http.StatusOK {
		t.Fatalf("edit builtin status = %d body = %q", rec.Code, rec.Body.String())
	}
	removed := request(t, srv, http.MethodDelete, "/api/providers/alibaba", "", session)
	if removed.Code != http.StatusOK {
		t.Fatalf("delete builtin status = %d body = %q", removed.Code, removed.Body.String())
	}
	listed := listProvidersByID(t, srv, "/api/providers", session)
	if _, ok := listed["alibaba"]; ok {
		t.Error("deleted builtin still in default listing")
	}

	// The management listing exposes the tombstone for restore.
	withDeleted := listProvidersByID(t, srv, "/api/providers?includeDeleted=1", session)
	tombstone, ok := withDeleted["alibaba"]
	if !ok {
		t.Fatal("deleted builtin missing from includeDeleted listing")
	}
	if tombstone["deleted"] != true || tombstone["isBuiltin"] != true {
		t.Errorf("tombstone = %#v, want deleted true isBuiltin true", tombstone)
	}

	restored := request(t, srv, http.MethodPost, "/api/providers/alibaba/restore", "", session)
	if restored.Code != http.StatusOK {
		t.Fatalf("restore status = %d body = %q", restored.Code, restored.Body.String())
	}
	provider := decodeProvider(t, restored.Body.Bytes())
	if provider["name"] != "阿里云百炼" || provider["description"] != "Qwen 系列" ||
		provider["website"] != "https://bailian.console.aliyun.com" {
		t.Errorf("restored display = %#v", provider)
	}
	if provider["enabled"] != true || provider["isBuiltin"] != true || provider["deleted"] != nil {
		t.Errorf("restored flags = %#v", provider)
	}
	plans, _ := provider["plans"].([]any)
	if len(plans) != 2 {
		t.Errorf("restored plans = %#v, want 2", provider["plans"])
	}
	listed = listProvidersByID(t, srv, "/api/providers", session)
	if listed["alibaba"]["name"] != "阿里云百炼" || listed["alibaba"]["enabled"] != true {
		t.Errorf("restored alibaba listing = %#v", listed["alibaba"])
	}

	for _, tc := range []struct {
		name       string
		path       string
		wantStatus int
		wantError  string
	}{
		{"custom provider", "/api/providers/custom-relay/restore", http.StatusBadRequest, "Only built-in providers can be restored"},
		{"unknown provider", "/api/providers/missing/restore", http.StatusNotFound, "Provider not found"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(t, srv, http.MethodPost, tc.path, "", session)
			if rec.Code != tc.wantStatus || !strings.Contains(rec.Body.String(), tc.wantError) {
				t.Errorf("status = %d body = %q, want %d %q", rec.Code, rec.Body.String(), tc.wantStatus, tc.wantError)
			}
		})
	}
}
