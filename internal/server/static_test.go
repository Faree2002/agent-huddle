package server

import (
	"bytes"
	"compress/gzip"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Faree2002/agent-huddle/web"
)

func TestStaticGzipETagAndNoListing(t *testing.T) {
	st, err := newStaticFS(web.Files)
	if err != nil {
		t.Fatal(err)
	}
	get := func(p string, hdr map[string]string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", p, nil)
		for k, v := range hdr {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		st.ServeHTTP(w, r)
		return w
	}
	plain := get("/app.js", nil)
	if plain.Code != 200 || plain.Header().Get("Content-Encoding") != "" || !strings.Contains(plain.Header().Get("Content-Type"), "javascript") {
		t.Fatalf("plain: %d %v", plain.Code, plain.Header())
	}
	gz := get("/app.js", map[string]string{"Accept-Encoding": "br, gzip"})
	if gz.Header().Get("Content-Encoding") != "gzip" || gz.Body.Len() >= plain.Body.Len()/2 {
		t.Fatalf("gzip not applied: %d vs %d bytes", gz.Body.Len(), plain.Body.Len())
	}
	zr, err := gzip.NewReader(bytes.NewReader(gz.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	unz, _ := io.ReadAll(zr)
	if !bytes.Equal(unz, plain.Body.Bytes()) {
		t.Fatal("gzip body differs from original")
	}
	etag := plain.Header().Get("ETag")
	if nm := get("/app.js", map[string]string{"If-None-Match": etag}); nm.Code != http.StatusNotModified || nm.Body.Len() != 0 {
		t.Errorf("revalidation: %d", nm.Code)
	}
	if idx := get("/", nil); idx.Code != 200 || !strings.Contains(idx.Body.String(), "<title>Agent Huddle</title>") {
		t.Errorf("index: %d", idx.Code)
	}
	for _, p := range []string{"/i18n/", "/embed.go", "/nope.js"} {
		if w := get(p, nil); w.Code != http.StatusNotFound {
			t.Errorf("%s: %d, want 404", p, w.Code)
		}
	}
	if png := get("/icon-192.png", map[string]string{"Accept-Encoding": "gzip"}); png.Header().Get("Content-Encoding") != "" {
		t.Error("PNG should not be gzipped")
	}
}

func TestAPIResponsesAreGzipped(t *testing.T) {
	e := start(t)
	req, _ := http.NewRequest("GET", e.base+"/api/providers", nil)
	req.Header.Set("Accept-Encoding", "gzip")
	tr := &http.Transport{DisableCompression: true}
	resp, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("encoding %q", resp.Header.Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(zr)
	if !strings.Contains(string(b), `"claude-code"`) {
		t.Errorf("body: %.80s", b)
	}
}
