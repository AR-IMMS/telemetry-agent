//go:build windows

package discovery

import (
	"bytes"
	"context"
	"encoding/csv"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

func scanHostProcesses(ctx context.Context) []string {
	details := scanHostProcessDetails(ctx)
	seen := make(map[string]struct{}, len(details))
	var names []string
	for _, p := range details {
		lower := strings.ToLower(p.Name)
		if _, ok := seen[lower]; ok {
			continue
		}
		seen[lower] = struct{}{}
		names = append(names, p.Name)
	}
	return names
}

func scanHostProcessDetails(ctx context.Context) []ProcessInfo {
	scanCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(scanCtx, "tasklist", "/FO", "CSV", "/NH")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	reader := csv.NewReader(bytes.NewReader(out))
	records, err := reader.ReadAll()
	if err != nil {
		return nil
	}
	var procs []ProcessInfo
	for _, rec := range records {
		if len(rec) == 0 {
			continue
		}
		name := strings.TrimSpace(rec[0])
		if name == "" {
			continue
		}
		pid := 0
		if len(rec) > 1 {
			pid, _ = strconv.Atoi(strings.TrimSpace(rec[1]))
		}
		procs = append(procs, ProcessInfo{PID: pid, Name: name})
	}
	return procs
}
