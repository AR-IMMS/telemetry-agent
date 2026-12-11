//go:build !windows && !linux

package agentinstallation

type noopPathRegistrar struct{}

func defaultPathRegistrar() PathRegistrar {
	return noopPathRegistrar{}
}

func (noopPathRegistrar) EnsureOnPath(Layout) error   { return nil }
func (noopPathRegistrar) RemoveFromPath(string) error { return nil }
