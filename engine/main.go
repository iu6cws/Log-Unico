package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Variabile e non costante solo per le prove automatiche dell'aggiornamento.
var appVersion = "1.7.0"

// resumeEnv passa indirizzo e chiave alla versione nuova dopo un aggiornamento (Windows).
const resumeEnv = "LOGUNICO_RIPRENDI"

//go:embed web
var webFS embed.FS

func main() {
	data := flag.String("data", defaultDataDir(), "cartella dati")
	child := flag.Bool("child", false, "termina quando si chiude lo standard input")
	noWindow := flag.Bool("no-window", false, "non aprire la finestra")
	flag.Parse()
	dir := expand(*data)
	if err := os.MkdirAll(filepath.Join(dir, "import"), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	window := ownWindow && !*child && !*noWindow
	resume := strings.Fields(os.Getenv(resumeEnv))
	os.Unsetenv(resumeEnv)
	if len(resume) != 2 || !strings.HasPrefix(resume[0], "127.0.0.1:") || len(resume[1]) != 48 {
		resume = nil
	}
	inst := filepath.Join(dir, "istanza.url")
	if window && resume == nil {
		if u := running(inst); u != "" { // già aperta: basta mostrarla
			showWindow(u, dir)
			return
		}
	}
	a := newApp(dir)
	b := make([]byte, 24)
	rand.Read(b)
	a.token = hex.EncodeToString(b)
	addr := "127.0.0.1:0"
	if resume != nil {
		addr, a.token = resume[0], resume[1]
	}
	ln, err := net.Listen("tcp4", addr)
	for i := 0; err != nil && resume != nil && i < 75; i++ { // la versione vecchia si sta chiudendo
		time.Sleep(200 * time.Millisecond)
		ln, err = net.Listen("tcp4", addr)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	a.host = ln.Addr().String()
	url := fmt.Sprintf("http://%s/?t=%s", a.host, a.token)
	fmt.Printf("READY %s\n", url)
	if *child {
		go func() {
			io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}()
	}
	a.startUDP()
	go func() {
		a.boot()
		a.syncLoop()
	}()
	go cleanUpdate(dir)
	go a.updateLoop(10 * time.Second)
	if window {
		os.WriteFile(inst, []byte(url), 0o600)
		go func() {
			a.waitClosed(time.Second)
			os.Remove(inst)
			os.Exit(0)
		}()
		if resume == nil {
			go showWindow(url, dir)
		}
	}
	http.Serve(ln, a.handler())
}

// running restituisce l'indirizzo di un'altra copia di Log Unico già aperta.
func running(file string) string {
	b, err := os.ReadFile(file)
	u := strings.TrimSpace(string(b))
	if err != nil || !strings.HasPrefix(u, "http://127.0.0.1:") {
		return ""
	}
	c := http.Client{Timeout: 2 * time.Second}
	r, err := c.Get(u)
	if err != nil {
		return ""
	}
	r.Body.Close()
	if r.StatusCode != 200 || r.Header.Get("X-Log-Unico") == "" {
		return ""
	}
	return u
}

const (
	quietAfterBye = 6   // giri senza richieste dopo la chiusura della finestra (non un ricaricamento)
	quietMax      = 240 // la pagina ridotta a icona chiama almeno una volta al minuto
)

// waitClosed ritorna quando la finestra è chiusa e non c'è lavoro in corso. Conta i giri e non
// l'orologio: dopo la sospensione del PC l'app resta aperta.
func (a *app) waitClosed(step time.Duration) {
	last, quiet := a.hits.Load(), 0
	for {
		time.Sleep(step)
		if h := a.hits.Load(); h != last {
			last, quiet = h, 0
			continue
		}
		a.mu.Lock()
		busy := (a.job != nil && a.job.Busy) || a.upd.Busy
		a.mu.Unlock()
		if busy {
			quiet = 0
			continue
		}
		quiet++
		if quiet >= quietMax || (a.bye.Load() && quiet >= quietAfterBye) {
			return
		}
	}
}
