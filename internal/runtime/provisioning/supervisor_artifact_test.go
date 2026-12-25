package provisioning

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/ar-imms/telemetry-agent/internal/identity/host"
)

func TestSelectSupervisorArtifactPinsSupportedPlatform(t *testing.T) {
	for _, test := range []struct {
		platform identity.PlatformInfo
		name     string
		wantFile string
		wantHash string
	}{
		{platform: identity.PlatformInfo{OS: "windows", Architecture: "amd64"}, name: "windows", wantFile: "opampsupervisor_0.165.0_windows_amd64.exe", wantHash: "833785f5a4d4eed0d3156ea929935e8a220d76184ee18ba36960864ad097839a"},
		{platform: identity.PlatformInfo{OS: "linux", Architecture: "amd64"}, name: "linux-amd64", wantFile: "opampsupervisor_0.165.0_linux_amd64", wantHash: "e80ed475476fcf261d7cb7c8204d63530a40bd7ae3551cbbd4095d482ace2f8c"},
		{platform: identity.PlatformInfo{OS: "linux", Architecture: "arm64"}, name: "linux-arm64", wantFile: "opampsupervisor_0.165.0_linux_arm64", wantHash: "0e9b720ebde765384a256049050e00a15f574188b6b3fa9be928afd9eca94d89"},
	} {
		t.Run(test.name, func(t *testing.T) {
			artifact, err := SelectSupervisorArtifact(test.platform)
			if err != nil {
				t.Fatal(err)
			}
			if artifact.Version != "0.165.0" || artifact.BinaryName != test.wantFile || artifact.SHA256 != test.wantHash {
				t.Fatalf("artifact = %+v", artifact)
			}
			if !strings.HasPrefix(artifact.URL, "https://github.com/open-telemetry/opentelemetry-collector-releases/releases/download/cmd%2Fopampsupervisor%2Fv0.165.0/") || !strings.HasSuffix(artifact.URL, test.wantFile) {
				t.Fatalf("artifact URL = %q", artifact.URL)
			}
		})
	}
}

func TestSelectSupervisorArtifactWithMirrorBaseURL(t *testing.T) {
	artifact, err := SelectSupervisorArtifactWithBaseURL(identity.PlatformInfo{OS: "linux", Architecture: "arm64"}, "https://mirror.corp.internal/ar-imms")
	if err != nil {
		t.Fatal(err)
	}
	wantURL := "https://mirror.corp.internal/ar-imms/opampsupervisor_0.165.0_linux_arm64"
	if artifact.URL != wantURL || artifact.SHA256 != "0e9b720ebde765384a256049050e00a15f574188b6b3fa9be928afd9eca94d89" {
		t.Fatalf("unexpected mirror artifact: %+v", artifact)
	}
	if _, err := SelectSupervisorArtifactWithBaseURL(identity.PlatformInfo{OS: "linux", Architecture: "arm64"}, "http://insecure.example/mirror"); err == nil {
		t.Fatal("expected insecure http non-loopback mirror URL to fail")
	}
}

func TestSelectArtifactWithLinuxArm64AndAirGappedMirror(t *testing.T) {
	if _, err := SelectArtifact(identity.PlatformInfo{OS: "linux", Architecture: "arm64"}); err == nil {
		t.Fatal("expected unpinned linux/arm64 Collector to fail closed")
	}
	t.Setenv("AR_IMMS_COLLECTOR_ARM64_SHA256", strings.Repeat("d", 64))
	art, err := SelectArtifactWithOptions(identity.PlatformInfo{OS: "linux", Architecture: "arm64"}, ArtifactOptions{
		BaseURL: "https://mirror.corp.internal/releases",
	})
	if err != nil {
		t.Fatalf("SelectArtifactWithOptions(linux/arm64): %v", err)
	}
	expectedURL := "https://mirror.corp.internal/releases/ar-imms-otelcol_" + PinnedCollectorVersion + "_linux_arm64.tar.gz"
	if art.URL != expectedURL || art.ArchiveSHA256 != strings.Repeat("d", 64) {
		t.Fatalf("unexpected mirror collector artifact: %+v (want URL %s)", art, expectedURL)
	}
}

