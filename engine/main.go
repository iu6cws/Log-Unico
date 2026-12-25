package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
)

const appVersion = "1.3.0"

//go:embed web
var webFS embed.FS

func main() {
	data := flag.String("data", "~/Library/Application Support/LogUnico", "cartella dati")
	child := flag.Bool("child", false, "termina quando si chiude lo standard input")
	flag.Parse()
	dir := expand(*data)
	if err := os.MkdirAll(filepath.Join(dir, "import"), 0o700); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	a := newApp(dir)
	b := make([]byte, 24)
	rand.Read(b)
	a.token = hex.EncodeToString(b)
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	a.host = ln.Addr().String()
	fmt.Printf("READY http://%s/?t=%s\n", a.host, a.token)
	if *child {
		go func() {
			io.Copy(io.Discard, os.Stdin)
			os.Exit(0)
		}()
	}
	a.startUDP()
	go func() {
		a.boot()
		a.syncLoop()
	}()
	http.Serve(ln, a.handler())
}
