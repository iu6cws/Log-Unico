package main

import (
	"math"
	"sort"
	"strconv"
	"strings"
)

// Sorgenti, in ordine di precedenza: a parità di campo vince la prima.
var srcOrder = []string{"mldx", "wsjtx", "udp", "file", "qrz", "lotw", "eqsl"}
var srcName = map[string]string{"mldx": mainLog, "wsjtx": "WSJT-X", "udp": "UDP", "file": "File ADIF", "qrz": "QRZ", "lotw": "LoTW", "eqsl": "eQSL"}

type Rec struct {
	F    Fields
	PK   int64 // riga nel database del log principale
	L4   bool  // record di Log4OM
	NoC  bool  // Log4OM: senza elenco delle conferme, non si può completare
	Src  string
	T    int64
	Weak bool // nato da un'importazione eQSL: ora, frequenza e RST sono del corrispondente
}

type QSO struct {
	ConfL string // conferma LoTW certa (data), da LoTW o da MacLoggerDX
	ConfE bool   // conferma eQSL certa, da eQSL o da MacLoggerDX
	F     Fields
	T     int64
	Src   map[string]int  // quanti record per sorgente
	First map[string]*Rec // il record migliore di ogni sorgente
	Weak  bool
	Check bool // c'è un QSO molto vicino, non unito
}

func (q *QSO) key() string {
	return q.F["call"] + "|" + q.F["qso_date"] + "|" + q.F["time_on"][:4] + "|" + q.F["band"] + "|" + shownMode(q.F)
}

// ownLog: presente in un tuo log, non solo in una cartolina altrui.
func (q *QSO) ownLog() bool {
	for s := range q.Src {
		if s != "eqsl" {
			return !q.Weak
		}
	}
	return false
}

// Frequenze "di centro banda" che MacLoggerDX assegna ai QSO importati senza FREQ.
var genericFreq = map[string]float64{"80m": 3.6, "40m": 7.04, "30m": 10.14, "20m": 14.1, "17m": 18.11, "15m": 21.15, "12m": 24.93, "10m": 28.2, "6m": 50.1}

func isGeneric(f Fields) bool {
	v, err := strconv.ParseFloat(f["freq"], 64)
	g, ok := genericFreq[f["band"]]
	return err == nil && ok && math.Abs(v-g) < 0.00005
}

func newRec(f Fields, src string) (*Rec, bool) {
	t, ok := normalize(f)
	if !ok {
		return nil, false
	}
	r := &Rec{F: f, Src: src, T: t}
	r.PK, _ = strconv.ParseInt(f["_pk"], 10, 64)
	r.L4, r.NoC = f["_l4"] != "", f["_noconf"] != ""
	for _, k := range []string{"_pk", "_l4", "_noconf"} {
		delete(f, k)
	}
	switch src {
	case "eqsl":
		r.Weak = true
	case "lotw":
	default:
		if f["app_logunico_da_eqsl"] == "Y" {
			r.Weak = true
			break
		}
		// Firma dell'importazione eQSL: manca il rapporto ricevuto e la frequenza è generica.
		if !r.L4 && f["rst_rcvd"] == "" && f["rst_sent"] != "" && isGeneric(f) {
			r.Weak = true
			f["app_logunico_da_eqsl"] = "Y"
			f["rst_rcvd"] = f["rst_sent"] // il loro RST_SENT è il rapporto che hai ricevuto tu
			delete(f, "rst_sent")
			delete(f, "freq")
			delete(f, "freq_rx")
		}
	}
	return r, true
}

func srcRank(s string) int {
	for i, x := range srcOrder {
		if x == s {
			return i
		}
	}
	return len(srcOrder)
}

func absI(x int64) int64 {
	if x < 0 {
		return -x
	}
	return x
}

const weakTolerance = 30 * 60

