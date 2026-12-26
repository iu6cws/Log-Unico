package main

import (
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func rec(src, call, d, t, band, mode string, extra ...string) *Rec {
	f := Fields{"call": call, "qso_date": d, "time_on": t, "band": band, "mode": mode, "rst_sent": "-1", "rst_rcvd": "-2"}
	for i := 0; i+1 < len(extra); i += 2 {
		f[extra[i]] = extra[i+1]
	}
	r, ok := newRec(f, src)
	if !ok {
		panic("record non valido")
	}
	return r
}

func TestADIF(t *testing.T) {
	r := parseADIF("intro\n<EOH>\n<CALL:4>N2BJ\n<STATE:2>NY // New York\n<QSO_DATE:8:D>20261207<TIME_ON:4>1836<NAME:4>José<COMMENT:3>a<b<EOR>")
	if len(r) != 1 || r[0]["state"] != "NY" || r[0]["name"] != "José" || r[0]["comment"] != "a<b" {
		t.Fatal(r)
	}
	b := parseADIF(adifFile(r))
	if len(b) != 1 || b[0]["name"] != "José" || b[0]["comment"] != "a<b" {
		t.Fatal(b)
	}
	for _, bad := range []string{"<", "<call:99999999999999999999>x", "<call:9223372036854775807>x<eor>", "<call:5>AB", "<:::><eor>", "<call:-1>"} {
		parseADIF(bad)
	}
}

func TestMerge(t *testing.T) {
	n := func(rs ...*Rec) int { return len(merge(rs, 5)) }
	if x := n(rec("mldx", "A1A", "20261231", "235930", "20m", "FT8"), rec("qrz", "a1a", "20270101", "0001", "20M", "FT8")); x != 1 {
		t.Fatal("mezzanotte", x)
	}
	if x := n(rec("mldx", "A1A", "20260101", "1000", "20m", "FT8"), rec("qrz", "A1A", "20260101", "1001", "20m", "SSB")); x != 2 {
		t.Fatal("modi diversi", x)
	}
	if x := n(rec("mldx", "A1A", "20260101", "1000", "20m", "FT4"), rec("lotw", "A1A", "20260101", "1000", "20m", "MFSK", "submode", "FT4")); x != 1 {
		t.Fatal("FT4", x)
	}
	if x := n(rec("mldx", "A1A", "20260101", "1000", "20m", "USB"), rec("qrz", "A1A", "20260101", "1000", "20m", "SSB")); x != 1 {
		t.Fatal("SSB", x)
	}
	if x := n(rec("mldx", "A1A", "20260101", "1000", "20m", "FT8"), rec("qrz", "A1A", "20260101", "1020", "20m", "FT8")); x != 2 {
		t.Fatal("20 minuti", x)
	}
	if x := n(rec("mldx", "A1A", "20260101", "1000", "20m", "FT8"), rec("eqsl", "A1A", "20260101", "1020", "20m", "FT8")); x != 1 {
		t.Fatal("eQSL 20 minuti", x)
	}
	// Non deve concatenare: 10:00, 10:04, 10:08 non sono un solo QSO.
	if x := n(rec("mldx", "A1A", "20260101", "1000", "20m", "FT8"), rec("mldx", "A1A", "20260101", "1004", "20m", "FT8"), rec("mldx", "A1A", "20260101", "1008", "20m", "FT8")); x != 2 {
		t.Fatal("catena", x)
	}
	// Il record vero vince sulla copia importata da eQSL, che non inverte i rapporti.
	q := merge([]*Rec{
		rec("mldx", "CX3AS", "20260529", "200800", "15m", "FT8", "rst_sent", "-20", "rst_rcvd", "", "freq", "21.15"),
		rec("mldx", "CX3AS", "20260529", "201100", "15m", "FT8", "rst_sent", "-15", "rst_rcvd", "-20", "freq", "21.0759")}, 5)
	if len(q) != 1 || q[0].F["rst_sent"] != "-15" || q[0].F["rst_rcvd"] != "-20" || q[0].F["freq"] != "21.0759" || q[0].F["time_on"] != "201100" || q[0].Weak || q[0].Src["mldx"] != 2 {
		t.Fatal(q[0])
	}
}

func TestUDP(t *testing.T) {
	f := rec("mldx", "DL9MZ", "20261224", "141115", "20m", "FT4", "freq", "14.075048", "gridsquare", "JN49", "station_callsign", "IU6CWS", "time_off", "141215", "qso_date_off", "20261224", "name", "Zoë").F
	for _, k := range []string{"wsjtx5", "wsjtx12", "adif"} {
		r := parseUDP(udpPacket(k, f))
		if len(r) != 1 {
			t.Fatal(k, r)
		}
		x, ok := newRec(r[0], "udp")
		if !ok || x.F["call"] != "DL9MZ" || x.F["time_on"] != "141115" || shownMode(x.F) != "FT4" || x.F["freq"] != "14.075048" || x.F["rst_rcvd"] != "-2" || x.F["name"] != "Zoë" || x.F["station_callsign"] != "IU6CWS" {
			t.Fatal(k, x, ok)
		}
	}
	p := udpPacket("wsjtx5", f)
	for i := range p { // pacchetti troncati: nessun crash
		parseUDP(p[:i])
	}
	n := parseUDP([]byte(`<?xml version="1.0"?><contactinfo><timestamp>2026-01-02 03:04:05</timestamp><call>K1AB</call><mode>CW</mode><txfreq>1402500</txfreq></contactinfo>`))
	if len(n) != 1 || n[0]["freq"] != "14.02500" {
		t.Fatal(n)
	}
}

var allowReplace bool

// Server finti di QRZ, LoTW ed eQSL.
func mock(t *testing.T, book *[]string) {
	mux := http.NewServeMux()
	mux.HandleFunc("/qrz", func(w http.ResponseWriter, r *http.Request) {
		r.ParseForm()
		if r.Form.Get("KEY") != "K&1" {
			io.WriteString(w, "RESULT=FAIL&REASON=invalid api key "+url.QueryEscape(r.Form.Get("KEY"))+"&EXTENDED=")
			return
		}
		switch r.Form.Get("ACTION") {
		case "FETCH":
			var max, after int
			fmt.Sscanf(r.Form.Get("OPTION"), "MAX:%d,AFTERLOGID:%d", &max, &after)
			var o []string
			for i := after; i < len(*book) && len(o) < max; i++ {
				o = append(o, strings.Replace((*book)[i], "<EOR>", fmt.Sprintf("<app_qrzlog_logid:%d>%d <eor>", len(fmt.Sprint(i+1)), i+1), 1))
			}
			if len(o) == 0 {
				io.WriteString(w, "RESULT=FAIL&COUNT=0&REASON=no log entries found")
				return
			}
			fmt.Fprintf(w, "RESULT=OK&COUNT=%d&LOGIDS=1,2&ADIF=%s", len(o), strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(strings.Join(o, "\n")))
		case "INSERT":
			a := r.Form.Get("ADIF")
			if r.Form.Get("OPTION") != "" {
				if !allowReplace {
					t.Error("REPLACE non deve partire quando si aggiungono QSO")
				}
				n := parseADIF(a)[0]
				for i, b := range *book {
					if o := parseADIF(b)[0]; o["call"] == n["call"] && o["qso_date"] == n["qso_date"] {
						(*book)[i] = a
					}
				}
				io.WriteString(w, "RESULT=REPLACE&LOGID=1&COUNT=1")
				return
			}
			if strings.Contains(a, "DUP1") {
				io.WriteString(w, "STATUS=FAIL&RESULT=FAIL&REASON=Unable to add QSO to database: duplicate&EXTENDED=")
				return
			}
			*book = append(*book, a)
			fmt.Fprintf(w, "RESULT=OK&LOGID=%d&COUNT=1", len(*book))
		}
	})
	mux.HandleFunc("/lotw", func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("password") != "p&w#1" {
			io.WriteString(w, "<html><script>x()</script><body>Username/password incorrect</body></html>")
			return
		}
		io.WriteString(w, "ARRL\n<PROGRAMID:4>LoTW\n<eoh>\n<CALL:3>A1A\n<BAND:3>20M\n<MODE:3>FT8\n<QSO_DATE:8>20260101\n<TIME_ON:6>100000\n<QSL_RCVD:1>Y\n<QSLRDATE:8>20260105\n<eor>\n<APP_LoTW_EOF>")
	})
	mux.HandleFunc("/qslcard/DownloadInBox.cfm", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, `<a href="../downloadedfiles/abc.adi">.ADI file</a>`)
	})
	mux.HandleFunc("/downloadedfiles/abc.adi", func(w http.ResponseWriter, r *http.Request) {
		io.WriteString(w, "<EOH><CALL:3>Z9Z<QSO_DATE:8:D>20260813<TIME_ON:4>1808<BAND:3>20M<MODE:4>MFSK<SUBMODE:3>FT4<RST_SENT:3>-06<RST_RCVD:0><EOR>")
	})
	s := httptest.NewServer(mux)
	t.Cleanup(s.Close)
	qrzURL, lotwURL, eqslURL = s.URL+"/qrz", s.URL+"/lotw", s.URL+"/qslcard/DownloadInBox.cfm"
	qrzPause, retryWait = 0, 0
}

