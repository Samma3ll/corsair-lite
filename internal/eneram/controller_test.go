//go:build windows

package eneram

import "testing"

func TestClassifyDRAMVersion(t *testing.T) {
	cases := []struct {
		ver     string
		wantReg uint16
		wantOK  bool
	}{
		{"DIMM_LED-0102", regColorsDirect, true},
		{"DIMM_LED-0103", regColorsDirect, true},
		{"AUDA0-E6K5-0101", regColorsDirect2, true},
		{"AUMA0-E6K5-0106", 0, false}, // Motherboard, not DRAM
		{"", 0, false},
	}

	for _, tc := range cases {
		reg, ok := ClassifyDRAMVersion(tc.ver)
		if ok != tc.wantOK || reg != tc.wantReg {
			t.Errorf("ClassifyDRAMVersion(%q) = (0x%04X, %v), want (0x%04X, %v)", tc.ver, reg, ok, tc.wantReg, tc.wantOK)
		}
	}
}

func TestEncodeENEColorsRBGOrder(t *testing.T) {
	pixels := []RGB{
		{R: 0x11, G: 0x22, B: 0x33},
		{R: 0xAA, G: 0xBB, B: 0xCC},
	}
	got := EncodeENEColors(pixels, 3)
	// ENE expects R, B, G per LED; missing trailing LEDs stay zero.
	want := []byte{
		0x11, 0x33, 0x22,
		0xAA, 0xCC, 0xBB,
		0x00, 0x00, 0x00,
	}
	if len(got) != len(want) {
		t.Fatalf("len = %d, want %d", len(got), len(want))
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("byte[%d] = 0x%02X, want 0x%02X", i, got[i], want[i])
		}
	}
}
