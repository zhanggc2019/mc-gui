[CmdletBinding()]
param(
    [string]$Version,
    [string]$OutputDirectory = (Join-Path $PSScriptRoot '../dist/packages')
)

$ErrorActionPreference = 'Stop'

# Copies license and notice files from dependencies linked into the native build.
function Copy-RuntimeNotices {
    param([Parameter(Mandatory)][string]$Destination)

    $format = '{{with .Module}}{{if not .Main}}{{.Path}}|{{.Version}}|{{.Dir}}{{end}}{{end}}'
    $modules = go list -deps -f $format .
    if ($LASTEXITCODE -ne 0) { throw 'Could not list Go runtime dependencies.' }

    foreach ($module in ($modules | Where-Object { $_ } | Sort-Object -Unique)) {
        $path, $revision, $directory = $module -split '\|', 3
        $notices = Get-ChildItem -LiteralPath $directory -File | Where-Object { $_.Name -match '^(LICENSE|LICENCE|COPYING|NOTICE)' }
        if ($notices) {
            $target = Join-Path $Destination ("$path@$revision" -replace '[\\/]', '_')
            New-Item -ItemType Directory -Path $target -Force | Out-Null
            foreach ($notice in $notices) {
                Copy-Item -LiteralPath $notice.FullName -Destination $target
            }
        }
    }

    $goRoot = go env GOROOT
    if ($LASTEXITCODE -ne 0) { throw 'Could not locate the Go license.' }
    Copy-Item -LiteralPath (Join-Path $goRoot 'LICENSE') -Destination (Join-Path $Destination 'Go-LICENSE')
}

$repo = (Resolve-Path -LiteralPath (Join-Path $PSScriptRoot '..')).Path
$output = $ExecutionContext.SessionState.Path.GetUnresolvedProviderPathFromPSPath($OutputDirectory)
if (-not $Version) {
    $Version = (Get-Content -LiteralPath (Join-Path $repo 'mygo.json') -Raw | ConvertFrom-Json).version
}
if ($Version -cnotmatch '^v?(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?$') {
    throw "Expected a version like v1.2.3 or v1.2.3-rc.1, got '$Version'."
}
$versionTag = 'v' + $Version.TrimStart('v')
$fileName = "mc-gui-$versionTag-windows-amd64.zip"
$tempRoot = [IO.Path]::GetFullPath([IO.Path]::GetTempPath()).TrimEnd('\', '/')
$work = Join-Path $tempRoot ('mc-gui-package-' + [guid]::NewGuid().ToString('N'))
$buildDir = Join-Path $work 'build'
$payload = Join-Path $work 'payload'
$licenses = Join-Path $payload 'licenses'
$oldGoFlags = $env:GOFLAGS

Push-Location -LiteralPath $repo
try {
    $env:GOFLAGS = '-tags=mygo_nowebview'
    $mygoVersion = go list -m -f '{{.Version}}' github.com/egoist/mygo
    if ($LASTEXITCODE -ne 0) { throw 'Could not read the MyGo version from go.mod.' }
    New-Item -ItemType Directory -Path $buildDir, $licenses, $output -Force | Out-Null
    go run "github.com/egoist/mygo/cmd/mygo@$mygoVersion" build -platform windows/amd64 -skip-installer -version $versionTag -o $buildDir
    if ($LASTEXITCODE -ne 0) { throw 'MyGo Windows build failed.' }

    $executable = Join-Path $buildDir 'windows-amd64/MC GUI.exe'
    $buildInfo = go version -m $executable
    if ($LASTEXITCODE -ne 0 -or -not ($buildInfo -match 'mygo_nowebview')) { throw 'Expected a native build without WebView2.' }
    Copy-Item -LiteralPath $executable -Destination (Join-Path $payload 'MC-GUI.exe')
    Copy-Item -LiteralPath 'README.md' -Destination $payload
    Copy-RuntimeNotices -Destination $licenses

    $zip = Join-Path $output $fileName
    $items = Get-ChildItem -LiteralPath $payload | Select-Object -ExpandProperty FullName
    Compress-Archive -LiteralPath $items -DestinationPath $zip -Force
    $sha256 = (Get-FileHash -LiteralPath $zip -Algorithm SHA256).Hash.ToLowerInvariant()
    [IO.File]::WriteAllText("$zip.sha256", "$sha256  $fileName" + [char]10, [Text.Encoding]::ASCII)
    Get-Item -LiteralPath $zip, "$zip.sha256"
} finally {
    $env:GOFLAGS = $oldGoFlags
    Pop-Location
    $resolved = Resolve-Path -LiteralPath $work -ErrorAction SilentlyContinue
    if ($resolved -and (Split-Path -Parent $resolved.Path) -eq $tempRoot -and (Split-Path -Leaf $resolved.Path) -match '^mc-gui-package-[0-9a-f]{32}$') {
        Remove-Item -LiteralPath $resolved.Path -Recurse -Force
    }
}
