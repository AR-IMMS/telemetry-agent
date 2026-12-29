$ErrorActionPreference = 'Stop'
$repoRoot = [System.IO.Path]::GetFullPath((Split-Path -Parent $PSScriptRoot))
$repoPrefix = $repoRoot.TrimEnd('\', '/') + [System.IO.Path]::DirectorySeparatorChar

function Get-RepoRelativePath([string]$Path) {
    $fullPath = [System.IO.Path]::GetFullPath($Path)
    if (-not $fullPath.StartsWith($repoPrefix, [StringComparison]::OrdinalIgnoreCase)) {
        throw "Path is outside the repository root: $fullPath"
    }
    return $fullPath.Substring($repoPrefix.Length).Replace('\', '/')
}

Push-Location $repoRoot
try {
    $modulePath = (& go list -m).Trim()
    if ($LASTEXITCODE -ne 0 -or [string]::IsNullOrWhiteSpace($modulePath)) {
        throw 'Unable to resolve the Go module path.'
    }

    # These contexts own domain/application rules. They may consume
    # other context contracts, but must not import persistence, OS lifecycle,
    # Collector execution, or transport adapters directly.
    $domainRoots = @(
        "$modulePath/internal/identity",
        "$modulePath/internal/health",
        "$modulePath/internal/operations/command",
        "$modulePath/internal/operations/handlers",
        "$modulePath/internal/runtime/service/domain",
        "$modulePath/internal/runtime/dependencies/domain",
        "$modulePath/internal/runtime/dependencies/application",
        "$modulePath/internal/runtime/opamp/domain"
    )
    $adapterRoots = @(
        "$modulePath/internal/runtime/service",
        "$modulePath/internal/runtime/collector/activation",
        "$modulePath/internal/runtime/provisioning",
        "$modulePath/internal/platform",
        "$modulePath/internal/agentstate",
        "$modulePath/internal/runtime/collector",
        "$modulePath/internal/runtime/dependencies",
        "$modulePath/internal/runtime/opamp",
        "$modulePath/internal/runtime/process",
        "$modulePath/internal/identity/credentials",
        "$modulePath/internal/identity/secrets",
        "$modulePath/internal/identity/fleetenrollment/sqlite",
        "$modulePath/internal/identity/sqlite",
        "$modulePath/internal/operations/dockeradapter",
        "$modulePath/internal/operations/nats",
        "$modulePath/internal/operations/sqlite",
        "$modulePath/internal/operations/testsupport"
    )

    $contextContractImportAllowlist = @{
        "$modulePath/internal/health|$modulePath/internal/runtime/collector/contracts" = 'Runtime owns Collector lifecycle evidence; Health consumes the evidence contract to assess it.'
    }
    # One observed transition: identity currently reads the Windows registry
    # directly. Keep the exception specific and reasoned until an adapter exists.
    $transitionalImportAllowlist = @{
        "$modulePath/internal/identity/host|golang.org/x/sys/windows/registry" = 'Host identity package still contains the platform-specific registry adapter.'
    }
    # Transitional file-size exceptions require a bounded maximum and reason.
    # Keep empty unless a reviewed exception is required; otherwise report the
    # 450-line policy violation directly.
    $transitionalSizeAllowlist = @{}
    $platformAdapterRoots = @('golang.org/x/sys/windows/registry')

    $runtimeContextRoot = "$modulePath/internal/runtime"
    $healthContextRoot = "$modulePath/internal/health"
    $platformPackageRoot = "$modulePath/internal/platform"

    $installationFacadeImportPath = "$modulePath/internal/identity/installation"
    $installationDomain = "$installationFacadeImportPath/domain"
    $installationApplication = "$installationFacadeImportPath/application"
    $violations = [System.Collections.Generic.List[string]]::new()

    foreach ($layerPath in @(
        'internal/identity/installation/domain', 'internal/identity/installation/application'
    )) {
        if (-not (Test-Path -LiteralPath (Join-Path $repoRoot $layerPath) -PathType Container)) {
            $violations.Add("Identity installation requires real domain and application layers: $layerPath")
        }
    }

    if (-not (Test-Path -LiteralPath (Join-Path $repoRoot 'internal/runtime/service/domain') -PathType Container)) {
        $violations.Add('Runtime service ownership models require an explicit internal/runtime/service/domain package')
    }
    $agentStateModelsPath = Join-Path $repoRoot 'internal/agentstate/state.go'
    if (Test-Path -LiteralPath $agentStateModelsPath -PathType Leaf) {
        $agentStateModels = Get-Content -LiteralPath $agentStateModelsPath -Raw
        if ($agentStateModels -match '(?m)^type\s+(AgentInstallation|OwnedResource|OwnershipRecord)\s+struct\b') {
            $violations.Add('internal/agentstate/state.go must persist Runtime service ownership models from their owning package')
        }
    }
    $serviceDomainPackages = & go list -f '{{.ImportPath}}|{{range .Imports}}{{.}},{{end}}' ./internal/runtime/service/domain 2>$null
    if ($LASTEXITCODE -eq 0) {
        foreach ($line in $serviceDomainPackages) {
            $parts = $line -split '\|', 2
            if ($parts.Count -eq 2 -and $parts[1] -match [regex]::Escape("$modulePath/internal/agentstate")) {
                $violations.Add('Runtime service domain must not import the agentstate persistence adapter')
            }
        }
    }
    $runtimeServiceLayoutPath = Join-Path $repoRoot 'internal/runtime/service/layout.go'
    if (Test-Path -LiteralPath $runtimeServiceLayoutPath -PathType Leaf) {
        $source = Get-Content -LiteralPath $runtimeServiceLayoutPath -Raw
        if ($source -match 'agentstate\.(AgentInstallation|OwnedResource|OwnershipRecord)' -or
            $source -notmatch 'internal/runtime/service/domain') {
            $violations.Add('internal/runtime/service/layout.go must construct Runtime service domain ownership models')
        }
    }
    $runtimeOwnershipFacadePath = Join-Path $repoRoot 'internal/agentstate/runtime_compat.go'
    if (Test-Path -LiteralPath $runtimeOwnershipFacadePath -PathType Leaf) {
        $violations.Add('Remove the temporary agentstate Runtime ownership compatibility aliases after migrating callers')
    }
    foreach ($sourceRoot in @((Join-Path $repoRoot 'internal'), (Join-Path $repoRoot 'cmd'))) {
        foreach ($sourceFile in (Get-ChildItem -LiteralPath $sourceRoot -Recurse -File -Filter '*.go')) {
            $source = Get-Content -LiteralPath $sourceFile.FullName -Raw
            if ($source -match 'agentstate\.(AgentInstallation|OwnedResource|OwnershipRecord)\b' -or
                ($sourceFile.FullName.StartsWith((Join-Path $repoRoot 'internal/agentstate') + [System.IO.Path]::DirectorySeparatorChar, [System.StringComparison]::OrdinalIgnoreCase) -and
                    $source -match '(?<![\w.])\b(AgentInstallation|OwnedResource|OwnershipRecord)\b')) {
                $violations.Add("$($sourceFile.FullName) must reference Runtime service ownership types through their owner package")
            }
        }
    }

    $runtimeDependencyDomain = Join-Path $repoRoot 'internal/runtime/dependencies/domain'
    if (-not (Test-Path -LiteralPath $runtimeDependencyDomain -PathType Container)) {
        $violations.Add('Runtime dependency lifecycle contracts require an explicit internal/runtime/dependencies/domain package')
    } else {
        $runtimeDependencyModels = Get-Content -LiteralPath (Join-Path $runtimeDependencyDomain 'state.go') -Raw
        if ($runtimeDependencyModels -notmatch '(?m)^type\s+DependencyState\s+struct\b' -or
            $runtimeDependencyModels -notmatch '(?m)^type\s+PendingTeardown\s+struct\b' -or
            $runtimeDependencyModels -notmatch '(?m)^type\s+TeardownAction\s+string\b') {
            $violations.Add('Runtime dependency domain must own DependencyState, PendingTeardown, and TeardownAction')
        }
    }
    $agentStateSource = Join-Path $repoRoot 'internal/agentstate/state.go'
    if (Test-Path -LiteralPath $agentStateSource -PathType Leaf) {
        $source = Get-Content -LiteralPath $agentStateSource -Raw
        if ($source -match '(?m)^type\s+(DependencyState|PendingTeardown|TeardownAction)\b') {
            $violations.Add('Runtime dependency lifecycle models must be owned by internal/runtime/dependencies/domain')
        }
        foreach ($useCase in @('EnableDependency', 'DisableDependency', 'RequestUninstall', 'CompleteTeardown', 'RequestUninstalls')) {
            if ($source -notmatch "dependencyapplication\.$useCase\(") {
                $violations.Add("agentstate.State must delegate $useCase to Runtime dependencies/application")
            }
        }
        foreach ($useCase in @('RecordDependencyOwnership', 'OwnsDependency', 'ValidateAgentInstallation')) {
            if ($source -notmatch "serviceapplication\.$useCase\(") {
                $violations.Add("agentstate.State must delegate $useCase to Runtime service/application")
            }
        }
    }
    foreach ($sourceRoot in @((Join-Path $repoRoot 'internal'), (Join-Path $repoRoot 'cmd'))) {
        foreach ($sourceFile in (Get-ChildItem -LiteralPath $sourceRoot -Recurse -File -Filter '*.go')) {
            $source = Get-Content -LiteralPath $sourceFile.FullName -Raw
            if ($source -match 'agentstate\.(DependencyState|PendingTeardown|TeardownAction(?:Disable|Uninstall)?)\b') {
                $violations.Add("$($sourceFile.FullName) must use Runtime dependency lifecycle models from their owning package")
            }
        }
    }

    $runtimeOpampDomain = Join-Path $repoRoot 'internal/runtime/opamp/domain'
    if (-not (Test-Path -LiteralPath $runtimeOpampDomain -PathType Container)) {
        $violations.Add('Managed Supervisor state requires an explicit internal/runtime/opamp/domain package')
    } else {
        $runtimeOpampModels = Get-Content -LiteralPath (Join-Path $runtimeOpampDomain 'supervisor.go') -Raw
        if ($runtimeOpampModels -notmatch '(?m)^type\s+SupervisorContext\s+struct\b') {
            $violations.Add('Runtime OpAMP domain must own SupervisorContext')
        }
    }
    foreach ($sourceRoot in @((Join-Path $repoRoot 'internal'), (Join-Path $repoRoot 'cmd'))) {
        foreach ($sourceFile in (Get-ChildItem -LiteralPath $sourceRoot -Recurse -File -Filter '*.go')) {
            $source = Get-Content -LiteralPath $sourceFile.FullName -Raw
            if ($source -match 'agentstate\.SupervisorContext\b' -or
                ($sourceFile.FullName.StartsWith((Join-Path $repoRoot 'internal/agentstate') + [System.IO.Path]::DirectorySeparatorChar, [System.StringComparison]::OrdinalIgnoreCase) -and
                    $source -match '(?m)^type\s+SupervisorContext\s+struct\b')) {
                $violations.Add("$($sourceFile.FullName) must reference SupervisorContext through its Runtime owner package")
            }
        }
    }

    $packageLines = & go list -f '{{.ImportPath}}|{{range .Imports}}{{.}},{{end}}' ./internal/... ./cmd/agentctl
    if ($LASTEXITCODE -ne 0) {
        throw 'go list failed while checking architecture imports.'
    }

    # Runtime dependency catalog selection consumes only the enabled-name
    # snapshot it needs; it must not depend on the persisted multi-context state.
    $dependencyCatalog = Join-Path $repoRoot 'internal/runtime/dependencies/catalog.go'
    if (Test-Path -LiteralPath $dependencyCatalog -PathType Leaf) {
        $dependencyCatalogSource = Get-Content -LiteralPath $dependencyCatalog -Raw
        if ($dependencyCatalogSource -match '"github.com/ar-imms/telemetry-agent/internal/agentstate"') {
            $violations.Add('internal/runtime/dependencies/catalog.go must consume the enabled dependency-name contract, not internal/agentstate')
        }
    }

    # Ordered schema composition belongs to the Application boundary. The
    # Agent-state persistence context owns its base schema but does not select
    # or register other contexts' migrations.
    $migrationComposition = Join-Path $repoRoot 'internal/app/migrations/registry.go'
    if (-not (Test-Path -LiteralPath $migrationComposition -PathType Leaf)) {
        $violations.Add('Application-owned SQLite migration registry is missing at internal/app/migrations/registry.go')
    }
    $agentStateSchema = Join-Path $repoRoot 'internal/agentstate/sqlite_schema.go'
    if (Test-Path -LiteralPath $agentStateSchema -PathType Leaf) {
        $agentStateSchemaSource = Get-Content -LiteralPath $agentStateSchema -Raw
        if ($agentStateSchemaSource -match 'ensureSQLiteSchema|migrationForVersion|internal/(identity|operations|runtime)/.+/sqlite') {
            $violations.Add('Agentstate must not compose or import context-owned SQLite migrations; register them through internal/app/migrations')
        }
    }

    foreach ($line in $packageLines) {
        $parts = $line -split '\|', 2
        if ($parts.Count -ne 2) { continue }
        $package = $parts[0]
        $imports = @()
        if (-not [string]::IsNullOrWhiteSpace($parts[1])) {
            $imports = @($parts[1] -split ',' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
        }
        if ($package -eq $installationDomain) {
            foreach ($imported in $imports) {
                if ($imported.StartsWith("$modulePath/internal/", [StringComparison]::Ordinal)) {
                    $violations.Add("Identity installation domain imports an outer layer or adapter: $package -> $imported")
                }
            }
        }
        if ($package -eq $installationApplication) {
            foreach ($imported in $imports) {
                if ($imported -eq $installationFacadeImportPath -or
                    $imported.StartsWith("$modulePath/internal/identity/sqlite", [StringComparison]::Ordinal) -or
                    $imported.StartsWith("$modulePath/internal/identity/credentials", [StringComparison]::Ordinal)) {
                    $violations.Add("Identity installation application imports an adapter or compatibility facade: $package -> $imported")
                }
            }
        }
        if ($imports -contains $installationFacadeImportPath) {
            $violations.Add("Package $package imports the retired Identity installation facade; use domain/application owner packages")
        }
    }

    $packageDirectories = Get-ChildItem -Path (Join-Path $repoRoot 'cmd'), (Join-Path $repoRoot 'internal') -Recurse -File -Filter '*.go' |
        Group-Object DirectoryName
    foreach ($packageDirectory in $packageDirectories) {
        if (-not (Test-Path -LiteralPath (Join-Path $packageDirectory.Name 'doc.go'))) {
            $relativeDirectory = Get-RepoRelativePath $packageDirectory.Name
            $violations.Add("Go package lacks required doc.go: $relativeDirectory")
        }
    }

    foreach ($line in $packageLines) {
        $parts = $line -split '\|', 2
        if ($parts.Count -ne 2) { continue }
        $package = $parts[0]
        $imports = @()
        if (-not [string]::IsNullOrWhiteSpace($parts[1])) {
            $imports = @($parts[1] -split ',' | Where-Object { -not [string]::IsNullOrWhiteSpace($_) })
        }

        $isPlatformPackage = $package -eq $platformPackageRoot -or
            $package.StartsWith("$platformPackageRoot/", [StringComparison]::Ordinal)
        if ($isPlatformPackage) {
            foreach ($imported in $imports) {
                if ($imported.StartsWith("$modulePath/internal/", [StringComparison]::Ordinal) -and
                    -not $imported.StartsWith("$platformPackageRoot/", [StringComparison]::Ordinal)) {
                    $violations.Add("platform package imports a business or application package: $package -> $imported")
                }
            }
        }

        $isApplicationPackage = $package -match '/application(?:/|$)'
        if ($isApplicationPackage) {
            foreach ($imported in $imports) {
                $isAdapterImport = $imported -eq "$modulePath/internal/agentstate" -or
                    $imported.StartsWith("$platformPackageRoot/", [StringComparison]::Ordinal)
                foreach ($adapter in $adapterRoots) {
                    if ($imported -match '/(?:domain|application|contracts)(?:/|$)') { continue }
                    if ($imported -eq $adapter -or $imported.StartsWith("$adapter/", [StringComparison]::Ordinal)) {
                        $isAdapterImport = $true
                        break
                    }
                }
                if ($isAdapterImport) {
                    $violations.Add("application package imports adapter: $package -> $imported")
                }
            }
        }

        $isRuntimePackage = $package -eq $runtimeContextRoot -or
            $package.StartsWith("$runtimeContextRoot/", [StringComparison]::Ordinal)
        if ($isRuntimePackage -and ($imports -contains $healthContextRoot -or
            @($imports | Where-Object { $_.StartsWith("$healthContextRoot/", [StringComparison]::Ordinal) }).Count -gt 0)) {
            $violations.Add("forbidden context dependency: $package -> $healthContextRoot (Runtime publishes Collector evidence through its contracts; Health consumes it.)")
        }

        if ($package.StartsWith("$modulePath/internal/", [StringComparison]::Ordinal)) {
            $entrypoint = "$modulePath/cmd/agentctl"
            if ($imports -contains $entrypoint) {
                $violations.Add("$package imports the composition root $entrypoint")
            }
        }

        $isContextAdapter = $false
        foreach ($adapter in $adapterRoots) {
            if ($package -eq $adapter -or $package.StartsWith("$adapter/", [StringComparison]::Ordinal)) {
                $isContextAdapter = $true
                break
            }
        }
        $isExplicitRuntimeDomain = $package -eq "$modulePath/internal/runtime/service/domain" -or
            $package.StartsWith("$modulePath/internal/runtime/service/domain/", [StringComparison]::Ordinal) -or
            $package -eq "$modulePath/internal/runtime/dependencies/domain" -or
            $package.StartsWith("$modulePath/internal/runtime/dependencies/domain/", [StringComparison]::Ordinal) -or
            $package -eq "$modulePath/internal/runtime/dependencies/application" -or
            $package.StartsWith("$modulePath/internal/runtime/dependencies/application/", [StringComparison]::Ordinal) -or
            $package -eq "$modulePath/internal/runtime/opamp/domain" -or
            $package.StartsWith("$modulePath/internal/runtime/opamp/domain/", [StringComparison]::Ordinal)
        if ($isExplicitRuntimeDomain) { $isContextAdapter = $false }
        if ($isContextAdapter) { continue }
        $isDomain = $false
        if (-not $isApplicationPackage) {
            foreach ($root in $domainRoots) {
                if ($package -eq $root -or $package.StartsWith("$root/", [StringComparison]::Ordinal)) {
                    $isDomain = $true
                    break
                }
            }
        }
        if (-not $isDomain) { continue }

        foreach ($imported in $imports) {
            $edge = "$package|$imported"
            if ($transitionalImportAllowlist.ContainsKey($edge)) { continue }

            $isExplicitRuntimeDomainImport = $imported -eq "$modulePath/internal/runtime/service/domain" -or
                $imported.StartsWith("$modulePath/internal/runtime/service/domain/", [StringComparison]::Ordinal) -or
                $imported -eq "$modulePath/internal/runtime/dependencies/domain" -or
                $imported.StartsWith("$modulePath/internal/runtime/dependencies/domain/", [StringComparison]::Ordinal) -or
                $imported -eq "$modulePath/internal/runtime/opamp/domain" -or
                $imported.StartsWith("$modulePath/internal/runtime/opamp/domain/", [StringComparison]::Ordinal)
            if ($isExplicitRuntimeDomainImport) { continue }

            foreach ($platformAdapter in $platformAdapterRoots) {
                if ($imported -eq $platformAdapter -or $imported.StartsWith("$platformAdapter/", [StringComparison]::Ordinal)) {
                    $violations.Add("domain package imports platform adapter without an allowlist entry: $package -> $imported")
                    break
                }
            }
            foreach ($adapter in $adapterRoots) {
                if ($imported -eq $adapter -or $imported.StartsWith("$adapter/", [StringComparison]::Ordinal)) {
                    if ($contextContractImportAllowlist.ContainsKey($edge) -and
                        $imported -eq "$modulePath/internal/runtime/collector/contracts") {
                        break
                    }
                    $violations.Add("domain package imports adapter: $package -> $imported")
                    break
                }
            }
        }
    }

    $goFiles = Get-ChildItem -Path (Join-Path $repoRoot 'cmd'), (Join-Path $repoRoot 'internal') -Recurse -File -Filter '*.go' |
        Where-Object { $_.Name -notlike '*_test.go' }
    $oversized = [System.Collections.Generic.List[string]]::new()
    foreach ($file in $goFiles) {
        $firstLines = Get-Content -LiteralPath $file.FullName -TotalCount 3
        if (($firstLines -join "`n") -match '// Code generated .* DO NOT EDIT\.') { continue }
        $lineCount = [System.IO.File]::ReadAllLines($file.FullName).Length
        if ($lineCount -gt 450) {
            $relativePath = Get-RepoRelativePath $file.FullName
            if ($transitionalSizeAllowlist.ContainsKey($relativePath)) {
                $allowance = $transitionalSizeAllowlist[$relativePath]
                if ($lineCount -gt $allowance.MaxLines) {
                    $oversized.Add("$relativePath grew to $lineCount lines (transitional maximum $($allowance.MaxLines)): $($allowance.Reason)")
                } else {
                    Write-Output "Transitional size allowance: $relativePath has $lineCount/$($allowance.MaxLines) lines; $($allowance.Reason)"
                }
            } else {
                $oversized.Add("$relativePath has $lineCount lines (maximum 450)")
            }
        }
    }

    if ($violations.Count -gt 0 -or $oversized.Count -gt 0) {
        @($violations) + @($oversized) | ForEach-Object { Write-Error $_ }
        exit 1
    }

    Write-Output "Package doc.go check passed for $($packageDirectories.Count) source directories."
    Write-Output "Architecture import boundaries passed for $($packageLines.Count) packages."
    Write-Output "Production Go file size passed for $($goFiles.Count) files (generated and test files excluded)."
} finally {
    Pop-Location
}
