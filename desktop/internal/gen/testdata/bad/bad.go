// Package bad has types that cannot be bound.
package bad

type Variadic struct{}

func (*Variadic) Join(s ...string) string { return "" }

type Chan struct{}

func (*Chan) Send(c chan int) {}

type Two struct{}

func (*Two) Pair() (int, int) { return 1, 2 }

type ErrFirst struct{}

func (*ErrFirst) Load() (error, int) { return nil, 0 }

type Keys struct{}

func (*Keys) Look(m map[[2]int]string) {}

type Complex struct{}

func (*Complex) Root() complex128 { return 0 }

type Hidden struct{}

func (*Hidden) hidden() {}

type Generic[T any] struct{}

func (*Generic[T]) Get() int { return 0 }
