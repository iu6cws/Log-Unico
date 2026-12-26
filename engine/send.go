package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

var errStopped = errors.New("fermato")

// ---------- QRZ ----------

func qrzSendable(f Fields) Fields {
	o := Fields{}
	for k, v := range f {
		if strings.HasPrefix(k, "app_") || strings.HasPrefix(k, "qrzcom_") || strings.HasPrefix(k, "clublog_") || strings.HasPrefix(k, "hrdlog_") {
			continue
		}
		o[k] = v
	}
	return o
}

// sendQRZ inserisce un QSO. Non usa mai REPLACE: i QSO già presenti non vengono toccati.
func sendQRZ(key string, f Fields) (id string, dup bool, err error) {
	r, err := qrzPost(url.Values{"KEY": {key}, "ACTION": {"INSERT"}, "ADIF": {adifRecord(qrzSendable(f))}})
	if err != nil {
		return "", false, err
	}
	if r["RESULT"] == "OK" {
		return r["LOGID"], false, nil
	}
	if strings.Contains(strings.ToLower(r["REASON"]), "duplicate") {
		return "", true, nil
	}
	return "", false, qrzError(r)
}

// ---------- LoTW (tramite TQSL) ----------

func findTQSL(custom string) string {
	c := tqslPaths()
	if custom != "" {
		c = []string{custom, filepath.Join(custom, "Contents/MacOS/tqsl"), filepath.Join(custom, "tqsl.exe")}
	}
	for _, p := range c {
		p = expand(p)
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

var stationRe = regexp.MustCompile(`<StationData\s+name="([^"]*)"`)

func tqslStations() []string {
	b, _ := os.ReadFile(expand(tqslData()))
	var out []string
	for _, m := range stationRe.FindAllStringSubmatch(string(b), -1) {
		out = append(out, strings.NewReplacer("&amp;", "&", "&quot;", `"`, "&apos;", "'", "&lt;", "<", "&gt;", ">").Replace(m[1]))
	}
	return out
}

var lotwKeys = []string{"call", "qso_date", "time_on", "band", "freq", "band_rx", "freq_rx", "mode", "submode", "prop_mode", "sat_name"}

func lotwSendable(f Fields) Fields {
	o := Fields{}
	for _, k := range lotwKeys {
		if f[k] != "" {
			o[k] = f[k]
		}
	}
	return o
}

// sendLoTW firma e carica con TQSL. "-a compliant" salta i QSO già caricati da questo computer.
func sendLoTW(ctx context.Context, tqsl, station string, recs []Fields, dir string) (string, error) {
	path := filepath.Join(dir, "per_LoTW.adi")
	var o []Fields
	for _, f := range recs {
		o = append(o, lotwSendable(f))
	}
	if err := os.WriteFile(path, []byte(adifFile(o)), 0o600); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, tqsl, "-a", "compliant", "-d", "-u", "-l", station, "-x", path)
	var buf bytes.Buffer
	cmd.Stderr, cmd.Stdout = &buf, &buf
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", errors.New(tr("TQSL interrotto: controlla su LoTW › Your Account › Your Activity se il file è arrivato", "TQSL was interrupted: check on LoTW › Your Account › Your Activity whether the file arrived"))
	}
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		return "", fmt.Errorf(tr("TQSL non parte: %v", "TQSL does not start: %v"), err)
	}
	switch code {
	case 0:
		return tr("file firmato e caricato su LoTW", "file signed and uploaded to LoTW"), nil
	case 8:
		return tr("TQSL li aveva già caricati tutti", "TQSL had already uploaded all of them"), nil
	case 9:
		return tr("file caricato; TQSL ha saltato i QSO già inviati o fuori dalle date del certificato", "file uploaded; TQSL skipped QSOs already sent or outside the certificate dates"), nil
	}
	why := map[int]string{1: tr("annullato", "cancelled"), 2: tr("LoTW ha rifiutato il file", "LoTW rejected the file"), 3: tr("risposta inattesa di LoTW", "unexpected reply from LoTW"), 4: tr("errore di TQSL", "TQSL error"), 5: tr("errore della libreria TQSL", "TQSL library error"),
		6: tr("TQSL non apre il file", "TQSL cannot open the file"), 7: tr("TQSL non può scrivere il file", "TQSL cannot write the file"), 10: tr("comando non accettato da TQSL", "command not accepted by TQSL"), 11: tr("nessun collegamento con LoTW", "no connection to LoTW")}[code]
	tail := strings.Join(strings.Fields(buf.String()), " ")
	if r := []rune(tail); len(r) > 300 {
		tail = "…" + string(r[len(r)-300:])
	}
	return "", fmt.Errorf(tr("LoTW: %s (codice %d) %s", "LoTW: %s (code %d) %s"), firstOf(why, tr("errore", "error")), code, tail)
}

// ---------- MacLoggerDX (AppleScript importADIF, un QSO alla volta) ----------

func asQuote(s string) string {
	s = strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\r", " ", "\n", " ").Replace(s)
	return `"` + s + `"`
}

var osascript = "/usr/bin/osascript"

