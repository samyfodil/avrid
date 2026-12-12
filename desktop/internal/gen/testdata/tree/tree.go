//go:build treetag

// Package tree binds a type of its own and one of the package under it,
// both named Calc.
package tree

import (
	"github.com/samyfodil/avrid/desktop"
	"github.com/samyfodil/avrid/desktop/internal/gen/testdata/tree/store"
)

type Calc struct{}

func (*Calc) Sub(a, b int) int { return a - b }

func (*Calc) Last() store.Item { return store.Item{} }

var _ = desktop.Options{Bind: []any{&Calc{}, &store.Calc{}}}
