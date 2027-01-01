// Package script runs provider script adapters (#54, ADR-0020): user-written
// JavaScript evaluated by the embedded goja engine in a child process of this
// same binary (`ai-subscriptions script-run`), with host-enforced timeout,
// memory, concurrency, response-body and script-length limits.
package script

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"syscall"
	"time"

	"ai-subscriptions/internal/providers"
)

// SubscriptionInput is the subscription object handed to the script.
type SubscriptionInput struct {
	ID               string            `json:"id"`
	Name             string            `json:"name"`
	Provider         string            `json:"provider"`
	ProviderCustom   string            `json:"providerCustom"`
	SubscriptionType string            `json:"subscriptionType"`
	PlanID           string            `json:"planId"`
	Credentials      map[string]string `json:"credentials"`
}

// ProviderInput is the provider object handed to the script.
type ProviderInput struct {
	ID      string            `json:"id"`
	Name    string            `json:"name"`
	Website string            `json:"website"`
	Config  map[string]string `json:"config"`
}

// RunRequest describes one script execution.
type RunRequest struct {
	Script       string
	Kind         string // "usage" or "balance"
	Subscription SubscriptionInput
	Provider     ProviderInput
	Timeout      time.Duration // <= 0 uses DefaultScriptTimeoutSeconds
	MemoryMiB    int           // 0 uses DefaultScriptMemoryMiB
}

// RunResult is a validated script result plus captured console output.
type RunResult struct {
	Usage   *providers.UsageResult
	Balance *providers.BalanceResult
	Logs    []string
}

// TimeoutError reports that the child was terminated at the provider timeout.
type TimeoutError struct {
	Duration time.Duration
}

func (e *TimeoutError) Error() string {
	return fmt.Sprintf("Script timed out after %s", e.Duration)
}

// Timeout lets the HTTP query routes map this onto their 504 branch.
func (e *TimeoutError) Timeout() bool { return true }

// MemoryLimitError reports that the child hit its rlimit memory ceiling.
type MemoryLimitError struct {
	LimitMiB int
}

func (e *MemoryLimitError) Error() string {
	return fmt.Sprintf("Script exceeded the %d MiB memory limit", e.LimitMiB)
}

// Option customises a Runtime.
type Option func(*Runtime)

// WithConcurrency sets the global number of scripts allowed to run at once;
// excess invocations queue until a slot frees.
func WithConcurrency(limit int) Option {
	return func(r *Runtime) {
		if limit < 1 {
			limit = 1
		}
		r.slots = make(chan struct{}, limit)
	}
}

// WithExecutable overrides the binary used for the child process (tests).
func WithExecutable(resolve func() (string, error)) Option {
	return func(r *Runtime) { r.executable = resolve }
}

// WithEnviron overrides the parent environment source (tests).
func WithEnviron(environ func() []string) Option {
	return func(r *Runtime) { r.environ = environ }
}

// Runtime runs script adapters with a shared global concurrency limit.
type Runtime struct {
	slots      chan struct{}
	executable func() (string, error)
	environ    func() []string
}

