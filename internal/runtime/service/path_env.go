package agentinstallation

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// PathRegistrar exposes the installed agentctl binary on the system PATH and
// removes that registration during uninstall.
type PathRegistrar interface {
	EnsureOnPath(layout Layout) error
	RemoveFromPath(installDir string) error
}

// AppendPathEntry idempotently appends dir to a separator-delimited PATH value.
// Returns the updated PATH string and whether any modification was made.
func AppendPathEntry(currentPath, dir string, sep rune, caseInsensitive bool) (string, bool) {
	target := normalizePathEntry(dir, caseInsensitive)
	if target == "" {
		return currentPath, false
	}
	cleanDir := strings.TrimSpace(dir)
	parts := splitPathEntries(currentPath, sep)
	for _, entry := range parts {
		if normalizePathEntry(entry, caseInsensitive) == target {
			return currentPath, false
		}
	}
	parts = append(parts, cleanDir)
	return strings.Join(parts, string(sep)), true
}

// RemovePathEntry idempotently removes every entry matching dir from a
// separator-delimited PATH value.
func RemovePathEntry(currentPath, dir string, sep rune, caseInsensitive bool) (string, bool) {
	target := normalizePathEntry(dir, caseInsensitive)
	if target == "" {
		return currentPath, false
	}
	parts := splitPathEntries(currentPath, sep)
	kept := make([]string, 0, len(parts))
	changed := false
	for _, entry := range parts {
		if normalizePathEntry(entry, caseInsensitive) == target {
			changed = true
			continue
		}
		kept = append(kept, entry)
	}
	if !changed {
		return currentPath, false
	}
	return strings.Join(kept, string(sep)), true
}

func splitPathEntries(raw string, sep rune) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	rawParts := strings.Split(raw, string(sep))
	parts := make([]string, 0, len(rawParts))
	for _, p := range rawParts {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			parts = append(parts, trimmed)
		}
	}
	return parts
}

func normalizePathEntry(entry string, caseInsensitive bool) string {
	trimmed := strings.TrimSpace(entry)
	if trimmed == "" {
		return ""
	}
	trimmed = strings.TrimRight(trimmed, `/\`)
	if caseInsensitive {
		trimmed = strings.ToLower(trimmed)
	}
	return trimmed
}

func ensureSymlinkOnPath(linkPath, targetPath string) error {
	targetPath = strings.TrimSpace(targetPath)
	if targetPath == "" {
		return fmt.Errorf("agentctl binary path is required for PATH symlink")
	}
	if err := os.MkdirAll(filepath.Dir(linkPath), 0o755); err != nil {
		return fmt.Errorf("create PATH symlink directory: %w", err)
	}
	if info, err := os.Lstat(linkPath); err == nil {
		if info.Mode()&os.ModeSymlink == 0 {
			return fmt.Errorf("refusing to overwrite non-symlink file at %s", linkPath)
		}
		if existing, readErr := os.Readlink(linkPath); readErr == nil && existing == targetPath {
			return nil
		}
	} else if !os.IsNotExist(err) {
		return fmt.Errorf("inspect PATH symlink %s: %w", linkPath, err)
	}

	tmpLink := linkPath + ".arimms.tmp"
	_ = os.Remove(tmpLink)
	if err := os.Symlink(targetPath, tmpLink); err != nil {
		return fmt.Errorf("create temporary PATH symlink: %w", err)
	}
	if err := os.Rename(tmpLink, linkPath); err != nil {
		_ = os.Remove(tmpLink)
		return fmt.Errorf("activate PATH symlink %s: %w", linkPath, err)
	}
	return nil
}

func removeSymlinkFromPath(linkPath, installDir string) error {
	info, err := os.Lstat(linkPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("inspect PATH symlink %s: %w", linkPath, err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		return nil
	}
	target, err := os.Readlink(linkPath)
	if err != nil {
		return fmt.Errorf("read PATH symlink %s: %w", linkPath, err)
	}
	cleanDir := strings.TrimRight(filepath.Clean(installDir), `/\`)
	cleanTarget := filepath.Clean(target)
	if cleanDir != "" && (cleanTarget == cleanDir || strings.HasPrefix(cleanTarget, cleanDir+string(filepath.Separator))) {
		if err := os.Remove(linkPath); err != nil && !os.IsNotExist(err) {
			return fmt.Errorf("remove PATH symlink %s: %w", linkPath, err)
		}
	}
	return nil
}
