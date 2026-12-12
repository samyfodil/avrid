// Package dynamic binds a value whose type is not known until it runs.
package dynamic

import "github.com/samyfodil/avrid/desktop"

func options(x any) desktop.Options { return desktop.Options{Bind: []any{x}} }
