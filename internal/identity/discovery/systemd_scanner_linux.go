//go:build linux

package discovery

import (
	"context"
	"os/exec"
	"strings"
	"time"
)

func scanSystemdUnits(ctx context.Context) []SystemdUnit {
	if _, err := exec.LookPath("systemctl"); err != nil {
		return nil
	}
	scanCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(scanCtx, "systemctl", "list-units", "--type=service", "--state=running", "--no-legend", "--no-pager")
	out, err := cmd.Output()
	if err != nil {
		return nil
	}
	var units []SystemdUnit
	for _, line := range strings.Split(string(out), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 4 {
			continue
		}
		name := strings.TrimSpace(fields[0])
		if name == "" || !strings.HasSuffix(name, ".service") {
			continue
		}
		units = append(units, SystemdUnit{
			Name:     name,
			SubState: strings.TrimSpace(fields[3]),
		})
	}
	return units
}
