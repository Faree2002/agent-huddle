// Package limits reads how much of a plan's usage each AI tool reports as used. Every number
// comes from the tool itself; nothing is estimated, and a missing number stays missing.
package limits

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"time"
)

// Window is one usage window of a plan, such as the five-hour one.
type Window struct {
	Minutes     int     `json:"minutes"` // length of the window; 0 when the tool does not say
	UsedPercent float64 `json:"used_percent"`
	ResetsAt    int64   `json:"resets_at,omitempty"` // Unix seconds
}

// Reading is what a tool said about its limits at one moment.
type Reading struct {
	Windows []Window `json:"windows"`
	Reached bool     `json:"reached,omitempty"`
	ReadAt  int64    `json:"read_at"` // Unix nanoseconds
}

func file(dir, provider string) string { return filepath.Join(dir, "limits-"+provider+".json") }

// Save keeps the last reading of a provider in dir. Several status lines may write at once, so
// each uses its own temporary file.
func Save(dir, provider string, r Reading) error {
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, "limits-*.tmp")
	if err != nil {
		return err
	}
	_, err = f.Write(b)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(f.Name(), file(dir, provider))
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// Load returns the last reading of a provider, or nil when there is none.
func Load(dir, provider string) (*Reading, error) {
	b, err := os.ReadFile(file(dir, provider))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var r Reading
	if err := json.Unmarshal(b, &r); err != nil {
		return nil, fmt.Errorf("límites de %s: %w", provider, err)
	}
	return &r, nil
}

// FromStatusLine reads the limits in the JSON Claude Code gives to its status line. It returns nil
// when there are none: other plans never have them, and a session has none before its first answer.
func FromStatusLine(b []byte, now time.Time) (*Reading, error) {
	type window struct {
		Used   *float64 `json:"used_percentage"`
		Resets float64  `json:"resets_at"`
	}
	var in struct {
		Limits struct {
			FiveHour *window `json:"five_hour"`
			SevenDay *window `json:"seven_day"`
		} `json:"rate_limits"`
	}
	if err := json.Unmarshal(b, &in); err != nil {
		return nil, err
	}
	r := Reading{ReadAt: now.UnixNano()}
	add := func(w *window, minutes int) {
		if w == nil || w.Used == nil || !valid(*w.Used) {
			return
		}
		r.Windows = append(r.Windows, Window{minutes, *w.Used, int64(w.Resets)})
		r.Reached = r.Reached || *w.Used >= 100
	}
	add(in.Limits.FiveHour, 5*60)
	add(in.Limits.SevenDay, 7*24*60)
	if len(r.Windows) == 0 {
		return nil, nil
	}
	return &r, nil
}

// Merge keeps the highest use seen in the same window: usage only grows until the reset, and an
// idle session repeats the older number it knows.
func Merge(old *Reading, r Reading) Reading {
	if old == nil {
		return r
	}
	for i, w := range r.Windows {
		for _, o := range old.Windows {
			if o.Minutes == w.Minutes && o.ResetsAt == w.ResetsAt && o.UsedPercent > w.UsedPercent {
				r.Windows[i].UsedPercent = o.UsedPercent
				r.Reached = r.Reached || o.UsedPercent >= 100
			}
		}
	}
	return r
}

func valid(p float64) bool { return !math.IsNaN(p) && p >= 0 && p <= 1000 }
