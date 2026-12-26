package main

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type fakeConf struct {
	Port int
	File string
}

// fakeMain: copiato con il nome del programma di log, questo stesso eseguibile fa finta di
// esserlo. Parte, dopo un po' apre il log e ascolta sulla porta, poi si chiude da solo.
func fakeMain() bool {
	exe, _ := os.Executable()
	b, err := os.ReadFile(filepath.Join(filepath.Dir(exe), "finto.json"))
	var c fakeConf
	if err != nil || json.Unmarshal(b, &c) != nil {
		return false
	}
	time.Sleep(2 * time.Second)
	if c.File != "" {
		f, _ := os.Open(c.File)
		defer f.Close()
	}
	if c.Port > 0 {
		l, err := net.ListenUDP("udp4", &net.UDPAddr{Port: c.Port})
		if err == nil {
			defer l.Close()
		}
	}
	time.Sleep(12 * time.Second)
	return true
}

func fakeExe(t *testing.T, path string, c fakeConf) {
	me, _ := os.Executable()
	in, err := os.Open(me)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	os.MkdirAll(filepath.Dir(path), 0o755)
	out, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o755)
	if err != nil {
		t.Fatal(err)
	}
	io.Copy(out, in)
	out.Close()
	b, _ := json.Marshal(c)
	os.WriteFile(filepath.Join(filepath.Dir(path), "finto.json"), b, 0o644)
}

func fastOpen(t *testing.T) {
	s, r, p, q, o, m, run := openStart, openReady, openPause, openPoll, openMain, mainReady, mldxRunning
	openStart, openReady, openPause, openPoll = 20*time.Second, 20*time.Second, 0, 20*time.Millisecond
	t.Cleanup(func() {
		openStart, openReady, openPause, openPoll, openMain, mainReady, mldxRunning = s, r, p, q, o, m, run
	})
}

// Il vero percorso di Windows e di macOS: si apre un finto programma e si aspetta che sia pronto.
func TestOpenReal(t *testing.T) {
	if os.Getenv("CI") == "" || runtime.GOOS == "linux" || mldxRunning() {
		t.Skip()
	}
	fastOpen(t)
	a := testApp(t)
	c := fakeConf{File: filepath.Join(a.dir, "log.sql")}
	os.WriteFile(c.File, []byte("x"), 0o600)
	a.set.MLDXPath = c.File
	var exe string
	if runtime.GOOS == "windows" {
		l, _ := net.ListenUDP("udp4", &net.UDPAddr{})
		c.Port = l.LocalAddr().(*net.UDPAddr).Port
		if !mainReady("", c.Port) {
			t.Fatal("porta in ascolto non vista")
		}
		l.Close()
		a.set.L4Port = c.Port
		exe = filepath.Join(os.TempDir(), "Finto Log4OM è qui", "L4ONG.exe")
		a.exe = exe
	} else {
		app := "/Applications/MacLoggerDX.app"
		if _, err := os.Stat(app); err == nil {
			t.Skip("c'è quello vero")
		}
		defer os.RemoveAll(app)
		exe = app + "/Contents/MacOS/MacLoggerDX"
		os.MkdirAll(filepath.Dir(exe), 0o755)
		os.WriteFile(app+"/Contents/Info.plist", []byte(`<?xml version="1.0"?><plist version="1.0"><dict><key>CFBundleExecutable</key><string>MacLoggerDX</string><key>CFBundleIdentifier</key><string>it.iu6cws.finto</string><key>CFBundlePackageType</key><string>APPL</string><key>CFBundleName</key><string>MacLoggerDX</string></dict></plist>`), 0o644)
	}
	fakeExe(t, exe, c)
	if runtime.GOOS == "darwin" {
		os.Remove(filepath.Dir(exe) + "/finto.json") // un file in più lì dentro disturba la firma
		b, _ := json.Marshal(c)
		os.WriteFile(filepath.Dir(exe)+"/finto.json", b, 0o644)
		exec.Command("/System/Library/Frameworks/CoreServices.framework/Frameworks/LaunchServices.framework/Support/lsregister", "-f", "/Applications/MacLoggerDX.app").Run()
	}
	start := time.Now()
	j := &job{}
	if err := a.startMain(context.Background(), j, a.set); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(start); d < 1500*time.Millisecond || !mldxRunning() {
		t.Fatal("non ha aspettato che fosse pronto", d)
	}
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Base(mainExe()), "L4ONG.exe") {
		t.Fatal(mainExe())
	}
	t.Log("aperto e pronto in", time.Since(start))
	for i := 0; i < 100 && mldxRunning(); i++ {
		time.Sleep(200 * time.Millisecond)
	}
	if mldxRunning() || (c.Port > 0 && mainReady("", c.Port)) {
		t.Fatal("ancora in funzione")
	}
}

