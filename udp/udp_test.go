package udp

import (
	"sync"
	"testing"
	"time"

	"github.com/VideoGameOutlaw/tetherline/arena"
	"github.com/VideoGameOutlaw/tetherline/game"
	"github.com/VideoGameOutlaw/tetherline/match"
	"github.com/VideoGameOutlaw/tetherline/rollback"
)

func TestRefusesNonLoopback(t *testing.T) {
	if _, err := Listen("192.0.2.1:0"); err != ErrNotLoopback {
		t.Fatalf("listen: %v", err)
	}
	c, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	if err := c.SetPeer(1, "198.51.100.7:9"); err != ErrNotLoopback {
		t.Fatalf("peer: %v", err)
	}
}

// TestLoopbackMatch plays two sessions over real UDP sockets on ports
// chosen by the system. Timing is real here, so only the outcome is
// checked: both confirm the same states as a single-machine replay.
func TestLoopbackMatch(t *testing.T) {
	if testing.Short() {
		t.Skip("real time")
	}
	const frames = 180
	conns := make([]*Conn, 2)
	for i := range conns {
		c, err := Listen("127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		defer c.Close()
		conns[i] = c
	}
	for i, c := range conns {
		if err := c.SetPeer(1-i, conns[1-i].Addr().String()); err != nil {
			t.Fatal(err)
		}
	}
	sessions := make([]*rollback.Session, 2)
	for i := range sessions {
		s, err := rollback.New(rollback.Config{Players: 2, Local: i, Peers: []int{1 - i}, InputDelay: 1, MaxPrediction: 8, History: -1}, arena.New(2, 1))
		if err != nil {
			t.Fatal(err)
		}
		sessions[i] = s
	}
	var wg sync.WaitGroup
	errs := make([]error, 2)
	for i := range sessions {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			bot := match.NewBot(3, i)
			errs[i] = Play(sessions[i], conns[i], Options{
				Frames: frames, Linger: time.Second, Timeout: 60 * time.Second,
				Input: func(f int) game.Input { return bot.At(int64(f) * 16667) },
			})
		}(i)
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	inputs := [][]game.Input{sessions[0].Inputs(0), sessions[1].Inputs(1)}
	ref := match.Reference(2, 1, inputs, frames)
	for i, s := range sessions {
		sums := s.Checksums()
		for f := 0; f <= frames; f++ {
			if sums[f] != ref[f] {
				t.Fatalf("session %d frame %d differs from the replay", i, f)
			}
		}
		if s.Desync() != nil {
			t.Fatal(s.Desync())
		}
	}
}
