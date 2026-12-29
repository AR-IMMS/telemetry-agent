package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	agentinstallation "github.com/ar-imms/telemetry-agent/internal/runtime/service"
)

const (
	uninstallTrampolineEnv = "AR_IMMS_UNINSTALL_TRAMPOLINE"
	uninstallParentPIDEnv  = "AR_IMMS_UNINSTALL_PARENT_PID"
)

type uninstallTrampolineSpawner func(
	tempBinary string,
	args []string,
	env []string,
	stdout io.Writer,
	stderr io.Writer,
) error

func isUninstallTrampolineChild() bool {
	return os.Getenv(uninstallTrampolineEnv) == "1"
}

func waitIfTrampolineChild() {
	if !isUninstallTrampolineChild() {
		return
	}
	rawPID := strings.TrimSpace(os.Getenv(uninstallParentPIDEnv))
	if rawPID == "" {
		return
	}
	pid, err := strconv.Atoi(rawPID)
	if err != nil || pid <= 0 {
		return
	}
	waitForParentProcessExit(pid, 5*time.Second)
}

func cleanupIfTrampolineChild(currentExe func() (string, error)) {
	if !isUninstallTrampolineChild() || currentExe == nil {
		return
	}
	exePath, err := currentExe()
	if err != nil || strings.TrimSpace(exePath) == "" {
		return
	}
	scheduleTempBinaryCleanup(exePath)
}

func maybeHandoffSelfUninstall(
	statePath string,
	timeout time.Duration,
	purge bool,
	skipRemoteNotify bool,
	currentExe func() (string, error),
	stdout io.Writer,
	stderr io.Writer,
	spawn uninstallTrampolineSpawner,
) (bool, error) {
	if isUninstallTrampolineChild() || currentExe == nil {
		return false, nil
	}

	executablePath, err := currentExe()
	if err != nil || strings.TrimSpace(executablePath) == "" {
		return false, nil
	}
	if resolved, resolveErr := filepath.EvalSymlinks(executablePath); resolveErr == nil {
		executablePath = resolved
	}

	state, err := newAgentStateStore(statePath).Load()
	if err != nil || state.Installation == nil {
		return false, nil
	}

	inst := *state.Installation
	if resolved, resolveErr := filepath.EvalSymlinks(inst.BinaryPath); resolveErr == nil {
		inst.BinaryPath = resolved
	}

	err = agentinstallation.ValidateExternalUninstaller(
		executablePath,
		inst,
	)
	if !errors.Is(err, agentinstallation.ErrInstalledAgentCannotUninstall) {
		return false, nil
	}

	tempBinary, err := copyExecutableToTemp(executablePath)
	if err != nil {
		return false, fmt.Errorf("prepare temporary uninstaller: %w", err)
	}

	if spawn == nil {
		spawn = startDetachedTrampoline
	}

	args := buildTrampolineUninstallArgs(statePath, timeout, purge, skipRemoteNotify)
	env := append(
		os.Environ(),
		uninstallTrampolineEnv+"=1",
		fmt.Sprintf("%s=%d", uninstallParentPIDEnv, os.Getpid()),
	)

	if err := spawn(tempBinary, args, env, stdout, stderr); err != nil {
		_ = os.Remove(tempBinary)
		return false, fmt.Errorf("launch temporary uninstaller: %w", err)
	}

	return true, nil
}

func buildTrampolineUninstallArgs(
	statePath string,
	timeout time.Duration,
	purge bool,
	skipRemoteNotify bool,
) []string {
	args := []string{
		"uninstall",
		"--state-path", statePath,
		"--timeout", timeout.String(),
		"--yes",
	}
	if purge {
		args = append(args, "--purge")
	}
	if skipRemoteNotify {
		args = append(args, "--skip-remote-notify")
	}
	return args
}

func copyExecutableToTemp(sourcePath string) (string, error) {
	src, err := os.Open(sourcePath)
	if err != nil {
		return "", err
	}
	defer src.Close()

	ext := filepath.Ext(sourcePath)
	dst, err := os.CreateTemp("", "agentctl-uninstall-*"+ext)
	if err != nil {
		return "", err
	}
	tempPath := dst.Name()

	if _, err := io.Copy(dst, src); err != nil {
		_ = dst.Close()
		_ = os.Remove(tempPath)
		return "", err
	}
	if err := dst.Chmod(0o755); err != nil {
		_ = dst.Close()
		_ = os.Remove(tempPath)
		return "", err
	}
	if err := dst.Close(); err != nil {
		_ = os.Remove(tempPath)
		return "", err
	}
	return tempPath, nil
}

func startDetachedTrampoline(
	tempBinary string,
	args []string,
	env []string,
	stdout io.Writer,
	stderr io.Writer,
) error {
	cmd := exec.Command(tempBinary, args...)
	cmd.Env = env
	cmd.Stdout = stdout
	cmd.Stderr = stderr
	cmd.SysProcAttr = detachedSysProcAttr()
	return cmd.Start()
}
