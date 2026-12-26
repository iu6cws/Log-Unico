package main

import (
	"strings"
	"sync/atomic"
)

// Lingua dell'app: italiano o inglese. Ogni testo per l'utente è scritto nelle due lingue
// nel punto in cui si usa: tr("italiano", "english").
var english atomic.Bool

func tr(it, en string) string {
	if english.Load() {
		return en
	}
	return it
}

// setLang applica la scelta dell'utente: "it", "en" oppure vuoto per seguire il sistema
// (italiano se il computer è in italiano, altrimenti inglese).
func setLang(choice string) {
	if choice != "it" && choice != "en" {
		choice = "en"
		if strings.HasPrefix(strings.ToLower(sysLang()), "it") {
			choice = "it"
		}
	}
	english.Store(choice == "en")
}

func langCode() string { return tr("it", "en") }

func srcLabel(s string) string {
	if s == "file" {
		return tr("File ADIF", "ADIF file")
	}
	return srcName[s]
}
