package main

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"syscall"
	"time"
	"unsafe"

	"context"

	"golang.org/x/sys/windows"
)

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

func defaultDataDir() string { return filepath.Join(appData(true), "LogUnico") }
func defaultMLDX() string    { return "" } // MacLoggerDX esiste solo per Mac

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
		return errors.New("Windows non riesce a cifrare le password")
	}
	if err := writeAtomic(secretFile(dir), takeBlob(&o)); err != nil {
		return errors.New("non riesco a salvare le password")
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
		return nil, fmt.Errorf("la porta UDP %d è usata da un programma che non la condivide", port)
	}
	c := pc.(*net.UDPConn)
	if joinAll(c, ip) == 0 {
		c.Close()
		return nil, fmt.Errorf("non riesco a entrare nel gruppo multicast %s", ip)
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
