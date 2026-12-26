//go:build !windows

package main

import (
	"net"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func freePort(t *testing.T) int {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	return c.LocalAddr().(*net.UDPAddr).Port
}

func count(a *app) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.src["udp"].Count
}

func TestMulticast(t *testing.T) {
	port := freePort(t)
	mk := func() *app {
		a := testApp(t)
		a.set.UDPAddr, a.set.UDPPort = defGroup, port
		a.startUDP()
		if a.udpErr != "" {
			t.Fatal(a.udpErr)
		}
		t.Cleanup(func() { a.udp.Close() })
		return a
	}
	// Due programmi sullo stesso gruppo, più uno (come MacLoggerDX) sulla porta diretta.
	a, b := mk(), mk()
	lc := net.ListenConfig{Control: reuse}
	pc, err := lc.ListenPacket(t.Context(), "udp4", net.JoinHostPort("0.0.0.0", itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	c, err := dialUDP(defGroup, port)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	c.Write(udpPacket("wsjtx12", rec("x", "A1A", "20260101", "1001", "20m", "FT8").F))
	time.Sleep(300 * time.Millisecond)
	if count(a) != 1 || count(b) != 1 {
		t.Fatal("multicast", count(a), count(b))
	}
	// Un pacchetto diretto deve arrivare all'altro programma e non a noi.
	d, _ := net.Dial("udp4", net.JoinHostPort("127.0.0.1", itoa(port)))
	defer d.Close()
	d.Write(udpPacket("wsjtx12", rec("x", "B1B", "20260101", "1001", "20m", "FT8").F))
	time.Sleep(200 * time.Millisecond)
	if count(a) != 1 {
		t.Fatal("abbiamo intercettato un pacchetto diretto")
	}
	buf, got := make([]byte, 4096), false
	pc.SetReadDeadline(time.Now().Add(500 * time.Millisecond))
	for {
		n, _, err := pc.ReadFrom(buf)
		if err != nil {
			break
		}
		if r := parseUDP(buf[:n]); len(r) == 1 && r[0]["call"] == "B1B" {
			got = true
		}
	}
	if !got {
		t.Fatal("il pacchetto diretto non è arrivato all'altro programma")
	}
}

// Mandando al gruppo su cui ascoltiamo non dobbiamo rileggere i nostri QSO.
func TestMulticastEco(t *testing.T) {
	port := freePort(t)
	a := testApp(t)
	a.set.UDPAddr, a.set.UDPPort, a.set.OutHost, a.set.OutPort, a.set.OutMs, a.set.OutFormat = defGroup, port, defGroup, port, 5, "adif"
	a.startUDP()
	defer a.udp.Close()
	os.WriteFile(filepath.Join(a.dir, "import", "m.adi"), []byte(adifFile([]Fields{rec("x", "A1A", "20260101", "1001", "20m", "FT8").F})), 0o600)
	a.read("file")
	if err := a.send("udp", 0, []string{a.qsos[0].key()}); err != nil {
		t.Fatal(err)
	}
	if j := waitJob(t, a); j.OK != 1 {
		t.Fatal(j)
	}
	time.Sleep(300 * time.Millisecond)
	if count(a) != 0 {
		t.Fatal("eco dei nostri pacchetti")
	}
}

func TestSettingsUpgrade(t *testing.T) {
	d := t.TempDir()
	w := func(s string) Settings {
		os.WriteFile(filepath.Join(d, "settings.json"), []byte(s), 0o600)
		return newApp(d).set
	}
	if s := w(`{"udpOn":true,"udpAddr":"","udpPort":2333,"lotwUser":"iu6cws"}`); !s.UDPMulti || s.UDPAddr != defGroup || s.UDPPort != defPort || s.LoTWUser != "iu6cws" {
		t.Fatal(s)
	}
	if s := w(`{"udpAddr":"","udpPort":5000}`); s.UDPMulti || s.UDPPort != 5000 {
		t.Fatal(s)
	}
	if s := w(`{"udpMulti":false,"udpAddr":"224.0.0.1","udpPort":2333}`); s.UDPMulti || s.UDPPort != 2333 {
		t.Fatal(s)
	}
}
