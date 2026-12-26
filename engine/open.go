package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

var (
	openStart = 60 * time.Second // tempo massimo perché il programma parta
	openReady = 90 * time.Second // tempo massimo perché sia pronto a ricevere
	openPause = 4 * time.Second  // ultimo respiro prima del primo QSO
	openPoll  = 500 * time.Millisecond
)

// startMain apre il log principale e aspetta che sia pronto a ricevere i QSO.
func (a *app) startMain(ctx context.Context, j *job, set Settings) error {
	a.mu.Lock()
	j.Msg = fmt.Sprintf(tr("Apro %s e aspetto che sia pronto", "Opening %s and waiting until it is ready"), mainLog)
	exe := a.exe
	a.mu.Unlock()
	stopped := errors.New(tr("Fermato. Nessun QSO inviato", "Stopped. No QSOs sent"))
	if ctx.Err() != nil {
		return stopped
	}
	if err := openMain(exe); err != nil {
		return err
	}
	until := func(max time.Duration, ok func() bool) (bool, error) {
		for end := time.Now().Add(max); ; {
			if ctx.Err() != nil {
				return false, stopped
			}
			if ok() {
				return true, nil
			}
			if time.Now().After(end) {
				return false, nil
			}
			select {
			case <-ctx.Done():
			case <-time.After(openPoll):
			}
		}
	}
	if ok, err := until(openStart, mldxRunning); err != nil {
		return err
	} else if !ok {
		return fmt.Errorf(tr("%s non si è aperto: aprilo tu e riprova", "%s did not open: open it yourself and try again"), mainLog)
	}
	path := mainPath(set)
	if ok, err := until(openReady, func() bool { return mainReady(path, set.L4Port) }); err != nil {
		return err
	} else if !ok && mainLog == "Log4OM" {
		return fmt.Errorf(tr("Log4OM è aperto ma non riceve sulla porta UDP %d. Se ti chiede qualcosa, rispondi e riprova; altrimenti controlla la connessione UDP INBOUND di tipo ADIF_MESSAGE in Settings › Program Configuration › Software integration › Connections",
			"Log4OM is open but is not receiving on UDP port %d. If it is asking something, answer and try again; otherwise check the UDP INBOUND connection of type ADIF_MESSAGE in Settings › Program Configuration › Software integration › Connections"), set.L4Port)
	}
	select {
	case <-ctx.Done():
		return stopped
	case <-time.After(openPause):
	}
	return nil
}

// l4Link sceglie il collegamento a Log4OM tra quelli del menu Start, che contiene anche manuali e strumenti.
func l4Link(dirs []string) string {
	best := ""
	for _, d := range dirs {
		filepath.WalkDir(d, func(p string, e os.DirEntry, err error) error {
			n := strings.ToLower(filepath.Base(p))
			if err != nil || e.IsDir() || filepath.Ext(n) != ".lnk" || !strings.HasPrefix(n, "log4om") {
				return nil
			}
			for _, no := range []string{"unins", "disins", "guid", "manual", "help", "communicator", "web", "site", "forum", "update"} {
				if strings.Contains(n, no) {
					return nil
				}
			}
			if best == "" || len(n) < len(filepath.Base(best)) {
				best = p
			}
			return nil
		})
	}
	return best
}
