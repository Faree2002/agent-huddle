package main

// noArgs is what huddle does when it is started without a command.
type noArgs int

const (
	noArgsSetup  noArgs = iota // Windows, a person double-clicked huddle.exe: guided installer
	noArgsUsage                // a person at a terminal (Linux, macOS): print the usage
	noArgsSilent               // no console: e.g. a hook entry that lost its "args"; never read stdin or block
)

func (a noArgs) String() string {
	return [...]string{"setup", "usage", "silent"}[a]
}

// noArgsAction decides what to do without arguments. Claude Code runs hooks with stdin piped, so
// a hook whose arguments were dropped must not start the interactive installer (it would wait for
// answers and could create shortcuts); it exits 0 without output instead.
func noArgsAction(goos string, interactive bool) noArgs {
	switch {
	case !interactive:
		return noArgsSilent
	case goos == "windows":
		return noArgsSetup
	default:
		return noArgsUsage
	}
}
