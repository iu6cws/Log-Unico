package main

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

type Settings struct {
	MLDXPath    string   `json:"mldxPath"`
	L4Port      int      `json:"l4Port"` // UDP su cui Log4OM riceve i QSO
	WSJTXPath   string   `json:"wsjtxPath"`
	Files       []string `json:"files"`
	LoTWUser    string   `json:"lotwUser"`
	EQSLUser    string   `json:"eqslUser"`
	EQSLNick    string   `json:"eqslNick"`
	UDPOn       bool     `json:"udpOn"`
	UDPMulti    bool     `json:"udpMulti"`
	UDPAddr     string   `json:"udpAddr"`
	UDPPort     int      `json:"udpPort"`
	OutHost     string   `json:"outHost"`
	OutPort     int      `json:"outPort"`
	OutFormat   string   `json:"outFormat"`
	OutMs       int      `json:"outMs"`
	TQSL        string   `json:"tqsl"`
	Station     string   `json:"station"`
	OutDir      string   `json:"outDir"`
	Tolerance   int      `json:"tolerance"`
	IncludeEQSL bool     `json:"includeEqsl"`
	AutoSync    bool     `json:"autoSync"`
	WebHours    int      `json:"webHours"`
	UpdCheck    bool     `json:"updCheck"`
	UpdAuto     bool     `json:"updAuto"`
	Lang        string   `json:"lang"` // "it", "en" o vuoto per seguire il sistema
}

func defaults() Settings {
	return Settings{MLDXPath: defaultMLDX(), L4Port: 2235, UDPOn: true, UDPMulti: true, UDPAddr: defGroup, UDPPort: defPort, OutHost: "127.0.0.1", OutPort: 2237,
		OutFormat: "wsjtx5", OutMs: 250, OutDir: defaultOutDir(), Tolerance: 5, IncludeEQSL: true, AutoSync: true, WebHours: 12, UpdCheck: true}
}

type srcState struct {
	Count int    `json:"count"`
	Bad   int    `json:"bad"`
	At    int64  `json:"at"`
	Err   string `json:"err"`
	Busy  bool   `json:"busy"`
	Prog  int    `json:"prog"`
	recs  []*Rec
}

type job struct {
	Dest  string   `json:"dest"`
	Total int      `json:"total"`
	Done  int      `json:"done"`
	OK    int      `json:"ok"`
	Dup   int      `json:"dup"`
	Fail  int      `json:"fail"`
	Busy  bool     `json:"busy"`
	Msg   string   `json:"msg"`
	Good  bool     `json:"good"`
	Errs  []string `json:"errs"`
	stop  bool
	kill  context.CancelFunc
}

const kofiURL = "https://ko-fi.com/iu6cws"

type app struct {
	mu      sync.Mutex
	dir     string
	token   string
	host    string
	set     Settings
	sec     secretStore
	src     map[string]*srcState
	qsos    []*QSO
	sent    map[string]map[string]bool // LoTW: inviati, in attesa che LoTW li elabori
	job     *job
	upd     updState
	rev     int
	udp     io.Closer
	udpErr  string
	ownPort atomic.Int32 // porta da cui trasmettiamo: i nostri pacchetti non vanno riletti
	lastADI string
	final   finalState
	fix     map[string]int // QSO con dati da completare, per destinazione
	hits    atomic.Int64   // richieste della finestra: se finiscono, la finestra è chiusa
	bye     atomic.Bool
	open    bool            // il log principale è aperto
	mainAt  string          // percorso del log principale letto per ultimo
	cols    map[string]bool // Log4OM: colonne del database
	exe     string          // Log4OM: programma visto in funzione, per riaprirlo
	openAt  time.Time
}

func newApp(dir string) *app {
	a := &app{dir: dir, set: defaults(), src: map[string]*srcState{}, sent: map[string]map[string]bool{"lotw": {}}}
	a.sec.dir = dir
	for _, s := range srcOrder {
		a.src[s] = &srcState{}
	}
	if b, err := os.ReadFile(filepath.Join(dir, "settings.json")); err == nil {
		json.Unmarshal(b, &a.set)
		// Impostazioni di una versione senza multicast: si passa al gruppo predefinito.
		if !strings.Contains(string(b), `"udpMulti"`) && a.set.UDPPort == 2333 {
			a.set.UDPAddr, a.set.UDPPort = defGroup, defPort
		} else if a.set.UDPMulti && groupIP(a.set.UDPAddr) == nil {
			a.set.UDPMulti = false
		}
	}
	setLang(a.set.Lang)
	if b, err := os.ReadFile(filepath.Join(dir, "programma.json")); err == nil {
		json.Unmarshal(b, &a.exe)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "inviati.json")); err == nil {
		json.Unmarshal(b, &a.sent)
	}
	if a.sent["lotw"] == nil {
		a.sent = map[string]map[string]bool{"lotw": {}}
	}
	return a
}

func writeAtomic(path string, b []byte) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func (a *app) saveJSON(name string, v any) error {
	b, _ := json.MarshalIndent(v, "", " ")
	return writeAtomic(filepath.Join(a.dir, name), b)
}

