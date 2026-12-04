package arena

import (
	"bytes"
	"testing"

	"github.com/VideoGameOutlaw/tetherline/game"
)

// script drives every player with a fixed pseudo-random pattern.
func script(seed uint32, frames, players int) [][]game.Input {
	x := seed | 1
	out := make([][]game.Input, frames)
	cur := make([]game.Input, players)
	for f := range out {
		for p := range cur {
			x ^= x << 13
			x ^= x >> 17
			x ^= x << 5
			if x%7 == 0 {
				cur[p] = game.Input(x>>8) & 63
			}
		}
		out[f] = append([]game.Input(nil), cur...)
	}
	return out
}

func run(n int, inputs [][]game.Input) *Arena {
	a := New(n, 7)
	for _, in := range inputs {
		a.Step(in)
	}
	return a
}

func TestDeterministicReplay(t *testing.T) {
	in := script(42, 1200, 4)
	a, b := run(4, in), run(4, in)
	if a.Checksum() != b.Checksum() || a.Frame() != 1200 {
		t.Fatal("two runs of the same inputs differ")
	}
}

func TestTheGameIsEventful(t *testing.T) {
	a := New(4, 7)
	in := script(3, 3000, 4)
	hits, kills := 0, 0
	for _, f := range in {
		before := make([]int16, len(a.Players))
		for i, p := range a.Players {
			before[i] = p.HP
		}
		a.Step(f)
		for i, p := range a.Players {
			if p.HP < before[i] {
				hits++
				if !p.Alive {
					kills++
				}
			}
		}
	}
	if hits < 20 || kills < 1 {
		t.Fatalf("too quiet to show desyncs: %d hits, %d kills", hits, kills)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	in := script(9, 900, 3)
	a := New(3, 1)
	for f, step := range in {
		a.Step(step)
		if f%97 != 0 {
			continue
		}
		snap := a.Save(nil)
		b := New(2, 99)
		if err := b.Load(snap); err != nil {
			t.Fatal(err)
		}
		if b.Checksum() != a.Checksum() || !bytes.Equal(b.Save(nil), snap) {
			t.Fatalf("frame %d: load is not the inverse of save", f)
		}
		// Both continue identically.
		for _, s := range in[f+1 : min(f+60, len(in))] {
			b.Step(s)
		}
		c := New(3, 1)
		_ = c.Load(snap)
		for _, s := range in[f+1 : min(f+60, len(in))] {
			c.Step(s)
		}
		if b.Checksum() != c.Checksum() {
			t.Fatal("restored states diverge")
		}
	}
}

// TestChecksumCoversEveryByte flips each byte of a saved state with shots in
// flight; the checksum must change every time. A checksum that skips part of
// the state would let a desync in that part go unnoticed.
func TestChecksumCoversEveryByte(t *testing.T) {
	a := New(4, 5)
	for _, s := range script(11, 400, 4) {
		a.Step(s)
		if len(a.Shots) >= 3 {
			break
		}
	}
	if len(a.Shots) == 0 {
		t.Fatal("no shots to cover")
	}
	snap := a.Save(nil)
	sum := a.Checksum()
	for i := range snap {
		if i == 8 || i == 9 {
			continue // counts; changing them changes the layout
		}
		mut := append([]byte(nil), snap...)
		mut[i] ^= 0x01
		b := New(2, 1)
		if err := b.Load(mut); err != nil {
			continue // rejected outright, also fine
		}
		if !bytes.Equal(b.Save(nil), mut) {
			continue // a field Load normalises
		}
		if b.Checksum() == sum {
			t.Fatalf("byte %d of %d is not covered by the checksum", i, len(snap))
		}
	}
}

func TestLoadRejectsGarbage(t *testing.T) {
	a := New(2, 1)
	for _, b := range [][]byte{nil, {1, 2, 3}, make([]byte, 10), make([]byte, 200)} {
		if a.Load(b) == nil {
			t.Fatalf("accepted %d bytes", len(b))
		}
	}
}

func TestWallsHold(t *testing.T) {
	a := New(2, 1)
	for i := 0; i < 400; i++ {
		a.Step([]game.Input{Left | Up | Dash, Right | Down | Dash})
	}
	for _, p := range a.Players {
		if p.X < playerR || p.X > width-playerR || p.Y < playerR || p.Y > height-playerR {
			t.Fatalf("player left the arena: %+v", p)
		}
	}
	if a.Players[0].X != playerR || a.Players[0].Y != playerR {
		t.Fatal("player 0 should rest in the top-left corner")
	}
}

func TestShotHits(t *testing.T) {
	a := New(2, 1)
	a.Players[0].X, a.Players[0].Y = width/2-60*65536, height/2
	a.Players[1].X, a.Players[1].Y = width/2, height/2
	a.Players[0].Face = 0
	a.Step([]game.Input{Fire, 0})
	for i := 0; i < 20; i++ {
		a.Step(nil)
	}
	if a.Players[1].HP != StartHP-ShotDamage {
		t.Fatalf("hp = %d", a.Players[1].HP)
	}
}

// TestSaveSharesNothing: a saved state must not share memory with the live
// game in either direction. Stepping after a save (shots appended and
// compacted, players moved) must leave the saved bytes alone, and changing
// the bytes after a load must leave the loaded game alone; otherwise a
// rollback would restore mutated data.
func TestSaveSharesNothing(t *testing.T) {
	in := script(3, 600, 4)
	a := New(4, 2)
	for f, step := range in {
		a.Step(step)
		if f%50 != 49 {
			continue
		}
		snap := a.Save(nil)
		keep := append([]byte(nil), snap...)
		sum := a.Checksum()
		for _, s := range in[:40] {
			a.Step(s)
		}
		if !bytes.Equal(snap, keep) {
			t.Fatalf("frame %d: stepping changed a saved state", f)
		}
		if err := a.Load(snap); err != nil {
			t.Fatal(err)
		}
		for i := range snap {
			snap[i] ^= 0xff
		}
		if a.Checksum() != sum {
			t.Fatalf("frame %d: the loaded game follows changes to the saved bytes", f)
		}
	}
}
