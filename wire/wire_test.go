package wire

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/VideoGameOutlaw/tetherline/game"
)

func sample() *Packet {
	return &Packet{
		From: 2, Flags: FlagSpectate, Seq: 65535, SentAt: 1 << 31, Echo: 7, Held: 16000,
		Frame: 1234, Advantage: -40, AckFrame: -1, SumAck: 96,
		Inputs: []InputRun{{Player: 3, Start: 1200, Inputs: []game.Input{1, 2, 0xffff}}, {Player: 0, Start: 5, Inputs: []game.Input{}}},
		Sums:   []SumRun{{Start: 1184, Sums: []uint32{0xdeadbeef, 1}}},
	}
}

func TestRoundTrip(t *testing.T) {
	p := sample()
	b, err := Encode(nil, p)
	if err != nil {
		t.Fatal(err)
	}
	q, err := Decode(b)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(p, q) {
		t.Fatalf("got %+v", q)
	}
	want := headerSize + 1 + (1 + 4 + 1 + 6) + (1 + 4 + 1) + 1 + (4 + 1 + 8)
	if len(b) != want {
		t.Fatalf("size %d, want %d", len(b), want)
	}
}

func TestRejects(t *testing.T) {
	good, _ := Encode(nil, sample())
	for i := 0; i < len(good); i++ {
		if _, err := Decode(good[:i]); err == nil {
			t.Fatalf("accepted a packet cut to %d bytes", i)
		}
	}
	if _, err := Decode(append(append([]byte(nil), good...), 0)); err != ErrTrail {
		t.Fatalf("trailing byte: %v", err)
	}
	bad := append([]byte(nil), good...)
	bad[0] = 'X'
	if _, err := Decode(bad); err != ErrMagic {
		t.Fatal(err)
	}
	bad = append([]byte(nil), good...)
	bad[2] = 9
	if _, err := Decode(bad); err != ErrVersion {
		t.Fatal(err)
	}
	long := &Packet{Inputs: []InputRun{{Inputs: make([]game.Input, MaxRunLen+1)}}}
	if _, err := Encode(nil, long); err != ErrLimit {
		t.Fatal("encoded an over-long run")
	}
}

func FuzzDecode(f *testing.F) {
	good, _ := Encode(nil, sample())
	f.Add(good)
	empty, _ := Encode(nil, &Packet{})
	f.Add(empty)
	f.Add([]byte("TL\x01"))
	f.Fuzz(func(t *testing.T, b []byte) {
		p, err := Decode(b)
		if err != nil {
			return
		}
		again, err := Encode(nil, p)
		if err != nil {
			t.Fatalf("decoded packet does not encode: %v", err)
		}
		if !bytes.Equal(again, b) {
			t.Fatalf("not canonical:\n%x\n%x", b, again)
		}
	})
}

// TestEncodeRefusesWhatDecodeRejects: the encoder must not produce a
// packet the decoder refuses, such as a sender id out of range.
func TestEncodeRefusesWhatDecodeRejects(t *testing.T) {
	for _, p := range []*Packet{
		{From: 2 * MaxPlayers},
		{From: 255},
		{Inputs: []InputRun{{Player: MaxPlayers}}},
		{Sums: []SumRun{{Sums: make([]uint32, MaxRunLen+1)}}},
		{Inputs: make([]InputRun, MaxRuns+1)},
	} {
		if b, err := Encode(nil, p); err == nil {
			_, derr := Decode(b)
			t.Fatalf("encoded %+v, which decodes with %v", p, derr)
		}
	}
}

// FuzzRoundTrip builds packets from fuzz data and requires that whatever
// encodes decodes to the same packet.
func FuzzRoundTrip(f *testing.F) {
	f.Add(uint8(1), uint8(3), uint16(7), int32(-1), int32(5), []byte{1, 2, 3, 4, 5, 6, 7, 8, 9})
	f.Add(uint8(9), uint8(0), uint16(0), int32(1<<30), int32(0), []byte{})
	f.Fuzz(func(t *testing.T, from, flags uint8, seq uint16, frame, ack int32, data []byte) {
		p := &Packet{From: from, Flags: flags, Seq: seq, Frame: frame, AckFrame: ack, SumAck: frame ^ ack,
			SentAt: uint32(frame) * 3, Echo: uint32(ack), Held: uint32(seq) << 8, Advantage: int16(seq)}
		// Carve runs out of the data: a header byte gives the player (or
		// nothing) and the length; the values follow.
		for len(data) >= 2 {
			n := int(data[1]) % (MaxRunLen + 8)
			data = data[2:]
			vals := data[:min(len(data), n)]
			data = data[len(vals):]
			if n%2 == 0 {
				r := InputRun{Player: uint8(n) % (MaxPlayers + 1), Start: frame - int32(n), Inputs: []game.Input{}}
				for _, v := range vals {
					r.Inputs = append(r.Inputs, game.Input(v)*257)
				}
				p.Inputs = append(p.Inputs, r)
			} else {
				r := SumRun{Start: ack + int32(n), Sums: []uint32{}}
				for _, v := range vals {
					r.Sums = append(r.Sums, uint32(v)*0x01010101)
				}
				p.Sums = append(p.Sums, r)
			}
		}
		b, err := Encode(nil, p)
		if err != nil {
			return
		}
		q, err := Decode(b)
		if err != nil {
			t.Fatalf("encoded packet does not decode: %v", err)
		}
		if p.Inputs == nil {
			p.Inputs = q.Inputs
		}
		if p.Sums == nil {
			p.Sums = q.Sums
		}
		if !reflect.DeepEqual(p, q) {
			t.Fatalf("round trip changed the packet:\n%+v\n%+v", p, q)
		}
	})
}
