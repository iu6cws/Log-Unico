package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func age(p string) { o := time.Now().Add(-time.Hour); os.Chtimes(p, o, o) }

func TestFinal(t *testing.T) {
	a := testApp(t)
	f := filepath.Join(a.dir, "mio.adi")
	a.set.Files = []string{f}
	one, two := rec("x", "A1A", "20260101", "1001", "20m", "FT8").F, rec("x", "B1B", "20260102", "1001", "20m", "CW").F
	os.WriteFile(f, []byte(adifFile([]Fields{one})), 0o600)
	last, tried := map[string]string{}, map[string]time.Time{}
	a.set.WebHours = 0
	a.syncOnce(last, tried)
	p := filepath.Join(a.set.OutDir, finalName)
	n := func() int { b, _ := os.ReadFile(p); return len(parseADIF(string(b))) }
	if n() != 1 {
		t.Fatal(n())
	}
	os.WriteFile(f, []byte(adifFile([]Fields{one, two})), 0o600)
	a.syncOnce(last, tried)
	if n() != 2 {
		t.Fatal("non si è aggiornato", n())
	}
	os.WriteFile(f, []byte(adifFile([]Fields{two})), 0o600) // sparisce un QSO: in automatico non si riduce
	a.syncOnce(last, tried)
	if n() != 2 || a.final.Msg == "" {
		t.Fatal(n(), a.final)
	}
	c := newApp(a.dir) // riavvio con la sorgente illeggibile
	c.set = a.set
	c.set.Files = []string{"/non/esiste.adi"}
	os.WriteFile(filepath.Join(c.dir, "udp.adi"), []byte(adifFile([]Fields{one, two, rec("x", "C1C", "20260102", "1001", "20m", "CW").F})), 0o600)
	c.boot()
	c.syncOnce(map[string]string{}, tried)
	if n() != 2 || c.final.Msg == "" {
		t.Fatal(n(), c.final)
	}
	if _, _, err := a.writeFinal(true); err != nil || n() != 1 {
		t.Fatal(n(), err)
	}
	if m, _ := filepath.Glob(filepath.Join(a.set.OutDir, "Backup", "Prima_di_ridurre_*")); len(m) != 1 {
		t.Fatal(m)
	}
}

func TestCompleteFile(t *testing.T) {
	d := t.TempDir()
	p := filepath.Join(d, "wsjtx_log.adi")
	orig := "WSJT-X ADIF Export<eoh>\n<call:3>A1A <gridsquare:0> <mode:3>FT8 <rst_sent:2>-1 <rst_rcvd:2>-2 <qso_date:8>20260101 <time_on:6>100100 <band:3>20m <freq:9>14.075000 <eor>\n<call:3>Z9Z <mode:3>FT8 <rst_sent:2>-1 <rst_rcvd:2>-2 <qso_date:8>20260105 <time_on:6>100100 <band:3>20m"
	os.WriteFile(p, []byte(orig), 0o640)
	q := merge([]*Rec{rec("mldx", "A1A", "20260101", "1001", "20m", "FT8", "gridsquare", "JN72", "name", "José"), rec("mldx", "N1N", "20260107", "1001", "20m", "FT4"),
		rec("eqsl", "E1E", "20260107", "1001", "20m", "FT4"), rec("file", "Z9Z", "20260105", "1001", "20m", "FT8")}, 5)
	if _, _, err := completeFile(p, filepath.Join(d, "b"), q, 5); err == nil {
		t.Fatal("file appena scritto: doveva rifiutare")
	}
	age(p)
	add, fill, err := completeFile(p, filepath.Join(d, "b"), q, 5)
	if err != nil || add != 1 || fill != 1 {
		t.Fatal(add, fill, err)
	}
	b, _ := os.ReadFile(p)
	r := parseADIF(string(b))
	if len(r) != 3 || r[0]["gridsquare"] != "JN72" || r[0]["name"] != "José" || r[0]["freq"] != "14.075000" || r[1]["call"] != "Z9Z" || r[2]["call"] != "N1N" || r[2]["submode"] != "FT4" {
		t.Fatal(string(b))
	}
	m, _ := filepath.Glob(filepath.Join(d, "b", "*"))
	if o, _ := os.ReadFile(m[0]); string(o) != orig {
		t.Fatal("copia di sicurezza diversa")
	}
	age(p)
	if add, fill, err = completeFile(p, filepath.Join(d, "b"), q, 5); add+fill != 0 || err != nil {
		t.Fatal("la seconda volta non deve cambiare nulla", add, fill, err)
	}
	os.WriteFile(p, []byte("Received eQSLs for X\n<EOH>"), 0o600)
	age(p)
	if _, _, err = completeFile(p, d, q, 5); err == nil {
		t.Fatal("rapporto eQSL")
	}
}

