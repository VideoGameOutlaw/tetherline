package match

import (
	"testing"

	"github.com/VideoGameOutlaw/tetherline/netsim"
)

// TestLongMatchDropsHistory plays 6,000 frames on a lossy network with two
// spectators. Sessions must keep only recent history, behave exactly as
// sessions that keep everything (same counters, so the same packets), and
// still confirm the replayed states.
func TestLongMatchDropsHistory(t *testing.T) {
	cfg := Config{Players: 3, Spectators: 2, Seed: 21, InputDelay: 1, MaxPrediction: 8, Frames: 6000,
		Net: netsim.Conditions{LatencyUS: 50000, JitterUS: 20000, Loss: 100, Dup: 50, Reorder: 100}}
	m := run(t, cfg)
	for _, e := range m.Ends {
		s := e.S
		if s.HistoryStart() < 4000 || len(s.Checksums()) > 1200 {
			t.Fatalf("endpoint %d holds frames %d to %d", e.ID, s.HistoryStart(), s.Finalized())
		}
	}
	cfg.History = -1
	full := run(t, cfg)
	for i, e := range full.Ends {
		if e.S.HistoryStart() != 0 || e.S.Stats() != m.Ends[i].S.Stats() {
			t.Fatalf("endpoint %d: dropping history changed the session: %+v vs %+v", e.ID, m.Ends[i].S.Stats(), e.S.Stats())
		}
	}
}

// TestLateSpectator joins a spectator twenty seconds into the match. The
// host keeps the inputs it has not acknowledged, so the spectator replays
// from frame 0, catches up and confirms the same states.
func TestLateSpectator(t *testing.T) {
	m := run(t, Config{Players: 2, Spectators: 1, Seed: 8, InputDelay: 1, MaxPrediction: 8, Frames: 2400,
		Net:     netsim.Conditions{LatencyUS: 30000, JitterUS: 10000, Loss: 50},
		StartUS: []int64{0, 0, 20_000_000}})
	sp := m.Ends[2].S
	if sp.Finalized() <= 2400 || sp.Frame() < m.Ends[0].S.Frame()-8 {
		t.Fatalf("spectator at %d, host at %d", sp.Frame(), m.Ends[0].S.Frame())
	}
}

// TestTimeSyncAsymmetricLatency: 20 ms one way, 180 ms the other, with
// either clock running 1.2% fast or neither. One-way delays cannot be told
// apart from a round trip, so the peers settle at a fixed offset; what
// matters is that it is stable. Only the faster clock sits out ticks, about
// as many as its drift needs, the slower one never does, nobody stalls for
// long and the frame counts stay together.
func TestTimeSyncAsymmetricLatency(t *testing.T) {
	for _, fast := range []int{-1, 0, 1} {
		for _, jitter := range []int64{0, 10000} {
			cfg := Config{Players: 2, Seed: 3, InputDelay: 1, MaxPrediction: 8, Frames: 3600,
				Net: netsim.Conditions{LatencyUS: 20000, JitterUS: jitter}, TickUS: []int64{FrameUS, FrameUS}}
			if fast >= 0 {
				cfg.TickUS[1-fast] = FrameUS + 200
			}
			m, err := New(cfg)
			if err != nil {
				t.Fatal(err)
			}
			m.Net.SetLink(1, 0, netsim.Conditions{LatencyUS: 180000, JitterUS: jitter})
			if err := m.Run(); err != nil {
				t.Fatal(err)
			}
			if err := m.Verify(); err != nil {
				t.Fatal(err)
			}
			drift := 3600 * 200 / FrameUS // ticks the fast clock gains
			for i, e := range m.Ends {
				st := e.S.Stats()
				want := 0
				if i == fast {
					want = drift
				}
				t.Logf("fast %d jitter %d: endpoint %d skipped %d, stalled %d, deepest rollback %d", fast, jitter, i, st.Skips, st.Stalls, st.MaxRollback)
				if st.Skips < want-12 || st.Skips > want+12 {
					t.Fatalf("fast %d jitter %d: endpoint %d skipped %d ticks, want about %d", fast, jitter, i, st.Skips, want)
				}
				if st.Stalls > st.Ticks/100 {
					t.Fatalf("fast %d jitter %d: endpoint %d stalled %d of %d ticks", fast, jitter, i, st.Stalls, st.Ticks)
				}
			}
			if d := m.Ends[0].S.Frame() - m.Ends[1].S.Frame(); d < -12 || d > 12 {
				t.Fatalf("fast %d jitter %d: frames %d and %d", fast, jitter, m.Ends[0].S.Frame(), m.Ends[1].S.Frame())
			}
		}
	}
}
