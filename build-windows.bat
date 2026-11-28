@echo off
chcp 65001 >nul 2>&1
setlocal DisableDelayedExpansion
cd /d "%~dp0"
if errorlevel 1 exit /b 1
rem Build with the installed Go toolchain; do not download a replacement implicitly.
set "GOTOOLCHAIN=local"
go run ./cmd/artex-build %*
exit /b %ERRORLEVEL%
