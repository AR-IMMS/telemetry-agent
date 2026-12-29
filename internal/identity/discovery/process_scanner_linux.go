//go:build linux

package discovery

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const maxCmdlineBytes = 4096

func scanHostProcesses(ctx context.Context) []string {
	details := scanHostProcessDetails(ctx)
	seen := make(map[string]struct{}, len(details))
	out := make([]string, 0, len(details))
	for _, p := range details {
		if p.Name == "" {
			continue
		}
		if _, ok := seen[p.Name]; ok {
			continue
		}
		seen[p.Name] = struct{}{}
		out = append(out, p.Name)
	}
	return out
}

func scanHostProcessDetails(ctx context.Context) []ProcessInfo {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	var out []ProcessInfo
	for _, entry := range entries {
		if ctx != nil && ctx.Err() != nil {
			return out
		}
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		procDir := filepath.Join("/proc", entry.Name())
		commBytes, err := os.ReadFile(filepath.Join(procDir, "comm"))
		if err != nil {
			continue
		}
		name := strings.TrimSpace(string(commBytes))
		if name == "" {
			continue
		}
		var cmdline string
		if f, cmdErr := os.Open(filepath.Join(procDir, "cmdline")); cmdErr == nil {
			rawCmd, readErr := io.ReadAll(io.LimitReader(f, maxCmdlineBytes))
			_ = f.Close()
			if readErr == nil {
				cmdline = SanitizeCmdline(string(rawCmd))
			}
		}
		out = append(out, ProcessInfo{
			PID:     pid,
			Name:    name,
			Cmdline: cmdline,
		})
	}
	return out
}