func TestSendOpens(t *testing.T) {
	useLog4OM(t)
	fastOpen(t)
	a := testApp(t)
	a.set.MLDXPath = filepath.Join(a.dir, "IU6CWS.SQLite")
	l4DB(t, a.set.MLDXPath)
	a.read("mldx")
	opened := 0
	var ready atomic.Bool
	mldxRunning = func() bool { return opened > 0 }
	openMain = func(string) error {
		opened++
		time.AfterFunc(100*time.Millisecond, func() { ready.Store(true) })
		return nil
	}
	mainReady = func(string, int) bool { return ready.Load() }
	// Non manca niente: il programma resta chiuso.
	if err := a.send("mldx", 0, nil); err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, a); !j.Good || opened != 0 {
		t.Fatal(j, opened)
	}
	os.WriteFile(filepath.Join(a.dir, "import", "m.adi"), []byte(adifFile([]Fields{rec("x", "NEW1", "20260101", "1001", "40m", "FT8").F})), 0o600)
	a.read("file")
	// Non diventa pronto: nessun QSO parte e il messaggio dice cosa fare.
	mainReady, openReady = func(string, int) bool { return false }, 60*time.Millisecond
	a.send("mldx", 0, nil)
	if j := waitJob(t, a); j.Good || j.Done != 0 || opened != 1 || !strings.Contains(j.Msg, "UDP INBOUND") {
		t.Fatal(j, opened)
	}
	// Ferma mentre aspetta.
	opened, openReady = 0, 20*time.Second
	a.send("mldx", 0, nil)
	time.Sleep(100 * time.Millisecond)
	a.mu.Lock()
	a.job.stop = true
	a.job.kill()
	a.mu.Unlock()
	if j := waitJob(t, a); j.Done != 0 || !strings.HasPrefix(j.Msg, "Fermato") {
		t.Fatal(j)
	}
	// Pronto: il QSO parte (qui nessuno lo scrive, quindi si ferma al controllo).
	ready.Store(false)
	opened, mainReady = 0, func(string, int) bool { return ready.Load() }
	mldxWait = 200 * time.Millisecond
	a.send("mldx", 0, nil)
	if j := waitJob(t, a); opened != 1 || j.Done != 1 || !strings.Contains(j.Msg, "non è arrivato") {
		t.Fatal(j, opened)
	}
}

func TestL4Link(t *testing.T) {
	d := t.TempDir()
	os.MkdirAll(filepath.Join(d, "Log4OM"), 0o755)
	for _, n := range []string{"Uninstall Log4OM.lnk", "Log4OM User Guide.lnk", "Log4OM Next Generation.lnk", "Log4OM 2.lnk", "Log4OM 2 Uninstall.lnk", "Altro.lnk"} {
		os.WriteFile(filepath.Join(d, "Log4OM", n), nil, 0o600)
	}
	if p := l4Link([]string{filepath.Join(d, "manca"), d}); filepath.Base(p) != "Log4OM 2.lnk" {
		t.Fatal(p)
	}
	if p := l4Link([]string{t.TempDir()}); p != "" {
		t.Fatal(p)
	}
}
