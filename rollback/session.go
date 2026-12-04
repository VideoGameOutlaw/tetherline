// Package rollback runs a deterministic game across peers in the style of
// GGPO: each peer simulates ahead on predicted inputs and, when a late input
// disagrees with what it predicted, restores an earlier snapshot and
// simulates forward again.
//
// A Session owns one local player (or none, for a spectator) and talks to
// the other endpoints through packets it hands to the caller. It never reads
// a clock or starts a goroutine: the caller passes the time in microseconds
// to Tick, Receive and Flush, so the same session runs over a simulated
// network with a virtual clock and over UDP with a wall clock.
package rollback

import (
	"errors"
	"fmt"

	"github.com/VideoGameOutlaw/tetherline/game"
	"github.com/VideoGameOutlaw/tetherline/wire"
)

// SpectatorBase is the endpoint id of the first spectator; players use ids
// 0 to 3.
const SpectatorBase = 4

// Config describes one endpoint.
type Config struct {
	Players int // 2 to 4
	// Local is this endpoint's player, or a spectator id >= SpectatorBase.
	Local int
	// Peers are the endpoint ids this session exchanges packets with. A
	// player lists the other players and any spectators it hosts; a
	// spectator lists its host.
	Peers []int
	// InputDelay holds local inputs back this many frames.
	InputDelay int
	// MaxPrediction is how many frames may run ahead of the confirmed
	// inputs. Zero turns rollback off: the session waits for every input,
	// which is delay-based lockstep.
	MaxPrediction int
	// ChecksumBlock is how many confirmed frames are batched into one
	// checksum report; zero means 16.
	ChecksumBlock int
	// Redundancy is the most unacknowledged inputs resent in one packet;
	// zero means 64.
	Redundancy int
	// FrameUS is the frame length in microseconds; zero means 1/60 s.
	FrameUS int64
	// NoTimeSync turns off frame-advantage balancing.
	NoTimeSync bool
	// History is how many frames of inputs, prediction records and
	// checksums are kept behind the current frame. Older frames are dropped
	// once every peer has acknowledged and compared them, so a long match
	// uses bounded memory. Zero means 256; it is raised to at least
	// MaxPrediction+8. Negative keeps everything from frame 0.
	History int
}

// Stats count what a session did.
type Stats struct {
	Ticks, Frames, Stalls, Skips        int
	Rollbacks, ResimFrames, MaxRollback int
	Steps                               int // game steps including resimulation
	LastRollback                        int // depth of the rollback in the latest Tick
	PacketsSent, PacketsRecv, Stale     int
	BytesSent                           int
	// Conflicts counts inputs received for an already confirmed frame
	// with a different value. Confirmed inputs are never rewritten; a
	// correct peer never sends one.
	Conflicts int
}

// DesyncReport describes the first frame whose confirmed state differs
// between this endpoint and a peer.
type DesyncReport struct {
	Peer       int
	Frame      int // the state before this frame was simulated differs
	Local      uint32
	Remote     uint32
	DetectedAt int // local frame when the mismatch was found
	// Inputs are the confirmed inputs of the step that produced the
	// differing state (frame Frame-1).
	Inputs []game.Input
}

func (d *DesyncReport) String() string {
	return fmt.Sprintf("desync with endpoint %d: state at frame %d is %08x here and %08x there (inputs of frame %d: %v), detected at frame %d",
		d.Peer, d.Frame, d.Local, d.Remote, d.Frame-1, d.Inputs, d.DetectedAt)
}

// Outgoing is a packet for one endpoint.
type Outgoing struct {
	To   int
	Data []byte
}

type snapshot struct {
	frame int
	state []byte
	sum   uint64
}

const syncWindow = 16

type peer struct {
	id        int
	spectator bool
	ackFrame  int      // they hold our inputs (or, for a spectator, all inputs) through this frame
	sumAck    int      // first of our checksums they still need
	sums      []uint32 // their checksums from frame Session.base
	compared  int

	seqOut      uint16
	seqIn       uint16
	haveSeq     bool
	theirSentAt uint32
	recvAt      int64
	rttUS       int64

	frame   int
	frameAt int64
	remAdv  int
	hist    [syncWindow][2]int
	nHist   int
	heard   bool
}

