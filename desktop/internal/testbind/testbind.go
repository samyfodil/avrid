// Package testbind has a type the desktop package's tests bind from a
// package of its own.
package testbind

type Box struct{}

type Item struct {
	N int `json:"n"`
}

func (*Box) Open(n int) Item { return Item{N: n} }
