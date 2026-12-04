# Tetherline design

## Conventions

- **Frames.** `Frame()` is the next frame to simulate. "The state at frame f" is the state before step f runs, after f steps. Checksum logs are indexed this way, so a step at frame F that goes wrong first shows up as a different state at frame F+1.
- **Endpoint ids.** Players are 0 to 3 (the page and the README's prose call them player 1 to 4); spectators are 4 to 7. A packet's `From` is the sender's id.
- **Time.** Every API takes the time in microseconds as an argument. Sessions and the simulator never read a clock. Only `udp.Play` uses the wall clock.
- **Input.** `game.Input` is a 16-bit set. The arena uses six bits: up, down, left, right, fire, dash.

## The session

State per session:

- `inputs[p]`: player p's confirmed inputs. They are accepted only in order; a gap is ignored and filled by redundancy later. An input for a frame already confirmed never replaces it; a different value is counted as a conflict.
- `used[p][f]`: the input frame f was last simulated with for player p; `missed[p][f]` marks frames that were ever simulated with a wrong guess.
- A ring of `MaxPrediction + 2` snapshots, indexed by frame modulo its size, each holding the saved state and its checksum. Each slot records its frame, and the session panics rather than restore a slot that has been overwritten.
- `firstWrong`: the earliest frame found to have been simulated with a wrong input.
- `sums`: final checksums, one per frame.
- `base`: the first frame still held in `inputs`, `used`, `missed`, `sums` and the peers' checksums. At the end of a tick, once at least `History` frames can go, everything before the earliest frame still needed is dropped: one before the last frame every peer has compared, the start of the oldest checksum block a peer has not acknowledged, the first input a peer has not acknowledged, one before `Confirmed()`, and `History` frames behind the current frame. The kept part moves to the front of the same arrays.

`Tick(now, input)`:

1. If `firstWrong` is set and lies in the past, load its snapshot and step forward to the current frame. Each step saves a new snapshot.
2. Finalise: every frame up to `min(Confirmed(), Frame())` whose checksum is not recorded yet is copied out of the ring. Compare with peers.
3. Record the local input for frame `Frame() + InputDelay` if that frame has none. This happens even when the tick then waits, so peers waiting on each other in lockstep always receive what they need.
4. Time sync may ask to skip this tick.
5. If simulating one more frame would leave more than `MaxPrediction` frames past the first frame missing a remote input, wait.
6. Otherwise step once with confirmed inputs where known and predictions elsewhere, then finalise again.

A spectator skips 3 to 5 and instead simulates up to four confirmed frames.

## Packets

A packet holds a fixed 33-byte header followed by input runs and checksum runs:

| Field | Bytes | Meaning |
| --- | --- | --- |
| magic, version | 3 | `TL`, 1 |
| from, flags | 2 | sender id; spectator and desync flags |
| seq | 2 | per-destination counter; timing fields are taken only from the newest |
| sentAt, echo, held | 12 | sender clock; newest clock value received from the destination; time held since |
| frame, advantage | 6 | sender's frame; its advantage over the destination in sixteenths of a frame |
| ackFrame | 4 | last frame through which the sender holds every input the destination owes it |
| sumAck | 4 | first checksum frame the sender still needs from the destination |
| input runs | 1 + n × (6 + 2k) | player, start frame, up to 128 inputs |
| checksum runs | 1 + n × (5 + 4k) | start frame, up to 128 low 32-bit checksums |

The decoder checks the magic and version, every count against its limit, the remaining length before allocating, and that nothing trails the last run. Everything accepted re-encodes to the same bytes.

Round-trip time is `now - echo - held`, smoothed with a factor of 1/8.

## Time sync

For each peer, each tick records the local advantage (our frame minus the peer's estimated current frame) and the peer's own reported advantage. After 16 samples, `gap = (mean local - mean remote) / 2` in whole frames. If the worst gap over peers is at least one frame, the session skips that many ticks (at most 8) and clears the history. The halving splits the difference: both sides see the same gap from opposite ends, so only the side that is ahead acts.

## Checksums and desync reports

Only final states are compared. A block of `ChecksumBlock` per-frame values is sent once all its frames are final, and resent from the peer's `sumAck` until acknowledged, at most 128 frames per packet. Each receiver compares frame by frame and keeps the first mismatch. With one-frame blocks this degenerates into per-frame exchange; with 16 it costs about 4 bytes per frame per peer and still names the exact frame.

The detection lag has three parts: waiting until all inputs before the frame are confirmed on both sides (prediction window plus a one-way trip), waiting for the block to fill (up to `ChecksumBlock` frames), and the trip of the report itself.

## Determinism

- Only integer arithmetic in `fx`, `arena`, `rollback`, `netsim` and `match`; floats appear only in `lab` for reporting and in the page.
- `GOARCH=arm64 go build -gcflags=-S` over those packages contains no fused multiply-add instructions.
- No map is iterated for anything that affects results; the simulator's link table is only looked up.
- The arena's respawn randomness is an xorshift state inside the saved state.

## The network simulator

For each datagram, in order: serialisation at the link rate (with a tail drop if the backlog exceeds `QueueUS`), loss, duplication, then for each copy latency plus uniform jitter plus spike delay if the send time falls in a spike window. Unless the reorder draw succeeds, a delivery is clamped to be no earlier than the link's previous one. Ties in delivery time go in scheduling order.

## The page

The WebAssembly module holds a `match.Match` with one spectator; the page calls `advance(ms)` with the real elapsed time (capped at 100 ms) and draws the JSON snapshot it gets back. Player 1 takes the keyboard or a bot. "Inject desync" arms the fault on player 2's machine twenty frames ahead.
