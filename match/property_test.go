package match

import (
	"fmt"
	"testing"

	"github.com/VideoGameOutlaw/tetherline/netsim"
)

// randomConfig draws a match from a seed: player and spectator counts,
// rollback or lockstep, delays, clock skew and drift, and a network that
// may lose, duplicate, reorder, throttle and spike.
func randomConfig(seed uint64) Config {
	r := seed*0x9e3779b97f4a7c15 + 0x632be59bd9b4e019
	draw := func(n uint64) int64 {
		r ^= r << 13
		r ^= r >> 7
		r ^= r << 17
		return int64(r % n)
	}
	players := int(2 + draw(3))
	spectators := int(draw(3))
	cfg := Config{Players: players, Spectators: spectators, Seed: seed, Frames: int(120 + draw(240))}
	cfg.InputDelay = int(draw(4))
	if draw(4) == 0 {
		cfg.MaxPrediction = 0 // delay-based
	} else {
		cfg.MaxPrediction = int(2 + draw(10))
	}
	cfg.ChecksumBlock = int(1 + draw(24))
	lat := draw(120000)
	cfg.Net = netsim.Conditions{
		LatencyUS: lat, JitterUS: draw(uint64(lat/2 + 1)),
		Loss: int(draw(250)), Dup: int(draw(150)), Reorder: int(draw(300)),
	}
	if draw(4) == 0 {
		cfg.Net.BandwidthBps = 40000 + draw(400000)
	}
	if draw(3) == 0 {
		cfg.Net.SpikeEveryUS = 200000 + draw(800000)
		cfg.Net.SpikeLenUS = draw(150000)
		cfg.Net.SpikeExtraUS = draw(300000)
	}
	n := players + spectators
	for i := 0; i < n; i++ {
		cfg.StartUS = append(cfg.StartUS, draw(400000))
		cfg.TickUS = append(cfg.TickUS, FrameUS-400+draw(800))
	}
	cfg.NoTimeSync = draw(5) == 0
	// Short histories make sessions drop old frames many times per match.
	cfg.History = int(draw(48))
	return cfg
}

// TestConfirmedStateEqualsReplay is the central property: whatever the
// inputs and the network, every endpoint's confirmed state at every frame
// equals a single-machine replay of the same inputs.
func TestConfirmedStateEqualsReplay(t *testing.T) {
	seeds := 2000
	if testing.Short() {
		seeds = 300
	}
	for s := 0; s < seeds; s++ {
		cfg := randomConfig(uint64(s))
		m, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Run(); err != nil {
			t.Fatalf("seed %d (%s): %v", s, describe(cfg), err)
		}
		if err := m.Verify(); err != nil {
			t.Fatalf("seed %d (%s): %v", s, describe(cfg), err)
		}
		for _, e := range m.Ends {
			if d := e.S.Desync(); d != nil {
				t.Fatalf("seed %d: false desync %v", s, d)
			}
		}
	}
}

func describe(c Config) string {
	return fmt.Sprintf("%dp+%ds delay %d pred %d block %d net %+v sync %v", c.Players, c.Spectators, c.InputDelay, c.MaxPrediction, c.ChecksumBlock, c.Net, !c.NoTimeSync)
}

// TestDesyncPinpointed injects a divergence into one peer's step at a known
// frame. Every other endpoint must report exactly the next frame's state as
// the first difference, soon after it is confirmed.
func TestDesyncPinpointed(t *testing.T) {
	for s := 0; s < 200; s++ {
		cfg := randomConfig(uint64(s) + 100000)
		cfg.Frames = 400
		cfg.Net.SpikeEveryUS = 0
		cfg.Net.BandwidthBps = 0
		victim := s % cfg.Players
		at := 150 + s%37
		cfg.Fault = &Fault{Endpoint: victim, Frame: at}
		m, err := New(cfg)
		if err != nil {
			t.Fatal(err)
		}
		if err := m.Run(); err != nil {
			t.Fatalf("seed %d: %v", s, err)
		}
		k := cfg.ChecksumBlock
		if k == 0 {
			k = 16
		}
		for _, e := range m.Ends {
			if e.ID == victim {
				continue
			}
			talks := e.ID == 0 || victim == 0 || e.ID < 4
			if !talks {
				continue
			}
			d := e.S.Desync()
			if d == nil {
				t.Fatalf("seed %d: endpoint %d missed the desync on %d at frame %d", s, e.ID, victim, at)
			}
			if d.Frame != at+1 {
				t.Fatalf("seed %d: endpoint %d blamed frame %d, fault was in step %d", s, e.ID, d.Frame, at)
			}
			// Detection waits for the frame to be confirmed on both sides,
			// for the block to fill and for the report to travel: at most
			// one block, the prediction window, the input delay and three
			// worst-case one-way trips, plus slack for lost packets.
			trips := 3 * int((cfg.Net.LatencyUS+cfg.Net.JitterUS)/FrameUS)
			bound := at + 1 + k + cfg.MaxPrediction + cfg.InputDelay + trips + 20
			if d.DetectedAt > bound {
				t.Logf("seed %d: %s", s, describe(cfg))
			}
			if d.DetectedAt > bound {
				t.Fatalf("seed %d: detected at %d, bound %d", s, d.DetectedAt, bound)
			}
		}
	}
}

