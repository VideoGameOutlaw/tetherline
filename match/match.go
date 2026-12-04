// Package match runs a whole game between rollback sessions over the
// simulated network with a virtual clock, drives the players with bots,
// measures latency and rollbacks, and checks every endpoint against a
// single-machine replay of the same inputs.
package match

import (
	"errors"
	"fmt"
	"sort"

	"github.com/VideoGameOutlaw/tetherline/arena"
	"github.com/VideoGameOutlaw/tetherline/game"
	"github.com/VideoGameOutlaw/tetherline/netsim"
	"github.com/VideoGameOutlaw/tetherline/rollback"
)

// Fault makes one endpoint's simulation diverge at one frame.
type Fault struct {
	Endpoint int
	Frame    int
}

// Config describes a match.
type Config struct {
	Players       int
	Spectators    int // each hosted by player 0
	Seed          uint64
	Net           netsim.Conditions
	InputDelay    int
	MaxPrediction int
	ChecksumBlock int
	NoTimeSync    bool
	// Frames is how many frames every endpoint must confirm.
	Frames int
	// StartUS delays each player's first tick; TickUS sets each player's
	// frame period (default 16667), to model clocks that drift.
	StartUS []int64
	TickUS  []int64
	Fault   *Fault
	// Human, if set, replaces player 0's bot.
	Human func(now int64) game.Input
	// Redundancy overrides the session default.
	Redundancy int
	// History is passed to every session (see rollback.Config.History).
	History int
	// NoLogs keeps no full checksum, input or latency logs, so a match that
	// runs indefinitely, like the page's, uses bounded memory. Verify and
	// Latency then have nothing to work with.
	NoLogs bool
}

// Endpoint is one participant.
type Endpoint struct {
	ID     int
	S      *rollback.Session
	bot    *Bot
	next   int64
	period int64
	// RollbackDepth is the rollback depth at each of this endpoint's most
	// recent ticks, oldest first; at most 2*keepDepth are held.
	RollbackDepth []int
	// Sums is every confirmed checksum from frame 0, and Own this player's
	// own inputs from frame 0, copied from the session after every tick
	// (the session itself keeps only recent history).
	Sums    []uint64
	Own     []game.Input
	changes []change
	fault   *faulty
}

const keepDepth = 600

// InjectFault makes this endpoint's simulation diverge in the given frame,
// which should still lie ahead.
func (e *Endpoint) InjectFault(frame int) { e.fault.frame = frame }

type change struct {
	at     int64
	target int
	local  bool
	remote []bool
}

// Latency summarises the time from an input change to its display.
type Latency struct {
	LocalMeanUS, LocalP95US   int64
	RemoteMeanUS, RemoteP95US int64
	Samples                   int
}

// Match is a running game.
type Match struct {
	Cfg   Config
	Net   *netsim.Net
	Ends  []*Endpoint
	Now   int64
	local []int64
	remot []int64
}

// FrameUS is the nominal frame period.
const FrameUS = 16667

// New sets up a match at virtual time zero.
func New(cfg Config) (*Match, error) {
	if cfg.Players < 2 || cfg.Players > 4 || cfg.Spectators < 0 || cfg.Spectators > 4 {
		return nil, errors.New("match: 2 to 4 players and up to 4 spectators")
	}
	m := &Match{Cfg: cfg, Net: netsim.New(cfg.Seed*0x9e3779b97f4a7c15+1, cfg.Net)}
	ids := make([]int, 0, cfg.Players+cfg.Spectators)
	for p := 0; p < cfg.Players; p++ {
		ids = append(ids, p)
	}
	for k := 0; k < cfg.Spectators; k++ {
		ids = append(ids, rollback.SpectatorBase+k)
	}
	for i, id := range ids {
		var peers []int
		switch {
		case id >= rollback.SpectatorBase:
			peers = []int{0}
		default:
			for q := 0; q < cfg.Players; q++ {
				if q != id {
					peers = append(peers, q)
				}
			}
			if id == 0 {
				peers = append(peers, ids[cfg.Players:]...)
			}
		}
		g := &faulty{Game: arena.New(cfg.Players, uint32(cfg.Seed)|1), frame: -1}
		if cfg.Fault != nil && cfg.Fault.Endpoint == id {
			g.frame = cfg.Fault.Frame
		}
		s, err := rollback.New(rollback.Config{
			Players: cfg.Players, Local: id, Peers: peers, InputDelay: cfg.InputDelay,
			MaxPrediction: cfg.MaxPrediction, ChecksumBlock: cfg.ChecksumBlock,
			NoTimeSync: cfg.NoTimeSync, Redundancy: cfg.Redundancy, History: cfg.History,
		}, g)
		if err != nil {
			return nil, err
		}
		e := &Endpoint{ID: id, S: s, period: FrameUS, fault: g}
		if i < len(cfg.StartUS) {
			e.next = cfg.StartUS[i]
		}
		if i < len(cfg.TickUS) && cfg.TickUS[i] > 0 {
			e.period = cfg.TickUS[i]
		}
		if id < rollback.SpectatorBase {
			e.bot = NewBot(cfg.Seed, id)
		}
		m.Ends = append(m.Ends, e)
	}
	return m, nil
}

