// Package update finds a newer Agent Huddle release on GitHub, downloads its Windows installer and
// verifies it before anyone may run it:
//
//  1. SHA256SUMS.txt.minisig must be a valid minisign signature of SHA256SUMS.txt made with the
//     release key embedded in this binary (minisign.pub). No key, no signature, a bad signature or
//     another key: nothing is downloaded or installed.
//  2. The installer's SHA-256 must match the line for it in that signed SHA256SUMS.txt.
//
// Running the installer is up to the caller. Every step is written to the update log (only
// versions, URLs and reasons; never anything about the user's sessions).
//
// Channel (Client.Channel, "update_channel" in config.json): stable only takes final versions
// (no suffix and not flagged prerelease on GitHub); beta also takes prereleases. Without a channel
// it is deduced from the running version: a prerelease (0.5.0-rc2) stays in beta and moves to the
// final version when it is published. Development builds (version with "dev") never update.
package update

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Repo is the GitHub repository whose releases are checked.
const Repo = "Faree2002/agent-huddle"

// Errors the caller can tell apart.
var (
	ErrDevBuild   = errors.New("compilación de desarrollo: no se actualiza sola")
	ErrNoChecksum = errors.New("la versión no trae SHA256SUMS.txt con el instalador: no se instala sin verificar")
	ErrChecksum   = errors.New("el SHA-256 del instalador no coincide: descarga dañada o alterada")
)

// Default time limits. Each one applies to a single request, not to the whole client.
const (
	DefaultAPITimeout      = 30 * time.Second
	DefaultDownloadTimeout = 15 * time.Minute
)

// Asset names in a release.
const (
	sumsAsset = "SHA256SUMS.txt"
	sigAsset  = "SHA256SUMS.txt.minisig"
)

// Release is a newer version with its installer.
type Release struct {
	Version       string // without the leading "v"
	Tag           string
	Prerelease    bool
	InstallerURL  string
	InstallerName string
	SumsURL       string
	SigURL        string
}

// Client talks to the GitHub API. The zero value uses api.github.com, the embedded release key and
// the default time limits, and does not log.
type Client struct {
	API  string // base URL, e.g. https://api.github.com
	HTTP *http.Client
	// PublicKey verifies SHA256SUMS.txt.minisig. nil = the key embedded in the binary.
	PublicKey *PublicKey
	// Channel picks which releases are offered. "" = deduced from the running version.
	Channel Channel
	// APITimeout limits each API call and the small files (SHA256SUMS.txt and its signature).
	APITimeout time.Duration
	// DownloadTimeout limits the installer download.
	DownloadTimeout time.Duration
	// Log receives one line per step (search, download, verification, rejection).
	Log *log.Logger
}

func (c *Client) api() string {
	if c.API != "" {
		return strings.TrimRight(c.API, "/")
	}
	return "https://api.github.com"
}

// defaultHTTP has per-phase limits (connect, TLS, response headers) but no overall Timeout: the
// total time of each request comes from its context (APITimeout or DownloadTimeout).
var defaultHTTP = &http.Client{Transport: &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 30 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	TLSHandshakeTimeout:   15 * time.Second,
	ResponseHeaderTimeout: 30 * time.Second,
	IdleConnTimeout:       90 * time.Second,
}}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return defaultHTTP
}

func (c *Client) apiTimeout() time.Duration {
	if c.APITimeout > 0 {
		return c.APITimeout
	}
	return DefaultAPITimeout
}

func (c *Client) downloadTimeout() time.Duration {
	if c.DownloadTimeout > 0 {
		return c.DownloadTimeout
	}
	return DefaultDownloadTimeout
}

func (c *Client) logf(format string, args ...any) {
	if c.Log != nil {
		c.Log.Printf(format, args...)
	}
}

func (c *Client) key() (*PublicKey, error) {
	if c.PublicKey != nil {
		return c.PublicKey, nil
	}
	return EmbeddedPublicKey()
}

func (c *Client) get(ctx context.Context, url string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "agent-huddle-updater")
	req.Header.Set("Accept", "application/vnd.github+json")
	resp, err := c.http().Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		if resp.StatusCode == http.StatusNotFound && strings.Contains(url, "/repos/") {
			return nil, fmt.Errorf("GitHub respondió 404: el repositorio %s no es público o no existe", Repo)
		}
		return nil, fmt.Errorf("GitHub respondió %s", resp.Status)
	}
	return resp, nil
}

// fetchSmall downloads a small file within APITimeout, refusing anything over limit bytes.
func (c *Client) fetchSmall(ctx context.Context, url string, limit int64) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, c.apiTimeout())
	defer cancel()
	resp, err := c.get(ctx, url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > limit {
		return nil, fmt.Errorf("%s es demasiado grande", url)
	}
	return b, nil
}

type ghRelease struct {
	TagName    string `json:"tag_name"`
	Draft      bool   `json:"draft"`
	Prerelease bool   `json:"prerelease"`
	Assets     []struct {
		Name string `json:"name"`
		URL  string `json:"browser_download_url"`
	} `json:"assets"`
}

