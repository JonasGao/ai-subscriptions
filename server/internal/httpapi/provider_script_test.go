package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"ai-subscriptions/internal/crypto"
	"ai-subscriptions/internal/providers"
	"ai-subscriptions/internal/script"
	"ai-subscriptions/internal/store"
)

func newScriptRouter(t *testing.T, runtime *script.Runtime) (http.Handler, *http.Cookie, *store.Store, *crypto.Cipher) {
	t.Helper()
	cipher := crypto.New("route-test-secret")
	if runtime == nil {
		runtime = script.New()
	}
	srv, cookie, db := newSessionRouterWithStore(t, Options{Cipher: cipher, Script: runtime})
	return srv, cookie, db, cipher
}

func mustCreateScriptProvider(t *testing.T, db *store.Store, input store.ProviderInput) providers.Provider {
	t.Helper()
	if input.Capabilities == nil {
		input.Capabilities = &providers.Capabilities{
			Usage:   providers.CapabilityDeclaration{Supported: true, Adapter: providers.AdapterScript},
			Balance: providers.CapabilityDeclaration{Supported: true, Adapter: providers.AdapterScript},
		}
	}
	if len(input.CredentialFields) == 0 {
		input.CredentialFields = []providers.CredentialField{
			{Key: "token", Label: "Token", Type: "password", Required: true},
		}
	}
	provider, err := db.CreateProvider(input)
	if err != nil {
		t.Fatalf("create script provider: %v", err)
	}
	return provider
}

const loginFetchScript = `(http, kind, subscription, provider) => {
	const base = provider.config.baseUrl;
	const login = http.request({
		method: "POST",
		url: base + "/login",
		headers: { "content-type": "application/json" },
		body: JSON.stringify({ token: subscription.credentials.token }),
	});
	console.log("normal-query-log");
	const cookies = login.headers["set-cookie"] || [];
	const cookie = cookies.map((item) => item.split(";")[0]).join("; ");
	if (kind === "usage") {
		const response = http.request({ method: "GET", url: base + "/usage", headers: { cookie: cookie } });
		const data = JSON.parse(response.body);
		return {
			fiveHour: {
				limit: data.limit,
				used: data.used,
				remaining: data.limit - data.used,
				resetTime: data.resetTime,
			},
			weekly: null,
			monthly: null,
		};
	}
	const response = http.request({ method: "GET", url: base + "/balance", headers: { cookie: cookie } });
	const data = JSON.parse(response.body);
	return {
		isAvailable: true,
		balanceInfos: [
			{ currency: data.currency, available: data.available, total: null, toppedUp: null, granted: null, used: null, frozen: null },
		],
	};
}`

type loginSite struct {
	server       *httptest.Server
	mu           sync.Mutex
	loginTokens  []string
	usageCookies []string
	balanceCalls int
	usageCalls   int
	loginCalls   int
}

