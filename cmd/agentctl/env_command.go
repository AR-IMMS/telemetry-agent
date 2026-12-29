package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	credentialstore "github.com/ar-imms/telemetry-agent/internal/identity/credentials"
	"github.com/ar-imms/telemetry-agent/internal/identity/secrets"
	agentlifecycle "github.com/ar-imms/telemetry-agent/internal/runtime/collector/activation"
	agentservice "github.com/ar-imms/telemetry-agent/internal/runtime/service"
)

func runEnv(
	_ context.Context,
	args []string,
	stdout io.Writer,
	stderr io.Writer,
	deps dependencies,
) int {
	if len(args) == 0 {
		writeEnvHelp(stderr)
		return 2
	}

	switch args[0] {
	case "set":
		return runEnvSet(args[1:], stdout, stderr, deps)
	case "unset":
		return runEnvUnset(args[1:], stdout, stderr)
	case "list":
		return runEnvList(args[1:], stdout, stderr)
	case "help", "-h", "--help":
		writeEnvHelp(stdout)
		return 0
	default:
		fmt.Fprintf(stderr, "usage error: unknown env subcommand %q\n", args[0])
		writeEnvHelp(stderr)
		return 2
	}
}

func writeEnvHelp(out io.Writer) {
	fmt.Fprint(out, `Usage:
  agentctl env <subcommand> [options]

Manage protected local Collector environment variables (<data_dir>/credentials/collector.env).
Values are read from stdin so secrets never appear in process arguments.

Subcommands:
  set <NAME>     Read a variable value from stdin and store it in collector.env.
  unset <NAME>   Remove a variable from collector.env.
  list           List configured variable names (values are never printed).
`)
}

func runEnvSet(args []string, stdout, stderr io.Writer, deps dependencies) int {
	flags := flag.NewFlagSet("env set", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: agentctl env set <NAME> [--state-path <path>]")
		fmt.Fprintln(stderr, "Reads the variable value from stdin.")
	}
	statePath := flags.String("state-path", agentservice.DefaultStatePath(), "persistent Agent state path")

	reordered := reorderEnvFlags(args, map[string]bool{"--state-path": true, "-state-path": true})
	if err := parseCompatibilityFlags(flags, reordered); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 1 {
		return usageError(stderr, flags, "env set requires exactly one variable name")
	}
	if strings.TrimSpace(*statePath) == "" {
		return usageError(stderr, flags, "--state-path must not be empty")
	}

	name := strings.TrimSpace(flags.Arg(0))
	if err := agentlifecycle.ValidateCollectorEnvName(name); err != nil {
		fmt.Fprintf(stderr, "usage error: %v\n", err)
		return 2
	}

	stdin := deps.stdin
	if stdin == nil {
		stdin = os.Stdin
	}
	rawInput, err := io.ReadAll(io.LimitReader(stdin, agentlifecycle.MaxCollectorEnvBytes+1))
	if err != nil {
		fmt.Fprintf(stderr, "read stdin for %s: %v\n", name, err)
		return 1
	}
	defer clear(rawInput)
	if len(rawInput) > agentlifecycle.MaxCollectorEnvBytes {
		fmt.Fprintf(stderr, "env set %s: value exceeds maximum size of %d bytes\n", name, agentlifecycle.MaxCollectorEnvBytes)
		return 2
	}

	value := strings.TrimSuffix(string(rawInput), "\n")
	value = strings.TrimSuffix(value, "\r")
	if err := agentlifecycle.ValidateCollectorEnvValue(value); err != nil {
		fmt.Fprintf(stderr, "usage error: invalid value for %s: %v\n", name, err)
		return 2
	}

	entries, err := loadExistingCollectorEnvMap(*statePath)
	if err != nil {
		fmt.Fprintf(stderr, "env set %s: %v\n", name, err)
		return 1
	}
	if _, exists := entries[name]; !exists && len(entries) >= agentlifecycle.MaxCollectorEnvEntries {
		fmt.Fprintf(stderr, "env set %s: exceeds maximum of %d entries\n", name, agentlifecycle.MaxCollectorEnvEntries)
		return 1
	}
	entries[name] = value

	encoded := agentlifecycle.FormatCollectorEnv(entries)
	defer clear(encoded)
	if _, err := credentialstore.New(*statePath).WriteCollectorEnvBytes(encoded); err != nil {
		fmt.Fprintf(stderr, "env set %s: %v\n", name, err)
		return 1
	}
	fmt.Fprintf(stdout, "Set environment variable %s\n", name)
	return 0
}

