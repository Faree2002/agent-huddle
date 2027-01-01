package nanobanana

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"image"
	"image/png"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/Faree2002/agent-huddle/internal/tasks"
)

const key = "clave-inventada-0123456789"

func picture(t *testing.T) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewGray(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// service returns a tool whose Google is h, with the key already saved.
func service(t *testing.T, h http.HandlerFunc) (*Tool, *bool) {
	t.Helper()
	on := false
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	n := New(filepath.Join(t.TempDir(), "k"))
	n.host, n.Enabled, n.Enable = s.URL, func() bool { return on }, func(v bool) error { on = v; return nil }
	flip := func(b []byte) ([]byte, error) { // stands for Windows
		out := bytes.Clone(b)
		for i := range out {
			out[i] ^= 0x55
		}
		return out, nil
	}
	n.seal, n.open = flip, flip
	return n, &on
}

func save(t *testing.T, n *Tool) {
	t.Helper()
	b, _ := n.seal([]byte(key))
	if err := os.WriteFile(n.file, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestKey(t *testing.T) {
	code := http.StatusOK
	n, on := service(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1beta/models/"+model || r.URL.RawQuery != "" || r.Header.Get("x-goog-api-key") != key {
			t.Errorf("%s %s %v", r.Method, r.URL, r.Header)
		}
		w.WriteHeader(code)
		_, _ = io.WriteString(w, `{"error":{"message":"bad `+key+`","details":[{"reason":"API_KEY_INVALID"}]}}`)
	})
	if n.Status() != (Status{}) || n.Start() == nil || *on {
		t.Error("on without a key")
	}
	for _, bad := range []string{"", "corta", key + " " + key, key + "ñ", strings.Repeat("a", 500)} {
		if err := n.SaveKey(t.Context(), bad); !errors.Is(err, errKey) {
			t.Errorf("%q: %v", bad, err)
		}
	}
	code = http.StatusBadRequest
	if err := n.SaveKey(t.Context(), key); err == nil || !strings.Contains(err.Error(), "rechazó la clave") || *on || n.Status().Key {
		t.Fatalf("a key Google refuses was kept: %v", err)
	}
	code = http.StatusOK
	if err := n.SaveKey(t.Context(), " "+key+"\n"); err != nil || n.Status() != (Status{On: true, Key: true}) {
		t.Fatal(err, n.Status())
	}
	if b, _ := os.ReadFile(n.file); bytes.Contains(b, []byte(key)) {
		t.Error("kept unencrypted")
	}
	_ = n.Enable(false)
	if n.On() || !n.Status().Key {
		t.Error(n.Status())
	}
	if err := n.Start(); err != nil || !n.On() {
		t.Error(err)
	}
	if err := n.Remove(); err != nil || n.Status() != (Status{}) || *on {
		t.Error(err, n.Status())
	}
	if _, err := n.Login(t.Context()); !errors.Is(err, errMissing) {
		t.Error(err)
	}
}

// What is kept for real: encrypted on Windows, nothing at all elsewhere.
func TestSeal(t *testing.T) {
	b, err := seal([]byte(key))
	if runtime.GOOS != "windows" {
		if err == nil {
			t.Fatal("a key would be kept unencrypted")
		}
		return
	}
	if err != nil || bytes.Contains(b, []byte(key)) {
		t.Fatal(err)
	}
	if got, err := unseal(b); err != nil || string(got) != key {
		t.Fatal(err)
	}
	b[len(b)-1] ^= 1
	if _, err := unseal(b); err == nil {
		t.Error("read a damaged key")
	}
}

func TestGenerate(t *testing.T) {
	pic, calls := picture(t), 0
	part := func(more string) string {
		return `{` + more + `"inlineData":{"mimeType":"text/html","data":"` + base64.StdEncoding.EncodeToString(pic) + `"}}`
	}
	n, _ := service(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		var in struct {
			Contents         []struct{ Parts []struct{ Text string } }
			GenerationConfig struct{ ImageConfig struct{ ImageSize string } }
			Store            *bool
		}
		if err := json.NewDecoder(r.Body).Decode(&in); err != nil || r.Method != http.MethodPost || r.URL.Path != "/v1beta/models/"+model+":generateContent" ||
			in.Contents[0].Parts[0].Text != "Un logo" || in.GenerationConfig.ImageConfig.ImageSize != "1K" || in.Store == nil || *in.Store {
			t.Errorf("%v %s %+v", err, r.URL, in)
		}
		_, _ = io.WriteString(w, `{"candidates":[{"finishReason":"STOP","content":{"parts":[{"thought":true,"text":"pienso"},`+part(`"thought":true,`)+`,{"text":"Listo"},`+part("")+`]}}],
			"usageMetadata":{"promptTokenCount":100,"candidatesTokenCount":1130,"thoughtsTokenCount":200,"candidatesTokensDetails":[{"modality":"IMAGE","tokenCount":1120},{"modality":"TEXT","tokenCount":10}]}}`)
	})
	if _, err := n.Generate(t.Context(), "Un logo"); !errors.Is(err, errMissing) || calls != 0 {
		t.Fatal(err)
	}
	save(t, n)
	p, err := n.Generate(t.Context(), "Un logo")
	if err != nil || !bytes.Equal(p.Data, pic) || p.Ext != ".png" || p.Text != "Listo" || calls != 1 {
		t.Fatalf("%v %+v", err, p)
	}
	if *p.Usage != (tasks.Usage{Input: 100, Output: 1330, Reasoning: 200}) || math.Abs(p.USD-0.035325) > 1e-9 {
		t.Errorf("%+v %v", p.Usage, p.USD)
	}
}

