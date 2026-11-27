package server

import (
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/store"
	"github.com/Faree2002/agent-huddle/web"
)

// Manual browser harness: serves the real UI and handler, but makes every request look like it
// comes from another device on the LAN. Run with:
//
//	HUDDLE_HARNESS=127.0.0.1:7392 AGENT_HUDDLE_HOME=<data dir> go test ./internal/server -run LANHarness -timeout 0
func TestLANHarness(t *testing.T) {
	addr := os.Getenv("HUDDLE_HARNESS")
	if addr == "" {
		t.Skip("manual harness")
	}
	cfg, err := config.Load()
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(addr)
	cfg.Port, _ = net.LookupPort("tcp", port)
	st, err := store.Open(cfg.DBPath(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	s := New(cfg, st, "tok", web.Files, "harness", log.New(io.Discard, "", 0))
	if s.LAN, err = LoadLAN(cfg.DataDir); err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	srv := &http.Server{Addr: addr, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		r.RemoteAddr = "192.168.1.50:50000"
		h.ServeHTTP(w, r)
	})}
	go func() { time.Sleep(60 * time.Second); srv.Close() }()
	_ = srv.ListenAndServe()
}