// Session is one endpoint of a match.
type Session struct {
	cfg   Config
	g     game.Game
	frame int
	// base is the first frame still held in inputs, used, missed, sums
	// and every peer's sums; index i of those slices is frame base+i.
	base int
	// inputs[p][f-base] is player p's confirmed input for frame f.
	inputs [][]game.Input
	// used[p][f-base] is the input frame f was last simulated with.
	used [][]game.Input
	// missed[p][f-base] records that frame f was once simulated with a
	// wrong prediction for player p.
	missed     [][]bool
	firstWrong int
	ring       []snapshot
	sums       []uint64
	peers      []*peer
	skipLeft   int
	desync     *DesyncReport
	scratch    []game.Input
	stats      Stats
}

// New starts a session at frame 0 of g.
func New(cfg Config, g game.Game) (*Session, error) {
	if cfg.Players < 2 || cfg.Players > wire.MaxPlayers {
		return nil, errors.New("rollback: 2 to 4 players")
	}
	if cfg.Local < 0 || (cfg.Local >= cfg.Players && cfg.Local < SpectatorBase) || cfg.Local >= 2*wire.MaxPlayers {
		return nil, errors.New("rollback: bad local endpoint")
	}
	if g.Frame() != 0 {
		return nil, errors.New("rollback: game must start at frame 0")
	}
	if cfg.ChecksumBlock <= 0 {
		cfg.ChecksumBlock = 16
	}
	if cfg.ChecksumBlock > wire.MaxRunLen {
		cfg.ChecksumBlock = wire.MaxRunLen
	}
	if cfg.Redundancy <= 0 || cfg.Redundancy > wire.MaxRunLen {
		cfg.Redundancy = 64
	}
	if cfg.FrameUS <= 0 {
		cfg.FrameUS = 16667
	}
	if cfg.MaxPrediction < 0 || cfg.InputDelay < 0 {
		return nil, errors.New("rollback: negative delay or prediction")
	}
	if cfg.Local >= SpectatorBase {
		cfg.MaxPrediction, cfg.InputDelay = 0, 0
	}
	if cfg.History == 0 {
		cfg.History = 256
	}
	if cfg.History > 0 {
		cfg.History = max(cfg.History, cfg.MaxPrediction+8)
	}
	s := &Session{cfg: cfg, g: g, firstWrong: -1}
	s.inputs = make([][]game.Input, cfg.Players)
	s.used = make([][]game.Input, cfg.Players)
	s.missed = make([][]bool, cfg.Players)
	if s.player() {
		s.inputs[cfg.Local] = make([]game.Input, cfg.InputDelay)
	}
	s.ring = make([]snapshot, cfg.MaxPrediction+2)
	for _, id := range cfg.Peers {
		if id == cfg.Local || id < 0 || id >= 2*wire.MaxPlayers || (id >= cfg.Players && id < SpectatorBase) {
			return nil, fmt.Errorf("rollback: bad peer %d", id)
		}
		s.peers = append(s.peers, &peer{id: id, spectator: id >= SpectatorBase, ackFrame: -1})
	}
	s.save()
	return s, nil
}

func (s *Session) player() bool { return s.cfg.Local < SpectatorBase }

// Frame is the next frame to be simulated; the game shows the state at its
// start.
func (s *Session) Frame() int { return s.frame }

// Game is the simulation, positioned at Frame.
func (s *Session) Game() game.Game { return s.g }

// Stats returns counters.
func (s *Session) Stats() Stats { return s.stats }

// Desync returns the first mismatch found, or nil.
func (s *Session) Desync() *DesyncReport { return s.desync }

// HistoryStart is the first frame whose inputs and checksums are still
// held; it stays 0 when Config.History is negative. Everything confirmed or
// finalised during a Tick is still held when the Tick returns, so a caller
// that copies new entries after every Tick sees every frame.
func (s *Session) HistoryStart() int { return s.base }

// Checksums returns the confirmed checksum of the state at the start of
// every final frame still held, starting at frame HistoryStart.
func (s *Session) Checksums() []uint64 { return s.sums }

// Checksum returns the confirmed checksum of the state at frame f, if f is
// final and still held.
func (s *Session) Checksum(f int) (uint64, bool) {
	if f < s.base || f >= s.Finalized() {
		return 0, false
	}
	return s.sums[f-s.base], true
}

// Finalized is the number of frames, counted from 0, whose state is final
// on this endpoint.
func (s *Session) Finalized() int { return s.base + len(s.sums) }

