package main

import "testing"

// A stopped container removes its interface from the summed counters; unsigned
// subtraction would then report ~17 million TB/s and the backend drops the point.
func TestBytesPerSecondIgnoresCounterDrop(t *testing.T) {
	if got := bytesPerSecond(5_000_000, 1_000_000, 15); got != 0 {
		t.Fatalf("speed after the total went down = %v, want 0", got)
	}
}

func TestBytesPerSecond(t *testing.T) {
	if got := bytesPerSecond(1_000, 31_000, 15); got != 2_000 {
		t.Fatalf("speed = %v, want 2000", got)
	}
	if got := bytesPerSecond(1_000, 31_000, 0); got != 0 {
		t.Fatalf("speed over no elapsed time = %v, want 0", got)
	}
}
