// Command tetherline runs matches over the simulated network or loopback
// UDP, prints cross-architecture checksum logs and regenerates the
// measurements.
package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/VideoGameOutlaw/tetherline/arena"
	"github.com/VideoGameOutlaw/tetherline/game"
	"github.com/VideoGameOutlaw/tetherline/lab"
	"github.com/VideoGameOutlaw/tetherline/match"
	"github.com/VideoGameOutlaw/tetherline/netsim"
	"github.com/VideoGameOutlaw/tetherline/rollback"
	"github.com/VideoGameOutlaw/tetherline/udp"
)

const usage = `usage:
  tetherline match [flags]   play a bot match over the simulated network
  tetherline peer  [flags]   play one peer over UDP on 127.0.0.1
  tetherline sums  [flags]   print the cross-architecture checksum log
  tetherline lab   [flags]   rerun the measurements into CSV and SVG files
Run a subcommand with -h for its flags.
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "match":
		err = cmdMatch(os.Args[2:])
	case "peer":
		err = cmdPeer(os.Args[2:])
	case "sums":
		err = cmdSums(os.Args[2:])
	case "lab":
		err = cmdLab(os.Args[2:])
	default:
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tetherline:", err)
		os.Exit(1)
	}
}

func cmdMatch(args []string) error {
	fs := flag.NewFlagSet("match", flag.ExitOnError)
	players := fs.Int("players", 2, "players, 2 to 4")
	specs := fs.Int("spectators", 0, "spectators hosted by player 0")
	frames := fs.Int("frames", 3600, "frames to confirm")
	seed := fs.Uint64("seed", 1, "seed for bots, game and network")
	rtt := fs.Duration("rtt", 100*time.Millisecond, "round-trip time")
	jitter := fs.Duration("jitter", 10*time.Millisecond, "one-way jitter")
	loss := fs.Float64("loss", 1, "loss in percent")
	delay := fs.Int("delay", 1, "input delay in frames")
	pred := fs.Int("pred", 8, "rollback window in frames; 0 for delay-based lockstep")
	fault := fs.Int("desync-at", -1, "make player 1 diverge in this frame")
	_ = fs.Parse(args)
	cfg := match.Config{Players: *players, Spectators: *specs, Seed: *seed, Frames: *frames, InputDelay: *delay, MaxPrediction: *pred,
		Net: netsim.Conditions{LatencyUS: rtt.Microseconds() / 2, JitterUS: jitter.Microseconds(), Loss: int(*loss * 10)}}
	if *fault >= 0 {
		cfg.Fault = &match.Fault{Endpoint: 1, Frame: *fault}
	}
	m, err := match.New(cfg)
	if err != nil {
		return err
	}
	if err := m.Run(); err != nil {
		return err
	}
	for _, e := range m.Ends {
		st := e.S.Stats()
		fmt.Printf("endpoint %d: frames %d, rollbacks %d (%d frames resimulated, deepest %d), stalls %d, skips %d, sent %d B\n",
			e.ID, st.Frames, st.Rollbacks, st.ResimFrames, st.MaxRollback, st.Stalls, st.Skips, st.BytesSent)
		if d := e.S.Desync(); d != nil {
			fmt.Println("  ", d)
		}
	}
	l := m.Latency()
	fmt.Printf("input to screen: local %.1f ms (p95 %.1f), remote %.1f ms (p95 %.1f)\n",
		float64(l.LocalMeanUS)/1000, float64(l.LocalP95US)/1000, float64(l.RemoteMeanUS)/1000, float64(l.RemoteP95US)/1000)
	if cfg.Fault == nil {
		if err := m.Verify(); err != nil {
			return err
		}
		fmt.Printf("every endpoint's confirmed checksum matches a single-machine replay for all %d frames\n", *frames)
	}
	return nil
}

func cmdPeer(args []string) error {
	fs := flag.NewFlagSet("peer", flag.ExitOnError)
	player := fs.Int("player", 0, "this peer's player number")
	players := fs.Int("players", 2, "players in the match")
	listen := fs.String("listen", "127.0.0.1:7000", "local address (loopback only)")
	peers := fs.String("peers", "1=127.0.0.1:7001", "comma-separated id=address of the other players")
	frames := fs.Int("frames", 600, "frames to confirm")
	delay := fs.Int("delay", 1, "input delay in frames")
	pred := fs.Int("pred", 8, "rollback window in frames; 0 for lockstep")
	seed := fs.Uint64("seed", 1, "seed shared by every peer")
	_ = fs.Parse(args)
	c, err := udp.Listen(*listen)
	if err != nil {
		return err
	}
	defer c.Close()
	var ids []int
	for _, kv := range strings.Split(*peers, ",") {
		k, v, ok := strings.Cut(kv, "=")
		id, err := strconv.Atoi(k)
		if !ok || err != nil {
			return fmt.Errorf("bad -peers entry %q", kv)
		}
		if err := c.SetPeer(id, v); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	s, err := rollback.New(rollback.Config{Players: *players, Local: *player, Peers: ids, InputDelay: *delay, MaxPrediction: *pred},
		arena.New(*players, uint32(*seed)|1))
	if err != nil {
		return err
	}
	bot := match.NewBot(*seed, *player)
	fmt.Printf("player %d listening on %s\n", *player, c.Addr())
	var sum uint64
	err = udp.Play(s, c, udp.Options{Frames: *frames, Linger: 2 * time.Second, Timeout: 5 * time.Minute,
		Input: func(f int) game.Input { return bot.At(int64(f) * match.FrameUS) },
		OnTick: func(s *rollback.Session) {
			if v, ok := s.Checksum(*frames); ok {
				sum = v
			}
		}})
	if err != nil {
		return err
	}
	st := s.Stats()
	fmt.Printf("confirmed frame %d checksum %016x\n", *frames, sum)
	fmt.Printf("rollbacks %d (%d frames resimulated), stalls %d, skips %d, rtt %.1f ms\n",
		st.Rollbacks, st.ResimFrames, st.Stalls, st.Skips, float64(s.RTT(ids[0]))/1000)
	if d := s.Desync(); d != nil {
		fmt.Println(d)
	}
	return nil
}

func cmdSums(args []string) error {
	fs := flag.NewFlagSet("sums", flag.ExitOnError)
	seeds := fs.Int("seeds", 40, "seeds")
	frames := fs.Int("frames", 600, "frames per seed")
	_ = fs.Parse(args)
	return match.WriteChecksumLog(os.Stdout, *seeds, *frames)
}

func cmdLab(args []string) error {
	fs := flag.NewFlagSet("lab", flag.ExitOnError)
	out := fs.String("o", "docs", "output directory")
	_ = fs.Parse(args)
	if err := os.MkdirAll(*out, 0o755); err != nil {
		return err
	}
	rows, err := lab.Sweep([]int{0, 20}, []int{0, 5})
	if err != nil {
		return err
	}
	f, err := os.Create(filepath.Join(*out, "results.csv"))
	if err != nil {
		return err
	}
	if err := lab.WriteCSV(f, rows); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	charts := map[string]lab.Chart{
		"rollback-depth.svg": {
			Title: "Rollback depth grows with round-trip time", XLabel: "round-trip time (ms)", YLabel: "frames",
			Series: []lab.Series{
				lab.Line("mean depth", "#c8432b", false, lab.Pick(rows, "rollback", 0, 0), func(r lab.Row) float64 { return r.MeanDepth }),
				lab.Line("mean, 20 ms jitter", "#c8432b", true, lab.Pick(rows, "rollback", 20, 0), func(r lab.Row) float64 { return r.MeanDepth }),
				lab.Line("deepest", "#2f6f73", false, lab.Pick(rows, "rollback", 0, 0), func(r lab.Row) float64 { return float64(r.MaxDepth) }),
			},
		},
		"resimulated.svg": {
			Title: "Share of frames simulated twice or more", XLabel: "round-trip time (ms)", YLabel: "resimulated frames (% of frames)",
			Series: []lab.Series{
				lab.Line("no loss", "#c8432b", false, lab.Pick(rows, "rollback", 0, 0), func(r lab.Row) float64 { return r.ResimPct }),
				lab.Line("5% loss", "#d9a032", false, lab.Pick(rows, "rollback", 0, 5), func(r lab.Row) float64 { return r.ResimPct }),
				lab.Line("20 ms jitter, 5% loss", "#2f6f73", true, lab.Pick(rows, "rollback", 20, 5), func(r lab.Row) float64 { return r.ResimPct }),
			},
		},
		"latency.svg": {
			Title: "Input to screen: rollback against delay-based", XLabel: "round-trip time (ms)", YLabel: "mean latency (ms)",
			Series: []lab.Series{
				lab.Line("rollback, own", "#c8432b", false, lab.Pick(rows, "rollback", 0, 0), func(r lab.Row) float64 { return r.LocalMs }),
				lab.Line("rollback, peer", "#c8432b", true, lab.Pick(rows, "rollback", 0, 0), func(r lab.Row) float64 { return r.RemoteMs }),
				lab.Line("delay-based, own", "#2f6f73", false, lab.Pick(rows, "delay", 0, 0), func(r lab.Row) float64 { return r.LocalMs }),
				lab.Line("delay, 20 ms jitter", "#6b4c8a", false, lab.Pick(rows, "delay", 20, 0), func(r lab.Row) float64 { return r.LocalMs }),
			},
		},
	}
	for _, name := range []string{"rollback-depth.svg", "resimulated.svg", "latency.svg"} {
		f, err := os.Create(filepath.Join(*out, name))
		if err != nil {
			return err
		}
		if err := charts[name].WriteSVG(f); err != nil {
			return err
		}
		if err := f.Close(); err != nil {
			return err
		}
	}
	cpu, err := lab.MeasureCPU()
	if err != nil {
		return err
	}
	f, err = os.Create(filepath.Join(*out, "cpu.txt"))
	if err != nil {
		return err
	}
	fmt.Fprintf(f, "arena step (4 players): %.0f ns\nsave: %.0f ns\nload: %.0f ns\nchecksum: %.0f ns\n", cpu.StepNs, cpu.SaveNs, cpu.LoadNs, cpu.ChecksumNs)
	for i, rtt := range cpu.TickRTTs {
		fmt.Fprintf(f, "session tick incl. rollbacks and simulated network, %d ms RTT: %.0f ns\n", rtt, cpu.TickNs[i])
	}
	if err := f.Close(); err != nil {
		return err
	}
	fmt.Printf("wrote %d rows and 3 charts to %s\n", len(rows), *out)
	return nil
}
