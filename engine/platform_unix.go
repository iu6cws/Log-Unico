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

const (
	osName    = runtime.GOOS
	ownWindow = false // su Mac la finestra è quella dell'app Swift
)

func defaultDataDir() string { return "~/Library/Application Support/LogUnico" }
func defaultMLDX() string    { return "~/Documents/MLDX_Logs/MacLoggerDX.sql" }
func defaultOutDir() string  { return "~/Documents/Log Unico" }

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
		return nil, errors.New("non disponibile")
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
		return errors.New("non riesco a scrivere nel Portachiavi")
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
		return nil, fmt.Errorf("la porta UDP %d è usata da un programma che non la condivide", port)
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
		return nil, fmt.Errorf("non riesco a entrare nel gruppo multicast %s", ip)
	}
	return c, nil
}

func showWindow(string, string) {}
