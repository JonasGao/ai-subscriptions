package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"ai-subscriptions/internal/store"
)

func decodeProviderJSON(t *testing.T, raw []byte) map[string]any {
	t.Helper()
	return decodeProvider(t, raw)
}

func TestCreateProviderWithDeclarations(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)

	created := request(t, srv, http.MethodPost, "/api/providers", `{
		"id":"my-relay",
		"name":"我的中转",
		"subscriptionTypes":["one-time"],
		"credentialFields":[
			{"key":"apiKey","label":"API Key","type":"password","required":true},
			{"key":"region","label":"Region","type":"text","required":false}
		],
		"capabilities":{"usage":{"supported":true,"adapter":"script"},"balance":{"supported":false}},
		"modelsApiUrl":"https://relay.example.com/v1/models"
	}`, session)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d body = %q", created.Code, created.Body.String())
	}
	provider := decodeProviderJSON(t, created.Body.Bytes())
	types, _ := provider["subscriptionTypes"].([]any)
	if len(types) != 1 || types[0] != "one-time" {
		t.Errorf("subscriptionTypes = %#v", provider["subscriptionTypes"])
	}
	fields, _ := provider["credentialFields"].([]any)
	if len(fields) != 2 {
		t.Fatalf("credentialFields = %#v", provider["credentialFields"])
	}
	first := fields[0].(map[string]any)
	if first["key"] != "apiKey" || first["required"] != true || first["type"] != "password" {
		t.Errorf("first credential field = %#v", first)
	}
	caps, _ := provider["capabilities"].(map[string]any)
	usage, _ := caps["usage"].(map[string]any)
	if usage["supported"] != true || usage["adapter"] != "script" {
		t.Errorf("usage capability = %#v", usage)
	}
	models, _ := caps["models"].(map[string]any)
	if models["supported"] != true || models["adapter"] != "openai-compatible" {
		t.Errorf("models capability = %#v, want derived openai-compatible", models)
	}
	if provider["modelsApiUrl"] != "https://relay.example.com/v1/models" {
		t.Errorf("modelsApiUrl = %v", provider["modelsApiUrl"])
	}
	// #54 ships the embedded script runtime, so a "script" declaration now
	// lights up its capability flag.
	if provider["supportsUsageQuery"] != true {
		t.Errorf("supportsUsageQuery = %v, want true with script runtime", provider["supportsUsageQuery"])
	}
	if provider["supportsModelsQuery"] != true || provider["supportsBalanceQuery"] != false {
		t.Errorf("supports flags = models:%v balance:%v",
			provider["supportsModelsQuery"], provider["supportsBalanceQuery"])
	}

	// Persisted and re-read through the store.
	stored, ok := db.ProviderByID("my-relay")
	if !ok || len(stored.CredentialFields) != 2 || stored.CredentialFields[0].Key != "apiKey" {
		t.Errorf("stored provider = %+v ok=%v", stored, ok)
	}
}

