package steps

import (
	"math"
	"testing"
)

func TestRunWithinBudget(t *testing.T) {
	m := New(10)
	if !m.Run(func() { m.Charge(10) }) {
		t.Fatal("Run reports exhaustion within the budget")
	}
	if m.Spent() != 10 {
		t.Fatalf("spent %d, want 10", m.Spent())
	}
}

func TestRunStopsAtExhaustingCharge(t *testing.T) {
	m := New(10)
	after := false
	if m.Run(func() {
		m.Charge(11)
		after = true
	}) {
		t.Fatal("Run reports success after the budget ran out")
	}
	if after {
		t.Fatal("work went on after the exhausting charge")
	}
}

func TestRunReportsExhaustionRecoveredInside(t *testing.T) {
	m := New(10)
	if m.Run(func() {
		defer func() { _ = recover() }()
		m.Charge(11)
	}) {
		t.Fatal("Run reports success when f recovered the exhaustion itself")
	}
}

func TestRunPassesOtherPanics(t *testing.T) {
	other := New(1)
	m := New(10)
	for _, p := range []any{"boom", exhausted{other}} {
		func() {
			defer func() {
				if r := recover(); r != p {
					t.Errorf("recovered %v, want %v", r, p)
				}
			}()
			m.Run(func() { panic(p) })
			t.Errorf("Run swallowed panic %v", p)
		}()
	}
}

func TestNilMeterHasNoBudget(t *testing.T) {
	var m *Meter
	m.Charge(1 << 62)
}

func TestChargeSaturates(t *testing.T) {
	m := New(math.MaxInt64 - 1)
	if !m.Run(func() { m.Charge(math.MaxInt64 - 1) }) {
		t.Fatal("Run reports exhaustion within the budget")
	}
	if m.Run(func() { m.Charge(math.MaxInt64) }) {
		t.Fatal("an overflowing charge did not exhaust the meter")
	}
	if m.Spent() != math.MaxInt64 {
		t.Fatalf("spent %d, want %d", m.Spent(), int64(math.MaxInt64))
	}
}

func TestBudget(t *testing.T) {
	m := New(10)
	m.Run(func() { m.Charge(11) })
	if m.Budget() != 10 || m.Spent() != 11 {
		t.Fatalf("budget %d, spent %d, want 10 and 11", m.Budget(), m.Spent())
	}
}
