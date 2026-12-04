// Package udp carries session packets over UDP on the loopback interface
// and runs a session against the wall clock. It refuses any address that is
// not loopback: the library is a laboratory, not a game server.
package udp

import (
	"errors"
	"net"
	"time"

	"github.com/VideoGameOutlaw/tetherline/game"
	"github.com/VideoGameOutlaw/tetherline/rollback"
)

// ErrNotLoopback is returned for any address off the loopback interface.
var ErrNotLoopback = errors.New("udp: only loopback addresses are allowed")

// Conn is a UDP socket with a table of endpoint ids.
type Conn struct {
	c     *net.UDPConn
	peers map[int]*net.UDPAddr
	buf   []byte
}

// Listen opens a socket, for example on "127.0.0.1:0".
func Listen(addr string) (*Conn, error) {
	a, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return nil, err
	}
	if !a.IP.IsLoopback() {
		return nil, ErrNotLoopback
	}
	c, err := net.ListenUDP("udp", a)
	if err != nil {
		return nil, err
	}
	return &Conn{c: c, peers: map[int]*net.UDPAddr{}, buf: make([]byte, 2048)}, nil
}

// Addr is the bound address.
func (c *Conn) Addr() *net.UDPAddr { return c.c.LocalAddr().(*net.UDPAddr) }

// Close closes the socket.
func (c *Conn) Close() error { return c.c.Close() }

// SetPeer maps an endpoint id to an address.
func (c *Conn) SetPeer(id int, addr string) error {
	a, err := net.ResolveUDPAddr("udp", addr)
	if err != nil {
		return err
	}
	if !a.IP.IsLoopback() {
		return ErrNotLoopback
	}
	c.peers[id] = a
	return nil
}

// Send writes one datagram to an endpoint. Unknown endpoints are skipped.
func (c *Conn) Send(to int, b []byte) error {
	a := c.peers[to]
	if a == nil {
		return nil
	}
	_, err := c.c.WriteToUDP(b, a)
	return err
}

// Recv reads one datagram or returns false at the deadline.
func (c *Conn) Recv(deadline time.Time) ([]byte, bool, error) {
	if err := c.c.SetReadDeadline(deadline); err != nil {
		return nil, false, err
	}
	n, _, err := c.c.ReadFromUDP(c.buf)
	if err != nil {
		var ne net.Error
		if errors.As(err, &ne) && ne.Timeout() {
			return nil, false, nil
		}
		return nil, false, err
	}
	return c.buf[:n], true, nil
}

// Options control Play.
type Options struct {
	Frames  int                        // confirm this many frames, then stop
	Linger  time.Duration              // keep answering after finishing so peers can finish too
	Timeout time.Duration              // give up after this long
	Input   func(frame int) game.Input // local control for each tick
	OnTick  func(s *rollback.Session)  // optional observer
}

// Play runs a session at 60 frames per second of wall-clock time until it
// has confirmed Frames frames, then lingers.
func Play(s *rollback.Session, c *Conn, o Options) error {
	start := time.Now()
	now := func() int64 { return time.Since(start).Microseconds() }
	period := 16667 * time.Microsecond
	next := start
	var doneAt time.Time
	for {
		for {
			b, ok, err := c.Recv(next)
			if err != nil {
				return err
			}
			if !ok {
				break
			}
			s.Receive(now(), b)
		}
		in := game.Input(0)
		if o.Input != nil {
			in = o.Input(s.Frame())
		}
		s.Tick(now(), in)
		for _, out := range s.Flush(now()) {
			if err := c.Send(out.To, out.Data); err != nil {
				return err
			}
		}
		if o.OnTick != nil {
			o.OnTick(s)
		}
		next = next.Add(period)
		if doneAt.IsZero() && s.Finalized() > o.Frames {
			doneAt = time.Now()
		}
		if !doneAt.IsZero() && time.Since(doneAt) >= o.Linger {
			return nil
		}
		if o.Timeout > 0 && time.Since(start) > o.Timeout {
			return errors.New("udp: timed out")
		}
	}
}
