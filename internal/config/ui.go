package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sync"
)

// Panels the UI knows about. "attention", "agents" and "alerts" live in the central column and can
// be reordered; "projects" and "activity" are side columns that can only be shown or hidden.
var (
	CentralPanels = []string{"attention", "agents", "alerts"}
	SidePanels    = []string{"projects", "activity"}
)

// UIPrefs is the "ui" section of config.json, edited from the web UI (Ajustes).
type UIPrefs struct {
	// Order of the central panels. Unknown ids are dropped, missing ones appended.
	Order []string `json:"order"`
	// Hidden lists panels (central or side) the user chose not to see.
	Hidden []string `json:"hidden"`
	// HiddenProviders lists provider ids whose sessions the panel does not show. It is a display
	// preference only: events of those providers are still received and stored. A config.json
	// without this field shows every provider. The server checks the ids against the registry.
	HiddenProviders []string `json:"hidden_providers"`
}

// maxHiddenProviders bounds the list a client may send.
const maxHiddenProviders = 64

// providerID is the shape of a provider id (the same rule as internal/core).
var providerID = regexp.MustCompile(`^[a-z][a-z0-9-]{1,31}$`)

// DefaultUI returns the layout used when config.json has no "ui" section.
func DefaultUI() UIPrefs {
	return UIPrefs{Order: append([]string(nil), CentralPanels...), Hidden: []string{}, HiddenProviders: []string{}}
}

// Normalize fixes an arbitrary (possibly hand-edited) value into a valid one.
func (u UIPrefs) Normalize() UIPrefs {
	known := map[string]bool{}
	for _, p := range CentralPanels {
		known[p] = true
	}
	out := UIPrefs{Order: []string{}, Hidden: []string{}, HiddenProviders: []string{}}
	seen := map[string]bool{}
	for _, p := range u.Order {
		if known[p] && !seen[p] {
			seen[p] = true
			out.Order = append(out.Order, p)
		}
	}
	for _, p := range CentralPanels {
		if !seen[p] {
			out.Order = append(out.Order, p)
		}
	}
	for _, p := range SidePanels {
		known[p] = true
	}
	seen = map[string]bool{}
	for _, p := range u.Hidden {
		if known[p] && !seen[p] {
			seen[p] = true
			out.Hidden = append(out.Hidden, p)
		}
	}
	seen = map[string]bool{}
	for _, id := range u.HiddenProviders {
		if providerID.MatchString(id) && !seen[id] && len(out.HiddenProviders) < maxHiddenProviders {
			seen[id] = true
			out.HiddenProviders = append(out.HiddenProviders, id)
		}
	}
	return out
}

// Validate rejects values a client should never send (unknown or repeated panels).
func (u UIPrefs) Validate() error {
	if len(u.Order) > len(CentralPanels) || len(u.Hidden) > len(CentralPanels)+len(SidePanels) {
		return errors.New("demasiados paneles")
	}
	if len(u.HiddenProviders) > maxHiddenProviders {
		return errors.New("demasiados proveedores")
	}
	n := u.Normalize()
	if len(n.Hidden) != len(u.Hidden) {
		return errors.New("panel oculto desconocido o repetido")
	}
	if len(n.HiddenProviders) != len(u.HiddenProviders) {
		return errors.New("proveedor oculto inválido o repetido")
	}
	for i, p := range u.Order {
		if n.Order[i] != p {
			return fmt.Errorf("orden inválido en %q", p)
		}
	}
	return nil
}

func (c *Config) configPath() string { return filepath.Join(c.DataDir, "config.json") }

// UIPrefs returns the saved layout (normalized) or the default.
func (c *Config) UIPrefs() UIPrefs {
	if c.UI == nil {
		return DefaultUI()
	}
	return c.UI.Normalize()
}

// SaveUI writes the "ui" section into config.json, keeping every other key the user wrote
// (including ones this version does not know) exactly as it was. The file is replaced atomically.
func (c *Config) SaveUI(u UIPrefs) error {
	u = u.Normalize()
	saveMu.Lock()
	defer saveMu.Unlock()
	if err := c.saveKey("ui", u); err != nil {
		return err
	}
	c.UI = &u
	return nil
}

// saveMu serializes writes to config.json (the UI and the updater may save at the same time) and
// guards the fields they change.
var saveMu sync.Mutex

// saveKey sets one top-level key of config.json to v, keeping every other key exactly as it was.
// The file is replaced atomically. The caller holds saveMu.
func (c *Config) saveKey(key string, v any) error {
	raw := map[string]json.RawMessage{}
	b, err := os.ReadFile(c.configPath())
	switch {
	case err == nil:
		if err := json.Unmarshal(StripBOM(b), &raw); err != nil {
			return fmt.Errorf("config.json inválido, no se sobrescribe: %w", err)
		}
	case !errors.Is(err, os.ErrNotExist):
		return err
	}
	enc, err := json.Marshal(v)
	if err != nil {
		return err
	}
	raw[key] = enc
	out, err := json.MarshalIndent(raw, "", "  ")
	if err != nil {
		return err
	}
	if err := c.EnsureDirs(); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(c.DataDir, "config-*.json.tmp")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(append(out, '\n')); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	if err := os.Rename(tmp.Name(), c.configPath()); err != nil {
		os.Remove(tmp.Name())
		return err
	}
	return nil
}
