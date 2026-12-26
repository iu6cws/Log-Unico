package main

import (
	"archive/zip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Aggiornamenti: l'ultima Release pubblicata su GitHub. I due indirizzi sono variabili solo perché
// le prove automatiche li sostituiscono in compilazione (-ldflags -X).
var (
	updateAPI   = "https://api.github.com/repos/iu6cws/Log-Unico/releases/latest"
	updateFiles = "https://github.com/iu6cws/Log-Unico/releases/download/"
)

const (
	releasesPage  = "https://github.com/iu6cws/Log-Unico/releases/latest"
	maxUpdateSize = 200 << 20
)

type updState struct {
	Version string `json:"version"` // versione nuova; vuota se non ce n'è
	Notes   string `json:"notes"`
	Ready   bool   `json:"ready"` // c'è il file per questo sistema
	At      int64  `json:"at"`    // ultimo controllo riuscito
	Busy    bool   `json:"busy"`
	Restart bool   `json:"restart"`
	Pct     int    `json:"pct"`
	Msg     string `json:"msg"`
	Err     string `json:"err"`
	url     string
	sum     string
	size    int64
}

type ghRelease struct {
	Tag    string `json:"tag_name"`
	Body   string `json:"body"`
	Draft  bool   `json:"draft"`
	Pre    bool   `json:"prerelease"`
	Assets []struct {
		Name   string `json:"name"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

// versionParts accetta solo numeri separati da punti ("1.10.0").
func versionParts(s string) ([]int, bool) {
	var out []int
	for _, p := range strings.Split(strings.TrimPrefix(s, "v"), ".") {
		n, err := strconv.Atoi(p)
		if err != nil || n < 0 || !digits(p) {
			return nil, false
		}
		out = append(out, n)
	}
	return out, len(out) <= 4
}

func newer(a, b string) bool {
	x, ok1 := versionParts(a)
	y, ok2 := versionParts(b)
	if !ok1 || !ok2 {
		return false
	}
	for i := 0; i < len(x) || i < len(y); i++ {
		var p, q int
		if i < len(x) {
			p = x[i]
		}
		if i < len(y) {
			q = y[i]
		}
		if p != q {
			return p > q
		}
	}
	return false
}

func fetchUpdate() (updState, error) {
	var u updState
	req, err := http.NewRequest("GET", updateAPI, nil)
	if err != nil {
		return u, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	body, err := httpDo("GitHub", req, 20*time.Second)
	if err != nil {
		return u, err
	}
	var r ghRelease
	if json.Unmarshal([]byte(body), &r) != nil || r.Tag == "" {
		return u, errors.New(tr("GitHub: risposta non riconosciuta", "GitHub: reply not recognized"))
	}
	u.At = time.Now().Unix()
	if r.Draft || r.Pre || !newer(r.Tag, appVersion) {
		return u, nil
	}
	u.Version = strings.TrimPrefix(r.Tag, "v")
	u.Notes = r.Body
	if x := []rune(u.Notes); len(x) > 4000 {
		u.Notes = string(x[:4000]) + "…"
	}
	want := "LogUnico-" + u.Version + "-" + updateAsset + ".zip"
	for _, a := range r.Assets {
		sum, ok := strings.CutPrefix(a.Digest, "sha256:")
		if a.Name == want && ok && len(sum) == 64 && a.Size > 0 && a.Size <= maxUpdateSize && strings.HasPrefix(a.URL, updateFiles) {
			u.url, u.sum, u.size, u.Ready = a.URL, strings.ToLower(sum), a.Size, true
		}
	}
	return u, nil
}

// checkUpdate chiede a GitHub se c'è una versione nuova.
func (a *app) checkUpdate() error {
	a.mu.Lock()
	if a.upd.Busy {
		a.mu.Unlock()
		return nil
	}
	a.mu.Unlock()
	u, err := fetchUpdate()
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.upd.Busy {
		return nil
	}
	if err != nil {
		return err
	}
	a.upd = u
	return nil
}

// updateLoop: controllo poco dopo l'avvio e poi una volta al giorno.
func (a *app) updateLoop(first time.Duration) {
	time.Sleep(first)
	for start := true; ; start = false {
		a.mu.Lock()
		on, auto := a.set.UpdCheck, a.set.UpdAuto
		a.mu.Unlock()
		if on && a.checkUpdate() == nil && start && auto {
			a.startUpdate() // da solo si installa solo all'avvio, mai mentre si lavora
		}
		time.Sleep(24 * time.Hour)
	}
}

func (a *app) startUpdate() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	switch {
	case a.upd.Busy:
		return errors.New(tr("aggiornamento già in corso", "update already in progress"))
	case a.upd.Version == "":
		return errors.New(tr("non c'è una versione nuova", "there is no new version"))
	case !a.upd.Ready:
		return errors.New(tr("per questo sistema il file non è ancora pronto: riprova più tardi", "the file for this system is not ready yet: try again later"))
	case a.job != nil && a.job.Busy:
		return errors.New(tr("c'è un invio in corso: aggiorna quando è finito", "sending is in progress: update when it has finished"))
	}
	a.upd.Busy, a.upd.Err, a.upd.Msg, a.upd.Pct = true, "", tr("Scarico l'aggiornamento", "Downloading the update"), 0
	go a.runUpdate(a.upd)
	return nil
}

func (a *app) runUpdate(u updState) {
	say := func(m string, pct int) {
		a.mu.Lock()
		a.upd.Msg, a.upd.Pct = m, pct
		a.mu.Unlock()
	}
	relaunch, err := func() (func() error, error) {
		dir := filepath.Join(a.dir, "aggiornamento")
		if err := updatePossible(); err != nil {
			return nil, err
		}
		os.RemoveAll(filepath.Join(dir, "nuova"))
		if err := os.MkdirAll(filepath.Join(dir, "nuova"), 0o700); err != nil {
			return nil, errors.New(tr("non posso scrivere nella cartella dati", "cannot write to the data folder"))
		}
		z := filepath.Join(dir, "nuova.zip")
		defer os.Remove(z)
		if err := download(u, z, func(p int) { say(tr("Scarico l'aggiornamento", "Downloading the update"), p) }); err != nil {
			return nil, err
		}
		say(tr("Installo la versione ", "Installing version ")+u.Version, 100)
		if err := unpack(z, filepath.Join(dir, "nuova")); err != nil {
			return nil, err
		}
		return installUpdate(filepath.Join(dir, "nuova"), filepath.Join(dir, "precedente"), u.Version, a)
	}()
	if err != nil {
		a.mu.Lock()
		a.upd.Busy, a.upd.Msg, a.upd.Err = false, "", err.Error()
		a.mu.Unlock()
		return
	}
	a.mu.Lock()
	a.upd.Restart, a.upd.Msg = true, tr("Riapro Log Unico", "Reopening Log Unico")
	a.mu.Unlock()
	time.Sleep(1500 * time.Millisecond) // la finestra fa in tempo a mostrare il messaggio
	a.mu.Lock()                         // da qui nessuno scrive più file: si può uscire
	if err := relaunch(); err != nil {
		a.upd.Busy, a.upd.Restart, a.upd.Msg = false, false, ""
		a.upd.Err = tr("la versione nuova è installata: chiudi e riapri Log Unico", "the new version is installed: close and reopen Log Unico")
		a.mu.Unlock()
		return
	}
	exit(0)
}

var exit = os.Exit

func download(u updState, path string, progress func(int)) error {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, "GET", u.url, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", userAgent)
	secure := strings.HasPrefix(u.url, "https://")
	c := http.Client{CheckRedirect: func(r *http.Request, via []*http.Request) error {
		if secure && r.URL.Scheme != "https" || len(via) > 5 {
			return errors.New(tr("reindirizzamento non sicuro", "unsafe redirect"))
		}
		return nil
	}}
	resp, err := c.Do(req)
	if err != nil {
		var ue *url.Error
		if errors.As(err, &ue) {
			err = ue.Err
		}
		return fmt.Errorf(tr("scaricamento non riuscito (%v)", "download failed (%v)"), err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf(tr("scaricamento non riuscito: errore HTTP %d", "download failed: HTTP error %d"), resp.StatusCode)
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0o600)
	if err != nil {
		return errors.New(tr("non posso salvare l'aggiornamento", "cannot save the update"))
	}
	defer f.Close()
	h := sha256.New()
	var n int64
	buf := make([]byte, 128<<10)
	for {
		k, err := resp.Body.Read(buf)
		if n += int64(k); n > u.size {
			return errors.New(tr("il file scaricato non è quello pubblicato: non l'ho installato", "the downloaded file is not the published one: it was not installed"))
		}
		h.Write(buf[:k])
		if _, e := f.Write(buf[:k]); e != nil {
			return errors.New(tr("non posso salvare l'aggiornamento: controlla lo spazio su disco", "cannot save the update: check the disk space"))
		}
		progress(int(n * 100 / u.size))
		if err == io.EOF {
			break
		}
		if err != nil {
			return errors.New(tr("scaricamento interrotto: riprova", "download interrupted: try again"))
		}
	}
	if n != u.size || hex.EncodeToString(h.Sum(nil)) != u.sum {
		return errors.New(tr("il file scaricato non è quello pubblicato: non l'ho installato", "the downloaded file is not the published one: it was not installed"))
	}
	return f.Close()
}

// unpack estrae solo file e cartelle normali, sempre dentro dir.
func unpack(path, dir string) error {
	bad := errors.New(tr("l'archivio dell'aggiornamento non è valido", "the update archive is not valid"))
	z, err := zip.OpenReader(path)
	if err != nil {
		return bad
	}
	defer z.Close()
	var total uint64
	for _, e := range z.File {
		name := strings.ReplaceAll(e.Name, `\`, "/")
		if total += e.UncompressedSize64; total > 3*maxUpdateSize || !filepath.IsLocal(filepath.FromSlash(name)) {
			return bad
		}
		p := filepath.Join(dir, filepath.FromSlash(name))
		if strings.HasSuffix(name, "/") || e.Mode().IsDir() {
			if os.MkdirAll(p, 0o755) != nil {
				return bad
			}
			continue
		}
		if !e.Mode().IsRegular() || os.MkdirAll(filepath.Dir(p), 0o755) != nil {
			return bad
		}
		if err := func() error {
			r, err := e.Open()
			if err != nil {
				return err
			}
			defer r.Close()
			mode := os.FileMode(0o644)
			if e.Mode()&0o111 != 0 {
				mode = 0o755
			}
			w, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, mode)
			if err != nil {
				return err
			}
			if _, err = io.Copy(w, io.LimitReader(r, int64(e.UncompressedSize64)+1)); err != nil {
				w.Close()
				return err
			}
			return w.Close()
		}(); err != nil {
			return bad
		}
	}
	return nil
}

// swap mette nuovo al posto di vecchio con due rinomine nella stessa cartella. Se la seconda
// fallisce rimette il vecchio dov'era.
func swap(old, neu, aside string) error {
	if err := os.Rename(old, aside); err != nil {
		return err
	}
	if err := os.Rename(neu, old); err != nil {
		if e := os.Rename(aside, old); e != nil {
			return fmt.Errorf(tr("la versione precedente è in %s: rimettila tu al suo posto", "the previous version is in %s: put it back in place yourself"), aside)
		}
		return err
	}
	return nil
}