// Inputs returns player p's confirmed inputs still held, starting at frame
// HistoryStart.
func (s *Session) Inputs(p int) []game.Input { return s.inputs[p] }

// InputCount is the number of player p's inputs confirmed so far, from
// frame 0.
func (s *Session) InputCount(p int) int { return s.base + len(s.inputs[p]) }

// Confirmed is the first frame for which some input is still missing.
func (s *Session) Confirmed() int {
	c := -1
	for _, in := range s.inputs {
		if c < 0 || len(in) < c {
			c = len(in)
		}
	}
	return s.base + c
}

// Predicted reports the input frame f of player p was last simulated with,
// whether that input is confirmed, and whether the frame was ever simulated
// with a wrong prediction for p.
func (s *Session) Predicted(p, f int) (used game.Input, confirmed, missed bool) {
	i := f - s.base
	if i < 0 || i >= len(s.used[p]) {
		return 0, false, false
	}
	return s.used[p][i], i < len(s.inputs[p]), i < len(s.missed[p]) && s.missed[p][i]
}

// RTT is the smoothed round-trip time to a peer in microseconds.
func (s *Session) RTT(id int) int64 {
	for _, p := range s.peers {
		if p.id == id {
			return p.rttUS
		}
	}
	return 0
}

func (s *Session) save() {
	sn := &s.ring[s.frame%len(s.ring)]
	sn.frame = s.frame
	sn.state = s.g.Save(sn.state[:0])
	sn.sum = s.g.Checksum()
}

// inputsFor gathers the inputs for frame f, predicting missing ones by
// repeating each player's last confirmed input.
func (s *Session) inputsFor(f int) []game.Input {
	s.scratch = s.scratch[:0]
	i := f - s.base
	for p, in := range s.inputs {
		var v game.Input
		if i < len(in) {
			v = in[i]
		} else if len(in) > 0 {
			v = in[len(in)-1]
		}
		s.scratch = append(s.scratch, v)
		u := s.used[p]
		for len(u) <= i {
			u = append(u, 0)
		}
		u[i] = v
		s.used[p] = u
	}
	return s.scratch
}

func (s *Session) step() {
	s.g.Step(s.inputsFor(s.frame))
	s.frame++
	s.stats.Steps++
	s.save()
}

// confirm records a confirmed input for player p at frame f. Inputs arrive
// in order; a gap is ignored and will be resent. An input for a frame that
// is already confirmed never changes it; if it differs it is counted as a
// conflict.
func (s *Session) confirm(p, f int, v game.Input) {
	i := f - s.base
	if i < len(s.inputs[p]) {
		if i >= 0 && s.inputs[p][i] != v {
			s.stats.Conflicts++
		}
		return
	}
	if i != len(s.inputs[p]) {
		return
	}
	s.inputs[p] = append(s.inputs[p], v)
	if f < s.frame && s.used[p][i] != v {
		if s.firstWrong < 0 || f < s.firstWrong {
			s.firstWrong = f
		}
		for len(s.missed[p]) <= i {
			s.missed[p] = append(s.missed[p], false)
		}
		s.missed[p][i] = true
	}
}

// rollback restores the earliest mispredicted frame and simulates forward
// to the current frame with the corrected inputs.
func (s *Session) rollback() {
	s.stats.LastRollback = 0
	if s.firstWrong < 0 {
		return
	}
	from := s.firstWrong
	s.firstWrong = -1
	if from >= s.frame {
		return
	}
	sn := &s.ring[from%len(s.ring)]
	if sn.frame != from {
		panic(fmt.Sprintf("rollback: snapshot for frame %d was overwritten by %d", from, sn.frame))
	}
	if err := s.g.Load(sn.state); err != nil {
		panic(err)
	}
	depth := s.frame - from
	target := s.frame
	s.frame = from
	for s.frame < target {
		s.step()
	}
	s.stats.Rollbacks++
	s.stats.ResimFrames += depth
	s.stats.LastRollback = depth
	if depth > s.stats.MaxRollback {
		s.stats.MaxRollback = depth
	}
}

// finalize records checksums of states whose inputs are all confirmed and
// compares them with what peers reported.
func (s *Session) finalize() {
	last := min(s.Confirmed(), s.frame)
	for f := s.Finalized(); f <= last; f++ {
		sn := &s.ring[f%len(s.ring)]
		if sn.frame != f {
			panic(fmt.Sprintf("rollback: snapshot for frame %d missing at finalize", f))
		}
		s.sums = append(s.sums, sn.sum)
	}
	for _, p := range s.peers {
		s.compare(p)
	}
}

