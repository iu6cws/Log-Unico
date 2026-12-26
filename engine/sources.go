package main

import (
	"database/sql"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	_ "modernc.org/sqlite"
)

var (
	qrzURL  = "https://logbook.qrz.com/api"
	lotwURL = "https://lotw.arrl.org/lotwuser/lotwreport.adi"
	eqslURL = "https://www.eqsl.cc/qslcard/DownloadInBox.cfm"
)

func expand(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" || strings.HasPrefix(p, "~/") {
		h, _ := os.UserHomeDir()
		return filepath.Join(h, strings.TrimPrefix(p, "~"))
	}
	return p
}

// ---------- log principale: MacLoggerDX su Mac, Log4OM su Windows ----------

const (
	kindMLDX = "mldx"
	kindL4   = "log4om"
)

func dbURI(p, query string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // C:/log.sqlite -> file:///C:/log.sqlite
	}
	return (&url.URL{Scheme: "file", Path: p, RawQuery: query}).String()
}

type querier interface {
	Query(string, ...any) (*sql.Rows, error)
}

// mainTable riconosce il tipo di log dalle tabelle che contiene.
func mainTable(q querier) (table, kind string, err error) {
	rows, err := q.Query("SELECT name FROM sqlite_master WHERE type='table' AND (name LIKE 'qso_table%' OR lower(name)='log') ORDER BY name DESC")
	if err != nil {
		return "", "", err
	}
	defer rows.Close()
	for rows.Next() {
		var n string
		if rows.Scan(&n); strings.HasPrefix(n, "qso_table") {
			return n, kindMLDX, nil
		} else {
			table, kind = n, kindL4
		}
	}
	if table == "" {
		return "", "", errors.New(tr("nel file non c'è la tabella dei QSO di ", "the file has no QSO table from ") + mainLog)
	}
	return table, kind, rows.Err()
}

// mainOpen apre il log sempre in sola lettura.
func mainOpen(path string) (*sql.DB, string, string, error) {
	p := expand(path)
	if _, err := os.Stat(p); err != nil {
		if os.IsPermission(err) && osName == "darwin" {
			return nil, "", "", errors.New(tr("macOS non permette di leggere la cartella Documenti: Impostazioni di Sistema › Privacy e sicurezza › File e cartelle › Log Unico", "macOS does not allow reading the Documents folder: System Settings › Privacy & Security › Files and Folders › Log Unico"))
		}
		return nil, "", "", fmt.Errorf(tr("log di %s non trovato: %s", "%s log not found: %s"), mainLog, p)
	}
	db, err := sql.Open("sqlite", dbURI(p, "mode=ro&_pragma=busy_timeout(5000)&_pragma=query_only(1)"))
	if err != nil {
		return nil, "", "", err
	}
	t, kind, err := mainTable(db)
	if err != nil {
		db.Close()
		return nil, "", "", fmt.Errorf("%s: %v", mainLog, err)
	}
	return db, t, kind, nil
}

// readMain legge il log principale. cols contiene le colonne del database di Log4OM.
func readMain(path string) (f []Fields, cols map[string]bool, err error) {
	db, table, kind, err := mainOpen(path)
	if err != nil {
		return nil, nil, err
	}
	defer db.Close()
	if kind == kindL4 {
		return readL4(db, table)
	}
	f, err = readMLDX(db, table)
	return f, nil, err
}

var uploadRe = regexp.MustCompile(`(?:Uploaded to|Updated in) (Club Log|QRZ Logbook|HRDLOG|eQSL|LoTW) (\d{4})-(\d\d)-(\d\d)(?: \d\d:\d\d)?`)

