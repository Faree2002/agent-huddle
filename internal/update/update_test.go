package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/logfile"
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

// fake is a GitHub stand-in: a release list plus each release's installer, SHA256SUMS.txt and
// (when sign is set) SHA256SUMS.txt.minisig.
type fake struct {
	installer []byte
	sum       string              // hex SHA-256 written into SHA256SUMS.txt
	sign      func([]byte) []byte // nil: the release has no .minisig asset
	releases  []map[string]any    // tag_name, prerelease, draft
	slow      time.Duration       // delay before the installer body
	hits      map[string]int      // requests per path suffix
	srv       *httptest.Server
}

func (f *fake) sums(tag string) []byte {
	return []byte(fmt.Sprintf("%s  AgentHuddle-Setup-%s.exe\n%s  AgentHuddle-%s-windows-amd64.zip\n",
		f.sum, tag[1:], strings.Repeat("0", 64), tag[1:]))
}

func (f *fake) start(t *testing.T) *httptest.Server {
	t.Helper()
	f.hits = map[string]int{}
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/"+Repo+"/releases", func(w http.ResponseWriter, r *http.Request) {
		f.hits["releases"]++
		for _, rel := range f.releases {
			tag := rel["tag_name"].(string)
			assets := []map[string]string{
				{"name": "AgentHuddle-Setup-" + tag[1:] + ".exe", "browser_download_url": f.srv.URL + "/dl/" + tag + "/setup.exe"},
				{"name": "SHA256SUMS.txt", "browser_download_url": f.srv.URL + "/dl/" + tag + "/sums"},
			}
			if f.sign != nil {
				assets = append(assets, map[string]string{"name": "SHA256SUMS.txt.minisig", "browser_download_url": f.srv.URL + "/dl/" + tag + "/sig"})
			}
			rel["assets"] = assets
		}
		json.NewEncoder(w).Encode(f.releases)
	})
	mux.HandleFunc("/dl/", func(w http.ResponseWriter, r *http.Request) {
		tag := filepath.Base(filepath.Dir(r.URL.Path))
		base := filepath.Base(r.URL.Path)
		f.hits[base]++
		switch base {
		case "sums":
			w.Write(f.sums(tag))
		case "sig":
			w.Write(f.sign(f.sums(tag)))
		default:
			if f.slow > 0 {
				w.WriteHeader(http.StatusOK)
				w.(http.Flusher).Flush()
				select {
				case <-time.After(f.slow):
				case <-r.Context().Done():
					return
				}
			}
			w.Write(f.installer)
		}
	})
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f.srv
}

func hexSum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// testLog writes through the real rotated update.log, as the app does.
func testLog(t *testing.T) (*log.Logger, string) {
	t.Helper()
	dir := t.TempDir()
	w, err := logfile.OpenNamed(dir, "update.log", 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { w.Close() })
	return log.New(w, "", log.LstdFlags), filepath.Join(dir, "update.log")
}

