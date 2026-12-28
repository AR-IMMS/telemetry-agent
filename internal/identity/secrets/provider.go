package secrets

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"
)

const (
	// MaxEntries caps the total number of user-supplied secret/env entries.
	MaxEntries = 256

	// MaxTotalBytes caps the total size read from a single file-backed provider.
	MaxTotalBytes = 64 * 1024

	// MaxFileBytes caps the size of any individual secret file in FileDirProvider.
	MaxFileBytes = 16 * 1024
)

var envNamePattern = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// KeySource describes one resolved secret/env variable name and the provider
// that supplied its winning value. Values are intentionally omitted.
type KeySource struct {
	Key    string `json:"key"`
	Source string `json:"source"`
}

// Provider resolves Collector environment variables and secrets from one source.
type Provider interface {
	Name() string
	ResolveAll(ctx context.Context) (map[string]string, error)
	ListKeys(ctx context.Context) ([]string, error)
	Fingerprint(ctx context.Context) (string, error)
}

// IsReservedName reports whether name is reserved for Agent-injected system variables.
func IsReservedName(name string) bool {
	upper := strings.ToUpper(strings.TrimSpace(name))
	return upper == "OTEL_GATEWAY_ENDPOINT" || strings.HasPrefix(upper, "AR_IMMS_")
}

// ValidateName ensures name is a valid shell-style variable name and not reserved.
func ValidateName(name string) error {
	trimmed := strings.TrimSpace(name)
	if !envNamePattern.MatchString(trimmed) {
		return fmt.Errorf("invalid environment variable name %q: must match ^[A-Za-z_][A-Za-z0-9_]*$", name)
	}
	if IsReservedName(trimmed) {
		return fmt.Errorf("environment variable %q is reserved for Agent system injection", trimmed)
	}
	return nil
}

// ValidateValue rejects empty, non-UTF-8, NUL, and multi-line values.
func ValidateValue(value string) error {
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

// ComputeFingerprint returns a stable SHA-256 digest over sorted KEY=VALUE pairs.
// Empty maps return "missing".
func ComputeFingerprint(entries map[string]string) string {
	if len(entries) == 0 {
		return "missing"
	}
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	h := sha256.New()
	for _, k := range keys {
		_, _ = h.Write([]byte(k))
		_, _ = h.Write([]byte{'='})
		_, _ = h.Write([]byte(entries[k]))
		_, _ = h.Write([]byte{'\n'})
	}
	return hex.EncodeToString(h.Sum(nil))
}

// SortedKeys returns sorted variable names from entries (or nil if empty).
func SortedKeys(entries map[string]string) []string {
	if len(entries) == 0 {
		return nil
	}
	keys := make([]string, 0, len(entries))
	for k := range entries {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// ChainProvider merges multiple Providers in order. Later providers override
// earlier providers for the same variable name, so a local env_file baseline
// can be cleanly overridden by file_dir (Vault Agent / CSI / Docker Secrets) or
// Vault KV v2.
type ChainProvider struct {
	providers []Provider
}

// NewChainProvider constructs a ChainProvider from non-nil providers.
func NewChainProvider(providers ...Provider) *ChainProvider {
	filtered := make([]Provider, 0, len(providers))
	for _, p := range providers {
		if p != nil {
			filtered = append(filtered, p)
		}
	}
	return &ChainProvider{providers: filtered}
}

// Name returns a descriptive name for the chain.
func (c *ChainProvider) Name() string {
	if c == nil || len(c.providers) == 0 {
		return "empty"
	}
	names := make([]string, 0, len(c.providers))
	for _, p := range c.providers {
		names = append(names, p.Name())
	}
	return strings.Join(names, ",")
}

// ResolveWithSources returns merged values, key->source attribution, and any
// non-fatal warnings (e.g. ignored reserved keys).
func (c *ChainProvider) ResolveWithSources(ctx context.Context) (map[string]string, map[string]string, []string, error) {
	merged := make(map[string]string)
	sources := make(map[string]string)
	var warnings []string
	if c == nil {
		return merged, sources, warnings, nil
	}
	for _, p := range c.providers {
		if p == nil {
			continue
		}
		entries, err := p.ResolveAll(ctx)
		if err != nil {
			return nil, nil, warnings, fmt.Errorf("secret provider %s: %w", p.Name(), err)
		}
		for k, v := range entries {
			if IsReservedName(k) {
				warnings = append(warnings, fmt.Sprintf("reserved variable ignored from %s: %s", p.Name(), k))
				continue
			}
			if err := ValidateName(k); err != nil {
				return nil, nil, warnings, fmt.Errorf("secret provider %s: %w", p.Name(), err)
			}
			if err := ValidateValue(v); err != nil {
				return nil, nil, warnings, fmt.Errorf("secret provider %s key %s: %w", p.Name(), k, err)
			}
			if _, exists := merged[k]; !exists && len(merged) >= MaxEntries {
				return nil, nil, warnings, fmt.Errorf("merged secrets exceed maximum of %d entries", MaxEntries)
			}
			merged[k] = v
			sources[k] = p.Name()
		}
	}
	return merged, sources, warnings, nil
}

// ResolveAll returns all merged KEY->VALUE pairs across the chain.
func (c *ChainProvider) ResolveAll(ctx context.Context) (map[string]string, error) {
	merged, _, _, err := c.ResolveWithSources(ctx)
	return merged, err
}

// ListKeySources returns sorted variable names with their winning provider source.
func (c *ChainProvider) ListKeySources(ctx context.Context) ([]KeySource, error) {
	_, sources, _, err := c.ResolveWithSources(ctx)
	if err != nil {
		return nil, err
	}
	if len(sources) == 0 {
		return nil, nil
	}
	keys := make([]string, 0, len(sources))
	for k := range sources {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	out := make([]KeySource, 0, len(keys))
	for _, k := range keys {
		out = append(out, KeySource{Key: k, Source: sources[k]})
	}
	return out, nil
}

// ListKeys returns sorted variable names across the chain (never values).
func (c *ChainProvider) ListKeys(ctx context.Context) ([]string, error) {
	merged, err := c.ResolveAll(ctx)
	if err != nil {
		return nil, err
	}
	return SortedKeys(merged), nil
}

// Fingerprint computes a stable SHA-256 digest of merged resolved values.
// Returns "invalid" on provider error so callers can detect changes safely.
func (c *ChainProvider) Fingerprint(ctx context.Context) (string, error) {
	merged, err := c.ResolveAll(ctx)
	if err != nil {
		return "invalid", err
	}
	return ComputeFingerprint(merged), nil
}
