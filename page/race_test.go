//go:build race

package page

func init() { underRace = true }
