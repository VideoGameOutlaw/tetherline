// Package arena is a small top-down brawler for two to four players, built
// to make desyncs visible: momentum, collisions, projectiles, knockback,
// hitstun and respawns all feed back into each other, so one wrong bit
// spreads through the state within a few frames.
//
// All state is Q16.16 fixed point (package fx), so a step gives the same
// bits on every architecture.
package arena

import (
	"encoding/binary"
	"errors"

	"github.com/VideoGameOutlaw/tetherline/fx"
	"github.com/VideoGameOutlaw/tetherline/game"
)

// Input bits.
const (
	Up game.Input = 1 << iota
	Down
	Left
	Right
	Fire
	Dash
)

// Arena dimensions and tuning, in arena units (one unit is one pixel of the
// reference 480 by 270 view).
const (
	MaxPlayers = 4
	MaxShots   = 32
	Width      = 480
	Height     = 270
	StartHP    = 100
	ShotDamage = 12
)

var (
	playerR   = fx.I(10)
	shotR     = fx.I(3)
	accel     = fx.Frac(9, 10)
	friction  = fx.Frac(82, 100)
	dashBoost = fx.I(9)
	shotSpeed = fx.I(6)
	knockback = fx.I(5)
	width     = fx.I(Width)
	height    = fx.I(Height)
)

const (
	fireCooldown = 14
	dashCooldown = 45
	hitstun      = 14
	respawnDelay = 90
	shotLife     = 90
)

// diag is 1/sqrt(2) rounded to nearest.
const diag fx.F = 46341

// dirs are unit vectors for the eight facings, counter-clockwise from east,
// with y pointing down the screen.
var dirs = [8][2]fx.F{
	{fx.One, 0}, {diag, -diag}, {0, -fx.One}, {-diag, -diag},
	{-fx.One, 0}, {-diag, diag}, {0, fx.One}, {diag, diag},
}

// Player is one fighter.
type Player struct {
	X, Y, VX, VY fx.F
	Face         uint8
	HP           int16
	Stun         uint8
	Cool         uint8
	DashCool     uint8
	Respawn      uint8
	Score        uint16
	Alive        bool
}

// Shot is one projectile in flight.
type Shot struct {
	X, Y, VX, VY fx.F
	Owner        uint8
	Life         uint8
}

// Arena is the whole game state. It implements game.Game.
type Arena struct {
	frame   int32
	rng     uint32
	Players []Player
	Shots   []Shot
}

var _ game.Game = (*Arena)(nil)

var spawns = [4][2]int{{60, 60}, {420, 210}, {420, 60}, {60, 210}}

// New returns an arena with n players (clamped to 2..4) at their spawn
// points. The seed only affects later respawn positions.
func New(n int, seed uint32) *Arena {
	if n < 2 {
		n = 2
	}
	if n > MaxPlayers {
		n = MaxPlayers
	}
	if seed == 0 {
		seed = 0x9e3779b9
	}
	a := &Arena{rng: seed, Players: make([]Player, n), Shots: make([]Shot, 0, MaxShots)}
	for i := range a.Players {
		a.spawn(i, spawns[i])
		a.Players[i].Face = uint8([]int{0, 4, 4, 0}[i])
	}
	return a
}

func (a *Arena) spawn(i int, at [2]int) {
	p := &a.Players[i]
	score := p.Score
	*p = Player{X: fx.I(at[0]), Y: fx.I(at[1]), HP: StartHP, Alive: true, Score: score, Face: p.Face}
}

func (a *Arena) next() uint32 {
	x := a.rng
	x ^= x << 13
	x ^= x >> 17
	x ^= x << 5
	a.rng = x
	return x
}

// Frame implements game.Game.
func (a *Arena) Frame() int { return int(a.frame) }

// Step implements game.Game. Missing inputs count as zero.
func (a *Arena) Step(inputs []game.Input) {
	for i := range a.Players {
		var in game.Input
		if i < len(inputs) {
			in = inputs[i]
		}
		a.control(i, in)
	}
	for i := range a.Players {
		for j := i + 1; j < len(a.Players); j++ {
			a.collide(i, j)
		}
	}
	a.moveShots()
	a.frame++
}

