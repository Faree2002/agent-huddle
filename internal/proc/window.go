package proc

import "strings"

// pickWindow chooses, among the windows of one program (the last used first), the one that works in
// dir, by its title: editors show there the folder they have open, as in "main.go - agent-huddle -
// Visual Studio Code". dir may be inside that folder, so its parents count too, the closest first.
// It is sure when there is only one window or only one shows any of those folders; otherwise the
// result is just the best candidate. It returns -1 without windows.
func pickWindow(titles []string, dir string) (index int, sure bool) {
	if len(titles) == 0 {
		return -1, false
	}
	if len(titles) == 1 {
		return 0, true
	}
	best, matches := 0, map[int]bool{}
	folders := strings.FieldsFunc(dir, func(r rune) bool { return r == '/' || r == '\\' })
	for i := len(folders) - 1; i >= 0; i-- {
		for w, title := range titles {
			if !matches[w] && showsFolder(title, folders[i]) {
				if len(matches) == 0 {
					best = w
				}
				matches[w] = true
			}
		}
	}
	return best, len(matches) == 1
}

// showsFolder reports whether one of the parts of a window title is that folder. VS Code may add
// " (Workspace)" or a remote, as in "agent-huddle [WSL: Ubuntu]".
func showsFolder(title, folder string) bool {
	for _, part := range strings.Split(strings.ReplaceAll(title, " – ", " - "), " - ") {
		part = strings.TrimSpace(part)
		if i := strings.LastIndex(part, " ["); i > 0 && strings.HasSuffix(part, "]") {
			part = part[:i]
		}
		if strings.EqualFold(strings.TrimSuffix(part, " (Workspace)"), folder) {
			return true
		}
	}
	return false
}