func newLoginSite(t *testing.T) *loginSite {
	t.Helper()
	site := &loginSite{}
	site.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			raw, _ := io.ReadAll(r.Body)
			var body map[string]string
			_ = json.Unmarshal(raw, &body)
			site.mu.Lock()
			site.loginTokens = append(site.loginTokens, body["token"])
			site.loginCalls++
			site.mu.Unlock()
			w.Header().Add("Set-Cookie", "session=site-cookie; Path=/; HttpOnly")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/usage":
			site.mu.Lock()
			site.usageCookies = append(site.usageCookies, r.Header.Get("Cookie"))
			site.usageCalls++
			site.mu.Unlock()
			_, _ = w.Write([]byte(`{"limit":100,"used":25,"resetTime":"2099-01-01T00:00:00Z"}`))
		case "/balance":
			site.mu.Lock()
			site.balanceCalls++
			site.mu.Unlock()
			_, _ = w.Write([]byte(`{"currency":"CNY","available":12.5}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.server.Close)
	return site
}

func TestProviderScriptSaveValidationAndFields(t *testing.T) {
	srv, session, db, _ := newScriptRouter(t, nil)
	scriptText := `(http, kind, subscription, provider) => ({ fiveHour: { limit: "1", used: "0", remaining: "1", resetTime: null }, weekly: null, monthly: null })`

	body := map[string]any{
		"id":                   "relay",
		"name":                 "我的中转",
		"script":               scriptText,
		"config":               map[string]string{"baseUrl": "https://relay.example.com", "region": "cn"},
		"scriptTimeoutSeconds": 15,
		"scriptMemoryMiB":      48,
		"capabilities": map[string]any{
			"usage":   map[string]any{"supported": true, "adapter": "script"},
			"balance": map[string]any{"supported": true, "adapter": "script"},
		},
	}
	encoded, _ := json.Marshal(body)
	created := request(t, srv, http.MethodPost, "/api/providers", string(encoded), session)
	if created.Code != http.StatusCreated {
		t.Fatalf("create status = %d body = %q", created.Code, created.Body.String())
	}
	provider := decodeProviderJSON(t, created.Body.Bytes())
	if provider["script"] != scriptText {
		t.Errorf("script = %v", provider["script"])
	}
	config, _ := provider["config"].(map[string]any)
	if config["baseUrl"] != "https://relay.example.com" || config["region"] != "cn" {
		t.Errorf("config = %#v", provider["config"])
	}
	if provider["scriptTimeoutSeconds"] != float64(15) || provider["scriptMemoryMiB"] != float64(48) {
		t.Errorf("limits = %v / %v", provider["scriptTimeoutSeconds"], provider["scriptMemoryMiB"])
	}
	if provider["supportsUsageQuery"] != true || provider["supportsBalanceQuery"] != true {
		t.Errorf("supports flags = usage:%v balance:%v, want true/true",
			provider["supportsUsageQuery"], provider["supportsBalanceQuery"])
	}
	stored, ok := db.ProviderByID("relay")
	if !ok || stored.Script != scriptText || stored.Config["baseUrl"] != "https://relay.example.com" ||
		stored.ScriptTimeoutSeconds != 15 || stored.ScriptMemoryMiB != 48 {
		t.Errorf("stored = %+v ok=%v", stored, ok)
	}

	// Saving compiles for syntax only; a syntactically valid script that would
	// throw when evaluated is accepted.
	throwing := `throw new Error("must not execute on save");`
	acceptedBody, _ := json.Marshal(map[string]any{"id": "thrower", "name": "Thrower", "script": throwing})
	accepted := request(t, srv, http.MethodPost, "/api/providers", string(acceptedBody), session)
	if accepted.Code != http.StatusCreated {
		t.Fatalf("throwing script save status = %d body = %q", accepted.Code, accepted.Body.String())
	}

	invalidCases := []struct {
		name string
		body map[string]any
		want string
	}{
		{"syntax error", map[string]any{"id": "bad1", "name": "Bad1", "script": `(http) => {`}, "syntax"},
		{"too long", map[string]any{"id": "bad2", "name": "Bad2", "script": strings.Repeat("a", providers.MaxScriptBytes+1)}, "exceeds"},
		{"bad timeout", map[string]any{"id": "bad3", "name": "Bad3", "scriptTimeoutSeconds": 301}, "scriptTimeoutSeconds"},
		{"bad memory", map[string]any{"id": "bad4", "name": "Bad4", "scriptMemoryMiB": 8}, "scriptMemoryMiB"},
		{"bad config", map[string]any{"id": "bad5", "name": "Bad5", "config": map[string]string{" ": "x"}}, "config"},
		{"config non-string", map[string]any{"id": "bad6", "name": "Bad6", "config": map[string]any{"baseUrl": 1}}, "config"},
		{"script non-string", map[string]any{"id": "bad7", "name": "Bad7", "script": 42}, "script"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			raw, _ := json.Marshal(tc.body)
			rec := request(t, srv, http.MethodPost, "/api/providers", string(raw), session)
			if rec.Code != http.StatusBadRequest || !strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(tc.want)) {
				t.Errorf("status = %d body = %q, want 400 containing %q", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}

	// PUT updates the script fields and can clear them.
	updateBody, _ := json.Marshal(map[string]any{
		"script":               "",
		"config":               map[string]string{},
		"scriptTimeoutSeconds": 0,
		"scriptMemoryMiB":      0,
	})
	updated := request(t, srv, http.MethodPut, "/api/providers/relay", string(updateBody), session)
	if updated.Code != http.StatusOK {
		t.Fatalf("update status = %d body = %q", updated.Code, updated.Body.String())
	}
	updatedProvider := decodeProviderJSON(t, updated.Body.Bytes())
	if _, hasScript := updatedProvider["script"]; hasScript {
		t.Errorf("cleared script still present: %v", updatedProvider["script"])
	}
	if _, hasConfig := updatedProvider["config"]; hasConfig {
		t.Errorf("cleared config still present: %v", updatedProvider["config"])
	}
	if _, hasTimeout := updatedProvider["scriptTimeoutSeconds"]; hasTimeout {
		t.Errorf("cleared timeout still present: %v", updatedProvider["scriptTimeoutSeconds"])
	}
	badUpdate, _ := json.Marshal(map[string]any{"script": `(http =>`})
	bad := request(t, srv, http.MethodPut, "/api/providers/relay", string(badUpdate), session)
	if bad.Code != http.StatusBadRequest || !strings.Contains(strings.ToLower(bad.Body.String()), "syntax") {
		t.Errorf("bad update status = %d body = %q", bad.Code, bad.Body.String())
	}
}

func TestProviderScriptUsageAndBalanceRoutes(t *testing.T) {
	site := newLoginSite(t)
	srv, session, db, cipher := newScriptRouter(t, nil)
	provider := mustCreateScriptProvider(t, db, store.ProviderInput{
		ID: "relay", Name: "Relay", Script: loginFetchScript,
		Config: map[string]string{"baseUrl": site.server.URL},
	})
	if !provider.Capabilities.Usage.Supported || !provider.Capabilities.Balance.Supported {
		t.Fatalf("provider capabilities = %+v", provider.Capabilities)
	}
	encrypted, err := cipher.EncryptCredentials(map[string]string{"token": "stored-token"})
	if err != nil {
		t.Fatalf("encrypt: %v", err)
	}

	usageSub := seedSubscription(t, db, store.SubscriptionInput{
		Name: "周期订阅", Category: "官方订阅", Provider: "relay",
		SubscriptionType: "recurring", BillingCycle: "monthly", Price: 10,
		Credentials: encrypted,
	})
	usageRec := request(t, srv, http.MethodGet, "/api/subscriptions/"+usageSub.ID+"/usage", "", session)
	if usageRec.Code != http.StatusOK {
		t.Fatalf("usage status = %d body = %q", usageRec.Code, usageRec.Body.String())
	}
	if got := usageRec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	var usageBody map[string]any
	if err := json.Unmarshal(usageRec.Body.Bytes(), &usageBody); err != nil {
		t.Fatalf("unmarshal usage: %v", err)
	}
	if usageBody["provider"] != "relay" {
		t.Errorf("usage provider = %v, want relay", usageBody["provider"])
	}
	window, _ := usageBody["fiveHour"].(map[string]any)
	if window["limit"] != "100" || window["used"] != "25" || window["remaining"] != "75" ||
		window["resetTime"] != "2099-01-01T00:00:00Z" {
		t.Errorf("fiveHour = %#v", window)
	}
	if strings.Contains(usageRec.Body.String(), "normal-query-log") {
		t.Error("normal query response leaked script console output")
	}
	site.mu.Lock()
	if site.loginCalls == 0 || site.usageCalls != 1 || site.usageCookies[0] != "session=site-cookie" {
		t.Errorf("site calls login=%d usage=%d cookies=%v", site.loginCalls, site.usageCalls, site.usageCookies)
	}
	if len(site.loginTokens) == 0 || site.loginTokens[0] != "stored-token" {
		t.Errorf("login tokens = %v, want stored credential", site.loginTokens)
	}
	site.mu.Unlock()

	balanceSub := seedSubscription(t, db, store.SubscriptionInput{
		Name: "按次订阅", Category: "官方订阅", Provider: "relay",
		SubscriptionType: "one-time", Price: 20,
		Credentials: encrypted,
	})
	balanceRec := request(t, srv, http.MethodGet, "/api/subscriptions/"+balanceSub.ID+"/balance", "", session)
	if balanceRec.Code != http.StatusOK {
		t.Fatalf("balance status = %d body = %q", balanceRec.Code, balanceRec.Body.String())
	}
	var balanceBody struct {
		Provider     string `json:"provider"`
		IsAvailable  bool   `json:"isAvailable"`
		BalanceInfos []struct {
			Currency  string `json:"currency"`
			Available string `json:"available"`
		} `json:"balanceInfos"`
	}
	if err := json.Unmarshal(balanceRec.Body.Bytes(), &balanceBody); err != nil {
		t.Fatalf("unmarshal balance: %v", err)
	}
	if balanceBody.Provider != "relay" || !balanceBody.IsAvailable || len(balanceBody.BalanceInfos) != 1 ||
		balanceBody.BalanceInfos[0].Currency != "CNY" || balanceBody.BalanceInfos[0].Available != "12.5" {
		t.Errorf("balance body = %+v", balanceBody)
	}
	saved, err := db.SubscriptionByID(balanceSub.ID)
	if err != nil || saved == nil {
		t.Fatalf("reload subscription: %v", err)
	}
	if saved.Balance == nil || *saved.Balance != 12.5 || saved.BalanceCurrency != "CNY" {
		t.Errorf("balance writeback = %v / %q", saved.Balance, saved.BalanceCurrency)
	}

	// Provider-level and subscription-level test connection run one query.
	for _, tc := range []struct {
		name string
		path string
		body string
	}{
		{"provider test connection", "/api/test-connection", `{"provider":"relay","credentials":{"token":"temp-token"}}`},
		{"subscription test connection", "/api/subscriptions/" + usageSub.ID + "/test-connection", `{"credentials":{"token":"temp-token"}}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(t, srv, http.MethodPost, tc.path, tc.body, session)
			if rec.Code != http.StatusOK {
				t.Fatalf("status = %d body = %q", rec.Code, rec.Body.String())
			}
			ok, message := decodeConnectionResult(t, rec.Body.Bytes())
			if !ok || message != "连接成功" {
				t.Errorf("result = (%v, %q), want (true, 连接成功)", ok, message)
			}
		})
	}
}

func TestProviderScriptQueryErrorsTimeoutAndMemory(t *testing.T) {
	t.Run("invalid usage result names the field", func(t *testing.T) {
		srv, session, db, cipher := newScriptRouter(t, nil)
		mustCreateScriptProvider(t, db, store.ProviderInput{
			ID: "relay", Name: "Relay",
			Script: `() => ({ fiveHour: null, weekly: null, monthly: null })`,
		})
		encrypted, _ := cipher.EncryptCredentials(map[string]string{"token": "k"})
		sub := seedSubscription(t, db, store.SubscriptionInput{
			Name: "周期", Category: "官方订阅", Provider: "relay",
			SubscriptionType: "recurring", BillingCycle: "monthly", Price: 10, Credentials: encrypted,
		})
		rec := request(t, srv, http.MethodGet, "/api/subscriptions/"+sub.ID+"/usage", "", session)
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "fiveHour") {
			t.Fatalf("status = %d body = %q, want 502 field error", rec.Code, rec.Body.String())
		}
	})

	t.Run("invalid balance result names the field", func(t *testing.T) {
		srv, session, db, cipher := newScriptRouter(t, nil)
		mustCreateScriptProvider(t, db, store.ProviderInput{
			ID: "relay", Name: "Relay",
			Script: `() => ({ isAvailable: true, balanceInfos: [{ currency: "USD" }] })`,
		})
		encrypted, _ := cipher.EncryptCredentials(map[string]string{"token": "k"})
		sub := seedSubscription(t, db, store.SubscriptionInput{
			Name: "按次", Category: "官方订阅", Provider: "relay",
			SubscriptionType: "one-time", Price: 10, Credentials: encrypted,
		})
		rec := request(t, srv, http.MethodGet, "/api/subscriptions/"+sub.ID+"/balance", "", session)
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "balanceInfos[0].available") {
			t.Fatalf("status = %d body = %q, want 502 field error", rec.Code, rec.Body.String())
		}
	})

	t.Run("script error returns 502 with message", func(t *testing.T) {
		srv, session, db, cipher := newScriptRouter(t, nil)
		mustCreateScriptProvider(t, db, store.ProviderInput{
			ID: "relay", Name: "Relay", Script: `() => { throw new Error("login failed"); }`,
		})
		encrypted, _ := cipher.EncryptCredentials(map[string]string{"token": "k"})
		sub := seedSubscription(t, db, store.SubscriptionInput{
			Name: "周期", Category: "官方订阅", Provider: "relay",
			SubscriptionType: "recurring", BillingCycle: "monthly", Price: 10, Credentials: encrypted,
		})
		rec := request(t, srv, http.MethodGet, "/api/subscriptions/"+sub.ID+"/usage", "", session)
		if rec.Code != http.StatusBadGateway || !strings.Contains(rec.Body.String(), "login failed") {
			t.Fatalf("status = %d body = %q, want 502 script error", rec.Code, rec.Body.String())
		}
	})

	t.Run("timeout kills child and returns 504", func(t *testing.T) {
		release := make(chan struct{})
		var once sync.Once
		closeRelease := func() { once.Do(func() { close(release) }) }
		slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-release:
			}
		}))
		t.Cleanup(func() {
			closeRelease()
			slow.Close()
		})
		srv, session, db, cipher := newScriptRouter(t, nil)
		mustCreateScriptProvider(t, db, store.ProviderInput{
			ID: "relay", Name: "Relay", ScriptTimeoutSeconds: 1,
			Config: map[string]string{"baseUrl": slow.URL},
			Script: `(http, kind, subscription, provider) => {
				http.request({ url: provider.config.baseUrl + "/slow" });
				return { fiveHour: { limit: "1", used: "0", remaining: "1", resetTime: null }, weekly: null, monthly: null };
			}`,
		})
		encrypted, _ := cipher.EncryptCredentials(map[string]string{"token": "k"})
		sub := seedSubscription(t, db, store.SubscriptionInput{
			Name: "周期", Category: "官方订阅", Provider: "relay",
			SubscriptionType: "recurring", BillingCycle: "monthly", Price: 10, Credentials: encrypted,
		})
		started := time.Now()
		rec := request(t, srv, http.MethodGet, "/api/subscriptions/"+sub.ID+"/usage", "", session)
		if rec.Code != http.StatusGatewayTimeout || !strings.Contains(strings.ToLower(rec.Body.String()), "timed out") {
			t.Fatalf("status = %d body = %q, want 504 timeout", rec.Code, rec.Body.String())
		}
		if elapsed := time.Since(started); elapsed > 6*time.Second {
			t.Errorf("timeout request took %s", elapsed)
		}
	})

	t.Run("memory limit kills child and returns clear error", func(t *testing.T) {
		srv, session, db, cipher := newScriptRouter(t, nil)
		mustCreateScriptProvider(t, db, store.ProviderInput{
			ID: "relay", Name: "Relay", ScriptMemoryMiB: 32,
			Script: `() => {
				const chunks = [];
				for (let i = 0; i < 96; i++) {
					const buf = new Uint8Array(1024 * 1024);
					buf.fill(1);
					chunks.push(buf);
				}
				return { fiveHour: { limit: String(chunks.length), used: "0", remaining: "0", resetTime: null }, weekly: null, monthly: null };
			}`,
		})
		encrypted, _ := cipher.EncryptCredentials(map[string]string{"token": "k"})
		sub := seedSubscription(t, db, store.SubscriptionInput{
			Name: "周期", Category: "官方订阅", Provider: "relay",
			SubscriptionType: "recurring", BillingCycle: "monthly", Price: 10, Credentials: encrypted,
		})
		rec := request(t, srv, http.MethodGet, "/api/subscriptions/"+sub.ID+"/usage", "", session)
		if rec.Code != http.StatusBadGateway || !strings.Contains(strings.ToLower(rec.Body.String()), "memory") {
			t.Fatalf("status = %d body = %q, want 502 memory error", rec.Code, rec.Body.String())
		}
	})
}