func (a *Arena) control(i int, in game.Input) {
	p := &a.Players[i]
	if !p.Alive {
		if p.Respawn > 0 {
			p.Respawn--
		}
		if p.Respawn == 0 {
			k := a.next() % 4
			a.spawn(i, spawns[k])
		}
		return
	}
	if p.Cool > 0 {
		p.Cool--
	}
	if p.DashCool > 0 {
		p.DashCool--
	}
	if p.Stun > 0 {
		p.Stun--
	} else {
		dx, dy := 0, 0
		if in&Left != 0 {
			dx--
		}
		if in&Right != 0 {
			dx++
		}
		if in&Up != 0 {
			dy--
		}
		if in&Down != 0 {
			dy++
		}
		if dx != 0 || dy != 0 {
			p.Face = facing(dx, dy)
			d := dirs[p.Face]
			p.VX += fx.Mul(d[0], accel)
			p.VY += fx.Mul(d[1], accel)
		}
		if in&Dash != 0 && p.DashCool == 0 {
			d := dirs[p.Face]
			p.VX += fx.Mul(d[0], dashBoost)
			p.VY += fx.Mul(d[1], dashBoost)
			p.DashCool = dashCooldown
		}
		if in&Fire != 0 && p.Cool == 0 && len(a.Shots) < MaxShots {
			d := dirs[p.Face]
			reach := playerR + shotR + fx.One
			a.Shots = append(a.Shots, Shot{
				X: p.X + fx.Mul(d[0], reach), Y: p.Y + fx.Mul(d[1], reach),
				VX: fx.Mul(d[0], shotSpeed) + p.VX/2, VY: fx.Mul(d[1], shotSpeed) + p.VY/2,
				Owner: uint8(i), Life: shotLife,
			})
			p.Cool = fireCooldown
		}
	}
	p.VX = fx.Mul(p.VX, friction)
	p.VY = fx.Mul(p.VY, friction)
	p.X += p.VX
	p.Y += p.VY
	bounce(p)
}

func facing(dx, dy int) uint8 {
	switch {
	case dx > 0 && dy == 0:
		return 0
	case dx > 0 && dy < 0:
		return 1
	case dx == 0 && dy < 0:
		return 2
	case dx < 0 && dy < 0:
		return 3
	case dx < 0 && dy == 0:
		return 4
	case dx < 0 && dy > 0:
		return 5
	case dx == 0 && dy > 0:
		return 6
	}
	return 7
}

// bounce keeps a player inside the walls, reflecting half the speed.
func bounce(p *Player) {
	if p.X < playerR {
		p.X, p.VX = playerR, -p.VX/2
	} else if p.X > width-playerR {
		p.X, p.VX = width-playerR, -p.VX/2
	}
	if p.Y < playerR {
		p.Y, p.VY = playerR, -p.VY/2
	} else if p.Y > height-playerR {
		p.Y, p.VY = height-playerR, -p.VY/2
	}
}

// collide separates two overlapping players along the line between them.
func (a *Arena) collide(i, j int) {
	p, q := &a.Players[i], &a.Players[j]
	if !p.Alive || !q.Alive {
		return
	}
	dx, dy := q.X-p.X, q.Y-p.Y
	d := fx.Len(dx, dy)
	if d >= 2*playerR {
		return
	}
	var nx, ny fx.F
	if d == 0 {
		nx, ny, d = fx.One, 0, 0
	} else {
		nx, ny = fx.Div(dx, d), fx.Div(dy, d)
	}
	push := (2*playerR - d) / 2
	px, py := fx.Mul(nx, push), fx.Mul(ny, push)
	p.X, p.Y = p.X-px, p.Y-py
	q.X, q.Y = q.X+px, q.Y+py
	// Exchange the normal components of velocity: an elastic bump.
	vp := fx.Mul(p.VX, nx) + fx.Mul(p.VY, ny)
	vq := fx.Mul(q.VX, nx) + fx.Mul(q.VY, ny)
	if vp > vq {
		dv := vp - vq
		p.VX, p.VY = p.VX-fx.Mul(dv, nx), p.VY-fx.Mul(dv, ny)
		q.VX, q.VY = q.VX+fx.Mul(dv, nx), q.VY+fx.Mul(dv, ny)
	}
	bounce(p)
	bounce(q)
}

func (a *Arena) moveShots() {
	kept := a.Shots[:0]
	for _, s := range a.Shots {
		s.X += s.VX
		s.Y += s.VY
		s.Life--
		if s.Life == 0 || s.X < 0 || s.Y < 0 || s.X > width || s.Y > height {
			continue
		}
		if a.hit(&s) {
			continue
		}
		kept = append(kept, s)
	}
	a.Shots = kept
}