// Advance runs every event up to and including virtual time to.
func (m *Match) Advance(to int64) {
	for {
		t := to + 1
		for _, e := range m.Ends {
			t = min(t, e.next)
		}
		if at, ok := m.Net.NextAt(); ok {
			t = min(t, at)
		}
		if t > to {
			break
		}
		m.Now = t
		m.Net.Advance(t)
		for {
			d, ok := m.Net.Pop()
			if !ok {
				break
			}
			if e := m.endpoint(d.To); e != nil {
				e.S.Receive(t, d.Data)
			}
		}
		for _, e := range m.Ends {
			if e.next == t {
				m.tick(e, t)
				e.next += e.period
			}
		}
	}
	m.Now = to
	m.Net.Advance(to)
}

func (m *Match) endpoint(id int) *Endpoint {
	for _, e := range m.Ends {
		if e.ID == id {
			return e
		}
	}
	return nil
}

func (m *Match) tick(e *Endpoint, t int64) {
	var in game.Input
	if e.bot != nil {
		if e.ID == 0 && m.Cfg.Human != nil {
			in = m.Cfg.Human(t)
		} else {
			prev := e.bot.cur
			in = e.bot.At(t)
			if in != prev {
				e.changes = append(e.changes, change{at: e.bot.changed, target: -1, remote: make([]bool, m.Cfg.Players)})
			}
		}
	}
	before := -1
	if e.ID < rollback.SpectatorBase {
		before = e.S.InputCount(e.ID)
	}
	e.S.Tick(t, in)
	if len(e.RollbackDepth) >= 2*keepDepth {
		e.RollbackDepth = e.RollbackDepth[:copy(e.RollbackDepth, e.RollbackDepth[keepDepth:])]
	}
	e.RollbackDepth = append(e.RollbackDepth, e.S.Stats().LastRollback)
	if !m.Cfg.NoLogs {
		m.record(e)
	}
	if before >= 0 && e.S.InputCount(e.ID) > before {
		for i := range e.changes {
			if e.changes[i].target < 0 {
				e.changes[i].target = before
			}
		}
	}
	for _, out := range e.S.Flush(t) {
		m.Net.Send(e.ID, out.To, out.Data)
	}
	m.observe(e, t)
}

// record copies the checksums finalised and, for a player, the inputs it
// produced since the last tick into the endpoint's full logs.
func (m *Match) record(e *Endpoint) {
	s := e.S
	base := s.HistoryStart()
	if len(e.Sums) < base {
		panic(fmt.Sprintf("match: endpoint %d dropped checksums before they were recorded", e.ID))
	}
	e.Sums = append(e.Sums, s.Checksums()[len(e.Sums)-base:]...)
	if e.ID < rollback.SpectatorBase {
		if len(e.Own) < base {
			panic(fmt.Sprintf("match: endpoint %d dropped inputs before they were recorded", e.ID))
		}
		e.Own = append(e.Own, s.Inputs(e.ID)[len(e.Own)-base:]...)
	}
}

