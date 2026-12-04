package match

import (
	"fmt"
	"io"

	"github.com/VideoGameOutlaw/tetherline/game"
	"github.com/VideoGameOutlaw/tetherline/netsim"
)

// WriteChecksumLog writes one line per seed: a bot-driven single-machine
// replay's final checksum and a hash of every frame's checksum, then the
// same for a networked match with that seed and its session counters. Two
// machines that print the same log simulate identically; CI compares the
// log from amd64 and arm64 runners.
func WriteChecksumLog(w io.Writer, seeds, frames int) error {
	for s := 0; s < seeds; s++ {
		players := 2 + s%3
		inputs := make([][]game.Input, players)
		for p := range inputs {
			b := NewBot(uint64(s), p)
			for f := 0; f < frames; f++ {
				inputs[p] = append(inputs[p], b.At(int64(f)*FrameUS))
			}
		}
		ref := Reference(players, uint64(s), inputs, frames)
		cfg := Config{Players: players, Seed: uint64(s), InputDelay: s % 3, MaxPrediction: 8, Frames: frames,
			Net: netsim.Conditions{LatencyUS: int64(s%7) * 15000, JitterUS: 8000, Loss: 30, Dup: 10, Reorder: 20}}
		m, err := New(cfg)
		if err != nil {
			return err
		}
		if err := m.Run(); err != nil {
			return err
		}
		if err := m.Verify(); err != nil {
			return err
		}
		st := m.Ends[0].S.Stats()
		_, err = fmt.Fprintf(w, "seed %d players %d replay %016x all %016x match %016x all %016x rollbacks %d resim %d stalls %d\n",
			s, players, ref[frames], fold(ref), m.Ends[0].Sums[frames], fold(m.Ends[0].Sums[:frames+1]),
			st.Rollbacks, st.ResimFrames, st.Stalls)
		if err != nil {
			return err
		}
	}
	return nil
}

func fold(sums []uint64) uint64 {
	h := game.NewHasher()
	for _, s := range sums {
		h.U64(s)
	}
	return uint64(h)
}
