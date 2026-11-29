// Package update finds a newer Agent Huddle release on GitHub, downloads its Windows installer and
// verifies it against the release's SHA256SUMS.txt. Running the installer is up to the caller.
//
// Channel: a stable version only moves to newer stable versions; a prerelease (0.5.0-rc2) also
// takes newer prereleases, and moves to the final version when it is published. Development
// builds (version with "dev") never update.
package update

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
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

// Release is a newer version with its installer.
type Release struct {
	Version       string // without the leading "v"
	Tag           string
	Prerelease    bool
	InstallerURL  string
	InstallerName string
	SumsURL       string
}

// Client talks to the GitHub API. The zero value uses api.github.com and http.DefaultClient.
type Client struct {
	API  string // base URL, e.g. https://api.github.com
	HTTP *http.Client
}

func (c *Client) api() string {
	if c.API != "" {
		return strings.TrimRight(c.API, "/")
	}
	return "https://api.github.com"
}

func (c *Client) http() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 2 * time.Minute}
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
		if !ok || r.Draft || (v.Pre != "" && cur.Pre == "") || Compare(v, cur) <= 0 {
			continue
		}
		rel := &Release{Version: strings.TrimPrefix(r.TagName, "v"), Tag: r.TagName, Prerelease: r.Prerelease}
		for _, a := range r.Assets {
			switch {
			case strings.HasPrefix(a.Name, "AgentHuddle-Setup-") && strings.HasSuffix(a.Name, ".exe"):
				rel.InstallerURL, rel.InstallerName = a.URL, a.Name
			case a.Name == "SHA256SUMS.txt":
				rel.SumsURL = a.URL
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

// Download saves the installer into dir and checks it against SHA256SUMS.txt. It returns the
// installer's path; a file that does not match is deleted.
func (c *Client) Download(ctx context.Context, r *Release, dir string) (string, error) {
	if r.SumsURL == "" {
		return "", ErrNoChecksum
	}
	want, err := c.checksum(ctx, r)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	name := filepath.Base(r.InstallerName)
	dst := filepath.Join(dir, name)
	resp, err := c.get(ctx, r.InstallerURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	tmp, err := os.CreateTemp(dir, ".download-*")
	if err != nil {
		return "", err
	}
	h := sha256.New()
	_, cerr := io.Copy(io.MultiWriter(tmp, h), io.LimitReader(resp.Body, 200<<20))
	if err := tmp.Close(); cerr == nil {
		cerr = err
	}
	if cerr == nil && hex.EncodeToString(h.Sum(nil)) != want {
		cerr = ErrChecksum
	}
	if cerr == nil {
		cerr = os.Rename(tmp.Name(), dst)
	}
	if cerr != nil {
		os.Remove(tmp.Name())
		return "", cerr
	}
	return dst, nil
}

func (c *Client) checksum(ctx context.Context, r *Release) (string, error) {
	resp, err := c.get(ctx, r.SumsURL)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	sc := bufio.NewScanner(io.LimitReader(resp.Body, 64<<10))
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) == 2 && strings.TrimPrefix(f[1], "*") == r.InstallerName && len(f[0]) == 64 {
			return strings.ToLower(f[0]), nil
		}
	}
	return "", ErrNoChecksum
}

// Version is a parsed semantic version (major.minor.patch[-pre]).
type Version struct {
	Major, Minor, Patch int
	Pre                 string
}

// Parse reads "v1.2.3", "1.2.3" or "1.2.3-rc2".
func Parse(s string) (Version, bool) {
	s = strings.TrimPrefix(strings.TrimSpace(s), "v")
	core, pre, _ := strings.Cut(s, "-")
	parts := strings.Split(core, ".")
	if len(parts) != 3 {
		return Version{}, false
	}
	var n [3]int
	for i, p := range parts {
		v, err := strconv.Atoi(p)
		if err != nil || v < 0 {
			return Version{}, false
		}
		n[i] = v
	}
	return Version{n[0], n[1], n[2], pre}, true
}

// Compare returns -1, 0 or 1. A prerelease is older than its final version (0.5.0-rc2 < 0.5.0);
// prerelease identifiers compare part by part, numbers numerically (rc2 < rc10).
func Compare(a, b Version) int {
	for _, d := range []int{a.Major - b.Major, a.Minor - b.Minor, a.Patch - b.Patch} {
		if d != 0 {
			return sign(d)
		}
	}
	switch {
	case a.Pre == b.Pre:
		return 0
	case a.Pre == "":
		return 1
	case b.Pre == "":
		return -1
	}
	ap, bp := splitPre(a.Pre), splitPre(b.Pre)
	for i := 0; i < len(ap) && i < len(bp); i++ {
		if c := comparePart(ap[i], bp[i]); c != 0 {
			return c
		}
	}
	return sign(len(ap) - len(bp))
}

// splitPre splits "rc10.1" into ["rc", "10", "1"]: dots and letter/digit boundaries.
func splitPre(s string) []string {
	var out []string
	cur := ""
	isDigit := func(r rune) bool { return r >= '0' && r <= '9' }
	for _, r := range s {
		if r == '.' {
			if cur != "" {
				out = append(out, cur)
			}
			cur = ""
			continue
		}
		if cur != "" && isDigit(r) != isDigit(rune(cur[len(cur)-1])) {
			out = append(out, cur)
			cur = ""
		}
		cur += string(r)
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func comparePart(a, b string) int {
	ai, aerr := strconv.Atoi(a)
	bi, berr := strconv.Atoi(b)
	switch {
	case aerr == nil && berr == nil:
		return sign(ai - bi)
	case aerr == nil:
		return -1
	case berr == nil:
		return 1
	}
	return strings.Compare(a, b)
}

func sign(d int) int {
	switch {
	case d < 0:
		return -1
	case d > 0:
		return 1
	}
	return 0
}
