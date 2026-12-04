package rollback

import (
	"testing"

	"github.com/VideoGameOutlaw/tetherline/arena"
	"github.com/VideoGameOutlaw/tetherline/game"
	"github.com/VideoGameOutlaw/tetherline/wire"
)

// held is how many frames of per-frame history a session holds, counting
// array capacity, which is what memory use follows.
func held(s *Session) int {
	n := cap(s.sums)
	for p := range s.inputs {
		n = max(n, cap(s.inputs[p]), cap(s.used[p]), cap(s.missed[p]))
	}
	for _, p := range s.peers {
		n = max(n, cap(p.sums))
	}
	return n
}

// TestHistoryIsBounded plays 20,000 frames between two sessions whose
// packets arrive every third tick. Inputs, prediction records and checksums
// must be dropped as peers acknowledge them, while the confirmed checksums,
// collected after every tick, still match a single-machine replay.
func TestHistoryIsBounded(t *testing.T) {
	for _, h := range []int{0, 40} {
		a, b := New2(t, h)
		var sums [2][]uint64
		var own [2][]game.Input
		collect := func(i int, s *Session) {
			base := s.HistoryStart()
			sums[i] = append(sums[i], s.Checksums()[len(sums[i])-base:]...)
			own[i] = append(own[i], s.Inputs(i)[len(own[i])-base:]...)
		}
		now := int64(0)
		for i := 0; a.Finalized() < 20000 || b.Finalized() < 20000; i++ {
			a.Tick(now, game.Input(i/7%64))
			b.Tick(now, game.Input(i/11%64))
			collect(0, a)
			collect(1, b)
			if i%3 == 0 {
				deliver(now, a, b)
				deliver(now, b, a)
			}
			now += 16667
		}
		limit := 4*max(h, 256) + 64
		for _, s := range []*Session{a, b} {
			if n := held(s); n > limit {
				t.Fatalf("history %d: holds %d frames after %d, limit %d", h, n, s.Frame(), limit)
			}
			if s.HistoryStart() == 0 {
				t.Fatalf("history %d: nothing was dropped", h)
			}
		}
		ref := replay([][]game.Input{own[0], own[1]}, 20000)
		for i := range sums {
			for f := 0; f <= 20000; f++ {
				if sums[i][f] != ref[f] {
					t.Fatalf("history %d: session %d frame %d differs from the replay", h, i, f)
				}
			}
		}
	}
}

func New2(t *testing.T, history int) (*Session, *Session) {
	t.Helper()
	var s [2]*Session
	for i := range s {
		var err error
		s[i], err = New(Config{Players: 2, Local: i, Peers: []int{1 - i}, InputDelay: 1, MaxPrediction: 8, History: history}, arena.New(2, 1))
		if err != nil {
			t.Fatal(err)
		}
	}
	return s[0], s[1]
}

// TestSilentPeerStallsInBoundedMemory: once the peer stops sending, the
// session runs to the prediction limit and waits; 100,000 more ticks must
// not grow anything.
func TestSilentPeerStallsInBoundedMemory(t *testing.T) {
	a, b := New2(t, 0)
	now := int64(0)
	for i := 0; i < 2000; i++ {
		a.Tick(now, game.Input(i%7))
		b.Tick(now, game.Input(i%5))
		deliver(now, a, b)
		deliver(now, b, a)
		now += 16667
	}
	var frame, n int
	for i := 0; i < 100000; i++ {
		a.Tick(now, game.Input(i%7))
		a.Flush(now)
		now += 16667
		if i == 100 {
			frame, n = a.Frame(), held(a)
		}
	}
	if a.Frame() != frame || a.Stats().Stalls < 99000 {
		t.Fatalf("kept running without the peer: frame %d, then %d", frame, a.Frame())
	}
	if held(a) > n+16 {
		t.Fatalf("history grew from %d to %d frames while stalled", n, held(a))
	}
}

// TestConfirmedInputsAreNeverRewritten: a packet that repeats an already
// confirmed frame with a different input, as a buggy or hostile peer might
// send, must not change history or trigger a rollback; it is counted.
func TestConfirmedInputsAreNeverRewritten(t *testing.T) {
	a, b := pair(t, 0, 8)
	b.Tick(0, arena.Left)
	deliver(0, b, a)
	for i := 0; i < 3; i++ {
		a.Tick(int64(i)*16667, 0)
	}
	forged, _ := wire.Encode(nil, &wire.Packet{From: 1, Seq: 9, AckFrame: -1,
		Inputs: []wire.InputRun{{Player: 1, Start: 0, Inputs: []game.Input{arena.Right, arena.Right}}}})
	a.Receive(50000, forged)
	a.Tick(50000, 0)
	if got := a.Inputs(1); len(got) != 2 || got[0] != arena.Left || got[1] != arena.Right {
		t.Fatalf("inputs of player 2: %v", got)
	}
	st := a.Stats()
	if st.Conflicts != 1 || st.Rollbacks != 1 || st.LastRollback != 2 {
		t.Fatalf("want one conflict and one rollback of 2 frames for the new frame-1 input: %+v", st)
	}
}
