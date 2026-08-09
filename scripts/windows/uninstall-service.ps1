#Requires -RunAsAdministrator
if (Get-Service PTWatchPro -ErrorAction SilentlyContinue) { Stop-Service PTWatchPro -Force; sc.exe delete PTWatchPro | Out-Null }
Remove-NetFirewallRule -DisplayName 'PTWatch Pro 8000' -ErrorAction SilentlyContinue
if ((Read-Host 'Delete database and configuration in ProgramData? [y/N]') -match '^[Yy]') { Remove-Item (Join-Path $env:ProgramData 'PTWatchPro') -Recurse -Force -ErrorAction SilentlyContinue }
Write-Host 'PTWatch Pro service removed.'
