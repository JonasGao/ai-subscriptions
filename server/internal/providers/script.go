package providers

// Script adapter host limits (#54, ADR-0020). Defaults and bounds are shared
// by provider save validation, the HTTP surface and the script runtime.
const (
	// DefaultScriptTimeoutSeconds bounds one script execution by default.
	DefaultScriptTimeoutSeconds = 30
	// MinScriptTimeoutSeconds and MaxScriptTimeoutSeconds bound per-provider
	// overrides accepted by provider management.
	MinScriptTimeoutSeconds = 1
	MaxScriptTimeoutSeconds = 300

	// DefaultScriptMemoryMiB is the default child-process memory ceiling.
	DefaultScriptMemoryMiB = 64
	// MinScriptMemoryMiB and MaxScriptMemoryMiB bound per-provider overrides.
	MinScriptMemoryMiB = 16
	MaxScriptMemoryMiB = 512

	// MaxScriptBytes is the largest script source accepted on save (64 KiB).
	MaxScriptBytes = 64 * 1024

	// DefaultScriptConcurrency is the process-wide script execution limit.
	DefaultScriptConcurrency = 2
	// MaxResponseBodyBytes caps one http.request response body (8 MiB).
	MaxResponseBodyBytes = 8 * 1024 * 1024
)

// EffectiveScriptTimeoutSeconds resolves the provider's timeout override,
// falling back to the default when unset (0).
func (p Provider) EffectiveScriptTimeoutSeconds() int {
	if p.ScriptTimeoutSeconds > 0 {
		return p.ScriptTimeoutSeconds
	}
	return DefaultScriptTimeoutSeconds
}

// EffectiveScriptMemoryMiB resolves the provider's memory override, falling
// back to the default when unset (0).
func (p Provider) EffectiveScriptMemoryMiB() int {
	if p.ScriptMemoryMiB > 0 {
		return p.ScriptMemoryMiB
	}
	return DefaultScriptMemoryMiB
}
