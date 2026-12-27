package agentlifecycle

import (
	"runtime"

	"github.com/ar-imms/telemetry-agent/internal/runtime/provisioning"
)

func expectedCollectorVersion() string {
	if runtime.GOOS == "linux" {
		return provisioning.PinnedCollectorVersion
	}
	return "0.160.0"
}
