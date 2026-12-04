// Package wire is the packet format shared by peers and spectators.
//
// A packet is small and self-contained: every field is fixed width and
// little-endian, lists carry a one-byte count, and the decoder rejects
// anything that is not exactly what the encoder would produce, so
// Decode(Encode(p)) == p and Encode(Decode(b)) == b for every accepted b.
package wire

import (
	"encoding/binary"
	"errors"

	"github.com/VideoGameOutlaw/tetherline/game"
)

// Limits on list lengths; the decoder refuses anything larger.
const (
	MaxPlayers   = 4
	MaxRunLen    = 128 // inputs or checksums in one run
	MaxRuns      = 4
	Version      = 1
	FlagSpectate = 1 << 0
	FlagDesync   = 1 << 1 // the sender has detected a desync
)

var magic = [2]byte{'T', 'L'}

// InputRun is consecutive inputs of one player starting at frame Start.
type InputRun struct {
	Player uint8
	Start  int32
	Inputs []game.Input
}

// SumRun is the low 32 bits of the confirmed checksums of consecutive
// frames starting at Start.
type SumRun struct {
	Start int32
	Sums  []uint32
}

// Packet is everything one endpoint tells another in one datagram.
type Packet struct {
	From   uint8
	Flags  uint8
	Seq    uint16 // per-destination packet counter
	SentAt uint32 // sender's clock in microseconds, modulo 2^32
	Echo   uint32 // SentAt of the newest packet received from the destination
	Held   uint32 // microseconds between receiving that packet and sending this one
	Frame  int32  // sender's current frame
	// Advantage is how many frames the sender believes it is ahead of the
	// destination, in sixteenths of a frame.
	Advantage int16
	// AckFrame is the last frame through which the sender holds every input
	// the destination is responsible for; -1 for none.
	AckFrame int32
	// SumAck is the first checksum frame the sender has not yet received from
	// the destination.
	SumAck int32
	Inputs []InputRun
	Sums   []SumRun
}

// Errors returned by Decode.
var (
	ErrShort   = errors.New("wire: truncated packet")
	ErrMagic   = errors.New("wire: not a tetherline packet")
	ErrVersion = errors.New("wire: unsupported version")
	ErrLimit   = errors.New("wire: list longer than allowed")
	ErrTrail   = errors.New("wire: trailing bytes")
	ErrField   = errors.New("wire: field out of range")
)

const headerSize = 2 + 1 + 1 + 1 + 2 + 4*3 + 4 + 2 + 4 + 4

// Encode appends the packet to buf. Lists longer than the limits are an
// error rather than silently cut.
func Encode(buf []byte, p *Packet) ([]byte, error) {
	if len(p.Inputs) > MaxRuns || len(p.Sums) > MaxRuns {
		return buf, ErrLimit
	}
	if p.From >= MaxPlayers*2 {
		return buf, ErrField
	}
	le := binary.LittleEndian
	buf = append(buf, magic[0], magic[1], Version, p.From, p.Flags)
	buf = le.AppendUint16(buf, p.Seq)
	buf = le.AppendUint32(buf, p.SentAt)
	buf = le.AppendUint32(buf, p.Echo)
	buf = le.AppendUint32(buf, p.Held)
	buf = le.AppendUint32(buf, uint32(p.Frame))
	buf = le.AppendUint16(buf, uint16(p.Advantage))
	buf = le.AppendUint32(buf, uint32(p.AckFrame))
	buf = le.AppendUint32(buf, uint32(p.SumAck))
	buf = append(buf, uint8(len(p.Inputs)))
	for _, r := range p.Inputs {
		if len(r.Inputs) > MaxRunLen || r.Player >= MaxPlayers {
			return buf, ErrLimit
		}
		buf = append(buf, r.Player)
		buf = le.AppendUint32(buf, uint32(r.Start))
		buf = append(buf, uint8(len(r.Inputs)))
		for _, in := range r.Inputs {
			buf = le.AppendUint16(buf, uint16(in))
		}
	}
	buf = append(buf, uint8(len(p.Sums)))
	for _, r := range p.Sums {
		if len(r.Sums) > MaxRunLen {
			return buf, ErrLimit
		}
		buf = le.AppendUint32(buf, uint32(r.Start))
		buf = append(buf, uint8(len(r.Sums)))
		for _, s := range r.Sums {
			buf = le.AppendUint32(buf, s)
		}
	}
	return buf, nil
}

type reader struct {
	b   []byte
	err error
}

func (r *reader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if len(r.b) < n {
		r.err = ErrShort
		return nil
	}
	v := r.b[:n]
	r.b = r.b[n:]
	return v
}

func (r *reader) u8() uint8 {
	if v := r.take(1); v != nil {
		return v[0]
	}
	return 0
}

func (r *reader) u16() uint16 {
	if v := r.take(2); v != nil {
		return binary.LittleEndian.Uint16(v)
	}
	return 0
}

func (r *reader) u32() uint32 {
	if v := r.take(4); v != nil {
		return binary.LittleEndian.Uint32(v)
	}
	return 0
}

// Decode parses one packet. It never panics and never allocates more than
// the packet's own size warrants.
func Decode(b []byte) (*Packet, error) {
	if len(b) < headerSize {
		return nil, ErrShort
	}
	if b[0] != magic[0] || b[1] != magic[1] {
		return nil, ErrMagic
	}
	if b[2] != Version {
		return nil, ErrVersion
	}
	r := &reader{b: b[3:]}
	p := &Packet{}
	p.From = r.u8()
	p.Flags = r.u8()
	p.Seq = r.u16()
	p.SentAt = r.u32()
	p.Echo = r.u32()
	p.Held = r.u32()
	p.Frame = int32(r.u32())
	p.Advantage = int16(r.u16())
	p.AckFrame = int32(r.u32())
	p.SumAck = int32(r.u32())
	if p.From >= MaxPlayers*2 {
		return nil, ErrField
	}
	n := int(r.u8())
	if n > MaxRuns {
		return nil, ErrLimit
	}
	for i := 0; i < n && r.err == nil; i++ {
		run := InputRun{Player: r.u8(), Start: int32(r.u32())}
		k := int(r.u8())
		if run.Player >= MaxPlayers || k > MaxRunLen {
			return nil, ErrLimit
		}
		if r.err == nil && len(r.b) < 2*k {
			return nil, ErrShort
		}
		run.Inputs = make([]game.Input, 0, k)
		for j := 0; j < k; j++ {
			run.Inputs = append(run.Inputs, game.Input(r.u16()))
		}
		p.Inputs = append(p.Inputs, run)
	}
	n = int(r.u8())
	if n > MaxRuns {
		return nil, ErrLimit
	}
	for i := 0; i < n && r.err == nil; i++ {
		run := SumRun{Start: int32(r.u32())}
		k := int(r.u8())
		if k > MaxRunLen {
			return nil, ErrLimit
		}
		if r.err == nil && len(r.b) < 4*k {
			return nil, ErrShort
		}
		run.Sums = make([]uint32, 0, k)
		for j := 0; j < k; j++ {
			run.Sums = append(run.Sums, r.u32())
		}
		p.Sums = append(p.Sums, run)
	}
	if r.err != nil {
		return nil, r.err
	}
	if len(r.b) != 0 {
		return nil, ErrTrail
	}
	return p, nil
}
