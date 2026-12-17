package agentlifecycle

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
)

const (
	// MaxCollectorEnvEntries caps the number of user variables in collector.env.
	MaxCollectorEnvEntries = 256

	// MaxCollectorEnvBytes caps the maximum size of collector.env.
	MaxCollectorEnvBytes = credentialstore.MaxCollectorEnvBytes
)

var collectorEnvNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// IsReservedCollectorEnvName reports whether name is reserved for Agent-injected
// system environment variables (OTEL_GATEWAY_ENDPOINT or AR_IMMS_*).
func IsReservedCollectorEnvName(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	return upper == "OTEL_GATEWAY_ENDPOINT" || strings.HasPrefix(upper, "AR_IMMS_")
}

// ValidateCollectorEnvName ensures name is a valid shell-style variable name
// and not reserved for Agent-injected system variables.
func ValidateCollectorEnvName(name string) error {
	trimmed := strings.TrimSpace(name)
	if !collectorEnvNamePattern.MatchString(trimmed) {
		return fmt.Errorf("invalid environment variable name %q: must match ^[A-Za-z_][A-Za-z0-9_]*$", name)
	}
	if IsReservedCollectorEnvName(trimmed) {
		return fmt.Errorf("environment variable %q is reserved for Agent system injection", trimmed)
	}
	return nil
}

// ValidateCollectorEnvValue rejects empty, non-UTF-8, NUL, and multi-line values.
func ValidateCollectorEnvValue(value string) error {
	if value == "" {
		return fmt.Errorf("environment variable value must not be empty")
	}
	if !utf8.ValidString(value) {
		return fmt.Errorf("environment variable value must be valid UTF-8")
	}
	if strings.ContainsRune(value, '\x00') || strings.ContainsRune(value, '\r') || strings.ContainsRune(value, '\n') {
		return fmt.Errorf("environment variable value must be single-line without NUL bytes")
	}
	return nil
}

// ParseCollectorEnv parses strict KEY=VALUE dotenv bytes without leaking values
// in errors or reserved-variable warnings.
func ParseCollectorEnv(raw []byte) (map[string]string, []string, error) {
	if len(raw) > MaxCollectorEnvBytes {
		return nil, nil, fmt.Errorf("%s exceeds maximum size of %d bytes", credentialstore.CollectorEnvFileName, MaxCollectorEnvBytes)
	}
	if !utf8.Valid(raw) {
		return nil, nil, fmt.Errorf("%s must be valid UTF-8", credentialstore.CollectorEnvFileName)
	}
	if strings.ContainsRune(string(raw), '\x00') {
		return nil, nil, fmt.Errorf("%s must not contain NUL bytes", credentialstore.CollectorEnvFileName)
	}

	entries := make(map[string]string)
	ignoredSet := make(map[string]struct{})
	lines := strings.Split(string(raw), "\n")
	for idx, line := range lines {
		line = strings.TrimSuffix(line, "\r")
		trimmed := strings.TrimSpace(line)
		if trimmed == "" || strings.HasPrefix(trimmed, "#") {
			continue
		}
		key, val, ok := strings.Cut(line, "=")
		if !ok {
			return nil, nil, fmt.Errorf("invalid syntax in %s at line %d", credentialstore.CollectorEnvFileName, idx+1)
		}
		key = strings.TrimSpace(key)
		if !collectorEnvNamePattern.MatchString(key) {
			return nil, nil, fmt.Errorf("invalid variable name in %s at line %d", credentialstore.CollectorEnvFileName, idx+1)
		}
		if IsReservedCollectorEnvName(key) {
			ignoredSet[key] = struct{}{}
			continue
		}
		if err := ValidateCollectorEnvValue(val); err != nil {
			return nil, nil, fmt.Errorf("invalid value for %s in %s at line %d: %w", key, credentialstore.CollectorEnvFileName, idx+1, err)
		}
		if _, exists := entries[key]; !exists && len(entries) >= MaxCollectorEnvEntries {
			return nil, nil, fmt.Errorf("%s exceeds maximum of %d entries", credentialstore.CollectorEnvFileName, MaxCollectorEnvEntries)
		}
		entries[key] = val
	}

	var ignored []string
	if len(ignoredSet) > 0 {
		ignored = make([]string, 0, len(ignoredSet))
		for name := range ignoredSet {
			ignored = append(ignored, name)
		}
		slices.Sort(ignored)
	}
	return entries, ignored, nil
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

// LoadCollectorEnv reads, verifies, and parses <data_dir>/credentials/collector.env.
// Missing collector.env returns (nil, nil, nil). Permission, ACL, or parse failures
// return an error referencing the filename without echoing any variable values.
func LoadCollectorEnv(statePath string) ([]string, []string, error) {
	store := credentialstore.New(statePath)
	raw, err := store.ReadCollectorEnvBytes()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("load protected %s: %w", filepath.Base(store.CollectorEnvPath()), err)
	}
	defer clear(raw)

	entriesMap, ignoredReserved, err := ParseCollectorEnv(raw)
	if err != nil {
		return nil, nil, err
	}

	keys := make([]string, 0, len(entriesMap))
	for k := range entriesMap {
		keys = append(keys, k)
	}
	slices.Sort(keys)

	entries := make([]string, 0, len(keys))
	for _, k := range keys {
		entries = append(entries, k+"="+entriesMap[k])
	}
	warnings := make([]string, 0, len(ignoredReserved))
	for _, name := range ignoredReserved {
		warnings = append(warnings, "reserved variable ignored: "+name)
	}
	return entries, warnings, nil
}

// LoadCollectorEnvKeys returns ONLY the sorted user variable names from collector.env
// (never values), or nil if missing/unreadable.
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

// CollectorEnvFingerprint returns a stable digest of collector.env so the
// Supervisor watcher can reload cleanly when operator env vars change.
func CollectorEnvFingerprint(statePath string) string {
	raw, err := credentialstore.New(statePath).ReadCollectorEnvBytes()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "missing"
		}
		return "invalid"
	}
	defer clear(raw)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