func (a *Arena) hit(s *Shot) bool {
	for i := range a.Players {
		p := &a.Players[i]
		if !p.Alive || i == int(s.Owner) {
			continue
		}
		if fx.Len(p.X-s.X, p.Y-s.Y) >= playerR+shotR {
			continue
		}
		speed := fx.Len(s.VX, s.VY)
		p.VX += fx.Mul(fx.Div(s.VX, speed), knockback)
		p.VY += fx.Mul(fx.Div(s.VY, speed), knockback)
		p.Stun = hitstun
		p.HP -= ShotDamage
		if p.HP <= 0 {
			p.HP, p.Alive, p.Respawn = 0, false, respawnDelay
			p.VX, p.VY, p.Stun = 0, 0, 0
			a.Players[s.Owner].Score++
		}
		return true
	}
	return false
}

// Save implements game.Game. The layout is little-endian and fixed.
func (a *Arena) Save(buf []byte) []byte {
	le := binary.LittleEndian
	buf = le.AppendUint32(buf, uint32(a.frame))
	buf = le.AppendUint32(buf, a.rng)
	buf = append(buf, uint8(len(a.Players)), uint8(len(a.Shots)))
	for _, p := range a.Players {
		for _, v := range [4]fx.F{p.X, p.Y, p.VX, p.VY} {
			buf = le.AppendUint32(buf, uint32(v))
		}
		buf = append(buf, p.Face)
		buf = le.AppendUint16(buf, uint16(p.HP))
		buf = append(buf, p.Stun, p.Cool, p.DashCool, p.Respawn)
		buf = le.AppendUint16(buf, p.Score)
		buf = append(buf, b2u(p.Alive))
	}
	for _, s := range a.Shots {
		for _, v := range [4]fx.F{s.X, s.Y, s.VX, s.VY} {
			buf = le.AppendUint32(buf, uint32(v))
		}
		buf = append(buf, s.Owner, s.Life)
	}
	return buf
}

const (
	headerSize = 10
	playerSize = 16 + 1 + 2 + 4 + 2 + 1
	shotSize   = 16 + 2
)

// Load implements game.Game.
func (a *Arena) Load(b []byte) error {
	le := binary.LittleEndian
	if len(b) < headerSize {
		return errors.New("arena: short state")
	}
	np, ns := int(b[8]), int(b[9])
	if np < 2 || np > MaxPlayers || ns > MaxShots || len(b) != headerSize+np*playerSize+ns*shotSize {
		return errors.New("arena: bad state size")
	}
	a.frame = int32(le.Uint32(b))
	a.rng = le.Uint32(b[4:])
	if cap(a.Players) < np {
		a.Players = make([]Player, np)
	}
	a.Players = a.Players[:np]
	if a.Shots == nil {
		a.Shots = make([]Shot, 0, MaxShots)
	}
	a.Shots = a.Shots[:0]
	off := headerSize
	f := func() fx.F { v := fx.F(int32(le.Uint32(b[off:]))); off += 4; return v }
	for i := range a.Players {
		p := &a.Players[i]
		p.X, p.Y, p.VX, p.VY = f(), f(), f(), f()
		p.Face = b[off] & 7
		p.HP = int16(le.Uint16(b[off+1:]))
		p.Stun, p.Cool, p.DashCool, p.Respawn = b[off+3], b[off+4], b[off+5], b[off+6]
		p.Score = le.Uint16(b[off+7:])
		p.Alive = b[off+9] != 0
		off += playerSize - 16
	}
	for i := 0; i < ns; i++ {
		var s Shot
		s.X, s.Y, s.VX, s.VY = f(), f(), f(), f()
		s.Owner, s.Life = b[off], b[off+1]
		off += 2
		if int(s.Owner) >= np {
			return errors.New("arena: shot owner out of range")
		}
		a.Shots = append(a.Shots, s)
	}
	return nil
}

// Checksum implements game.Game. It walks the same fields as Save.
func (a *Arena) Checksum() uint64 {
	h := game.NewHasher()
	h.I32(a.frame)
	h.U32(a.rng)
	h.U8(uint8(len(a.Players)))
	h.U8(uint8(len(a.Shots)))
	for _, p := range a.Players {
		h.I32(int32(p.X))
		h.I32(int32(p.Y))
		h.I32(int32(p.VX))
		h.I32(int32(p.VY))
		h.U8(p.Face)
		h.U16(uint16(p.HP))
		h.U8(p.Stun)
		h.U8(p.Cool)
		h.U8(p.DashCool)
		h.U8(p.Respawn)
		h.U16(p.Score)
		h.U8(b2u(p.Alive))
	}
	for _, s := range a.Shots {
		h.I32(int32(s.X))
		h.I32(int32(s.Y))
		h.I32(int32(s.VX))
		h.I32(int32(s.VY))
		h.U8(s.Owner)
		h.U8(s.Life)
	}
	return uint64(h)
}

func b2u(b bool) uint8 {
	if b {
		return 1
	}
	return 0
}
