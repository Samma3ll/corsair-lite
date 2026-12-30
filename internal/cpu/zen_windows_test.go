//go:build windows

package cpu

import "testing"

func TestDecodeTemp(t *testing.T) {
	for _, tt := range []struct {
		name  string
		raw   uint32
		ccd   bool
		want  float64
		valid bool
	}{
		{"Tctl", 612 << 21, false, 76.5, true},
		{"range", 1004<<21 | 1<<19, false, 76.5, true},
		{"Tj selection", 1004<<21 | 3<<16, false, 76.5, true},
		{"chiplet", 1<<11 | 872, true, 60, true},
		{"no chiplet", 872, true, 0, false},
		{"PCI error", 0xffffffff, false, 0, false},
		{"no sample", 0, false, 0, false},
		{"out of range", 1200 << 21, false, 0, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			v, valid := decodeTemp(tt.raw, tt.ccd)
			if v != tt.want || valid != tt.valid {
				t.Fatalf("got (%v, %v), want (%v, %v)", v, valid, tt.want, tt.valid)
			}
		})
	}
}
