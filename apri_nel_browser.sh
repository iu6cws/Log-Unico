#!/bin/bash
# Riserva: usa Log Unico nel browser, senza compilare nulla. Ctrl+C per chiudere.
cd "$(dirname "$0")"
M="${TMPDIR:-/tmp}/logunico-engine"
cp -f motore/logunico-engine "$M" && chmod +x "$M" && xattr -c "$M"
"$M" | while read -r _ url; do open "$url"; echo "Log Unico è aperto nel browser. Lascia aperta questa finestra."; done