// Latest returns the newest release that current should move to, or nil when it is up to date.
func (c *Client) Latest(ctx context.Context, current string) (*Release, error) {
	cur, ok := Parse(current)
	if !ok || strings.Contains(current, "dev") {
		return nil, ErrDevBuild
	}
	if c.Channel != "" && ParseChannel(string(c.Channel)) == "" {
		c.logf("update_channel %q desconocido (se usa stable o beta): se deduce de la versión instalada", c.Channel)
	}
	ch := c.Channel.resolve(current)
	c.logf("búsqueda: versión instalada %s, canal %s", current, ch)
	rel, err := c.latest(ctx, cur, ch)
	switch {
	case err != nil:
		c.logf("búsqueda fallida: %v", err)
	case rel == nil:
		c.logf("búsqueda: no hay una versión nueva")
	default:
		c.logf("búsqueda: hay una versión nueva %s (%s)", rel.Version, rel.Tag)
	}
	return rel, err
}

func (c *Client) latest(ctx context.Context, cur Version, ch Channel) (*Release, error) {
	ctx, cancel := context.WithTimeout(ctx, c.apiTimeout())
	defer cancel()
	resp, err := c.get(ctx, c.api()+"/repos/"+Repo+"/releases?per_page=30")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var list []ghRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&list); err != nil {
		return nil, fmt.Errorf("respuesta de GitHub inválida: %w", err)
	}
	var best *Release
	var bestV Version
	for _, r := range list {
		v, ok := Parse(r.TagName)
		if !ok || r.Draft || !ch.accepts(v, r.Prerelease) || Compare(v, cur) <= 0 {
			continue
		}
		rel := &Release{Version: strings.TrimPrefix(r.TagName, "v"), Tag: r.TagName, Prerelease: r.Prerelease}
		// The installer must carry the tag's version in its name: an older (validly signed)
		// installer attached to a newer tag would otherwise be a silent downgrade.
		want := "AgentHuddle-Setup-" + rel.Version + ".exe"
		for _, a := range r.Assets {
			switch a.Name {
			case want:
				rel.InstallerURL, rel.InstallerName = a.URL, a.Name
			case sumsAsset:
				rel.SumsURL = a.URL
			case sigAsset:
				rel.SigURL = a.URL
			}
		}
		if rel.InstallerURL == "" {
			continue
		}
		if best == nil || Compare(v, bestV) > 0 {
			best, bestV = rel, v
		}
	}
	return best, nil
}

// Download checks the release's signature, saves the installer into dir and checks its SHA-256.
// It returns the installer's path. Nothing is left in dir when any check fails, and the installer
// is not even downloaded unless SHA256SUMS.txt is validly signed.
func (c *Client) Download(ctx context.Context, r *Release, dir string) (string, error) {
	c.logf("descarga: versión %s", r.Version)
	path, err := c.download(ctx, r, dir)
	if err != nil {
		c.logf("versión %s rechazada: %v", r.Version, err)
		return "", err
	}
	c.logf("versión %s verificada (firma y SHA-256): %s", r.Version, filepath.Base(path))
	return path, nil
}

func (c *Client) download(ctx context.Context, r *Release, dir string) (string, error) {
	if r.SumsURL == "" {
		return "", ErrNoChecksum
	}
	pk, err := c.key()
	if err != nil {
		return "", err
	}
	if r.SigURL == "" {
		return "", ErrNoSignature
	}
	sums, err := c.fetchSmall(ctx, r.SumsURL, 64<<10)
	if err != nil {
		return "", err
	}
	sig, err := c.fetchSmall(ctx, r.SigURL, maxSigSize)
	if err != nil {
		return "", err
	}
	// The hash is read only from the exact bytes whose signature was verified.
	if err := pk.Verify(sums, sig); err != nil {
		return "", err
	}
	c.logf("versión %s: firma válida de %s", r.Version, sumsAsset)
	want, err := checksumFor(sums, r.InstallerName)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	dst := filepath.Join(dir, filepath.Base(r.InstallerName))
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return "", err
	}
	got, err := c.fetchInstaller(ctx, r.InstallerURL, tmp)
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err == nil && got != want {
		err = ErrChecksum
	}
	if err == nil {
		err = os.Rename(tmp.Name(), dst)
	}
	if err != nil {
		os.Remove(tmp.Name())
		return "", err
	}
	return dst, nil
}

// fetchInstaller copies the installer into w within DownloadTimeout and returns its SHA-256.
func (c *Client) fetchInstaller(ctx context.Context, url string, w io.Writer) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, c.downloadTimeout())
	defer cancel()
	start := time.Now()
	resp, err := c.get(ctx, url)
	if err == nil {
		defer resp.Body.Close()
		h := sha256.New()
		var n int64
		n, err = io.Copy(io.MultiWriter(w, h), io.LimitReader(resp.Body, 200<<20))
		if err == nil {
			c.logf("descarga: %d bytes en %s", n, time.Since(start).Round(time.Millisecond))
			return hex.EncodeToString(h.Sum(nil)), nil
		}
	}
	if ctx.Err() != nil && !errors.Is(err, ctx.Err()) {
		err = fmt.Errorf("%w: %v", ctx.Err(), err)
	}
	c.logf("descarga fallida: %v", err)
	return "", err
}

// checksumFor finds the installer's line in SHA256SUMS.txt.
func checksumFor(sums []byte, name string) (string, error) {
	sc := bufio.NewScanner(bytes.NewReader(sums))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == name && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", ErrNoChecksum
}