var mldxRunning = func() bool {
	if runtime.GOOS != "darwin" {
		return l4Running()
	}
	return exec.Command("/usr/bin/pgrep", "-x", "MacLoggerDX").Run() == nil
}

func mldxSendable(f Fields) Fields {
	o := Fields{}
	for k, v := range f {
		if !strings.HasPrefix(k, "app_") && !strings.HasSuffix(k, "upload_status") && !strings.HasSuffix(k, "upload_date") {
			o[k] = v
		}
	}
	return o
}

// sendMain aggiunge un QSO al log principale tramite il programma stesso, mai scrivendo nel suo database.
func sendMain(f Fields, port int) error {
	if mainLog == "Log4OM" {
		return sendL4(f, port)
	}
	return sendMLDX(f)
}

// sendL4 usa il collegamento "UDP INBOUND, ADIF_MESSAGE" di Log4OM.
func sendL4(f Fields, port int) error {
	c, err := dialUDP("127.0.0.1", port)
	if err != nil {
		return err
	}
	defer c.Close()
	if _, err := c.Write([]byte(wsHeader + adifRecord(mldxSendable(f)))); err != nil {
		return errors.New(tr("Log4OM non riceve: controlla che sia aperto e che la porta sia giusta", "Log4OM is not receiving: check that it is open and that the port is right"))
	}
	return nil
}

// Intestazione che WSJT-X mette davanti al QSO.
const wsHeader = "\n<adif_ver:5>3.1.0\n<programid:8>LogUnico\n<EOH>\n"

func sendMLDX(f Fields) error {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, osascript, "-")
	cmd.Stdin = strings.NewReader("tell application \"MacLoggerDX\" to importADIF " + asQuote(adifRecord(mldxSendable(f))) + "\n")
	b, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return errors.New(tr("MacLoggerDX non risponde", "MacLoggerDX is not responding"))
	}
	if err != nil {
		if strings.Contains(string(b), "-1743") {
			return errors.New(tr("macOS non permette di comandare MacLoggerDX: Impostazioni di Sistema › Privacy e sicurezza › Automazione › Log Unico", "macOS does not allow control of MacLoggerDX: System Settings › Privacy & Security › Automation › Log Unico"))
		}
		return errors.New("MacLoggerDX: " + strings.TrimSpace(string(b)))
	}
	return nil
}

// ---------- UDP ----------

type wsWriter struct{ bytes.Buffer }

func (w *wsWriter) u32(v uint32) { binary.Write(w, binary.BigEndian, v) }
func (w *wsWriter) u64(v uint64) { binary.Write(w, binary.BigEndian, v) }
func (w *wsWriter) str(s string) { w.u32(uint32(len(s))); w.WriteString(s) }
func (w *wsWriter) date(d, t string) {
	if len(t) == 4 {
		t += "00"
	}
	x, _ := time.Parse("20060102150405", d+t)
	u := x.Unix()
	day := u / 86400
	w.u64(uint64(day + julianEpoch))
	w.u32(uint32(u-day*86400) * 1000)
	w.WriteByte(1) // UTC
}

func wsHead(kind uint32) *wsWriter {
	w := &wsWriter{}
	w.u32(0xADBCCBDA)
	w.u32(2)
	w.u32(kind)
	w.str("LogUnico")
	return w
}

// udpPacket: "wsjtx5" = QSO Logged, "wsjtx12" = Logged ADIF, "adif" = testo ADIF.
func udpPacket(format string, f Fields) []byte {
	clean := mldxSendable(f)
	switch format {
	case "wsjtx5":
		w := wsHead(5)
		d, t := firstOf(f["qso_date_off"], f["qso_date"]), firstOf(f["time_off"], f["time_on"])
		w.date(d, t)
		w.str(f["call"])
		w.str(f["gridsquare"])
		mhz, _ := strconv.ParseFloat(f["freq"], 64)
		if mhz == 0 {
			mhz = genericFreq[f["band"]]
		}
		w.u64(uint64(mhz*1e6 + 0.5))
		for _, s := range []string{shownMode(f), f["rst_sent"], f["rst_rcvd"], f["tx_pwr"], f["comment"], f["name"]} {
			w.str(s)
		}
		w.date(f["qso_date"], f["time_on"])
		for _, s := range []string{firstOf(f["operator"], f["station_callsign"]), f["station_callsign"], f["my_gridsquare"], f["stx_string"], f["srx_string"], ""} {
			w.str(s)
		}
		return w.Bytes()
	case "wsjtx12":
		w := wsHead(12)
		w.str(wsHeader + adifRecord(clean))
		return w.Bytes()
	}
	return []byte(adifRecord(clean))
}

func dialUDP(host string, port int) (net.Conn, error) {
	if port < 1 || port > 65535 {
		return nil, errors.New(tr("porta UDP non valida", "invalid UDP port"))
	}
	if ip := groupIP(host); ip != nil {
		return dialGroup(ip, port)
	}
	c, err := net.Dial("udp4", net.JoinHostPort(strings.TrimSpace(host), strconv.Itoa(port)))
	if err != nil {
		return nil, fmt.Errorf(tr("UDP: indirizzo non valido (%s:%d)", "UDP: invalid address (%s:%d)"), host, port)
	}
	return c, nil
}
