package match

import (
	"testing"

	"github.com/VideoGameOutlaw/tetherline/netsim"
)

func lan() netsim.Conditions { return netsim.Conditions{LatencyUS: 5000, JitterUS: 2000} }

func run(t *testing.T, cfg Config) *Match {
	t.Helper()
	m, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Run(); err != nil {
		t.Fatal(err)
	}
	if err := m.Verify(); err != nil {
		t.Fatal(err)
	}
	for _, e := range m.Ends {
		if d := e.S.Desync(); d != nil {
			t.Fatalf("false desync: %v", d)
		}
	}
	return m
}

func TestTwoPlayersClean(t *testing.T) {
	m := run(t, Config{Players: 2, Seed: 1, Net: lan(), InputDelay: 1, MaxPrediction: 8, Frames: 600})
	st := m.Ends[0].S.Stats()
	t.Logf("%+v latency %+v", st, m.Latency())
}

func TestBadNetwork(t *testing.T) {
	m := run(t, Config{Players: 2, Seed: 2, InputDelay: 1, MaxPrediction: 8, Frames: 900,
		Net: netsim.Conditions{LatencyUS: 60000, JitterUS: 30000, Loss: 100, Dup: 50, Reorder: 100}})
	st := m.Ends[0].S.Stats()
	if st.Rollbacks == 0 {
		t.Fatal("no rollbacks at 120 ms RTT")
	}
	t.Logf("%+v latency %+v", st, m.Latency())
}
