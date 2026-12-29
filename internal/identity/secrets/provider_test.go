package secrets

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type staticProvider struct {
	name string
	data map[string]string
}

func (s staticProvider) Name() string { return s.name }
func (s staticProvider) ResolveAll(context.Context) (map[string]string, error) {
	return cloneMap(s.data), nil
}
func (s staticProvider) ListKeys(context.Context) ([]string, error) {
	return SortedKeys(s.data), nil
}
func (s staticProvider) Fingerprint(context.Context) (string, error) {
	return ComputeFingerprint(s.data), nil
}

func TestChainProviderPrecedenceAndFingerprint(t *testing.T) {
	ctx := context.Background()
	chain := NewChainProvider(
		staticProvider{name: "env_file", data: map[string]string{
			"POSTGRES_PASSWORD":     "from-env-file",
			"REDIS_PASSWORD":        "redis-local",
			"OTEL_GATEWAY_ENDPOINT": "evil:4318",
		}},
		staticProvider{name: "file_dir", data: map[string]string{
			"POSTGRES_PASSWORD": "from-file-dir",
			"MONGODB_PASSWORD":  "mongo-mount",
		}},
	)

	merged, sources, warnings, err := chain.ResolveWithSources(ctx)
	if err != nil {
		t.Fatalf("ResolveWithSources() error = %v", err)
	}
	if merged["POSTGRES_PASSWORD"] != "from-file-dir" {
		t.Fatalf("expected file_dir override, got %q", merged["POSTGRES_PASSWORD"])
	}
	if sources["POSTGRES_PASSWORD"] != "file_dir" || sources["REDIS_PASSWORD"] != "env_file" {
		t.Fatalf("unexpected sources: %+v", sources)
	}
	if _, leaked := merged["OTEL_GATEWAY_ENDPOINT"]; leaked {
		t.Fatal("reserved variable must not pass through chain")
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "OTEL_GATEWAY_ENDPOINT") {
		t.Fatalf("expected reserved warning, got %v", warnings)
	}

	fp1, err := chain.Fingerprint(ctx)
	if err != nil {
		t.Fatalf("Fingerprint() error = %v", err)
	}
	fp2, err := chain.Fingerprint(ctx)
	if err != nil || fp1 != fp2 {
		t.Fatalf("expected stable fingerprint, got %q vs %q (err=%v)", fp1, fp2, err)
	}
	chainChanged := NewChainProvider(staticProvider{name: "env_file", data: map[string]string{
		"POSTGRES_PASSWORD": "rotated-value",
	}})
	fp3, _ := chainChanged.Fingerprint(ctx)
	if fp3 == fp1 {
		t.Fatal("fingerprint must change when secret value changes")
	}
}

func TestFileDirProviderReadsSecretsAndRejectsSymlinkOrReserved(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "POSTGRES_PASSWORD"), []byte("pg-secret\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".hidden"), []byte("ignore"), 0o600); err != nil {
		t.Fatal(err)
	}

	p := NewFileDirProvider(dir)
	got, err := p.ResolveAll(ctx)
	if err != nil {
		t.Fatalf("ResolveAll() error = %v", err)
	}
	if got["POSTGRES_PASSWORD"] != "pg-secret" || len(got) != 1 {
		t.Fatalf("unexpected secrets: %+v", got)
	}

	badDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(badDir, "AR_IMMS_OTLP_TOKEN_FILE"), []byte("/tmp/x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := NewFileDirProvider(badDir).ResolveAll(ctx); err == nil {
		t.Fatal("expected reserved filename rejection")
	}

	if runtime.GOOS != "windows" {
		symDir := t.TempDir()
		target := filepath.Join(dir, "POSTGRES_PASSWORD")
		if err := os.Symlink(target, filepath.Join(symDir, "REDIS_PASSWORD")); err != nil {
			t.Fatal(err)
		}
		if _, err := NewFileDirProvider(symDir).ResolveAll(ctx); err == nil {
			t.Fatal("expected symlink rejection")
		}
	}
}

func TestVaultKVProviderFetchesAndCachesWithTTL(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if r.URL.Path != "/v1/secret/data/ar-imms/node01" {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-Vault-Token") != "test-vault-tok" || r.Header.Get("X-Vault-Namespace") != "dc1" {
			http.Error(w, "unauthorized", http.StatusForbidden)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"data": map[string]any{
				"data": map[string]any{
					"POSTGRES_PASSWORD": "vault-pg-password",
					"REDIS_PASSWORD":    "vault-redis-password",
				},
			},
		})
	}))
	defer srv.Close()

	now := time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	tokenFile := filepath.Join(t.TempDir(), "vault-token")
	if err := os.WriteFile(tokenFile, []byte("test-vault-tok\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	vp, err := NewVaultKVProvider(VaultKVConfig{
		Address:    srv.URL,
		SecretPath: "secret/data/ar-imms/node01",
		TokenFile:  tokenFile,
		Namespace:  "dc1",
		TTL:        2 * time.Minute,
		Now:        func() time.Time { return now },
	})
	if err != nil {
		t.Fatalf("NewVaultKVProvider() error = %v", err)
	}

	first, err := vp.ResolveAll(context.Background())
	if err != nil {
		t.Fatalf("first ResolveAll() error = %v", err)
	}
	if first["POSTGRES_PASSWORD"] != "vault-pg-password" || hits.Load() != 1 {
		t.Fatalf("unexpected first result=%+v hits=%d", first, hits.Load())
	}

	// Second call within TTL must hit cache.
	now = now.Add(60 * time.Second)
	if _, err := vp.ResolveAll(context.Background()); err != nil {
		t.Fatalf("second ResolveAll() error = %v", err)
	}
	if hits.Load() != 1 {
		t.Fatalf("expected cache hit (hits=1), got %d", hits.Load())
	}

	// After TTL expiry it must re-fetch.
	now = now.Add(90 * time.Second)
	if _, err := vp.ResolveAll(context.Background()); err != nil {
		t.Fatalf("third ResolveAll() error = %v", err)
	}
	if hits.Load() != 2 {
		t.Fatalf("expected refresh after TTL (hits=2), got %d", hits.Load())
	}
}

func TestBuildProviderFromLookupAutoIncludesFileDir(t *testing.T) {
	dir := t.TempDir()
	env := map[string]string{
		EnvSecretDir: dir,
	}
	p, err := BuildProviderFromLookup("", func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("BuildProviderFromLookup() error = %v", err)
	}
	if p.Name() != "env_file,file_dir" {
		t.Fatalf("got chain name %q, want env_file,file_dir", p.Name())
	}
	env[EnvSecretProvider] = "bogus"
	if _, err := BuildProviderFromLookup("", func(k string) string { return env[k] }); err == nil {
		t.Fatal("expected error for unsupported secret provider")
	}
}