func readMLDX(db *sql.DB, table string) ([]Fields, error) {
	rows, err := db.Query(`SELECT * FROM "` + table + `" ORDER BY pk`)
	if err != nil {
		return nil, fmt.Errorf("MacLoggerDX: %v", err)
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	vals := make([]any, len(cols))
	ptr := make([]any, len(cols))
	for i := range vals {
		ptr[i] = &vals[i]
	}
	var out []Fields
	for rows.Next() {
		if err := rows.Scan(ptr...); err != nil {
			return nil, err
		}
		s, n := map[string]string{}, map[string]float64{}
		for i, c := range cols {
			switch v := vals[i].(type) {
			case string:
				s[c] = strings.TrimSpace(v)
			case []byte:
				s[c] = strings.TrimSpace(string(v))
			case float64:
				n[c] = v
			case int64:
				n[c] = float64(v)
			}
		}
		if s["call"] == "" || n["qso_start"] <= 0 {
			continue
		}
		on := time.Unix(int64(n["qso_start"]), 0).UTC()
		f := Fields{"_pk": strconv.Itoa(int(n["pk"])), "call": s["call"], "qso_date": on.Format("20060102"), "time_on": on.Format("150405"),
			"band": s["band_tx"], "band_rx": s["band_rx"], "mode": s["mode"], "rst_sent": s["rst_sent"], "rst_rcvd": s["rst_received"],
			"station_callsign": s["my_call"], "my_gridsquare": s["my_grid"], "my_rig": s["my_rig"],
			"name": strings.TrimSpace(s["first_name"] + " " + s["last_name"]), "qth": s["city"], "gridsquare": s["grid"],
			"country": s["dxcc_country"], "cqz": s["cq_zone"], "ituz": s["itu"], "iota": s["iota"], "sota_ref": s["sota"],
			"pota_ref": s["pota"], "wwff_ref": s["wwff"], "my_sota_ref": s["my_sota"], "my_pota_ref": s["my_pota"], "my_wwff_ref": s["my_wwff"],
			"ten_ten": s["ten_ten"], "skcc": s["skcc"], "email": s["email"], "web": s["url"], "qsl_via": s["qsl_via"],
			"srx_string": s["srx"], "stx_string": s["stx"], "contest_id": s["contest_id"], "sat_name": s["satellite"], "comment": strings.Trim(uploadRe.ReplaceAllString(s["comments"], ""), ", \n")}
		if off := int64(n["qso_done"]); off >= on.Unix() {
			t := time.Unix(off, 0).UTC()
			f["qso_date_off"], f["time_off"] = t.Format("20060102"), t.Format("150405")
		}
		if v := n["tx_frequency"]; v > 0 {
			f["freq"] = strconv.FormatFloat(v, 'f', -1, 64)
		}
		if v := n["rx_frequency"]; v > 0 && v != n["tx_frequency"] {
			f["freq_rx"] = strconv.FormatFloat(v, 'f', -1, 64)
		}
		if v := n["power"]; v > 0 {
			f["tx_pwr"] = strconv.FormatFloat(v, 'f', -1, 64)
		}
		if v := n["dxcc_id"]; v > 0 {
			f["dxcc"] = strconv.Itoa(int(v))
		}
		// In ADIF STATE è una sigla ("NY"): i nomi per esteso ("Assia") non sono validi.
		if st := s["state"]; len(st) <= 3 && st == strings.ToUpper(st) {
			f["state"] = st
		}
		if f["sat_name"] != "" {
			f["prop_mode"] = "SAT"
		}
		for _, m := range uploadRe.FindAllStringSubmatch(s["qsl_sent"], -1) {
			d := m[2] + m[3] + m[4]
			switch m[1] {
			case "LoTW":
				f["lotw_qsl_sent"], f["lotw_qslsdate"] = "Y", d
			case "eQSL":
				f["eqsl_qsl_sent"], f["eqsl_qslsdate"] = "Y", d
			case "QRZ Logbook":
				f["qrzcom_qso_upload_status"], f["qrzcom_qso_upload_date"] = "Y", d
			case "Club Log":
				f["clublog_qso_upload_status"], f["clublog_qso_upload_date"] = "Y", d
			case "HRDLOG":
				f["hrdlog_qso_upload_status"], f["hrdlog_qso_upload_date"] = "Y", d
			}
		}
		for _, tok := range strings.Split(s["qsl_received"], ",") {
			tok = strings.TrimSpace(tok)
			switch {
			case tok == "Y":
				f["qsl_rcvd"] = "Y"
			case strings.HasPrefix(tok, "LoTW:"):
				f["lotw_qsl_rcvd"], f["lotw_qslrdate"] = "Y", datePart(tok[5:])
			case strings.HasPrefix(tok, "eQSL"):
				f["eqsl_qsl_rcvd"] = "Y"
			}
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

func datePart(s string) string {
	if len(s) == 8 && digits(s) {
		return s
	}
	return ""
}

// ---------- file ADIF ----------

func readADIFile(path string) ([]Fields, error) {
	b, err := os.ReadFile(expand(path))
	if err != nil {
		if os.IsNotExist(err) {
			return nil, fmt.Errorf(tr("file non trovato: %s", "file not found: %s"), path)
		}
		return nil, fmt.Errorf(tr("non riesco a leggere %s", "cannot read %s"), path)
	}
	recs := parseADIF(string(b))
	switch reportKind(b) {
	case "eqsl":
		// Cartoline eQSL salvate a mano: scritte dai corrispondenti, non sono il tuo log.
		for _, f := range eqslFields(recs) {
			f["app_logunico_da_eqsl"] = "Y"
		}
	case "lotw":
		lotwFields(recs)
	}
	return recs, nil
}

// reportKind riconosce i rapporti scaricati da eQSL e LoTW, che non sono log tuoi.
func reportKind(b []byte) string {
	if len(b) > 2000 {
		b = b[:2000]
	}
	h := strings.ToLower(string(b))
	switch {
	case strings.Contains(h, "eqsl.cc downloadinbox") || strings.HasPrefix(strings.TrimSpace(h), "received eqsls for"):
		return "eqsl"
	case strings.Contains(h, "<programid:4>lotw"):
		return "lotw"
	}
	return ""
}

// ---------- rete ----------

// cleanErr toglie l'indirizzo dagli errori di rete: LoTW ed eQSL vogliono la password nell'URL.
func cleanErr(site string, err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() {
			return fmt.Errorf(tr("%s: nessuna risposta (tempo scaduto)", "%s: no reply (timed out)"), site)
		}
		return fmt.Errorf(tr("%s: collegamento non riuscito (%v)", "%s: connection failed (%v)"), site, ue.Err)
	}
	return fmt.Errorf("%s: %v", site, err)
}

var userAgent = "LogUnico/" + appVersion + " (IU6CWS)"

func httpDo(site string, req *http.Request, timeout time.Duration) (string, error) {
	req.Header.Set("User-Agent", userAgent)
	c := http.Client{Timeout: timeout}
	resp, err := c.Do(req)
	if err != nil {
		return "", cleanErr(site, err)
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", cleanErr(site, err)
	}
	if resp.StatusCode != 200 {
		return "", fmt.Errorf(tr("%s: errore HTTP %d", "%s: HTTP error %d"), site, resp.StatusCode)
	}
	return string(b), nil
}

func httpGet(site, u string, timeout time.Duration) (string, error) {
	req, err := http.NewRequest("GET", u, nil)
	if err != nil {
		return "", errors.New(site + tr(": indirizzo non valido", ": invalid address"))
	}
	return httpDo(site, req, timeout)
}

var tagRe = regexp.MustCompile(`(?s)<(script|style)[^>]*>.*?</(script|style)>|<[^>]*>`)

func htmlText(s string) string {
	t := strings.Join(strings.Fields(html.UnescapeString(tagRe.ReplaceAllString(s, " "))), " ")
	if r := []rune(t); len(r) > 160 {
		t = string(r[:160]) + "…"
	}
	if t == "" {
		t = tr("risposta vuota", "empty reply")
	}
	return t
}

// ---------- LoTW ----------

func fetchLoTW(user, pass string) ([]Fields, error) {
	q := url.Values{"login": {user}, "password": {pass}, "qso_query": {"1"}, "qso_qsl": {"no"},
		"qso_qsorxsince": {"1900-01-01"}, "qso_withown": {"yes"}, "qso_qsldetail": {"yes"}}
	body, err := httpGet("LoTW", lotwURL+"?"+q.Encode(), 10*time.Minute)
	if err != nil {
		return nil, err
	}
	if !strings.Contains(strings.ToLower(body), "<eoh>") {
		return nil, errors.New("LoTW: " + htmlText(body))
	}
	return lotwFields(parseADIF(body)), nil
}

func lotwFields(recs []Fields) []Fields {
	for _, f := range recs {
		// Nel rapporto LoTW QSL_RCVD vuol dire "confermato su LoTW".
		if strings.EqualFold(f["qsl_rcvd"], "Y") {
			f["lotw_qsl_rcvd"], f["lotw_qslrdate"] = "Y", f["qslrdate"]
		}
		f["lotw_qsl_sent"] = "Y"
		for k := range f {
			if k == "qsl_rcvd" || k == "qslrdate" || k == "qsl_sent" || strings.HasPrefix(k, "app_") {
				delete(f, k)
			}
		}
	}
	return recs
}

// ---------- eQSL ----------

var eqslFileRe = regexp.MustCompile(`(?i)downloadedfiles/[^"'<>\s]+\.adi`)

func fetchEQSL(user, pass, nick string) ([]Fields, error) {
	q := url.Values{"UserName": {user}, "Password": {pass}, "RcvdSince": {"190001010000"}}
	if nick != "" {
		q.Set("QTHNickname", nick)
	}
	page, err := httpGet("eQSL", eqslURL+"?"+q.Encode(), 5*time.Minute)
	if err != nil {
		return nil, err
	}
	m := eqslFileRe.FindString(page)
	if m == "" {
		l := strings.ToLower(page)
		if strings.Contains(l, "no log entries") || strings.Contains(l, "no qsos") {
			return nil, nil
		}
		return nil, errors.New("eQSL: " + htmlText(page))
	}
	base, _ := url.Parse(eqslURL)
	ref := base.ResolveReference(&url.URL{Path: "/" + m})
	body, err := httpGet("eQSL", ref.String(), 5*time.Minute)
	if err != nil {
		return nil, err
	}
	return eqslFields(parseADIF(body)), nil
}

func eqslFields(recs []Fields) []Fields {
	for _, f := range recs {
		// Record scritti dal corrispondente: il suo RST_SENT è il rapporto ricevuto da te.
		if f["rst_sent"] != "" {
			f["rst_rcvd"] = f["rst_sent"]
		}
		for _, k := range []string{"rst_sent", "qsl_sent", "qsl_sent_via", "qsl_rcvd", "qslmsg", "app_eqsl_ag", "freq"} {
			delete(f, k)
		}
		f["eqsl_qsl_rcvd"] = "Y"
	}
	return recs
}

// ---------- QRZ ----------

func parseQRZ(body string) map[string]string {
	res := map[string]string{}
	head := body
	if i := strings.Index(body, "ADIF="); i >= 0 {
		head = body[:i]
		adif := body[i+5:]
		if m := qrzNextKey.FindStringIndex(adif); m != nil {
			head += adif[m[0]:]
			adif = adif[:m[0]]
		}
		if strings.Contains(adif, "%3C") || strings.Contains(adif, "%3c") {
			if d, err := url.QueryUnescape(adif); err == nil {
				adif = d
			}
		}
		res["ADIF"] = html.UnescapeString(adif)
	}
	for _, p := range strings.Split(head, "&") {
		if kv := strings.SplitN(p, "=", 2); len(kv) == 2 && kv[0] != "" {
			v := kv[1]
			if d, err := url.QueryUnescape(v); err == nil {
				v = d
			}
			res[strings.ToUpper(strings.TrimSpace(kv[0]))] = strings.TrimSpace(v)
		}
	}
	return res
}

var qrzNextKey = regexp.MustCompile(`&(RESULT|COUNT|LOGIDS|REASON|EXTENDED)=`)

func qrzPost(v url.Values) (map[string]string, error) {
	req, err := http.NewRequest("POST", qrzURL, strings.NewReader(v.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	body, err := httpDo("QRZ", req, 90*time.Second)
	if err != nil {
		return nil, err
	}
	return parseQRZ(body), nil
}

var retryWait = 2 * time.Second

// fetchQRZ scarica il logbook a pagine di 250, dal LOGID indicato in poi.
func fetchQRZ(key string, after int, progress func(int), stopped func() bool) ([]Fields, error) {
	const page = 250
	var all []Fields
	seen := map[string]bool{}
	for {
		if stopped != nil && stopped() {
			return nil, errStopped
		}
		var r map[string]string
		var err error
		for a := 0; a < 3; a++ {
			r, err = qrzPost(url.Values{"KEY": {key}, "ACTION": {"FETCH"}, "OPTION": {fmt.Sprintf("MAX:%d,AFTERLOGID:%d", page, after)}})
			if err == nil {
				break
			}
			time.Sleep(time.Duration(a+1) * retryWait)
		}
		if err != nil {
			return nil, err
		}
		if r["RESULT"] != "OK" {
			reason := strings.ToLower(r["REASON"])
			if r["COUNT"] == "0" || strings.Contains(reason, "no log") || strings.Contains(reason, "not found") || strings.Contains(reason, "no record") {
				return all, nil
			}
			return nil, qrzError(r)
		}
		recs := parseADIF(r["ADIF"])
		maxID, added := after, 0
		for _, f := range recs {
			id := f["app_qrzlog_logid"]
			if id == "" || !seen[id] {
				seen[id] = true
				all = append(all, f)
				added++
			}
			if n, e := strconv.Atoi(id); e == nil && n > maxID {
				maxID = n
			}
		}
		if progress != nil {
			progress(len(all))
		}
		if added == 0 || maxID == after {
			return all, nil
		}
		after = maxID
	}
}

func qrzError(r map[string]string) error {
	m := r["REASON"]
	if r["RESULT"] == "AUTH" || strings.Contains(strings.ToLower(m), "invalid api key") {
		return errors.New(tr("QRZ: chiave API non accettata o abbonamento QRZ non attivo (", "QRZ: API key not accepted or QRZ subscription not active (") + firstOf(m, r["RESULT"]) + ")")
	}
	return errors.New("QRZ: " + firstOf(m, r["RESULT"], tr("risposta non riconosciuta", "reply not recognized")))
}

func firstOf(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// ---------- UDP: WSJT-X / JTDX, N1MM, ADIF semplice ----------

type wsReader struct {
	b   []byte
	bad bool
}

func (r *wsReader) take(n int) []byte {
	if r.bad || n < 0 || n > len(r.b) {
		r.bad = true
		return make([]byte, 8)
	}
	x := r.b[:n]
	r.b = r.b[n:]
	return x
}
func (r *wsReader) str() string {
	n := binary.BigEndian.Uint32(r.take(4))
	if r.bad || n == 0xFFFFFFFF {
		return ""
	}
	if uint64(n) > uint64(len(r.b)) {
		r.bad = true
		return ""
	}
	return string(r.take(int(n)))
}

const julianEpoch = 2440588 // giorno giuliano del 1970-01-01

func (r *wsReader) date() time.Time {
	jd := int64(binary.BigEndian.Uint64(r.take(8)))
	ms := binary.BigEndian.Uint32(r.take(4))
	if r.take(1)[0] == 2 {
		r.take(4)
	}
	return time.Unix((jd-julianEpoch)*86400+int64(ms/1000), 0).UTC()
}

func parseUDP(d []byte) []Fields {
	if len(d) >= 12 && binary.BigEndian.Uint32(d) == 0xADBCCBDA {
		r := &wsReader{b: d[12:]}
		r.str()
		switch binary.BigEndian.Uint32(d[8:]) {
		case 12:
			if a := r.str(); !r.bad {
				return parseADIF(a)
			}
		case 5:
			off := r.date()
			f := Fields{"qso_date_off": off.Format("20060102"), "time_off": off.Format("150405"), "call": r.str(), "gridsquare": r.str()}
			f["freq"] = strconv.FormatFloat(float64(binary.BigEndian.Uint64(r.take(8)))/1e6, 'f', 6, 64)
			for _, k := range []string{"mode", "rst_sent", "rst_rcvd", "tx_pwr", "comment", "name"} {
				f[k] = r.str()
			}
			on := r.date()
			f["qso_date"], f["time_on"] = on.Format("20060102"), on.Format("150405")
			f["operator"], f["station_callsign"], f["my_gridsquare"] = r.str(), r.str(), r.str()
			if !r.bad && f["call"] != "" {
				return []Fields{f}
			}
		}
		return nil
	}
	s := string(d)
	l := strings.ToLower(s)
	if strings.Contains(l, "<contactinfo") {
		return parseN1MM(d)
	}
	if strings.Contains(l, "<call:") {
		return parseADIF(s)
	}
	return nil
}

func parseN1MM(d []byte) []Fields {
	var x struct {
		Timestamp string `xml:"timestamp"`
		Call      string `xml:"call"`
		Mycall    string `xml:"mycall"`
		Operator  string `xml:"operator"`
		Mode      string `xml:"mode"`
		Txfreq    string `xml:"txfreq"`
		Snt       string `xml:"snt"`
		Rcv       string `xml:"rcv"`
		Name      string `xml:"name"`
		Grid      string `xml:"gridsquare"`
	}
	dec := xml.NewDecoder(strings.NewReader(string(d)))
	dec.Strict = false
	dec.CharsetReader = func(_ string, in io.Reader) (io.Reader, error) { return in, nil }
	if dec.Decode(&x) != nil || x.Call == "" {
		return nil
	}
	t, err := time.Parse("2006-01-02 15:04:05", strings.TrimSpace(x.Timestamp))
	if err != nil {
		return nil
	}
	f := Fields{"call": x.Call, "qso_date": t.Format("20060102"), "time_on": t.Format("150405"), "mode": x.Mode, "rst_sent": x.Snt,
		"rst_rcvd": x.Rcv, "name": x.Name, "gridsquare": x.Grid, "station_callsign": x.Mycall, "operator": x.Operator}
	if v, e := strconv.ParseFloat(strings.TrimSpace(x.Txfreq), 64); e == nil && v > 0 {
		f["freq"] = strconv.FormatFloat(v/1e5, 'f', 5, 64) // N1MM: unità di 10 Hz
	}
	return []Fields{f}
}

func listenUDP(addr string, port int, own *atomic.Int32, got func([]Fields)) (io.Closer, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New(tr("porta UDP non valida", "invalid UDP port"))
	}
	var c *net.UDPConn
	var err error
	if ip := groupIP(addr); ip != nil {
		if c, err = listenGroup(ip, port); err != nil {
			return nil, err
		}
	} else if c, err = net.ListenUDP("udp4", &net.UDPAddr{Port: port}); err != nil {
		return nil, fmt.Errorf(tr("la porta UDP %d è già usata da un altro programma", "UDP port %d is already used by another program"), port)
	}
	go func() {
		buf := make([]byte, 65536)
		for {
			n, from, err := c.ReadFromUDP(buf)
			if err != nil {
				if errors.Is(err, net.ErrClosed) {
					return
				}
				time.Sleep(200 * time.Millisecond)
				continue
			}
			if from != nil && from.Port == int(own.Load()) {
				continue
			}
			if recs := parseUDP(append([]byte(nil), buf[:n]...)); len(recs) > 0 {
				got(recs)
			}
		}
	}()
	return c, nil
}
