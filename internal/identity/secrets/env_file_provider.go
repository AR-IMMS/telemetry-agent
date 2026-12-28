package secrets

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
)

// EnvFileProviderName is the canonical source name for collector.env entries.
const EnvFileProviderName = "env_file"

// EnvFileProvider reads protected local dotenv secrets from <data_dir>/credentials/collector.env.
type EnvFileProvider struct {
	statePath string
}

// NewEnvFileProvider constructs an EnvFileProvider backed by the Agent credential store.
func NewEnvFileProvider(statePath string) EnvFileProvider {
	return EnvFileProvider{statePath: strings.TrimSpace(statePath)}
}

// Name returns "env_file".
func (p EnvFileProvider) Name() string { return EnvFileProviderName }

// ResolveAll loads, verifies, and parses collector.env. Missing file returns empty map.
func (p EnvFileProvider) ResolveAll(_ context.Context) (map[string]string, error) {
	entries, _, err := p.ResolveWithWarnings()
	return entries, err
}

// ResolveWithWarnings loads collector.env and returns both parsed entries and
// ignored reserved-variable names.
func (p EnvFileProvider) ResolveWithWarnings() (map[string]string, []string, error) {
	if p.statePath == "" {
		return map[string]string{}, nil, nil
	}
	store := credentialstore.New(p.statePath)
	raw, err := store.ReadCollectorEnvBytes()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, nil, nil
		}
		return nil, nil, fmt.Errorf("load protected %s: %w", filepath.Base(store.CollectorEnvPath()), err)
	}
	defer clear(raw)
	return ParseDotEnv(raw, credentialstore.CollectorEnvFileName)
}

// ListKeys returns sorted key names from collector.env (never values).
func (p EnvFileProvider) ListKeys(ctx context.Context) ([]string, error) {
	entries, err := p.ResolveAll(ctx)
	if err != nil {
		return nil, err
	}
	return SortedKeys(entries), nil
}

// Fingerprint returns a SHA-256 digest of collector.env entries.
func (p EnvFileProvider) Fingerprint(ctx context.Context) (string, error) {
	entries, err := p.ResolveAll(ctx)
	if err != nil {
		return "invalid", err
	}
	return ComputeFingerprint(entries), nil
}

// ParseDotEnv parses strict KEY=VALUE dotenv bytes without leaking values in errors.
func ParseDotEnv(raw []byte, label string) (map[string]string, []string, error) {
	if label == "" {
		label = credentialstore.CollectorEnvFileName
	}
	if len(raw) > MaxTotalBytes {
		return nil, nil, fmt.Errorf("%s exceeds maximum size of %d bytes", label, MaxTotalBytes)
	}
	if !utf8.Valid(raw) {
		return nil, nil, fmt.Errorf("%s must be valid UTF-8", label)
	}
	if strings.ContainsRune(string(raw), '\x00') {
		return nil, nil, fmt.Errorf("%s must not contain NUL bytes", label)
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
			return nil, nil, fmt.Errorf("invalid syntax in %s at line %d", label, idx+1)
		}
		key = strings.TrimSpace(key)
		if !envNamePattern.MatchString(key) {
			return nil, nil, fmt.Errorf("invalid variable name in %s at line %d", label, idx+1)
		}
		if IsReservedName(key) {
			ignoredSet[key] = struct{}{}
			continue
		}
		if err := ValidateValue(val); err != nil {
			return nil, nil, fmt.Errorf("invalid value for %s in %s at line %d: %w", key, label, idx+1, err)
		}
		if _, exists := entries[key]; !exists && len(entries) >= MaxEntries {
			return nil, nil, fmt.Errorf("%s exceeds maximum of %d entries", label, MaxEntries)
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
