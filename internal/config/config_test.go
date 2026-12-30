package config

import "testing"

func TestEvaluateCurve(t *testing.T) {
	pts := []CurvePoint{
		{TempC: 25, Duty: 30},
		{TempC: 35, Duty: 60},
		{TempC: 45, Duty: 100},
	}

	cases := []struct {
		temp float64
		want uint8
	}{
		{20, 30},
		{25, 30},
		{30, 45},
		{35, 60},
		{40, 80},
		{45, 100},
		{55, 100},
	}

	for _, tc := range cases {
		got := EvaluateCurve(pts, tc.temp)
		if got != tc.want {
			t.Errorf("EvaluateCurve(%.1f) = %d, want %d", tc.temp, got, tc.want)
		}
	}
}

func TestNormalizeClampsPumpSafetyFloor(t *testing.T) {
	cfg := Default()
	cfg.PumpDuty = 10
	cfg.CoolingPreset = "invalid"
	cfg.RGB.Mode = "unknown"
	cfg.RGB.Brightness = 200
	cfg.RGB.Speed = 0

	cfg.Normalize()

	if cfg.PumpDuty != 50 {
		t.Fatalf("expected pump duty floor 50, got %d", cfg.PumpDuty)
	}
	if cfg.CoolingPreset != PresetBalanced {
		t.Fatalf("expected balanced preset fallback, got %q", cfg.CoolingPreset)
	}
	if cfg.RGB.Mode != RGBModeStatic {
		t.Fatalf("expected static RGB fallback, got %q", cfg.RGB.Mode)
	}
	if cfg.RGB.Brightness != 100 {
		t.Fatalf("expected clamped brightness 100, got %d", cfg.RGB.Brightness)
	}
	if cfg.RGB.Speed != 5 {
		t.Fatalf("expected clamped speed 5, got %d", cfg.RGB.Speed)
	}
	if !cfg.RGB.SyncMSI || !cfg.RGB.SyncRAM {
		t.Fatalf("expected SyncMSI and SyncRAM defaults to be true, got msi=%v ram=%v", cfg.RGB.SyncMSI, cfg.RGB.SyncRAM)
	}
}
