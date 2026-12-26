package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"context"

	"golang.org/x/sys/windows"
)

// mainLog è il programma di log principale su questo sistema.
var mainLog = "Log4OM"

const osName = "windows"

func appData(local bool) string {
	if d, err := os.UserConfigDir(); !local && err == nil {
		return d
	}
	if d, err := os.UserCacheDir(); err == nil {
		return d
	}
	return "."
}

var sysLang = func() string {
	if l, err := windows.GetUserPreferredUILanguages(windows.MUI_LANGUAGE_NAME); err == nil && len(l) > 0 {
		return l[0]
	}
	return ""
}

func defaultDataDir() string { return filepath.Join(appData(true), "LogUnico") }
func defaultMLDX() string    { return "" } // vuoto = cercato da solo

// findMain cerca il log aperto in Log4OM, leggendone la configurazione.
func findMain() string { return l4Pick(l4Candidates(filepath.Join(appData(false), "Log4OM2"))) }

func defaultOutDir() string {
	d, err := windows.KnownFolderPath(windows.FOLDERID_Documents, 0) // vale anche con Documenti su OneDrive
	if err != nil {
		return "~/Documents/Log Unico"
	}
	return filepath.Join(d, "Log Unico")
}

func logCandidates() []string {
	out := []string{}
	for _, base := range []string{appData(true), appData(false)} {
		for _, pat := range []string{`WSJT-X*\wsjtx_log.adi`, `JTDX*\wsjtx_log.adi`, `JS8Call\js8call_log.adi`, `Aurora*\*.adi`} {
			m, _ := filepath.Glob(filepath.Join(base, pat))
			out = append(out, m...)
		}
	}
	sort.Strings(out)
	return out
}

func tqslPaths() []string {
	var out []string
	for _, e := range []string{"ProgramFiles(x86)", "ProgramFiles"} {
		if d := os.Getenv(e); d != "" {
			out = append(out, filepath.Join(d, "TrustedQSL", "tqsl.exe"))
		}
	}
	return out
}

func tqslData() string { return filepath.Join(appData(false), "TrustedQSL", "station_data") }

// openURL apre un indirizzo o una cartella con il programma predefinito.
func openURL(s string) error {
	return exec.Command("rundll32", "url.dll,FileProtocolHandler", s).Start()
}

func reveal(p string) error {
	c := exec.Command("explorer.exe")
	c.SysProcAttr = &syscall.SysProcAttr{CmdLine: `explorer.exe /select,"` + p + `"`}
	return c.Start() // explorer termina sempre con un codice diverso da zero
}

// ---------- password: cifrate con DPAPI, leggibili solo da questo utente di Windows ----------

func secretFile(dir string) string { return filepath.Join(dir, "password.bin") }

func blob(b []byte) *windows.DataBlob {
	if len(b) == 0 {
		return &windows.DataBlob{}
	}
	return &windows.DataBlob{Size: uint32(len(b)), Data: &b[0]}
}

func takeBlob(o *windows.DataBlob) []byte {
	b := append([]byte(nil), unsafe.Slice(o.Data, o.Size)...)
	windows.LocalFree(windows.Handle(unsafe.Pointer(o.Data)))
	return b
}

func secretRead(dir string) ([]byte, error) {
	b, err := os.ReadFile(secretFile(dir))
	if err != nil {
		return nil, err
	}
	var o windows.DataBlob
	if err := windows.CryptUnprotectData(blob(b), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &o); err != nil {
		return nil, err
	}
	return takeBlob(&o), nil
}

func secretWrite(dir string, raw []byte) error {
	var o windows.DataBlob
	if err := windows.CryptProtectData(blob(raw), nil, nil, 0, nil, windows.CRYPTPROTECT_UI_FORBIDDEN, &o); err != nil {
		return errors.New(tr("Windows non riesce a cifrare le password", "Windows cannot encrypt the passwords"))
	}
	if err := writeAtomic(secretFile(dir), takeBlob(&o)); err != nil {
		return errors.New(tr("non riesco a salvare le password", "cannot save the passwords"))
	}
	return nil
}

// ---------- multicast ----------

func joinedAlready(err error) bool { return errors.Is(err, windows.WSAEADDRINUSE) }

