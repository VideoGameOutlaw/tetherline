# Tetherline

Tetherline is a rollback netcode library and laboratory in standard-library Go: a GGPO-style session, a deterministic fixed-point arena brawler to run under it, a seeded network simulator, and a browser page where you can watch peers predict, roll back and desync.

[Open the live demo](https://videogameoutlaw.github.io/tetherline/)

![The page: settings, packets in flight between the peers, and each machine's view with its rollback depth and input timeline](docs/hero.png)

> Built by Claude Opus 5.5, published as an experiment.

It has no dependencies outside the Go standard library. Networking happens either inside the simulator or over UDP on the loopback interface; the UDP adapter refuses any other address.

## What is in it

| Package | Contents |
| --- | --- |
| `fx` | Q16.16 fixed-point arithmetic, exact integer square root |
| `game` | The `Game` contract (step, save, load, checksum) and an FNV-1a hasher |
| `arena` | Two to four players: momentum, wall bounces, body collisions, projectiles, knockback, hitstun, respawns |
| `wire` | Packet format with a strict, canonical decoder (fuzzed) |
| `netsim` | Latency, jitter, loss, duplication, reordering, bandwidth caps with queue drops, periodic latency spikes, all on a virtual clock |
| `rollback` | The session: input delay, prediction, rollback, snapshot ring, time sync, input redundancy, checksum exchange, desync reports, spectators, lockstep mode |
| `match` | Runs whole matches over `netsim` with bots and checks every endpoint against a single-machine replay |
| `udp` | Loopback UDP transport and a wall-clock runner |
| `lab` | The measurements below, CSV output and hand-drawn SVG charts |

## How it works

**The game is a pure function of its inputs.** All positions, velocities and distances are Q16.16 integers; products are formed in 64 bits and shifted back, and lengths come from a bitwise integer square root. There are no floats in the simulation, so the arm64 habit of fusing multiply and add cannot change a result. Players and projectiles are processed in index order, and removed projectiles are compacted in order. `Save` writes a fixed little-endian layout and `Checksum` walks the same fields through FNV-1a; a test flips every byte of a saved state with projectiles in flight and checks that the checksum changes each time.

**Each session predicts and corrects.** A session keeps every player's recent confirmed inputs, and for every simulated frame it records which input it actually used. A missing remote input is predicted by repeating that player's last confirmed input. Before each step the state is saved into a ring of `MaxPrediction + 2` snapshots. When an input arrives for a frame already simulated and differs from what was used, in any bit, the session marks the earliest such frame. On the next tick it loads that frame's snapshot and simulates forward to the present with the corrected inputs and fresh predictions. A session never runs more than `MaxPrediction` frames past the last frame for which it holds every input; with `MaxPrediction` zero it never predicts at all, which is delay-based lockstep.

**Inputs are sent until acknowledged.** Every packet carries all of the sender's inputs from the first frame the receiver has not acknowledged, up to 64 frames, so a lost packet costs nothing as long as a later one arrives. Each packet also carries a sequence number, the sender's clock, an echo of the newest clock value it received and how long it held it, which gives the round-trip time, and the sender's frame and frame advantage.

**Time sync slows the faster peer.** A session estimates the peer's current frame from its last report aged by the time since arrival plus half the round trip. It averages its own advantage and the peer's reported advantage over 16 ticks; if it is ahead by `(local - remote) / 2` of a whole frame or more, it sits out that many ticks, at most eight, then measures afresh.

**Desyncs are found to the frame.** A state is final once all inputs before it are confirmed. Final checksums are sent in blocks of `ChecksumBlock` frames (16 by default) that hold one 32-bit value per frame, resent until acknowledged. A receiver compares every frame it has on both sides; the first mismatch produces a report with the frame, both values and the inputs of the step that produced it. Tests inject a divergence into one peer's step at frame `F`, using a counter outside the saved state as real bugs do, and require every other endpoint to blame frame `F+1`.

**Spectators get only confirmed inputs.** Player 1 forwards every player's confirmed inputs to its spectators, who simulate without prediction and catch up up to four frames per tick. The host keeps every input a spectator has not acknowledged, so a spectator that joins late replays the match from frame 0.

**The simulator is one event heap.** Datagrams are serialised at the link rate, dropped when the queue exceeds its limit, then delayed by latency, uniform jitter and spikes. Without the reorder knob a link stays first-in first-out even with jitter. Every random draw comes from one splitmix64 stream in the order of `Send` calls, so a run is a function of its seed.

More detail, including the frame and checksum conventions, is in [docs/DESIGN.md](docs/DESIGN.md).

## Correctness checks

- `TestConfirmedStateEqualsReplay` runs 2,000 random matches: 2 to 4 players, up to 2 spectators, rollback or lockstep, input delay 0 to 3, prediction window 2 to 11, start offsets up to 400 ms, clock drift of plus or minus 2.4%, latency up to 120 ms one way with jitter, up to 25% loss, 15% duplication, 30% reordering, sometimes a bandwidth cap or spikes, time sync on or off. For every endpoint and every frame, the confirmed checksum must equal a single-machine replay of the inputs the players produced. Every match must also finish.
- `TestDesyncPinpointed` injects a fault in 200 random matches; every endpoint that talks to the faulty one must report exactly the next frame. `TestDesyncDetectedWithinBlock` checks that on a quiet network (5 ms one way, up to 2 ms jitter, no loss, one frame of input delay) both endpoints report it at most `ChecksumBlock + 3` frames after the divergent state, for blocks of 1, 4, 16 and 32 frames and every position of the fault within a block.
- `TestLongMatchDropsHistory` plays 6,000 frames with spectators on a lossy network and checks that sessions keep only recent history yet behave exactly like sessions that keep everything; `TestSilentPeerStallsInBoundedMemory` ticks a session 100,000 times after its peer goes quiet. `TestTimeSyncAsymmetricLatency` uses 20 ms one way and 180 ms the other with either clock 1.2% fast: only the faster peer skips ticks, about as many as its drift needs, and neither stalls on more than 1% of ticks.
- `TestChecksumLogGolden` compares 40 seeds of replays and networked matches with a log recorded on amd64. CI runs it on ubuntu (amd64) and macos-15 (arm64), and a separate job compares the two machines' logs byte for byte.
- `FuzzDecode` requires every accepted packet to re-encode to the same bytes, and `FuzzRoundTrip` that every packet the encoder accepts decodes to itself.
- `scripts/mutants.sh` plants eleven bugs and requires the tests to fail on each. On this machine all eleven are caught:

| Planted bug | Tests run |
| --- | --- |
| rollback restores the frame after the first wrong one | `./match` |
| a late input matching the prediction in its direction bits only is not corrected | `./match` |
| time sync sign error: the slower peer waits | `./match` |
| redundancy window starts one frame too late | `./match` |
| a state is confirmed one frame before its inputs are | `./match` |
| prediction is neutral instead of repeat-last | `./rollback` |
| checksum skips projectile lifetimes | `./arena` |
| checksum skips vertical velocity | `./arena` |
| decoder accepts trailing bytes | `./wire` |
| desync report blames the wrong frame | `./match` |
| history is dropped before peers' checksums are compared | `./match` |

## Measured

Two players, bots that change their controls every 50 to 400 ms (about 4.3 changes a second), one minute of play per run, three seeds each. Rollback uses one frame of input delay and an 8-frame window; delay-based uses the one-way trip plus jitter in frames, rounded up, plus one. "Own" latency is the time from a control change to the first displayed frame that includes it on the player's machine; "peer" is the same on the other machine. Full table: [docs/results.csv](docs/results.csv); rerun with `go run ./cmd/tetherline lab`.

| RTT | jitter | rollback depth (mean / max) | frames resimulated | rollback: own / peer latency | delay-based: input delay, own latency |
| --- | --- | --- | --- | --- | --- |
| 0 ms | 0 | 0 / 0 | 0% | 24.8 / 24.8 ms | 1 frame, 24.9 ms |
| 40 ms | 0 | 1.0 / 1 | 7.1% | 24.8 / 41.5 ms | 3 frames, 58.3 ms |
| 100 ms | 0 | 2.0 / 2 | 14.2% | 24.8 / 58.2 ms | 4 frames, 75.0 ms |
| 100 ms | 20 ms | 3.2 / 4 | 22.5% | 24.8 / 77.6 ms | 6 frames, 108.4 ms |
| 200 ms | 20 ms | 6.2 / 7 | 43.8% | 24.8 / 127.6 ms | 9 frames, 158.6 ms |
| 250 ms | 20 ms, 5% loss | 7.2 / 8 | 53.0% | 26.6 / 152.5 ms | 10 frames, 176.3 ms |

The rollback player always sees their own input after the input delay plus half a tick of sampling, about 25 ms, until the round trip outgrows the 8-frame window at 250 ms with jitter and loss, where the session starts to wait (3.9% of ticks). The other player sees it roughly when a delay-based game would show it to both. Without jitter the numbers move in steps because both peers tick on the same 16.7 ms grid.

![Rollback depth against round-trip time](docs/rollback-depth.svg)
![Share of frames resimulated](docs/resimulated.svg)
![Input latency, rollback against delay-based](docs/latency.svg)

CPU on this machine (an Intel Mac Pro under other load; wall clock, so these vary): one 4-player arena step 1.37 µs, save 47 ns, load 40 ns, checksum 128 ns. A whole session tick including rollbacks and the simulated network costs 1.5 µs at 0 ms RTT, 1.9 µs at 100 ms and 2.4 µs at 200 ms, so resimulating seven frames is well under a millisecond for this game. See [docs/cpu.txt](docs/cpu.txt).

## Run it

Go 1.25 or newer.

```
go test ./...                                   # about 20 s here; -short runs 300 seeds
go run ./cmd/tetherline match -rtt 120ms -jitter 15ms -loss 3 -players 4 -spectators 1
go run ./cmd/tetherline match -frames 600 -desync-at 300
go run ./cmd/tetherline sums                    # the cross-architecture checksum log
go run ./cmd/tetherline lab -o docs             # CSV, charts and CPU figures
./scripts/mutants.sh                            # planted bugs
./scripts/fuzz.sh 60s
```

Two processes over loopback UDP, in two terminals:

```
go run ./cmd/tetherline peer -player 0 -listen 127.0.0.1:7300 -peers 1=127.0.0.1:7301
go run ./cmd/tetherline peer -player 1 -listen 127.0.0.1:7301 -peers 0=127.0.0.1:7300
```

Both print the same confirmed checksum for frame 600.

The page: `./scripts/build-web.sh`, then serve `web/dist` with any static server, for example `python3 -m http.server -d web/dist`. Browser tests: `cd e2e && npm install && npx playwright test`.

## Using the library

```go
s, _ := rollback.New(rollback.Config{Players: 2, Local: 0, Peers: []int{1}, InputDelay: 1, MaxPrediction: 8}, myGame)
// every 1/60 s:
for _, pkt := range received { s.Receive(nowUS, pkt) }
s.Tick(nowUS, localInput)          // may roll back, then advances or waits
for _, o := range s.Flush(nowUS) { send(o.To, o.Data) }
draw(s.Game())
if d := s.Desync(); d != nil { log.Print(d) }
```

`myGame` implements `game.Game`. The session never reads a clock and never starts a goroutine.

## Limitations

- No connection setup, disconnect handling or rejoin: the endpoints and their ids are fixed at the start, and a peer that goes silent stalls the others forever.
- No authentication or encryption. Packets are trusted once they decode. A confirmed input is never rewritten: a later packet that disagrees with it is ignored and counted in `Stats.Conflicts`, and the desync check then reports the divergence.
- Inputs, prediction records and checksums are dropped once every peer has acknowledged and compared them and they are `Config.History` frames old (256 by default). A peer that stops acknowledging holds them back: a silent player stalls the match, so nothing grows, but a silent spectator makes its host's history grow until the match ends. `History: -1` keeps everything from frame 0.
- The time sync is simple averaging with whole-frame skips; it does not smooth by stretching frame times, so a skip is visible as a repeated frame.
- Spectators are hosted only by player 1 and see the game a little behind it; they do not compare checksums with each other.
- A desync is detected and reported, not repaired.
- The latency figures come from bots on a simulated network with perfectly regular frame clocks. Real displays, input devices and operating systems add their own delays.
- The page's WebAssembly file is about 4.5 MB, mostly the Go runtime and JSON encoding.

MIT licence; see [LICENSE](LICENSE).
