package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

const (
	PresetQuiet       = "quiet"
	PresetBalanced    = "balanced"
	PresetPerformance = "performance"
	PresetManual      = "manual"

	FanSourceCoolant    = "coolant"
	FanSourceCoolantGPU = "coolant_gpu"

	RGBModeStatic    = "static"
	RGBModeBreathing = "breathing"
	RGBModeRainbow   = "rainbow"
	RGBModeTemp      = "temp"
	RGBModeOff       = "off"
)

// CurvePoint maps a temperature (°C) to a PWM duty percentage (0..100).
type CurvePoint struct {
	TempC float64 `json:"temp_c"`
	Duty  uint8   `json:"duty"`
}

// ColorRGB holds an 8-bit RGB color.
type ColorRGB struct {
	R uint8 `json:"r"`
	G uint8 `json:"g"`
	B uint8 `json:"b"`
}

// RGBConfig stores lighting settings.
type RGBConfig struct {
	Mode       string   `json:"mode"`
	Brightness uint8    `json:"brightness"`
	Speed      uint8    `json:"speed"`
	Color      ColorRGB `json:"color"`
	SyncMSI    bool     `json:"sync_msi"`
	SyncRAM    bool     `json:"sync_ram"`
}

// Config is the full persisted application configuration.
type Config struct {
	Dashboard      DashboardConfig `json:"dashboard"`
	CoolingPreset  string          `json:"cooling_preset"`
	FanTempSource  string          `json:"fan_temp_source"`
	PumpDuty       uint8           `json:"pump_duty"`
	SyncFans       bool            `json:"sync_fans"`
	FanDuties      [6]uint8        `json:"fan_duties"`
	RGB            RGBConfig       `json:"rgb"`
	StartMinimized bool            `json:"start_minimized"`
}

// Dashboard preferences use stable sensor keys so unplugging a device
// doesn't rearrange the remaining cards. Replace slices rather than editing
// their contents in place, since snapshots may still reference them.
type DashboardConfig struct {
	Minutes int      `json:"minutes"`
	Hidden  []string `json:"hidden,omitempty"`
	Order   []string `json:"order,omitempty"`
}

// Default returns safe, balanced out-of-the-box settings.
func Default() Config {
	return Config{
		Dashboard:     DashboardConfig{Minutes: 5},
		CoolingPreset: PresetBalanced,
		FanTempSource: FanSourceCoolantGPU,
		PumpDuty:      75,
		SyncFans:      true,
		FanDuties:     [6]uint8{45, 45, 45, 45, 45, 45},
		RGB: RGBConfig{
			Mode:       RGBModeStatic,
			Brightness: 70,
			Speed:      45,
			Color:      ColorRGB{R: 0, G: 195, B: 255},
			SyncMSI:    true,
			SyncRAM:    true,
		},
		StartMinimized: false,
	}
}

// PumpCurve returns the coolant-temperature curve for the AIO pump under a preset.
func PumpCurve(preset string) []CurvePoint {
	switch preset {
	case PresetQuiet:
		return []CurvePoint{
			{TempC: 25, Duty: 60},
			{TempC: 34, Duty: 65},
			{TempC: 39, Duty: 78},
			{TempC: 44, Duty: 90},
			{TempC: 48, Duty: 100},
		}
	case PresetPerformance:
		return []CurvePoint{
			{TempC: 25, Duty: 85},
			{TempC: 33, Duty: 90},
			{TempC: 38, Duty: 95},
			{TempC: 42, Duty: 100},
		}
	default: // Balanced
		return []CurvePoint{
			{TempC: 25, Duty: 70},
			{TempC: 33, Duty: 75},
			{TempC: 38, Duty: 85},
			{TempC: 43, Duty: 95},
			{TempC: 46, Duty: 100},
		}
	}
}

// FanCurve returns the coolant-temperature curve for radiator/case fans under a preset.
func FanCurve(preset string) []CurvePoint {
	switch preset {
	case PresetQuiet:
		return []CurvePoint{
			{TempC: 25, Duty: 25},
			{TempC: 32, Duty: 35},
			{TempC: 38, Duty: 55},
			{TempC: 43, Duty: 80},
			{TempC: 47, Duty: 100},
		}
	case PresetPerformance:
		return []CurvePoint{
			{TempC: 25, Duty: 55},
			{TempC: 32, Duty: 70},
			{TempC: 38, Duty: 85},
			{TempC: 42, Duty: 100},
		}
	default: // Balanced
		return []CurvePoint{
			{TempC: 25, Duty: 35},
			{TempC: 33, Duty: 48},
			{TempC: 38, Duty: 68},
			{TempC: 43, Duty: 88},
			{TempC: 46, Duty: 100},
		}
	}
}