// merge unisce i record: stesso nominativo, banda e modo compatibile, orario entro la
// tolleranza. Per eQSL (ora scritta dal corrispondente) la tolleranza è 30 minuti.
func merge(recs []*Rec, tolMin int) []*QSO {
	tol := int64(tolMin) * 60
	sorted := append([]*Rec(nil), recs...)
	sort.SliceStable(sorted, func(i, j int) bool {
		a, b := sorted[i], sorted[j]
		if a.Weak != b.Weak {
			return !a.Weak
		}
		if ra, rb := srcRank(a.Src), srcRank(b.Src); ra != rb {
			return ra < rb
		}
		return a.T < b.T
	})
	var out []*QSO
	idx := map[string][]*QSO{}
	for _, r := range sorted {
		k := r.F["call"] + "|" + r.F["band"]
		var best *QSO
		bestD := int64(math.MaxInt64)
		lim := tol
		if r.Weak && lim < weakTolerance {
			lim = weakTolerance
		}
		for _, q := range idx[k] {
			if d := absI(q.T - r.T); d <= lim && d < bestD && sameMode(q.F, r.F) {
				best, bestD = q, d
			}
		}
		if best == nil {
			f := Fields{}
			for a, b := range r.F {
				if b != "" {
					f[a] = b
				}
			}
			q := &QSO{F: f, T: r.T, Src: map[string]int{r.Src: 1}, First: map[string]*Rec{r.Src: r}, Weak: r.Weak}
			q.confirm(r)
			idx[k] = append(idx[k], q)
			out = append(out, q)
			continue
		}
		best.Src[r.Src]++
		if best.First[r.Src] == nil {
			best.First[r.Src] = r
		}
		best.confirm(r)
		fill(best.F, r)
	}
	for _, qs := range idx {
		for i := range qs {
			for j := i + 1; j < len(qs); j++ {
				if absI(qs[i].T-qs[j].T) <= weakTolerance {
					qs[i].Check, qs[j].Check = true, true
				}
			}
		}
	}
	for _, q := range out {
		var s []string
		for _, x := range srcOrder {
			if q.Src[x] > 0 {
				s = append(s, srcLabel(x))
			}
		}
		q.F["app_logunico_src"] = strings.Join(s, "+")
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].T > out[j].T })
	return out
}

// confirm: le note che QRZ tiene sulle conferme altrui non bastano.
func (q *QSO) confirm(r *Rec) {
	if (r.Src == "lotw" || r.Src == "mldx") && r.F["lotw_qsl_rcvd"] == "Y" && len(r.F["lotw_qslrdate"]) == 8 && q.ConfL == "" {
		q.ConfL = r.F["lotw_qslrdate"]
	}
	if (r.Src == "eqsl" || r.Src == "mldx") && r.F["eqsl_qsl_rcvd"] == "Y" {
		q.ConfE = true
	}
}

func isFlag(k string) bool {
	return strings.HasSuffix(k, "qsl_rcvd") || strings.HasSuffix(k, "qsl_sent") || strings.HasSuffix(k, "upload_status")
}

func fill(dst Fields, r *Rec) {
	oldMode := shownMode(dst)
	for k, v := range r.F {
		if v == "" || k == "app_logunico_da_eqsl" {
			continue
		}
		cur := dst[k]
		switch {
		case k == "mode" || k == "submode" || k == "qso_date" || k == "time_on" || k == "qso_date_off" || k == "time_off":
			// modo gestito sotto; ora e data restano quelle del record migliore
		case isFlag(k):
			if cur == "" || strings.EqualFold(v, "Y") {
				dst[k] = strings.ToUpper(v)
			}
		case k == "gridsquare":
			if cur == "" || (len(v) > len(cur) && strings.EqualFold(v[:len(cur)], cur)) {
				dst[k] = v
			}
		case k == "freq":
			if cur == "" || (isGeneric(dst) && !isGeneric(r.F)) {
				dst[k] = v
			}
		case k == "app_qrzlog_status":
			if cur == "" || v == "C" {
				dst[k] = v
			}
		default:
			if cur == "" {
				dst[k] = v
			}
		}
	}
	// "DATA" o "MFSK" senza submodo: prendi il modo preciso dell'altra sorgente.
	if m := shownMode(r.F); m != "" && m != oldMode && modeClass(r.F["mode"]) != "PH" {
		if oldMode == "" || oldMode == "DATA" || oldMode == "DIGI" || oldMode == "DIGITAL" ||
			(dst["submode"] == "" && dst["mode"] == r.F["mode"] && r.F["submode"] != "") {
			dst["mode"], dst["submode"] = r.F["mode"], r.F["submode"]
		}
	}
}
