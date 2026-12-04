//go:build js && wasm

// Command wasm runs matches in the browser page: every peer, the network
// simulator and the virtual clock live in this module; the page sends keys
// and slider values and draws the snapshot it gets back.
package main

import (
	"encoding/json"
	"syscall/js"

	"github.com/VideoGameOutlaw/tetherline/arena"
	"github.com/VideoGameOutlaw/tetherline/game"
	"github.com/VideoGameOutlaw/tetherline/match"
	"github.com/VideoGameOutlaw/tetherline/netsim"
	"github.com/VideoGameOutlaw/tetherline/rollback"
)

var (
	m     *match.Match
	keys  game.Input
	auto  = true
	pilot *match.Bot
	cond  netsim.Conditions
	seed  uint64 = 1
)

func conditions(rttMs, jitterMs, lossPct float64) netsim.Conditions {
	return netsim.Conditions{LatencyUS: int64(rttMs * 500), JitterUS: int64(jitterMs * 1000), Loss: int(lossPct * 10)}
}

// start(players, mode, delay, rttMs, jitterMs, lossPct)
func start(_ js.Value, a []js.Value) any {
	cond = conditions(a[3].Float(), a[4].Float(), a[5].Float())
	cfg := match.Config{Players: a[0].Int(), Spectators: 1, Seed: seed, Net: cond, InputDelay: a[2].Int(), MaxPrediction: 8, NoLogs: true,
		Human: func(now int64) game.Input {
			if auto {
				return pilot.At(now)
			}
			return keys
		}}
	pilot = match.NewBot(seed+100, 0)
	if a[1].String() == "delay" {
		cfg.MaxPrediction = 0
	}
	seed++
	var err error
	m, err = match.New(cfg)
	if err != nil {
		return err.Error()
	}
	return nil
}

func setNet(_ js.Value, a []js.Value) any {
	cond = conditions(a[0].Float(), a[1].Float(), a[2].Float())
	if m != nil {
		m.Net.SetDefault(cond)
	}
	return nil
}

// setKeys(mask) sets player 1's controls; a negative mask hands player 1
// to a bot.
func setKeys(_ js.Value, a []js.Value) any {
	k := a[0].Int()
	auto = k < 0
	if !auto {
		keys = game.Input(k)
	}
	return nil
}

// advance(ms) moves the virtual clock; at most a tenth of a second per
// call so a hidden tab does not wake up to a burst of work.
func advance(_ js.Value, a []js.Value) any {
	if m == nil {
		return nil
	}
	ms := min(max(a[0].Float(), 0), 100)
	m.Advance(m.Now + int64(ms*1000))
	return nil
}

func inject(_ js.Value, _ []js.Value) any {
	if m == nil {
		return nil
	}
	e := m.Ends[1]
	f := e.S.Frame() + 20
	e.InjectFault(f)
	return f
}

type peerView struct {
	ID        int      `json:"id"`
	Frame     int      `json:"frame"`
	Confirmed int      `json:"confirmed"`
	Players   [][7]int `json:"players"` // x, y (1/16 units), face, hp, alive, stun, score
	Shots     [][3]int `json:"shots"`   // x, y, owner
	Depth     []int    `json:"depth"`
	Watch     int      `json:"watch"`
	Timeline  string   `json:"timeline"`
	Rollbacks int      `json:"rollbacks"`
	Resim     int      `json:"resim"`
	Frames    int      `json:"frames"`
	Stalls    int      `json:"stalls"`
	Skips     int      `json:"skips"`
	RTT       float64  `json:"rtt"`
	Desync    string   `json:"desync"`
	Spectator bool     `json:"spectator"`
}

type packet struct {
	From int     `json:"from"`
	To   int     `json:"to"`
	T    float64 `json:"t"`
}

type view struct {
	Now     float64    `json:"now"`
	Peers   []peerView `json:"peers"`
	Packets []packet   `json:"packets"`
	Sent    int        `json:"sent"`
	Lost    int        `json:"lost"`
}

func snapshot(_ js.Value, _ []js.Value) any {
	if m == nil {
		return "{}"
	}
	v := view{Now: float64(m.Now) / 1000, Sent: m.Net.Stats.Sent, Lost: m.Net.Stats.Lost, Packets: []packet{}}
	for _, e := range m.Ends {
		s := e.S
		a := s.Game().(interface{ Unwrap() game.Game }).Unwrap().(*arena.Arena)
		st := s.Stats()
		pv := peerView{ID: e.ID, Frame: s.Frame(), Confirmed: s.Confirmed(), Rollbacks: st.Rollbacks, Resim: st.ResimFrames,
			Frames: st.Frames, Stalls: st.Stalls, Skips: st.Skips, Spectator: e.ID >= rollback.SpectatorBase}
		for _, p := range a.Players {
			pv.Players = append(pv.Players, [7]int{int(p.X) >> 12, int(p.Y) >> 12, int(p.Face), int(p.HP), b2i(p.Alive), int(p.Stun), int(p.Score)})
		}
		for _, sh := range a.Shots {
			pv.Shots = append(pv.Shots, [3]int{int(sh.X) >> 12, int(sh.Y) >> 12, int(sh.Owner)})
		}
		d := e.RollbackDepth
		pv.Depth = d[max(0, len(d)-120):]
		// The timeline follows one other player: who this peer most
		// needs to predict.
		pv.Watch = 1
		if e.ID == 1 {
			pv.Watch = 0
		}
		if e.ID == 0 || e.ID == 1 {
			pv.RTT = float64(s.RTT(1-e.ID)) / 1000
		}
		tl := make([]byte, 0, 48)
		for f := s.Frame() - 40; f < s.Frame()+8; f++ {
			if f < 0 {
				tl = append(tl, ' ')
				continue
			}
			used, confirmed, missed := s.Predicted(pv.Watch, f)
			_ = used
			switch {
			case f >= s.Frame():
				tl = append(tl, '.')
			case missed:
				tl = append(tl, 'x')
			case confirmed:
				tl = append(tl, 'c')
			default:
				tl = append(tl, 'p')
			}
		}
		pv.Timeline = string(tl)
		if r := s.Desync(); r != nil {
			pv.Desync = r.String()
		}
		v.Peers = append(v.Peers, pv)
	}
	for _, d := range m.Net.InFlight() {
		span := d.At - d.Sent
		t := 1.0
		if span > 0 {
			t = float64(m.Now-d.Sent) / float64(span)
		}
		v.Packets = append(v.Packets, packet{From: d.From, To: d.To, T: t})
	}
	b, _ := json.Marshal(v)
	return string(b)
}

func b2i(b bool) int {
	if b {
		return 1
	}
	return 0
}

func main() {
	js.Global().Set("tetherline", js.ValueOf(map[string]any{
		"start":    js.FuncOf(start),
		"setNet":   js.FuncOf(setNet),
		"setKeys":  js.FuncOf(setKeys),
		"advance":  js.FuncOf(advance),
		"inject":   js.FuncOf(inject),
		"snapshot": js.FuncOf(snapshot),
	}))
	js.Global().Call("dispatchEvent", js.Global().Get("Event").New("tetherline-ready"))
	select {}
}
