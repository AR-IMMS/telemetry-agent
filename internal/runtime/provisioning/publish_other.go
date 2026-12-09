//go:build !windows

package provisioning

func isRetryablePublishRenameError(error) bool {
	return false
}