func (a *app) cachePath(s string) string { return filepath.Join(a.dir, s+".adi") }

// boot ricarica gli ultimi scaricamenti e legge i log locali.
func (a *app) boot() {
	for _, s := range []string{"qrz", "lotw", "eqsl", "udp"} {
		st, err := os.Stat(a.cachePath(s))
		if err != nil {
			continue
		}
		if f, err := readADIFile(a.cachePath(s)); err == nil {
			a.put(s, f, nil, st.ModTime().Unix())
		}
	}
	a.rebuild()
	for _, s := range []string{"mldx", "wsjtx", "file"} {
		a.read(s)
	}
}

func (a *app) put(s string, fields []Fields, err error, at int64) {
	var recs []*Rec
	bad := 0
	for _, f := range fields {
		if r, ok := newRec(f, s); ok {
			recs = append(recs, r)
		} else {
			bad++
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.src[s]
	st.Busy, st.Prog = false, 0
	if err != nil {
		st.Err = err.Error()
		return
	}
	st.Err, st.recs, st.Count, st.Bad, st.At = "", recs, len(recs), bad, at
}

func (a *app) rebuild() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.rebuildLocked()
}

func (a *app) rebuildLocked() {
	var all []*Rec
	for _, s := range srcOrder {
		all = append(all, a.src[s].recs...)
	}
	a.qsos = merge(all, a.set.Tolerance)
	a.fix = map[string]int{}
	for _, d := range []string{"mldx", "qrz"} {
		for _, q := range a.qsos {
			if len(a.gaps(q, d)) > 0 {
				a.fix[d]++
			}
		}
	}
	a.rev++
}

func (a *app) read(s string) {
	a.mu.Lock()
	st := a.src[s]
	if st == nil || st.Busy {
		a.mu.Unlock()
		return
	}
	set := a.set
	st.Busy, st.Prog, st.Err = true, 0, ""
	a.mu.Unlock()

	var f []Fields
	var err error
	now := time.Now().Unix()
	need := func(what string, vals ...string) bool {
		for _, v := range vals {
			if v == "" {
				err = errors.New(what)
				return false
			}
		}
		return true
	}
	switch s {
	case "mldx":
		p := mainPath(set)
		if p == "" { // nessun log trovato: non è un errore
			now = 0
			a.mu.Lock()
			a.mainAt = ""
			a.mu.Unlock()
			break
		}
		var cols map[string]bool
		if f, cols, err = readMain(p); err == nil {
			a.mu.Lock()
			a.mainAt, a.cols = p, cols
			a.mu.Unlock()
		}
	case "wsjtx":
		paths := []string{set.WSJTXPath}
		if set.WSJTXPath == "" {
			paths = logCandidates()
		}
		if len(paths) == 0 {
			now = 0
		}
		for _, p := range paths {
			x, e := readADIFile(p)
			if e != nil {
				err = e
				break
			}
			f = append(f, x...)
		}
	case "file":
		imp, _ := filepath.Glob(filepath.Join(a.dir, "import", "*"))
		for _, p := range append(imp, set.Files...) {
			x, e := readADIFile(p)
			if e != nil {
				err = e
				break
			}
			f = append(f, x...)
		}
		if len(imp)+len(set.Files) == 0 {
			now = 0
		}
	case "udp":
		if _, e := os.Stat(a.cachePath("udp")); e == nil {
			f, err = readADIFile(a.cachePath("udp"))
		}
	case "qrz":
		if key := a.sec.get("qrzKey"); need(tr("manca la chiave API: aprila in Impostazioni", "the API key is missing: enter it in Settings"), key) {
			f, err = fetchQRZ(key, 0, func(n int) { a.mu.Lock(); st.Prog = n; a.mu.Unlock() }, nil)
		}
	case "lotw":
		if p := a.sec.get("lotwPass"); need(tr("mancano utente o password: inseriscili in Impostazioni", "user or password missing: enter them in Settings"), set.LoTWUser, p) {
			f, err = fetchLoTW(set.LoTWUser, p)
		}
	case "eqsl":
		if p := a.sec.get("eqslPass"); need(tr("mancano utente o password: inseriscili in Impostazioni", "user or password missing: enter them in Settings"), set.EQSLUser, p) {
			f, err = fetchEQSL(set.EQSLUser, p, set.EQSLNick)
		}
	}
	if err == nil && (s == "qrz" || s == "lotw" || s == "eqsl") {
		if e := writeAtomic(a.cachePath(s), []byte(adifFile(f))); e != nil {
			err = e
		}
	}
	a.put(s, f, err, now)
	a.rebuild()
}

func (a *app) startUDP() {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.udp != nil {
		a.udp.Close()
		a.udp = nil
	}
	a.udpErr = ""
	if !a.set.UDPOn {
		return
	}
	addr := ""
	if a.set.UDPMulti {
		addr = a.set.UDPAddr
	}
	c, err := listenUDP(addr, a.set.UDPPort, &a.ownPort, a.gotUDP)
	if err != nil {
		a.udpErr = err.Error()
		return
	}
	a.udp = c
}

func (a *app) gotUDP(fs []Fields) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.src["udp"]
	var text strings.Builder
	for _, f := range fs {
		r, ok := newRec(f, "udp")
		if !ok {
			continue
		}
		known := false
		for _, o := range st.recs {
			if o.F["call"] == r.F["call"] && o.F["band"] == r.F["band"] && absI(o.T-r.T) < 60 && sameMode(o.F, r.F) {
				known = true
				break
			}
		}
		if !known {
			st.recs = append(st.recs, r)
			text.WriteString(adifRecord(r.F) + "\n")
		}
	}
	if text.Len() == 0 {
		return
	}
	st.Count, st.At = len(st.recs), time.Now().Unix()
	if f, err := os.OpenFile(a.cachePath("udp"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600); err == nil {
		f.WriteString(text.String())
		f.Close()
	} else {
		st.Err = tr("QSO ricevuto ma non salvato su disco", "QSO received but not saved to disk")
	}
	a.rebuildLocked()
}

// mainPath è il log principale: quello indicato in Impostazioni oppure quello trovato da solo.
func mainPath(s Settings) string {
	if s.MLDXPath != "" {
		return s.MLDXPath
	}
	return findMain()
}

// ---------- cosa manca e dove ----------

func (a *app) has(q *QSO, dest string) bool {
	if q.Src[dest] > 0 {
		return true
	}
	if dest == "lotw" {
		if a.sent["lotw"][q.key()] {
			return true
		}
		// LoTW non ancora letto: ci si basa su quanto annotato nel log principale.
		return a.src["lotw"].At == 0 && q.F["lotw_qsl_sent"] == "Y"
	}
	if dest == "qrz" {
		return a.src["qrz"].At == 0 && q.F["qrzcom_qso_upload_status"] == "Y"
	}
	return false
}

func (a *app) missing(q *QSO, dest string) bool {
	return q.ownLog() && q.F["band"] != "" && q.F["mode"] != "" && !a.has(q, dest)
}

func (a *app) missingList(dest string) []*QSO {
	var out []*QSO
	for _, q := range a.qsos {
		if a.missing(q, dest) {
			out = append(out, q)
		}
	}
	return out
}

// ---------- file ----------

func (a *app) exportDups() (string, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	dir := expand(a.set.OutDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, err
	}
	p := filepath.Join(dir, tr("Doppioni_", "Duplicates_")+mainLog+"_"+time.Now().Format("2006-01-02_150405")+".csv")
	f, err := os.Create(p)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	w := csv.NewWriter(f)
	w.Write([]string{tr("Nominativo", "Callsign"), tr("Data UTC", "UTC date"), tr("Ora UTC tenuta", "UTC time kept"), tr("Banda", "Band"), tr("Modo", "Mode"), tr("Copie in ", "Copies in ") + mainLog})
	n := 0
	for _, q := range a.qsos {
		if c := q.Src["mldx"]; c > 1 {
			w.Write([]string{q.F["call"], q.F["qso_date"], q.F["time_on"], q.F["band"], shownMode(q.F), strconv.Itoa(c)})
			n++
		}
	}
	w.Flush()
	return p, n, w.Error()
}

// ---------- invii ----------

func (a *app) send(dest string, limit int, keys []string) error {
	a.mu.Lock()
	if a.job != nil && a.job.Busy {
		a.mu.Unlock()
		return errors.New(tr("c'è già un invio in corso", "sending is already in progress"))
	}
	if a.upd.Busy {
		a.mu.Unlock()
		return errors.New(tr("aggiornamento in corso: riprova dopo il riavvio", "update in progress: try again after the restart"))
	}
	set := a.set
	tq := findTQSL(set.TQSL)
	var err error
	switch dest {
	case "qrz":
		if a.sec.get("qrzKey") == "" {
			err = errors.New(tr("manca la chiave API di QRZ: inseriscila in Impostazioni", "the QRZ API key is missing: enter it in Settings"))
		} else if a.src["qrz"].At == 0 {
			err = errors.New(tr("leggi prima QRZ: così l'app sa quali QSO ci sono già", "read QRZ first, so the app knows which QSOs are already there"))
		}
	case "lotw":
		if tq == "" {
			err = errors.New(tr("non trovo TQSL: indicane il percorso in Impostazioni", "TQSL not found: enter its path in Settings"))
		} else if set.Station == "" {
			err = errors.New(tr("scegli la Station Location di TQSL in Impostazioni", "choose the TQSL Station Location in Settings"))
		} else if a.src["lotw"].At == 0 && a.src["mldx"].At == 0 {
			err = errors.New(tr("leggi prima LoTW o ", "first read LoTW or ") + mainLog + tr(": così l'app sa quali QSO ci sono già", ", so the app knows which QSOs are already there"))
		}
	case "mldx":
		if a.src["mldx"].At == 0 {
			err = errors.New(tr("leggi prima il log di ", "first read the log of ") + mainLog)
		}
	case "mldx+":
		if a.src["mldx"].At == 0 {
			err = errors.New(tr("leggi prima il log di ", "first read the log of ") + mainLog)
		} else if mldxRunning() {
			err = errors.New(tr("chiudi ", "close ") + mainLog + tr(": i dati si completano solo quando non sta usando il suo log", ": data can be completed only while it is not using its log"))
		}
	case "qrz+":
		if a.sec.get("qrzKey") == "" || a.src["qrz"].At == 0 {
			err = errors.New(tr("collega e leggi prima QRZ", "connect and read QRZ first"))
		}
	case "files":
		if len(a.logFiles()) == 0 {
			err = errors.New(tr("indica in Impostazioni il percorso di almeno un file .adi", "enter the path of at least one .adi file in Settings"))
		}
	case "udp":
		if a.udp != nil && !set.UDPMulti && set.OutPort == set.UDPPort && (set.OutHost == "127.0.0.1" || set.OutHost == "localhost") {
			err = errors.New(tr("la porta di invio è la stessa su cui questa app ascolta: cambiane una", "the sending port is the same one this app listens on: change one of them"))
		}
	default:
		err = errors.New(tr("destinazione sconosciuta", "unknown destination"))
	}
	if err != nil {
		a.mu.Unlock()
		return err
	}
	ctx, cancel := context.WithCancel(context.Background())
	j := &job{Dest: dest, Busy: true, Msg: tr("Preparo l'invio", "Preparing to send"), kill: cancel, Errs: []string{}}
	a.job = j
	a.mu.Unlock()
	go a.run(ctx, j, set, tq, limit, keys)
	return nil
}

func (a *app) run(ctx context.Context, j *job, set Settings, tq string, limit int, keys []string) {
	defer j.kill()
	end := func(good bool, msg string) {
		a.mu.Lock()
		j.Busy, j.Good, j.Msg = false, good, msg
		a.rev++
		a.mu.Unlock()
	}
	switch j.Dest {
	case "mldx+":
		end(a.completeMLDX(j, set))
		return
	case "qrz+":
		end(a.completeQRZ(j, limit))
		return
	case "files":
		end(a.completeFiles(j, set))
		return
	}
	opened := false // il log principale l'abbiamo aperto noi, ora
	// Prima di scrivere si aggiorna lo stato della destinazione.
	switch j.Dest {
	case "qrz":
		if err := a.refreshQRZ(); err != nil {
			end(false, err.Error())
			return
		}
	case "mldx":
		a.read("mldx")
		if e := a.srcErr("mldx"); e != "" {
			end(false, e)
			return
		}
		a.mu.Lock()
		n := len(a.missingList("mldx"))
		a.mu.Unlock()
		if n > 0 && !mldxRunning() {
			if err := a.startMain(ctx, j, set); err != nil {
				end(ctx.Err() != nil, err.Error())
				return
			}
			opened = true
			a.read("mldx") // aprendosi può aver aggiornato il suo log
			if e := a.srcErr("mldx"); e != "" {
				end(false, e)
				return
			}
		}
	}
	a.mu.Lock()
	var list []*QSO
	if j.Dest == "udp" {
		want := map[string]bool{}
		for _, k := range keys {
			want[k] = true
		}
		for _, q := range a.qsos {
			if want[q.key()] {
				list = append(list, q)
			}
		}
	} else {
		list = a.missingList(j.Dest)
	}
	for l, r := 0, len(list)-1; l < r; l, r = l+1, r-1 { // dal più vecchio
		list[l], list[r] = list[r], list[l]
	}
	if limit > 0 && len(list) > limit {
		list = list[len(list)-limit:] // la prova usa il QSO più recente
	}
	type item struct {
		f   Fields
		key string
	}
	items := make([]item, len(list))
	for i, q := range list {
		c := Fields{}
		for k, v := range q.F {
			c[k] = v
		}
		items[i] = item{c, q.key()}
	}
	j.Total, j.Msg = len(items), tr("Invio in corso", "Sending")
	a.mu.Unlock()
	if len(items) == 0 {
		end(true, tr("Niente da inviare: non manca nessun QSO", "Nothing to send: no QSOs are missing"))
		return
	}
	step := func(ok, dup bool, errText string) (stop bool) {
		a.mu.Lock()
		defer a.mu.Unlock()
		j.Done++
		switch {
		case errText != "":
			j.Fail++
			if len(j.Errs) < 50 {
				j.Errs = append(j.Errs, errText)
			}
		case dup:
			j.Dup++
		case ok:
			j.OK++
		}
		return j.stop
	}

	switch j.Dest {
	case "lotw":
		var recs []Fields
		for _, it := range items {
			recs = append(recs, it.f)
		}
		msg, err := sendLoTW(ctx, tq, set.Station, recs, a.dir)
		if err != nil {
			end(false, err.Error())
			return
		}
		a.mu.Lock()
		for _, it := range items {
			a.sent["lotw"][it.key] = true
		}
		j.Done, j.OK = len(items), len(items)
		e := a.saveJSON("inviati.json", a.sent)
		a.mu.Unlock()
		if e != nil {
			msg += tr(" (ma non ho potuto salvare l'elenco degli inviati)", " (but the list of sent QSOs could not be saved)")
		}
		end(true, fmt.Sprintf(tr("%d QSO passati a TQSL: %s", "%d QSOs passed to TQSL: %s"), len(items), msg))

	case "qrz":
		key := a.sec.get("qrzKey")
		var added []Fields
		stopped, inRow, fatal := false, 0, ""
		for _, it := range items {
			id, dup, err := sendQRZ(key, it.f)
			e := ""
			if err != nil {
				e = it.f["call"] + " " + it.f["qso_date"] + ": " + err.Error()
				inRow++
			} else {
				inRow = 0
				c := qrzSendable(it.f)
				if id != "" {
					c["app_qrzlog_logid"] = id
				}
				added = append(added, c)
			}
			if step(err == nil, dup, e) {
				stopped = true
				break
			}
			if inRow >= 5 {
				fatal = tr("Mi sono fermato dopo 5 errori di fila: ", "Stopped after 5 errors in a row: ") + err.Error()
				break
			}
			time.Sleep(qrzPause)
		}
		a.addQRZ(added)
		a.mu.Lock()
		ok, dup, fail := j.OK, j.Dup, j.Fail
		a.mu.Unlock()
		msg := fmt.Sprintf(tr("%d inseriti in QRZ, %d già presenti, %d non accettati", "%d added to QRZ, %d already there, %d not accepted"), ok, dup, fail)
		if fatal != "" {
			end(false, fatal+". "+msg)
		} else if stopped {
			end(true, tr("Fermato. ", "Stopped. ")+msg)
		} else {
			end(fail == 0, msg)
		}

	case "mldx":
		stopped, wait := false, mldxWait
		if opened { // appena aperto può metterci di più a registrare il primo QSO
			wait *= 3
		}
		for i, it := range items {
			err := sendMain(it.f, set.L4Port)
			if err != nil {
				step(false, false, it.f["call"]+": "+err.Error())
				end(false, fmt.Sprintf(tr("%s. Inviati %d di %d.", "%s. Sent %d of %d."), err, i, len(items)))
				a.read("mldx")
				return
			}
			// Dopo il primo si controlla nel log che sia arrivato davvero. UDP non dà conferma:
			// con Log4OM si ricontrolla ogni 20 QSO, così non si perde nulla per strada.
			if (i == 0 || (mainLog == "Log4OM" && (i%20 == 0 || i == len(items)-1))) && !a.waitInMLDX(mainPath(set), it.f, wait) {
				step(false, false, it.f["call"]+tr(": non trovato nel log dopo l'invio", ": not found in the log after sending"))
				p, _, _ := a.writeMissing("mldx")
				why := mainLog + tr(" ha ricevuto il QSO ma non lo ha scritto nel log, quindi mi sono fermato", " received the QSO but did not write it to the log, so sending stopped")
				if mainLog == "Log4OM" {
					why = fmt.Sprintf(tr("Il QSO non è arrivato nel log, quindi mi sono fermato. In Log4OM apri Settings › Program Configuration › Software integration › Connections e aggiungi una connessione UDP INBOUND di tipo ADIF_MESSAGE sulla porta %d", "The QSO did not reach the log, so sending stopped. In Log4OM open Settings › Program Configuration › Software integration › Connections and add a UDP INBOUND connection of type ADIF_MESSAGE on port %d"), set.L4Port)
				}
				a.read("mldx")
				end(false, why+tr(". In alternativa importa tu questo file con File › Import ADIF: ", ". Or import this file yourself with File › Import ADIF: ")+p)
				return
			}
			if step(true, false, "") {
				stopped = true
				break
			}
		}
		time.Sleep(mldxSettle)
		a.read("mldx")
		a.mu.Lock()
		found := 0
		n := j.OK
		for _, it := range items[:j.Done] {
			for _, r := range a.src["mldx"].recs {
				if near(r, it.f) {
					found++
					break
				}
			}
		}
		a.mu.Unlock()
		msg := fmt.Sprintf(tr("%d inviati, %d ritrovati nel log di %s", "%d sent, %d found in the log of %s"), n, found, mainLog)
		if stopped {
			msg = tr("Fermato. ", "Stopped. ") + msg
		}
		end(found == n, msg)

	case "udp":
		c, err := dialUDP(set.OutHost, set.OutPort)
		if err != nil {
			end(false, err.Error())
			return
		}
		defer c.Close()
		if l, ok := c.LocalAddr().(*net.UDPAddr); ok {
			a.ownPort.Store(int32(l.Port))
			defer func() { time.Sleep(200 * time.Millisecond); a.ownPort.Store(0) }()
		}
		stopped := false
		for _, it := range items {
			_, err := c.Write(udpPacket(set.OutFormat, it.f))
			e := ""
			if err != nil {
				e = it.f["call"] + tr(": pacchetto non partito (", ": packet not sent (") + err.Error() + ")"
			}
			if step(err == nil, false, e) {
				stopped = true
				break
			}
			time.Sleep(time.Duration(set.OutMs) * time.Millisecond)
		}
		a.mu.Lock()
		ok, fail := j.OK, j.Fail
		a.mu.Unlock()
		msg := fmt.Sprintf(tr("%d QSO trasmessi a %s:%d. UDP non dà conferma: controlla nel programma che riceve", "%d QSOs sent to %s:%d. UDP gives no confirmation: check in the receiving program"), ok, set.OutHost, set.OutPort)
		if fail > 0 {
			msg = fmt.Sprintf(tr("%d pacchetti non partiti (nessuno ascolta su %s:%d?). ", "%d packets not sent (nobody listening on %s:%d?). "), fail, set.OutHost, set.OutPort) + msg
		}
		if stopped {
			msg = tr("Fermato. ", "Stopped. ") + msg
		}
		end(fail == 0, msg)
	}
}

var (
	qrzPause   = 150 * time.Millisecond
	mldxWait   = 15 * time.Second
	mldxSettle = 2 * time.Second
)

func near(r *Rec, f Fields) bool {
	t, err := time.Parse("20060102150405", f["qso_date"]+f["time_on"])
	return err == nil && r.F["call"] == f["call"] && r.F["band"] == f["band"] && absI(r.T-t.Unix()) <= 120
}

func (a *app) waitInMLDX(path string, f Fields, max time.Duration) bool {
	for end := time.Now().Add(max); ; {
		if fs, _, err := readMain(path); err == nil {
			for _, x := range fs {
				if r, ok := newRec(x, "mldx"); ok && near(r, f) {
					return true
				}
			}
		}
		if time.Now().After(end) {
			return false
		}
		time.Sleep(time.Second)
	}
}

func (a *app) srcErr(s string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.src[s].Err
}

// writeMissing scrive un ADI con i soli QSO che mancano in una destinazione.
func (a *app) writeMissing(dest string) (string, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	l := a.missingList(dest)
	if len(l) == 0 {
		return "", 0, errors.New(tr("non manca nessun QSO", "no QSOs are missing"))
	}
	var recs []Fields
	for i := len(l) - 1; i >= 0; i-- {
		recs = append(recs, mldxSendable(l[i].F))
	}
	dir := expand(a.set.OutDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, err
	}
	p := filepath.Join(dir, tr("Mancano_in_", "Missing_in_")+srcName[dest]+"_"+time.Now().Format("2006-01-02_150405")+".adi")
	return p, len(recs), os.WriteFile(p, []byte(adifFile(recs)), 0o644)
}

// refreshQRZ scarica i soli QSO aggiunti dopo l'ultima lettura.
func (a *app) refreshQRZ() error {
	a.mu.Lock()
	last := 0
	for _, r := range a.src["qrz"].recs {
		if n, e := strconv.Atoi(r.F["app_qrzlog_logid"]); e == nil && n > last {
			last = n
		}
	}
	a.mu.Unlock()
	f, err := fetchQRZ(a.sec.get("qrzKey"), last, nil, nil)
	if err != nil {
		return err
	}
	a.addQRZ(f)
	return nil
}

func (a *app) addQRZ(fs []Fields) {
	a.mu.Lock()
	defer a.mu.Unlock()
	st := a.src["qrz"]
	seen := map[string]bool{}
	var all []Fields
	for _, r := range st.recs {
		seen[r.F["app_qrzlog_logid"]] = true
	}
	for _, f := range fs {
		if id := f["app_qrzlog_logid"]; id != "" && seen[id] {
			continue
		}
		if r, ok := newRec(f, "qrz"); ok {
			st.recs = append(st.recs, r)
		}
	}
	for _, r := range st.recs {
		all = append(all, r.F)
	}
	st.Count = len(st.recs)
	st.At = time.Now().Unix()
	if err := writeAtomic(a.cachePath("qrz"), []byte(adifFile(all))); err != nil {
		st.Err = tr("dati QRZ non salvati su disco", "QRZ data not saved to disk")
	}
	a.rebuildLocked()
}

// ---------- HTTP (solo su questo computer, con chiave casuale a ogni avvio) ----------

func (a *app) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		b, _ := webFS.ReadFile("web/index.html")
		b = bytes.Replace(b, []byte(`<html lang="it"`), []byte(`<html lang="`+langCode()+`"`), 1)
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'self'; img-src data:")
		w.Write(b)
	})
	mux.HandleFunc("GET /api/state", a.hState)
	mux.HandleFunc("GET /api/qsos", a.hQSOs)
	post := func(p string, h func(*http.Request) (any, error)) {
		mux.HandleFunc("POST "+p, func(w http.ResponseWriter, r *http.Request) {
			r.Body = http.MaxBytesReader(w, r.Body, 200<<20)
			v, err := h(r)
			if err != nil {
				reply(w, map[string]string{"error": err.Error()})
				return
			}
			if v == nil {
				v = map[string]bool{"ok": true}
			}
			reply(w, v)
		})
	}
	post("/api/read", func(r *http.Request) (any, error) {
		var q struct{ Src []string }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		for _, s := range q.Src {
			go a.read(s)
		}
		return nil, nil
	})
	post("/api/settings", a.hSettings)
	post("/api/import", func(r *http.Request) (any, error) {
		b, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, errors.New(tr("file troppo grande", "file too large"))
		}
		n, err := a.importData(r.URL.Query().Get("name"), b)
		if err != nil {
			return nil, err
		}
		a.read("file")
		return map[string]int{"n": n}, nil
	})
	post("/api/importpath", func(r *http.Request) (any, error) {
		var q struct{ Paths []string }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		tot := 0
		for _, p := range q.Paths {
			b, err := os.ReadFile(p)
			if err != nil {
				return nil, fmt.Errorf(tr("non riesco a leggere %s", "cannot read %s"), filepath.Base(p))
			}
			n, err := a.importData(filepath.Base(p), b)
			if err != nil {
				return nil, fmt.Errorf("%s: %v", filepath.Base(p), err)
			}
			tot += n
		}
		a.read("file")
		return map[string]int{"n": tot}, nil
	})
	post("/api/unimport", func(r *http.Request) (any, error) {
		var q struct{ Name string }
		json.NewDecoder(r.Body).Decode(&q)
		if q.Name == "" || q.Name != filepath.Base(q.Name) {
			return nil, errors.New(tr("nome non valido", "invalid name"))
		}
		err := os.Remove(filepath.Join(a.dir, "import", q.Name))
		a.read("file")
		return nil, err
	})
	type pathN struct {
		Path string `json:"path"`
		N    int    `json:"n"`
	}
	post("/api/export", func(r *http.Request) (any, error) {
		p, n, err := a.writeFinal(true)
		return pathN{p, n}, err
	})
	post("/api/dups", func(r *http.Request) (any, error) {
		p, n, err := a.exportDups()
		return pathN{p, n}, err
	})
	post("/api/missing", func(r *http.Request) (any, error) {
		d := r.URL.Query().Get("dest")
		if d != "mldx" && d != "qrz" && d != "lotw" {
			return nil, errors.New(tr("destinazione sconosciuta", "unknown destination"))
		}
		p, n, err := a.writeMissing(d)
		return pathN{p, n}, err
	})
	post("/api/send", func(r *http.Request) (any, error) {
		var q struct {
			Dest  string
			Limit int
			Keys  []string
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		return nil, a.send(q.Dest, q.Limit, q.Keys)
	})
	post("/api/bye", func(r *http.Request) (any, error) { return nil, nil })
	post("/api/stop", func(r *http.Request) (any, error) {
		a.mu.Lock()
		defer a.mu.Unlock()
		if a.job != nil && a.job.Busy {
			a.job.stop = true
			a.job.kill()
		}
		return nil, nil
	})
	post("/api/update", func(r *http.Request) (any, error) {
		var q struct{ Do string }
		json.NewDecoder(r.Body).Decode(&q)
		switch q.Do {
		case "check":
			return nil, a.checkUpdate()
		case "install":
			return nil, a.startUpdate()
		case "page":
			return nil, openURL(releasesPage)
		}
		return nil, errors.New(tr("richiesta non valida", "invalid request"))
	})
	// Pagina "Buy me a Coffee" di IU6CWS (offerta volontaria), nel browser predefinito.
	post("/api/coffee", func(r *http.Request) (any, error) {
		return nil, openURL(kofiURL)
	})
	post("/api/reveal", func(r *http.Request) (any, error) {
		a.mu.Lock()
		dir := expand(a.set.OutDir)
		p := a.lastADI
		a.mu.Unlock()
		if p != "" {
			if _, err := os.Stat(p); err == nil {
				return nil, reveal(p)
			}
		}
		os.MkdirAll(dir, 0o755)
		return nil, openURL(dir)
	})
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := r.Header.Get("X-Token")
		if r.URL.Path == "/" {
			tok = r.URL.Query().Get("t")
		}
		if r.Host != a.host || subtle.ConstantTimeCompare([]byte(tok), []byte(a.token)) != 1 {
			http.Error(w, "accesso negato", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("X-Log-Unico", appVersion)
		a.bye.Store(r.URL.Path == "/api/bye")
		a.hits.Add(1)
		mux.ServeHTTP(w, r)
	})
}

