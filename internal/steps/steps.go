// Package steps counts work against a budget, so that a computation whose
// cost depends on its input stops after a fixed amount of work.
package steps

import "math"

// Meter counts steps spent against a budget. Charge on a nil *Meter does
// nothing, so that code without a budget passes nil. The other methods need
// a Meter. A Meter is not safe for concurrent use.
type Meter struct {
	budget, spent int64
}

// exhausted is the panic value of Charge.
type exhausted struct{ m *Meter }

// New returns a Meter that allows budget steps.
func New(budget int64) *Meter {
	return &Meter{budget: budget}
}

// Charge spends n steps. Once more steps are spent than the budget allows,
// it panics, so that the computation stops at once wherever it is; Run
// recovers the panic.
func (m *Meter) Charge(n int64) {
	if m == nil {
		return
	}
	if n > math.MaxInt64-m.spent {
		m.spent = math.MaxInt64
	} else {
		m.spent += n
	}
	if m.spent > m.budget {
		panic(exhausted{m})
	}
}

// Run calls f, which charges m, and reports whether f finished within the
// budget. Any other panic, that of Charge on another Meter included, passes
// on.
func (m *Meter) Run(f func()) (ok bool) {
	defer func() {
		if r := recover(); r != nil {
			if e, stop := r.(exhausted); !stop || e.m != m {
				panic(r)
			}
			ok = false
		}
	}()
	f()
	// Code inside f, for example an extension, can recover the panic of Charge
	// and return normally, so we check the budget instead of the return.
	return m.spent <= m.budget
}

// Spent returns the steps charged so far.
func (m *Meter) Spent() int64 {
	return m.spent
}

// Budget returns the steps m allows.
func (m *Meter) Budget() int64 {
	return m.budget
}
