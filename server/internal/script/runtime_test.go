package script

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"
)

func staticUsageRequest(script string) RunRequest {
	return RunRequest{
		Script: script,
		Kind:   "usage",
		Subscription: SubscriptionInput{
			ID: "sub-1", Name: "我的订阅", Provider: "relay", ProviderCustom: "",
			SubscriptionType: "recurring", PlanID: "pro",
			Credentials: map[string]string{"token": "secret-token"},
		},
		Provider: ProviderInput{
			ID: "relay", Name: "Relay", Website: "https://relay.example.com",
			Config: map[string]string{"baseUrl": "http://127.0.0.1"},
		},
		Timeout:   10 * time.Second,
		MemoryMiB: 64,
	}
}

func TestRunLoginFlowWithCookieHandling(t *testing.T) {
	var loginBody string
	var gotCookie string
	var loginMu sync.Mutex
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/login":
			if r.Method != http.MethodPost {
				t.Errorf("login method = %s, want POST", r.Method)
			}
			raw, _ := io.ReadAll(r.Body)
			loginMu.Lock()
			loginBody = string(raw)
			loginMu.Unlock()
			w.Header().Add("Set-Cookie", "session=abc123; Path=/; HttpOnly")
			w.Header().Add("Set-Cookie", "theme=dark; Path=/")
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"ok":true}`))
		case "/usage":
			loginMu.Lock()
			gotCookie = r.Header.Get("Cookie")
			loginMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"limit":100,"used":25,"resetTime":"2099-01-01T00:00:00Z"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)

	script := `(http, kind, subscription, provider) => {
		const login = http.request({
			method: "POST",
			url: provider.config.baseUrl + "/login",
			headers: { "content-type": "application/json" },
			body: JSON.stringify({ user: subscription.credentials.token }),
		});
		console.log("login " + login.status);
		if (!Array.isArray(login.headers["set-cookie"]) || login.headers["set-cookie"].length !== 2) {
			throw new Error("set-cookie must be an array");
		}
		if (typeof login.headers["content-type"] !== "string") {
			throw new Error("headers must be lowercase strings");
		}
		const cookie = login.headers["set-cookie"].map((item) => item.split(";")[0]).join("; ");
		const response = http.request({
			method: "GET",
			url: provider.config.baseUrl + "/usage",
			headers: { cookie: cookie },
		});
		const data = JSON.parse(response.body);
		return {
			provider: "evil",
			fiveHour: {
				limit: data.limit,
				used: data.used,
				remaining: data.limit - data.used,
				resetTime: data.resetTime,
			},
			weekly: null,
			monthly: null,
		};
	}`
	req := staticUsageRequest(script)
	req.Provider.Config["baseUrl"] = site.URL
	result, err := New().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Usage == nil {
		t.Fatal("usage result = nil")
	}
	if result.Usage.Provider != "relay" {
		t.Errorf("provider = %q, want host-filled relay", result.Usage.Provider)
	}
	if result.Usage.FiveHour == nil || result.Usage.FiveHour.Limit != "100" ||
		result.Usage.FiveHour.Used != "25" || result.Usage.FiveHour.Remaining != "75" ||
		result.Usage.FiveHour.ResetTime == nil || *result.Usage.FiveHour.ResetTime != "2099-01-01T00:00:00Z" {
		t.Errorf("fiveHour = %+v", result.Usage.FiveHour)
	}
	if gotCookie != "session=abc123; theme=dark" {
		t.Errorf("cookie header = %q", gotCookie)
	}
	if !strings.Contains(loginBody, "secret-token") {
		t.Errorf("login body = %q, want credential token", loginBody)
	}
	if len(result.Logs) != 1 || result.Logs[0] != "login 200" {
		t.Errorf("logs = %#v, want [login 200]", result.Logs)
	}
}

func TestRunPassesInputsAndRestrictsGlobals(t *testing.T) {
	script := `(http, kind, subscription, provider) => {
		if (typeof require !== "undefined" || typeof process !== "undefined" ||
			typeof module !== "undefined" || typeof setTimeout !== "undefined" ||
			typeof fetch !== "undefined") {
			throw new Error("unexpected global available");
		}
		if (Object.keys(http).join(",") !== "request") {
			throw new Error("http must expose only request");
		}
		const parts = [
			kind,
			subscription.id, subscription.name, subscription.provider, subscription.providerCustom,
			subscription.subscriptionType, subscription.planId, subscription.credentials.token,
			provider.id, provider.name, provider.website, provider.config.baseUrl, provider.config.region,
		].join("|");
		console.log(parts);
		return { fiveHour: { limit: parts, used: "0", remaining: "0", resetTime: null }, weekly: null, monthly: null };
	}`
	req := staticUsageRequest(script)
	req.Subscription.ProviderCustom = "custom-name"
	req.Provider.Config["baseUrl"] = "https://relay.example.com"
	req.Provider.Config["region"] = "cn"
	result, err := New().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	want := "usage|sub-1|我的订阅|relay|custom-name|recurring|pro|secret-token|relay|Relay|https://relay.example.com|https://relay.example.com|cn"
	if got := result.Usage.FiveHour.Limit; got != want {
		t.Errorf("limit payload = %q, want %q", got, want)
	}
	if len(result.Logs) != 1 || result.Logs[0] != want {
		t.Errorf("logs = %#v", result.Logs)
	}
}

func TestRunBalanceResult(t *testing.T) {
	script := `(http, kind, subscription, provider) => ({
		isAvailable: true,
		balanceInfos: [{ currency: "CNY", available: 12.5, total: 20, toppedUp: 10, granted: null, used: 7.5, frozen: 0 }],
	})`
	req := staticUsageRequest(script)
	req.Kind = "balance"
	req.Subscription.SubscriptionType = "one-time"
	result, err := New().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Balance == nil || result.Balance.Provider != "relay" || !result.Balance.IsAvailable {
		t.Fatalf("balance result = %+v", result.Balance)
	}
	info := result.Balance.BalanceInfos[0]
	if info.Currency != "CNY" || info.Available != "12.5" || info.Total == nil || *info.Total != "20" {
		t.Errorf("balance info = %+v", info)
	}
}

func TestRunRejectsInvalidScriptAndResults(t *testing.T) {
	cases := []struct {
		name         string
		script       string
		wantContains string
	}{
		{"empty script", "", "not configured"},
		{"syntax error", `(http) => { return`, "syntax"},
		{"not a function", `42`, "must evaluate to a function"},
		{"throws", `(http) => { throw new Error("boom"); }`, "boom"},
		{"usage missing window", `() => ({ fiveHour: null, weekly: null, monthly: null })`, "fiveHour"},
		{"usage bad field", `() => ({ fiveHour: { limit: "1", used: true, remaining: "1" }, weekly: null, monthly: null })`, "fiveHour.used"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := staticUsageRequest(tc.script)
			_, err := New().Run(context.Background(), req)
			if err == nil || !strings.Contains(strings.ToLower(err.Error()), strings.ToLower(tc.wantContains)) {
				t.Fatalf("Run error = %v, want substring %q", err, tc.wantContains)
			}
		})
	}

	t.Run("balance invalid field", func(t *testing.T) {
		req := staticUsageRequest(`() => ({ isAvailable: true, balanceInfos: [{ currency: "USD" }] })`)
		req.Kind = "balance"
		_, err := New().Run(context.Background(), req)
		if err == nil || !strings.Contains(err.Error(), "balanceInfos[0].available") {
			t.Fatalf("Run error = %v, want field path", err)
		}
	})
}

func TestRunDoesNotFollowRedirects(t *testing.T) {
	var followed int
	var mu sync.Mutex
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/start":
			w.Header().Set("Location", "/target")
			w.Header().Add("Set-Cookie", "a=1; Path=/")
			w.WriteHeader(http.StatusFound)
		case "/target":
			mu.Lock()
			followed++
			mu.Unlock()
			w.WriteHeader(http.StatusOK)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(site.Close)

	script := `(http, kind, subscription, provider) => {
		const r = http.request({ url: provider.config.baseUrl + "/start" });
		if (r.status !== 302) throw new Error("status " + r.status);
		if (r.headers["location"] !== "/target") throw new Error("location missing");
		if (!Array.isArray(r.headers["set-cookie"])) throw new Error("set-cookie not array");
		return { fiveHour: { limit: String(r.status), used: "0", remaining: "0", resetTime: null }, weekly: null, monthly: null };
	}`
	req := staticUsageRequest(script)
	req.Provider.Config["baseUrl"] = site.URL
	result, err := New().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Usage.FiveHour.Limit != "302" {
		t.Errorf("limit = %q, want 302", result.Usage.FiveHour.Limit)
	}
	mu.Lock()
	defer mu.Unlock()
	if followed != 0 {
		t.Errorf("redirect target requested %d times, want 0", followed)
	}
}

func bodySizeSite(t *testing.T, size int) *httptest.Server {
	t.Helper()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		chunk := []byte(strings.Repeat("x", 64*1024))
		remaining := size
		for remaining > 0 {
			n := len(chunk)
			if remaining < n {
				n = remaining
			}
			if _, err := w.Write(chunk[:n]); err != nil {
				return
			}
			remaining -= n
		}
	}))
	t.Cleanup(site.Close)
	return site
}

func TestRunAcceptsResponseBodyJustUnderCapUnderDefaultMemoryLimit(t *testing.T) {
	bodySize := maxResponseBodyBytes() - 1
	site := bodySizeSite(t, bodySize)
	script := `(http, kind, subscription, provider) => {
		const r = http.request({ url: provider.config.baseUrl + "/near-cap" });
		return {
			fiveHour: { limit: String(r.body.length), used: "0", remaining: "0", resetTime: null },
			weekly: null,
			monthly: null,
		};
	}`
	req := staticUsageRequest(script)
	req.Provider.Config["baseUrl"] = site.URL
	req.MemoryMiB = 0 // default 64 MiB
	req.Timeout = 30 * time.Second
	result, err := New().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run error = %v, want near-cap body success", err)
	}
	if result.Usage == nil || result.Usage.FiveHour == nil || result.Usage.FiveHour.Limit != fmt.Sprint(bodySize) {
		t.Fatalf("usage result = %+v, want body length %d", result.Usage, bodySize)
	}
}

func TestRunRejectsOversizedResponseBody(t *testing.T) {
	site := bodySizeSite(t, maxResponseBodyBytes()+1)

	script := `(http, kind, subscription, provider) => {
		http.request({ url: provider.config.baseUrl + "/big" });
		return { fiveHour: { limit: "1", used: "0", remaining: "1", resetTime: null }, weekly: null, monthly: null };
	}`
	req := staticUsageRequest(script)
	req.Provider.Config["baseUrl"] = site.URL
	req.MemoryMiB = 0 // default 64 MiB
	req.Timeout = 30 * time.Second
	_, err := New().Run(context.Background(), req)
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "response body exceeds") {
		t.Fatalf("Run error = %v, want response body limit error", err)
	}
	var memoryErr *MemoryLimitError
	if errors.As(err, &memoryErr) {
		t.Fatalf("Run error = %v, must be body-limit error, not memory-limit", err)
	}
}

func maxResponseBodyBytes() int { return 8 * 1024 * 1024 }

func TestRunTimeoutKillsChild(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	closeRelease := func() { once.Do(func() { close(release) }) }
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() {
		closeRelease()
		site.Close()
	})

	script := `(http, kind, subscription, provider) => {
		http.request({ url: provider.config.baseUrl + "/slow" });
		return { fiveHour: { limit: "1", used: "0", remaining: "1", resetTime: null }, weekly: null, monthly: null };
	}`
	req := staticUsageRequest(script)
	req.Provider.Config["baseUrl"] = site.URL
	req.Timeout = 300 * time.Millisecond
	started := time.Now()
	_, err := New().Run(context.Background(), req)
	if err == nil {
		t.Fatal("Run succeeded, want timeout error")
	}
	var timeoutErr *TimeoutError
	if !errors.As(err, &timeoutErr) {
		t.Fatalf("error = %T %v, want *TimeoutError", err, err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "timed out") {
		t.Errorf("error = %q, want timed out message", err)
	}
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Errorf("timeout took %s, want under 5s", elapsed)
	}
}

func TestRunMemoryLimitKillsChild(t *testing.T) {
	// Bounded script: 96 * 1 MiB is about 3x the 32 MiB test limit and then
	// returns normally, so a broken limit fails the test without exhausting
	// host memory.
	script := `(http, kind, subscription, provider) => {
		const chunks = [];
		for (let i = 0; i < 96; i++) {
			const buf = new Uint8Array(1024 * 1024);
			buf.fill(1);
			chunks.push(buf);
		}
		return { fiveHour: { limit: String(chunks.length), used: "0", remaining: "0", resetTime: null }, weekly: null, monthly: null };
	}`
	req := staticUsageRequest(script)
	req.Timeout = 20 * time.Second
	req.MemoryMiB = 32
	_, err := New().Run(context.Background(), req)
	if err == nil {
		t.Fatal("Run succeeded, want memory limit error")
	}
	var memoryErr *MemoryLimitError
	if !errors.As(err, &memoryErr) {
		t.Fatalf("error = %T %v, want *MemoryLimitError", err, err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "memory") {
		t.Errorf("error = %q, want memory message", err)
	}
}

func TestRunDefaultMemoryLimitKillsChild(t *testing.T) {
	// Bounded script: 192 * 1 MiB is about 3x the default 64 MiB limit and then
	// returns normally, so a broken default limit fails the test without
	// exhausting host memory.
	script := `(http, kind, subscription, provider) => {
		const chunks = [];
		for (let i = 0; i < 192; i++) {
			const buf = new Uint8Array(1024 * 1024);
			buf.fill(1);
			chunks.push(buf);
		}
		return { fiveHour: { limit: String(chunks.length), used: "0", remaining: "0", resetTime: null }, weekly: null, monthly: null };
	}`
	req := staticUsageRequest(script)
	req.Timeout = 30 * time.Second
	req.MemoryMiB = 0 // default 64 MiB
	_, err := New().Run(context.Background(), req)
	if err == nil {
		t.Fatal("Run succeeded, want memory limit error")
	}
	var memoryErr *MemoryLimitError
	if !errors.As(err, &memoryErr) {
		t.Fatalf("error = %T %v, want *MemoryLimitError", err, err)
	}
	if !strings.Contains(strings.ToLower(err.Error()), "memory") {
		t.Errorf("error = %q, want memory message", err)
	}
}

func TestRunConcurrencyLimitQueues(t *testing.T) {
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
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(func() {
		closeRelease()
		site.Close()
	})

	script := `(http, kind, subscription, provider) => {
		http.request({ url: provider.config.baseUrl + "/wait" });
		return { fiveHour: { limit: "1", used: "0", remaining: "1", resetTime: null }, weekly: null, monthly: null };
	}`
	runtime := New() // default concurrency is 2
	results := make(chan error, 3)
	for i := 0; i < 3; i++ {
		req := staticUsageRequest(script)
		req.Provider.Config["baseUrl"] = site.URL
		req.Timeout = 10 * time.Second
		go func() {
			_, err := runtime.Run(context.Background(), req)
			results <- err
		}()
	}

	// Wait until two scripts are in flight, then verify the third is queued.
	deadline := time.Now().Add(5 * time.Second)
	for {
		mu.Lock()
		current := active
		mu.Unlock()
		if current == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("active scripts = %d, want 2", current)
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(150 * time.Millisecond)
	mu.Lock()
	if active != 2 || total != 2 {
		t.Errorf("active=%d total=%d while gate closed, want 2/2", active, total)
	}
	mu.Unlock()
	closeRelease()

	for i := 0; i < 3; i++ {
		select {
		case err := <-results:
			if err != nil {
				t.Errorf("Run error: %v", err)
			}
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for queued script")
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if maxActive > 2 {
		t.Errorf("max active scripts = %d, want <= 2", maxActive)
	}
	if total != 3 {
		t.Errorf("total requests = %d, want 3", total)
	}
}

func TestProxyEnvOnlyForwardsProxyVariables(t *testing.T) {
	environ := []string{
		"PATH=/usr/bin",
		"SCRIPT_TEST_SECRET=top-secret",
		"HTTP_PROXY=http://proxy:8080",
		"https_proxy=http://secure-proxy:8080",
		"NO_PROXY=localhost,127.0.0.1",
		"ALL_PROXY=socks5://proxy:1080",
		"UNRELATED=1",
	}
	got := proxyEnv(environ)
	want := map[string]bool{
		"HTTP_PROXY=http://proxy:8080":         true,
		"https_proxy=http://secure-proxy:8080": true,
		"NO_PROXY=localhost,127.0.0.1":         true,
		"ALL_PROXY=socks5://proxy:1080":        true,
	}
	if len(got) != len(want) {
		t.Fatalf("proxyEnv = %v, want %d entries", got, len(want))
	}
	for _, entry := range got {
		if !want[entry] {
			t.Errorf("unexpected proxy env entry %q", entry)
		}
	}
}

func TestRunHTTPRequestUsesProxyEnvironment(t *testing.T) {
	var mu sync.Mutex
	var proxyHost string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		proxyHost = r.Host
		mu.Unlock()
		_, _ = w.Write([]byte("42"))
	}))
	t.Cleanup(proxy.Close)

	for _, key := range []string{"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy"} {
		t.Setenv(key, "")
	}
	t.Setenv("HTTP_PROXY", proxy.URL)
	t.Setenv("http_proxy", proxy.URL)
	t.Setenv("SCRIPT_TEST_SECRET", "top-secret")

	script := `(http, kind, subscription, provider) => {
		const r = http.request({ url: "http://relay.invalid/limit" });
		if (typeof process !== "undefined" || typeof require !== "undefined") throw new Error("env access available");
		return { fiveHour: { limit: r.body, used: "0", remaining: r.body, resetTime: null }, weekly: null, monthly: null };
	}`
	req := staticUsageRequest(script)
	req.Timeout = 10 * time.Second
	result, err := New().Run(context.Background(), req)
	if err != nil {
		t.Fatalf("Run via proxy: %v", err)
	}
	if result.Usage.FiveHour.Limit != "42" {
		t.Errorf("limit = %q, want 42 via proxy", result.Usage.FiveHour.Limit)
	}
	mu.Lock()
	defer mu.Unlock()
	if proxyHost != "relay.invalid" {
		t.Errorf("proxy host = %q, want relay.invalid", proxyHost)
	}
}

func TestRunQueuedRespectsContextCancellation(t *testing.T) {
	// Occupies the only slot with a long sleep-free blocked HTTP request.
	release := make(chan struct{})
	var once sync.Once
	closeRelease := func() { once.Do(func() { close(release) }) }
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() {
		closeRelease()
		site.Close()
	})
	script := `(http, kind, subscription, provider) => {
		http.request({ url: provider.config.baseUrl + "/slow" });
		return { fiveHour: { limit: "1", used: "0", remaining: "1", resetTime: null }, weekly: null, monthly: null };
	}`
	runtime := New(WithConcurrency(1))
	firstReq := staticUsageRequest(script)
	firstReq.Provider.Config["baseUrl"] = site.URL
	firstReq.Timeout = 5 * time.Second
	firstDone := make(chan error, 1)
	go func() {
		_, err := runtime.Run(context.Background(), firstReq)
		firstDone <- err
	}()
	time.Sleep(150 * time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	secondReq := firstReq
	started := time.Now()
	_, err := runtime.Run(ctx, secondReq)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("queued Run error = %v, want context.Canceled", err)
	}
	if time.Since(started) > time.Second {
		t.Errorf("canceled queued Run took %s", time.Since(started))
	}
	closeRelease()
	select {
	case <-firstDone:
	case <-time.After(5 * time.Second):
		t.Fatal("first Run did not finish")
	}
}

func TestChildProtocolResponseJSON(t *testing.T) {
	// Run the real hidden subcommand in a separate process: the stdout channel
	// carries only the framed result and stderr frames keep console output
	// separate. Spawning also keeps this test's child rlimit out of the test
	// process (lowering RLIMIT_DATA in-process would affect later runs/tests).
	req := staticUsageRequest(`(http, kind, subscription, provider) => {
		console.log("hello");
		return { fiveHour: { limit: "1", used: "0", remaining: "1", resetTime: null }, weekly: null, monthly: null };
	}`)
	var stdout, stderr strings.Builder
	input, err := json.Marshal(childRequest{
		Script: req.Script, Kind: req.Kind, Subscription: req.Subscription,
		Provider: req.Provider, DeadlineMs: time.Now().Add(5 * time.Second).UnixMilli(),
	})
	if err != nil {
		t.Fatalf("marshal child request: %v", err)
	}
	executable, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "script-run", "64")
	cmd.Stdin = strings.NewReader(string(input))
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	cmd.Env = []string{}
	if err := cmd.Run(); err != nil {
		t.Fatalf("script-run child failed: %v stderr=%q stdout=%q", err, stderr.String(), stdout.String())
	}
	var response childResponse
	if err := json.Unmarshal([]byte(stdout.String()), &response); err != nil {
		t.Fatalf("stdout is not child response JSON: %v (stdout=%q)", err, stdout.String())
	}
	if !response.OK || response.Error != "" {
		t.Fatalf("child response = %+v", response)
	}
	if !strings.Contains(stderr.String(), `"console":"hello"`) {
		t.Errorf("stderr = %q, want console frame", stderr.String())
	}
	if strings.Contains(stdout.String(), "hello") {
		t.Errorf("console output leaked into stdout: %q", stdout.String())
	}
}

func TestProviderErrorMessageFormatting(t *testing.T) {
	// Small sanity check that error values include the field/limit context
	// callers surface to the UI.
	if got := (&TimeoutError{Duration: 2 * time.Second}).Error(); !strings.Contains(got, "2s") {
		t.Errorf("TimeoutError = %q", got)
	}
	if got := (&MemoryLimitError{LimitMiB: 32}).Error(); !strings.Contains(got, "32") {
		t.Errorf("MemoryLimitError = %q", got)
	}
}
