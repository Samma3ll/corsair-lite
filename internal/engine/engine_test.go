//go:build windows

package engine

import (
	"testing"

	"github.com/Samma3ll/corsair-lite/internal/config"
	"github.com/Samma3ll/corsair-lite/internal/corsair"
	"github.com/Samma3ll/corsair-lite/internal/gpu"
)

func sampleCorsairSnap(coolantC float64) corsair.Snapshot {
	return corsair.Snapshot{
		Connected:    true,
		HasCoolant:   true,
		CoolantTempC: coolantC,
		Fans: []corsair.FanChannel{
			{Index: 0, Name: "AIO Pump", IsPump: true, Connected: true},
			{Index: 1, Name: "Fan 1", IsPump: false, Connected: true},
			{Index: 2, Name: "Fan 2", IsPump: false, Connected: true},
		},
	}
}

func TestComputeTargetsGPUDrivesFansNotPump(t *testing.T) {
	cfg := config.Default() // Balanced + Coolant & GPU
	snap := sampleCorsairSnap(30.0)
	gpuSnap := gpu.Snapshot{Available: true, Name: "RTX 4070", TempC: 74.0}

	targets, driver := computeTargets(snap, gpuSnap, 74.0, cfg)

	wantPump := config.EvaluateCurve(config.PumpCurve(config.PresetBalanced), 30.0)
	wantFan := config.EvaluateCurve(config.GPUFanCurve(config.PresetBalanced), 74.0)

	if targets[0] != wantPump {
		t.Fatalf("pump duty = %d, want coolant curve duty %d", targets[0], wantPump)
	}
	if targets[1] != wantFan || targets[2] != wantFan {
		t.Fatalf("fan duties = [%d, %d], want GPU curve duty %d", targets[1], targets[2], wantFan)
	}
	if driver != "GPU" {
		t.Fatalf("fanDriver = %q, want %q", driver, "GPU")
	}
}

func TestComputeTargetsCoolantWinsWhenHigherThanGPU(t *testing.T) {
	cfg := config.Default()
	snap := sampleCorsairSnap(42.0)
	gpuSnap := gpu.Snapshot{Available: true, Name: "RTX 4070", TempC: 45.0}

	targets, driver := computeTargets(snap, gpuSnap, 45.0, cfg)

	wantFan := config.EvaluateCurve(config.FanCurve(config.PresetBalanced), 42.0)
	if targets[1] != wantFan {
		t.Fatalf("fan duty = %d, want coolant curve duty %d", targets[1], wantFan)
	}
	if driver != "Coolant" {
		t.Fatalf("fanDriver = %q, want %q", driver, "Coolant")
	}
}

func TestComputeTargetsCoolantOnlyIgnoresHotGPU(t *testing.T) {
	cfg := config.Default()
	cfg.FanTempSource = config.FanSourceCoolant
	snap := sampleCorsairSnap(30.0)
	gpuSnap := gpu.Snapshot{Available: true, Name: "RTX 4070", TempC: 80.0}

	targets, driver := computeTargets(snap, gpuSnap, 80.0, cfg)

	wantFan := config.EvaluateCurve(config.FanCurve(config.PresetBalanced), 30.0)
	if targets[1] != wantFan {
		t.Fatalf("fan duty = %d, want coolant-only duty %d", targets[1], wantFan)
	}
	if driver != "Coolant" {
		t.Fatalf("fanDriver = %q, want %q", driver, "Coolant")
	}
}

func TestComputeTargetsFallbackWhenGPUUnavailable(t *testing.T) {
	cfg := config.Default()
	snap := sampleCorsairSnap(33.0)
	gpuSnap := gpu.Snapshot{Available: false, LastError: "nvml not found"}

	targets, driver := computeTargets(snap, gpuSnap, 0, cfg)

	wantFan := config.EvaluateCurve(config.FanCurve(config.PresetBalanced), 33.0)
	if targets[1] != wantFan {
		t.Fatalf("fan duty = %d, want coolant fallback %d", targets[1], wantFan)
	}
	if driver != "Coolant" {
		t.Fatalf("fanDriver = %q, want %q", driver, "Coolant")
	}
}

func TestComputeTargetsEmergencies(t *testing.T) {
	cfg := config.Default()
	cfg.CoolingPreset = config.PresetManual
	cfg.PumpDuty = 60
	cfg.FanDuties[0] = 35

	// GPU emergency ramps fans to 100% while leaving pump at manual setting
	snap := sampleCorsairSnap(32.0)
	gpuSnap := gpu.Snapshot{Available: true, TempC: 90.0}
	targets, driver := computeTargets(snap, gpuSnap, 90.0, cfg)
	if targets[0] != 60 {
		t.Fatalf("pump duty during GPU emergency = %d, want 60", targets[0])
	}
	if targets[1] != 100 {
		t.Fatalf("fan duty during GPU emergency = %d, want 100", targets[1])
	}
	if driver != "Emergency (GPU)" {
		t.Fatalf("driver = %q, want Emergency (GPU)", driver)
	}

	// Coolant emergency ramps both pump and fans to 100%
	hotSnap := sampleCorsairSnap(49.0)
	targets, driver = computeTargets(hotSnap, gpu.Snapshot{Available: true, TempC: 50.0}, 50.0, cfg)
	if targets[0] != 100 || targets[1] != 100 {
		t.Fatalf("expected 100%% on coolant emergency, got pump=%d fan=%d", targets[0], targets[1])
	}
	if driver != "Emergency (Coolant)" {
		t.Fatalf("driver = %q, want Emergency (Coolant)", driver)
	}
}

func TestSmoothGPUTemp(t *testing.T) {
	// First reading initializes directly
	if got := smoothGPUTemp(0, 62.0, false); got != 62.0 {
		t.Fatalf("first sample = %.2f, want 62.0", got)
	}
	// Rising uses alpha=0.50
	if got := smoothGPUTemp(50.0, 70.0, true); got != 60.0 {
		t.Fatalf("rising sample = %.2f, want 60.0", got)
	}
	// Falling uses alpha=0.25
	if got := smoothGPUTemp(70.0, 50.0, true); got != 65.0 {
		t.Fatalf("falling sample = %.2f, want 65.0", got)
	}
}
