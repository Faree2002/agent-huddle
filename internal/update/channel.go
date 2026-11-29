package update

// Channel selects which releases are offered.
type Channel string

const (
	// Stable only takes final versions.
	Stable Channel = "stable"
	// Beta also takes prereleases (release candidates).
	Beta Channel = "beta"
)

// resolve returns the channel to use for the running version.
func (ch Channel) resolve(current string) Channel {
	if v, ok := Parse(current); ok && v.Pre != "" {
		return Beta
	}
	return Stable
}

// accepts reports whether a release with version v belongs to the channel.
func (ch Channel) accepts(v Version, prerelease bool) bool {
	return ch == Beta || v.Pre == ""
}
