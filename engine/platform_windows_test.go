package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestDPAPI(t *testing.T) {
	d := t.TempDir()
	s := secretStore{dir: d}
	if err := s.set(map[string]string{"qrzKey": "ABCD-segreta-è"}); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(secretFile(d))
	if len(b) == 0 || strings.Contains(string(b), "segreta") {
		t.Fatal("password non cifrata")
	}
	if c := (&secretStore{dir: d}); c.get("qrzKey") != "ABCD-segreta-è" {
		t.Fatal(c.get("qrzKey"))
	}
}

func TestPercorsi(t *testing.T) {
	base := t.TempDir()
	t.Setenv("LOCALAPPDATA", base)
	p := filepath.Join(base, "WSJT-X", "wsjtx_log.adi")
	os.MkdirAll(filepath.Dir(p), 0o700)
	os.WriteFile(p, []byte("x"), 0o600)
	if c := logCandidates(); len(c) == 0 || c[0] != p {
		t.Fatal(c)
	}
	if d := defaultOutDir(); !filepath.IsAbs(d) {
		t.Fatal(d)
	}
	// MacLoggerDX assente non deve bloccare il log finale.
	a := testApp(t)
	a.boot()
	if e := a.srcErr("mldx"); e != "" || a.src["wsjtx"].At == 0 {
		t.Fatal(e)
	}
}

func TestMulticastWindows(t *testing.T) {
	c0, _ := net.ListenUDP("udp4", &net.UDPAddr{})
	port := c0.LocalAddr().(*net.UDPAddr).Port
	c0.Close()
	var apps []*app
	for range 2 {
		a := testApp(t)
		a.set.UDPAddr, a.set.UDPPort = defGroup, port
		a.startUDP()
		if a.udpErr != "" {
			t.Fatal(a.udpErr)
		}
		defer a.udp.Close()
		apps = append(apps, a)
	}
	c, err := dialUDP(defGroup, port)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write(udpPacket("wsjtx12", rec("x", "A1A", "20260101", "1001", "20m", "FT8").F))
	time.Sleep(500 * time.Millisecond)
	for i, a := range apps {
		a.mu.Lock()
		n := a.src["udp"].Count
		a.mu.Unlock()
		if n != 1 {
			t.Fatal("copia", i, "ricevuti", n)
		}
	}
}
