package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestWaitClosed(t *testing.T) {
	a := testApp(t)
	a.token = "abc"
	s := httptest.NewServer(a.handler())
	defer s.Close()
	a.host = strings.TrimPrefix(s.URL, "http://")
	call := func(m, p string) {
		q, _ := http.NewRequest(m, s.URL+p, strings.NewReader("{}"))
		q.Header.Set("X-Token", "abc")
		if r, err := http.DefaultClient.Do(q); err != nil || r.StatusCode != 200 {
			t.Fatal(p, err)
		}
	}
	f := filepath.Join(a.dir, "istanza.url")
	os.WriteFile(f, []byte(s.URL+"/?t=abc"), 0o600)
	if running(f) == "" {
		t.Fatal("copia aperta non riconosciuta")
	}
	os.WriteFile(f, []byte(s.URL+"/?t=no"), 0o600)
	if running(f) != "" {
		t.Fatal("chiave sbagliata accettata")
	}
	done := make(chan bool)
	go func() { a.waitClosed(20 * time.Millisecond); close(done) }()
	time.Sleep(60 * time.Millisecond)
	call("POST", "/api/bye") // ricaricamento della pagina: subito dopo torna a chiamare
	call("GET", "/api/state")
	select {
	case <-done:
		t.Fatal("chiusa durante un ricaricamento")
	case <-time.After(300 * time.Millisecond):
	}
	call("POST", "/api/bye")
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("non si è chiusa")
	}
}
