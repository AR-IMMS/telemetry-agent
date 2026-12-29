package agentlifecycle

import (
	"context"
	"slices"
	"strings"

	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	"github.com/ar-imms/telemetry-agent/internal/identity/secrets"
)

const (
	// MaxCollectorEnvEntries caps the number of user variables in collector.env.
	MaxCollectorEnvEntries = secrets.MaxEntries

	// MaxCollectorEnvBytes caps the maximum size of collector.env.
	MaxCollectorEnvBytes = credentialstore.MaxCollectorEnvBytes
)

// IsReservedCollectorEnvName reports whether name is reserved for Agent-injected
// system environment variables (OTEL_GATEWAY_ENDPOINT or AR_IMMS_*).
func IsReservedCollectorEnvName(name string) bool {
	return secrets.IsReservedName(name)
}

// ValidateCollectorEnvName ensures name is a valid shell-style variable name
// and not reserved for Agent-injected system variables.
func ValidateCollectorEnvName(name string) error {
	return secrets.ValidateName(name)
}

// ValidateCollectorEnvValue rejects empty, non-UTF-8, NUL, and multi-line values.
func ValidateCollectorEnvValue(value string) error {
	return secrets.ValidateValue(value)
}

// ParseCollectorEnv parses strict KEY=VALUE dotenv bytes without leaking values
// in errors or reserved-variable warnings.
func ParseCollectorEnv(raw []byte) (map[string]string, []string, error) {
	return secrets.ParseDotEnv(raw, credentialstore.CollectorEnvFileName)
}

// FormatCollectorEnv renders entries deterministically as sorted KEY=VALUE lines.
func FormatCollectorEnv(entries map[string]string) []byte {
	if len(entries) == 0 {
		return nil
	}
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	var b strings.Builder
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(entries[k])
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

// LoadCollectorEnv resolves Collector env vars via the configured SecretProvider
// chain (env_file by default, plus optional file_dir and vault KV v2).
// Missing collector.env returns (nil, nil, nil). Permission, ACL, or parse failures
// return an error without echoing any variable values.
func LoadCollectorEnv(statePath string) ([]string, []string, error) {
	provider, err := secrets.BuildDefaultProvider(statePath)
	if err != nil {
		return nil, nil, err
	}
	entriesMap, _, warnings, err := provider.ResolveWithSources(context.Background())
	if err != nil {
		return nil, nil, err
	}
	// Preserve reserved-variable warnings from collector.env directly.
	if _, envIgnored, envErr := secrets.NewEnvFileProvider(statePath).ResolveWithWarnings(); envErr == nil && len(envIgnored) > 0 {
		for _, name := range envIgnored {
			warnings = append(warnings, "reserved variable ignored: "+name)
		}
	}
	keys := secrets.SortedKeys(entriesMap)
	entries := make([]string, 0, len(keys))
	for _, k := range keys {
		entries = append(entries, k+"="+entriesMap[k])
	}
	return entries, warnings, nil
}

// LoadCollectorEnvKeys returns ONLY the sorted user variable names from all
// active secret providers (never values), or nil if missing/unreadable.
func LoadCollectorEnvKeys(statePath string) []string {
	entries, _, err := LoadCollectorEnv(statePath)
	if err != nil || len(entries) == 0 {
		return nil
	}
	keys := make([]string, 0, len(entries))
	for _, entry := range entries {
		if k, _, ok := strings.Cut(entry, "="); ok && k != "" {
			keys = append(keys, k)
		}
	}
	return keys
}

// CollectorEnvFingerprint returns a stable digest of resolved secrets across
// all active providers so the Supervisor watcher reloads cleanly on changes.
func CollectorEnvFingerprint(statePath string) string {
	provider, err := secrets.BuildDefaultProvider(statePath)
	if err != nil {
		return "invalid"
	}
	fp, err := provider.Fingerprint(context.Background())
	if err != nil {
		return "invalid"
	}
	return fp
}
