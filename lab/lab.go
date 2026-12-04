// Package lab runs the measurements reported in the README: rollback depth
// and resimulation against round-trip time, perceived input latency of
// rollback against delay-based lockstep, and the CPU cost of resimulating.
// Everything but the CPU figures runs on the virtual clock and is exactly
// reproducible.
package lab

import (
	"fmt"
	"io"
	"time"

	"github.com/VideoGameOutlaw/tetherline/arena"
	"github.com/VideoGameOutlaw/tetherline/game"
	"github.com/VideoGameOutlaw/tetherline/match"
	"github.com/VideoGameOutlaw/tetherline/netsim"
)

// Row is one measured configuration, averaged over seeds.
type Row struct {
	Mode                  string // "rollback" or "delay"
	RTTms, JitterMs       int
	LossPct               int
	InputDelay            int
	RollbacksPerSec       float64
	MeanDepth             float64
	MaxDepth              int
	ResimPct, StallPct    float64
	LocalMs, LocalP95Ms   float64
	RemoteMs, RemoteP95Ms float64
}

// Frames per measured match: one minute of play.
const Frames = 3600

// Seeds per configuration.
var Seeds = []uint64{1, 2, 3}

// LockstepDelay is the input delay a delay-based game needs so that inputs
// usually arrive before they are due: the one-way trip plus the jitter, in
// frames, rounded up, plus one frame for sampling.
func LockstepDelay(rttMs, jitterMs int) int {
	us := int64(rttMs)*500 + int64(jitterMs)*1000
	return int((us+match.FrameUS-1)/match.FrameUS) + 1
}

// Measure runs one configuration over every seed.
func Measure(mode string, rttMs, jitterMs, lossPct int) (Row, error) {
	r := Row{Mode: mode, RTTms: rttMs, JitterMs: jitterMs, LossPct: lossPct}
	cfg := match.Config{Players: 2, Frames: Frames, Net: netsim.Conditions{
		LatencyUS: int64(rttMs) * 500, JitterUS: int64(jitterMs) * 1000, Loss: lossPct * 10,
	}}
	if mode == "rollback" {
		cfg.InputDelay, cfg.MaxPrediction = 1, 8
	} else {
		cfg.InputDelay, cfg.MaxPrediction = LockstepDelay(rttMs, jitterMs), 0
	}
	r.InputDelay = cfg.InputDelay
	n := float64(len(Seeds))
	for _, seed := range Seeds {
		cfg.Seed = seed
		m, err := match.New(cfg)
		if err != nil {
			return r, err
		}
		if err := m.Run(); err != nil {
			return r, err
		}
		if err := m.Verify(); err != nil {
			return r, err
		}
		st := m.Ends[0].S.Stats()
		secs := float64(m.Now) / 1e6
		r.RollbacksPerSec += float64(st.Rollbacks) / secs / n
		if st.Rollbacks > 0 {
			r.MeanDepth += float64(st.ResimFrames) / float64(st.Rollbacks) / n
		}
		r.MaxDepth = max(r.MaxDepth, st.MaxRollback)
		r.ResimPct += 100 * float64(st.ResimFrames) / float64(st.Frames) / n
		r.StallPct += 100 * float64(st.Stalls+st.Skips) / float64(st.Ticks) / n
		l := m.Latency()
		r.LocalMs += float64(l.LocalMeanUS) / 1000 / n
		r.LocalP95Ms += float64(l.LocalP95US) / 1000 / n
		r.RemoteMs += float64(l.RemoteMeanUS) / 1000 / n
		r.RemoteP95Ms += float64(l.RemoteP95US) / 1000 / n
	}
	return r, nil
}

// RTTs is the sweep used by the experiments, in milliseconds.
var RTTs = []int{0, 20, 40, 60, 80, 100, 120, 160, 200, 250}

