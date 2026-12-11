package main

import (
	"bufio"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/identity/host"
	"github.com/ar-imms/telemetry-agent/internal/runtime/provisioning"
	agentinstallation "github.com/ar-imms/telemetry-agent/internal/runtime/service"
)

func handleFlagParseError(err error) int {
	if errors.Is(err, flag.ErrHelp) {
		return 0
	}
	return 2
}

func runVersion(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("version", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: agentctl version")
	}
	if err := parseCompatibilityFlags(flags, args); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 0 {
		return usageError(stderr, flags, "version does not accept positional arguments")
	}

	agentVersion := "dev"
	if info, ok := debug.ReadBuildInfo(); ok && info != nil {
		if v := strings.TrimSpace(info.Main.Version); v != "" && v != "(devel)" {
			agentVersion = v
		}
	}
	platform := identity.PlatformInfo{OS: runtime.GOOS, Architecture: runtime.GOARCH}
	collectorVersion := "unknown"
	if art, err := provisioning.SelectArtifact(platform); err == nil && art.Version != "" {
		collectorVersion = art.Version
	}
	supervisorVersion := "unknown"
	if art, err := provisioning.SelectSupervisorArtifact(platform); err == nil && art.Version != "" {
		supervisorVersion = art.Version
	}

	fmt.Fprintf(stdout, "agentctl %s (%s/%s, %s)\n", agentVersion, runtime.GOOS, runtime.GOARCH, runtime.Version())
	fmt.Fprintf(stdout, "pinned collector:  ar-imms-otelcol %s\n", collectorVersion)
	fmt.Fprintf(stdout, "pinned supervisor: opampsupervisor %s\n", supervisorVersion)
	return 0
}

func runLogs(_ context.Context, args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("logs", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "usage: agentctl logs [--lines <n>] [--state-path <path>]")
	}
	lines := flags.Int("lines", 50, "number of trailing log lines to show")
	flags.IntVar(lines, "n", 50, "shorthand for --lines")
	statePath := flags.String("state-path", agentinstallation.DefaultStatePath(), "Agent lifecycle state path")

	if err := parseCompatibilityFlags(flags, args); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 0 {
		return usageError(stderr, flags, "logs does not accept positional arguments")
	}
	if *lines <= 0 {
		return usageError(stderr, flags, "--lines must be greater than zero")
	}

	logPath := filepath.Join(filepath.Dir(strings.TrimSpace(*statePath)), "service-debug.log")
	file, err := os.Open(logPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			fmt.Fprintf(stdout, "No service log found at %s\n", logPath)
			return 0
		}
		fmt.Fprintf(stderr, "read service log %s: %v\n", logPath, err)
		return 1
	}
	defer file.Close()

	ring := make([]string, 0, *lines)
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	for scanner.Scan() {
		if len(ring) == *lines {
			ring = append(ring[1:], scanner.Text())
		} else {
			ring = append(ring, scanner.Text())
		}
	}
	if err := scanner.Err(); err != nil {
		fmt.Fprintf(stderr, "scan service log %s: %v\n", logPath, err)
		return 1
	}
	for _, line := range ring {
		fmt.Fprintln(stdout, line)
	}
	return 0
}
