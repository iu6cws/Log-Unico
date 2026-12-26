#!/bin/bash
# Crea build/LogUnico-<versione>-Windows-x64.zip   Uso: bash compila-windows.sh
# Funziona da Mac, Linux o Windows (Git Bash). Serve Go: https://go.dev/dl/
set -e
cd "$(dirname "$0")"
V="$(sed -n 's/^const appVersion = "\(.*\)"/\1/p' engine/main.go)"
N="Log-Unico-Windows-$V"
rm -rf "build/$N" "build/LogUnico-$V-Windows-x64.zip"
mkdir -p "build/$N"
(cd engine && CGO_ENABLED=0 GOOS=windows GOARCH=amd64 go build -trimpath -ldflags="-s -w -H windowsgui" -o "../build/$N/Log Unico.exe" .)
cp Risorse/LEGGIMI-Windows.txt LICENSE NOTICE.md "build/$N/"
cd build
if command -v zip >/dev/null 2>&1; then
  zip -qr "LogUnico-$V-Windows-x64.zip" "$N"
else
  powershell -NoProfile -Command "Compress-Archive -Path '$N' -DestinationPath 'LogUnico-$V-Windows-x64.zip'"
fi
echo "Fatto: build/LogUnico-$V-Windows-x64.zip"
