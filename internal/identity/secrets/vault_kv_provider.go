package secrets

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"
)

// VaultKVProviderName is the canonical source name for Vault KV v2 secrets.
const VaultKVProviderName = "vault"

const (
	defaultVaultTTL          = 5 * time.Minute
	maxVaultResponseBytes    = 256 * 1024
	defaultVaultHTTPTimeout  = 10 * time.Second
)

// VaultKVConfig configures the lightweight stdlib HTTP Vault KV v2 provider.
type VaultKVConfig struct {
	Address    string
	SecretPath string
	Token      string
	TokenFile  string
	Namespace  string
	CAFile     string
	TTL        time.Duration
	HTTPClient *http.Client
	Now        func() time.Time
}

// VaultKVProvider reads KEY->VALUE entries from HashiCorp Vault KV v2 over HTTP
// with in-memory TTL caching and zero external SDK dependencies.
type VaultKVProvider struct {
	cfg    VaultKVConfig
	client *http.Client

	mu        sync.Mutex
	cached    map[string]string
	expiresAt time.Time
}

// NewVaultKVProvider validates configuration and constructs a VaultKVProvider.
func NewVaultKVProvider(cfg VaultKVConfig) (*VaultKVProvider, error) {
	cfg.Address = strings.TrimRight(strings.TrimSpace(cfg.Address), "/")
	cfg.SecretPath = strings.TrimPrefix(strings.TrimSpace(cfg.SecretPath), "/")
	cfg.SecretPath = strings.TrimPrefix(cfg.SecretPath, "v1/")
	if cfg.Address == "" {
		return nil, fmt.Errorf("vault address (AR_IMMS_VAULT_ADDR) is required")
	}
	if cfg.SecretPath == "" {
		return nil, fmt.Errorf("vault secret path (AR_IMMS_VAULT_SECRET_PATH) is required")
	}
	if strings.TrimSpace(cfg.Token) == "" && strings.TrimSpace(cfg.TokenFile) == "" {
		return nil, fmt.Errorf("vault token or token file is required")
	}
	if cfg.TTL <= 0 {
		cfg.TTL = defaultVaultTTL
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}

	httpClient := cfg.HTTPClient
	if httpClient == nil {
		transport := http.DefaultTransport.(*http.Transport).Clone()
		if strings.TrimSpace(cfg.CAFile) != "" {
			pemBytes, err := os.ReadFile(cfg.CAFile)
			if err != nil {
				return nil, fmt.Errorf("read vault CA file: %w", err)
			}
			pool := x509.NewCertPool()
			if !pool.AppendCertsFromPEM(pemBytes) {
				return nil, fmt.Errorf("vault CA file contains no valid PEM certificates")
			}
			transport.TLSClientConfig = &tls.Config{
				MinVersion: tls.VersionTLS12,
				RootCAs:    pool,
			}
		}
		httpClient = &http.Client{
			Timeout:   defaultVaultHTTPTimeout,
			Transport: transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}

	return &VaultKVProvider{cfg: cfg, client: httpClient}, nil
}

// Name returns "vault".
func (p *VaultKVProvider) Name() string { return VaultKVProviderName }

// ResolveAll fetches secrets from Vault KV v2 (returning a cloned cached map
// while within TTL).
func (p *VaultKVProvider) ResolveAll(ctx context.Context) (map[string]string, error) {
	p.mu.Lock()
	defer p.mu.Unlock()

	now := p.cfg.Now()
	if p.cached != nil && now.Before(p.expiresAt) {
		return cloneMap(p.cached), nil
	}

	token, err := p.loadToken()
	if err != nil {
		return nil, err
	}
	endpoint := p.cfg.Address + "/v1/" + p.cfg.SecretPath
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, fmt.Errorf("build vault request")
	}
	req.Header.Set("X-Vault-Token", token)
	req.Header.Set("Accept", "application/json")
	if ns := strings.TrimSpace(p.cfg.Namespace); ns != "" {
		req.Header.Set("X-Vault-Namespace", ns)
	}

	resp, err := p.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("request vault secret: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("vault returned HTTP %d", resp.StatusCode)
	}

	var payload struct {
		Data struct {
			Data map[string]any `json:"data"`
		} `json:"data"`
	}
	dec := json.NewDecoder(io.LimitReader(resp.Body, maxVaultResponseBytes))
	if err := dec.Decode(&payload); err != nil {
		return nil, fmt.Errorf("decode vault KV v2 response")
	}

	entries := make(map[string]string, len(payload.Data.Data))
	for k, rawVal := range payload.Data.Data {
		if IsReservedName(k) {
			continue
		}
		if err := ValidateName(k); err != nil {
			return nil, fmt.Errorf("vault secret key %q rejected: %w", k, err)
		}
		val, ok := stringifyVaultValue(rawVal)
		if !ok {
			return nil, fmt.Errorf("vault secret key %q has unsupported non-scalar value", k)
		}
		if err := ValidateValue(val); err != nil {
			return nil, fmt.Errorf("vault secret key %q has invalid value: %w", k, err)
		}
		if len(entries) >= MaxEntries {
			return nil, fmt.Errorf("vault secret exceeds maximum of %d entries", MaxEntries)
		}
		entries[k] = val
	}

	p.cached = entries
	p.expiresAt = now.Add(p.cfg.TTL)
	return cloneMap(entries), nil
}

// ListKeys returns sorted key names from Vault KV v2 (never values).
func (p *VaultKVProvider) ListKeys(ctx context.Context) ([]string, error) {
	entries, err := p.ResolveAll(ctx)
	if err != nil {
		return nil, err
	}
	return SortedKeys(entries), nil
}

// Fingerprint computes a SHA-256 digest of resolved Vault KV v2 secrets.
func (p *VaultKVProvider) Fingerprint(ctx context.Context) (string, error) {
	entries, err := p.ResolveAll(ctx)
	if err != nil {
		return "invalid", err
	}
	return ComputeFingerprint(entries), nil
}

func (p *VaultKVProvider) loadToken() (string, error) {
	if tf := strings.TrimSpace(p.cfg.TokenFile); tf != "" {
		raw, err := os.ReadFile(tf)
		if err != nil {
			return "", fmt.Errorf("read vault token file: %w", err)
		}
		tok := strings.TrimSpace(string(raw))
		clear(raw)
		if tok == "" {
			return "", fmt.Errorf("vault token file is empty")
		}
		return tok, nil
	}
	tok := strings.TrimSpace(p.cfg.Token)
	if tok == "" {
		return "", fmt.Errorf("vault token is empty")
	}
	return tok, nil
}

func stringifyVaultValue(v any) (string, bool) {
	switch x := v.(type) {
	case string:
		return x, true
	case json.Number:
		return x.String(), true
	case float64:
		return fmt.Sprintf("%g", x), true
	case bool:
		if x {
			return "true", true
		}
		return "false", true
	default:
		return "", false
	}
}

func cloneMap(in map[string]string) map[string]string {
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}
