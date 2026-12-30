//go:build !windows

package proc

import (
	"context"
	"os/exec"
	"path"
	"strconv"
	"strings"
	"time"
)

// processTable asks ps, which Linux and macOS both have.
func processTable() map[int]process {
	m := processPaths()
	for pid, p := range m {
		p.name = path.Base(p.name)
		m[pid] = p
	}
	return m
}

// processPaths is the same table with the names as ps gives them: on macOS, full paths.
func processPaths() map[int]process {
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-A", "-o", "pid=,ppid=,comm=").Output()
	if err != nil {
		return nil
	}
	return parsePS(string(out))
}

func parsePS(out string) map[int]process {
	m := map[int]process{}
	for _, l := range strings.Split(out, "\n") {
		f := strings.Fields(l)
		if len(f) < 3 {
			continue
		}
		pid, err1 := strconv.Atoi(f[0])
		ppid, err2 := strconv.Atoi(f[1])
		if err1 == nil && err2 == nil {
			m[pid] = process{ppid, strings.Join(f[2:], " ")}
		}
	}
	return m
}
