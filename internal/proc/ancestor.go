package proc

import (
	"os"
	"strings"
)

// maxAncestorDepth bounds the walk: a hook runs a few levels below its AI tool.
const maxAncestorDepth = 12

// Ancestor returns the pid of the closest ancestor of this process whose program is called name
// (".exe" is optional), or 0 when there is none. It never guesses another process.
func Ancestor(name string) int {
	return ancestorOf(os.Getpid(), name, processTable())
}

type process struct {
	parent int
	name   string
}

func ancestorOf(pid int, name string, table map[int]process) int {
	seen := map[int]bool{pid: true}
	for i := 0; i < maxAncestorDepth; i++ {
		pid = table[pid].parent
		p, ok := table[pid]
		if !ok || pid <= 1 || seen[pid] {
			return 0
		}
		seen[pid] = true
		if strings.EqualFold(strings.TrimSuffix(strings.ToLower(p.name), ".exe"), name) {
			return pid
		}
	}
	return 0
}
