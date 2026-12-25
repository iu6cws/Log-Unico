package main

import (
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Fields è un record ADIF con i nomi dei campi in minuscolo.
type Fields map[string]string

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' }

// parseADIF legge un testo ADIF. Le lunghezze sono in byte UTF-8; se non cadono sul
// campo seguente (programmi che contano i caratteri) il valore arriva al prossimo "<".
// I commenti "// ..." che LoTW aggiunge dopo i valori vengono ignorati.
func parseADIF(text string) []Fields {
	r, _ := parseADIFPos(text)
	return r
}

// parseADIFPos restituisce anche la posizione di ogni <EOR>, per aggiungere campi senza riscrivere il record.
func parseADIFPos(text string) ([]Fields, []int) {
	var pos []int
	b := []byte(text)
	n := len(b)
	var recs []Fields
	cur := Fields{}
	i := 0
	for i < n {
		if b[i] != '<' {
			i++
			continue
		}
		j := i + 1
		for j < n && b[j] != '>' {
			j++
		}
		if j >= n {
			break
		}
		parts := strings.Split(string(b[i+1:j]), ":")
		name := strings.ToLower(strings.TrimSpace(parts[0]))
		tag := i
		i = j + 1
		if name == "eor" {
			if len(cur) > 0 {
				pos = append(pos, tag)
				recs = append(recs, cur)
			}
			cur = Fields{}
			continue
		}
		if name == "eoh" {
			cur = Fields{}
			continue
		}
		if len(parts) < 2 {
			continue
		}
		l, err := strconv.Atoi(strings.TrimSpace(parts[1]))
		if err != nil || l < 0 {
			continue
		}
		end := n
		if l < n-i {
			end = i + l
		}
		k := end
		for k < n && isSpace(b[k]) {
			k++
		}
		comment := k > end && k+1 < n && b[k] == '/' && b[k+1] == '/'
		if k < n && b[k] != '<' && !comment {
			m := i
			for m < n && b[m] != '<' {
				m++
			}
			end = m
			for end > i && isSpace(b[end-1]) {
				end--
			}
		} else {
			for end < n && b[end]&0xC0 == 0x80 {
				end++
			}
		}
		cur[name] = strings.TrimSpace(string(b[i:end]))
		i = end
	}
	if cur["call"] != "" && cur["qso_date"] != "" {
		recs = append(recs, cur)
		pos = append(pos, n)
	}
	return recs, pos
}

var firstFields = []string{"call", "qso_date", "time_on", "qso_date_off", "time_off", "band", "freq", "band_rx", "freq_rx",
	"mode", "submode", "rst_sent", "rst_rcvd", "station_callsign", "operator", "my_gridsquare", "gridsquare", "name", "qth", "country", "dxcc"}

func adifRecord(f Fields) string {
	var sb strings.Builder
	put := func(k string) {
		if v := f[k]; v != "" {
			sb.WriteString("<" + strings.ToUpper(k) + ":" + strconv.Itoa(len(v)) + ">" + v + " ")
		}
	}
	done := map[string]bool{}
	for _, k := range firstFields {
		put(k)
		done[k] = true
	}
	var keys []string
	for k := range f {
		if !done[k] {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		put(k)
	}
	sb.WriteString("<EOR>")
	return sb.String()
}

func adifFile(recs []Fields) string {
	var sb strings.Builder
	now := time.Now().UTC()
	fmt.Fprintf(&sb, "Log Unico - %d QSO\n", len(recs))
	for _, h := range [][2]string{{"ADIF_VER", "3.1.4"}, {"PROGRAMID", "LogUnico"}, {"PROGRAMVERSION", appVersion},
		{"CREATED_TIMESTAMP", now.Format("20060102 150405")}} {
		fmt.Fprintf(&sb, "<%s:%d>%s\n", h[0], len(h[1]), h[1])
	}
	sb.WriteString("<EOH>\n\n")
	for _, r := range recs {
		sb.WriteString(adifRecord(r))
		sb.WriteByte('\n')
	}
	return sb.String()
}

// ---------- bande e modi ----------

type bandDef struct {
	lo, hi float64
	name   string
}

var bands = []bandDef{{0.1357, 0.1378, "2190m"}, {0.472, 0.479, "630m"}, {1.8, 2, "160m"}, {3.5, 4, "80m"}, {5, 5.5, "60m"},
	{7, 7.3, "40m"}, {10.1, 10.15, "30m"}, {14, 14.35, "20m"}, {18.068, 18.168, "17m"}, {21, 21.45, "15m"}, {24.89, 24.99, "12m"},
	{28, 29.7, "10m"}, {50, 54, "6m"}, {70, 71, "4m"}, {144, 148, "2m"}, {222, 225, "1.25m"}, {420, 450, "70cm"},
	{902, 928, "33cm"}, {1240, 1300, "23cm"}, {2300, 2450, "13cm"}, {10000, 10500, "3cm"}}

func bandFor(mhz float64) string {
	for _, b := range bands {
		if mhz >= b.lo && mhz <= b.hi {
			return b.name
		}
	}
	return ""
}

func validBand(s string) bool {
	for _, b := range bands {
		if b.name == s {
			return true
		}
	}
	return false
}

// Submodi che molti programmi scrivono nel campo MODE.
var modeOfSub = map[string][2]string{"USB": {"SSB", "USB"}, "LSB": {"SSB", "LSB"}, "UCW": {"CW", ""}, "LCW": {"CW", ""},
	"FT4": {"MFSK", "FT4"}, "FT2": {"MFSK", "FT2"}, "JS8": {"MFSK", "JS8"}, "FST4": {"MFSK", "FST4"}, "Q65": {"MFSK", "Q65"},
	"PSK31": {"PSK", "PSK31"}, "PSK63": {"PSK", "PSK63"}, "PSK125": {"PSK", "PSK125"}, "QPSK31": {"PSK", "QPSK31"},
	"FSK31": {"PSK", "FSK31"}, "BPSK31": {"PSK", "PSK31"}, "C4FM": {"DIGITALVOICE", "C4FM"}, "DMR": {"DIGITALVOICE", "DMR"},
	"DSTAR": {"DIGITALVOICE", "DSTAR"}, "NFM": {"FM", ""}, "WFM": {"FM", ""}}

func normMode(mode, sub string) (string, string) {
	mode = strings.ToUpper(strings.TrimSpace(mode))
	sub = strings.ToUpper(strings.TrimSpace(sub))
	if m, ok := modeOfSub[mode]; ok {
		if sub == "" {
			sub = m[1]
		}
		return m[0], sub
	}
	if mode == "" && sub != "" {
		if m, ok := modeOfSub[sub]; ok {
			return m[0], m[1]
		}
	}
	return mode, sub
}

func shownMode(f Fields) string {
	if f["submode"] != "" && f["mode"] != "SSB" {
		return f["submode"]
	}
	return f["mode"]
}

func modeClass(m string) string {
	switch m {
	case "CW":
		return "CW"
	case "SSB", "AM", "FM", "DIGITALVOICE", "PHONE", "VOICE":
		return "PH"
	case "":
		return ""
	}
	return "DG"
}

// sameMode: stesso modo, oppure uno dei due è generico (DATA, MFSK senza submodo...).
func sameMode(a, b Fields) bool {
	ma, mb := shownMode(a), shownMode(b)
	if ma == mb || ma == "" || mb == "" {
		return true
	}
	ca, cb := modeClass(a["mode"]), modeClass(b["mode"])
	if ca != cb {
		return false
	}
	if ca != "DG" {
		return true
	}
	generic := func(x, y Fields) bool {
		m := shownMode(x)
		return m == "DATA" || m == "DIGI" || m == "DIGITAL" || (x["submode"] == "" && m == y["mode"])
	}
	return generic(a, b) || generic(b, a) || (a["mode"] == "PSK" && b["mode"] == "PSK")
}

func digits(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return s != ""
}

// normalize pulisce un record e ne calcola l'orario UTC. ok=false se manca l'essenziale.
func normalize(f Fields) (int64, bool) {
	f["call"] = strings.ToUpper(strings.TrimSpace(f["call"]))
	t := strings.TrimSpace(f["time_on"])
	if len(t) == 4 {
		t += "00"
	}
	d := strings.TrimSpace(f["qso_date"])
	if f["call"] == "" || len(d) != 8 || len(t) != 6 || !digits(d) || !digits(t) {
		return 0, false
	}
	when, err := time.Parse("20060102150405", d+t)
	if err != nil {
		return 0, false
	}
	f["qso_date"], f["time_on"] = d, t
	b := strings.ToLower(strings.TrimSpace(f["band"]))
	if !validBand(b) {
		mhz, _ := strconv.ParseFloat(f["freq"], 64)
		b = bandFor(mhz)
	}
	if b == "" {
		delete(f, "band")
	} else {
		f["band"] = b
	}
	if x := strings.ToLower(f["band_rx"]); validBand(x) && x != b {
		f["band_rx"] = x
	} else {
		delete(f, "band_rx")
	}
	f["mode"], f["submode"] = normMode(f["mode"], f["submode"])
	return when.Unix(), true
}
