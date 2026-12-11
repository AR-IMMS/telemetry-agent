//go:build linux

package agentinstallation

const linuxDefaultPathSymlink = "/usr/local/bin/agentctl"

type linuxPathRegistrar struct{}

func defaultPathRegistrar() PathRegistrar {
	return linuxPathRegistrar{}
}

func (linuxPathRegistrar) EnsureOnPath(layout Layout) error {
	return ensureSymlinkOnPath(linuxDefaultPathSymlink, layout.AgentBinaryPath)
}

func (linuxPathRegistrar) RemoveFromPath(installDir string) error {
	return removeSymlinkFromPath(linuxDefaultPathSymlink, installDir)
}
