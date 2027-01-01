// Package nanobanana asks Google's Gemini API for images, with the user's own key. It is not an agent:
// Google gets one text and returns one picture, and what it answers can run nothing here. Each request
// costs the user money, so nothing in this package ever repeats one by itself.
package nanobanana

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"time"

	"github.com/Faree2002/agent-huddle/internal/tasks"
)

const (
	host  = "https://generativelanguage.googleapis.com"
	model = "gemini-nano-banana-3"
)

// Dollars for each million tokens, from https://aistudio.google.com/docs/pricing (January 2027). With
// another model or size, the price in tasks.imageCost changes too.
const (
	inputPrice = 1.5
	textPrice  = 7.5 // thinking included
	imagePrice = 30
)

const (
	errMissing = tasks.UserError("falta la clave de Google para Nano Banana: se pone en Ajustes, Reparto de tareas")
	errKey     = tasks.UserError("eso no parece una clave de API de Google")
	errOpaque  = tasks.UserError("no se pudo leer la clave de Google guardada: volvé a ponerla en Ajustes, Reparto de tareas")
)

// Status is what the settings show. Nothing of the key leaves this package.
type Status struct {
	On  bool `json:"on"`
	Key bool `json:"key"` // there is one
}

// Tool is the service with the key kept in one file. Set the fields before the first call.
type Tool struct {
	// Enabled and Enable read and keep the user's choice.
	Enabled func() bool
	Enable  func(bool) error

	file       string
	host       string // another one in the tests, as are the next two
	seal, open func([]byte) ([]byte, error)
	client     *http.Client
}

// New returns the service whose key is kept in file.
func New(file string) *Tool {
	tr := http.DefaultTransport.(*http.Transport).Clone()
	tr.DisableKeepAlives = true // Go may repeat a request over a connection that was reused
	return &Tool{file: file, host: host, seal: seal, open: unseal, client: &http.Client{
		Transport: tr,
		Timeout:   5 * time.Minute,
		// A redirect would take the key to another address.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (t *Tool) Status() Status {
	fi, err := os.Stat(t.file)
	key := err == nil && fi.Mode().IsRegular()
	return Status{On: key && t.Enabled(), Key: key}
}

// On reports whether it may get tasks.
func (t *Tool) On() bool { return t.Status().On }

// Login says what pays for the images. It asks Google nothing.
func (t *Tool) Login(context.Context) (string, error) {
	_, err := t.key()
	return "clave de API de Google", err
}

func (t *Tool) key() (string, error) {
	b, err := os.ReadFile(t.file)
	if errors.Is(err, os.ErrNotExist) {
		return "", errMissing
	}
	if err != nil {
		return "", err
	}
	if b, err = t.open(b); err != nil {
		return "", errOpaque // another user or another PC encrypted it
	}
	return string(b), nil
}

// SaveKey checks a key with Google, which is free, keeps it encrypted and turns the service on.
func (t *Tool) SaveKey(ctx context.Context, key string) error {
	key = strings.TrimSpace(key)
	if len(key) < 20 || len(key) > 400 || strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' }) {
		return errKey
	}
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if _, _, err := t.send(ctx, http.MethodGet, "", key, nil); err != nil {
		return err
	}
	b, err := t.seal([]byte(key))
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(t.file), 0o700); err != nil {
		return err
	}
	tmp := t.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(tmp, t.file); err != nil {
		return errors.Join(err, os.Remove(tmp))
	}
	return t.Enable(true)
}

// Start turns the service on again with the key it has.
func (t *Tool) Start() error {
	if _, err := t.key(); err != nil {
		return err
	}
	return t.Enable(true)
}

