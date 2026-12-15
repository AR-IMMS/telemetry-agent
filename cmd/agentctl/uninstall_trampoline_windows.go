//go:build windows

package main

import (
	"fmt"
	"os/exec"
	"syscall"
	"time"
)

const windowsDetachedProcess = 0x00000008

func detachedSysProcAttr() *syscall.SysProcAttr {
	return &syscall.SysProcAttr{
		CreationFlags: windowsDetachedProcess,
	}
}

func waitForParentProcessExit(pid int, maxWait time.Duration) {
	handle, err := syscall.OpenProcess(syscall.SYNCHRONIZE, false, uint32(pid))
	if err != nil {
		time.Sleep(300 * time.Millisecond)
		return
	}
	defer func() {
		_ = syscall.CloseHandle(handle)
	}()

	ms := uint32(maxWait.Milliseconds())
	if ms == 0 {
		ms = 1000
	}
	_, _ = syscall.WaitForSingleObject(handle, ms)
}

func scheduleTempBinaryCleanup(tempBinary string) {
	cmdLine := fmt.Sprintf(`ping -n 2 127.0.0.1 >nul & del /f /q "%s"`, tempBinary)
	cmd := exec.Command("cmd.exe", "/C", cmdLine)
	cmd.SysProcAttr = detachedSysProcAttr()
	_ = cmd.Start()
}