func TestProviderDeclarationValidationErrors(t *testing.T) {
	srv, session, _ := newSubscriptionRouter(t)
	cases := []struct {
		name string
		body string
		want string
	}{
		{"empty subscriptionTypes", `{"id":"relay","name":"Relay","subscriptionTypes":[]}`, "Provider must support at least one subscription type"},
		{"invalid subscriptionTypes", `{"id":"relay","name":"Relay","subscriptionTypes":["weekly"]}`, "Invalid subscription type"},
		{"non-array subscriptionTypes", `{"id":"relay","name":"Relay","subscriptionTypes":"recurring"}`, "subscriptionTypes must be an array of strings"},
		{"invalid credential key", `{"id":"relay","name":"Relay","credentialFields":[{"key":"bad key","label":"Key","type":"text"}]}`, "Credential field key is invalid"},
		{"duplicate credential key", `{"id":"relay","name":"Relay","credentialFields":[{"key":"apiKey","label":"A","type":"text"},{"key":"apiKey","label":"B","type":"text"}]}`, "Duplicate credential field key"},
		{"invalid credential type", `{"id":"relay","name":"Relay","credentialFields":[{"key":"apiKey","label":"Key","type":"number"}]}`, "Credential field type must be text or password"},
		{"unknown adapter", `{"id":"relay","name":"Relay","capabilities":{"usage":{"supported":true,"adapter":"nope"}}}`, "Unsupported capability adapter"},
		{"models capability without URL", `{"id":"relay","name":"Relay","capabilities":{"models":{"supported":true,"adapter":"openai-compatible"}}}`, "Models query requires modelsApiUrl"},
		{"invalid modelsApiUrl", `{"id":"relay","name":"Relay","modelsApiUrl":"ftp://x"}`, "modelsApiUrl must be a valid HTTP or HTTPS URL"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(t, srv, http.MethodPost, "/api/providers", tc.body, session)
			if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), tc.want) {
				t.Errorf("status = %d body = %q, want 400 %q", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}
}

func TestUpdateProviderDeclarationsAndReadOnlyBuiltin(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	if _, err := db.CreateProvider(store.ProviderInput{ID: "relay", Name: "Relay"}); err != nil {
		t.Fatalf("seed custom: %v", err)
	}

	updated := request(t, srv, http.MethodPut, "/api/providers/relay", `{
		"subscriptionTypes":["recurring"],
		"credentialFields":[{"key":"token","label":"Token","type":"text","required":true}],
		"capabilities":{"balance":{"supported":true,"adapter":"script"}},
		"modelsApiUrl":"https://relay.example.com/v1/models"
	}`, session)
	if updated.Code != http.StatusOK {
		t.Fatalf("update status = %d body = %q", updated.Code, updated.Body.String())
	}
	provider := decodeProviderJSON(t, updated.Body.Bytes())
	if provider["supportsModelsQuery"] != true {
		t.Errorf("supportsModelsQuery = %v, want true after modelsApiUrl", provider["supportsModelsQuery"])
	}
	fields, _ := provider["credentialFields"].([]any)
	if len(fields) != 1 || fields[0].(map[string]any)["required"] != true {
		t.Errorf("credentialFields = %#v", provider["credentialFields"])
	}

	// Built-in declaration fields are read-only, including the script adapter,
	// its config and script limits (defined by the built-in implementation).
	for _, body := range []string{
		`{"credentialFields":[{"key":"apiKey","label":"Key","type":"text"}]}`,
		`{"capabilities":{"usage":{"supported":false}}}`,
		`{"modelsApiUrl":"https://evil.example.com/models"}`,
		`{"script":"() => ({})"}`,
		`{"config":{"baseUrl":"https://evil.example.com"}}`,
		`{"scriptTimeoutSeconds":10}`,
		`{"scriptMemoryMiB":32}`,
	} {
		rec := request(t, srv, http.MethodPut, "/api/providers/openai", body, session)
		if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "Built-in provider declarations are read-only") {
			t.Errorf("body %s -> status = %d body = %q", body, rec.Code, rec.Body.String())
		}
	}
	// Subscription types remain editable on built-ins.
	recurringOnly := request(t, srv, http.MethodPut, "/api/providers/openai", `{"subscriptionTypes":["recurring"]}`, session)
	if recurringOnly.Code != http.StatusOK {
		t.Fatalf("builtin subscriptionTypes status = %d body = %q", recurringOnly.Code, recurringOnly.Body.String())
	}
	if got := decodeProviderJSON(t, recurringOnly.Body.Bytes())["subscriptionTypes"]; len(got.([]any)) != 1 {
		t.Errorf("builtin subscriptionTypes = %#v", got)
	}
}

func TestProviderNarrowingConflictListsSubscriptions(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	if _, err := db.CreateProvider(store.ProviderInput{ID: "relay", Name: "Relay"}); err != nil {
		t.Fatalf("seed custom: %v", err)
	}
	sub := seedSubscription(t, db, store.SubscriptionInput{
		Name: "按次订阅", Category: "官方订阅", Provider: "relay",
		SubscriptionType: "one-time", Price: 5,
	})

	rec := request(t, srv, http.MethodPut, "/api/providers/relay", `{"subscriptionTypes":["recurring"]}`, session)
	if rec.Code != http.StatusConflict {
		t.Fatalf("status = %d, want 409 (body = %q)", rec.Code, rec.Body.String())
	}
	var body struct {
		Error         string `json:"error"`
		Subscriptions []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"subscriptions"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("unmarshal: %v (body = %q)", err, rec.Body.String())
	}
	if body.Error == "" || len(body.Subscriptions) != 1 ||
		body.Subscriptions[0].ID != sub.ID || body.Subscriptions[0].Name != "按次订阅" {
		t.Errorf("conflict body = %+v", body)
	}
	stored, _ := db.ProviderByID("relay")
	if len(stored.SubscriptionTypes) != 2 {
		t.Errorf("provider subscriptionTypes changed after refused save: %v", stored.SubscriptionTypes)
	}
}

