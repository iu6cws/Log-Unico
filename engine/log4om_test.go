package main

import (
	"database/sql"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// Schema di Log4OM 2 (colonne che ci interessano, con i tipi originali).
const l4Schema = `CREATE TABLE Informations (ProgramName VARCHAR(50), ProgramVersion VARCHAR(50), DBVersion INTEGER);
INSERT INTO Informations VALUES ('LOG4OM2','2.0',1);
CREATE TABLE Log (qsoid VARCHAR(17) UNIQUE, callsign VARCHAR(50) COLLATE NOCASE NOT NULL, band VARCHAR(10) COLLATE NOCASE NOT NULL,
 mode VARCHAR(30) COLLATE NOCASE NOT NULL, qsodate DATETIME NOT NULL, qsoenddate DATETIME, stationcallsign VARCHAR(50), ownercallsign VARCHAR(50),
 operator VARCHAR(50), dxcc INTEGER, country VARCHAR(100), cqzone INTEGER, ituzone INTEGER, freq DECIMAL, freqrx DECIMAL, bandrx VARCHAR(10),
 rstsent VARCHAR(10), rstrcvd VARCHAR(10), gridsquare VARCHAR(10), mygridsquare VARCHAR(10), name VARCHAR(100), qth VARCHAR(100), email VARCHAR(100),
 qslvia VARCHAR(100), comment VARCHAR(500), txpwr DECIMAL, state VARCHAR(50), qsorandom INTEGER, contactreferences TEXT, myreferences TEXT,
 qsoconfirmations NVARCHAR(3000), PRIMARY KEY (band, callsign, mode, qsodate));`

const confOpen = `[{"CT":"QSL","S":"No","R":"No","SV":"Electronic","RV":"Electronic"},{"CT":"EQSL","S":"Yes","R":"No","SV":"Electronic","RV":"Electronic","SD":"2026-03-26T00:00:00Z"},{"CT":"LOTW","S":"Yes","R":"No","SV":"Electronic","RV":"Electronic","SD":"2026-03-04T00:00:00Z"},{"CT":"QRZCOM","S":"Yes","R":"Yes","SV":"Electronic","RV":"Electronic","RD":"2026-10-13T00:00:00Z"},{"CT":"CLUBLOG","S":"Requested","R":"No","SV":"Electronic","RV":"Electronic"}]`

func l4DB(t *testing.T, path string) {
	t.Helper()
	os.MkdirAll(filepath.Dir(path), 0o755)
	db, err := sql.Open("sqlite", dbURI(path, "mode=rwc"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(l4Schema); err != nil {
		t.Fatal(err)
	}
	ins := `INSERT INTO Log (qsoid,callsign,band,mode,qsodate,qsoenddate,stationcallsign,ownercallsign,dxcc,country,cqzone,freq,freqrx,rstsent,rstrcvd,gridsquare,name,contactreferences,qsoconfirmations) VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	for _, r := range [][]any{
		{"20260304145400760", "DL1ABC", "20m", "FT8", "2026-03-04 14:37:15Z", "2026-03-04 14:38:00Z", "IU6CWS", "IU6CWS", 230, "Germany", 14, 14074.5, 14074.5, "-05", "-12", "", "Hans", `[{"AC":"IOTA","R":"EU-131","G":"","SUB":[],"GRA":[]}]`, confOpen},
		{"20260305145400761", "w1aw", "40m", "SSB", "2026-03-05 23:59:30Z", nil, "IU6CWS", "IU6CWS", 291, "United States", 5, 7150, 0, "59", "59", "FN31", "Müller & Söhne", nil, confOpen},
		{"20260306145400762", "JA1XYZ", "15m", "FT4", "2026-03-06 08:00:00Z", nil, "IU6CWS", "IU6CWS", 339, "Japan", 25, 0, 0, "-10", "", nil, nil, "", nil},
	} {
		if _, err := db.Exec(ins, r...); err != nil {
			t.Fatal(err)
		}
	}
}

func useLog4OM(t *testing.T) {
	m, r, w, s := mainLog, mldxRunning, mldxWait, mldxSettle
	mainLog, mldxWait, mldxSettle = "Log4OM", 1500*time.Millisecond, 0
	srcName["mldx"] = mainLog
	t.Cleanup(func() { mainLog, mldxRunning, mldxWait, mldxSettle = m, r, w, s; srcName["mldx"] = m })
}

func TestL4Read(t *testing.T) {
	p := filepath.Join(t.TempDir(), "Mio log è qui", "IU6CWS.SQLite")
	l4DB(t, p)
	f, cols, err := readMain(p)
	if err != nil || len(f) != 3 || !cols["qsoconfirmations"] {
		t.Fatal(err, f)
	}
	a, b, c := f[0], f[1], f[2]
	if a["qso_date"]+a["time_on"] != "20260304143715" || a["time_off"] != "143800" || a["freq"] != "14.0745" || a["freq_rx"] != "" || a["rst_rcvd"] != "-12" ||
		a["iota"] != "EU-131" || a["dxcc"] != "230" || a["lotw_qsl_sent"] != "Y" || a["lotw_qslsdate"] != "20260304" || a["lotw_qsl_rcvd"] != "" ||
		a["qrzcom_qso_upload_status"] != "Y" || a["clublog_qso_upload_status"] != "" {
		t.Fatal(a)
	}
	if b["freq"] != "7.15" || b["name"] != "Müller & Söhne" || b["time_on"] != "235930" {
		t.Fatal(b)
	}
	r, ok := newRec(b, "mldx")
	if !ok || r.F["call"] != "W1AW" || r.PK != 20260305145400761 || r.F["_pk"] != "" {
		t.Fatal(r)
	}
	// Senza rapporto ricevuto: è un QSO tuo, la firma eQSL vale solo per MacLoggerDX.
	if r, _ := newRec(c, "mldx"); r.Weak || !r.NoC || r.F["freq"] != "" {
		t.Fatal(r)
	}
}

func TestL4Config(t *testing.T) {
	conf := `{"Database":{"Type":"SQLITE","Path":"C:\\Users\\Damián\\Documents\\Log 4\\IU6CWS.SQLite"},"x":"{\"p\":\"\\\\\\\\nas\\\\radio\\\\log.sqlite\"}","b":"C:/Radio/altro.sqlite","n":"C:\\a.txt"}`
	want := []string{`C:\Users\Damián\Documents\Log 4\IU6CWS.SQLite`, `\\nas\radio\log.sqlite`, `C:\Radio\altro.sqlite`}
	if got := l4Paths([]byte(conf)); !reflect.DeepEqual(got, want) {
		t.Fatalf("%q", got)
	}
	d := t.TempDir()
	good, empty := filepath.Join(d, "buono.sqlite"), filepath.Join(d, "altro.sqlite")
	l4DB(t, good)
	os.WriteFile(empty, []byte("non è un database"), 0o600)
	if got := l4Pick([]string{filepath.Join(d, "manca.sqlite"), empty, good}); got != good {
		t.Fatal(got)
	}
}

func TestL4Confirm(t *testing.T) {
	s, ok := l4Confirm(confOpen, "LOTW", "20261207")
	if !ok || !strings.Contains(s, `{"CT":"LOTW","S":"Yes","R":"Yes","SV":"Electronic","RV":"Electronic","SD":"2026-03-04T00:00:00Z","RD":"2026-12-07T00:00:00Z"}`) {
		t.Fatal(s)
	}
	var x, y []map[string]any
	json.Unmarshal([]byte(confOpen), &x)
	json.Unmarshal([]byte(s), &y)
	x, y = append(x[:2:2], x[3:]...), append(y[:2:2], y[3:]...)
	if !reflect.DeepEqual(x, y) {
		t.Fatal("altre voci cambiate")
	}
	for _, c := range []string{"", "null", "{}", `[{"CT":"LOTW","R":"Yes"}]`, `[{"CT":"LOTW","R":"Invalid"}]`, `[{"CT":"LOTW","R":"No","NUOVO":1}]`, `[{"CT":"EQSL","R":"No"}]`} {
		if _, ok := l4Confirm(c, "LOTW", "20261207"); ok {
			t.Error("accettato", c)
		}
	}
}

// Un finto Log4OM: riceve ADIF via UDP e scrive nel suo database.
func TestL4Send(t *testing.T) {
	useLog4OM(t)
	mldxRunning = func() bool { return true }
	a := testApp(t)
	a.set.MLDXPath = filepath.Join(a.dir, "IU6CWS.SQLite")
	l4DB(t, a.set.MLDXPath)
	c, err := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	a.set.L4Port = c.LocalAddr().(*net.UDPAddr).Port
	write := make(chan bool, 1)
	write <- false
	go func() {
		db, _ := sql.Open("sqlite", dbURI(a.set.MLDXPath, "mode=rw&_pragma=busy_timeout(5000)"))
		defer db.Close()
		on, buf := false, make([]byte, 65536)
		for {
			n, _, err := c.ReadFromUDP(buf)
			if err != nil {
				return
			}
			select {
			case on = <-write:
			default:
			}
			r := parseADIF(string(buf[:n]))
			if !on || len(r) != 1 {
				continue
			}
			f := r[0]
			d := f["qso_date"]
			db.Exec("INSERT INTO Log (qsoid,callsign,band,mode,qsodate,rstsent,rstrcvd,name) VALUES (?,?,?,?,?,?,?,?)", "9"+d+f["time_on"], f["call"], f["band"], f["mode"],
				d[:4]+"-"+d[4:6]+"-"+d[6:]+" "+f["time_on"][:2]+":"+f["time_on"][2:4]+":"+f["time_on"][4:]+"Z", f["rst_sent"], f["rst_rcvd"], f["name"])
		}
	}()
	var recs []Fields
	for i := range 45 {
		recs = append(recs, rec("x", "Q"+itos(i)+"X", "20260101", "10"+itos(10+i), "40m", "FT8", "name", "Zoë").F)
	}
	os.WriteFile(filepath.Join(a.dir, "import", "m.adi"), []byte(adifFile(recs)), 0o600)
	a.read("mldx")
	a.read("file")
	if n := len(a.missingList("mldx")); n != 45 {
		t.Fatal(n, a.srcErr("mldx"))
	}
	if err := a.send("mldx", 0, nil); err != nil { // connessione UDP non configurata in Log4OM
		t.Fatal(err)
	}
	if j := waitJob(t, a); j.Good || j.Done != 1 || !strings.Contains(j.Msg, "ADIF_MESSAGE") {
		t.Fatal(j)
	}
	write <- true
	a.send("mldx", 0, nil)
	if j := waitJob(t, a); !j.Good || j.OK != 45 || len(a.missingList("mldx")) != 0 {
		t.Fatal(j)
	}
}

func itos(i int) string { return string(rune('0'+i/10)) + string(rune('0'+i%10)) }

func TestL4Complete(t *testing.T) {
	useLog4OM(t)
	a := testApp(t)
	a.set.MLDXPath = filepath.Join(a.dir, "IU6CWS.SQLite")
	l4DB(t, a.set.MLDXPath)
	a.read("mldx")
	a.put("lotw", lotwFields([]Fields{{"call": "DL1ABC", "qso_date": "20260304", "time_on": "143700", "band": "20m", "mode": "FT8", "qsl_rcvd": "Y", "qslrdate": "20261207"}}), nil, 1)
	a.put("qrz", []Fields{{"call": "DL1ABC", "qso_date": "20260304", "time_on": "1437", "band": "20m", "mode": "FT8", "gridsquare": "JN49", "name": "Altro nome"},
		{"call": "JA1XYZ", "qso_date": "20260306", "time_on": "0800", "band": "15m", "mode": "MFSK", "submode": "FT4", "rst_rcvd": "-08", "name": "Ken"}}, nil, 1)
	a.rebuild()
	if a.fix["mldx"] != 2 {
		t.Fatal(a.fix)
	}
	mldxRunning = func() bool { return true }
	if a.send("mldx+", 0, nil) == nil {
		t.Fatal("deve rifiutare con Log4OM aperto")
	}
	mldxRunning = func() bool { return false }
	before, _ := dump(t, a.set.MLDXPath)
	if err := a.send("mldx+", 0, nil); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, a)
	after, _ := dump(t, a.set.MLDXPath)
	if !j.Good || j.OK != 2 || a.fix["mldx"] != 0 || len(before) != len(after) {
		t.Fatal(j, a.fix)
	}
	x := after["20260304145400760"]
	if x["gridsquare"] != "JN49" || x["name"] != "Hans" || !strings.Contains(x["qsoconfirmations"].(string), `"RD":"2026-12-07T00:00:00Z"`) || after["20260306145400762"]["rstrcvd"] != "-08" {
		t.Fatal(x)
	}
	if !reflect.DeepEqual(before["20260305145400761"], after["20260305145400761"]) {
		t.Fatal("QSO completo modificato")
	}
	if m, _ := filepath.Glob(filepath.Join(a.set.OutDir, "Backup", "Log4OM_*.SQLite")); len(m) != 1 {
		t.Fatal("manca la copia", m)
	}
}

// Prepara un Log4OM di prova per la verifica del programma vero su Windows.
func TestL4Demo(t *testing.T) {
	d := os.Getenv("LOG4OM_DEMO")
	if d == "" {
		t.Skip()
	}
	p := filepath.Join(d, "Mio log è qui", "IU6CWS.SQLite")
	l4DB(t, p)
	conf := filepath.Join(appData(false), "Log4OM2", "user", "config.json")
	os.MkdirAll(filepath.Dir(conf), 0o755)
	b, _ := json.Marshal(map[string]any{"Database": map[string]string{"FileName": p}})
	if err := os.WriteFile(conf, b, 0o600); err != nil {
		t.Fatal(err)
	}
}