// importData conserva una copia del file aggiunto nella cartella dati.
func (a *app) importData(name string, b []byte) (int, error) {
	n := len(parseADIF(string(b)))
	if n == 0 {
		return 0, errors.New(tr("in questo file non ci sono QSO in formato ADIF", "there are no QSOs in ADIF format in this file"))
	}
	name = strings.TrimLeft(strings.Map(func(c rune) rune {
		if c < 32 || strings.ContainsRune(`/\:`, c) {
			return '_'
		}
		return c
	}, name), ".")
	if name == "" {
		name = "import.adi"
	}
	return n, writeAtomic(filepath.Join(a.dir, "import", name), b)
}

func reply(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(v)
}

func (a *app) hSettings(r *http.Request) (any, error) {
	var q struct {
		Settings Settings
		Secrets  map[string]string
	}
	if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
		return nil, errors.New(tr("impostazioni non valide", "invalid settings"))
	}
	s := q.Settings
	if s.WebHours < 0 || s.WebHours > 720 {
		return nil, errors.New(tr("le ore tra le letture dei siti vanno da 0 a 720", "the hours between site readings must be from 0 to 720"))
	}
	if s.Tolerance < 1 || s.Tolerance > 30 {
		return nil, errors.New(tr("la tolleranza va da 1 a 30 minuti", "the tolerance must be from 1 to 30 minutes"))
	}
	if s.UDPPort < 1 || s.UDPPort > 65535 || s.OutPort < 1 || s.OutPort > 65535 {
		return nil, errors.New(tr("le porte UDP vanno da 1 a 65535", "UDP ports must be from 1 to 65535"))
	}
	if s.L4Port < 1 || s.L4Port > 65535 {
		return nil, errors.New(tr("la porta UDP di Log4OM va da 1 a 65535", "the Log4OM UDP port must be from 1 to 65535"))
	}
	if s.UDPMulti && groupIP(s.UDPAddr) == nil {
		return nil, errors.New(tr("il gruppo multicast va da 224.0.0.0 a 239.255.255.255, di solito 224.0.0.1", "the multicast group must be from 224.0.0.0 to 239.255.255.255, usually 224.0.0.1"))
	}
	if s.OutMs < 0 || s.OutMs > 10000 {
		return nil, errors.New(tr("la pausa tra i pacchetti va da 0 a 10000 ms", "the pause between packets must be from 0 to 10000 ms"))
	}
	sec := map[string]string{}
	for _, k := range []string{"qrzKey", "lotwPass", "eqslPass"} {
		if v, ok := q.Secrets[k]; ok {
			sec[k] = strings.TrimSpace(v)
		}
	}
	if len(sec) > 0 {
		if err := a.sec.set(sec); err != nil {
			return nil, err
		}
	}
	a.mu.Lock()
	a.set = s
	was := langCode()
	if setLang(s.Lang); was != langCode() && a.job != nil && !a.job.Busy {
		a.job = nil // il messaggio era nell'altra lingua
	}
	err := a.saveJSON("settings.json", s)
	a.rebuildLocked()
	a.mu.Unlock()
	a.startUDP()
	for _, x := range []string{"mldx", "wsjtx", "file"} {
		go a.read(x)
	}
	return nil, err
}

