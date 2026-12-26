package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const fakeMLDX = `#!/usr/bin/env python3
import sys,re,sqlite3,datetime as D
s=sys.stdin.read(); open(DIR+'/visto','a').write(s)
if WRITE:
    m=re.search(r'importADIF "(.*)"\n$',s,re.S); a=m[1].replace('\\"','"').replace('\\\\','\\')
    f={k.lower():a[p:p+int(n)] for k,n,p in ((x[1],x[2],x.end()) for x in re.finditer(r'<(\w+):(\d+)>',a))}
    t=D.datetime.strptime(f['qso_date']+f['time_on'],'%Y%m%d%H%M%S').replace(tzinfo=D.timezone.utc).timestamp()
    c=sqlite3.connect(DIR+'/m.sql'); c.execute("insert into qso_table_v008(call,band_tx,mode,qso_start,rst_sent,rst_received,first_name) values(?,?,?,?,?,?,?)",(f['call'],f['band'],f['mode'],t,f['rst_sent'],f['rst_rcvd'],f.get('name'))); c.commit()
`

func TestMLDXSend(t *testing.T) {
	py, err := exec.LookPath("python3")
	if err != nil || osName == "windows" {
		t.Skip()
	}
	mldxWait, mldxSettle = 1200*time.Millisecond, 0
	defer func(o string, r func() bool) { osascript, mldxRunning = o, r }(osascript, mldxRunning)
	mldxRunning = func() bool { return true }
	for _, write := range []string{"True", "False"} {
		a := testApp(t)
		db := filepath.Join(a.dir, "m.sql")
		if out, err := exec.Command(py, "-c", `import sqlite3,sys
c=sqlite3.connect(sys.argv[1]);c.execute("CREATE TABLE qso_table_v008(pk INTEGER PRIMARY KEY,call TEXT,band_tx TEXT,mode TEXT,qso_start REAL,rst_sent TEXT,rst_received TEXT,first_name TEXT)");c.commit()`, db).CombinedOutput(); err != nil {
			t.Fatal(string(out))
		}
		osascript = filepath.Join(a.dir, "osa")
		os.WriteFile(osascript, []byte(strings.NewReplacer("DIR", "'"+a.dir+"'", "WRITE", write).Replace(fakeMLDX)), 0o755)
		a.set.MLDXPath = db
		os.WriteFile(filepath.Join(a.dir, "import", "m.adi"), []byte(adifFile([]Fields{
			rec("x", "A1A", "20260101", "1001", "20m", "FT8", "name", `Jo "Bob" \ é`).F, rec("x", "B1B", "20260102", "1001", "20m", "CW").F, rec("x", "C1C", "20260103", "1001", "40m", "USB").F})), 0o600)
		a.read("mldx")
		a.read("file")
		if err := a.send("mldx", 0, nil); err != nil {
			t.Fatal(err)
		}
		j := waitJob(t, a)
		seen, _ := os.ReadFile(a.dir + "/visto")
		calls := strings.Count(string(seen), "importADIF")
		if write == "True" {
			if !j.Good || j.OK != 3 || calls != 3 || len(a.missingList("mldx")) != 0 || a.src["mldx"].recs[0].F["name"] != `Jo "Bob" \ é` {
				t.Fatal(j, calls, a.src["mldx"].recs[0].F)
			}
		} else if j.Good || calls != 1 || !strings.Contains(j.Msg, "Import ADIF") {
			t.Fatal(j, calls)
		}
	}
}
