//go:build windows

package msi

import "testing"

func TestBuildSolidPacket(t *testing.T) {
	var base [FeaturePacket185Len]byte
	base[0] = ReportIDSettings
	base[offJRainbow1+10] = 100 // cycle_or_led_num should be preserved
	base[offJRainbow2+10] = 100
	base[offSaveData] = 1

	pkt := BuildSolidPacket(base, RGB{R: 12, G: 180, B: 255}, false)

	if pkt[0] != ReportIDSettings {
		t.Fatalf("report_id = 0x%02X, want 0x%02X", pkt[0], ReportIDSettings)
	}
	if pkt[offSaveData] != 0 {
		t.Fatalf("save_data = %d, want 0 (never write flash)", pkt[offSaveData])
	}
	if pkt[offJRainbow1+10] != 100 || pkt[offJRainbow2+10] != 100 {
		t.Fatalf("expected rainbow cycle_or_led_num preserved, got %d and %d", pkt[offJRainbow1+10], pkt[offJRainbow2+10])
	}

	// Verify JRGB1 zone
	if pkt[offJRGB1+0] != ModeStatic || pkt[offJRGB1+1] != 12 || pkt[offJRGB1+2] != 180 || pkt[offJRGB1+3] != 255 {
		t.Fatalf("unexpected JRGB1 header/color: %x", pkt[offJRGB1:offJRGB1+10])
	}
	if pkt[offJRGB1+4] != FlagsBrightness100 || pkt[offJRGB1+8] != ColorFlagUseCustomColor {
		t.Fatalf("unexpected JRGB1 flags: speedBright=0x%02X colorFlags=0x%02X", pkt[offJRGB1+4], pkt[offJRGB1+8])
	}

	// Verify onboard master sync flag
	if pkt[offOnboardMaster+8] != (ColorFlagUseCustomColor | ColorFlagSyncOnboard) {
		t.Fatalf("unexpected onboard master colorFlags: 0x%02X", pkt[offOnboardMaster+8])
	}
}

func TestBuildGradientPacket(t *testing.T) {
	var base [FeaturePacket185Len]byte
	colors := []RGB{
		{R: 255, G: 0, B: 0},
		{R: 0, G: 255, B: 0},
		{R: 0, G: 0, B: 255},
		{R: 255, G: 255, B: 0},
		{R: 0, G: 255, B: 255},
		{R: 255, G: 0, B: 255},
	}

	pkt := BuildGradientPacket(base, colors)

	if pkt[offSaveData] != 0 {
		t.Fatalf("save_data = %d, want 0", pkt[offSaveData])
	}
	if pkt[offOnboardMaster+8] != ColorFlagUseCustomColor {
		t.Fatalf("expected onboard master sync disabled for gradient, got 0x%02X", pkt[offOnboardMaster+8])
	}
	for i, want := range colors {
		off := offOnboard1 + i*10
		got := RGB{R: pkt[off+1], G: pkt[off+2], B: pkt[off+3]}
		if got != want {
			t.Errorf("onboard LED %d = %+v, want %+v", i, got, want)
		}
	}
}
