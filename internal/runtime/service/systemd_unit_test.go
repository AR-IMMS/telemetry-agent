package agentinstallation

import (
	"strings"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/identity/host"
)

func TestRenderSystemdUnitRunsAgentWithOwnedState(t *testing.T) {
	layout, err := DefaultLayout(identity.PlatformInfo{
		OS: "linux",
	})
	if err != nil {
		t.Fatalf("DefaultLayout() error = %v", err)
	}

	got, err := RenderSystemdUnit(layout)
	if err != nil {
		t.Fatalf("RenderSystemdUnit() error = %v", err)
	}

	want := `[Unit]
Description=AR-IMMS Telemetry Agent
Wants=network-online.target
After=network-online.target

[Service]
Type=simple
User=arimms-agent
Group=arimms-agent
SupplementaryGroups=systemd-journal adm
NoNewPrivileges=yes
ProtectSystem=strict
ProtectHome=yes
PrivateTmp=yes
ReadWritePaths=/var/lib/ar-imms/telemetry-agent
ExecStart=/opt/ar-imms/telemetry-agent/agentctl run --state-path /var/lib/ar-imms/telemetry-agent/state.db
Restart=on-failure
RestartSec=5s
KillMode=control-group
TimeoutStopSec=30s

[Install]
WantedBy=multi-user.target
`

	if got != want {
		t.Fatalf("RenderSystemdUnit() = %q, want %q", got, want)
	}
}

func TestRenderSystemdUnitRequiresDataDirectory(t *testing.T) {
	layout, err := DefaultLayout(identity.PlatformInfo{OS: "linux"})
	if err != nil {
		t.Fatalf("DefaultLayout() error = %v", err)
	}
	layout.DataDirectory = ""

	if _, err := RenderSystemdUnit(layout); err == nil || !strings.Contains(err.Error(), "data directory") {
		t.Fatalf("expected data directory error, got %v", err)
	}
}
