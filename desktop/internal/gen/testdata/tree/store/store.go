// Package store has a Calc too, and the items it keeps.
package store

type Calc struct{}

type Item struct {
	Name string `json:"name"`
}

func (*Calc) Add(a, b int) int { return a + b }

func (*Calc) Keep(it Item) {}
