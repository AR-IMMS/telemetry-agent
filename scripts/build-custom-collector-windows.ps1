param(
    [string]$Version = ''
)

$ErrorActionPreference = 'Stop'

$repoRoot = [System.IO.Path]::GetFullPath((Split-Path -Parent $PSScriptRoot))
$collectorDir = Join-Path $repoRoot 'packaging\collector'
$componentsDir = Join-Path $collectorDir 'components'
$buildDir = Join-Path $collectorDir '_build'
$distDir = Join-Path $collectorDir 'dist'
$builderConfigPath = Join-Path $collectorDir 'builder-config.yaml'

if ([string]::IsNullOrWhiteSpace($Version)) {
    $builderConfigText = Get-Content -LiteralPath $builderConfigPath -Raw
    if ($builderConfigText -notmatch '(?m)^\s*version:\s*([0-9]+\.[0-9]+\.[0-9]+)\s*$') {
        throw "Unable to parse dist.version from $builderConfigPath"
    }
    $Version = $Matches[1]
}

$archiveName = "ar-imms-otelcol_${Version}_windows_amd64.tar.gz"
$archivePath = Join-Path $distDir $archiveName
$checksumPath = "$archivePath.sha256"

$gopath = (& go env GOPATH).Trim()
if ($LASTEXITCODE -ne 0 -or [string]::IsNullOrWhiteSpace($gopath)) {
    throw 'Unable to resolve GOPATH.'
}

$builderBin = Join-Path $gopath 'bin\builder.exe'
if (-not (Test-Path -LiteralPath $builderBin -PathType Leaf)) {
    Write-Host 'Installing go.opentelemetry.io/collector/cmd/builder@v0.165.0...'
    & go install go.opentelemetry.io/collector/cmd/builder@v0.165.0
    if ($LASTEXITCODE -ne 0) {
        throw 'Failed to install OpenTelemetry Collector builder.'
    }
}

Push-Location $componentsDir
try {
    & go mod tidy
    if ($LASTEXITCODE -ne 0) {
        throw 'go mod tidy failed in packaging/collector/components.'
    }
} finally {
    Pop-Location
}

Push-Location $collectorDir
try {
    $prevGOOS = $env:GOOS
    $prevGOARCH = $env:GOARCH
    $prevCGO = $env:CGO_ENABLED
    try {
        $env:GOOS = 'windows'
        $env:GOARCH = 'amd64'
        $env:CGO_ENABLED = '0'

        & $builderBin --config=builder-config.yaml --skip-compilation
        if ($LASTEXITCODE -ne 0) {
            throw 'builder --skip-compilation failed for windows/amd64.'
        }

        Push-Location $buildDir
        try {
            & go get golang.org/x/net@v0.64.0
            if ($LASTEXITCODE -ne 0) {
                throw 'go get golang.org/x/net@v0.64.0 failed in _build.'
            }
            & go mod tidy
            if ($LASTEXITCODE -ne 0) {
                throw 'go mod tidy failed in _build.'
            }
            & go build -trimpath -tags grpcnotrace -ldflags="-s -w" -o ar-imms-otelcol.exe .
            if ($LASTEXITCODE -ne 0) {
                throw 'go build failed for windows/amd64.'
            }
        } finally {
            Pop-Location
        }
    } finally {
        $env:GOOS = $prevGOOS
        $env:GOARCH = $prevGOARCH
        $env:CGO_ENABLED = $prevCGO
    }

    $exePath = Join-Path $buildDir 'ar-imms-otelcol.exe'
    if (-not (Test-Path -LiteralPath $exePath -PathType Leaf)) {
        throw "Expected built binary not found at $exePath"
    }

    $versionOutput = (& $exePath --version) -join "`n"
    $escapedVersion = [regex]::Escape($Version)
    if ($LASTEXITCODE -ne 0 -or $versionOutput -notmatch "version $escapedVersion") {
        throw "Unexpected collector version output: $versionOutput"
    }

    $componentsOutput = (& $exePath components) -join "`n"
    if ($LASTEXITCODE -ne 0 -or
        $componentsOutput -notmatch 'mongodb' -or
        $componentsOutput -notmatch 'arimms_diagnostics' -or
        $componentsOutput -notmatch 'arimms_snapshot' -or
        $componentsOutput -notmatch 'arimms_preview_in' -or
        $componentsOutput -notmatch 'arimms_preview_out') {
        throw 'Built collector binary is missing required mongodb or custom AR-IMMS components.'
    }

    & $exePath validate --config=smoke.yaml
    if ($LASTEXITCODE -ne 0) {
        throw 'smoke.yaml validation failed on built Windows collector.'
    }

    New-Item -ItemType Directory -Force -Path $distDir | Out-Null
    & tar -C _build -czf $archivePath ar-imms-otelcol.exe
    if ($LASTEXITCODE -ne 0) {
        throw 'tar packaging failed for ar-imms-otelcol.exe.'
    }

    $hash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
    [System.IO.File]::WriteAllText($checksumPath, "$hash  $archiveName`n", [System.Text.UTF8Encoding]::new($false))
    Write-Host "Built $archivePath (sha256=$hash)"
} finally {
    Pop-Location
}