// observe records when input changes become visible: locally once the
// frame they apply to has been simulated, remotely once a peer has the real
// input and has simulated past it.
func (m *Match) observe(viewer *Endpoint, t int64) {
	if viewer.ID >= rollback.SpectatorBase {
		return
	}
	for _, e := range m.Ends {
		if e.ID >= rollback.SpectatorBase {
			continue
		}
		keep := e.changes[:0]
		for _, c := range e.changes {
			if c.target >= 0 {
				if e == viewer && !c.local && e.S.Frame() > c.target {
					c.local = true
					if !m.Cfg.NoLogs {
						m.local = append(m.local, t-c.at)
					}
				}
				if e != viewer && !c.remote[viewer.ID] && viewer.S.Frame() > c.target && viewer.S.InputCount(e.ID) > c.target {
					c.remote[viewer.ID] = true
					if !m.Cfg.NoLogs {
						m.remot = append(m.remot, t-c.at)
					}
				}
			}
			done := c.local
			for q, r := range c.remote {
				if q != e.ID && q < m.Cfg.Players && !r {
					done = false
				}
			}
			if !done {
				keep = append(keep, c)
			}
		}
		e.changes = keep
	}
}

// Done reports whether every endpoint has confirmed the target frames.
func (m *Match) Done() bool {
	for _, e := range m.Ends {
		if e.S.Finalized() <= m.Cfg.Frames {
			return false
		}
	}
	return true
}

// Run advances until Done or until the virtual time limit, which allows
// even lockstep with no input delay, one round trip per frame, to finish.
func (m *Match) Run() error {
	c := m.Cfg.Net
	perFrame := 4*FrameUS + 2*(c.LatencyUS+c.JitterUS+c.SpikeExtraUS)
	limit := int64(m.Cfg.Frames)*perFrame + 20_000_000
	for !m.Done() {
		if m.Now >= limit {
			return fmt.Errorf("match: stalled at %d us: frames %s", m.Now, m.frames())
		}
		m.Advance(m.Now + FrameUS)
	}
	return nil
}

func (m *Match) frames() string {
	s := ""
	for _, e := range m.Ends {
		s += fmt.Sprintf("%d:%d/%d ", e.ID, e.S.Frame(), e.S.Finalized())
	}
	return s
}

// Latency summarises input-to-display times observed so far.
func (m *Match) Latency() Latency {
	l := Latency{Samples: len(m.local)}
	l.LocalMeanUS, l.LocalP95US = stats(m.local)
	l.RemoteMeanUS, l.RemoteP95US = stats(m.remot)
	return l
}

func stats(v []int64) (mean, p95 int64) {
	if len(v) == 0 {
		return 0, 0
	}
	s := append([]int64(nil), v...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	var sum int64
	for _, x := range s {
		sum += x
	}
	return sum / int64(len(s)), s[(len(s)*95)/100]
}

// Reference replays the players' own input logs on one machine and returns
// the checksum of the state at the start of each frame.
func Reference(players int, seed uint64, inputs [][]game.Input, frames int) []uint64 {
	g := arena.New(players, uint32(seed)|1)
	sums := make([]uint64, 0, frames+1)
	step := make([]game.Input, players)
	for f := 0; ; f++ {
		sums = append(sums, g.Checksum())
		if f == frames {
			return sums
		}
		for p := range step {
			step[p] = inputs[p][f]
		}
		g.Step(step)
	}
}

// Verify checks that every endpoint's confirmed checksum at every frame
// equals the single-machine replay of the inputs the players produced.
func (m *Match) Verify() error {
	if m.Cfg.NoLogs {
		return errors.New("match: no logs to verify")
	}
	n := -1
	inputs := make([][]game.Input, m.Cfg.Players)
	for p := range inputs {
		inputs[p] = m.endpoint(p).Own
	}
	for _, e := range m.Ends {
		if c := len(e.Sums) - 1; n < 0 || c < n {
			n = c
		}
	}
	for _, in := range inputs {
		n = min(n, len(in))
	}
	ref := Reference(m.Cfg.Players, m.Cfg.Seed, inputs, n)
	for _, e := range m.Ends {
		sums := e.Sums
		for f := 0; f <= n; f++ {
			if sums[f] != ref[f] {
				return fmt.Errorf("endpoint %d: frame %d checksum %016x, replay %016x", e.ID, f, sums[f], ref[f])
			}
		}
	}
	return nil
}

// faulty adds a deliberate non-determinism to one frame: the nudge depends
// on a counter that lives outside the saved state, as real bugs do.
type faulty struct {
	game.Game
	frame int
	calls int
}

func (f *faulty) Step(in []game.Input) {
	at := f.Game.Frame()
	f.Game.Step(in)
	f.calls++
	if at == f.frame {
		a := f.Game.(*arena.Arena)
		a.Players[0].X += 1 + 1<<(f.calls%3)
	}
}

// Unwrap returns the game inside the fault injector.
func (f *faulty) Unwrap() game.Game { return f.Game }
