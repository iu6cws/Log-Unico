package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// ---------- Log4OM 2 (Windows): database SQLite, tabella "Log" ----------
//
// Date "2023-03-04 14:37:00Z" in UTC, frequenze in kHz, conferme in qsoconfirmations: un elenco
// JSON con una voce per servizio (CT). S = inviata, R = ricevuta, SD e RD = date.

type l4Conf struct {
	CT string `json:"CT"`
	S  string `json:"S,omitempty"`
	R  string `json:"R,omitempty"`
	SV string `json:"SV,omitempty"`
	RV string `json:"RV,omitempty"`
	SD string `json:"SD,omitempty"`
	RD string `json:"RD,omitempty"`
}

var sqlitePathRe = regexp.MustCompile(`(?i)(?:[a-z]:|\\\\)[^"'<>|*?\r\n]*?\.(?:sqlite3?|db)\b`)

// l4Paths cerca i percorsi di database dentro la configurazione di Log4OM (config.json).
func l4Paths(conf []byte) []string {
	var out []string
	seen := map[string]bool{}
	for _, p := range sqlitePathRe.FindAllString(string(conf), -1) {
		unc := strings.HasPrefix(p, `\\\\`)
		for strings.Contains(p, `\\`) {
			p = strings.ReplaceAll(p, `\\`, `\`)
		}
		p = strings.ReplaceAll(p, "/", `\`)
		if unc {
			p = `\` + p
		}
		if k := strings.ToLower(p); !seen[k] {
			seen[k] = true
			out = append(out, p)
		}
	}
	return out
}

// l4Pick sceglie tra più database quello di Log4OM modificato per ultimo.
func l4Pick(paths []string) string {
	best, at := "", time.Time{}
	for _, p := range paths {
		st, err := os.Stat(p)
		if err != nil || st.IsDir() || !st.ModTime().After(at) {
			continue
		}
		if db, _, kind, err := mainOpen(p); err == nil {
			db.Close()
			if kind == kindL4 {
				best, at = p, st.ModTime()
			}
		}
	}
	return best
}

var l4Dates = []string{"2006-01-02 15:04:05Z", "2006-01-02 15:04:05", "2006-01-02T15:04:05Z", "2006-01-02T15:04:05", "2006-01-02 15:04:05.999999999Z",
	"2006-01-02 15:04:05.999999999", "2006-01-02T15:04:05.999999999Z", "2006-01-02 15:04"}

func l4Date(v any) (time.Time, bool) {
	switch x := v.(type) {
	case time.Time:
		return x.UTC(), x.Year() > 1900
	case string:
		for _, l := range l4Dates {
			if t, err := time.Parse(l, strings.TrimSpace(x)); err == nil {
				return t, t.Year() > 1900
			}
		}
	}
	return time.Time{}, false
}

func l4Day(s string) string {
	if t, ok := l4Date(s); ok {
		return t.Format("20060102")
	}
	return ""
}

// l4MHz: Log4OM scrive i kHz. Si accettano anche MHz e Hz se tornano con la banda del QSO.
func l4MHz(v float64, band string) string {
	if v <= 0 {
		return ""
	}
	for _, d := range []float64{1e3, 1, 1e6} {
		if b := bandFor(v / d); b != "" && (b == band || band == "") {
			return strconv.FormatFloat(v/d, 'f', -1, 64)
		}
	}
	return ""
}

func readL4(db *sql.DB, table string) ([]Fields, map[string]bool, error) {
	rows, err := db.Query(`SELECT * FROM "` + table + `" ORDER BY qsodate`)
	if err != nil {
		return nil, nil, errors.New("Log4OM: " + err.Error())
	}
	defer rows.Close()
	cols, _ := rows.Columns()
	has := map[string]bool{}
	for i := range cols {
		cols[i] = strings.ToLower(cols[i])
		has[cols[i]] = true
	}
	vals, ptr := make([]any, len(cols)), make([]any, len(cols))
	for i := range vals {
		ptr[i] = &vals[i]
	}
	var out []Fields
	for rows.Next() {
		if err := rows.Scan(ptr...); err != nil {
			return nil, nil, err
		}
		raw := map[string]any{}
		for i, c := range cols {
			raw[c] = vals[i]
		}
		str := func(names ...string) string {
			for _, n := range names {
				switch v := raw[n].(type) {
				case string:
					if v = strings.TrimSpace(v); v != "" {
						return v
					}
				case []byte:
					if s := strings.TrimSpace(string(v)); s != "" {
						return s
					}
				case int64:
					if v != 0 {
						return strconv.FormatInt(v, 10)
					}
				case float64:
					if v != 0 {
						return strconv.FormatFloat(v, 'f', -1, 64)
					}
				}
			}
			return ""
		}
		num := func(n string) float64 {
			x, _ := strconv.ParseFloat(strings.Replace(str(n), ",", ".", 1), 64)
			return x
		}
		on, ok := l4Date(raw["qsodate"])
		if !ok || str("callsign") == "" {
			continue
		}
		band := strings.ToLower(str("band"))
		f := Fields{"_pk": str("qsoid"), "_l4": "1", "call": str("callsign"), "qso_date": on.Format("20060102"), "time_on": on.Format("150405"),
			"band": band, "band_rx": strings.ToLower(str("bandrx")), "mode": str("mode"), "freq": l4MHz(num("freq"), band),
			"rst_sent": str("rstsent"), "rst_rcvd": str("rstrcvd"), "station_callsign": str("stationcallsign"), "operator": str("operator"),
			"my_gridsquare": str("mygridsquare", "mygrid"), "my_rig": str("myrig"), "gridsquare": str("gridsquare", "grid"), "name": str("name"),
			"qth": str("qth"), "country": str("country"), "dxcc": str("dxcc"), "cqz": str("cqzone", "cqz"), "ituz": str("ituzone", "ituz"),
			"cont": str("cont"), "cnty": str("cnty"), "email": str("email"), "web": str("web"), "qsl_via": str("qslvia"), "tx_pwr": str("txpwr"),
			"prop_mode": str("propmode"), "sat_name": str("satname"), "sat_mode": str("satmode"), "contest_id": str("contestid"),
			"srx": str("srx"), "srx_string": str("srxstring"), "stx": str("stx"), "stx_string": str("stxstring"), "comment": str("comment")}
		if x := l4MHz(num("freqrx"), f["band_rx"]); x != f["freq"] {
			f["freq_rx"] = x
		}
		if st := str("state"); len(st) <= 3 && st == strings.ToUpper(st) {
			f["state"] = st
		}
		if off, ok := l4Date(raw["qsoenddate"]); ok && !off.Before(on) {
			f["qso_date_off"], f["time_off"] = off.Format("20060102"), off.Format("150405")
		}
		l4Refs(f, str("contactreferences"), "")
		l4Refs(f, str("myreferences"), "my_")
		if conf, ok := l4Parse(str("qsoconfirmations")); ok {
			for _, c := range conf {
				l4Status(f, c)
			}
		} else {
			f["_noconf"] = "1"
		}
		out = append(out, f)
	}
	return out, has, rows.Err()
}

// l4Refs legge IOTA, SOTA, POTA e WWFF dai riferimenti: [{"AC":"IOTA","R":"EU-131",...}].
func l4Refs(f Fields, s, my string) {
	var refs []struct{ AC, R string }
	if s == "" || json.Unmarshal([]byte(s), &refs) != nil {
		return
	}
	for _, r := range refs {
		k := map[string]string{"IOTA": "iota", "SOTA": "sota_ref", "POTA": "pota_ref", "WWFF": "wwff_ref"}[strings.ToUpper(r.AC)]
		if k != "" && r.R != "" && f[my+k] == "" {
			f[my+k] = r.R
		}
	}
}

func l4Parse(s string) ([]l4Conf, bool) {
	var c []l4Conf
	err := json.Unmarshal([]byte(s), &c)
	return c, err == nil && len(c) > 0
}

func l4Status(f Fields, c l4Conf) {
	sent, rcvd := strings.EqualFold(c.S, "Yes"), strings.EqualFold(c.R, "Yes")
	set := func(on bool, flag, date, day string) {
		if on {
			f[flag], f[date] = "Y", l4Day(day)
		}
	}
	switch strings.ToUpper(c.CT) {
	case "QSL":
		set(sent, "qsl_sent", "qslsdate", c.SD)
		set(rcvd, "qsl_rcvd", "qslrdate", c.RD)
	case "LOTW":
		set(sent, "lotw_qsl_sent", "lotw_qslsdate", c.SD)
		set(rcvd, "lotw_qsl_rcvd", "lotw_qslrdate", c.RD)
	case "EQSL":
		set(sent, "eqsl_qsl_sent", "eqsl_qslsdate", c.SD)
		set(rcvd, "eqsl_qsl_rcvd", "eqsl_qslrdate", c.RD)
	case "QRZCOM":
		set(sent, "qrzcom_qso_upload_status", "qrzcom_qso_upload_date", c.SD)
	case "CLUBLOG":
		set(sent, "clublog_qso_upload_status", "clublog_qso_upload_date", c.SD)
	case "HRDLOG":
		set(sent, "hrdlog_qso_upload_status", "hrdlog_qso_upload_date", c.SD)
	}
}

// Colonne di testo di Log4OM che si possono riempire, solo se vuote.
var l4Cols = map[string]string{"gridsquare": "gridsquare", "name": "name", "qth": "qth", "email": "email", "rst_sent": "rstsent", "rst_rcvd": "rstrcvd",
	"qsl_via": "qslvia", "my_gridsquare": "mygridsquare", "station_callsign": "stationcallsign"}

// l4Confirm segna come ricevuta la conferma di un servizio e lascia identiche le altre voci.
// ok=false se la voce manca, è già confermata o ha un contenuto che non conosciamo.
func l4Confirm(s, service, day string) (string, bool) {
	var list []json.RawMessage
	if json.Unmarshal([]byte(s), &list) != nil {
		return "", false
	}
	for i, raw := range list {
		var c l4Conf
		d := json.NewDecoder(strings.NewReader(string(raw)))
		d.DisallowUnknownFields()
		if d.Decode(&c) != nil {
			continue
		}
		if !strings.EqualFold(c.CT, service) {
			continue
		}
		if !strings.EqualFold(c.R, "No") && !strings.EqualFold(c.R, "Requested") {
			return "", false
		}
		c.R, c.RV = "Yes", "Electronic"
		if t, err := time.Parse("20060102", day); err == nil {
			c.RD = t.Format("2006-01-02T15:04:05Z")
		}
		b, err := json.Marshal(c)
		if err != nil {
			return "", false
		}
		list[i] = b
		out, err := json.Marshal(list)
		return string(out), err == nil
	}
	return "", false
}

// l4Candidates raccoglie i database citati nella configurazione, senza le copie di sicurezza.
func l4Candidates(confDir string) []string {
	var out []string
	for _, n := range []string{"config.json", filepath.Join("user", "config.json")} {
		b, err := os.ReadFile(filepath.Join(confDir, n))
		if err != nil {
			continue
		}
		for _, p := range l4Paths(b) {
			if !strings.Contains(strings.ToLower(p), `\backup\`) {
				out = append(out, p)
			}
		}
	}
	return out
}
