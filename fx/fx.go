// Package fx is Q16.16 fixed-point arithmetic for game state.
//
// Every operation is integer arithmetic, so results are identical on every
// architecture and compiler. Products are formed in 64 bits and shifted back
// with an arithmetic shift, which rounds toward negative infinity.
package fx

// F is a Q16.16 number: the high 16 bits are the integer part.
type F int32

// One is 1.0.
const One F = 1 << 16

// Half is 0.5.
const Half F = 1 << 15

// I converts an integer.
func I(n int) F { return F(int32(n) << 16) }

// Frac returns num/den as a fixed-point number, rounded toward zero.
func Frac(num, den int) F { return F(int64(num) << 16 / int64(den)) }

// Int returns the integer part, rounded toward negative infinity.
func (a F) Int() int { return int(a >> 16) }

// Mul multiplies two fixed-point numbers.
func Mul(a, b F) F { return F((int64(a) * int64(b)) >> 16) }

// Div divides a by b. Division by zero returns zero.
func Div(a, b F) F {
	if b == 0 {
		return 0
	}
	return F((int64(a) << 16) / int64(b))
}

// Abs returns |a|.
func Abs(a F) F {
	if a < 0 {
		return -a
	}
	return a
}

// Clamp limits a to [lo, hi].
func Clamp(a, lo, hi F) F {
	if a < lo {
		return lo
	}
	if a > hi {
		return hi
	}
	return a
}

// Sqrt returns the square root of a non-negative number; negative input
// returns zero. It is exact to the last bit (floor of the true root).
func Sqrt(a F) F {
	if a <= 0 {
		return 0
	}
	return F(isqrt(uint64(a) << 16))
}

// Len returns the length of the vector (x, y). The intermediate sum is
// exact; a length beyond the range of F saturates at the largest value.
func Len(x, y F) F {
	sq := uint64(int64(x)*int64(x)) + uint64(int64(y)*int64(y))
	r := isqrt(sq)
	if r > 1<<31-1 {
		return 1<<31 - 1
	}
	return F(r)
}

// isqrt is floor(sqrt(n)) by the bitwise method.
func isqrt(n uint64) uint64 {
	var r uint64
	bit := uint64(1) << 62
	for bit > n {
		bit >>= 2
	}
	for bit != 0 {
		if n >= r+bit {
			n -= r + bit
			r = r>>1 + bit
		} else {
			r >>= 1
		}
		bit >>= 2
	}
	return r
}