func testApp(t *testing.T) *app {
	a := newApp(t.TempDir())
	os.MkdirAll(filepath.Join(a.dir, "import"), 0o700)
	a.set.OutDir = filepath.Join(a.dir, "out")
	a.set.LoTWUser, a.set.EQSLUser = "iu6cws", "IU6CWS"
	a.sec.set(map[string]string{"qrzKey": "K&1", "lotwPass": "p&w#1", "eqslPass": "x"})
	return a
}

func waitJob(t *testing.T, a *app) *job {
	for i := 0; i < 600; i++ {
		a.mu.Lock()
		j := *a.job
		a.mu.Unlock()
		if !j.Busy {
			return &j
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("invio senza fine")
	return nil
}

func TestFlow(t *testing.T) {
	var book []string
	for i := 0; i < 612; i++ {
		book = append(book, adifRecord(rec("x", fmt.Sprintf("Q%dX", i), "20260101", "0900", "40m", "FT8", "name", "A & B").F))
	}
	mock(t, &book)
	a := testApp(t)
	local := []Fields{rec("x", "A1A", "20260101", "1001", "20m", "FT8").F, rec("x", "NEW1", "20260102", "1001", "20m", "FT4").F, rec("x", "DUP1", "20260103", "1001", "20m", "CW").F}
	os.WriteFile(filepath.Join(a.dir, "import", "mio.adi"), []byte(adifFile(local)), 0o600)
	for _, s := range []string{"file", "qrz", "lotw", "eqsl"} {
		a.read(s)
		if e := a.srcErr(s); e != "" {
			t.Fatal(s, e)
		}
	}
	if a.src["qrz"].Count != 612 || a.src["qrz"].recs[5].F["name"] != "A & B" {
		t.Fatal(a.src["qrz"].Count)
	}
	if len(a.qsos) != 616 || len(a.missingList("qrz")) != 3 || len(a.missingList("lotw")) != 614 {
		t.Fatal(len(a.qsos), len(a.missingList("qrz")), len(a.missingList("lotw")))
	}
	if err := a.send("qrz", 0, nil); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, a)
	if j.OK != 2 || j.Dup != 1 || !j.Good || len(book) != 614 || len(a.missingList("qrz")) != 0 {
		t.Fatal(j, len(book))
	}
	p, n, err := a.writeFinal(true)
	b, _ := os.ReadFile(p)
	if err != nil || n != 616 || len(parseADIF(string(b))) != 616 {
		t.Fatal(p, n, err)
	}
	// Riavvio: la cache deve dare lo stesso risultato.
	c := newApp(a.dir)
	c.set.MLDXPath = "/non/esiste"
	c.boot()
	if len(c.qsos) != 616 || len(c.missingList("qrz")) != 0 {
		t.Fatal("dopo il riavvio", len(c.qsos), len(c.missingList("qrz")))
	}
	// Password sbagliata: messaggio chiaro, dati precedenti intatti, password mai mostrata.
	a.sec.set(map[string]string{"lotwPass": "segreta"})
	a.read("lotw")
	if e := a.srcErr("lotw"); !strings.Contains(e, "incorrect") || a.src["lotw"].Count != 1 {
		t.Fatal(e)
	}
	lotwURL = "http://127.0.0.1:1/x"
	a.read("lotw")
	if e := a.srcErr("lotw"); e == "" || strings.Contains(e, "segreta") {
		t.Fatal(e)
	}
	a.sec.set(map[string]string{"qrzKey": "no"})
	a.read("qrz")
	if e := a.srcErr("qrz"); !strings.Contains(e, "chiave API") || a.src["qrz"].Count != 615 {
		t.Fatal(e)
	}
}

func TestTQSL(t *testing.T) {
	if osName == "windows" {
		t.Skip("il finto TQSL è uno script sh")
	}
	var book []string
	mock(t, &book)
	a := testApp(t)
	fake := filepath.Join(a.dir, "tqsl")
	os.WriteFile(fake, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > "+a.dir+"/args\nexit $(cat "+a.dir+"/code)\n"), 0o755)
	os.WriteFile(filepath.Join(a.dir, "import", "m.adi"), []byte(adifFile([]Fields{rec("x", "A1A", "20260101", "1001", "20m", "FT8").F, rec("x", "B1B", "20260101", "1001", "20m", "FT8", "email", "x@y").F})), 0o600)
	a.set.TQSL, a.set.Station = fake, "Casa mia"
	a.read("file")
	a.read("lotw")
	os.WriteFile(a.dir+"/code", []byte("11"), 0o600)
	a.send("lotw", 0, nil)
	if j := waitJob(t, a); j.Good || len(a.missingList("lotw")) != 1 {
		t.Fatal(j)
	}
	os.WriteFile(a.dir+"/code", []byte("9"), 0o600)
	a.send("lotw", 0, nil)
	if j := waitJob(t, a); !j.Good || len(a.missingList("lotw")) != 0 {
		t.Fatal(j)
	}
	args, _ := os.ReadFile(a.dir + "/args")
	if !strings.HasPrefix(string(args), "-a\ncompliant\n-d\n-u\n-l\nCasa mia\n-x\n") {
		t.Fatal(string(args))
	}
	up, _ := os.ReadFile(a.dir + "/per_LoTW.adi")
	if strings.Contains(string(up), "EMAIL") || !strings.Contains(string(up), "B1B") || strings.Contains(string(up), "A1A") {
		t.Fatal(string(up))
	}
	if c := newApp(a.dir); !c.sent["lotw"][a.qsos[0].key()] && !c.sent["lotw"][a.qsos[1].key()] {
		t.Fatal("elenco inviati non salvato")
	}
}

func TestUDPLoop(t *testing.T) {
	c, _ := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	port := c.LocalAddr().(*net.UDPAddr).Port
	c.Close()
	b := testApp(t)
	b.set.UDPMulti, b.set.UDPPort = false, port
	b.startUDP()
	defer b.udp.Close()
	a := testApp(t)
	a.set.OutPort, a.set.OutMs = port, 5
	os.WriteFile(filepath.Join(a.dir, "import", "m.adi"), []byte(adifFile([]Fields{rec("x", "A1A", "20260101", "1001", "20m", "FT8").F, rec("x", "B1B", "20260101", "1001", "20m", "CW").F})), 0o600)
	a.read("file")
	for _, f := range []string{"wsjtx5", "wsjtx12", "adif"} {
		a.set.OutFormat = f
		if err := a.send("udp", 0, []string{a.qsos[0].key(), a.qsos[1].key()}); err != nil {
			t.Fatal(err)
		}
		if j := waitJob(t, a); j.OK != 2 {
			t.Fatal(j)
		}
	}
	time.Sleep(200 * time.Millisecond)
	b.mu.Lock()
	n := b.src["udp"].Count
	b.mu.Unlock()
	if n != 2 {
		t.Fatal("ricevuti", n)
	}
}

func TestHTTPGuard(t *testing.T) {
	a := testApp(t)
	a.token = "abc"
	s := httptest.NewServer(a.handler())
	defer s.Close()
	a.host = strings.TrimPrefix(s.URL, "http://")
	r, _ := http.Get(s.URL + "/api/state")
	if r.StatusCode != 403 {
		t.Fatal(r.StatusCode)
	}
	q, _ := http.NewRequest("GET", s.URL+"/api/state", nil)
	q.Header.Set("X-Token", "abc")
	r, _ = http.DefaultClient.Do(q)
	b, _ := io.ReadAll(r.Body)
	if r.StatusCode != 200 || strings.Contains(string(b), "p\\u0026w") {
		t.Fatal(r.StatusCode, string(b))
	}
}

func TestEQSLFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "e.adi")
	os.WriteFile(p, []byte("Received eQSLs for IU6CWS\n<PROGRAMID:21>eQSL.cc DownloadInBox\n<EOH><CALL:3>Z9Z<QSO_DATE:8>20260813<TIME_ON:4>1808<BAND:3>20M<MODE:3>FT8<RST_SENT:3>-06<RST_RCVD:0><EOR>"), 0o600)
	f, _ := readADIFile(p)
	r, ok := newRec(f[0], "file")
	if !ok || !r.Weak || r.F["rst_rcvd"] != "-06" || r.F["rst_sent"] != "" {
		t.Fatal(r)
	}
	if q := merge([]*Rec{r}, 5); q[0].ownLog() {
		t.Fatal("una cartolina eQSL non è il tuo log")
	}
}

