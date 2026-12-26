package main

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNewer(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"v1.10.0", "1.9.2", true}, {"1.5.0", "1.5.0", false}, {"1.5", "1.5.0", false}, {"1.5.0.1", "1.5.0", true}, {"1.4.9", "1.5.0", false},
		{"2.0.0-beta", "1.5.0", false}, {"", "1.5.0", false}, {"../9", "1.5.0", false}, {"+9.0", "1.5.0", false}} {
		if newer(c.a, c.b) != c.want {
			t.Error(c)
		}
	}
}

func zipOf(t *testing.T, files map[string]string) []byte {
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	for n, c := range files {
		f, err := w.Create(n)
		if err != nil {
			t.Fatal(err)
		}
		f.Write([]byte(c))
	}
	w.Close()
	return b.Bytes()
}

func TestUpdateFetch(t *testing.T) {
	data := zipOf(t, map[string]string{"Cartella/file.txt": "ciao"})
	sum := sha256.Sum256(data)
	digest, tag, name, extra := "sha256:"+hex.EncodeToString(sum[:]), "v99.0.0", "LogUnico-99.0.0-"+updateAsset+".zip", []byte(nil)
	var srv *httptest.Server
	base := ""
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/latest" {
			json.NewEncoder(w).Encode(map[string]any{"tag_name": tag, "body": "note", "assets": []any{
				map[string]any{"name": "Log-Unico-99.0.0-sorgenti.zip", "browser_download_url": srv.URL + "/f/s", "size": 5, "digest": digest},
				map[string]any{"name": name, "browser_download_url": base + "z.zip", "size": len(data), "digest": digest}}})
			return
		}
		w.Write(append(append([]byte(nil), data...), extra...))
	}))
	defer srv.Close()
	base = srv.URL + "/f/"
	defer func(a, f string) { updateAPI, updateFiles = a, f }(updateAPI, updateFiles)
	updateAPI, updateFiles = srv.URL+"/latest", srv.URL+"/f/"

	u, err := fetchUpdate()
	if err != nil || u.Version != "99.0.0" || !u.Ready || u.Notes != "note" {
		t.Fatal(u, err)
	}
	p := filepath.Join(t.TempDir(), "z.zip")
	last := 0
	if err := download(u, p, func(n int) { last = n }); err != nil || last != 100 {
		t.Fatal(err, last)
	}
	d := t.TempDir()
	if err := unpack(p, d); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(d, "Cartella", "file.txt")); string(b) != "ciao" {
		t.Fatal(string(b))
	}
	bad := u
	bad.sum = strings.Repeat("0", 64)
	if download(bad, p, func(int) {}) == nil {
		t.Fatal("impronta sbagliata accettata")
	}
	extra = []byte("coda")
	if download(u, p, func(int) {}) == nil {
		t.Fatal("file più lungo accettato")
	}
	base = "https://esempio.invalid/" // file fuori dal repository
	if u, _ := fetchUpdate(); u.Ready {
		t.Fatal("indirizzo estraneo accettato")
	}
	base, digest = srv.URL+"/f/", ""
	if u, _ := fetchUpdate(); u.Ready || u.Version == "" {
		t.Fatal("file senza impronta accettato")
	}
	tag = "v" + appVersion
	if u, _ := fetchUpdate(); u.Version != "" {
		t.Fatal("stessa versione proposta")
	}
}

func TestUnpackBad(t *testing.T) {
	for _, n := range []string{"../fuori.txt", `..\fuori.txt`, "/tmp/fuori.txt", "a/../../fuori.txt"} {
		p := filepath.Join(t.TempDir(), "z.zip")
		os.WriteFile(p, zipOf(t, map[string]string{n: "x"}), 0o600)
		if unpack(p, t.TempDir()) == nil {
			t.Error("accettato", n)
		}
	}
	var b bytes.Buffer
	w := zip.NewWriter(&b)
	h := &zip.FileHeader{Name: "link"}
	h.SetMode(os.ModeSymlink | 0o777)
	f, _ := w.CreateHeader(h)
	f.Write([]byte("/etc"))
	w.Close()
	p := filepath.Join(t.TempDir(), "z.zip")
	os.WriteFile(p, b.Bytes(), 0o600)
	if unpack(p, t.TempDir()) == nil {
		t.Error("collegamento simbolico accettato")
	}
}

func TestSwap(t *testing.T) {
	d := t.TempDir()
	old, neu, aside := filepath.Join(d, "app"), filepath.Join(d, "nuova"), filepath.Join(d, "vecchia")
	os.WriteFile(old, []byte("1"), 0o600)
	if swap(old, neu, aside) == nil {
		t.Fatal("manca la versione nuova: doveva fallire")
	}
	if b, _ := os.ReadFile(old); string(b) != "1" {
		t.Fatal("la versione vecchia non è tornata al suo posto")
	}
	os.WriteFile(neu, []byte("2"), 0o600)
	if err := swap(old, neu, aside); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(old)
	c, _ := os.ReadFile(aside)
	if string(b) != "2" || string(c) != "1" {
		t.Fatal(string(b), string(c))
	}
}

func TestUpdateGuards(t *testing.T) {
	a := testApp(t)
	if a.startUpdate() == nil {
		t.Fatal("nessuna versione nuova")
	}
	a.upd = updState{Version: "99.0.0", Ready: true}
	a.job = &job{Busy: true}
	if a.startUpdate() == nil {
		t.Fatal("aggiornamento durante un invio")
	}
	a.job = nil
	a.upd.Busy = true
	if a.send("udp", 0, nil) == nil {
		t.Fatal("invio durante un aggiornamento")
	}
	if !a.set.UpdCheck || a.set.UpdAuto {
		t.Fatal("impostazioni predefinite")
	}
}
