// Package game defines the contract a simulation must meet to run under a
// rollback session, and a checksum helper.
package game

// Input is one player's controls for one frame, as a bit set.
type Input uint16

// Game is a deterministic simulation. Step must depend only on the current
// state and the inputs: no clocks, no maps iterated for effect, no floats
// that a compiler may contract differently on another architecture.
type Game interface {
	// Frame is the number of steps taken since the start.
	Frame() int
	// Step advances one frame with one input per player.
	Step(inputs []Input)
	// Save appends the complete state to buf and returns it.
	Save(buf []byte) []byte
	// Load restores a state produced by Save.
	Load(state []byte) error
	// Checksum summarises the complete state.
	Checksum() uint64
}

// Hasher is FNV-1a over 64 bits, fed with fixed-width integers so that the
// value does not depend on byte order or word size.
type Hasher uint64

// NewHasher returns the FNV-1a offset basis.
func NewHasher() Hasher { return 14695981039346656037 }

// U8 mixes one byte.
func (h *Hasher) U8(b uint8) {
	*h = (*h ^ Hasher(b)) * 1099511628211
}

// U16 mixes a 16-bit value, low byte first.
func (h *Hasher) U16(v uint16) { h.U8(uint8(v)); h.U8(uint8(v >> 8)) }

// U32 mixes a 32-bit value, low byte first.
func (h *Hasher) U32(v uint32) { h.U16(uint16(v)); h.U16(uint16(v >> 16)) }

// I32 mixes a signed 32-bit value.
func (h *Hasher) I32(v int32) { h.U32(uint32(v)) }

// U64 mixes a 64-bit value.
func (h *Hasher) U64(v uint64) { h.U32(uint32(v)); h.U32(uint32(v >> 32)) }
