// Package notnamed binds a value that is not a pointer to a named type.
package notnamed

import "github.com/samyfodil/avrid/desktop"

var _ = desktop.Options{Bind: []any{new(map[string]int)}}
