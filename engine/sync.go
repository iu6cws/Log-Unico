package main

import (
	"database/sql"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// ---------- il log finale: un solo file, sempre aggiornato ----------

const finalName = "LogUnico.adi"

type finalState struct {
	Path  string `json:"path"`
	Count int    `json:"count"`
	At    int64  `json:"at"`
	Msg   string `json:"msg"` // perché non è stato aggiornato
	rev   int
}

func (a *app) finalRecs() []Fields {
	var recs []Fields
	for i := len(a.qsos) - 1; i >= 0; i-- { // dal più vecchio
		q := a.qsos[i]
		if len(q.Src) == 1 && q.Src["eqsl"] > 0 && !a.set.IncludeEQSL {
			continue
		}
		recs = append(recs, q.F)
	}
	return recs
}

func body(s string) string {
	if i := strings.Index(s, "<EOH>"); i >= 0 {
		return s[i:]
	}
	return s
}

// writeFinal aggiorna il log finale. In automatico (force=false) non lo riduce mai: se una
// sorgente non si legge, i QSO già salvati restano al loro posto.
func (a *app) writeFinal(force bool) (string, int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	recs := a.finalRecs()
	if len(recs) == 0 {
		return "", 0, errors.New(tr("non c'è ancora nessun QSO: leggi prima almeno una sorgente", "there are no QSOs yet: read at least one source first"))
	}
	dir := expand(a.set.OutDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", 0, fmt.Errorf(tr("non posso creare la cartella %s", "cannot create the folder %s"), a.set.OutDir)
	}
	p := filepath.Join(dir, finalName)
	text := adifFile(recs)
	old, err := os.ReadFile(p)
	if err != nil && !os.IsNotExist(err) {
		return "", 0, fmt.Errorf(tr("non riesco a leggere il log finale in %s", "cannot read the final log in %s"), a.set.OutDir)
	}
	a.final.Path, a.final.rev = p, a.rev
	if !force {
		for _, s := range srcOrder {
			if a.src[s].Err != "" && a.src[s].At == 0 && a.src[s].Count == 0 && err == nil {
				a.final.Msg = tr("Log finale non aggiornato: ", "Final log not updated: ") + srcLabel(s) + tr(" non si legge", " cannot be read")
				return p, a.final.Count, nil
			}
		}
	}
	if err == nil {
		had := len(parseADIF(string(old)))
		if body(string(old)) == body(text) {
			st, _ := os.Stat(p)
			a.final.Count, a.final.Msg, a.lastADI = had, "", p
			if a.final.At == 0 && st != nil {
				a.final.At = st.ModTime().Unix()
			}
			return p, had, nil
		}
		if !force && had > len(recs) {
			a.final.Count = had
			a.final.Msg = fmt.Sprintf(tr("Il log finale salvato ha %d QSO in più di quelli letti ora, quindi non l'ho ridotto. Controlla le sorgenti, poi premi Aggiorna log finale", "The saved final log has %d more QSOs than those read now, so it was not reduced. Check the sources, then press Update final log"), had-len(recs))
			return p, had, nil
		}
		if err := dailyBackup(dir, old, force && had > len(recs)); err != nil {
			return "", 0, errors.New(tr("non riesco a salvare la copia di sicurezza del log finale", "cannot save the backup copy of the final log"))
		}
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil {
		return "", 0, fmt.Errorf(tr("non posso scrivere in %s", "cannot write to %s"), a.set.OutDir)
	}
	if err := os.Rename(tmp, p); err != nil {
		return "", 0, fmt.Errorf(tr("non posso scrivere in %s", "cannot write to %s"), a.set.OutDir)
	}
	a.final.Count, a.final.At, a.final.Msg, a.lastADI = len(recs), time.Now().Unix(), "", p
	return p, len(recs), nil
}

// dailyBackup conserva la prima versione di ogni giorno, per gli ultimi 14 giorni usati.
func dailyBackup(dir string, old []byte, always bool) error {
	b := filepath.Join(dir, "Backup")
	if err := os.MkdirAll(b, 0o755); err != nil {
		return err
	}
	p := filepath.Join(b, "LogUnico_"+time.Now().Format("2006-01-02")+".adi")
	if always {
		return os.WriteFile(filepath.Join(b, tr("Prima_di_ridurre_", "Before_reducing_")+time.Now().Format("2006-01-02_150405")+".adi"), old, 0o644)
	}
	if _, err := os.Stat(p); err == nil {
		return nil
	}
	if err := os.WriteFile(p, old, 0o644); err != nil {
		return err
	}
	m, _ := filepath.Glob(filepath.Join(b, "LogUnico_*.adi"))
	sort.Strings(m)
	for len(m) > 14 {
		os.Remove(m[0])
		m = m[1:]
	}
	return nil
}

func stamp(paths ...string) string {
	var s string
	for _, p := range paths {
		for _, x := range []string{p, p + "-wal"} {
			if st, err := os.Stat(expand(x)); err == nil {
				s += fmt.Sprint(st.ModTime().UnixNano(), st.Size(), ";")
			}
		}
	}
	return s
}

// logFiles: i file di log indicati per percorso (non le copie trascinate nella finestra).
func (a *app) logFiles() []string {
	paths := []string{}
	if a.set.WSJTXPath != "" {
		paths = append(paths, a.set.WSJTXPath)
	} else {
		paths = append(paths, logCandidates()...)
	}
	paths = append(paths, a.set.Files...)
	own := filepath.Join(expand(a.set.OutDir), finalName)
	out := []string{}
	for _, p := range paths {
		if expand(p) != own {
			out = append(out, p)
		}
	}
	return out
}

func (a *app) localStamps() map[string]string {
	a.mu.Lock()
	defer a.mu.Unlock()
	w := []string{a.set.WSJTXPath}
	if a.set.WSJTXPath == "" {
		w = logCandidates()
	}
	return map[string]string{"mldx": stamp(mainPath(a.set)), "wsjtx": stamp(w...), "file": stamp(a.set.Files...)}
}

// syncLoop tiene allineato il log finale: rilegge i log locali appena cambiano e i siti ogni tot ore.
func (a *app) syncLoop() {
	last := a.localStamps()
	tried := map[string]time.Time{}
	for ; ; time.Sleep(5 * time.Second) {
		a.syncOnce(last, tried)
	}
}

func (a *app) syncOnce(last map[string]string, tried map[string]time.Time) {
	a.mu.Lock()
	on, hours := a.set.AutoSync, a.set.WebHours
	busy := a.job != nil && a.job.Busy
	a.mu.Unlock()
	if !on || busy {
		return
	}
	for s, x := range a.localStamps() {
		if last[s] != x {
			last[s] = x
			a.read(s)
		}
	}
	if hours > 0 {
		for s, k := range map[string]string{"qrz": "qrzKey", "lotw": "lotwPass", "eqsl": "eqslPass"} {
			every := time.Duration(hours) * time.Hour
			a.mu.Lock()
			due := time.Since(time.Unix(a.src[s].At, 0)) > every
			a.mu.Unlock()
			if due && time.Since(tried[s]) > min(every, time.Hour) && a.sec.get(k) != "" {
				tried[s] = time.Now()
				a.read(s)
			}
		}
	}
	a.mu.Lock()
	changed := a.rev != a.final.rev && len(a.qsos) > 0
	a.mu.Unlock()
	if changed {
		if _, _, err := a.writeFinal(false); err != nil {
			a.mu.Lock()
			a.final.Msg = err.Error()
			a.mu.Unlock()
		}
	}
}

// ---------- completare i dati mancanti negli altri log ----------

// Colonne di MacLoggerDX che si possono riempire, solo se vuote.
var mldxCols = map[string]string{"gridsquare": "grid", "qth": "city", "email": "email", "web": "url", "rst_sent": "rst_sent", "rst_rcvd": "rst_received",
	"cqz": "cq_zone", "ituz": "itu", "iota": "iota", "sota_ref": "sota", "pota_ref": "pota", "wwff_ref": "wwff", "qsl_via": "qsl_via", "country": "dxcc_country",
	"my_gridsquare": "my_grid", "station_callsign": "my_call"}

var qrzFill = []string{"rst_sent", "rst_rcvd", "gridsquare", "name", "qth", "iota", "sota_ref", "pota_ref", "wwff_ref", "tx_pwr", "freq", "my_gridsquare"}

// gaps dice quali dati del log finale mancano nel record della destinazione.
func (a *app) gaps(q *QSO, dest string) Fields {
	r := q.First[dest]
	if r == nil || r.Weak || q.Weak {
		return nil
	}
	var o Fields
	add := func(k, v string) {
		if o == nil {
			o = Fields{}
		}
		o[k] = v
	}
	switch dest {
	case "mldx":
		if r.L4 {
			for k, col := range l4Cols {
				if a.cols[col] && r.F[k] == "" && q.F[k] != "" {
					add(k, q.F[k])
				}
			}
			if !r.NoC && r.F["lotw_qsl_rcvd"] != "Y" && q.ConfL != "" {
				add("+LOTW", q.ConfL)
			}
			if !r.NoC && r.F["eqsl_qsl_rcvd"] != "Y" && q.ConfE {
				add("+EQSL", q.F["eqsl_qslrdate"])
			}
			break
		}
		for k := range mldxCols {
			if r.F[k] == "" && q.F[k] != "" {
				add(k, q.F[k])
			}
		}
		if r.F["name"] == "" && q.F["name"] != "" {
			add("name", q.F["name"])
		}
		if r.F["lotw_qsl_rcvd"] != "Y" && q.ConfL != "" {
			add("+LoTW", "LoTW:"+q.ConfL)
		}
		if r.F["eqsl_qsl_rcvd"] != "Y" && q.ConfE {
			add("+eQSL", "eQSL.cc DownloadInBox:Y")
		}
	case "qrz":
		// I QSO già confermati su QRZ non si toccano: riscriverli può far perdere la conferma.
		if r.F["app_qrzlog_status"] == "C" || r.F["app_qrzlog_logid"] == "" {
			return nil
		}
		for _, k := range qrzFill {
			if r.F[k] == "" && q.F[k] != "" {
				add(k, q.F[k])
			}
		}
	}
	return o
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if _, err = io.Copy(out, in); err == nil {
		err = out.Sync()
	}
	if e := out.Close(); err == nil {
		err = e
	}
	return err
}

// completeMLDX riempie le caselle vuote nel log di MacLoggerDX, a programma chiuso e dopo una copia.
func (a *app) completeMLDX(j *job, set Settings) (bool, string) {
	a.read("mldx")
	if e := a.srcErr("mldx"); e != "" {
		return false, e
	}
	path := expand(mainPath(set))
	for _, x := range []string{"-wal", "-journal"} {
		if st, err := os.Stat(path + x); err == nil && st.Size() > 0 {
			return false, mainLog + tr(" non ha chiuso bene il suo log: aprilo, chiudilo e riprova", " did not close its log properly: open it, close it and try again")
		}
	}
	type item struct {
		pk   int64
		call string
		f    Fields
	}
	var items []item
	a.mu.Lock()
	for _, q := range a.qsos {
		if g := a.gaps(q, "mldx"); len(g) > 0 && q.First["mldx"].PK > 0 {
			items = append(items, item{q.First["mldx"].PK, q.F["call"], g})
		}
	}
	j.Total, j.Msg = len(items), tr("Completo i dati", "Completing the data")
	a.mu.Unlock()
	if len(items) == 0 {
		return true, tr("Niente da completare", "Nothing to complete")
	}
	bak := filepath.Join(expand(set.OutDir), "Backup", mainLog+"_"+time.Now().Format("2006-01-02_150405")+filepath.Ext(path))
	if err := copyFile(path, bak); err != nil {
		return false, tr("Non ho toccato nulla: copia di sicurezza non riuscita", "Nothing was changed: the backup copy failed")
	}
	n, err := fillMain(path, func(tx *sql.Tx, table, kind string, has map[string]bool) error {
		id, callCol := "pk", "call"
		if kind == kindL4 {
			id, callCol = "qsoid", "callsign"
		}
		where := ` WHERE "` + id + `"=? AND upper(trim("` + callCol + `"))=?`
		for _, it := range items {
			a.mu.Lock()
			stop := j.stop
			a.mu.Unlock()
			if stop {
				return errStopped
			}
			set := func(col, val string) error {
				if !has[col] {
					return nil
				}
				_, err := tx.Exec(`UPDATE "`+table+`" SET "`+col+`"=?`+where+` AND ("`+col+`" IS NULL OR trim("`+col+`")='')`, val, key(kind, it.pk), it.call)
				return err
			}
			for k, v := range it.f {
				var err error
				switch {
				case kind == kindL4 && strings.HasPrefix(k, "+"):
					var old sql.NullString
					if err = tx.QueryRow(`SELECT qsoconfirmations FROM "`+table+`"`+where, key(kind, it.pk), it.call).Scan(&old); err == nil {
						if s, ok := l4Confirm(old.String, k[1:], v); ok {
							_, err = tx.Exec(`UPDATE "`+table+`" SET qsoconfirmations=?`+where, s, key(kind, it.pk), it.call)
						}
					}
				case kind == kindL4:
					err = set(l4Cols[k], v)
				case k == "name":
					w := strings.SplitN(v, " ", 2)
					if err = set("first_name", w[0]); err == nil && len(w) > 1 {
						err = set("last_name", w[1])
					}
				case strings.HasPrefix(k, "+"):
					_, err = tx.Exec(`UPDATE "`+table+`" SET qsl_received = CASE WHEN qsl_received IS NULL OR trim(qsl_received)='' THEN ? ELSE qsl_received || ', ' || ? END`+where, v, v, it.pk, it.call)
				default:
					err = set(mldxCols[k], v)
				}
				if err != nil {
					return err
				}
			}
			a.mu.Lock()
			j.Done++
			j.OK++
			a.mu.Unlock()
		}
		return nil
	})
	if err != nil {
		a.mu.Lock()
		j.OK = 0
		a.mu.Unlock()
		if errors.Is(err, errStopped) {
			return true, tr("Fermato: il log di ", "Stopped: the log of ") + mainLog + tr(" è rimasto com'era", " was left as it was")
		}
		return false, tr("Il log di ", "The log of ") + mainLog + tr(" è rimasto com'era: ", " was left as it was: ") + err.Error()
	}
	a.read("mldx")
	return true, fmt.Sprintf(tr("Completati %d QSO su %d nel log. Copia di prima: %s", "Completed %d of %d QSOs in the log. Backup copy: %s"), len(items), n, bak)
}

// key: Log4OM usa un identificativo di testo.
func key(kind string, pk int64) any {
	if kind == kindL4 {
		return strconv.FormatInt(pk, 10)
	}
	return pk
}

// fillMain esegue le modifiche in un'unica transazione: o tutte o nessuna.
func fillMain(path string, work func(tx *sql.Tx, table, kind string, has map[string]bool) error) (int, error) {
	db, err := sql.Open("sqlite", dbURI(path, "mode=rw&_txlock=exclusive&_pragma=busy_timeout(3000)"))
	if err != nil {
		return 0, err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	tx, err := db.Begin()
	if err != nil {
		return 0, errors.New(tr("il log è in uso da un altro programma", "the log is in use by another program"))
	}
	defer tx.Rollback()
	table, kind, err := mainTable(tx)
	if err != nil {
		return 0, err
	}
	count := func() (n int, err error) {
		err = tx.QueryRow(`SELECT count(*) FROM "` + table + `"`).Scan(&n)
		return
	}
	before, err := count()
	if err != nil {
		return 0, err
	}
	rows, err := tx.Query("SELECT name FROM pragma_table_info(?)", table)
	if err != nil {
		return 0, err
	}
	has := map[string]bool{}
	for rows.Next() {
		var c string
		rows.Scan(&c)
		if kind == kindL4 {
			c = strings.ToLower(c)
		}
		has[c] = true
	}
	rows.Close()
	if err := work(tx, table, kind, has); err != nil {
		return 0, err
	}
	var ok string
	if err := tx.QueryRow("PRAGMA integrity_check").Scan(&ok); err != nil || ok != "ok" {
		return 0, errors.New(tr("controllo del database non riuscito", "the database check failed"))
	}
	if after, err := count(); err != nil || after != before {
		return 0, errors.New(tr("numero di QSO cambiato", "the number of QSOs changed"))
	}
	return before, tx.Commit()
}

// completeQRZ riscrive su QRZ i QSO non confermati a cui mancano dati, partendo dal loro stesso record.
func (a *app) completeQRZ(j *job, limit int) (bool, string) {
	// Si riparte da una lettura completa: una conferma appena arrivata non va sovrascritta.
	a.read("qrz")
	if e := a.srcErr("qrz"); e != "" {
		return false, e
	}
	key := a.sec.get("qrzKey")
	type item struct {
		r *Rec
		g Fields
	}
	var items []item
	a.mu.Lock()
	for _, q := range a.qsos {
		if g := a.gaps(q, "qrz"); len(g) > 0 {
			items = append(items, item{q.First["qrz"], g})
		}
	}
	if limit > 0 && len(items) > limit {
		items = items[:limit]
	}
	j.Total, j.Msg = len(items), tr("Completo i dati", "Completing the data")
	a.mu.Unlock()
	if len(items) == 0 {
		return true, tr("Niente da completare", "Nothing to complete")
	}
	inRow, fatal, stopped := 0, "", false
	for _, it := range items {
		a.mu.Lock()
		f := qrzSendable(it.r.F)
		a.mu.Unlock()
		for k, v := range it.g {
			f[k] = v
		}
		r, err := qrzPost(url.Values{"KEY": {key}, "ACTION": {"INSERT"}, "OPTION": {"REPLACE"}, "ADIF": {adifRecord(f)}})
		if err == nil && r["RESULT"] != "OK" && r["RESULT"] != "REPLACE" {
			err = qrzError(r)
		}
		a.mu.Lock()
		j.Done++
		if err != nil {
			inRow++
			j.Fail++
			if len(j.Errs) < 50 {
				j.Errs = append(j.Errs, f["call"]+" "+f["qso_date"]+": "+err.Error())
			}
			if inRow >= 5 {
				fatal = tr("Mi sono fermato dopo 5 errori di fila: ", "Stopped after 5 errors in a row: ") + err.Error() + ". "
			}
		} else {
			inRow = 0
			j.OK++
		}
		stopped = j.stop
		a.mu.Unlock()
		if stopped || fatal != "" {
			break
		}
		time.Sleep(qrzPause)
	}
	a.read("qrz")
	a.mu.Lock()
	defer a.mu.Unlock()
	msg := fmt.Sprintf(tr("%d QSO completati su QRZ, %d non accettati", "%d QSOs completed on QRZ, %d not accepted"), j.OK, j.Fail)
	if stopped {
		msg = tr("Fermato. ", "Stopped. ") + msg
	}
	return j.Fail == 0, fatal + msg
}

// completeFiles aggiunge ai file di log i campi e i QSO che mancano. I record esistenti non vengono riscritti.
func (a *app) completeFiles(j *job, set Settings) (bool, string) {
	a.read("wsjtx")
	a.read("file")
	a.mu.Lock()
	paths := a.logFiles()
	qsos := a.qsos
	j.Total, j.Msg = len(paths), tr("Completo i file", "Completing the files")
	a.mu.Unlock()
	var out []string
	good := true
	for _, p := range paths {
		nq, nf, err := completeFile(expand(p), filepath.Join(expand(set.OutDir), "Backup"), qsos, set.Tolerance)
		name := filepath.Base(p)
		a.mu.Lock()
		j.Done++
		if err != nil {
			good = false
			j.Fail++
			out = append(out, name+": "+err.Error())
		} else {
			j.OK++
			out = append(out, fmt.Sprintf(tr("%s: %d QSO aggiunti, %d completati", "%s: %d QSOs added, %d completed"), name, nq, nf))
		}
		stop := j.stop
		a.mu.Unlock()
		if stop {
			break
		}
	}
	a.read("wsjtx")
	a.read("file")
	return good, strings.Join(out, ". ")
}

var fileFill = []string{"gridsquare", "name", "qth", "country", "dxcc", "cqz", "ituz", "iota", "rst_sent", "rst_rcvd", "freq", "band", "station_callsign", "my_gridsquare",
	"lotw_qsl_rcvd", "lotw_qslrdate", "eqsl_qsl_rcvd", "eqsl_qslrdate"}

const fileQuiet = 10 * time.Second

func completeFile(path, bakDir string, qsos []*QSO, tolMin int) (added, filled int, err error) {
	st, err := os.Stat(path)
	if err != nil {
		return 0, 0, errors.New(tr("file non trovato", "file not found"))
	}
	if time.Since(st.ModTime()) < fileQuiet {
		return 0, 0, errors.New(tr("un programma lo sta scrivendo, riprova tra poco", "a program is writing it, try again shortly"))
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return 0, 0, errors.New(tr("non riesco a leggerlo", "cannot read it"))
	}
	if reportKind(b) != "" {
		return 0, 0, errors.New(tr("è un rapporto di eQSL o LoTW, non un log: non l'ho modificato", "it is an eQSL or LoTW report, not a log: it was not changed"))
	}
	text := string(b)
	recs, pos := parseADIFPos(text)
	idx := map[string][]*QSO{}
	for _, q := range qsos {
		k := q.F["call"] + "|" + q.F["band"]
		idx[k] = append(idx[k], q)
	}
	have := map[*QSO]bool{}
	var sb strings.Builder
	at := 0
	for i, raw := range recs {
		c := Fields{}
		for k, v := range raw {
			c[k] = v
		}
		r, ok := newRec(c, "file")
		if !ok {
			continue
		}
		lim := int64(tolMin) * 60
		if r.Weak && lim < weakTolerance {
			lim = weakTolerance
		}
		var best *QSO
		for _, q := range idx[r.F["call"]+"|"+r.F["band"]] {
			if d := absI(q.T - r.T); d <= lim && sameMode(q.F, r.F) && (best == nil || d < absI(best.T-r.T)) {
				best = q
			}
		}
		if best == nil {
			continue
		}
		have[best] = true
		if r.Weak || best.Weak {
			continue
		}
		extra := ""
		for _, k := range fileFill {
			if raw[k] == "" && best.F[k] != "" {
				extra += fmt.Sprintf("<%s:%d>%s ", k, len(best.F[k]), best.F[k])
			}
		}
		if extra != "" {
			sb.WriteString(text[at:pos[i]] + " " + extra)
			at = pos[i]
			filled++
		}
	}
	sb.WriteString(text[at:])
	for i := len(qsos) - 1; i >= 0; i-- {
		q := qsos[i]
		if have[q] || !q.ownLog() || q.F["band"] == "" || q.F["mode"] == "" {
			continue
		}
		if added == 0 {
			if len(recs) > 0 && pos[len(pos)-1] == len(text) {
				sb.WriteString(" <EOR>") // l'ultimo record era senza chiusura
			} else if len(recs) == 0 && !strings.Contains(strings.ToLower(text), "<eoh>") {
				sb.WriteString("<EOH>")
			}
			if !strings.HasSuffix(sb.String(), "\n") {
				sb.WriteString("\n")
			}
		}
		sb.WriteString(adifRecord(mldxSendable(q.F)) + "\n")
		added++
	}
	if added+filled == 0 {
		return 0, 0, nil
	}
	name := strings.TrimSuffix(filepath.Base(path), filepath.Ext(path)) + "_" + time.Now().Format("2006-01-02_150405.000") + filepath.Ext(path)
	if err := copyFile(path, filepath.Join(bakDir, name)); err != nil {
		return 0, 0, errors.New(tr("copia di sicurezza non riuscita, non l'ho modificato", "the backup copy failed, it was not changed"))
	}
	tmp := path + ".logunico"
	if err := os.WriteFile(tmp, []byte(sb.String()), st.Mode().Perm()); err != nil {
		return 0, 0, errors.New(tr("non posso scrivere nella sua cartella", "cannot write to its folder"))
	}
	if now, err := os.Stat(path); err != nil || now.ModTime() != st.ModTime() || now.Size() != st.Size() {
		os.Remove(tmp)
		return 0, 0, errors.New(tr("è cambiato mentre lavoravo, riprova", "it changed during the work, try again"))
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return 0, 0, errors.New(tr("non posso sostituirlo", "cannot replace it"))
	}
	return added, filled, nil
}
