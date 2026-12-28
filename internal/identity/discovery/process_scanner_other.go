//go:build !linux && !windows

package discovery

import "context"

func scanHostProcesses(_ context.Context) []string {
	return nil
}
