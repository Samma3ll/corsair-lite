package config

import "testing"

func TestDashboardMinutes(t *testing.T) {
	for minutes, want := range map[int]int{-1: 5, 0: 5, 1: 1, 2: 5, 5: 5, 15: 15, 60: 60, 61: 5} {
		cfg := Default()
		cfg.Dashboard.Minutes = minutes
		cfg.Normalize()
		if got := cfg.Dashboard.Minutes; got != want {
			t.Errorf("normalized %d minutes to %d, want %d", minutes, got, want)
		}
	}
}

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
	if cfg.FanTempSource != FanSourceCoolantGPU {
		t.Fatalf("expected FanTempSource default %q, got %q", FanSourceCoolantGPU, cfg.FanTempSource)
	}

	cfg.FanTempSource = "invalid"
	cfg.Normalize()
	if cfg.FanTempSource != FanSourceCoolantGPU {
		t.Fatalf("expected invalid FanTempSource to normalize to %q, got %q", FanSourceCoolantGPU, cfg.FanTempSource)
	}

	cfg.FanTempSource = FanSourceCoolant
	cfg.Normalize()
	if cfg.FanTempSource != FanSourceCoolant {
		t.Fatalf("expected valid FanTempSource %q to be preserved, got %q", FanSourceCoolant, cfg.FanTempSource)
	}
}

func TestGPUFanCurvesMonotonic(t *testing.T) {
	for _, preset := range []string{PresetQuiet, PresetBalanced, PresetPerformance} {
		pts := GPUFanCurve(preset)
		if len(pts) < 3 {
			t.Fatalf("GPUFanCurve(%q) has too few points: %d", preset, len(pts))
		}
		for i := 1; i < len(pts); i++ {
			if pts[i].TempC <= pts[i-1].TempC {
				t.Errorf("GPUFanCurve(%q) temps not strictly increasing at %d", preset, i)
			}
			if pts[i].Duty < pts[i-1].Duty {
				t.Errorf("GPUFanCurve(%q) duties decrease at %d", preset, i)
			}
		}
		if pts[len(pts)-1].Duty != 100 {
			t.Errorf("GPUFanCurve(%q) should reach 100%% duty, got %d", preset, pts[len(pts)-1].Duty)
		}
	}
}
