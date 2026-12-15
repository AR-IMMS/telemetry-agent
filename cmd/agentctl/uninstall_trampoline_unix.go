//go:build !windows

package main

import (
	"os"
	"syscall"
	"time"
)

func detachedSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		Setsid: true,
	}
}

func waitForParentProcessExit(pid int, maxWait time.Duration) {
	deadline := time.Now().Add(maxWait)
	for time.Now().Before(deadline) {
		if err := syscall.Kill(pid, 0); err != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func scheduleTempBinaryCleanup(tempBinary string) {
	_ = os.Remove(tempBinary)
}
