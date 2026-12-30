package discovery

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSanitizeCmdlineRedactsSecrets(t *testing.T) {
	raw := "redis-server\x00--requirepass\x00supersecret123\x00--port\x0016379\x00PGPASSWORD=topsecret\x00-p\x00mypass"
	got := SanitizeCmdline(raw)
	for _, secret := range []string{"supersecret123", "topsecret", "mypass"} {
		if strings.Contains(got, secret) {
			t.Fatalf("secret %q leaked in sanitized cmdline: %q", secret, got)
		}
	}
	if !strings.Contains(got, "16379") {
		t.Fatalf("expected non-secret port preserved, got %q", got)
	}

	// Quoted secrets, URI credentials, and MySQL no-space -p must all be redacted.
	complexRaw := `mysql -uadmin -pInlineSecret99 --password="quoted pass" --token='single secret' PGPASSWORD="env secret" postgres://appuser:dbpass123@127.0.0.1:5432/db`
	complexGot := SanitizeCmdline(complexRaw)
	for _, secret := range []string{"InlineSecret99", "quoted pass", "single secret", "env secret", "dbpass123"} {
		if strings.Contains(complexGot, secret) {
			t.Fatalf("secret %q leaked in sanitized cmdline: %q", secret, complexGot)
		}
	}
}

func TestScanConfigAndEnvHintsDoesNotLeakValues(t *testing.T) {
	dir := t.TempDir()
	cfgPath := filepath.Join(dir, "redis.conf")
	if err := os.WriteFile(cfgPath, []byte("requirepass very-secret-value\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("MY_TEST_DB_HINT", "should-never-appear-in-signals")

	rules := []StackRule{
		{
			ID:          "test-redis",
			Stack:       StackRedis,
			ConfigPaths: []string{cfgPath, filepath.Join(dir, "missing.conf")},
			EnvKeyHints: []string{"MY_TEST_DB_HINT", "MISSING_ENV_KEY"},
		},
	}
	hints := ScanConfigAndEnvHints(context.Background(), rules)
	joined := strings.Join(hints["test-redis"], ",")
	if !strings.Contains(joined, "config_exists:"+cfgPath) {
		t.Fatalf("missing config_exists hint: %q", joined)
	}
	if !strings.Contains(joined, "env_present:MY_TEST_DB_HINT") {
		t.Fatalf("missing env_present hint: %q", joined)
	}
	if strings.Contains(joined, "very-secret-value") || strings.Contains(joined, "should-never-appear") {
		t.Fatalf("hint leaked secret value: %q", joined)
	}
}
