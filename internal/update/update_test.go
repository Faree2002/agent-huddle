package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestCompare(t *testing.T) {
	order := []string{"0.4.0", "0.5.0-rc1", "0.5.0-rc2", "0.5.0-rc10", "0.5.0", "0.5.1", "0.10.0", "1.0.0"}
	for i := range order {
		for j := range order {
			a, _ := Parse(order[i])
			b, _ := Parse(order[j])
			want := sign(i - j)
			if got := Compare(a, b); got != want {
				t.Errorf("Compare(%s, %s) = %d, want %d", order[i], order[j], got, want)
			}
		}
	}
	if _, ok := Parse("v1.2"); ok {
		t.Error("v1.2 parsed")
	}
}

// fakeGitHub serves a release list and the files of each release.
func fakeGitHub(t *testing.T, installer []byte, sum string, releases []map[string]any) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	var srv *httptest.Server
	mux.HandleFunc("/repos/"+Repo+"/releases", func(w http.ResponseWriter, r *http.Request) {
		for _, rel := range releases {
			tag := rel["tag_name"].(string)
			v := tag[1:]
			rel["assets"] = []map[string]string{
				{"name": "AgentHuddle-Setup-" + v + ".exe", "browser_download_url": srv.URL + "/dl/" + tag + "/setup.exe"},
				{"name": "SHA256SUMS.txt", "browser_download_url": srv.URL + "/dl/" + tag + "/sums"},
			}
		}
		json.NewEncoder(w).Encode(releases)
	})
	mux.HandleFunc("/dl/", func(w http.ResponseWriter, r *http.Request) {
		if filepath.Base(r.URL.Path) == "sums" {
			tag := filepath.Base(filepath.Dir(r.URL.Path))
			fmt.Fprintf(w, "%s  AgentHuddle-Setup-%s.exe\n", sum, tag[1:])
			return
		}
		w.Write(installer)
	})
	srv = httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

func TestLatestAndDownload(t *testing.T) {
	payload := []byte("MZ fake installer")
	h := sha256.Sum256(payload)
	rels := []map[string]any{
		{"tag_name": "v0.6.0-rc1", "prerelease": true},
		{"tag_name": "v0.5.0", "prerelease": false},
		{"tag_name": "v0.5.0-rc2", "prerelease": true},
		{"tag_name": "v0.7.0", "draft": true},
	}
	srv := fakeGitHub(t, payload, hex.EncodeToString(h[:]), rels)
	c := &Client{API: srv.URL}
	ctx := context.Background()

	cases := map[string]string{"0.5.0-rc2": "0.6.0-rc1", "0.4.0": "0.5.0", "0.5.0": "", "0.6.0-rc1": ""}
	for cur, want := range cases {
		r, err := c.Latest(ctx, cur)
		if err != nil {
			t.Fatalf("%s: %v", cur, err)
		}
		got := ""
		if r != nil {
			got = r.Version
		}
		if got != want {
			t.Errorf("Latest(%s) = %q, want %q", cur, got, want)
		}
	}
	if _, err := c.Latest(ctx, "0.4.0-dev"); !errors.Is(err, ErrDevBuild) {
		t.Errorf("dev build: %v", err)
	}

	r, _ := c.Latest(ctx, "0.4.0")
	dir := t.TempDir()
	path, err := c.Download(ctx, r, dir)
	if err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(path); string(b) != string(payload) || filepath.Base(path) != "AgentHuddle-Setup-0.5.0.exe" {
		t.Fatalf("downloaded %s: %q", path, b)
	}
}

func TestDownloadRejectsBadChecksum(t *testing.T) {
	srv := fakeGitHub(t, []byte("tampered"), "0000000000000000000000000000000000000000000000000000000000000000",
		[]map[string]any{{"tag_name": "v9.0.0"}})
	c := &Client{API: srv.URL}
	r, err := c.Latest(context.Background(), "0.5.0")
	if err != nil || r == nil {
		t.Fatal(r, err)
	}
	dir := t.TempDir()
	if _, err := c.Download(context.Background(), r, dir); !errors.Is(err, ErrChecksum) {
		t.Fatalf("want checksum error, got %v", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("left files behind: %v", ents)
	}
}