// GPUFanCurve returns the GPU-core-temperature curve for radiator/case fans under a preset.
// Idle temperatures (<= 45°C) stay at the preset floor so 0-RPM GPUs remain quiet at idle,
// while gaming loads (55°C–80°C) smoothly ramp case airflow.
func GPUFanCurve(preset string) []CurvePoint {
	switch preset {
	case PresetQuiet:
		return []CurvePoint{
			{TempC: 45, Duty: 25},
			{TempC: 58, Duty: 35},
			{TempC: 68, Duty: 55},
			{TempC: 76, Duty: 80},
			{TempC: 83, Duty: 100},
		}
	case PresetPerformance:
		return []CurvePoint{
			{TempC: 40, Duty: 55},
			{TempC: 52, Duty: 70},
			{TempC: 64, Duty: 85},
			{TempC: 74, Duty: 100},
		}
	default: // Balanced
		return []CurvePoint{
			{TempC: 45, Duty: 35},
			{TempC: 55, Duty: 45},
			{TempC: 65, Duty: 65},
			{TempC: 74, Duty: 85},
			{TempC: 80, Duty: 100},
		}
	}
}

// EvaluateCurve linearly interpolates PWM duty for tempC along sorted CurvePoints.
func EvaluateCurve(points []CurvePoint, tempC float64) uint8 {
	if len(points) == 0 {
		return 50
	}
	if tempC <= points[0].TempC {
		return points[0].Duty
	}
	last := points[len(points)-1]
	if tempC >= last.TempC {
		return last.Duty
	}
	for i := 0; i < len(points)-1; i++ {
		p0, p1 := points[i], points[i+1]
		if tempC >= p0.TempC && tempC <= p1.TempC {
			span := p1.TempC - p0.TempC
			if span <= 0 {
				return p1.Duty
			}
			t := (tempC - p0.TempC) / span
			duty := float64(p0.Duty) + t*(float64(p1.Duty)-float64(p0.Duty))
			if duty < 0 {
				return 0
			}
			if duty > 100 {
				return 100
			}
			return uint8(duty + 0.5)
		}
	}
	return last.Duty
}

// Path returns %APPDATA%\corsair-lite\config.json.
func Path() string {
	dir, err := os.UserConfigDir()
	if err != nil || dir == "" {
		return "corsair-lite-config.json"
	}
	return filepath.Join(dir, "corsair-lite", "config.json")
}

// Load reads config from disk, falling back to Default() on first run.
func Load() Config {
	cfg := Default()
	data, err := os.ReadFile(Path())
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return Default()
	}
	cfg.Normalize()
	return cfg
}

// Normalize clamps fields to valid safe ranges.
func (c *Config) Normalize() {
	switch c.Dashboard.Minutes {
	case 1, 5, 15, 60:
	default:
		c.Dashboard.Minutes = 5
	}
	switch c.CoolingPreset {
	case PresetQuiet, PresetBalanced, PresetPerformance, PresetManual:
	default:
		c.CoolingPreset = PresetBalanced
	}
	switch c.FanTempSource {
	case FanSourceCoolant, FanSourceCoolantGPU:
	default:
		c.FanTempSource = FanSourceCoolantGPU
	}
	if c.PumpDuty < 50 {
		c.PumpDuty = 50
	}
	if c.PumpDuty > 100 {
		c.PumpDuty = 100
	}
	for i := range c.FanDuties {
		if c.FanDuties[i] > 100 {
			c.FanDuties[i] = 100
		}
	}
	switch c.RGB.Mode {
	case RGBModeStatic, RGBModeBreathing, RGBModeRainbow, RGBModeTemp, RGBModeOff:
	default:
		c.RGB.Mode = RGBModeStatic
	}
	if c.RGB.Brightness > 100 {
		c.RGB.Brightness = 100
	}
	if c.RGB.Speed < 5 {
		c.RGB.Speed = 5
	}
	if c.RGB.Speed > 100 {
		c.RGB.Speed = 100
	}
}

// Save writes config atomically to disk.
func Save(cfg Config) error {
	cfg.Normalize()
	p := Path()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, data, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}
