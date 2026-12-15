package credentials

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	// CollectorEnvFileName is the protected dotenv file loaded into the
	// managed Collector Supervisor environment.
	CollectorEnvFileName = "collector.env"

	// MaxCollectorEnvBytes bounds the size of collector.env.
	MaxCollectorEnvBytes = 64 * 1024
)

// CollectorEnvPath returns the path to collector.env under the credentials directory.
func (s Store) CollectorEnvPath() string {
	if strings.TrimSpace(s.directory) == "" {
		return ""
	}
	return filepath.Join(s.directory, CollectorEnvFileName)
}

// ReadCollectorEnvBytes reads collector.env after enforcing strict directory and
// file ownership/ACL protections without mutating permissions.
func (s Store) ReadCollectorEnvBytes() ([]byte, error) {
	if strings.TrimSpace(s.directory) == "" {
		return nil, fmt.Errorf("credential directory is required")
	}
	path := filepath.Join(s.directory, CollectorEnvFileName)
	if _, err := os.Lstat(path); err != nil {
		if os.IsNotExist(err) {
			return nil, os.ErrNotExist
		}
		return nil, fmt.Errorf("stat %s: %w", CollectorEnvFileName, err)
	}
	if err := secureDirectory(s.directory); err != nil {
		return nil, fmt.Errorf("secure credential directory: %w", err)
	}
	content, err := readCollectorEnvFile(s.directory, path)
	if err != nil {
		return nil, err
	}
	if len(content) > MaxCollectorEnvBytes {
		clear(content)
		return nil, fmt.Errorf("%s exceeds maximum size of %d bytes", CollectorEnvFileName, MaxCollectorEnvBytes)
	}
	return content, nil
}

// WriteCollectorEnvBytes atomically writes collector.env with strict service-scoped protections.
func (s Store) WriteCollectorEnvBytes(content []byte) (string, error) {
	if strings.TrimSpace(s.directory) == "" {
		return "", fmt.Errorf("credential directory is required")
	}
	if len(content) > MaxCollectorEnvBytes {
		return "", fmt.Errorf("%s exceeds maximum size of %d bytes", CollectorEnvFileName, MaxCollectorEnvBytes)
	}
	if err := secureDirectory(s.directory); err != nil {
		return "", fmt.Errorf("secure credential directory: %w", err)
	}
	path := filepath.Join(s.directory, CollectorEnvFileName)
	if err := writeAtomicFile(s.directory, path, content); err != nil {
		return "", fmt.Errorf("persist %s: %w", CollectorEnvFileName, err)
	}
	return path, nil
}

// DeleteCollectorEnv removes collector.env idempotently and syncs the directory entry.
func (s Store) DeleteCollectorEnv() error {
	if strings.TrimSpace(s.directory) == "" {
		return fmt.Errorf("credential directory is required")
	}
	if err := secureDirectory(s.directory); err != nil {
		return fmt.Errorf("secure credential directory: %w", err)
	}
	path := filepath.Join(s.directory, CollectorEnvFileName)
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return fmt.Errorf("delete %s: %w", CollectorEnvFileName, err)
	}
	if err := syncDirectory(s.directory); err != nil {
		return fmt.Errorf("sync credential directory after %s removal: %w", CollectorEnvFileName, err)
	}
	return nil
}