func TestSubscriptionWritesRejectUndeclaredType(t *testing.T) {
	srv, session, db := newSubscriptionRouter(t)
	if _, err := db.CreateProvider(store.ProviderInput{
		ID: "relay", Name: "Relay", SubscriptionTypes: []string{"recurring"},
	}); err != nil {
		t.Fatalf("seed custom: %v", err)
	}

	create := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"按次","category":"官方订阅","provider":"relay","subscriptionType":"one-time","price":5}`,
		session)
	if create.Code != http.StatusBadRequest || !strings.Contains(create.Body.String(), "not supported by provider") {
		t.Errorf("create status = %d body = %q", create.Code, create.Body.String())
	}
	created := request(t, srv, http.MethodPost, "/api/subscriptions",
		`{"name":"按月","category":"官方订阅","provider":"relay","subscriptionType":"recurring","billingCycle":"monthly","price":10,"startDate":"2026-01-01","renewalDate":"2026-02-01"}`,
		session)
	if created.Code != http.StatusCreated {
		t.Fatalf("create recurring status = %d body = %q", created.Code, created.Body.String())
	}
	subID := decodeSubscription(t, created.Body.Bytes())["id"].(string)
	update := request(t, srv, http.MethodPut, "/api/subscriptions/"+subID,
		`{"subscriptionType":"one-time"}`, session)
	if update.Code != http.StatusBadRequest || !strings.Contains(update.Body.String(), "not supported by provider") {
		t.Errorf("update status = %d body = %q", update.Code, update.Body.String())
	}
}

func TestCustomProviderModelsQueryFromDeclaredURL(t *testing.T) {
	f := newSubscriptionQueryFixture(t, `{"data":[{"id":"relay-model"}]}`)
	subject := request(t, f.srv, http.MethodPost, "/api/providers",
		`{"id":"relay","name":"Relay","modelsApiUrl":"https://relay.example.com/v1/models"}`, f.cookie)
	if subject.Code != http.StatusCreated {
		t.Fatalf("create provider status = %d body = %q", subject.Code, subject.Body.String())
	}
	id := seedOneTimeSubscription(t, f, store.SubscriptionInput{
		Provider:    "relay",
		Credentials: f.encrypt(t, map[string]string{"apiKey": "relay-key"}),
	})

	rec := request(t, f.srv, http.MethodGet, "/api/subscriptions/"+id+"/models", "", f.cookie)
	if rec.Code != http.StatusOK {
		t.Fatalf("models status = %d body = %q", rec.Code, rec.Body.String())
	}
	if got := decodeModels(t, rec.Body.Bytes()); len(got) != 1 || got[0] != "relay-model" {
		t.Errorf("models = %v", got)
	}
	if len(f.client.requests) != 1 || f.client.requests[0].URL.String() != "https://relay.example.com/v1/models" {
		t.Errorf("requests = %+v", f.client.requests)
	}
	if got := f.client.requests[0].Header.Get("Authorization"); got != "Bearer relay-key" {
		t.Errorf("Authorization = %q, want Bearer relay-key", got)
	}

	// Clearing the URL disables the models capability and the route.
	cleared := request(t, f.srv, http.MethodPut, "/api/providers/relay", `{"modelsApiUrl":""}`, f.cookie)
	if cleared.Code != http.StatusOK {
		t.Fatalf("clear models url status = %d body = %q", cleared.Code, cleared.Body.String())
	}
	if got := decodeProviderJSON(t, cleared.Body.Bytes())["supportsModelsQuery"]; got != false {
		t.Errorf("supportsModelsQuery after clearing URL = %v, want false", got)
	}
	after := request(t, f.srv, http.MethodGet, "/api/subscriptions/"+id+"/models", "", f.cookie)
	if after.Code != http.StatusBadRequest || !strings.Contains(after.Body.String(), "Model query not supported for relay") {
		t.Errorf("models after clear status = %d body = %q", after.Code, after.Body.String())
	}
}

func TestSeededProvidersExposeDeclarationFields(t *testing.T) {
	srv, session := newSessionRouter(t, Options{})
	rec := getJSON(t, srv, "/api/providers", session)
	rows := listProvidersByID(t, srv, "/api/providers", session)
	_ = rec
	moonshot := rows["moonshot"]
	types, _ := moonshot["subscriptionTypes"].([]any)
	if len(types) != 2 || types[0] != "recurring" || types[1] != "one-time" {
		t.Errorf("moonshot subscriptionTypes = %#v", moonshot["subscriptionTypes"])
	}
	caps, _ := moonshot["capabilities"].(map[string]any)
	usage, _ := caps["usage"].(map[string]any)
	if usage["supported"] != true || usage["adapter"] != "moonshot:kimi-code" {
		t.Errorf("moonshot usage = %#v", usage)
	}
	if moon := moonshot["supportsUsageQuery"]; moon != true {
		t.Errorf("moonshot supportsUsageQuery = %v, want true", moon)
	}
	plans, _ := moonshot["plans"].([]any)
	planCaps, _ := plans[0].(map[string]any)["capabilities"].(map[string]any)
	if planCaps == nil || planCaps["usage"] == nil {
		t.Errorf("moonshot plan capabilities = %#v", plans[0])
	}
}
