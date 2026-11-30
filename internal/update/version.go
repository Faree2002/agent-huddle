package update

import (
	"strconv"
	"strings"
)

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
