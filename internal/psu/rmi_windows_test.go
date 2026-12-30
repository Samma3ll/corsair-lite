//go:build windows

package psu

import (
	"testing"

	"github.com/Samma3ll/corsair-lite/internal/hidwin"
)

func TestSelectInterface(t *testing.T) {
	devices := []hidwin.DeviceInfo{
		{InputReportByteLength: 8, OutputReportByteLength: 65},
		{InputReportByteLength: 65, OutputReportByteLength: 8},
		{Path: "psu", InputReportByteLength: 65, OutputReportByteLength: 65},
	}
	for i := 0; i < len(devices); i++ {
		if _, err := selectInterface(devices[:i]); err == nil {
			t.Fatalf("accepted list without compatible interface: %v", devices[:i])
		}
	}
	if got, err := selectInterface(devices); err != nil || got.Path != "psu" {
		t.Fatalf("missed compatible interface: %v, %v", got, err)
	}
}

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
