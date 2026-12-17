@echo off
setlocal
cd /d "%~dp0.."
if not exist dist\go mkdir dist\go
set CGO_ENABLED=0
set GOOS=windows
set GOARCH=amd64

echo [1/2] Win7 x64 (Go 1.20.14)
set GOTOOLCHAIN=go1.20.14
go build -o dist\go\tg-treinutrix-win7-x64.exe .\cmd\tg
if errorlevel 1 goto erro

echo [2/2] Windows x64 moderno
set GOTOOLCHAIN=auto
go build -o dist\go\tg-treinutrix-modern-win-x64.exe .\cmd\tg
if errorlevel 1 goto erro

echo OK: dist\go\
dir dist\go
exit /b 0

:erro
echo Falha no build. Verifique se o Go 1.20+ esta instalado.
exit /b 1
