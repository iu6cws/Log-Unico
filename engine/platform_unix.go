//go:build !windows

package main

import (
	"encoding/base64"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"syscall"

	"golang.org/x/sys/unix"
)

// mainLog è il programma di log principale su questo sistema.
var mainLog = "MacLoggerDX"

const (
	osName    = runtime.GOOS
	ownWindow = false // su Mac la finestra è quella dell'app Swift
)

func defaultDataDir() string { return "~/Library/Application Support/LogUnico" }
func defaultMLDX() string    { return "~/Documents/MLDX_Logs/MacLoggerDX.sql" }

// sysLang è la lingua di sistema. Un'app di macOS non riceve LANG: si legge dalle preferenze.
var sysLang = func() string {
	if runtime.GOOS == "darwin" {
		out, _ := exec.Command("/usr/bin/defaults", "read", "-g", "AppleLanguages").Output()
		if f := strings.FieldsFunc(string(out), func(r rune) bool { return strings.ContainsRune("() \",\n\t", r) }); len(f) > 0 {
			return f[0]
		}
	}
	return firstOf(os.Getenv("LC_ALL"), os.Getenv("LC_MESSAGES"), os.Getenv("LANG"))
}

func findMain() string      { return "" }
func defaultOutDir() string { return "~/Documents/Log Unico" }

func logCandidates() []string {
	h, _ := os.UserHomeDir()
	out := []string{}
	for _, pat := range []string{"WSJT-X*/wsjtx_log.adi", "JTDX*/wsjtx_log.adi", "MSHV*/*.adi", "JS8Call/js8call_log.adi", "Aurora*/*.adi"} {
		m, _ := filepath.Glob(filepath.Join(h, "Library/Application Support", pat))
		out = append(out, m...)
	}
	sort.Strings(out)
	return out
}

func tqslPaths() []string {
	return []string{"/Applications/TrustedQSL/tqsl.app/Contents/MacOS/tqsl", "/Applications/tqsl.app/Contents/MacOS/tqsl",
		"~/Applications/TrustedQSL/tqsl.app/Contents/MacOS/tqsl"}
}

func tqslData() string { return "~/.tqsl/station_data" }

func openURL(s string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return exec.Command("/usr/bin/open", s).Run()
}

func reveal(p string) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	return exec.Command("/usr/bin/open", "-R", p).Run()
}

// ---------- password: nel Portachiavi di macOS, mai su file ----------

const kcService = "it.iu6cws.LogUnico"

func secretRead(string) ([]byte, error) {
	if runtime.GOOS != "darwin" {
		return nil, errors.New(tr("non disponibile", "not available"))
	}
	b, err := exec.Command("/usr/bin/security", "find-generic-password", "-s", kcService, "-a", "secrets", "-w").Output()
	if err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(strings.TrimSpace(string(b)))
}

func secretWrite(_ string, raw []byte) error {
	if runtime.GOOS != "darwin" {
		return nil
	}
	// Comando passato da stdin: la password non compare nell'elenco dei processi.
	cmd := exec.Command("/usr/bin/security", "-i")
	cmd.Stdin = strings.NewReader("add-generic-password -U -s " + kcService + " -a secrets -w " + base64.StdEncoding.EncodeToString(raw) + "\n")
	if err := cmd.Run(); err != nil {
		return errors.New(tr("non riesco a scrivere nel Portachiavi", "cannot write to the Keychain"))
	}
	return nil
}

// ---------- multicast ----------

func joinedAlready(err error) bool { return errors.Is(err, syscall.EADDRINUSE) }

// listenGroup apre la porta in condivisione. Si lega all'indirizzo del gruppo e non a tutti gli
// indirizzi: così non toglie a MacLoggerDX i pacchetti diretti alla stessa porta.
func listenGroup(ip net.IP, port int) (*net.UDPConn, error) {
	fd, err := unix.Socket(unix.AF_INET, unix.SOCK_DGRAM, 0)
	if err != nil {
		return nil, err
	}
	unix.CloseOnExec(fd)
	unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1)
	unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
	if err := unix.Bind(fd, &unix.SockaddrInet4{Port: port, Addr: [4]byte(ip)}); err != nil {
		unix.Close(fd)
		return nil, fmt.Errorf(tr("la porta UDP %d è usata da un programma che non la condivide", "UDP port %d is used by a program that does not share it"), port)
	}
	f := os.NewFile(uintptr(fd), "udp")
	defer f.Close()
	pc, err := net.FilePacketConn(f)
	if err != nil {
		return nil, err
	}
	c := pc.(*net.UDPConn)
	if joinAll(c, ip) == 0 {
		c.Close()
		return nil, fmt.Errorf(tr("non riesco a entrare nel gruppo multicast %s", "cannot join multicast group %s"), ip)
	}
	return c, nil
}

func showWindow(string, string) {}

// ---------- aggiornamento ----------

const updateAsset = "macOS-arm64"

