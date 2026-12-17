package agentinstallation

import (
	"context"
	"os"
	"path"
	"reflect"
	"strings"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/identity/host"
)

func TestSystemdServiceInstallerWritesReloadsEnablesAndStarts(
	t *testing.T,
) {
	layout, err := DefaultLayout(identity.PlatformInfo{
		OS: "linux",
	})
	if err != nil {
		t.Fatalf("DefaultLayout() error = %v", err)
	}

	var gotPath string
	var gotContent []byte
	var gotMode os.FileMode
	var commands []systemdCommand

	installer := systemdServiceInstaller{
		unitDirectory: "/test/systemd",
		writeFile: func(
			path string,
			content []byte,
			mode os.FileMode,
		) error {
			gotPath = path
			gotContent = append([]byte(nil), content...)
			gotMode = mode

			return nil
		},
		run: func(
			_ context.Context,
			command systemdCommand,
		) error {
			commands = append(commands, command)

			return nil
		},
	}

	if err := installer.Install(context.Background(), layout); err != nil {
		t.Fatalf("Install() error = %v", err)
	}

	if got, want := gotPath,
		"/test/systemd/ar-imms-telemetry-agent.service"; got != want {
		t.Fatalf("unit path = %q, want %q", got, want)
	}
	if got, want := gotMode, os.FileMode(0o644); got != want {
		t.Fatalf("unit mode = %o, want %o", got, want)
	}

	wantUnit, err := RenderSystemdUnit(layout)
	if err != nil {
		t.Fatalf("RenderSystemdUnit() error = %v", err)
	}
	if got, want := string(gotContent), wantUnit; got != want {
		t.Fatalf("unit content = %q, want %q", got, want)
	}

	wantCommands := []systemdCommand{
		{
			Executable: "systemctl",
			Args:       []string{"daemon-reload"},
		},
		{
			Executable: "systemctl",
			Args: []string{
				"enable",
				"ar-imms-telemetry-agent.service",
			},
		},
		{
			Executable: "systemctl",
			Args: []string{
				"restart",
				"ar-imms-telemetry-agent.service",
			},
		},
	}

	if !reflect.DeepEqual(commands, wantCommands) {
		t.Fatalf("commands = %#v, want %#v", commands, wantCommands)
	}
}

func TestSystemdServiceInstallerStopsExistingUnitBeforeReplacement(t *testing.T) {
	layout, err := DefaultLayout(identity.PlatformInfo{OS: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	unitDirectory := t.TempDir()
	unitPath := path.Join(unitDirectory, layout.ServiceName+".service")
	if err := os.WriteFile(unitPath, []byte("existing unit"), 0o600); err != nil {
		t.Fatal(err)
	}
	var commands []systemdCommand
	installer := systemdServiceInstaller{
		unitDirectory: unitDirectory,
		run: func(_ context.Context, command systemdCommand) error {
			commands = append(commands, command)
			return nil
		},
	}
	if err := installer.Stop(context.Background(), layout); err != nil {
		t.Fatalf("Stop() error = %v", err)
	}
	want := []systemdCommand{{Executable: "systemctl", Args: []string{"stop", layout.ServiceName + ".service"}}}
	if !reflect.DeepEqual(commands, want) {
		t.Fatalf("Stop() commands = %#v, want %#v", commands, want)
	}
}

func TestSystemdServiceInstallerDoesNotStopMissingUnit(t *testing.T) {
	layout, err := DefaultLayout(identity.PlatformInfo{OS: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	var called bool
	installer := systemdServiceInstaller{
		unitDirectory: t.TempDir(),
		run: func(context.Context, systemdCommand) error {
			called = true
			return nil
		},
	}
	if err := installer.Stop(context.Background(), layout); err != nil {
		t.Fatalf("Stop() on first install error = %v", err)
	}
	if called {
		t.Fatal("Stop() invoked systemctl for a missing first-install unit")
	}
}

func TestSystemdServiceInstallerWritesPolkitRuleWhenDirectoryExists(t *testing.T) {
	layout, err := DefaultLayout(identity.PlatformInfo{OS: "linux"})
	if err != nil {
		t.Fatal(err)
	}
	unitDir := t.TempDir()
	polkitDir := t.TempDir()
	installer := systemdServiceInstaller{
		unitDirectory:        unitDir,
		polkitRulesDirectory: polkitDir,
		writeFile:            os.WriteFile,
		run:                  func(context.Context, systemdCommand) error { return nil },
	}
	if err := installer.Install(context.Background(), layout); err != nil {
		t.Fatalf("Install() error = %v", err)
	}
	ruleBytes, err := os.ReadFile(path.Join(polkitDir, polkitRuleFileName))
	if err != nil {
		t.Fatalf("expected polkit rule written: %v", err)
	}
	rule := string(ruleBytes)
	if !strings.Contains(rule, `ar-imms-node-exporter.service`) || !strings.Contains(rule, `arimms-agent`) {
		t.Fatalf("unexpected polkit rule contents: %s", rule)
	}
}
