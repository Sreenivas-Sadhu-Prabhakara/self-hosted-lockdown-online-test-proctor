// Command self-hosted-lockdown-online-test-proctor is a small test engine a
// coaching or review centre runs on its own computer. It delivers a timed,
// objective paper to candidates' browsers in fullscreen, logs every tab switch,
// focus loss, fullscreen exit and blocked copy or paste, takes optional webcam
// snapshots, scores the paper, and writes an integrity report per candidate
// that flags sessions for a person to review.
//
// It is one binary with no dependencies outside the Go standard library and
// makes no outbound network connection of any kind. Everything — papers,
// answers, logs and images — stays in one data file and one folder beside it.
package main

import (
	"embed"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"time"
)

//go:embed web
var webFiles embed.FS

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "address to listen on; use 0.0.0.0:8080 to let candidates on your network connect")
	data := flag.String("data", "./self-hosted-lockdown-online-test-proctor-data.json", "path to the local data file")
	cert := flag.String("tls-cert", "", "TLS certificate file (PEM); with -tls-key, serves HTTPS, which browsers need before they allow the webcam")
	key := flag.String("tls-key", "", "TLS private key file (PEM)")
	flag.Parse()
	if (*cert == "") != (*key == "") {
		log.Fatal("self-hosted-lockdown-online-test-proctor: give both -tls-cert and -tls-key, or neither")
	}
	if err := run(*addr, *data, *cert, *key); err != nil {
		log.Fatalf("self-hosted-lockdown-online-test-proctor: %v", err)
	}
}

func run(addr, data, cert, key string) error {
	store, err := OpenStore(data)
	if err != nil {
		return err
	}
	ui, err := fs.Sub(webFiles, "web")
	if err != nil {
		return fmt.Errorf("could not open the embedded interface: %w", err)
	}
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("could not listen on %s: %w", addr, err)
	}
	tls := cert != ""
	server := &http.Server{
		Handler:           NewServer(store, ui, tls),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}
	scheme := "http"
	if tls {
		scheme = "https"
	}
	var proctorKey string
	store.Read(func(d *Data) { proctorKey = d.ProctorKey })
	base := scheme + "://" + listener.Addr().String()

	out := log.New(os.Stdout, "", 0)
	out.Printf("Self-hosted lockdown online-test proctor")
	out.Printf("  proctor   %s/#key=%s   (keep this key to yourself)", base, proctorKey)
	out.Printf("  candidates %s/take/", base)
	out.Printf("  data file %s", store.Path())
	if !tls {
		out.Printf("  note      plain http: browsers on other machines will refuse the webcam; see -tls-cert")
	}
	out.Printf("  offline   nothing is sent anywhere; stop with Ctrl-C")

	if tls {
		err = server.ServeTLS(listener, cert, key)
	} else {
		err = server.Serve(listener)
	}
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}
