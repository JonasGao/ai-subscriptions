package script

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dop251/goja"

	"ai-subscriptions/internal/providers"
)

// runChild is the hidden `script-run` process entry point. It is called with
// the arguments after `script-run` (the memory limit in MiB) and returns the
// process exit code.
func runChild(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	memoryMiB := providers.DefaultScriptMemoryMiB
	if len(args) > 0 {
		if parsed, err := strconv.Atoi(strings.TrimSpace(args[0])); err == nil {
			memoryMiB = parsed
		}
	}
	// First action: install the hard memory limit before reading or evaluating
	// anything from the script.
	if err := applyMemoryLimit(memoryMiB); err != nil {
		writeChildResponse(stdout, childResponse{OK: false, Error: err.Error()})
		return 1
	}

	input, err := io.ReadAll(io.LimitReader(stdin, 4*1024*1024))
	if err != nil {
		writeChildResponse(stdout, childResponse{OK: false, Error: fmt.Sprintf("Read script input: %v", err)})
		return 1
	}
	var req childRequest
	if err := json.Unmarshal(input, &req); err != nil {
		writeChildResponse(stdout, childResponse{OK: false, Error: fmt.Sprintf("Invalid script input: %v", err)})
		return 1
	}
	if strings.TrimSpace(req.Script) == "" {
		writeChildResponse(stdout, childResponse{OK: false, Error: "Script is not configured"})
		return 0
	}
	if req.Kind != "usage" && req.Kind != "balance" {
		writeChildResponse(stdout, childResponse{OK: false, Error: fmt.Sprintf("Invalid script kind %q", req.Kind)})
		return 0
	}

	deadline := time.UnixMilli(req.DeadlineMs)
	if req.DeadlineMs <= 0 {
		deadline = time.Now().Add(time.Duration(providers.DefaultScriptTimeoutSeconds) * time.Second)
	}

	vm := goja.New()
	if err := installConsole(vm, stderr); err != nil {
		writeChildResponse(stdout, childResponse{OK: false, Error: fmt.Sprintf("Set up console: %v", err)})
		return 0
	}

	program, err := goja.Compile("script.js", req.Script, false)
	if err != nil {
		writeChildResponse(stdout, childResponse{OK: false, Error: fmt.Sprintf("Script syntax error: %v", err)})
		return 0
	}
	value, err := vm.RunProgram(program)
	if err != nil {
		writeChildResponse(stdout, childResponse{OK: false, Error: fmt.Sprintf("Script error: %v", err)})
		return 0
	}
	function, ok := goja.AssertFunction(value)
	if !ok {
		writeChildResponse(stdout, childResponse{OK: false, Error: "Script must evaluate to a function"})
		return 0
	}

	client := newScriptHTTPClient()
	defer client.CloseIdleConnections()
	httpObject := newHTTPObject(vm, client, deadline)
	subscriptionObject := newSubscriptionObject(vm, normalizeSubscriptionInput(req.Subscription))
	providerObject := newProviderObject(vm, normalizeProviderInput(req.Provider))

	result, err := function(
		goja.Undefined(),
		httpObject,
		vm.ToValue(req.Kind),
		subscriptionObject,
		providerObject,
	)
	if err != nil {
		writeChildResponse(stdout, childResponse{OK: false, Error: fmt.Sprintf("Script error: %v", err)})
		return 0
	}
	encoded, err := resultToJSON(result)
	if err != nil {
		writeChildResponse(stdout, childResponse{OK: false, Error: err.Error()})
		return 0
	}
	writeChildResponse(stdout, childResponse{OK: true, Result: encoded})
	return 0
}

func writeChildResponse(stdout io.Writer, response childResponse) {
	encoded, err := json.Marshal(response)
	if err != nil {
		encoded = []byte(`{"ok":false,"error":"Failed to encode script response"}`)
	}
	_, _ = stdout.Write(append(encoded, '\n'))
}

func resultToJSON(value goja.Value) (json.RawMessage, error) {
	if value == nil || goja.IsUndefined(value) || goja.IsNull(value) {
		return json.RawMessage("null"), nil
	}
	exported := value.Export()
	encoded, err := json.Marshal(exported)
	if err != nil {
		return nil, fmt.Errorf("Script result is not serialisable: %v", err)
	}
	return encoded, nil
}

