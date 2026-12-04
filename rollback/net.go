package rollback

import (
	"github.com/VideoGameOutlaw/tetherline/game"
	"github.com/VideoGameOutlaw/tetherline/wire"
)

func (s *Session) peerByID(id int) *peer {
	for _, p := range s.peers {
		if p.id == id {
			return p
		}
	}
	return nil
}

// Receive handles one datagram. Malformed packets, packets from unknown
// endpoints and runs for the wrong player are ignored and counted as stale.
func (s *Session) Receive(now int64, data []byte) {
	pk, err := wire.Decode(data)
	if err != nil {
		s.stats.Stale++
		return
	}
	p := s.peerByID(int(pk.From))
	if p == nil {
		s.stats.Stale++
		return
	}
	s.stats.PacketsRecv++
	// Inputs, acks and checksums are idempotent, so even an old or
	// duplicated packet may fill a gap. Timing fields are only taken from
	// the newest packet.
	newest := !p.haveSeq || int16(pk.Seq-p.seqIn) > 0
	if newest {
		p.haveSeq, p.seqIn = true, pk.Seq
		p.theirSentAt, p.recvAt = pk.SentAt, now
		if !p.spectator {
			p.frame, p.frameAt, p.remAdv = int(pk.Frame), now, int(pk.Advantage)
			p.heard = true
		}
		if pk.Echo != 0 || pk.Held != 0 {
			sample := int64(int32(uint32(now) - pk.Echo - pk.Held))
			if sample >= 0 {
				if p.rttUS == 0 {
					p.rttUS = sample
				} else {
					p.rttUS = (7*p.rttUS + sample) / 8
				}
			}
		}
	} else {
		s.stats.Stale++
	}
	if int(pk.AckFrame) > p.ackFrame {
		p.ackFrame = int(pk.AckFrame)
	}
	if int(pk.SumAck) > p.sumAck {
		p.sumAck = int(pk.SumAck)
	}
	for _, run := range pk.Inputs {
		pl := int(run.Player)
		if pl >= s.cfg.Players || pl == s.cfg.Local {
			continue
		}
		if s.player() && pl != p.id {
			continue // a player only speaks for itself to other players
		}
		for i, v := range run.Inputs {
			s.confirm(pl, int(run.Start)+i, v)
		}
	}
	for _, run := range pk.Sums {
		for i, v := range run.Sums {
			if int(run.Start)+i == s.base+len(p.sums) {
				p.sums = append(p.sums, v)
			}
		}
	}
	s.compare(p)
}

// Flush builds one packet for every peer. Call it once per tick, after Tick.
func (s *Session) Flush(now int64) []Outgoing {
	var out []Outgoing
	for _, p := range s.peers {
		pk := &wire.Packet{
			From: uint8(s.cfg.Local), Seq: p.seqOut, SentAt: uint32(now), Frame: int32(s.frame),
			Echo: p.theirSentAt, SumAck: int32(s.base + len(p.sums)),
		}
		if !s.player() {
			pk.Flags |= wire.FlagSpectate
		}
		if s.desync != nil {
			pk.Flags |= wire.FlagDesync
		}
		p.seqOut++
		if p.recvAt != 0 || p.haveSeq {
			pk.Held = uint32(now - p.recvAt)
		}
		pk.Advantage = int16(max(-1<<15, min(1<<15-1, s.localAdvantage(p, now))))
		pk.AckFrame = int32(s.ackFor(p))
		pk.Inputs = s.inputRuns(p)
		pk.Sums = s.sumRuns(p)
		b, err := wire.Encode(nil, pk)
		if err != nil {
			panic(err)
		}
		s.stats.PacketsSent++
		s.stats.BytesSent += len(b)
		out = append(out, Outgoing{To: p.id, Data: b})
	}
	return out
}

// ackFor is the last frame through which we hold every input p sends us.
func (s *Session) ackFor(p *peer) int {
	if p.spectator {
		return -1
	}
	if !s.player() {
		return s.Confirmed() - 1
	}
	return s.InputCount(p.id) - 1
}

// inputRuns resends every input the peer has not acknowledged, oldest
// first, up to the redundancy limit.
func (s *Session) inputRuns(p *peer) []wire.InputRun {
	if !s.player() {
		return nil
	}
	if !p.spectator {
		return s.run(s.cfg.Local, p.ackFrame+1, s.InputCount(s.cfg.Local))
	}
	// A spectator gets every player's confirmed inputs.
	var runs []wire.InputRun
	end := s.Confirmed()
	for pl := range s.inputs {
		runs = append(runs, s.run(pl, p.ackFrame+1, end)...)
	}
	return runs
}

func (s *Session) run(pl, from, end int) []wire.InputRun {
	from = max(from, s.base)
	end = min(end, from+s.cfg.Redundancy)
	if from >= end {
		return nil
	}
	return []wire.InputRun{{Player: uint8(pl), Start: int32(from), Inputs: append([]game.Input(nil), s.inputs[pl][from-s.base:end-s.base]...)}}
}

// sumRuns sends finished checksum blocks the peer has not acknowledged,
// as one run of up to 128 frames. Checksums go out a whole block at a time,
// so reports are periodic, but a block holds every frame's value and so
// pinpoints the first mismatch.
func (s *Session) sumRuns(p *peer) []wire.SumRun {
	k := s.cfg.ChecksumBlock
	ready := s.Finalized() / k * k
	from := p.sumAck / k * k
	end := min(ready, from+wire.MaxRunLen/k*k)
	if from >= end {
		return nil
	}
	run := wire.SumRun{Start: int32(from)}
	for _, v := range s.sums[from-s.base : end-s.base] {
		run.Sums = append(run.Sums, uint32(v))
	}
	return []wire.SumRun{run}
}

// localAdvantage estimates, in sixteenths of a frame, how far this session
// is ahead of the peer right now: the peer's last reported frame is aged by
// the time since it arrived plus half the round trip.
func (s *Session) localAdvantage(p *peer, now int64) int {
	if !p.heard {
		return 0
	}
	age := now - p.frameAt + p.rttUS/2
	remote16 := p.frame*16 + int(age*16/s.cfg.FrameUS)
	return s.frame*16 - remote16
}

func (s *Session) recordAdvantage(now int64) {
	for _, p := range s.peers {
		if p.spectator || !p.heard {
			continue
		}
		p.hist[p.nHist%syncWindow] = [2]int{s.localAdvantage(p, now), p.remAdv}
		p.nHist++
	}
}

// recommendSkip is the number of frames to sit out so that this session
// meets the slowest peer halfway: if we are ahead by a and the peer sees
// itself ahead by b (negative when behind), the gap is (a-b)/2 frames. Only
// whole frames are skipped, at most eight at once, and the history is
// cleared afterwards so the effect is measured before skipping again.
func (s *Session) recommendSkip() int {
	worst := 0
	for _, p := range s.peers {
		if p.spectator || p.nHist < syncWindow {
			continue
		}
		var local, remote int
		for _, h := range p.hist {
			local += h[0]
			remote += h[1]
		}
		gap := (local - remote) / 2 / syncWindow / 16
		if gap > worst {
			worst = gap
		}
	}
	if worst <= 0 {
		return 0
	}
	for _, p := range s.peers {
		p.nHist = 0
	}
	return min(worst, 8)
}
