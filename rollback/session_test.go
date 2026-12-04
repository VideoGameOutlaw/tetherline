package rollback

import (
	"testing"

	"github.com/VideoGameOutlaw/tetherline/arena"
	"github.com/VideoGameOutlaw/tetherline/game"
)

func pair(t *testing.T, delay, pred int) (*Session, *Session) {
	t.Helper()
	a, err := New(Config{Players: 2, Local: 0, Peers: []int{1}, InputDelay: delay, MaxPrediction: pred}, arena.New(2, 1))
	if err != nil {
		t.Fatal(err)
	}
	b, err := New(Config{Players: 2, Local: 1, Peers: []int{0}, InputDelay: delay, MaxPrediction: pred}, arena.New(2, 1))
	if err != nil {
		t.Fatal(err)
	}
	return a, b
}

func deliver(now int64, from, to *Session) {
	for _, o := range from.Flush(now) {
		to.Receive(now, o.Data)
	}
}

func replay(inputs [][]game.Input, frames int) []uint64 {
	g := arena.New(2, 1)
	var out []uint64
	for f := 0; f <= frames; f++ {
		out = append(out, g.Checksum())
		if f < frames {
			g.Step([]game.Input{inputs[0][f], inputs[1][f]})
		}
	}
	return out
}

// TestPredictionRepeatsLast holds back b's packets: a must predict b's
// last confirmed input for every frame it runs ahead.
func TestPredictionRepeatsLast(t *testing.T) {
	a, b := pair(t, 0, 8)
	b.Tick(0, arena.Left|arena.Fire)
	deliver(0, b, a)
	a.Tick(0, 0)
	for i := 1; i <= 5; i++ {
		a.Tick(int64(i)*16667, 0)
	}
	for f := 1; f < a.Frame(); f++ {
		used, confirmed, _ := a.Predicted(1, f)
		if used != arena.Left|arena.Fire || confirmed {
			t.Fatalf("frame %d predicted %v", f, used)
		}
	}
	if a.Frame() != 6 {
		t.Fatalf("frame %d", a.Frame())
	}
}

// TestPartialMatchIsCorrected: b's late input differs from the prediction
// in one bit only. a must still roll back and end at the replayed state.
func TestPartialMatchIsCorrected(t *testing.T) {
	a, b := pair(t, 0, 8)
	b.Tick(0, arena.Left)
	deliver(0, b, a)
	for i := 0; i < 4; i++ {
		a.Tick(int64(i)*16667, arena.Right)
	}
	for i := 1; i < 4; i++ {
		b.Tick(int64(i)*16667, arena.Left|arena.Fire) // same direction, one more bit
	}
	deliver(70000, b, a)
	a.Tick(70000, arena.Right)
	st := a.Stats()
	if st.Rollbacks != 1 || st.LastRollback != 3 {
		t.Fatalf("expected one rollback of 3 frames: %+v", st)
	}
	_, _, wrong := a.Predicted(1, 1)
	if !wrong {
		t.Fatal("frame 1 should be recorded as mispredicted")
	}
	in := [][]game.Input{a.Inputs(0), a.Inputs(1)}
	ref := replay(in, 4)
	sums := a.Checksums()
	if len(sums) != 5 {
		t.Fatalf("%d confirmed frames, want 5", len(sums))
	}
	for f, s := range sums {
		if s != ref[f] {
			t.Fatalf("frame %d differs after rollback", f)
		}
	}
}

// TestPredictionLimitStalls: with nothing from the peer, a runs exactly
// MaxPrediction frames ahead and then waits.
func TestPredictionLimitStalls(t *testing.T) {
	for _, pred := range []int{0, 1, 5} {
		a, _ := pair(t, 2, pred)
		for i := 0; i < 20; i++ {
			a.Tick(int64(i)*16667, 0)
		}
		if a.Frame() != pred {
			t.Fatalf("pred %d: ran to frame %d", pred, a.Frame())
		}
	}
}

func TestInputDelay(t *testing.T) {
	a, _ := pair(t, 3, 8)
	a.Tick(0, arena.Up)
	if got := a.Inputs(0); len(got) != 4 || got[3] != arena.Up || got[0] != 0 {
		t.Fatalf("local inputs %v", got)
	}
}

func TestConfigErrors(t *testing.T) {
	g := arena.New(2, 1)
	for _, c := range []Config{
		{Players: 1, Local: 0},
		{Players: 5, Local: 0},
		{Players: 2, Local: 2},
		{Players: 2, Local: 0, Peers: []int{0}},
		{Players: 2, Local: 0, Peers: []int{3}},
		{Players: 2, Local: 0, MaxPrediction: -1},
	} {
		if _, err := New(c, g); err == nil {
			t.Fatalf("accepted %+v", c)
		}
	}
	g.Step(nil)
	if _, err := New(Config{Players: 2, Local: 0}, g); err == nil {
		t.Fatal("accepted a game past frame 0")
	}
}

func TestGarbageIsIgnored(t *testing.T) {
	a, _ := pair(t, 0, 8)
	a.Receive(0, []byte("not a packet"))
	a.Receive(0, nil)
	if a.Stats().Stale != 2 || a.Stats().PacketsRecv != 0 {
		t.Fatalf("%+v", a.Stats())
	}
}
