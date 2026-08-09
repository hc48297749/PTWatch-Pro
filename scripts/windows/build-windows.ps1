$ErrorActionPreference = 'Stop'
$Root = (Resolve-Path "$PSScriptRoot\..\..").Path
$Out = Join-Path $Root 'dist\PTWatch-Pro-Windows-x64'
New-Item -ItemType Directory -Force $Out | Out-Null
$env:CGO_ENABLED='0'; $env:GOOS='windows'; $env:GOARCH='amd64'
Push-Location $Root
try { go build -trimpath -ldflags '-s -w' -o (Join-Path $Out 'ptwatch.exe') ./cmd/ptwatch } finally { Pop-Location }
Copy-Item "$PSScriptRoot\tray.ps1","$PSScriptRoot\start-portable.cmd","$PSScriptRoot\install-service.ps1","$PSScriptRoot\uninstall-service.ps1" $Out
Copy-Item (Join-Path $Root 'README.md') $Out
Compress-Archive -Path "$Out\*" -DestinationPath (Join-Path $Root 'dist\PTWatch-Pro-Windows-x64.zip') -Force
Write-Host 'Windows portable/service package created.'
