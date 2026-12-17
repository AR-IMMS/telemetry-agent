# AR-IMMS Telemetry Agent v0.2 — 1-Line Windows PowerShell Installer
# Usage:
#   irm https://releases.ar-imms.example/install.ps1 | iex
#   Install-ArImmsAgent -Token <tok> -FleetUrl <https://fleet.example> [-Env prod] [-HostTag @("rack=r1")]

function Install-ArImmsAgent {
    [CmdletBinding()]
    param(
        [Parameter(Mandatory = $true)]
        [string]$Token,

        [Parameter(Mandatory = $true)]
        [string]$FleetUrl,

        [string]$OpampUrl = "",
        [string]$GatewayEndpoint = "",
        [string]$FleetCaFile = "",
        [string]$IngressCaFile = "",
        [string]$Env = $env:AR_IMMS_ENV,
        [string[]]$HostTag = @(),
        [string]$Version = $(if ($env:AR_IMMS_AGENT_VERSION) { $env:AR_IMMS_AGENT_VERSION } else { "v0.2.0" }),
        [string]$BaseUrl = $(if ($env:AR_IMMS_RELEASE_BASE_URL) { $env:AR_IMMS_RELEASE_BASE_URL } else { "https://github.com/ar-imms/telemetry-agent/releases/download" }),
        [string]$ArtifactBaseUrl = $env:AR_IMMS_ARTIFACT_BASE_URL
    )

    $ErrorActionPreference = "Stop"

    $principal = New-Object Security.Principal.WindowsPrincipal([Security.Principal.WindowsIdentity]::GetCurrent())
    if (-not $principal.IsInRole([Security.Principal.WindowsBuiltInRole]::Administrator)) {
        throw "Install-ArImmsAgent must be run from an elevated Administrator PowerShell session."
    }

    $arch = switch ([System.Runtime.InteropServices.RuntimeInformation]::OSArchitecture.ToString().ToLowerInvariant()) {
        "x64"   { "amd64" }
        "arm64" { "arm64" }
        default { throw "Unsupported Windows architecture: $_" }
    }

    $cleanVersion = $Version.TrimStart("v")
    $archive = "telemetry-agent_${cleanVersion}_windows_${arch}.zip"
    $downloadUrl = "${BaseUrl}/${Version}/${archive}"
    $checksumUrl = "${BaseUrl}/${Version}/SHA256SUMS"

    $tempDir = Join-Path ([System.IO.Path]::GetTempPath()) ("ar-imms-install-" + [Guid]::NewGuid().ToString("N"))
    New-Item -ItemType Directory -Path $tempDir -Force | Out-Null
    try {
        $archivePath = Join-Path $tempDir $archive
        $checksumPath = Join-Path $tempDir "SHA256SUMS"

        Write-Host "Downloading ${archive}..."
        Invoke-WebRequest -Uri $downloadUrl -OutFile $archivePath -UseBasicParsing
        Invoke-WebRequest -Uri $checksumUrl -OutFile $checksumPath -UseBasicParsing

        $expectedLine = Get-Content -LiteralPath $checksumPath | Where-Object { $_ -match ("\s+" + [regex]::Escape($archive) + "$") } | Select-Object -First 1
        if (-not $expectedLine) {
            throw "SHA256SUMS does not contain an entry for ${archive}"
        }
        $expectedHash = ($expectedLine -split '\s+')[0].Trim().ToLowerInvariant()
        $actualHash = (Get-FileHash -LiteralPath $archivePath -Algorithm SHA256).Hash.ToLowerInvariant()
        if ($actualHash -ne $expectedHash) {
            throw "SHA-256 checksum mismatch for ${archive}: expected ${expectedHash}, got ${actualHash}"
        }

        $extractDir = Join-Path $tempDir "extract"
        Expand-Archive -LiteralPath $archivePath -DestinationPath $extractDir -Force

        $installDir = Join-Path $env:ProgramFiles "AR-IMMS\Telemetry Agent"
        New-Item -ItemType Directory -Path $installDir -Force | Out-Null
        $agentBin = Join-Path $installDir "agentctl.exe"
        Copy-Item -LiteralPath (Join-Path $extractDir "agentctl.exe") -Destination $agentBin -Force

        Write-Host "Enrolling with Fleet Management Server (${FleetUrl})..."
        $enrollArgs = @("enroll", "--fleet-origin", $FleetUrl)
        if (-not [string]::IsNullOrWhiteSpace($FleetCaFile)) {
            $enrollArgs += @("--fleet-ca-file", $FleetCaFile)
        }
        $prevToken = $env:AR_IMMS_FLEET_INVITATION_TOKEN
        try {
            $env:AR_IMMS_FLEET_INVITATION_TOKEN = $Token
            & $agentBin @enrollArgs
            if ($LASTEXITCODE -ne 0) {
                throw "agentctl enroll failed with exit code $LASTEXITCODE"
            }
        } finally {
            $env:AR_IMMS_FLEET_INVITATION_TOKEN = $prevToken
        }

        Write-Host "Installing and starting Windows Service..."
        $installArgs = @("install", "--opamp-credential-source", "fleet")
        if (-not [string]::IsNullOrWhiteSpace($GatewayEndpoint)) {
            $installArgs += @("--gateway-endpoint", $GatewayEndpoint)
        }
        if (-not [string]::IsNullOrWhiteSpace($OpampUrl)) {
            $installArgs += @("--opamp-server-url", $OpampUrl)
        }
        if (-not [string]::IsNullOrWhiteSpace($IngressCaFile)) {
            $installArgs += @("--otlp-ca-file", $IngressCaFile)
        }
        if (-not [string]::IsNullOrWhiteSpace($Env)) {
            $installArgs += @("--env", $Env)
        }
        if (-not [string]::IsNullOrWhiteSpace($ArtifactBaseUrl)) {
            $installArgs += @("--artifact-base-url", $ArtifactBaseUrl)
        }
        foreach ($tag in $HostTag) {
            if (-not [string]::IsNullOrWhiteSpace($tag)) {
                $installArgs += @("--host-tag", $tag)
            }
        }
        & $agentBin @installArgs
        if ($LASTEXITCODE -ne 0) {
            throw "agentctl install failed with exit code $LASTEXITCODE"
        }

        Write-Host "AR-IMMS Telemetry Agent installed and started successfully."
    } finally {
        Remove-Item -LiteralPath $tempDir -Recurse -Force -ErrorAction SilentlyContinue
    }
}
