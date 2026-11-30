package update

import "strings"

// Channel selects which releases are offered ("update_channel" in config.json).
type Channel string

const (
	// Stable only takes final versions: no version suffix and not flagged prerelease on GitHub.
	Stable Channel = "stable"
	// Beta also takes prereleases (release candidates).
	Beta Channel = "beta"
)

// ParseChannel reads the config value. Anything other than "stable" or "beta" (including empty)
// returns "", which means "deduce it from the running version".
func ParseChannel(s string) Channel {
	switch c := Channel(strings.ToLower(strings.TrimSpace(s))); c {
	case Stable, Beta:
		return c
	}
	return ""
}

// resolve returns the channel to use for the running version. Without an explicit choice it is
// deduced as before channels existed: a prerelease build stays in beta, a final one in stable.
func (ch Channel) resolve(current string) Channel {
	if c := ParseChannel(string(ch)); c != "" {
		return c
	}
	if v, ok := Parse(current); ok && v.Pre != "" {
		return Beta
	}
	return Stable
}

// accepts reports whether a release with version v (flagged prerelease on GitHub or not)
// belongs to the channel. The GitHub flag counts even when the tag has no suffix.
func (ch Channel) accepts(v Version, prerelease bool) bool {
	return ch == Beta || (v.Pre == "" && !prerelease)
}
