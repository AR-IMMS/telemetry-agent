//go:build !windows

package tui

import "fmt"

func clipboardText() (string, error) {
	return "", fmt.Errorf("use your terminal's paste shortcut")
}