func (s *Session) compare(p *peer) {
	n := s.base + min(len(s.sums), len(p.sums))
	for ; p.compared < n; p.compared++ {
		f := p.compared
		i := f - s.base
		if uint32(s.sums[i]) == p.sums[i] || s.desync != nil {
			continue
		}
		r := &DesyncReport{Peer: p.id, Frame: f, Local: uint32(s.sums[i]), Remote: p.sums[i], DetectedAt: s.frame}
		if f > 0 {
			for q := range s.inputs {
				r.Inputs = append(r.Inputs, s.inputs[q][i-1])
			}
		}
		s.desync = r
	}
}

// Tick is one frame period of the caller's clock: it applies any pending
// correction, records the local input for frame Frame()+InputDelay if that
// frame has none yet, then advances one frame unless the session must wait
// for inputs or slow down for time sync. It reports whether a frame was
// advanced.
func (s *Session) Tick(now int64, local game.Input) bool {
	advanced := s.tick(now, local)
	s.trim()
	return advanced
}

func (s *Session) tick(now int64, local game.Input) bool {
	s.stats.Ticks++
	s.rollback()
	s.finalize()
	// The local input for the frame InputDelay ahead is recorded (and so
	// sent) even if this tick then waits: peers waiting on each other's
	// inputs would otherwise never send them.
	if s.player() {
		if mine := &s.inputs[s.cfg.Local]; s.base+len(*mine) <= s.frame+s.cfg.InputDelay {
			*mine = append(*mine, local)
		}
	}
	if s.player() && !s.cfg.NoTimeSync {
		s.recordAdvantage(now)
		if s.skipLeft == 0 {
			s.skipLeft = s.recommendSkip()
		}
		if s.skipLeft > 0 {
			s.skipLeft--
			s.stats.Skips++
			return false
		}
	}
	if !s.player() {
		// A spectator only ever simulates confirmed frames and catches up
		// up to four frames per tick when it has fallen behind.
		n := 0
		for n < 4 && s.frame < s.Confirmed() && (n == 0 || s.Confirmed()-s.frame > 2) {
			s.step()
			s.finalize()
			n++
		}
		if n == 0 {
			s.stats.Stalls++
			return false
		}
		s.stats.Frames += n
		return true
	}
	if s.frame+1-s.remoteConfirmed() > s.cfg.MaxPrediction {
		s.stats.Stalls++
		return false
	}
	s.step()
	s.stats.Frames++
	s.finalize()
	return true
}

// remoteConfirmed is the first frame for which some other player's input is
// still missing.
func (s *Session) remoteConfirmed() int {
	c := -1
	for p, in := range s.inputs {
		if p != s.cfg.Local && (c < 0 || len(in) < c) {
			c = len(in)
		}
	}
	return s.base + c
}

// trim drops history no longer needed: frames every peer has acknowledged
// (inputs and checksums it will not ask for again) and compared, behind the
// last confirmed input and at least History frames behind the current
// frame. It runs once the droppable part reaches History frames, and moves
// the kept part to the front of the same arrays, so memory stays bounded.
// A peer that stops acknowledging, such as a silent spectator, holds the
// history back.
func (s *Session) trim() {
	h := s.cfg.History
	if h < 0 {
		return
	}
	keep := min(s.Confirmed()-1, s.frame-h)
	k := s.cfg.ChecksumBlock
	for _, p := range s.peers {
		keep = min(keep, p.compared-1, p.sumAck/k*k)
		if s.player() {
			keep = min(keep, p.ackFrame+1) // inputs we may still resend
		}
	}
	n := keep - s.base
	if n < h {
		return
	}
	for p := range s.inputs {
		s.inputs[p] = drop(s.inputs[p], n)
		s.used[p] = drop(s.used[p], n)
		s.missed[p] = drop(s.missed[p], n)
	}
	s.sums = drop(s.sums, n)
	for _, p := range s.peers {
		p.sums = drop(p.sums, n)
	}
	s.base = keep
}

// drop removes the first n elements (all, if there are fewer), reusing the
// array.
func drop[T any](v []T, n int) []T {
	if n >= len(v) {
		return v[:0]
	}
	return v[:copy(v, v[n:])]
}
