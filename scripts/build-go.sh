#!/usr/bin/env bash
# Gera os binários Go: Win7 x64 (Go 1.20), Win moderno e Linux.
set -euo pipefail
cd "$(dirname "$BASH_SOURCE[0]")/.."
mkdir -p dist/go

echo "[1/4] Win7 x64 (Go 1.20.14)"
GOTOOLCHAIN=go1.20.14 GOOS=windows GOARCH=amd64 go build -o dist/go/tg-treinutrix-win7-x64.exe ./cmd/tg

echo "[2/4] Linux x64 (Go 1.20.14)"
GOTOOLCHAIN=go1.20.14 GOOS=linux GOARCH=amd64 go build -o dist/go/tg-treinutrix-linux-amd64 ./cmd/tg

echo "[3/4] Windows x64 moderno"
GOOS=windows GOARCH=amd64 go build -o dist/go/tg-treinutrix-modern-win-x64.exe ./cmd/tg

echo "[4/4] Linux x64 moderno"
GOOS=linux GOARCH=amd64 go build -o dist/go/tg-treinutrix-modern-linux-amd64 ./cmd/tg

echo "OK: dist/go/"
ls -la dist/go/