// listenGroup condivide la porta. Windows non permette di legarsi all'indirizzo del gruppo,
// quindi si ascolta su tutti gli indirizzi.
func listenGroup(ip net.IP, port int) (*net.UDPConn, error) {
	lc := net.ListenConfig{Control: func(_, _ string, c syscall.RawConn) error {
		var e error
		if err := c.Control(func(fd uintptr) {
			e = windows.SetsockoptInt(windows.Handle(fd), windows.SOL_SOCKET, windows.SO_REUSEADDR, 1)
		}); err != nil {
			return err
		}
		return e
	}}
	pc, err := lc.ListenPacket(context.Background(), "udp4", fmt.Sprintf("0.0.0.0:%d", port))
	if err != nil {
		return nil, fmt.Errorf(tr("la porta UDP %d è usata da un programma che non la condivide", "UDP port %d is used by a program that does not share it"), port)
	}
	c := pc.(*net.UDPConn)
	if joinAll(c, ip) == 0 {
		c.Close()
		return nil, fmt.Errorf(tr("non riesco a entrare nel gruppo multicast %s", "cannot join multicast group %s"), ip)
	}
	return c, nil
}

// ---------- finestra ----------

// showWindow apre l'interfaccia in una finestra propria (Edge o Chrome), oppure nel browser predefinito.
func showWindow(url, dir string) {
	for _, e := range []string{"ProgramFiles(x86)", "ProgramFiles", "LOCALAPPDATA"} {
		for _, p := range []string{`Microsoft\Edge\Application\msedge.exe`, `Google\Chrome\Application\chrome.exe`} {
			exe := filepath.Join(os.Getenv(e), p)
			if _, err := os.Stat(exe); err != nil || os.Getenv(e) == "" {
				continue
			}
			c := exec.Command(exe, "--app="+url, "--user-data-dir="+filepath.Join(dir, "finestra"), "--window-size=1440,900",
				"--no-first-run", "--no-default-browser-check", "--disable-background-mode")
			if c.Start() == nil {
				time.Sleep(500 * time.Millisecond)
				return
			}
		}
	}
	openURL(url)
}

const ownWindow = true

// ---------- aggiornamento ----------

const (
	updateAsset = "Windows-x64"
	exeName     = "Log Unico.exe"
	oldSuffix   = ".precedente"
)

func updatePossible() error {
	e, err := os.Executable()
	if err != nil {
		return err
	}
	t, err := os.CreateTemp(filepath.Dir(e), "logunico-*.tmp")
	if err != nil {
		return fmt.Errorf(tr("non posso scrivere in %s: sposta la cartella di Log Unico, per esempio in Documenti, oppure scarica la versione nuova da GitHub", "cannot write to %s: move the Log Unico folder, for example to Documents, or download the new version from GitHub"), filepath.Dir(e))
	}
	t.Close()
	os.Remove(t.Name())
	return nil
}

func installUpdate(dir, prev, version string, a *app) (func() error, error) {
	m, _ := filepath.Glob(filepath.Join(dir, "*", exeName))
	if len(m) != 1 {
		return nil, errors.New(tr("l'archivio non contiene il programma atteso: non l'ho installato", "the archive does not contain the expected program: it was not installed"))
	}
	if v := exeVersion(m[0]); v != version {
		return nil, fmt.Errorf(tr("l'archivio contiene la versione %q e non la %s: non l'ho installata", "the archive contains version %q instead of %s: it was not installed"), v, version)
	}
	old, err := os.Executable()
	if err != nil {
		return nil, err
	}
	near := old + ".nuovo"
	os.Remove(near)
	if err := copyFile(m[0], near); err != nil {
		return nil, errors.New(tr("non riesco a copiare il programma nuovo", "cannot copy the new program"))
	}
	// Copia della versione precedente, per poter tornare indietro.
	os.RemoveAll(prev)
	if err := copyFile(old, filepath.Join(prev, exeName)); err != nil {
		os.Remove(near)
		return nil, errors.New(tr("non riesco a salvare una copia della versione attuale: non ho aggiornato", "cannot save a copy of the current version: the update was not installed"))
	}
	// Windows permette di rinominare un programma aperto, non di sovrascriverlo.
	os.Remove(old + oldSuffix)
	if err := swap(old, near, old+oldSuffix); err != nil {
		os.Remove(near)
		return nil, fmt.Errorf(tr("non riesco a sostituire il programma (%v)", "cannot replace the program (%v)"), err)
	}
	return func() error {
		// La versione nuova riprende lo stesso indirizzo: la finestra aperta si ricarica da sola.
		c := exec.Command(old, "-data", a.dir)
		c.Env = append(os.Environ(), resumeEnv+"="+a.host+" "+a.token)
		return c.Start()
	}, nil
}

