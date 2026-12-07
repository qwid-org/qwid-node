//go:build race

package blocks

// raceEnabled: the race detector slows code unevenly, so wall-time ratios
// are not measured under -race.
const raceEnabled = true
