package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"net"
	"net/http"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/logfile"
	"github.com/Faree2002/agent-huddle/internal/server"
	"github.com/Faree2002/agent-huddle/web"
)

// runHealthcheck is "huddle --healthcheck": what update-apply runs on a freshly installed version
// before keeping it. It opens and migrates the database exactly like the app, serves /api/health on
// a free loopback port and checks that Agent Huddle answers. It does not drain the spool or prune
// (srv.Run is not called): if the new version is rolled back, nothing written by it is lost. It
// never uses the configured port, so it works while another Agent Huddle is open.
func runHealthcheck() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	if err := cfg.EnsureDirs(); err != nil {
		return err
	}
	// huddle.log only (the healthcheck runs without a console); closed on return.
	lg := log.New(io.Discard, "", 0)
	if lw, err := logfile.Open(cfg.LogDir(), logfile.DefaultMaxSize, logfile.DefaultKeep); err == nil {
		defer lw.Close()
		lg = log.New(lw, "", log.LstdFlags)
	}
	st, err := openStore(cfg, lg)
	if err != nil {
		lg.Printf("healthcheck: base de datos: %v", err)
		return err
	}
	defer st.Close()
	static, err := fs.Sub(web.Files, ".")
	if err != nil {
		return err
	}
	// The real token: ingestion stays closed to anyone without it, even on this temporary port.
	token, err := cfg.Token(true)
	if err != nil {
		return err
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	cfg.Port = ln.Addr().(*net.TCPAddr).Port // in memory only: the Host check expects this port
	srv := server.New(cfg, st, token, static, version, log.New(io.Discard, "", 0))
	hs := &http.Server{Handler: srv.Handler(), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = hs.Serve(ln) }()
	defer hs.Close()
	if err := checkHealth("http://" + ln.Addr().String()); err != nil {
		lg.Printf("healthcheck: %v", err)
		return err
	}
	lg.Printf("healthcheck: Agent Huddle %s responde bien (esquema %d)", version, st.SchemaVersion())
	return nil
}

// checkHealth asks base/api/health and accepts only Agent Huddle's own answer.
func checkHealth(base string) error {
	client := &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{Proxy: nil}}
	resp, err := client.Get(base + "/api/health")
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("/api/health respondió %s", resp.Status)
	}
	var h struct {
		OK  bool   `json:"ok"`
		App string `json:"app"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<16)).Decode(&h); err != nil {
		return fmt.Errorf("/api/health: %w", err)
	}
	if !h.OK || h.App != "agent-huddle" {
		return errors.New(`/api/health no respondió "app":"agent-huddle"`)
	}
	return nil
}
