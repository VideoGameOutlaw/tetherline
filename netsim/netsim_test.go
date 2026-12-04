package netsim

import (
	"reflect"
	"testing"
)

func drain(n *Net, until int64) []Delivery {
	var out []Delivery
	for t := n.Now(); t <= until; t += 1000 {
		n.Advance(t)
		for {
			d, ok := n.Pop()
			if !ok {
				break
			}
			out = append(out, d)
		}
	}
	return out
}

func traffic(seed uint64, c Conditions) ([]Delivery, Stats) {
	n := New(seed, c)
	for i := 0; i < 500; i++ {
		n.Advance(int64(i) * 2000)
		n.Send(0, 1, []byte{byte(i), byte(i >> 8)})
		if i%3 == 0 {
			n.Send(1, 0, []byte{byte(i)})
		}
	}
	return drain(n, 3_000_000), n.Stats
}

func TestSameSeedSameRun(t *testing.T) {
	c := Conditions{LatencyUS: 30000, JitterUS: 20000, Loss: 50, Dup: 30, Reorder: 100, BandwidthBps: 400000, SpikeEveryUS: 300000, SpikeLenUS: 50000, SpikeExtraUS: 80000}
	a, sa := traffic(7, c)
	b, sb := traffic(7, c)
	if !reflect.DeepEqual(a, b) || sa != sb {
		t.Fatal("same seed gave a different run")
	}
	c2, _ := traffic(8, c)
	if reflect.DeepEqual(a, c2) {
		t.Fatal("different seeds gave the same run")
	}
}

func TestLatencyAndFIFO(t *testing.T) {
	n := New(1, Conditions{LatencyUS: 40000, JitterUS: 30000})
	for i := 0; i < 200; i++ {
		n.Advance(int64(i) * 1000)
		n.Send(0, 1, []byte{byte(i)})
	}
	got := drain(n, 1_000_000)
	if len(got) != 200 {
		t.Fatalf("delivered %d", len(got))
	}
	for i, d := range got {
		if int(d.Data[0]) != i {
			t.Fatal("jitter alone must not reorder")
		}
		sent := int64(i) * 1000
		if d.At-sent < 40000 {
			t.Fatalf("datagram %d arrived early", i)
		}
	}
}

func TestLossDupReorderRates(t *testing.T) {
	n := New(3, Conditions{LatencyUS: 10000, JitterUS: 20000, Loss: 100, Dup: 100, Reorder: 200})
	const total = 20000
	for i := 0; i < total; i++ {
		n.Advance(int64(i) * 500)
		n.Send(0, 1, []byte{byte(i), byte(i >> 8)})
	}
	got := drain(n, total*500+1_000_000)
	lossRate := float64(n.Stats.Lost) / total
	dupRate := float64(n.Stats.Duplicated) / float64(total-n.Stats.Lost)
	if lossRate < 0.08 || lossRate > 0.12 || dupRate < 0.08 || dupRate > 0.12 {
		t.Fatalf("loss %.3f dup %.3f", lossRate, dupRate)
	}
	inversions := 0
	for i := 1; i < len(got); i++ {
		a := int(got[i-1].Data[0]) | int(got[i-1].Data[1])<<8
		b := int(got[i].Data[0]) | int(got[i].Data[1])<<8
		if b < a {
			inversions++
		}
	}
	if inversions == 0 {
		t.Fatal("reordering produced no inversions")
	}
}

func TestBandwidthAndQueue(t *testing.T) {
	// 100 bytes + 28 header at 102400 bit/s is 10 ms per datagram.
	n := New(1, Conditions{BandwidthBps: 102400, QueueUS: 50000})
	for i := 0; i < 20; i++ {
		n.Send(0, 1, make([]byte, 100))
	}
	got := drain(n, 1_000_000)
	if len(got) != 6 || n.Stats.Queued != 14 {
		t.Fatalf("delivered %d, queue drops %d", len(got), n.Stats.Queued)
	}
	for i, d := range got {
		if d.At != int64(i+1)*10000 {
			t.Fatalf("datagram %d at %d", i, d.At)
		}
	}
}

func TestSpikes(t *testing.T) {
	// Reorder 1000 lifts the FIFO clamp so each delay is visible on its own.
	n := New(5, Conditions{LatencyUS: 10000, Reorder: 1000, SpikeEveryUS: 100000, SpikeLenUS: 20000, SpikeExtraUS: 150000})
	for i := 0; i < 1000; i++ {
		n.Advance(int64(i) * 1000)
		n.Send(0, 1, []byte{byte(i), byte(i >> 8)})
	}
	slow := 0
	for _, d := range drain(n, 2_000_000) {
		sent := int64(int(d.Data[0])|int(d.Data[1])<<8) * 1000
		switch d.At - sent {
		case 10000:
		case 160000:
			slow++
		default:
			t.Fatalf("delay %d", d.At-sent)
		}
	}
	if slow != 200 {
		t.Fatalf("%d of 1000 datagrams hit a spike, want 200", slow)
	}
}
