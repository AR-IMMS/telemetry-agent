//go:build !linux

package discovery

import "context"

func scanListeningSockets(_ context.Context) []ListeningSocket {
	return nil
}