// Prova sul log vero: LOGVERO=/cartella/MLDX_Logs go test -run Vero -v
func TestVero(t *testing.T) {
	dir := os.Getenv("LOGVERO")
	if dir == "" {
		t.Skip()
	}
	a := testApp(t)
	a.set.MLDXPath = filepath.Join(dir, "MacLoggerDX.sql")
	t0 := time.Now()
	a.read("mldx")
	if e := a.srcErr("mldx"); e != "" {
		t.Fatal(e)
	}
	weak := 0
	for _, r := range a.src["mldx"].recs {
		if r.Weak {
			weak++
		}
	}
	d, solo, chk, agree, pairs := 0, 0, 0, 0, 0
	for _, q := range a.qsos {
		if q.Src["mldx"] > 1 {
			d++
		}
		if q.Weak {
			solo++
		}
		if q.Check {
			chk++
		}
	}
	for _, r := range a.src["mldx"].recs {
		if !r.Weak {
			continue
		}
		for _, q := range a.qsos {
			if !q.Weak && q.F["call"] == r.F["call"] && q.F["band"] == r.F["band"] && absI(q.T-r.T) <= 300 && q.F["rst_rcvd"] != "" {
				pairs++
				if strings.TrimLeft(q.F["rst_rcvd"], "+-0") == strings.TrimLeft(r.F["rst_rcvd"], "+-0") {
					agree++
				}
			}
		}
	}
	t.Logf("record %d (non validi %d), da eQSL %d, unici %d, gruppi doppi %d, solo-eQSL %d, vicini %d, rapporto coerente %d/%d, %v",
		a.src["mldx"].Count, a.src["mldx"].Bad, weak, len(a.qsos), d, solo, chk, agree, pairs, time.Since(t0))
	before := map[string]int{}
	for _, s := range []struct{ src, pat string }{{"qrz", "QRZ*"}, {"lotw", "LoTW*"}, {"eqsl", "eQSL*"}} {
		var all []Fields
		m, _ := filepath.Glob(filepath.Join(dir, "adif_confirmations/reports", s.pat))
		for _, p := range m {
			f, _ := readADIFile(p)
			all = append(all, f...)
		}
		switch s.src {
		case "lotw":
			all = lotwFields(all)
		case "eqsl":
			all = eqslFields(all)
		}
		before[s.src] = len(a.qsos)
		a.put(s.src, all, nil, 1)
		a.rebuild()
		t.Logf("%s: %d record, unici %d -> %d", s.src, len(all), before[s.src], len(a.qsos))
	}
	p, n, err := a.writeFinal(true)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	back := parseADIF(string(b))
	bad := 0
	for i, r := range back {
		if r["call"] == "" || r["time_on"] == "" || r["band"] == "" || r["mode"] == "" {
			bad++
		}
		if i == len(back)-1 {
			t.Log(adifRecord(r))
		}
	}
	t.Logf("ADI: %d scritti, %d riletti, %d incompleti, %d KB, mancano %d in QRZ, %d in LoTW", n, len(back), bad, len(b)/1024, len(a.missingList("qrz")), len(a.missingList("lotw")))
}
