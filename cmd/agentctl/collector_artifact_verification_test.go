package main

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

const (
	pr07aSupervisorWindowsSHA256 = "833785f5a4d4eed0d3156ea929935e8a220d76184ee18ba36960864ad097839a"
	pr07aSupervisorLinuxSHA256   = "e80ed475476fcf261d7cb7c8204d63530a40bd7ae3551cbbd4095d482ace2f8c"
)

func TestPR07ASupervisorArtifactVerificationRejectsWrongDigest(t *testing.T) {
	path := filepath.Join(t.TempDir(), "not-supervisor")
	if err := os.WriteFile(path, []byte("not the official Supervisor"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := verifyPR07AArtifact(path, pr07aSupervisorWindowsSHA256); err == nil {
		t.Fatal("artifact with a different SHA-256 was accepted")
	}
}

func TestPR07AOfficialSupervisorArtifactsMatchPublishedDigests(t *testing.T) {
	for _, artifact := range []struct {
		name   string
		env    string
		digest string
	}{
		{name: "windows amd64", env: "AR_IMMS_PR07A_SUPERVISOR_WINDOWS_BINARY", digest: pr07aSupervisorWindowsSHA256},
		{name: "linux amd64", env: "AR_IMMS_PR07A_SUPERVISOR_LINUX_BINARY", digest: pr07aSupervisorLinuxSHA256},
	} {
		t.Run(artifact.name, func(t *testing.T) {
			path := os.Getenv(artifact.env)
			if path == "" {
				t.Skipf("set %s to the downloaded official v0.165.0 artifact", artifact.env)
			}
			if err := verifyPR07AArtifact(path, artifact.digest); err != nil {
				t.Fatalf("verify official Supervisor %s artifact: %v", artifact.name, err)
			}
			if runtime.GOOS == "windows" && artifact.name == "windows amd64" {
				if err := verifyPR07AExecutable(path, "--help"); err != nil {
					t.Fatalf("run downloaded Windows Supervisor: %v", err)
				}
			}
		})
	}
}
