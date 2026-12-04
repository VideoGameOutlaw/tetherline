// Package netsim is a deterministic network simulator driven by a virtual
// clock. It delays, drops, duplicates and reorders datagrams between numbered
// endpoints, serialises them at a link rate, and adds latency spikes. Every
// random choice comes from one seeded generator in the order Send is called,
// so a run is a pure function of its seed and its traffic.
package netsim

import "container/heap"

// Conditions describe one direction of a link. Times are microseconds and
// probabilities are per mille.
type Conditions struct {
	LatencyUS int64 // one-way base delay
	JitterUS  int64 // extra delay drawn uniformly from [0, JitterUS]
	Loss      int   // chance a datagram is dropped
	Dup       int   // chance a datagram is delivered twice
	// Reorder is the chance a datagram may overtake earlier ones. Without it
	// a link stays first-in first-out even with jitter.
	Reorder int
	// BandwidthBps caps the link rate in bits per second; 0 is unlimited.
	BandwidthBps int64
	// QueueUS is the most serialisation backlog a link holds before it drops
	// new datagrams; 0 means 200 ms.
	QueueUS int64
	// Spikes: every SpikeEveryUS, for SpikeLenUS, datagrams sent get
	// SpikeExtraUS more delay. The phase is drawn from the seed per link.
	SpikeEveryUS, SpikeLenUS, SpikeExtraUS int64
}

// Delivery is a datagram arriving at its destination.
type Delivery struct {
	Sent     int64
	At       int64
	From, To int
	Data     []byte
}

// Stats count what happened to traffic.
type Stats struct {
	Sent, Delivered, Lost, Duplicated, Queued int
	Bytes                                     int64
}

type link struct {
	cond     Conditions
	busyTill int64 // when the transmitter is free
	lastAt   int64 // latest delivery time scheduled, for FIFO order
	phase    int64
	phaseSet bool
}

type event struct {
	d   Delivery
	seq uint64
}

type events []event

func (e events) Len() int { return len(e) }
func (e events) Less(i, j int) bool {
	if e[i].d.At != e[j].d.At {
		return e[i].d.At < e[j].d.At
	}
	return e[i].seq < e[j].seq
}
func (e events) Swap(i, j int) { e[i], e[j] = e[j], e[i] }
func (e *events) Push(x any)   { *e = append(*e, x.(event)) }
func (e *events) Pop() any     { old := *e; x := old[len(old)-1]; *e = old[:len(old)-1]; return x }

// Net is the simulated network.
type Net struct {
	now   int64
	rng   uint64
	seq   uint64
	def   Conditions
	links map[[2]int]*link
	q     events
	Stats Stats
}

// New returns a network whose links all start with the given conditions.
func New(seed uint64, def Conditions) *Net {
	return &Net{rng: seed, def: def, links: map[[2]int]*link{}}
}

// Now is the virtual time in microseconds.
func (n *Net) Now() int64 { return n.now }

// SetDefault changes the conditions of every link, existing and future.
func (n *Net) SetDefault(c Conditions) {
	n.def = c
	for _, l := range n.links {
		l.cond = c
	}
}

// SetLink changes the conditions of the link from one endpoint to another.
func (n *Net) SetLink(from, to int, c Conditions) { n.link(from, to).cond = c }

func (n *Net) link(from, to int) *link {
	k := [2]int{from, to}
	l := n.links[k]
	if l == nil {
		l = &link{cond: n.def}
		n.links[k] = l
	}
	return l
}

// rand is splitmix64.
func (n *Net) rand() uint64 {
	n.rng += 0x9e3779b97f4a7c15
	z := n.rng
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (n *Net) chance(permille int) bool {
	if permille <= 0 {
		return false
	}
	r := n.rand() % 1000
	return int(r) < permille
}

func (n *Net) upto(max int64) int64 {
	if max <= 0 {
		return 0
	}
	r := n.rand() % uint64(max+1)
	return int64(r)
}

// Send queues a datagram from one endpoint to another at the current time.
// The data is copied.
func (n *Net) Send(from, to int, data []byte) {
	l := n.link(from, to)
	c := l.cond
	n.Stats.Sent++
	n.Stats.Bytes += int64(len(data))
	if !l.phaseSet {
		l.phase, l.phaseSet = n.upto(c.SpikeEveryUS), true
	}
	// Serialisation at the link rate, with a bounded queue.
	depart := n.now
	if c.BandwidthBps > 0 {
		if l.busyTill > depart {
			depart = l.busyTill
		}
		limit := c.QueueUS
		if limit == 0 {
			limit = 200000
		}
		if depart-n.now > limit {
			n.Stats.Queued++
			n.Stats.Lost++
			return
		}
		l.busyTill = depart + int64(len(data)+28)*8*1000000/c.BandwidthBps
		depart = l.busyTill
	}
	if n.chance(c.Loss) {
		n.Stats.Lost++
		return
	}
	copies := 1
	if n.chance(c.Dup) {
		copies = 2
		n.Stats.Duplicated++
	}
	for i := 0; i < copies; i++ {
		at := depart + c.LatencyUS
		jitter := n.upto(c.JitterUS)
		at += jitter
		if c.SpikeEveryUS > 0 && (n.now+l.phase)%c.SpikeEveryUS < c.SpikeLenUS {
			at += c.SpikeExtraUS
		}
		if n.chance(c.Reorder) {
			// Free to overtake: no FIFO clamp.
		} else if at < l.lastAt {
			at = l.lastAt
		}
		if at > l.lastAt {
			l.lastAt = at
		}
		n.seq++
		heap.Push(&n.q, event{d: Delivery{Sent: n.now, At: at, From: from, To: to, Data: append([]byte(nil), data...)}, seq: n.seq})
	}
}

// Advance moves the clock forward; it never moves backward.
func (n *Net) Advance(to int64) {
	if to > n.now {
		n.now = to
	}
}

// Pop returns the next datagram due at or before the current time.
func (n *Net) Pop() (Delivery, bool) {
	if len(n.q) == 0 || n.q[0].d.At > n.now {
		return Delivery{}, false
	}
	e := heap.Pop(&n.q).(event)
	n.Stats.Delivered++
	return e.d, true
}

// NextAt is the delivery time of the earliest datagram in flight.
func (n *Net) NextAt() (int64, bool) {
	if len(n.q) == 0 {
		return 0, false
	}
	return n.q[0].d.At, true
}

// InFlight lists the datagrams in flight, in no particular order; it is
// meant for drawing.
func (n *Net) InFlight() []Delivery {
	out := make([]Delivery, len(n.q))
	for i, e := range n.q {
		out[i] = e.d
	}
	return out
}

// Pending is the number of datagrams in flight.
func (n *Net) Pending() int { return len(n.q) }
