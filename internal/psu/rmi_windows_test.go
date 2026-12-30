//go:build windows

package psu

import "testing"

func TestLinear11(t *testing.T) {
	for raw, want := range map[uint16]float64{
		0: 0, 0x012c: 300, 0x0896: 300, 0xf84d: 38.5, 0x07ff: -1, 0xffff: -0.5,
	} {
		if got := linear11(raw); got != want {
			t.Errorf("%04x: got %v, want %v", raw, got, want)
		}
	}
}

func TestPowerReply(t *testing.T) {
	raw, err := parseReply([]byte{0, 3, 0xee, 0x2c, 1}, 3, 0xee)
	if err != nil || linear11(raw) != 300 {
		t.Fatalf("bad power reading: %d %v", raw, err)
	}
	for _, reply := range [][]byte{nil, {0, 3, 0xee, 0}, {1, 3, 0xee, 0, 0}, {0, 2, 0xee, 0, 0}, {0, 3, 0x90, 0, 0}} {
		if _, err := parseReply(reply, 3, 0xee); err == nil {
			t.Errorf("accepted unrelated or truncated report %x", reply)
		}
	}
}
