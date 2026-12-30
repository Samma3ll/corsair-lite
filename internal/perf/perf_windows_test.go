//go:build windows

package perf

import (
	"encoding/binary"
	"testing"
)

func TestCPUUtilization(t *testing.T) {
	a := times{100, 200, 100}
	b := times{130, 240, 120}
	if v, ok := utilization(a, b); !ok || v != 50 {
		t.Fatalf("usage %v, valid %v", v, ok)
	}
	for _, pair := range [][2]times{{{}, b}, {a, a}, {b, a}, {a, {300, 201, 101}}} {
		if _, ok := utilization(pair[0], pair[1]); ok {
			t.Errorf("invalid interval %+v", pair)
		}
	}
}

func TestCompositeTemperature(t *testing.T) {
	buf := make([]byte, 56)
	binary.LittleEndian.PutUint16(buf[12:], 2)
	binary.LittleEndian.PutUint16(buf[24:], 1)
	binary.LittleEndian.PutUint16(buf[26:], 54)
	binary.LittleEndian.PutUint16(buf[42:], 38)
	if v, ok := composite(buf); !ok || v != 38 {
		t.Fatal("did not select composite temperature")
	}
	for i := 0; i < len(buf); i++ {
		if _, ok := composite(buf[:i]); ok {
			t.Fatal("accepted truncated descriptor")
		}
	}
	binary.LittleEndian.PutUint16(buf[42:], 0x8000)
	if _, ok := composite(buf); ok {
		t.Fatal("accepted missing temperature")
	}
}