func (a *app) hState(w http.ResponseWriter, r *http.Request) {
	hasSec := map[string]bool{}
	for _, k := range []string{"qrzKey", "lotwPass", "eqslPass"} {
		hasSec[k] = a.sec.get(k) != ""
	}
	imp, _ := filepath.Glob(filepath.Join(a.dir, "import", "*"))
	for i := range imp {
		imp[i] = filepath.Base(imp[i])
	}
	if imp == nil {
		imp = []string{}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	miss := map[string]int{}
	for _, d := range []string{"mldx", "qrz", "lotw"} {
		miss[d] = len(a.missingList(d))
	}
	raw, dup, weakDup, eq := 0, 0, 0, 0
	for _, s := range a.src {
		raw += s.Count
	}
	for _, q := range a.qsos {
		if n := q.Src["mldx"]; n > 1 {
			dup++
			weakDup += n - 1
		}
		if len(q.Src) == 1 && q.Src["eqsl"] > 0 {
			eq++
		}
	}
	if time.Since(a.openAt) > 3*time.Second {
		a.open, a.openAt = mldxRunning(), time.Now()
		if p := mainExe(); a.open && p != "" && p != a.exe {
			a.exe = p
			a.saveJSON("programma.json", p)
		}
	}
	st := tqslStations()
	if st == nil {
		st = []string{}
	}
	reply(w, map[string]any{"settings": a.set, "secrets": hasSec, "src": a.src, "job": a.job, "rev": a.rev, "missing": miss, "fix": a.fix, "final": a.final, "mldxOpen": a.open, "main": mainLog, "mainPath": a.mainAt, "logFiles": a.logFiles(),
		"total": len(a.qsos), "raw": raw, "dups": dup, "dupCopies": weakDup, "eqslOnly": eq, "udpOn": a.udp != nil, "udpErr": a.udpErr,
		"stations": st, "tqsl": findTQSL(a.set.TQSL), "imports": imp, "wsjtxFound": logCandidates(), "version": appVersion, "lang": langCode(), "os": osName, "upd": a.upd})
}

// hQSOs manda le righe della tabella in forma compatta.
func (a *app) hQSOs(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	rows := make([][]any, 0, len(a.qsos))
	for _, q := range a.qsos {
		src := 0
		for i, s := range srcOrder {
			if q.Src[s] > 0 {
				src |= 1 << i
			}
		}
		fl := 0
		for i, b := range []bool{a.missing(q, "mldx"), a.missing(q, "qrz"), a.missing(q, "lotw"), q.Src["mldx"] > 1, !q.ownLog(), q.Check,
			q.F["lotw_qsl_rcvd"] == "Y" || q.F["eqsl_qsl_rcvd"] == "Y" || q.F["qsl_rcvd"] == "Y" || q.F["app_qrzlog_status"] == "C"} {
			if b {
				fl |= 1 << i
			}
		}
		rows = append(rows, []any{q.F["call"], q.F["qso_date"], q.F["time_on"], q.F["band"], shownMode(q.F), q.F["freq"],
			q.F["rst_sent"], q.F["rst_rcvd"], q.F["gridsquare"], q.F["name"], q.F["country"], src, fl, q.key()})
	}
	rev := a.rev
	a.mu.Unlock()
	reply(w, map[string]any{"rev": rev, "rows": rows})
}