func readLog(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestLatestAndDownload(t *testing.T) {
	payload := []byte("MZ fake installer")
	k := newTestKey(t)
	f := &fake{installer: payload, sum: hexSum(payload), sign: func(b []byte) []byte { return k.sign(b, "ED") },
		releases: []map[string]any{
			{"tag_name": "v0.6.0-rc1", "prerelease": true},
			{"tag_name": "v0.5.0", "prerelease": false},
			{"tag_name": "v0.5.0-rc2", "prerelease": true},
			{"tag_name": "v0.7.0", "draft": true},
		}}
	srv := f.start(t)
	lg, logPath := testLog(t)
	c := &Client{API: srv.URL, PublicKey: k.pub, Log: lg}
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
	if f.hits["sums"] != 1 || f.hits["sig"] != 1 {
		t.Errorf("SHA256SUMS.txt fetched %d times, signature %d times; want 1 and 1", f.hits["sums"], f.hits["sig"])
	}
	l := readLog(t, logPath)
	for _, want := range []string{"búsqueda", "0.5.0", "firma válida", "descarga", "verificada"} {
		if !strings.Contains(l, want) {
			t.Errorf("update.log lacks %q:\n%s", want, l)
		}
	}
}

func TestDownloadRejectsBadChecksum(t *testing.T) {
	k := newTestKey(t)
	f := &fake{installer: []byte("tampered"), sum: strings.Repeat("0", 64),
		sign: func(b []byte) []byte { return k.sign(b, "ED") }, releases: []map[string]any{{"tag_name": "v9.0.0"}}}
	srv := f.start(t)
	lg, logPath := testLog(t)
	c := &Client{API: srv.URL, PublicKey: k.pub, Log: lg}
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
	if l := readLog(t, logPath); !strings.Contains(l, "rechazada") || !strings.Contains(l, "SHA-256") {
		t.Errorf("update.log:\n%s", l)
	}
}

// S1: a SHA256SUMS.txt without a signature, with an invalid signature or signed with another key
// is not installed, and the reason is in update.log.
func TestDownloadRejectsUnsignedSums(t *testing.T) {
	k := newTestKey(t)
	other := newTestKey(t)
	payload := []byte("MZ real-looking installer")
	cases := []struct {
		name   string
		sign   func([]byte) []byte
		key    *PublicKey
		want   error
		reason string
	}{
		{"no signature", nil, k.pub, ErrNoSignature, "minisig"},
		{"invalid signature", func(b []byte) []byte { return k.sign(append([]byte("x"), b...), "ED") }, k.pub, ErrBadSignature, "firma"},
		{"garbage signature", func([]byte) []byte { return []byte("not a signature") }, k.pub, ErrBadSignature, "firma"},
		{"another key", func(b []byte) []byte { return other.sign(b, "ED") }, k.pub, ErrWrongKey, "otra clave"},
		{"another key, same key id", func(b []byte) []byte { return other.signAs(b, "ED", k.id, "t") }, k.pub, ErrBadSignature, "firma"},
		{"no embedded key", func(b []byte) []byte { return k.sign(b, "ED") }, &PublicKey{}, ErrNoPublicKey, "clave pública"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fake{installer: payload, sum: hexSum(payload), sign: c.sign, releases: []map[string]any{{"tag_name": "v9.0.0"}}}
			srv := f.start(t)
			lg, logPath := testLog(t)
			cl := &Client{API: srv.URL, PublicKey: c.key, Log: lg}
			r, err := cl.Latest(context.Background(), "0.5.0")
			if err != nil || r == nil {
				t.Fatal(r, err)
			}
			dir := t.TempDir()
			path, err := cl.Download(context.Background(), r, dir)
			if !errors.Is(err, c.want) || path != "" {
				t.Fatalf("got %q, %v; want %v", path, err, c.want)
			}
			if ents, _ := os.ReadDir(dir); len(ents) != 0 {
				t.Fatalf("left files behind: %v", ents)
			}
			if f.hits["setup.exe"] != 0 {
				t.Errorf("the installer was downloaded before the signature was checked")
			}
			l := readLog(t, logPath)
			if !strings.Contains(l, "rechazada") || !strings.Contains(l, "9.0.0") || !strings.Contains(l, c.reason) {
				t.Errorf("update.log lacks the rejection (%q):\n%s", c.reason, l)
			}
		})
	}
}

