//go:build !linux

package discovery

import "context"

func scanSystemdUnits(_ context.Context) []SystemdUnit {
	return nil
}