// Nothing is asked twice, the key goes nowhere else and every failure says what to do.
func TestGenerateFails(t *testing.T) {
	elsewhere := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { t.Error("the key left Google") }))
	defer elsewhere.Close()
	for _, c := range []struct {
		code       int
		body, want string
	}{
		{400, `{"error":{"details":[{"reason":"API_KEY_INVALID"}]}}`, "rechazó la clave"},
		{400, `{"error":{"message":"no ` + key + `"}}`, "no …"},
		{403, `{}`, "permiso"},
		{404, `no es json`, "modelo"},
		{429, `{"error":{"message":"quota"}}`, "facturación"},
		{503, ``, "No se repite solo"},
		{307, ``, "no aceptó"},
		{200, `{"candidates":[{"finishReason":"IMAGE_SAFETY"}],"usageMetadata":{"promptTokenCount":100}}`, "reglas de contenido"},
		{200, `{"promptFeedback":{"blockReason":"PROHIBITED_CONTENT"}}`, "reglas de contenido"},
		{200, `{"candidates":[{"finishReason":"MAX_TOKENS"}]}`, "sin ninguna imagen (MAX_TOKENS)"},
		{200, `{}`, "sin ninguna imagen"},
		{200, `{"candidates":[{"content":{"parts":[{"inlineData":{"mimeType":"image/png","data":"PGh0bWw+"}}]}}]}`, "no es una imagen"},
		{200, `{"candi`, "pudo cobrar"},
	} {
		calls := 0
		n, _ := service(t, func(w http.ResponseWriter, _ *http.Request) {
			calls++
			w.Header().Set("Location", elsewhere.URL)
			w.WriteHeader(c.code)
			_, _ = io.WriteString(w, c.body)
		})
		save(t, n)
		p, err := n.Generate(t.Context(), "x")
		if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), key) || calls != 1 || p.Data != nil {
			t.Errorf("%d %s: %v, %d calls", c.code, c.body, err, calls)
		}
		if strings.Contains(c.body, "usageMetadata") && p.USD == 0 {
			t.Error("the cost of an answer without an image was lost")
		}
	}
}

// Once the request went out it may be charged: that is said, but not when it never left.
func TestGenerateCut(t *testing.T) {
	n, _ := service(t, func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	})
	save(t, n)
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if _, err := n.Generate(ctx, "x"); err == nil || !strings.Contains(err.Error(), "pudo cobrar") || !errors.Is(err, context.DeadlineExceeded) {
		t.Error(err)
	}
	n.host = "http://127.0.0.1:1"
	if _, err := n.Generate(t.Context(), "x"); err == nil || strings.Contains(err.Error(), "cobrar") {
		t.Error(err)
	}
}