// S4: the channel. A release flagged prerelease on GitHub never reaches the stable channel, even
// with a tag without a suffix; beta takes prereleases; no channel is deduced as before.
func TestLatestRespectsChannel(t *testing.T) {
	payload := []byte("MZ")
	f := &fake{installer: payload, sum: hexSum(payload), releases: []map[string]any{
		{"tag_name": "v0.9.0", "prerelease": true}, // flagged on GitHub, no suffix
		{"tag_name": "v0.8.0-rc1", "prerelease": true},
		{"tag_name": "v0.7.0", "prerelease": false},
		{"tag_name": "v0.6.0-rc1", "prerelease": true},
	}}
	srv := f.start(t)
	cases := []struct {
		name    string
		channel Channel
		current string
		want    string
	}{
		{"stable skips a GitHub prerelease without suffix", Stable, "0.5.0", "0.7.0"},
		{"no channel on a final version is stable", "", "0.5.0", "0.7.0"},
		{"no channel on a prerelease stays in beta", "", "0.6.0-rc1", "0.9.0"},
		{"beta takes prereleases", Beta, "0.5.0", "0.9.0"},
		{"stable chosen on a prerelease moves to the final", Stable, "0.6.0-rc1", "0.7.0"},
		{"unknown channel is deduced", "nightly", "0.5.0", "0.7.0"},
		{"stable, up to date", Stable, "0.7.0", ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r, err := (&Client{API: srv.URL, Channel: c.channel}).Latest(context.Background(), c.current)
			if err != nil {
				t.Fatal(err)
			}
			got := ""
			if r != nil {
				got = r.Version
			}
			if got != c.want {
				t.Fatalf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestParseChannel(t *testing.T) {
	for in, want := range map[string]Channel{"stable": Stable, "BETA": Beta, " beta ": Beta, "": "", "nightly": ""} {
		if got := ParseChannel(in); got != want {
			t.Errorf("ParseChannel(%q) = %q, want %q", in, got, want)
		}
	}
}

// The legacy minisign format ("Ed", no prehash) is still accepted.
func TestDownloadAcceptsLegacySignature(t *testing.T) {
	k := newTestKey(t)
	payload := []byte("MZ legacy")
	f := &fake{installer: payload, sum: hexSum(payload), sign: func(b []byte) []byte { return k.sign(b, "Ed") },
		releases: []map[string]any{{"tag_name": "v9.0.0"}}}
	srv := f.start(t)
	c := &Client{API: srv.URL, PublicKey: k.pub}
	r, _ := c.Latest(context.Background(), "0.5.0")
	if _, err := c.Download(context.Background(), r, t.TempDir()); err != nil {
		t.Fatal(err)
	}
}

// A release whose installer name does not match its tag (an old, validly signed installer under a
// new tag) is not offered: that would be a silent downgrade.
func TestLatestIgnoresMismatchedInstallerName(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/repos/"+Repo+"/releases", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `[{"tag_name":"v9.0.0","assets":[{"name":"AgentHuddle-Setup-0.5.1.exe","browser_download_url":"x"},{"name":"SHA256SUMS.txt","browser_download_url":"y"}]}]`)
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()
	r, err := (&Client{API: srv.URL}).Latest(context.Background(), "0.5.0")
	if err != nil || r != nil {
		t.Fatalf("got %+v, %v", r, err)
	}
}

// S6: the time limit is per download. API calls have a short limit, the installer a long one:
// a download slower than the API limit still finishes, and one slower than its own limit fails,
// leaves nothing behind and is logged.
func TestDownloadTimeoutIsPerDownload(t *testing.T) {
	k := newTestKey(t)
	payload := []byte("MZ slow")
	f := &fake{installer: payload, sum: hexSum(payload), sign: func(b []byte) []byte { return k.sign(b, "ED") },
		releases: []map[string]any{{"tag_name": "v9.0.0"}}, slow: 300 * time.Millisecond}
	srv := f.start(t)

	ok := &Client{API: srv.URL, PublicKey: k.pub, APITimeout: 100 * time.Millisecond, DownloadTimeout: 5 * time.Second}
	r, err := ok.Latest(context.Background(), "0.5.0")
	if err != nil || r == nil {
		t.Fatal(r, err)
	}
	if _, err := ok.Download(context.Background(), r, t.TempDir()); err != nil {
		t.Fatalf("a download slower than the API limit failed: %v", err)
	}

	lg, logPath := testLog(t)
	short := &Client{API: srv.URL, PublicKey: k.pub, DownloadTimeout: 100 * time.Millisecond, Log: lg}
	dir := t.TempDir()
	if _, err := short.Download(context.Background(), r, dir); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("want deadline exceeded, got %v", err)
	}
	if ents, _ := os.ReadDir(dir); len(ents) != 0 {
		t.Fatalf("left files behind: %v", ents)
	}
	if l := readLog(t, logPath); !strings.Contains(l, "descarga fallida") {
		t.Errorf("update.log:\n%s", l)
	}
}

// The default HTTP client no longer caps every request (and the whole download) at 2 minutes.
func TestDefaultClientHasNoGlobalTimeout(t *testing.T) {
	if to := (&Client{}).http().Timeout; to != 0 {
		t.Fatalf("client-wide timeout %v", to)
	}
}
