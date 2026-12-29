package secrets

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// FileDirProviderName is the canonical source name for mounted secret directories.
const FileDirProviderName = "file_dir"

// FileDirProvider reads one secret per regular file from a directory such as
// HashiCorp Vault Agent Injector mounts, Docker Secrets (/run/secrets),
// Kubernetes Secrets Store CSI mounts, or systemd LoadCredential=.
type FileDirProvider struct {
	dir string
}

// NewFileDirProvider constructs a FileDirProvider for dir.
func NewFileDirProvider(dir string) FileDirProvider {
	return FileDirProvider{dir: strings.TrimSpace(dir)}
}

// Name returns "file_dir".
func (p FileDirProvider) Name() string { return FileDirProviderName }

// ResolveAll reads non-hidden, non-symlink regular files whose names match
// valid env variable names. Empty dir returns an empty map.
func (p FileDirProvider) ResolveAll(_ context.Context) (map[string]string, error) {
	result := make(map[string]string)
	if p.dir == "" {
		return result, nil
	}
	info, err := os.Lstat(p.dir)
	if err != nil {
		return nil, fmt.Errorf("stat secret directory %q: %w", p.dir, err)
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("secret directory %q must not be a symlink", p.dir)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("secret path %q is not a directory", p.dir)
	}
	dirEntries, err := os.ReadDir(p.dir)
	if err != nil {
		return nil, fmt.Errorf("read secret directory %q: %w", p.dir, err)
	}

	totalBytes := 0
	for _, entry := range dirEntries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("secret entry %q must not be a symlink", name)
		}
		if entry.IsDir() {
			continue
		}
		if err := ValidateName(name); err != nil {
			return nil, fmt.Errorf("secret file %q rejected: %w", name, err)
		}
		fullPath := filepath.Join(p.dir, name)
		fi, err := os.Lstat(fullPath)
		if err != nil {
			return nil, fmt.Errorf("stat secret file %q: %w", name, err)
		}
		if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
			return nil, fmt.Errorf("secret file %q must be a regular non-symlink file", name)
		}
		if fi.Size() > MaxFileBytes {
			return nil, fmt.Errorf("secret file %q exceeds max size of %d bytes", name, MaxFileBytes)
		}
		raw, err := os.ReadFile(fullPath)
		if err != nil {
			return nil, fmt.Errorf("read secret file %q: %w", name, err)
		}
		val := strings.TrimRight(string(raw), "\r\n")
		clear(raw)
		if err := ValidateValue(val); err != nil {
			return nil, fmt.Errorf("secret file %q has invalid value: %w", name, err)
		}
		totalBytes += len(val)
		if totalBytes > MaxTotalBytes {
			return nil, fmt.Errorf("secret directory %q exceeds max total size of %d bytes", p.dir, MaxTotalBytes)
		}
		if len(result) >= MaxEntries {
			return nil, fmt.Errorf("secret directory %q exceeds maximum of %d entries", p.dir, MaxEntries)
		}
		result[name] = val
	}
	return result, nil
}

// ListKeys returns sorted key names from the secret directory (never values).
func (p FileDirProvider) ListKeys(ctx context.Context) ([]string, error) {
	entries, err := p.ResolveAll(ctx)
	if err != nil {
		return nil, err
	}
	return SortedKeys(entries), nil
}

// Fingerprint computes a SHA-256 digest of resolved file_dir secrets.
func (p FileDirProvider) Fingerprint(ctx context.Context) (string, error) {
	entries, err := p.ResolveAll(ctx)
	if err != nil {
		return "invalid", err
	}
	return ComputeFingerprint(entries), nil
}
