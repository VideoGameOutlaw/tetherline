package lab

import (
	"bytes"
	"encoding/xml"
	"testing"
)

func TestLockstepDelay(t *testing.T) {
	for _, c := range []struct{ rtt, jitter, want int }{{0, 0, 1}, {20, 0, 2}, {100, 0, 4}, {100, 20, 6}, {250, 20, 10}} {
		if got := LockstepDelay(c.rtt, c.jitter); got != c.want {
			t.Fatalf("LockstepDelay(%d, %d) = %d, want %d", c.rtt, c.jitter, got, c.want)
		}
	}
}

func TestMeasureIsReproducible(t *testing.T) {
	Seeds = []uint64{1}
	a, err := Measure("rollback", 100, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := Measure("rollback", 100, 0, 0)
	if a != b || a.MeanDepth != 2 || a.LocalMs > 30 {
		t.Fatalf("%+v", a)
	}
	d, _ := Measure("delay", 100, 0, 0)
	if d.ResimPct != 0 || d.InputDelay != 4 || d.LocalMs < 60 {
		t.Fatalf("%+v", d)
	}
}

func TestSVGIsWellFormed(t *testing.T) {
	var buf bytes.Buffer
	c := Chart{Title: "a < b", XLabel: "x", YLabel: "y", Series: []Series{{Name: "s", Color: "#000", X: []float64{0, 50}, Y: []float64{1, 7}}}}
	if err := c.WriteSVG(&buf); err != nil {
		t.Fatal(err)
	}
	d := xml.NewDecoder(&buf)
	for {
		if _, err := d.Token(); err != nil {
			if err.Error() == "EOF" {
				break
			}
			t.Fatal(err)
		}
	}
	if niceMax(7.35) != 10 || niceMax(0.3) != 0.5 {
		t.Fatal("axis rounding")
	}
}
