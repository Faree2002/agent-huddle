//go:build race

package conformance

// raceEnabled: the race detector slows code ~10x, so latency budgets are not meaningful.
const raceEnabled = true
