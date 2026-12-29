//go:build windows

package discovery

import (
	"bytes"
	"context"
	"encoding/csv"
	"os/exec"
	"strings"
	"time"
)

func scanHostProcesses(ctx context.Context) []string {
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
	seen := make(map[string]struct{})
	var names []string
	for _, rec := range records {
		if len(rec) == 0 {
			continue
		}
		name := strings.TrimSpace(rec[0])
		if name == "" {
			continue
		}
		lower := strings.ToLower(name)
		if _, ok := seen[lower]; ok {
			continue
		}
		seen[lower] = struct{}{}
		names = append(names, name)
	}
	return names
}
