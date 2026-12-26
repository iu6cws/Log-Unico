#!/bin/bash
# Crea "Log Unico.app" in ./build e la mostra nel Finder.   Uso: bash compila.sh
set -e
cd "$(dirname "$0")"
if ! command -v swiftc >/dev/null 2>&1; then
  echo "Manca il compilatore Swift. Installa gli strumenti di Apple con:  xcode-select --install"
  exit 1
fi
# Se hai Go e hai cambiato il motore:  bash compila.sh motore
if [ "$1" = "motore" ]; then
  (cd engine && go test . && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o ../motore/logunico-engine .)
fi
if [ ! -f motore/logunico-engine ]; then
  if ! command -v go >/dev/null 2>&1; then
    echo "Manca il motore. Installa Go da https://go.dev/dl/ e riprova, oppure scarica l'app pronta dalla pagina Releases."
    exit 1
  fi
  echo "Compilo il motore..."
  mkdir -p motore
  (cd engine && CGO_ENABLED=0 GOOS=darwin GOARCH=arm64 go build -trimpath -ldflags="-s -w" -o ../motore/logunico-engine .)
fi
APP="build/Log Unico.app"
rm -rf "$APP"
mkdir -p "$APP/Contents/MacOS" "$APP/Contents/Resources"
echo "Compilo..."
swiftc -O -swift-version 5 -parse-as-library -target arm64-apple-macos13.0 \
  -o "$APP/Contents/MacOS/LogUnico" Sorgenti/main.swift -framework Cocoa -framework WebKit
cp motore/logunico-engine "$APP/Contents/MacOS/"
chmod +x "$APP/Contents/MacOS/logunico-engine"
cp Risorse/Info.plist "$APP/Contents/"
cp Risorse/AppIcon.icns "$APP/Contents/Resources/"
cp -R Risorse/it.lproj Risorse/en.lproj "$APP/Contents/Resources/"
xattr -cr "$APP"
codesign --force --sign - "$APP/Contents/MacOS/logunico-engine"
codesign --force --sign - "$APP"
echo "Fatto: $(pwd)/$APP"
echo "Trascinala in Applicazioni."
open -R "$APP"