func installConsole(vm *goja.Runtime, stderr io.Writer) error {
	console := vm.NewObject()
	if err := console.Set("log", func(call goja.FunctionCall) goja.Value {
		parts := make([]string, 0, len(call.Arguments))
		for _, argument := range call.Arguments {
			parts = append(parts, formatConsoleArg(argument))
		}
		message := strings.Join(parts, " ")
		frame := struct {
			Console string `json:"console"`
		}{Console: message}
		encoded, err := json.Marshal(frame)
		if err != nil {
			return goja.Undefined()
		}
		_, _ = stderr.Write(append(encoded, '\n'))
		return goja.Undefined()
	}); err != nil {
		return err
	}
	return vm.Set("console", console)
}

func formatConsoleArg(value goja.Value) string {
	if value == nil || goja.IsUndefined(value) {
		return "undefined"
	}
	if goja.IsNull(value) {
		return "null"
	}
	exported := value.Export()
	if text, ok := exported.(string); ok {
		return text
	}
	if encoded, err := json.Marshal(exported); err == nil {
		return string(encoded)
	}
	return fmt.Sprint(exported)
}

func newSubscriptionObject(vm *goja.Runtime, in SubscriptionInput) *goja.Object {
	object := vm.NewObject()
	_ = object.Set("id", in.ID)
	_ = object.Set("name", in.Name)
	_ = object.Set("provider", in.Provider)
	_ = object.Set("providerCustom", in.ProviderCustom)
	_ = object.Set("subscriptionType", in.SubscriptionType)
	_ = object.Set("planId", in.PlanID)
	credentials := vm.NewObject()
	for key, value := range in.Credentials {
		_ = credentials.Set(key, value)
	}
	_ = object.Set("credentials", credentials)
	return object
}

func newProviderObject(vm *goja.Runtime, in ProviderInput) *goja.Object {
	object := vm.NewObject()
	_ = object.Set("id", in.ID)
	_ = object.Set("name", in.Name)
	_ = object.Set("website", in.Website)
	config := vm.NewObject()
	for key, value := range in.Config {
		_ = config.Set(key, value)
	}
	_ = object.Set("config", config)
	return object
}

func newScriptHTTPClient() *http.Client {
	transport := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
	}
	return &http.Client{
		Transport: transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
}

// readBodyCapped reads at most limit+1 bytes and returns the body as a Go
// string. Small bodies stay in a small buffer; once a body crosses 64 KiB the
// builder reserves the full remaining cap once, so an 8 MiB response is held
// in one contiguous buffer with no ReadAll growth copies or []byte->string
// copy (strings.Builder.String aliases its buffer, and goja strings reference
// Go strings). This keeps a near-cap response comfortably inside the default
// 64 MiB child memory limit.
func readBodyCapped(reader io.Reader, limit int) (string, error) {
	maxBytes := limit + 1
	const threshold = 64 * 1024
	scratch := make([]byte, 32*1024)
	var builder strings.Builder
	total := 0
	grown := false
	emptyReads := 0
	for {
		remaining := maxBytes - total
		if remaining <= 0 {
			return "", fmt.Errorf("Response body exceeds limit of %d bytes", limit)
		}
		buf := scratch
		if remaining < len(buf) {
			buf = scratch[:remaining]
		}
		n, readErr := reader.Read(buf)
		if n > 0 {
			emptyReads = 0
			if !grown && (total > threshold || total+n > threshold) {
				builder.Grow(maxBytes - builder.Len())
				grown = true
			}
			total += n
			if total > limit {
				return "", fmt.Errorf("Response body exceeds limit of %d bytes", limit)
			}
			_, _ = builder.Write(buf[:n])
		} else if readErr == nil {
			emptyReads++
			if emptyReads >= 100 {
				return "", fmt.Errorf("http.request failed reading body: %w", io.ErrNoProgress)
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				if total > limit {
					return "", fmt.Errorf("Response body exceeds limit of %d bytes", limit)
				}
				return builder.String(), nil
			}
			return "", fmt.Errorf("http.request failed reading body: %v", readErr)
		}
	}
}