// exeVersion legge la versione scritta nelle proprietà del file.
func exeVersion(p string) string {
	n, err := windows.GetFileVersionInfoSize(p, nil)
	if err != nil || n == 0 {
		return ""
	}
	b := make([]byte, n)
	if windows.GetFileVersionInfo(p, 0, n, unsafe.Pointer(&b[0])) != nil {
		return ""
	}
	var f *windows.VS_FIXEDFILEINFO
	var l uint32
	if windows.VerQueryValue(unsafe.Pointer(&b[0]), `\`, unsafe.Pointer(&f), &l) != nil || f == nil {
		return ""
	}
	return fmt.Sprintf("%d.%d.%d", f.FileVersionMS>>16, f.FileVersionMS&0xffff, f.FileVersionLS>>16)
}

// cleanUpdate toglie la copia estratta e il vecchio programma rinominato, appena si è chiuso.
func cleanUpdate(dir string) {
	os.RemoveAll(filepath.Join(dir, "aggiornamento", "nuova"))
	e, err := os.Executable()
	if err != nil {
		return
	}
	for range 30 {
		if err := os.Remove(e + oldSuffix); err == nil || os.IsNotExist(err) {
			return
		}
		time.Sleep(time.Second)
	}
}

// l4Running dice se Log4OM è aperto.
func l4Running() bool { return l4PID() != 0 }

func l4PID() uint32 {
	h, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var e windows.ProcessEntry32
	e.Size = uint32(unsafe.Sizeof(e))
	for err = windows.Process32First(h, &e); err == nil; err = windows.Process32Next(h, &e) {
		n := strings.ToLower(windows.UTF16ToString(e.ExeFile[:]))
		if strings.HasPrefix(n, "log4om") || strings.HasPrefix(n, "l4ong") {
			return e.ProcessID
		}
	}
	return 0
}

// mainExe è il percorso del Log4OM in funzione: serve per riaprirlo quando è chiuso.
func mainExe() string {
	id := l4PID()
	if id == 0 {
		return ""
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, id)
	if err != nil {
		return ""
	}
	defer windows.CloseHandle(h)
	b := make([]uint16, 32768)
	n := uint32(len(b))
	if windows.QueryFullProcessImageName(h, 0, &b[0], &n) != nil {
		return ""
	}
	return windows.UTF16ToString(b[:n])
}

// openMain apre Log4OM: quello visto l'ultima volta, oppure quello del menu Start.
var openMain = func(exe string) error {
	if _, err := os.Stat(exe); exe == "" || err != nil {
		exe = l4Link([]string{filepath.Join(os.Getenv("ProgramData"), `Microsoft\Windows\Start Menu\Programs`), filepath.Join(appData(false), `Microsoft\Windows\Start Menu\Programs`)})
	}
	if exe == "" {
		return errors.New(tr("non trovo Log4OM: aprilo tu e riprova. Dalla prossima volta Log Unico lo aprirà da solo", "Log4OM not found: open it yourself and try again. From the next time Log Unico will open it by itself"))
	}
	p, err := windows.UTF16PtrFromString(exe)
	if err != nil {
		return err
	}
	var dir *uint16
	if !strings.EqualFold(filepath.Ext(exe), ".lnk") {
		dir, _ = windows.UTF16PtrFromString(filepath.Dir(exe))
	}
	if windows.ShellExecute(0, nil, p, nil, dir, windows.SW_SHOWNORMAL) != nil {
		return errors.New(tr("non riesco ad aprire Log4OM: aprilo tu e riprova", "cannot open Log4OM: open it yourself and try again"))
	}
	return nil
}

var udpTable = windows.NewLazySystemDLL("iphlpapi.dll").NewProc("GetExtendedUdpTable")

// mainReady: Log4OM è pronto quando ascolta sulla sua porta. Si legge la tabella di Windows
// invece di provare la porta, che potrebbe togliergliela proprio mentre si apre.
var mainReady = func(_ string, port int) bool {
	for _, t := range []struct{ family, row, port int }{{windows.AF_INET, 8, 4}, {windows.AF_INET6, 24, 20}} {
		size := uint32(64 << 10)
		for range 4 {
			b := make([]byte, size)
			r, _, _ := udpTable.Call(uintptr(unsafe.Pointer(&b[0])), uintptr(unsafe.Pointer(&size)), 0, uintptr(t.family), 0, 0)
			if r == uintptr(windows.ERROR_INSUFFICIENT_BUFFER) {
				size += 4096
				continue
			}
			if r != 0 {
				break
			}
			n := int(binary.LittleEndian.Uint32(b))
			for i := 0; i < n && 4+(i+1)*t.row <= len(b); i++ {
				if int(binary.BigEndian.Uint16(b[4+i*t.row+t.port:])) == port {
					return true
				}
			}
			break
		}
	}
	return false
}
