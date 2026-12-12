// Package twin binds two types of one name.
package twin

import (
	"github.com/samyfodil/avrid/desktop"
	"github.com/samyfodil/avrid/desktop/internal/gen/testdata/twin/other"
)

type Calc struct{}

func (*Calc) Sub(a, b int) int { return a - b }

var _ = desktop.Options{Bind: []any{&Calc{}, &other.Calc{}}}