// bundle è la cartella "Log Unico.app" da cui sta girando il motore.
func bundle() string {
	e, err := os.Executable()
	if err != nil {
		return ""
	}
	if r, err := filepath.EvalSymlinks(e); err == nil {
		e = r
	}
	b := filepath.Dir(filepath.Dir(filepath.Dir(e)))
	if filepath.Ext(b) != ".app" {
		return ""
	}
	return b
}

func updatePossible() error {
	b := bundle()
	switch {
	case runtime.GOOS != "darwin" || b == "":
		return errors.New(tr("l'aggiornamento automatico funziona solo dall'app Log Unico: scarica la versione nuova da GitHub", "automatic update only works from the Log Unico app: download the new version from GitHub"))
	case strings.Contains(b, "/AppTranslocation/"):
		return errors.New(tr("sposta prima Log Unico nella cartella Applicazioni, poi riaprila e aggiorna", "move Log Unico to the Applications folder first, then reopen it and update"))
	}
	// Prova di scrittura accanto all'app, prima di scaricare.
	t, err := os.MkdirTemp(filepath.Dir(b), ".logunico-")
	if err != nil {
		return fmt.Errorf(tr("non posso scrivere in %s: scarica la versione nuova da GitHub e sostituiscila a mano", "cannot write to %s: download the new version from GitHub and replace it by hand"), filepath.Dir(b))
	}
	os.Remove(t)
	return nil
}

func installUpdate(dir, prev, version string, _ *app) (func() error, error) {
	neu := filepath.Join(dir, "Log Unico.app")
	v, err := exec.Command("/usr/bin/plutil", "-extract", "CFBundleShortVersionString", "raw", filepath.Join(neu, "Contents/Info.plist")).Output()
	if err != nil || strings.TrimSpace(string(v)) != version {
		return nil, errors.New(tr("l'archivio non contiene la versione attesa: non l'ho installata", "the archive does not contain the expected version: it was not installed"))
	}
	if exec.Command("/usr/bin/codesign", "--verify", "--deep", "--strict", neu).Run() != nil {
		return nil, errors.New(tr("la firma interna dell'app nuova non è valida: non l'ho installata", "the internal signature of the new app is not valid: it was not installed"))
	}
	old := bundle()
	base := filepath.Dir(old)
	near := filepath.Join(base, ".LogUnico-nuova.app") // stesso disco dell'app: la rinomina è immediata
	aside := filepath.Join(base, ".LogUnico-precedente.app")
	os.RemoveAll(near)
	os.RemoveAll(aside)
	if out, err := exec.Command("/usr/bin/ditto", neu, near).CombinedOutput(); err != nil {
		os.RemoveAll(near)
		return nil, fmt.Errorf(tr("non riesco a copiare l'app nuova: %s", "cannot copy the new app: %s"), strings.TrimSpace(string(out)))
	}
	if err := swap(old, near, aside); err != nil {
		os.RemoveAll(near)
		return nil, fmt.Errorf(tr("macOS non mi lascia sostituire l'app (%v). Scarica la versione nuova da GitHub e trascinala in Applicazioni", "macOS does not allow the app to be replaced (%v). Download the new version from GitHub and drag it to Applications"), err)
	}
	// La versione precedente resta nella cartella dati, per poter tornare indietro.
	os.RemoveAll(prev)
	if os.MkdirAll(prev, 0o755) == nil && exec.Command("/usr/bin/ditto", aside, filepath.Join(prev, "Log Unico.app")).Run() == nil {
		os.RemoveAll(aside)
	}
	return func() error {
		// Un processo separato aspetta la chiusura dell'app (il genitore del motore) e la riapre.
		app := os.Getppid()
		c := exec.Command("/bin/sh", "-c", `i=0; while kill -0 "$1" 2>/dev/null && [ $i -lt 100 ]; do sleep 0.2; i=$((i+1)); done; sleep 0.5; exec /usr/bin/open "$2"`, "sh", fmt.Sprint(app), old)
		c.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		if err := c.Start(); err != nil {
			return err
		}
		return syscall.Kill(app, syscall.SIGTERM)
	}, nil
}

// cleanUpdate toglie la copia estratta durante l'ultimo aggiornamento.
func cleanUpdate(dir string) { os.RemoveAll(filepath.Join(dir, "aggiornamento", "nuova")) }

func l4Running() bool { return true }

func mainExe() string { return "" }

// openMain apre MacLoggerDX senza togliere il primo piano a Log Unico.
var openMain = func(string) error {
	if runtime.GOOS != "darwin" {
		return errors.New(tr("non disponibile", "not available"))
	}
	if exec.Command("/usr/bin/open", "-g", "-a", "MacLoggerDX").Run() != nil {
		return errors.New(tr("non riesco ad aprire MacLoggerDX: aprilo tu e riprova", "cannot open MacLoggerDX: open it yourself and try again"))
	}
	return nil
}

// mainReady: MacLoggerDX è pronto quando ha aperto il suo log.
var mainReady = func(path string, _ int) bool {
	out, _ := exec.Command("/usr/sbin/lsof", "-a", "-c", "MacLoggerDX", "-t", "--", expand(path)).Output()
	return len(strings.TrimSpace(string(out))) > 0
}
