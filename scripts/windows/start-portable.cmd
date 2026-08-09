@echo off
set "PTWATCH_DATA=%~dp0data"
set "PTWATCH_OPEN_BROWSER=true"
powershell.exe -NoProfile -ExecutionPolicy Bypass -File "%~dp0tray.ps1"