// Remove turns the service off and deletes the key from this PC.
func (t *Tool) Remove() error {
	if err := t.Enable(false); err != nil {
		return err
	}
	if err := os.Remove(t.file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

type part struct {
	Text    string `json:"text,omitempty"`
	Thought bool   `json:"thought,omitempty"`
	Inline  *struct {
		Data []byte `json:"data"`
	} `json:"inlineData,omitempty"`
}

// request: the cheapest size and the least thinking, both of which are charged. Without store, a new
// project at Google would keep every request and its image.
func request(prompt string) ([]byte, error) {
	return json.Marshal(map[string]any{
		"contents": []any{map[string]any{"role": "user", "parts": []part{{Text: prompt}}}},
		"generationConfig": map[string]any{
			"responseModalities": []string{"TEXT", "IMAGE"},
			"imageConfig":        map[string]string{"imageSize": "1K"},
			"thinkingConfig":     map[string]string{"thinkingLevel": "MINIMAL"},
		},
		"store": false,
	})
}

// Generate asks for one image, once. What Google said it used comes back also with an error: it may
// charge for an answer without an image.
func (t *Tool) Generate(ctx context.Context, prompt string) (tasks.Picture, error) {
	key, err := t.key()
	if err != nil {
		return tasks.Picture{}, err
	}
	body, err := request(prompt)
	if err != nil {
		return tasks.Picture{}, err
	}
	b, sent, err := t.send(ctx, http.MethodPost, ":generateContent", key, body)
	if err != nil {
		if sent {
			err = fmt.Errorf("%w. Google pudo cobrar la imagen igual: antes de repetir, mirá tu uso en AI Studio", err)
		}
		return tasks.Picture{}, err
	}
	return read(b)
}

// send makes one request. sent reports whether Google got it but its answer is not known.
func (t *Tool) send(ctx context.Context, method, action, key string, body []byte) (out []byte, sent bool, err error) {
	var wrote atomic.Bool
	ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{WroteRequest: func(httptrace.WroteRequestInfo) { wrote.Store(true) }})
	req, err := http.NewRequestWithContext(ctx, method, t.host+"/v1beta/models/"+model+action, bytes.NewReader(body))
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("x-goog-api-key", key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := t.client.Do(req)
	if err != nil {
		return nil, wrote.Load(), fmt.Errorf("no se pudo completar el pedido a Google: %w", err)
	}
	defer resp.Body.Close()
	const most = 64 << 20
	out, err = io.ReadAll(io.LimitReader(resp.Body, most+1))
	if resp.StatusCode != http.StatusOK {
		return nil, false, refusal(resp.StatusCode, out, key)
	}
	if err == nil && len(out) > most {
		err = errors.New("es demasiado grande")
	}
	if err != nil {
		return nil, true, fmt.Errorf("no se pudo leer la respuesta de Google: %w", err)
	}
	return out, false, nil
}

// refusal explains why Google did not do a request.
func refusal(code int, body []byte, key string) error {
	var e struct {
		Error struct {
			Message, Status string
			Details         []struct{ Reason string }
		}
	}
	_ = json.Unmarshal(body, &e)
	why := ""
	switch {
	case code == http.StatusUnauthorized || strings.Contains(string(body), `"API_KEY_INVALID"`):
		return tasks.UserError("Google rechazó la clave: revisala en Ajustes, Reparto de tareas")
	case code == http.StatusForbidden:
		why = "la clave no tiene permiso para usar la API de Gemini"
	case code == http.StatusNotFound:
		why = "Google no encontró el modelo de Nano Banana que usa esta versión de Agent Huddle"
	case code == http.StatusTooManyRequests, code == http.StatusPaymentRequired:
		why = "se llegó al límite de la clave o falta activar la facturación: Nano Banana no tiene cupo gratuito en la API"
	case code >= 500:
		why = "Google tuvo un problema. No se repite solo, para no gastar dos veces"
	default:
		why = fmt.Sprintf("Google no aceptó el pedido (%d)", code)
	}
	if msg := []rune(strings.TrimSpace(strings.ReplaceAll(e.Error.Message, key, "…"))); len(msg) > 0 {
		why += ". Su respuesta: " + string(msg[:min(len(msg), 300)])
	}
	return tasks.UserError(why)
}

func read(body []byte) (tasks.Picture, error) {
	var r struct {
		Candidates []struct {
			FinishReason string
			Content      struct{ Parts []part }
		}
		PromptFeedback struct{ BlockReason string }
		UsageMetadata  *struct {
			PromptTokenCount, CandidatesTokenCount, ThoughtsTokenCount int64
			CandidatesTokensDetails                                    []struct {
				Modality   string
				TokenCount int64
			}
		}
	}
	if err := json.Unmarshal(body, &r); err != nil {
		return tasks.Picture{}, fmt.Errorf("no se entendió la respuesta de Google, que pudo cobrar la imagen: %w", err)
	}
	var p tasks.Picture
	var text []string
	reason := r.PromptFeedback.BlockReason
	if len(r.Candidates) > 0 {
		c := r.Candidates[0]
		reason = c.FinishReason
		for _, x := range c.Content.Parts {
			switch {
			case x.Thought: // drafts
			case x.Inline != nil:
				p.Data = x.Inline.Data // the last one is the final image
			case x.Text != "":
				text = append(text, x.Text)
			}
		}
	}
	p.Text = strings.Join(text, "\n")
	if u := r.UsageMetadata; u != nil {
		p.Usage = &tasks.Usage{Input: u.PromptTokenCount, Output: u.CandidatesTokenCount + u.ThoughtsTokenCount, Reasoning: u.ThoughtsTokenCount}
		var image int64
		for _, d := range u.CandidatesTokensDetails {
			if d.Modality == "IMAGE" {
				image += d.TokenCount
			}
		}
		if len(u.CandidatesTokensDetails) == 0 && p.Data != nil {
			image = u.CandidatesTokenCount
		}
		p.USD = (float64(u.PromptTokenCount)*inputPrice + float64(image)*imagePrice +
			float64(u.CandidatesTokenCount-image+u.ThoughtsTokenCount)*textPrice) / 1e6
	}
	if p.Data == nil {
		switch {
		case strings.Contains(reason, "SAFETY"), strings.Contains(reason, "PROHIBITED"), strings.Contains(reason, "RECITATION"), reason == "BLOCKLIST", reason == "SPII":
			return p, tasks.UserError("Google no hizo la imagen por sus reglas de contenido: cambiá el pedido (" + reason + ")")
		case reason == "" || reason == "STOP":
			reason = "sin motivo"
		}
		return p, tasks.UserError("Google respondió sin ninguna imagen (" + reason + ")")
	}
	// What the file is depends on its content, not on what the answer says.
	switch http.DetectContentType(p.Data) {
	case "image/png":
		p.Ext = ".png"
	case "image/jpeg":
		p.Ext = ".jpg"
	default:
		p.Data = nil
		return p, tasks.UserError("lo que mandó Google no es una imagen PNG ni JPEG")
	}
	return p, nil
}
