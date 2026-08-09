#Requires -RunAsAdministrator
$ErrorActionPreference='Stop'
$Exe=(Resolve-Path "$PSScriptRoot\ptwatch.exe").Path
$Data=Join-Path $env:ProgramData 'PTWatchPro'
New-Item -ItemType Directory -Force $Data | Out-Null
if (Get-Service PTWatchPro -ErrorAction SilentlyContinue) { sc.exe stop PTWatchPro | Out-Null; sc.exe delete PTWatchPro | Out-Null; Start-Sleep 2 }
sc.exe create PTWatchPro binPath= "`"$Exe`"" start= auto DisplayName= "PTWatch Pro" | Out-Null
sc.exe description PTWatchPro "PT site history collector and dashboard" | Out-Null
sc.exe failure PTWatchPro reset= 86400 actions= restart/5000/restart/15000/restart/60000 | Out-Null
if ((Read-Host 'Allow TCP port 8000 in Windows Firewall? [Y/n]') -notmatch '^[Nn]') { New-NetFirewallRule -DisplayName 'PTWatch Pro 8000' -Direction Inbound -Action Allow -Protocol TCP -LocalPort 8000 -ErrorAction SilentlyContinue | Out-Null }
Start-Service PTWatchPro
Write-Host "Service installed. Data: $Data  Dashboard: http://127.0.0.1:8000/"
