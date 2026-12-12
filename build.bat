@echo off
cd /d "%~dp0"
pwsh.exe -NoProfile -File "%~dp0build.ps1" %*
exit /b %ERRORLEVEL%