// Sweep measures both modes across RTTs for each jitter and loss setting.
func Sweep(jitters, losses []int) ([]Row, error) {
	var rows []Row
	for _, j := range jitters {
		for _, l := range losses {
			for _, mode := range []string{"rollback", "delay"} {
				for _, rtt := range RTTs {
					r, err := Measure(mode, rtt, j, l)
					if err != nil {
						return nil, fmt.Errorf("%s rtt %d jitter %d loss %d: %w", mode, rtt, j, l, err)
					}
					rows = append(rows, r)
				}
			}
		}
	}
	return rows, nil
}

// WriteCSV writes rows with a header.
func WriteCSV(w io.Writer, rows []Row) error {
	if _, err := fmt.Fprintln(w, "mode,rtt_ms,jitter_ms,loss_pct,input_delay,rollbacks_per_s,mean_depth,max_depth,resim_pct,stall_pct,local_ms,local_p95_ms,remote_ms,remote_p95_ms"); err != nil {
		return err
	}
	for _, r := range rows {
		_, err := fmt.Fprintf(w, "%s,%d,%d,%d,%d,%.2f,%.2f,%d,%.1f,%.1f,%.1f,%.1f,%.1f,%.1f\n",
			r.Mode, r.RTTms, r.JitterMs, r.LossPct, r.InputDelay, r.RollbacksPerSec, r.MeanDepth, r.MaxDepth,
			r.ResimPct, r.StallPct, r.LocalMs, r.LocalP95Ms, r.RemoteMs, r.RemoteP95Ms)
		if err != nil {
			return err
		}
	}
	return nil
}

// CPU holds wall-clock costs measured on this machine.
type CPU struct {
	StepNs, SaveNs, LoadNs, ChecksumNs float64
	// TickNs[i] is the mean cost of one session tick (rollbacks included)
	// at TickRTTs[i].
	TickRTTs []int
	TickNs   []float64
}

// MeasureCPU times the game and whole matches against the wall clock.
// These numbers vary with the machine and its load.
func MeasureCPU() (CPU, error) {
	var c CPU
	a := arena.New(4, 1)
	bots := []*match.Bot{match.NewBot(1, 0), match.NewBot(1, 1), match.NewBot(1, 2), match.NewBot(1, 3)}
	in := make([]game.Input, 4)
	const n = 20000
	start := time.Now()
	for f := 0; f < n; f++ {
		for p, b := range bots {
			in[p] = b.At(int64(f) * match.FrameUS)
		}
		a.Step(in)
	}
	c.StepNs = float64(time.Since(start).Nanoseconds()) / n
	var buf []byte
	start = time.Now()
	for i := 0; i < n; i++ {
		buf = a.Save(buf[:0])
	}
	c.SaveNs = float64(time.Since(start).Nanoseconds()) / n
	start = time.Now()
	for i := 0; i < n; i++ {
		if err := a.Load(buf); err != nil {
			return c, err
		}
	}
	c.LoadNs = float64(time.Since(start).Nanoseconds()) / n
	start = time.Now()
	var sink uint64
	for i := 0; i < n; i++ {
		sink += a.Checksum()
	}
	c.ChecksumNs = float64(time.Since(start).Nanoseconds()) / n
	_ = sink
	for _, rtt := range []int{0, 100, 200} {
		m, err := match.New(match.Config{Players: 2, Seed: 1, Frames: Frames, InputDelay: 1, MaxPrediction: 8,
			Net: netsim.Conditions{LatencyUS: int64(rtt) * 500, JitterUS: 5000}})
		if err != nil {
			return c, err
		}
		start = time.Now()
		if err := m.Run(); err != nil {
			return c, err
		}
		el := time.Since(start)
		ticks := 0
		for _, e := range m.Ends {
			ticks += e.S.Stats().Ticks
		}
		c.TickRTTs = append(c.TickRTTs, rtt)
		c.TickNs = append(c.TickNs, float64(el.Nanoseconds())/float64(ticks))
	}
	return c, nil
}
