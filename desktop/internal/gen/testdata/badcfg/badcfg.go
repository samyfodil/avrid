// Package badcfg has an avrid.json with a misspelt field.
package badcfg

import "github.com/samyfodil/avrid/desktop"

type Calc struct{}

func (*Calc) Add(a, b int) int { return a + b }

var _ = desktop.Options{Bind: []any{&Calc{}}}
