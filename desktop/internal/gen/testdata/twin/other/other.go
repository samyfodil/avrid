// Package other has a Calc of its own.
package other

type Calc struct{}

func (*Calc) Add(a, b int) int { return a + b }
