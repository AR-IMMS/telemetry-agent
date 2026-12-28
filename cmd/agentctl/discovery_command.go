package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/ar-imms/telemetry-agent/internal/identity/discovery"
)

func runDiscovery(
	ctx context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
) int {
	flags := flag.NewFlagSet("discovery", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: agentctl discovery [--json]")
		fmt.Fprintln(stderr, "\nInspect running host stacks and Docker workloads supported by AR-IMMS.")
	}
	jsonOutput := flags.Bool("json", false, "emit JSON output")
	if err := parseCompatibilityFlags(flags, args); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 0 {
		return usageError(stderr, flags, "discovery does not accept positional arguments")
	}

	report := discovery.NewDefaultDetector().Scan(ctx)
	if *jsonOutput {
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(report); err != nil {
			fmt.Fprintf(stderr, "encode discovery JSON: %v\n", err)
			return 1
		}
		return 0
	}

	fmt.Fprintf(stdout, "Docker access: %s\n", report.DockerAccess)
	fmt.Fprintf(stdout, "Scanned at:    %s\n", report.ScannedAt.Format("2006-01-02T15:04:05Z07:00"))
	if len(report.DetectedStacks) == 0 {
		fmt.Fprintln(stdout, "No stacks detected.")
		return 0
	}
	fmt.Fprintln(stdout, "\nSTACK        SUPPORTED  SOURCE            CONFIDENCE  NAME")
	for _, s := range report.DetectedStacks {
		name := s.Name
		if s.ContainerName != "" {
			name = fmt.Sprintf("%s (%s)", s.Name, s.ContainerName)
		}
		fmt.Fprintf(stdout, "%-12s %-9t  %-16s  %-10s  %s\n",
			s.Stack, s.Supported, s.Source, s.Confidence, strings.TrimSpace(name))
	}
	return 0
}
