package fx

import "testing"

func TestBasics(t *testing.T) {
	if Mul(I(3), Frac(1, 2)) != Frac(3, 2) {
		t.Fatal("3 * 0.5")
	}
	if Div(I(1), I(4)) != Frac(1, 4) {
		t.Fatal("1 / 4")
	}
	if Div(I(1), 0) != 0 {
		t.Fatal("division by zero")
	}
	if Mul(I(-3), Frac(1, 2)) != -Frac(3, 2) {
		t.Fatal("negative product")
	}
	if I(-2).Int() != -2 || (I(-2)+1).Int() != -2 || (I(-2)-1).Int() != -3 {
		t.Fatal("Int floors")
	}
}

func TestSqrtExact(t *testing.T) {
	for _, n := range []int{0, 1, 4, 9, 100, 625, 32761} {
		var r int
		for r*r < n {
			r++
		}
		if Sqrt(I(n)) != I(r) {
			t.Fatalf("sqrt(%d) = %v", n, Sqrt(I(n)))
		}
	}
	if Sqrt(I(2)) != 92681 { // floor(sqrt(2) * 65536)
		t.Fatalf("sqrt(2) = %d", Sqrt(I(2)))
	}
	if Sqrt(-5) != 0 {
		t.Fatal("negative")
	}
}

func TestIsqrtFloor(t *testing.T) {
	x := uint64(88172645463325252)
	for i := 0; i < 20000; i++ {
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		n := x >> (i % 60)
		r := isqrt(n)
		if r*r > n || (r+1)*(r+1) <= n {
			t.Fatalf("isqrt(%d) = %d", n, r)
		}
	}
}

func TestLen(t *testing.T) {
	if Len(I(3), I(-4)) != I(5) {
		t.Fatal("3-4-5")
	}
	big := F(1<<31 - 1)
	if Len(big, big) != big {
		t.Fatal("Len should saturate")
	}
	if Len(1<<20, 1<<20) != 1482910 { // floor(2^20 * sqrt(2))
		t.Fatal("Len precision")
	}
}
