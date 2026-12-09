package agentlifecycle

import "runtime"

func expectedCollectorVersion() string {
	if runtime.GOOS == "linux" {
		return "0.1.0"
	}
	return "0.160.0"
}