func TestCompleteQRZ(t *testing.T) {
	book := []string{adifRecord(rec("x", "A1A", "20260101", "1001", "20m", "FT8", "comment", "mio").F), adifRecord(rec("x", "B1B", "20260101", "1001", "20m", "FT8", "app_qrzlog_status", "C").F)}
	mock(t, &book)
	allowReplace = true
	defer func() { allowReplace = false }()
	a := testApp(t)
	os.WriteFile(filepath.Join(a.dir, "import", "m.adi"), []byte(adifFile([]Fields{rec("x", "A1A", "20260101", "1001", "20m", "FT8", "name", "Ada").F, rec("x", "B1B", "20260101", "1001", "20m", "FT8", "name", "Bo").F})), 0o600)
	a.read("file")
	a.read("qrz")
	if a.fix["qrz"] != 1 {
		t.Fatal(a.fix)
	}
	if err := a.send("qrz+", 0, nil); err != nil {
		t.Fatal(err)
	}
	j := waitJob(t, a)
	if !j.Good || j.OK != 1 || len(book) != 2 || !strings.Contains(book[0], "Ada") || !strings.Contains(book[0], "mio") || strings.Contains(book[1], "Bo") || a.fix["qrz"] != 0 {
		t.Fatal(j, book, a.fix)
	}
}

func dump(t *testing.T, p string) (map[string]map[string]any, int) {
	db, tab, _, err := mainOpen(p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rows, _ := db.Query(`SELECT * FROM "` + tab + `"`)
	defer rows.Close()
	cols, _ := rows.Columns()
	out := map[string]map[string]any{}
	for rows.Next() {
		v, q := make([]any, len(cols)), make([]any, len(cols))
		for i := range v {
			q[i] = &v[i]
		}
		rows.Scan(q...)
		m := map[string]any{}
		for i, c := range cols {
			m[c] = v[i]
		}
		if id, ok := m["qsoid"].(string); ok {
			out[id] = m
		} else {
			out[strconv.FormatInt(m["pk"].(int64), 10)] = m
		}
	}
	return out, len(cols)
}

// Prova su una COPIA del log vero.
func TestVeroCompleta(t *testing.T) {
	dir := os.Getenv("LOGVERO")
	if dir == "" {
		t.Skip()
	}
	a := testApp(t)
	src := filepath.Join(dir, "MacLoggerDX.sql")
	a.set.MLDXPath = filepath.Join(a.dir, "copia.sql")
	if err := copyFile(src, a.set.MLDXPath); err != nil {
		t.Fatal(err)
	}
	a.read("mldx")
	t.Logf("solo MacLoggerDX: %v", a.fix)
	for s, pat := range map[string]string{"qrz": "QRZ*", "lotw": "LoTW*", "eqsl": "eQSL*"} {
		var all []Fields
		m, _ := filepath.Glob(filepath.Join(dir, "adif_confirmations/reports", pat))
		for _, p := range m {
			f, _ := readADIFile(p)
			all = append(all, f...)
		}
		a.put(s, all, nil, 1)
	}
	a.rebuild()
	want := a.fix["mldx"]
	kinds := map[string]int{}
	for _, q := range a.qsos {
		for k := range a.gaps(q, "mldx") {
			kinds[k]++
		}
	}
	t.Logf("con i siti: %v, dati %v", a.fix, kinds)
	before, _ := dump(t, a.set.MLDXPath)
	j := &job{}
	ok, msg := a.completeMLDX(j, a.set)
	if !ok || j.OK != want {
		t.Fatal(msg)
	}
	after, _ := dump(t, a.set.MLDXPath)
	changed := 0
	for pk, b := range before {
		for c, v := range b {
			n := after[pk][c]
			if v == n {
				continue
			}
			changed++
			o, _ := v.(string)
			x, _ := n.(string)
			if c == "qsl_received" && strings.HasPrefix(x, o) {
				continue
			}
			if strings.TrimSpace(o) != "" {
				t.Fatalf("casella piena modificata: pk %s %s %v -> %v", pk, c, v, n)
			}
		}
	}
	if len(before) != len(after) || a.fix["mldx"] != 0 {
		t.Fatal(len(before), len(after), a.fix)
	}
	t.Log(msg, "caselle:", changed)
	// Un altro programma tiene bloccato il log: nessuna modifica.
	db, _ := sql.Open("sqlite", a.set.MLDXPath)
	defer db.Close()
	db.SetMaxOpenConns(1)
	db.Exec("BEGIN EXCLUSIVE")
	if _, err := fillMain(a.set.MLDXPath, func(*sql.Tx, string, string, map[string]bool) error { return nil }); err == nil {
		t.Fatal("doveva rifiutare")
	}
}