func runEnvUnset(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("env unset", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: agentctl env unset <NAME> [--state-path <path>]")
	}
	statePath := flags.String("state-path", agentservice.DefaultStatePath(), "persistent Agent state path")

	reordered := reorderEnvFlags(args, map[string]bool{"--state-path": true, "-state-path": true})
	if err := parseCompatibilityFlags(flags, reordered); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 1 {
		return usageError(stderr, flags, "env unset requires exactly one variable name")
	}
	if strings.TrimSpace(*statePath) == "" {
		return usageError(stderr, flags, "--state-path must not be empty")
	}

	name := strings.TrimSpace(flags.Arg(0))
	if err := agentlifecycle.ValidateCollectorEnvName(name); err != nil {
		fmt.Fprintf(stderr, "usage error: %v\n", err)
		return 2
	}

	entries, err := loadExistingCollectorEnvMap(*statePath)
	if err != nil {
		fmt.Fprintf(stderr, "env unset %s: %v\n", name, err)
		return 1
	}
	delete(entries, name)

	store := credentialstore.New(*statePath)
	if len(entries) == 0 {
		if err := store.DeleteCollectorEnv(); err != nil {
			fmt.Fprintf(stderr, "env unset %s: %v\n", name, err)
			return 1
		}
	} else {
		encoded := agentlifecycle.FormatCollectorEnv(entries)
		defer clear(encoded)
		if _, err := store.WriteCollectorEnvBytes(encoded); err != nil {
			fmt.Fprintf(stderr, "env unset %s: %v\n", name, err)
			return 1
		}
	}
	fmt.Fprintf(stdout, "Unset environment variable %s\n", name)
	return 0
}

func runEnvList(args []string, stdout, stderr io.Writer) int {
	flags := flag.NewFlagSet("env list", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {
		fmt.Fprintln(stderr, "Usage: agentctl env list [--state-path <path>] [--json]")
	}
	statePath := flags.String("state-path", agentservice.DefaultStatePath(), "persistent Agent state path")
	jsonOutput := flags.Bool("json", false, "emit JSON output")

	if err := parseCompatibilityFlags(flags, args); err != nil {
		return handleFlagParseError(err)
	}
	if flags.NArg() != 0 {
		return usageError(stderr, flags, "env list does not accept positional arguments")
	}
	if strings.TrimSpace(*statePath) == "" {
		return usageError(stderr, flags, "--state-path must not be empty")
	}

	provider, err := secrets.BuildDefaultProvider(*statePath)
	if err != nil {
		fmt.Fprintf(stderr, "env list: %v\n", err)
		return 1
	}
	keySources, err := provider.ListKeySources(context.Background())
	if err != nil {
		fmt.Fprintf(stderr, "env list: %v\n", err)
		return 1
	}
	names := make([]string, 0, len(keySources))
	for _, ks := range keySources {
		names = append(names, ks.Key)
	}

	if *jsonOutput {
		payload := struct {
			Variables []string            `json:"variables"`
			Sources   []secrets.KeySource `json:"sources,omitempty"`
		}{Variables: names, Sources: keySources}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(payload); err != nil {
			fmt.Fprintf(stderr, "encode env list JSON: %v\n", err)
			return 1
		}
		return 0
	}

	for _, ks := range keySources {
		fmt.Fprintf(stdout, "%s  [%s]\n", ks.Key, ks.Source)
	}
	return 0
}

func loadExistingCollectorEnvMap(statePath string) (map[string]string, error) {
	raw, err := credentialstore.New(statePath).ReadCollectorEnvBytes()
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return map[string]string{}, nil
		}
		return nil, err
	}
	defer clear(raw)

	entries, _, err := agentlifecycle.ParseCollectorEnv(raw)
	if err != nil {
		return nil, err
	}
	return entries, nil
}

func reorderEnvFlags(args []string, valueFlags map[string]bool) []string {
	var flagPart []string
	var posPart []string
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--" {
			posPart = append(posPart, args[i+1:]...)
			break
		}
		if strings.HasPrefix(arg, "-") {
			flagPart = append(flagPart, arg)
			if !strings.Contains(arg, "=") && valueFlags[arg] && i+1 < len(args) {
				i++
				flagPart = append(flagPart, args[i])
			}
			continue
		}
		posPart = append(posPart, arg)
	}
	return append(flagPart, posPart...)
}
