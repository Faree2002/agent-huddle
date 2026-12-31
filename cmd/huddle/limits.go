package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"path/filepath"
	"strings"
	"time"

	"github.com/Faree2002/agent-huddle/internal/config"
	"github.com/Faree2002/agent-huddle/internal/install"
	"github.com/Faree2002/agent-huddle/internal/limits"
	"github.com/Faree2002/agent-huddle/internal/providers"
	"github.com/Faree2002/agent-huddle/internal/providers/claudecode"
	"github.com/Faree2002/agent-huddle/internal/providers/codex"
	"github.com/Faree2002/agent-huddle/internal/setup"
)

// runStatusLine is Claude Code's status line: it keeps the plan limits from the input, nothing
// else, and shows them. Any problem ends in an empty bar.
func runStatusLine(in io.Reader, out io.Writer) {
	b, err := io.ReadAll(io.LimitReader(in, 1<<20))
	if err != nil {
		return
	}
	r, err := limits.FromStatusLine(b, time.Now())
	if err != nil || r == nil {
		return
	}
	if dir, err := config.DataDir(); err == nil {
		old, _ := limits.Load(dir, claudecode.ID)
		*r = limits.Merge(old, *r)
		_ = limits.Save(dir, claudecode.ID, *r)
	}
	fmt.Fprintln(out, describeWindows(r))
}

func describeWindows(r *limits.Reading) string {
	var parts []string
	for _, w := range r.Windows {
		name := "uso"
		switch {
		case w.Minutes > 0 && w.Minutes%1440 == 0:
			name = fmt.Sprintf("%d d", w.Minutes/1440)
		case w.Minutes > 0:
			name = fmt.Sprintf("%d h", w.Minutes/60)
		}
		if w.ResetsAt > 0 && w.ResetsAt <= time.Now().Unix() {
			parts = append(parts, name+": ya se reinició")
			continue
		}
		parts = append(parts, fmt.Sprintf("%s: %.0f %%", name, w.UsedPercent))
	}
	if len(parts) == 0 && r.Reached {
		return "llegó al límite"
	}
	return strings.Join(parts, " · ")
}

func runLimits(args []string) error {
	dir, err := config.DataDir()
	if err != nil {
		return err
	}
	switch strings.Join(args, " ") {
	case "":
		for _, a := range providers.All() {
			r, err := limits.Load(dir, a.Info().ID)
			if err != nil {
				return err
			}
			text := "sin datos"
			if r != nil {
				text = describeWindows(r) + " (leído " + time.Unix(0, r.ReadAt).Format("2006-01-02 15:04") + ")"
			}
			fmt.Printf("%s: %s\n", a.Info().Name, text)
		}
		return nil
	case "codex":
		r, err := limits.Codex(context.Background(), time.Now)
		if err != nil {
			return err
		}
		fmt.Println("Codex:", describeWindows(r))
		return limits.Save(dir, codex.ID, *r)
	case "claude on", "claude off":
		on := args[1] == "on"
		path, err := install.Claude.Path()
		if err != nil {
			return err
		}
		self, err := selfPath()
		if err != nil {
			return err
		}
		res, err := install.SetStatusLine(path, setup.HookExe(filepath.Dir(self)), on, false)
		if err != nil {
			return err
		}
		if res.Unchanged {
			fmt.Println("Sin cambios.")
			return nil
		}
		fmt.Println("Archivo:", res.SettingsPath)
		fmt.Print(res.DescribeChanges())
		if res.BackupPath != "" {
			fmt.Println("\nBackup:", res.BackupPath)
		}
		return nil
	}
	return errors.New("uso: huddle limits [codex | claude on | claude off]")
}
