$ErrorActionPreference = "Stop"

# Toolchain installed for this interview prototype on drive D:.
$goRoot = "D:\Tools\go"
$wailsRoot = "D:\Tools\gopath"
if (Test-Path -LiteralPath "$goRoot\bin\go.exe") {
    $env:PATH = "$goRoot\bin;$wailsRoot\bin;" + $env:PATH
    $env:GOPATH = $wailsRoot
    $env:GOMODCACHE = "$wailsRoot\pkg\mod"
    $env:GOCACHE = "D:\Tools\gocache"
}
if (-not $env:GOPROXY) { $env:GOPROXY = "https://goproxy.cn,direct" }

$project = Split-Path -Parent $PSScriptRoot
Push-Location $project
try {
    # The tiny synthetic product runner is embedded into generated demo releases.
    go build -trimpath -ldflags "-s -w -H=windowsgui" `
        -o "internal\demo\assets\xflyupdater-demo-runner.exe" ./internal/demo/demoapp
    if ($LASTEXITCODE -ne 0) { throw "demo runner build failed" }

    go test ./... -count=1
    if ($LASTEXITCODE -ne 0) { throw "go test failed" }

    # The frontend is plain static HTML/CSS/JS: no Node or npm step is needed.
    wails build -m -s -skipbindings -nocolour -trimpath
    if ($LASTEXITCODE -ne 0) { throw "wails build failed" }
    Write-Host "Built: $project\build\bin\XFlyUpdater.exe"

    New-Item -ItemType Directory -Force -Path "dist" | Out-Null
    go build -trimpath -ldflags "-s -w" -o "dist\XFlyUpdaterCLI.exe" ./cmd/xflyupdater-cli
    if ($LASTEXITCODE -ne 0) { throw "server CLI build failed" }
    Write-Host "Built: $project\dist\XFlyUpdaterCLI.exe"

    # Standard Windows installer wizard built with NSIS (MUI2).
    $makensis = if (Test-Path -LiteralPath "D:\Tools\NSIS\makensis.exe") { "D:\Tools\NSIS\makensis.exe" } else { (Get-Command makensis.exe -ErrorAction SilentlyContinue).Source }
    if (-not $makensis) { throw "NSIS makensis.exe not found (install NSIS 3.x or set it on PATH)" }
    New-Item -ItemType Directory -Force -Path "installer\payload" | Out-Null
    Copy-Item -LiteralPath "build\bin\XFlyUpdater.exe" -Destination "installer\payload\XFlyUpdater.exe" -Force
    [IO.File]::WriteAllText((Join-Path $project "installer\payload\xflyupdater.mode"), "")
    $nsiPath = (Resolve-Path -LiteralPath "installer\setup.nsi").Path
    & $makensis /V2 $nsiPath
    if ($LASTEXITCODE -ne 0) { throw "NSIS installer build failed" }
    Write-Host "Built: $project\release\XFlyUpdater-Setup-1.0.0.exe"
}
finally {
    Pop-Location
}