func newHTTPObject(vm *goja.Runtime, client *http.Client, deadline time.Time) *goja.Object {
	object := vm.NewObject()
	_ = object.Set("request", func(call goja.FunctionCall) goja.Value {
		options := call.Argument(0)
		if goja.IsUndefined(options) || goja.IsNull(options) {
			panic(vm.NewGoError(errors.New("http.request requires an options object")))
		}
		optionsObject := options.ToObject(vm)

		method := "GET"
		if value := optionsObject.Get("method"); value != nil && !goja.IsUndefined(value) && !goja.IsNull(value) {
			if _, isString := value.Export().(string); !isString {
				panic(vm.NewGoError(errors.New("http.request method must be a string")))
			}
			method = value.String()
		}
		urlValue := optionsObject.Get("url")
		if urlValue == nil || goja.IsUndefined(urlValue) || goja.IsNull(urlValue) {
			panic(vm.NewGoError(errors.New("http.request url is required")))
		}
		urlText, isString := urlValue.Export().(string)
		if !isString || strings.TrimSpace(urlText) == "" {
			panic(vm.NewGoError(errors.New("http.request url must be a non-empty string")))
		}

		bodyText := ""
		if value := optionsObject.Get("body"); value != nil && !goja.IsUndefined(value) && !goja.IsNull(value) {
			text, isString := value.Export().(string)
			if !isString {
				panic(vm.NewGoError(errors.New("http.request body must be a string")))
			}
			bodyText = text
		}

		headers := map[string]string{}
		if value := optionsObject.Get("headers"); value != nil && !goja.IsUndefined(value) && !goja.IsNull(value) {
			if _, isObject := value.(*goja.Object); !isObject {
				panic(vm.NewGoError(errors.New("http.request headers must be an object")))
			}
			headerObject := value.ToObject(vm)
			for _, key := range headerObject.Keys() {
				headerValue := headerObject.Get(key)
				text, isString := headerValue.Export().(string)
				if !isString {
					panic(vm.NewGoError(fmt.Errorf("http.request header %q must be a string", key)))
				}
				headers[key] = text
			}
		}

		if time.Now().After(deadline) {
			panic(vm.NewGoError(errors.New("http.request timed out: script deadline exceeded")))
		}
		ctx, cancel := context.WithDeadline(context.Background(), deadline)
		defer cancel()
		var bodyReader io.Reader
		if bodyText != "" {
			bodyReader = strings.NewReader(bodyText)
		}
		request, err := http.NewRequestWithContext(ctx, method, urlText, bodyReader)
		if err != nil {
			panic(vm.NewGoError(fmt.Errorf("http.request failed: %v", err)))
		}
		for key, value := range headers {
			request.Header.Set(key, value)
		}
		response, err := client.Do(request)
		if err != nil {
			if errors.Is(err, context.DeadlineExceeded) || errors.Is(ctx.Err(), context.DeadlineExceeded) {
				panic(vm.NewGoError(errors.New("http.request timed out: script deadline exceeded")))
			}
			panic(vm.NewGoError(fmt.Errorf("http.request failed: %v", err)))
		}
		defer response.Body.Close()
		bodyTextResult, err := readBodyCapped(response.Body, providers.MaxResponseBodyBytes)
		if err != nil {
			panic(vm.NewGoError(err))
		}

		result := vm.NewObject()
		_ = result.Set("status", response.StatusCode)
		resultHeaders := vm.NewObject()
		for key, values := range response.Header {
			lower := strings.ToLower(key)
			if lower == "set-cookie" {
				items := make([]any, len(values))
				for i, value := range values {
					items[i] = value
				}
				_ = resultHeaders.Set(lower, vm.NewArray(items...))
				continue
			}
			_ = resultHeaders.Set(lower, strings.Join(values, ", "))
		}
		_ = result.Set("headers", resultHeaders)
		_ = result.Set("body", bodyTextResult)
		return result
	})
	return object
}