// New builds a Runtime with the default concurrency limit (2).
func New(opts ...Option) *Runtime {
	r := &Runtime{
		slots:      make(chan struct{}, providers.DefaultScriptConcurrency),
		executable: os.Executable,
		environ:    os.Environ,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// childRequest is the JSON document written to the child's stdin.
type childRequest struct {
	Script       string            `json:"script"`
	Kind         string            `json:"kind"`
	Subscription SubscriptionInput `json:"subscription"`
	Provider     ProviderInput     `json:"provider"`
	DeadlineMs   int64             `json:"deadlineMs"`
}

// childResponse is the single JSON document written to the child's stdout.
// Console output travels on stderr as newline-delimited {"console":"..."}
// frames so it never mixes with the result.
type childResponse struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  string          `json:"error,omitempty"`
}

type consoleFrame struct {
	Console *string `json:"console"`
}

// MaybeRunChild lets the binary (and test binaries through TestMain) switch
// into the hidden `script-run` child mode before any other setup.
func MaybeRunChild(args []string, stdin io.Reader, stdout, stderr io.Writer) (bool, int) {
	if len(args) > 1 && args[1] == "script-run" {
		return true, runChild(args[2:], stdin, stdout, stderr)
	}
	return false, 0
}

// Run executes the script in a child process and validates its result.
func (r *Runtime) Run(ctx context.Context, req RunRequest) (RunResult, error) {
	if req.Kind != "usage" && req.Kind != "balance" {
		return RunResult{}, fmt.Errorf("Invalid script kind %q", req.Kind)
	}
	if strings.TrimSpace(req.Script) == "" {
		return RunResult{}, fmt.Errorf("Script is not configured")
	}
	if len(req.Script) > providers.MaxScriptBytes {
		return RunResult{}, fmt.Errorf("Script exceeds maximum length of %d bytes", providers.MaxScriptBytes)
	}
	timeout := req.Timeout
	if timeout <= 0 {
		timeout = time.Duration(providers.DefaultScriptTimeoutSeconds) * time.Second
	}
	memoryMiB := req.MemoryMiB
	if memoryMiB == 0 {
		memoryMiB = providers.DefaultScriptMemoryMiB
	}
	if memoryMiB < providers.MinScriptMemoryMiB || memoryMiB > providers.MaxScriptMemoryMiB {
		return RunResult{}, fmt.Errorf("Invalid script memory limit %d MiB", memoryMiB)
	}

	select {
	case r.slots <- struct{}{}:
		defer func() { <-r.slots }()
	case <-ctx.Done():
		return RunResult{}, fmt.Errorf("Script queue canceled: %w", ctx.Err())
	}

	deadline := time.Now().Add(timeout)
	input := childRequest{
		Script:       req.Script,
		Kind:         req.Kind,
		Subscription: normalizeSubscriptionInput(req.Subscription),
		Provider:     normalizeProviderInput(req.Provider),
		DeadlineMs:   deadline.UnixMilli(),
	}
	payload, err := json.Marshal(input)
	if err != nil {
		return RunResult{}, fmt.Errorf("Encode script input: %w", err)
	}

	executable, err := r.executable()
	if err != nil {
		return RunResult{}, fmt.Errorf("Locate script runtime: %w", err)
	}
	cmd := exec.Command(executable, "script-run", strconv.Itoa(memoryMiB))
	cmd.Stdin = bytes.NewReader(payload)
	stdout := newCappedBuffer(16 * 1024 * 1024)
	stderr := newCappedBuffer(1024 * 1024)
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	// The child receives no server environment except proxy variables.
	cmd.Env = proxyEnv(r.environ())
	// Own process group so a timeout kill takes the whole child tree down.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}

	if err := cmd.Start(); err != nil {
		return RunResult{}, fmt.Errorf("Start script runtime: %w", err)
	}
	waitCh := make(chan error, 1)
	go func() { waitCh <- cmd.Wait() }()

	timer := time.NewTimer(time.Until(deadline))
	defer timer.Stop()
	var waitErr error
	timedOut := false
	select {
	case waitErr = <-waitCh:
	case <-timer.C:
		timedOut = true
		killProcessGroup(cmd.Process.Pid)
		waitErr = waitProcess(waitCh)
	case <-ctx.Done():
		killProcessGroup(cmd.Process.Pid)
		_ = waitProcess(waitCh)
		return RunResult{Logs: parseLogs(stderr.Bytes())}, fmt.Errorf("Script canceled: %w", ctx.Err())
	}

	logs := parseLogs(stderr.Bytes())
	if timedOut {
		return RunResult{Logs: logs}, &TimeoutError{Duration: timeout}
	}

	stdoutBytes := stdout.Bytes()
	if len(bytes.TrimSpace(stdoutBytes)) > 0 {
		var response childResponse
		if err := json.Unmarshal(stdoutBytes, &response); err == nil {
			if !response.OK {
				message := response.Error
				if message == "" {
					message = "Script failed"
				}
				if time.Now().After(deadline) && looksLikeDeadlineError(message) {
					return RunResult{Logs: logs}, &TimeoutError{Duration: timeout}
				}
				return RunResult{Logs: logs}, errors.New(message)
			}
			return validateChildResult(req.Kind, req.Provider.ID, response.Result, logs)
		}
	}

	stderrText := string(stderr.Bytes())
	if looksLikeMemoryError(stderrText) {
		return RunResult{Logs: logs}, &MemoryLimitError{LimitMiB: memoryMiB}
	}
	if stdout.Truncated() {
		return RunResult{Logs: logs}, fmt.Errorf("Script result exceeds maximum output size")
	}
	if waitErr != nil {
		detail := firstUsefulLine(stderrText)
		if detail != "" {
			return RunResult{Logs: logs}, fmt.Errorf("Script process failed (%v): %s", waitErr, detail)
		}
		return RunResult{Logs: logs}, fmt.Errorf("Script process failed: %w", waitErr)
	}
	return RunResult{Logs: logs}, fmt.Errorf("Script produced no result")
}

func validateChildResult(kind, providerID string, raw json.RawMessage, logs []string) (RunResult, error) {
	switch kind {
	case "usage":
		usage, err := ValidateUsageResult(raw, providerID)
		if err != nil {
			return RunResult{Logs: logs}, err
		}
		return RunResult{Usage: &usage, Logs: logs}, nil
	case "balance":
		balance, err := ValidateBalanceResult(raw, providerID)
		if err != nil {
			return RunResult{Logs: logs}, err
		}
		return RunResult{Balance: &balance, Logs: logs}, nil
	default:
		return RunResult{Logs: logs}, fmt.Errorf("Invalid script kind %q", kind)
	}
}

func normalizeSubscriptionInput(in SubscriptionInput) SubscriptionInput {
	if in.Credentials == nil {
		in.Credentials = map[string]string{}
	}
	return in
}

func normalizeProviderInput(in ProviderInput) ProviderInput {
	if in.Config == nil {
		in.Config = map[string]string{}
	}
	return in
}

func killProcessGroup(pid int) {
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = syscall.Kill(pid, syscall.SIGKILL)
}

func waitProcess(waitCh <-chan error) error {
	select {
	case err := <-waitCh:
		return err
	case <-time.After(5 * time.Second):
		return nil
	}
}

// proxyEnv keeps only proxy-related variables from the parent environment.
// The child never sees the server's other environment variables.
func proxyEnv(environ []string) []string {
	kept := make([]string, 0, 8)
	for _, entry := range environ {
		key, _, found := strings.Cut(entry, "=")
		if !found {
			continue
		}
		switch strings.ToUpper(key) {
		case "HTTP_PROXY", "HTTPS_PROXY", "NO_PROXY", "ALL_PROXY":
			kept = append(kept, entry)
		}
	}
	if kept == nil {
		kept = []string{}
	}
	return kept
}

func parseLogs(stderr []byte) []string {
	logs := []string{}
	scanner := bufio.NewScanner(bytes.NewReader(stderr))
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := bytes.TrimSpace(scanner.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var frame consoleFrame
		if err := json.Unmarshal(line, &frame); err != nil || frame.Console == nil {
			continue
		}
		logs = append(logs, *frame.Console)
	}
	return logs
}

func looksLikeMemoryError(stderr string) bool {
	lower := strings.ToLower(stderr)
	return strings.Contains(lower, "out of memory") ||
		strings.Contains(lower, "cannot allocate memory") ||
		strings.Contains(lower, "memory limit") ||
		strings.Contains(lower, "pthread_create failed") ||
		strings.Contains(lower, "failed to create new os thread") ||
		strings.Contains(lower, "resource temporarily unavailable") ||
		strings.Contains(lower, "sigsegv") ||
		strings.Contains(lower, "sigabrt") ||
		strings.Contains(lower, "sigbus") ||
		strings.Contains(lower, "fatal error: runtime:")
}

func looksLikeDeadlineError(message string) bool {
	lower := strings.ToLower(message)
	return strings.Contains(lower, "timed out") ||
		strings.Contains(lower, "deadline") ||
		strings.Contains(lower, "timeout")
}

func firstUsefulLine(stderr string) string {
	for _, line := range strings.Split(stderr, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "goroutine ") {
			return trimmed
		}
	}
	return ""
}

type cappedBuffer struct {
	buf       bytes.Buffer
	limit     int
	truncated bool
}

func newCappedBuffer(limit int) *cappedBuffer {
	return &cappedBuffer{limit: limit}
}

func (b *cappedBuffer) Write(p []byte) (int, error) {
	remaining := b.limit - b.buf.Len()
	if remaining <= 0 {
		b.truncated = true
		return len(p), nil
	}
	if len(p) > remaining {
		_, _ = b.buf.Write(p[:remaining])
		b.truncated = true
		return len(p), nil
	}
	_, _ = b.buf.Write(p)
	return len(p), nil
}

func (b *cappedBuffer) Bytes() []byte   { return b.buf.Bytes() }
func (b *cappedBuffer) Truncated() bool { return b.truncated }
