# Runs telemetry-agent Linux tests (including -race) locally on Windows via Docker.
$ErrorActionPreference = 'Stop'
$repoRoot = [System.IO.Path]::GetFullPath((Split-Path -Parent $PSScriptRoot))

docker run --rm `
  -v "${repoRoot}:/src" `
  -v arimms-gomodcache:/go/pkg/mod `
  -w /src `
  golang:1.26 `
  sh -c "printf '11111111222222223333333344444444\n' > /etc/machine-id && go vet ./... && go test -race -count=1 ./..."

if ($LASTEXITCODE -ne 0) {
  exit $LASTEXITCODE
}