func TestSpectatorsMatch(t *testing.T) {
	m := run(t, Config{Players: 3, Spectators: 2, Seed: 9, InputDelay: 2, MaxPrediction: 7, Frames: 600,
		Net: netsim.Conditions{LatencyUS: 40000, JitterUS: 20000, Loss: 80}})
	for _, e := range m.Ends[3:] {
		if len(e.Sums) <= 600 || e.S.Stats().Rollbacks != 0 {
			t.Fatalf("spectator %d: %d frames, %d rollbacks", e.ID, len(e.Sums), e.S.Stats().Rollbacks)
		}
	}
}

// TestLockstepNeverRollsBack checks the delay-based mode does what it says.
func TestLockstepNeverRollsBack(t *testing.T) {
	m := run(t, Config{Players: 2, Seed: 4, InputDelay: 3, MaxPrediction: 0, Frames: 600,
		Net: netsim.Conditions{LatencyUS: 50000, JitterUS: 10000, Loss: 50}})
	for _, e := range m.Ends {
		st := e.S.Stats()
		if st.Rollbacks != 0 || st.Steps != st.Frames {
			t.Fatalf("lockstep resimulated: %+v", st)
		}
		if st.Stalls == 0 {
			t.Fatal("100 ms RTT with 3 frames of delay must stall sometimes")
		}
	}
}

// TestTimeSyncCloses starts one peer 30 frames early. It runs ahead until
// the prediction limit, then frame-advantage balancing slows it until both
// run together, so rollbacks stay shallow. Without balancing it keeps the
// lead and every misprediction costs a deep rollback.
func TestTimeSyncCloses(t *testing.T) {
	cfg := Config{Players: 2, Seed: 5, InputDelay: 1, MaxPrediction: 8, Frames: 1500,
		Net: netsim.Conditions{LatencyUS: 10000, JitterUS: 2000}, StartUS: []int64{0, 30 * FrameUS}}
	m := run(t, cfg)
	a, b := m.Ends[0].S, m.Ends[1].S
	if gap := a.Frame() - b.Frame(); gap < -2 || gap > 2 {
		t.Fatalf("frames %d and %d after sync", a.Frame(), b.Frame())
	}
	synced := a.Stats()
	if synced.Skips < 5 {
		t.Fatalf("early peer never slowed: %+v", synced)
	}
	cfg.NoTimeSync = true
	m = run(t, cfg)
	a, b = m.Ends[0].S, m.Ends[1].S
	free := a.Stats()
	if gap := a.Frame() - b.Frame(); gap < 5 {
		t.Fatalf("without time sync the lead should persist, gap %d", gap)
	}
	t.Logf("synced %d frames resimulated in %d rollbacks; unsynced %d in %d", synced.ResimFrames, synced.Rollbacks, free.ResimFrames, free.Rollbacks)
	if free.ResimFrames < 3*synced.ResimFrames {
		t.Fatal("time sync did not make rollbacks cheaper")
	}
}

// TestRedundancyRecoversLoss uses heavy loss with no retransmission other
// than redundancy; the match must still finish.
func TestRedundancyRecoversLoss(t *testing.T) {
	run(t, Config{Players: 4, Seed: 6, InputDelay: 2, MaxPrediction: 8, Frames: 600,
		Net: netsim.Conditions{LatencyUS: 30000, JitterUS: 10000, Loss: 400}})
}

func TestSameSeedSameMatch(t *testing.T) {
	cfg := randomConfig(77)
	a, b := run(t, cfg), run(t, cfg)
	for i := range a.Ends {
		if a.Ends[i].S.Stats() != b.Ends[i].S.Stats() {
			t.Fatal("a seeded match is not reproducible")
		}
	}
}

// TestDesyncDetectedWithinBlock: on a quiet network (5 ms one way, up to
// 2 ms jitter, no loss, one frame of input delay) every endpoint reports
// the mismatch at most one checksum block plus three frames after the
// divergent state, wherever in a block the fault falls.
func TestDesyncDetectedWithinBlock(t *testing.T) {
	for _, k := range []int{1, 4, 16, 32} {
		for at := 100; at < 100+k+1; at++ {
			m, err := New(Config{Players: 2, Seed: uint64(at), Net: lan(), InputDelay: 1, MaxPrediction: 8,
				ChecksumBlock: k, Frames: 300, Fault: &Fault{Endpoint: 1, Frame: at}})
			if err != nil {
				t.Fatal(err)
			}
			if err := m.Run(); err != nil {
				t.Fatal(err)
			}
			for _, e := range m.Ends {
				d := e.S.Desync()
				if d == nil || d.Frame != at+1 {
					t.Fatalf("k=%d at=%d endpoint %d: %v", k, at, e.ID, d)
				}
				if lag := d.DetectedAt - d.Frame; lag > k+3 {
					t.Fatalf("k=%d at=%d endpoint %d: detected %d frames after the divergent state", k, at, e.ID, lag)
				}
				if len(d.Inputs) != 2 {
					t.Fatal("report lacks the inputs of the step")
				}
			}
		}
	}
}