func TestSelectSupervisorArtifactRejectsUnsupportedPlatform(t *testing.T) {
	if _, err := SelectSupervisorArtifact(identity.PlatformInfo{OS: "linux", Architecture: "386"}); err == nil {
		t.Fatal("unsupported Supervisor architecture was accepted")
	}
	if _, err := SelectSupervisorArtifact(identity.PlatformInfo{OS: "darwin", Architecture: "arm64"}); err == nil {
		t.Fatal("unsupported Supervisor OS was accepted")
	}
}

func TestInstallSupervisorBinaryVerifiesAndReusesPinnedBinary(t *testing.T) {
	content := []byte("verified supervisor fixture")
	sum := sha256.Sum256(content)
	artifact := SupervisorArtifact{Version: "test", OS: runtime.GOOS, Architecture: runtime.GOARCH, URL: "https://example.invalid/opampsupervisor", BinaryName: "opampsupervisor", SHA256: hex.EncodeToString(sum[:])}
	downloader := supervisorArtifactDownloader{content: content}
	root := t.TempDir()

	first, err := InstallSupervisorBinary(context.Background(), root, artifact, downloader)
	if err != nil {
		t.Fatal(err)
	}
	if first.Reused {
		t.Fatal("first install unexpectedly reused a binary")
	}
	if got, err := os.ReadFile(first.BinaryPath); err != nil || string(got) != string(content) {
		t.Fatalf("installed binary content = %q, err=%v", got, err)
	}
	second, err := InstallSupervisorBinary(context.Background(), root, artifact, supervisorArtifactDownloader{err: errors.New("unexpected download")})
	if err != nil {
		t.Fatal(err)
	}
	if !second.Reused || second.BinaryPath != first.BinaryPath {
		t.Fatalf("second install = %+v, want verified reuse at %s", second, first.BinaryPath)
	}
}

func TestInstallSupervisorBinaryRejectsChecksumMismatch(t *testing.T) {
	artifact := SupervisorArtifact{Version: "test", OS: runtime.GOOS, Architecture: runtime.GOARCH, URL: "https://example.invalid/opampsupervisor", BinaryName: "opampsupervisor", SHA256: strings.Repeat("0", 64)}
	if _, err := InstallSupervisorBinary(context.Background(), t.TempDir(), artifact, supervisorArtifactDownloader{content: []byte("bad")}); err == nil {
		t.Fatal("checksum mismatch was accepted")
	}
}

type supervisorArtifactDownloader struct {
	content []byte
	err     error
}

func (d supervisorArtifactDownloader) Download(_ context.Context, _ string, destination io.Writer) error {
	if d.err != nil {
		return d.err
	}
	_, err := destination.Write(d.content)
	return err
}

func TestInstallSupervisorBinaryDoesNotReplaceUnverifiedTarget(t *testing.T) {
	content := []byte("expected")
	sum := sha256.Sum256(content)
	artifact := SupervisorArtifact{Version: "test", OS: runtime.GOOS, Architecture: runtime.GOARCH, URL: "https://example.invalid/opampsupervisor", BinaryName: "opampsupervisor", SHA256: hex.EncodeToString(sum[:])}
	root := t.TempDir()
	path := filepath.Join(root, "versions", "opampsupervisor-test-"+runtime.GOOS+"-"+runtime.GOARCH, artifact.BinaryName)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("unverified"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := InstallSupervisorBinary(context.Background(), root, artifact, supervisorArtifactDownloader{content: content}); err == nil {
		t.Fatal("unverified existing installation was overwritten")
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "unverified" {
		t.Fatalf("existing target changed: %q, err=%v", got, err)
	}
}
