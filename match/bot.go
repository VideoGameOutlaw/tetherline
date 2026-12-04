package match

import "github.com/VideoGameOutlaw/tetherline/game"

// Bot plays a player: it holds a control for a random time between 50 and
// 400 ms, then picks another. Its choices depend only on its seed and on
// the virtual time, never on what the session does.
type Bot struct {
	rng     uint64
	cur     game.Input
	until   int64
	changed int64
}

// NewBot returns the bot for one player of a match seed.
func NewBot(seed uint64, player int) *Bot {
	return &Bot{rng: seed*0x2545f4914f6cdd1d + uint64(player+1)*0x9e3779b97f4a7c15}
}

func (b *Bot) next() uint64 {
	b.rng += 0x9e3779b97f4a7c15
	z := b.rng
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// At returns the control held at virtual time now (microseconds); now must
// not decrease between calls.
func (b *Bot) At(now int64) game.Input {
	for now >= b.until {
		r := b.next()
		hold := 50000 + int64(r%350000)
		moves := []game.Input{0, 1, 2, 4, 8, 1 | 4, 1 | 8, 2 | 4, 2 | 8}
		r2 := b.next()
		in := moves[r2%uint64(len(moves))]
		r3 := b.next()
		if r3%3 == 0 {
			in |= 16 // fire
		}
		if r3%11 == 0 {
			in |= 32 // dash
		}
		b.changed = b.until
		b.cur = in
		b.until += hold
	}
	return b.cur
}
