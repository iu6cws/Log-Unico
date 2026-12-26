package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Le prove controllano i testi in italiano, qualunque sia la lingua del computer.
func TestMain(m *testing.M) {
	if fakeMain() {
		return
	}
	sysLang = func() string { return "it-IT" }
	os.Exit(m.Run())
}

// Ogni coppia di testi deve avere gli stessi segnaposto, nello stesso ordine.
func TestTranslations(t *testing.T) {
	files, _ := filepath.Glob("*.go")
	verb := regexp.MustCompile(`%\w`)
	n := 0
	for _, f := range files {
		tree, err := parser.ParseFile(token.NewFileSet(), f, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(tree, func(x ast.Node) bool {
			c, ok := x.(*ast.CallExpr)
			if !ok {
				return true
			}
			if id, ok := c.Fun.(*ast.Ident); !ok || id.Name != "tr" || len(c.Args) != 2 {
				return true
			}
			var s [2]string
			for i, a := range c.Args {
				if l, ok := a.(*ast.BasicLit); ok {
					s[i], _ = strconv.Unquote(l.Value)
				}
			}
			if s[0] == "" || s[1] == "" || s[0] == s[1] || strings.Join(verb.FindAllString(s[0], -1), "") != strings.Join(verb.FindAllString(s[1], -1), "") {
				t.Errorf("%s: %q / %q", f, s[0], s[1])
			}
			n++
			return true
		})
	}
	if n < 150 {
		t.Errorf("solo %d testi tradotti", n)
	}
}

func TestLanguage(t *testing.T) {
	t.Cleanup(func() { english.Store(false) })
	a := newApp(t.TempDir())
	a.token, a.host = "x", "example.com"
	page := func() string {
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, httptest.NewRequest("GET", "/?t=x", nil))
		b, _ := io.ReadAll(w.Body)
		return string(b[:min(len(b), 200)])
	}
	for _, l := range []string{"it", "en"} {
		setLang(l)
		if langCode() != l || !strings.Contains(page(), `<html lang="`+l+`"`) {
			t.Errorf("%s: %s", l, page())
		}
	}
	if _, _, err := a.writeFinal(true); err == nil || !strings.HasPrefix(err.Error(), "there are no QSOs") {
		t.Error(err)
	}
	if setLang("xx"); langCode() == "" {
		t.Error("lingua sconosciuta")
	}
}