func TestProviderScriptDryRunRoute(t *testing.T) {
	site := newLoginSite(t)
	srv, session, db, _ := newScriptRouter(t, nil)
	mustCreateScriptProvider(t, db, store.ProviderInput{
		ID: "relay", Name: "Relay",
		Script: loginFetchScript,
		Config: map[string]string{"baseUrl": site.server.URL},
	})

	body := map[string]any{
		"kind":        "usage",
		"credentials": map[string]string{"token": "temporary-token"},
	}
	raw, _ := json.Marshal(body)
	rec := request(t, srv, http.MethodPost, "/api/providers/relay/script/dry-run", string(raw), session)
	if rec.Code != http.StatusOK {
		t.Fatalf("dry-run status = %d body = %q", rec.Code, rec.Body.String())
	}
	var response struct {
		Result map[string]any `json:"result"`
		Error  *string        `json:"error"`
		Logs   []string       `json:"logs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal dry-run: %v body=%q", err, rec.Body.String())
	}
	if response.Error != nil {
		t.Fatalf("dry-run error = %v", *response.Error)
	}
	if response.Result["provider"] != "relay" {
		t.Errorf("result provider = %v", response.Result["provider"])
	}
	fiveHour, _ := response.Result["fiveHour"].(map[string]any)
	if fiveHour["limit"] != "100" || fiveHour["remaining"] != "75" {
		t.Errorf("fiveHour = %#v", fiveHour)
	}
	if len(response.Logs) != 1 || response.Logs[0] != "normal-query-log" {
		t.Errorf("logs = %#v", response.Logs)
	}
	site.mu.Lock()
	if len(site.loginTokens) == 0 || site.loginTokens[0] != "temporary-token" {
		t.Errorf("site login tokens = %v, want temporary credential", site.loginTokens)
	}
	site.mu.Unlock()

	// Temporary credentials are never persisted as a subscription.
	subscriptions, err := db.Subscriptions()
	if err != nil {
		t.Fatalf("Subscriptions: %v", err)
	}
	if len(subscriptions) != 0 {
		t.Errorf("dry-run created %d subscription(s)", len(subscriptions))
	}

	// Script and config overrides let the editor test unsaved content; the
	// stored provider stays untouched.
	override := map[string]any{
		"kind":        "usage",
		"credentials": map[string]string{"token": "temp"},
		"script":      `(http, kind, subscription, provider) => ({ weekly: { limit: "override", used: "0", remaining: "override", resetTime: null }, fiveHour: null, monthly: null })`,
		"config":      map[string]string{"baseUrl": site.server.URL},
	}
	overrideRaw, _ := json.Marshal(override)
	overrideRec := request(t, srv, http.MethodPost, "/api/providers/relay/script/dry-run", string(overrideRaw), session)
	if overrideRec.Code != http.StatusOK {
		t.Fatalf("override dry-run status = %d body = %q", overrideRec.Code, overrideRec.Body.String())
	}
	var overrideResponse struct {
		Result map[string]any `json:"result"`
		Error  *string        `json:"error"`
	}
	if err := json.Unmarshal(overrideRec.Body.Bytes(), &overrideResponse); err != nil {
		t.Fatalf("unmarshal override: %v", err)
	}
	if overrideResponse.Error != nil {
		t.Fatalf("override error = %v", *overrideResponse.Error)
	}
	weekly, _ := overrideResponse.Result["weekly"].(map[string]any)
	if weekly["limit"] != "override" {
		t.Errorf("override weekly = %#v", weekly)
	}
	stored, _ := db.ProviderByID("relay")
	if stored.Script != loginFetchScript {
		t.Error("dry-run override mutated stored script")
	}

	// Runtime errors (including invalid output) come back in the error field
	// with any console logs and a null result.
	bad := map[string]any{
		"kind":   "usage",
		"script": `() => { console.log("about to fail"); return { fiveHour: null, weekly: null, monthly: null }; }`,
	}
	badRaw, _ := json.Marshal(bad)
	badRec := request(t, srv, http.MethodPost, "/api/providers/relay/script/dry-run", string(badRaw), session)
	if badRec.Code != http.StatusOK {
		t.Fatalf("bad dry-run status = %d body = %q", badRec.Code, badRec.Body.String())
	}
	var badResponse struct {
		Result any      `json:"result"`
		Error  *string  `json:"error"`
		Logs   []string `json:"logs"`
	}
	if err := json.Unmarshal(badRec.Body.Bytes(), &badResponse); err != nil {
		t.Fatalf("unmarshal bad dry-run: %v", err)
	}
	if badResponse.Result != nil || badResponse.Error == nil || !strings.Contains(*badResponse.Error, "fiveHour") {
		t.Errorf("bad dry-run response = %+v", badResponse)
	}
	if len(badResponse.Logs) != 1 || badResponse.Logs[0] != "about to fail" {
		t.Errorf("bad dry-run logs = %#v", badResponse.Logs)
	}

	// Dry-run allows empty credentials and rejects bad requests.
	anonymous := `(http, kind, subscription, provider) => ({ fiveHour: { limit: Object.keys(subscription.credentials).length === 0 ? "empty" : "full", used: "0", remaining: "0", resetTime: null }, weekly: null, monthly: null })`
	anonymousRaw, _ := json.Marshal(map[string]any{"kind": "usage", "script": anonymous})
	anonymousRec := request(t, srv, http.MethodPost, "/api/providers/relay/script/dry-run", string(anonymousRaw), session)
	if anonymousRec.Code != http.StatusOK || !strings.Contains(anonymousRec.Body.String(), `"empty"`) {
		t.Errorf("empty credentials dry-run status = %d body = %q", anonymousRec.Code, anonymousRec.Body.String())
	}

	for _, tc := range []struct {
		name       string
		path       string
		body       string
		wantStatus int
		wantText   string
	}{
		{"invalid kind", "/api/providers/relay/script/dry-run", `{"kind":"models"}`, http.StatusBadRequest, "kind"},
		{"invalid json", "/api/providers/relay/script/dry-run", `{`, http.StatusBadRequest, "Invalid JSON"},
		{"unknown provider", "/api/providers/missing/script/dry-run", `{"kind":"usage"}`, http.StatusNotFound, "Provider not found"},
		{"invalid config", "/api/providers/relay/script/dry-run", `{"kind":"usage","config":{"baseUrl":1}}`, http.StatusBadRequest, "config"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(t, srv, http.MethodPost, tc.path, tc.body, session)
			if rec.Code != tc.wantStatus || !strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(tc.wantText)) {
				t.Errorf("status = %d body = %q, want %d containing %q", rec.Code, rec.Body.String(), tc.wantStatus, tc.wantText)
			}
		})
	}
}

func TestProviderScriptDryRunWithoutSavedProvider(t *testing.T) {
	site := newLoginSite(t)
	srv, session, db, _ := newScriptRouter(t, nil)
	beforeProviders, err := db.Providers()
	if err != nil {
		t.Fatalf("Providers: %v", err)
	}
	beforeSubscriptions, err := db.Subscriptions()
	if err != nil {
		t.Fatalf("Subscriptions: %v", err)
	}

	scriptText := `(http, kind, subscription, provider) => {
		console.log("unsaved-log");
		const login = http.request({
			method: "POST",
			url: provider.config.baseUrl + "/login",
			headers: { "content-type": "application/json" },
			body: JSON.stringify({ token: subscription.credentials.token }),
		});
		const cookies = login.headers["set-cookie"] || [];
		const cookie = cookies.map((item) => item.split(";")[0]).join("; ");
		const response = http.request({ method: "GET", url: provider.config.baseUrl + "/usage", headers: { cookie: cookie } });
		const data = JSON.parse(response.body);
		return {
			fiveHour: {
				limit: provider.id + ":" + provider.name + ":" + provider.website + ":" + subscription.credentials.token,
				used: String(data.used),
				remaining: String(data.limit - data.used),
				resetTime: data.resetTime,
			},
			weekly: null,
			monthly: null,
		};
	}`

	body := map[string]any{
		"kind":                 "usage",
		"credentials":          map[string]string{"token": "temporary-token"},
		"script":               scriptText,
		"config":               map[string]string{"baseUrl": site.server.URL},
		"scriptTimeoutSeconds": 15,
		"scriptMemoryMiB":      48,
		"provider": map[string]any{
			"id":      "unsaved",
			"name":    "未保存",
			"website": "https://unsaved.example.com",
		},
	}
	raw, _ := json.Marshal(body)
	rec := request(t, srv, http.MethodPost, "/api/providers/script/dry-run", string(raw), session)
	if rec.Code != http.StatusOK {
		t.Fatalf("dry-run status = %d body = %q", rec.Code, rec.Body.String())
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	var response struct {
		Result map[string]any `json:"result"`
		Error  *string        `json:"error"`
		Logs   []string       `json:"logs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &response); err != nil {
		t.Fatalf("unmarshal dry-run: %v body=%q", err, rec.Body.String())
	}
	if response.Error != nil {
		t.Fatalf("dry-run error = %v", *response.Error)
	}
	if response.Result["provider"] != "unsaved" {
		t.Errorf("result provider = %v", response.Result["provider"])
	}
	fiveHour, _ := response.Result["fiveHour"].(map[string]any)
	if fiveHour["limit"] != "unsaved:未保存:https://unsaved.example.com:temporary-token" || fiveHour["used"] != "25" {
		t.Errorf("fiveHour = %#v", fiveHour)
	}
	if len(response.Logs) != 1 || response.Logs[0] != "unsaved-log" {
		t.Errorf("logs = %#v", response.Logs)
	}
	site.mu.Lock()
	if len(site.loginTokens) == 0 || site.loginTokens[0] != "temporary-token" {
		t.Errorf("site login tokens = %v, want temporary credential", site.loginTokens)
	}
	site.mu.Unlock()

	invalidCases := []struct {
		name string
		body string
		want string
	}{
		{"invalid script syntax", `{"kind":"usage","script":"(http) => {"}`, "syntax"},
		{"script too long", `{"kind":"usage","script":"` + strings.Repeat("a", providers.MaxScriptBytes+1) + `"}`, "exceeds"},
		{"timeout out of bounds", `{"kind":"usage","script":"() => ({})","scriptTimeoutSeconds":301}`, "scriptTimeoutSeconds"},
		{"memory out of bounds", `{"kind":"usage","script":"() => ({})","scriptMemoryMiB":8}`, "scriptMemoryMiB"},
		{"invalid config", `{"kind":"usage","script":"() => ({})","config":{" ": "x"}}`, "config"},
		{"script non-string", `{"kind":"usage","script":42}`, "script"},
		{"config non-string", `{"kind":"usage","script":"() => ({})","config":{"baseUrl":1}}`, "config"},
		{"invalid kind", `{"kind":"models","script":"() => ({})"}`, "kind"},
		{"invalid credentials", `{"kind":"usage","script":"() => ({})","credentials":{"token":1}}`, "Credentials"},
	}
	for _, tc := range invalidCases {
		t.Run(tc.name, func(t *testing.T) {
			rec := request(t, srv, http.MethodPost, "/api/providers/script/dry-run", tc.body, session)
			if rec.Code != http.StatusBadRequest ||
				!strings.Contains(strings.ToLower(rec.Body.String()), strings.ToLower(tc.want)) {
				t.Errorf("status = %d body = %q, want 400 containing %q", rec.Code, rec.Body.String(), tc.want)
			}
		})
	}

	afterProviders, err := db.Providers()
	if err != nil {
		t.Fatalf("Providers after dry-run: %v", err)
	}
	if len(afterProviders) != len(beforeProviders) {
		t.Errorf("provider count = %d, want %d", len(afterProviders), len(beforeProviders))
	}
	if _, ok := db.ProviderByID("unsaved"); ok {
		t.Error("provider-less dry-run persisted provider unsaved")
	}
	afterSubscriptions, err := db.Subscriptions()
	if err != nil {
		t.Fatalf("Subscriptions after dry-run: %v", err)
	}
	if len(afterSubscriptions) != len(beforeSubscriptions) {
		t.Errorf("subscription count = %d, want %d", len(afterSubscriptions), len(beforeSubscriptions))
	}
}

func TestProviderScriptConcurrencyLimitAcrossRoutes(t *testing.T) {
	var mu sync.Mutex
	active, maxActive, total := 0, 0, 0
	release := make(chan struct{})
	var once sync.Once
	closeRelease := func() { once.Do(func() { close(release) }) }
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		active++
		total++
		if active > maxActive {
			maxActive = active
		}
		mu.Unlock()
		<-release
		mu.Lock()
		active--
		mu.Unlock()
		_, _ = w.Write([]byte(`{"limit":10,"used":1,"resetTime":"2099-01-01T00:00:00Z"}`))
	}))
	t.Cleanup(func() {
		closeRelease()
		site.Close()
	})

	runtime := script.New(script.WithConcurrency(1))
	srv, session, db, cipher := newScriptRouter(t, runtime)
	mustCreateScriptProvider(t, db, store.ProviderInput{
		ID: "relay", Name: "Relay",
		Script: `(http, kind, subscription, provider) => {
			const r = http.request({ url: provider.config.baseUrl + "/wait" });
			const d = JSON.parse(r.body);
			return { fiveHour: { limit: d.limit, used: d.used, remaining: d.limit - d.used, resetTime: d.resetTime }, weekly: null, monthly: null };
		}`,
		Config: map[string]string{"baseUrl": site.URL},
	})
	encrypted, _ := cipher.EncryptCredentials(map[string]string{"token": "k"})
	subIDs := make([]string, 2)
	for i := range subIDs {
		sub := seedSubscription(t, db, store.SubscriptionInput{
			Name: fmt.Sprintf("订阅 %d", i), Category: "官方订阅", Provider: "relay",
			SubscriptionType: "recurring", BillingCycle: "monthly", Price: 10, Credentials: encrypted,
		})
		subIDs[i] = sub.ID
	}

	type outcome struct {
		status int
		body   string
	}
	results := make(chan outcome, 2)
	for _, id := range subIDs {
		id := id
		go func() {
			rec := request(t, srv, http.MethodGet, "/api/subscriptions/"+id+"/usage", "", session)
			results <- outcome{status: rec.Code, body: rec.Body.String()}
		}()
	}

	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		current := active
		mu.Unlock()
		if current == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("active requests = %d, want 1", current)
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	if active != 1 || total != 1 {
		t.Errorf("active=%d total=%d while gate closed, want 1/1", active, total)
	}
	mu.Unlock()
	closeRelease()

	for i := 0; i < 2; i++ {
		select {
		case result := <-results:
			if result.status != http.StatusOK {
				t.Errorf("usage status = %d body = %q", result.status, result.body)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for concurrent usage requests")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if maxActive > 1 {
		t.Errorf("max active scripts = %d, want 1", maxActive)
	}
	if total != 2 {
		t.Errorf("total requests = %d, want 2", total)
	}
}
