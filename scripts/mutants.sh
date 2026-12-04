#!/bin/sh
# Planted bugs: each mutation breaks one rule in a scratch copy of the
# source, and the named packages' tests must then fail. Prints a table and
# exits non-zero if a mutant survives or no longer applies. Runs from any
# directory.
set -eu
cd "$(dirname "$0")/.."
root=$(pwd)
work="${TMPDIR:-/tmp}/tetherline-mutants.$$"
trap 'rm -rf "$work"' EXIT
status=0
mutate() { # file, sed expression, packages, description
	rm -rf "$work"
	mkdir -p "$work"
	cp -R "$root/go.mod" "$root/fx" "$root/game" "$root/arena" "$root/wire" "$root/netsim" "$root/rollback" "$root/match" "$work/"
	sed "$2" "$root/$1" > "$work/$1"
	if cmp -s "$root/$1" "$work/$1"; then
		echo "NOT APPLIED  $4"
		status=1
		return
	fi
	if (cd "$work" && go test -short -count=1 $3 > /dev/null 2>&1); then
		echo "SURVIVED     $4"
		status=1
	else
		echo "caught       $4"
	fi
}
mutate rollback/session.go 's/	from := s.firstWrong$/	from := s.firstWrong + 1/' ./match "rollback restores the frame after the first wrong one"
mutate rollback/session.go 's/if f < s.frame \&\& s.used\[p\]\[i\] != v {/if f < s.frame \&\& s.used[p][i]\&15 != v\&15 {/' ./match "a late input that matches the prediction only in its direction bits is not corrected"
mutate rollback/net.go 's/gap := (local - remote) \/ 2/gap := (remote - local) \/ 2/' ./match "time sync: sign error, the slower peer waits"
mutate rollback/net.go 's/s.run(s.cfg.Local, p.ackFrame+1,/s.run(s.cfg.Local, p.ackFrame+2,/' ./match "redundancy window starts one frame after the first unacknowledged input"
mutate rollback/session.go 's/	last := min(s.Confirmed(), s.frame)/	last := min(s.Confirmed()+1, s.frame)/' ./match "a state is confirmed one frame before its inputs are"
mutate rollback/session.go 's/			v = in\[len(in)-1\]/			v = 0/' ./rollback "prediction is neutral instead of repeat-last"
mutate arena/arena.go 's/		h.U8(s.Life)//' ./arena "checksum skips projectile lifetimes"
mutate arena/arena.go 's/		h.I32(int32(p.VY))//' ./arena "checksum skips vertical velocity"
mutate wire/wire.go 's/	if len(r.b) != 0 {/	if false {/' ./wire "decoder accepts trailing bytes"
mutate rollback/session.go 's/		r := \&DesyncReport{Peer: p.id, Frame: f,/		r := \&DesyncReport{Peer: p.id, Frame: f - 1,/' ./match "desync report blames the wrong frame"
mutate rollback/session.go 's/		keep = min(keep, p.compared-1, p.sumAck\/k\*k)/		keep = min(keep, p.sumAck\/k*k)/' ./match "history is dropped before peers' checksums are compared"
exit $status
