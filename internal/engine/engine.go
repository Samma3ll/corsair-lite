//go:build windows

package engine

import (
	"math"
	"sync"
	"time"

	"github.com/Samma3ll/corsair-lite/internal/config"
	"github.com/Samma3ll/corsair-lite/internal/corsair"
	"github.com/Samma3ll/corsair-lite/internal/cpu"
	"github.com/Samma3ll/corsair-lite/internal/eneram"
	"github.com/Samma3ll/corsair-lite/internal/gpu"
	"github.com/Samma3ll/corsair-lite/internal/msi"
	"github.com/Samma3ll/corsair-lite/internal/perf"
	"github.com/Samma3ll/corsair-lite/internal/psu"
)

const (
	emergencyCoolantTempC = 48.0
	emergencyGPUTempC     = 88.0
)

// State is a thread-safe snapshot of hardware telemetry, synced RGB devices, and current user config.
type State struct {
	Hardware  corsair.Snapshot
	CPU       cpu.Snapshot
	PSU       psu.Snapshot
	Perf      perf.Snapshot
	GPU       gpu.Snapshot
	FanDriver string
	MSI       msi.Snapshot
	RAM       eneram.Snapshot
	Config    config.Config
	SavedAt   time.Time
}

// Engine manages the Commander CORE lifecycle, cooling loop, synced RGB loops (Corsair, MSI MB, ENE RAM), and config persistence.
type Engine struct {
	saveMu        sync.Mutex
	mu            sync.RWMutex
	ctrl          *corsair.Controller
	gpuMon        *gpu.Monitor
	msiCtrl       *msi.Controller
	ramCtrl       *eneram.Controller
	cfg           config.Config
	snap          corsair.Snapshot
	cpuSnap       cpu.Snapshot
	psuSnap       psu.Snapshot
	perfSnap      perf.Snapshot
	history       History
	gpuSnap       gpu.Snapshot
	lastGPUTry    time.Time
	smoothGPUTemp float64
	hasSmoothGPU  bool
	fanDriver     string
	msiSnap       msi.Snapshot
	ramSnap       eneram.Snapshot
	savedAt       time.Time
	lastDuties    map[int]uint8
	lastSpeedSet  time.Time
	rgbStart      time.Time

	speedWake chan struct{}
	rgbWake   chan struct{}
	msiWake   chan struct{}
	ramWake   chan struct{}
	stopCh    chan struct{}
	wg        sync.WaitGroup

	cbMu      sync.RWMutex
	listeners []func(State)
	stopped   bool
}

// New creates a new Engine with the given initial configuration.
func New(cfg config.Config) *Engine {
	cfg.Normalize()
	return &Engine{
		cfg:       cfg,
		rgbStart:  time.Now(),
		speedWake: make(chan struct{}, 1),
		rgbWake:   make(chan struct{}, 1),
		msiWake:   make(chan struct{}, 1),
		ramWake:   make(chan struct{}, 1),
		stopCh:    make(chan struct{}),
	}
}

// Subscribe registers a callback invoked whenever telemetry or config changes.
func (e *Engine) Subscribe(fn func(State)) {
	e.cbMu.Lock()
	defer e.cbMu.Unlock()
	e.listeners = append(e.listeners, fn)
}

func (e *Engine) notify() {
	st := e.State()
	e.cbMu.RLock()
	fns := make([]func(State), len(e.listeners))
	copy(fns, e.listeners)
	e.cbMu.RUnlock()

	for _, fn := range fns {
		fn(st)
	}
}

// State returns a copy of the current hardware + config state.
func (e *Engine) State() State {
	e.mu.RLock()
	defer e.mu.RUnlock()
	return State{
		Hardware:  e.snap,
		CPU:       e.cpuSnap,
		PSU:       e.psuSnap,
		Perf:      e.perfSnap,
		GPU:       e.gpuSnap,
		FanDriver: e.fanDriver,
		MSI:       e.msiSnap,
		RAM:       e.ramSnap,
		Config:    e.cfg,
		SavedAt:   e.savedAt,
	}
}

// UpdateConfig mutates the configuration safely, persists it, and wakes the cooling & RGB workers.
func (e *Engine) UpdateConfig(mutator func(*config.Config)) {
	e.saveConfig(mutator)
	e.wakeSpeed()
	e.wakeRGB()
	e.notify()
}

// Changing a graph or hiding a sensor should never reapply hardware settings.
func (e *Engine) UpdateDashboard(mutator func(*config.DashboardConfig)) {
	e.saveConfig(func(c *config.Config) { mutator(&c.Dashboard) })
	e.notify()
}

func (e *Engine) saveConfig(mutator func(*config.Config)) {
	e.saveMu.Lock()
	defer e.saveMu.Unlock()
	e.mu.Lock()
	mutator(&e.cfg)
	e.cfg.Normalize()
	cfgCopy := e.cfg
	e.mu.Unlock()

	if err := config.Save(cfgCopy); err == nil {
		e.mu.Lock()
		e.savedAt = time.Now()
		e.mu.Unlock()
	}
}

func (e *Engine) wakeSpeed() {
	select {
	case e.speedWake <- struct{}{}:
	default:
	}
}

func (e *Engine) wakeRGB() {
	select {
	case e.rgbWake <- struct{}{}:
	default:
	}
	select {
	case e.msiWake <- struct{}{}:
	default:
	}
	select {
	case e.ramWake <- struct{}{}:
	default:
	}
}

// Start launches the hardware telemetry/cooling loop and synchronized RGB loops.
func (e *Engine) Start() {
	e.wg.Add(5)
	go e.telemetryLoop()
	go e.coolingLoop()
	go e.rgbLoop()
	go e.msiRGBLoop()
	go e.ramRGBLoop()
}

// Stop halts all loops and cleanly restores Commander CORE Hardware Mode and closes auxiliary RGB handles.
func (e *Engine) Stop() {
	e.mu.Lock()
	if e.stopped {
		e.mu.Unlock()
		return
	}
	e.stopped = true
	close(e.stopCh)
	e.mu.Unlock()

	e.wg.Wait()

	e.mu.Lock()
	ctrl := e.ctrl
	gpuMon := e.gpuMon
	msiCtrl := e.msiCtrl
	ramCtrl := e.ramCtrl
	e.ctrl = nil
	e.gpuMon = nil
	e.msiCtrl = nil
	e.ramCtrl = nil
	e.mu.Unlock()

	if ctrl != nil {
		_ = ctrl.Close()
	}
	if gpuMon != nil {
		_ = gpuMon.Close()
	}
	if msiCtrl != nil {
		_ = msiCtrl.Close()
	}
	if ramCtrl != nil {
		_ = ramCtrl.Close()
	}
}

func (e *Engine) ensureConnected() *corsair.Controller {
	e.mu.RLock()
	ctrl := e.ctrl
	e.mu.RUnlock()
	if ctrl != nil {
		return ctrl
	}

	newCtrl, err := corsair.FindAndOpen()
	if err != nil {
		e.mu.Lock()
		e.snap.Connected = false
		e.snap.LastError = err.Error()
		e.mu.Unlock()
		e.notify()
		return nil
	}

	snap := newCtrl.Snapshot()
	e.mu.Lock()
	e.ctrl = newCtrl
	e.snap = snap
	e.lastDuties = nil
	e.mu.Unlock()

	e.wakeSpeed()
	e.wakeRGB()
	e.notify()
	return newCtrl
}

func (e *Engine) disconnectWithErr(err error) {
	e.mu.Lock()
	ctrl := e.ctrl
	e.ctrl = nil
	e.snap.Connected = false
	if err != nil {
		e.snap.LastError = err.Error()
	}
	e.mu.Unlock()

	if ctrl != nil {
		_ = ctrl.Close()
	}
	e.notify()
}

func (e *Engine) ensureMSIConnected() *msi.Controller {
	e.mu.RLock()
	ctrl := e.msiCtrl
	e.mu.RUnlock()
	if ctrl != nil {
		return ctrl
	}

	newCtrl, err := msi.FindAndOpen()
	if err != nil {
		e.mu.Lock()
		e.msiSnap.Connected = false
		e.msiSnap.LastError = err.Error()
		e.mu.Unlock()
		e.notify()
		return nil
	}

	snap := newCtrl.Snapshot()
	e.mu.Lock()
	e.msiCtrl = newCtrl
	e.msiSnap = snap
	e.mu.Unlock()
	e.notify()
	return newCtrl
}

func (e *Engine) disconnectMSIWithErr(err error) {
	e.mu.Lock()
	ctrl := e.msiCtrl
	e.msiCtrl = nil
	e.msiSnap.Connected = false
	if err != nil {
		e.msiSnap.LastError = err.Error()
	}
	e.mu.Unlock()

	if ctrl != nil {
		_ = ctrl.Close()
	}
	e.notify()
}

func (e *Engine) ensureRAMConnected() *eneram.Controller {
	e.mu.RLock()
	ctrl := e.ramCtrl
	e.mu.RUnlock()
	if ctrl != nil {
		return ctrl
	}

	newCtrl, err := eneram.FindAndOpen()
	if err != nil {
		e.mu.Lock()
		e.ramSnap.Connected = false
		e.ramSnap.LastError = err.Error()
		e.mu.Unlock()
		e.notify()
		return nil
	}

	snap := newCtrl.Snapshot()
	e.mu.Lock()
	e.ramCtrl = newCtrl
	e.ramSnap = snap
	e.mu.Unlock()
	e.notify()
	return newCtrl
}

func (e *Engine) disconnectRAMWithErr(err error) {
	e.mu.Lock()
	ctrl := e.ramCtrl
	e.ramCtrl = nil
	e.ramSnap.Connected = false
	if err != nil {
		e.ramSnap.LastError = err.Error()
	}
	e.mu.Unlock()

	if ctrl != nil {
		_ = ctrl.Close()
	}
	e.notify()
}

func (e *Engine) coolingLoop() {
	defer e.wg.Done()

	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()

	// Immediate first pass
	e.coolingTick(true)

	for {
		select {
		case <-e.stopCh:
			return
		case <-e.speedWake:
			e.coolingTick(true)
		case <-ticker.C:
			e.coolingTick(false)
		}
	}
}

func (e *Engine) pollGPU() (gpu.Snapshot, float64) {
	e.mu.RLock()
	mon := e.gpuMon
	lastTry := e.lastGPUTry
	prevSnap := e.gpuSnap
	prevSmooth := e.smoothGPUTemp
	hasSmooth := e.hasSmoothGPU
	e.mu.RUnlock()

	if mon == nil {
		if !lastTry.IsZero() && time.Since(lastTry) < 10*time.Second {
			return prevSnap, prevSmooth
		}
		newMon, err := gpu.Open()
		e.mu.Lock()
		e.lastGPUTry = time.Now()
		if err != nil {
			e.gpuSnap = gpu.Snapshot{LastError: err.Error()}
			e.hasSmoothGPU = false
			snap := e.gpuSnap
			e.mu.Unlock()
			return snap, 0
		}
		e.gpuMon = newMon
		e.mu.Unlock()
		mon = newMon
	}

	snap, err := mon.Poll()
	if err != nil {
		_ = mon.Close()
		e.mu.Lock()
		if e.gpuMon == mon {
			e.gpuMon = nil
		}
		e.gpuSnap = gpu.Snapshot{LastError: err.Error()}
		e.hasSmoothGPU = false
		out := e.gpuSnap
		e.mu.Unlock()
		return out, 0
	}

	smooth := smoothGPUTemp(prevSmooth, snap.TempC, hasSmooth)
	e.mu.Lock()
	e.gpuSnap = snap
	e.smoothGPUTemp = smooth
	e.hasSmoothGPU = true
	e.mu.Unlock()
	return snap, smooth
}

// smoothGPUTemp applies asymmetric exponential smoothing to GPU temperature so fans ramp up
// promptly under gaming loads while spinning down smoothly without hunting on brief dips.
func smoothGPUTemp(prev, raw float64, hasPrev bool) float64 {
	if !hasPrev {
		return raw
	}
	alpha := 0.25
	if raw > prev {
		alpha = 0.50
	}
	return prev + alpha*(raw-prev)
}

func (e *Engine) coolingTick(forceApply bool) {
	gpuSnap, smoothGPU := e.pollGPU()

	ctrl := e.ensureConnected()
	if ctrl == nil {
		return
	}

	snap, err := ctrl.Poll()
	if err != nil {
		e.disconnectWithErr(err)
		return
	}

	e.mu.RLock()
	cfg := e.cfg
	prevDuties := e.lastDuties
	lastSet := e.lastSpeedSet
	e.mu.RUnlock()

	targets, fanDriver := computeTargets(snap, gpuSnap, smoothGPU, cfg)

	needApply := forceApply || time.Since(lastSet) >= 10*time.Second || len(prevDuties) != len(targets)
	if !needApply {
		for ch, duty := range targets {
			if prevDuties[ch] != duty {
				needApply = true
				break
			}
		}
	}

	if needApply && len(targets) > 0 {
		if err := ctrl.SetSpeeds(targets); err != nil {
			e.disconnectWithErr(err)
			return
		}
		// Refresh snapshot target fields
		for i := range snap.Fans {
			if d, ok := targets[snap.Fans[i].Index]; ok {
				snap.Fans[i].TargetPct = d
			}
		}
		e.mu.Lock()
		e.lastDuties = targets
		e.lastSpeedSet = time.Now()
		e.snap = snap
		e.fanDriver = fanDriver
		e.mu.Unlock()
	} else {
		for i := range snap.Fans {
			if d, ok := targets[snap.Fans[i].Index]; ok {
				snap.Fans[i].TargetPct = d
			}
		}
		e.mu.Lock()
		e.snap = snap
		e.fanDriver = fanDriver
		e.mu.Unlock()
	}

	e.notify()
}

func computeTargets(snap corsair.Snapshot, gpuSnap gpu.Snapshot, effectiveGPUTempC float64, cfg config.Config) (map[int]uint8, string) {
	targets := make(map[int]uint8, len(snap.Fans))

	tempC := 35.0
	if snap.HasCoolant {
		tempC = snap.CoolantTempC
	} else if snap.HasProbe {
		tempC = snap.ProbeTempC
	}

	coolantEmergency := snap.HasCoolant && snap.CoolantTempC >= emergencyCoolantTempC
	useGPU := cfg.FanTempSource == config.FanSourceCoolantGPU && gpuSnap.Available
	if useGPU && effectiveGPUTempC <= 0 {
		effectiveGPUTempC = gpuSnap.TempC
	}
	gpuEmergency := useGPU && gpuSnap.TempC >= emergencyGPUTempC

	pumpCurve := config.PumpCurve(cfg.CoolingPreset)
	fanCurve := config.FanCurve(cfg.CoolingPreset)
	gpuCurve := config.GPUFanCurve(cfg.CoolingPreset)

	fanDriver := "Coolant"
	var autoFanDuty uint8
	switch {
	case coolantEmergency:
		fanDriver = "Emergency (Coolant)"
	case gpuEmergency:
		fanDriver = "Emergency (GPU)"
	case cfg.CoolingPreset == config.PresetManual:
		fanDriver = "Manual"
	default:
		coolantDuty := config.EvaluateCurve(fanCurve, tempC)
		autoFanDuty = coolantDuty
		if useGPU {
			gpuDuty := config.EvaluateCurve(gpuCurve, effectiveGPUTempC)
			if gpuDuty > coolantDuty {
				autoFanDuty = gpuDuty
				fanDriver = "GPU"
			}
		}
	}

	for _, f := range snap.Fans {
		if !f.Connected {
			continue
		}
		var duty uint8
		switch {
		case coolantEmergency:
			duty = 100
		case !f.IsPump && gpuEmergency:
			duty = 100
		case cfg.CoolingPreset == config.PresetManual:
			if f.IsPump {
				duty = cfg.PumpDuty
			} else if cfg.SyncFans {
				duty = cfg.FanDuties[0]
			} else {
				fanIdx := snap.FanSlot(f.Index)
				if fanIdx >= 0 && fanIdx < len(cfg.FanDuties) {
					duty = cfg.FanDuties[fanIdx]
				} else {
					duty = cfg.FanDuties[0]
				}
			}
		default:
			if f.IsPump {
				duty = config.EvaluateCurve(pumpCurve, tempC)
			} else {
				duty = autoFanDuty
			}
		}
		if f.IsPump && duty < corsair.MinSafePumpDuty {
			duty = corsair.MinSafePumpDuty
		}
		targets[f.Index] = duty
	}
	return targets, fanDriver
}

func (e *Engine) rgbLoop() {
	defer e.wg.Done()

	var staticAppliedKey string

	frameTimer := time.NewTimer(50 * time.Millisecond)
	defer frameTimer.Stop()

	for {
		select {
		case <-e.stopCh:
			return
		case <-e.rgbWake:
			staticAppliedKey = ""
		case <-frameTimer.C:
		}

		e.mu.RLock()
		ctrl := e.ctrl
		cfg := e.cfg
		snap := e.snap
		e.mu.RUnlock()

		if ctrl == nil || !snap.Connected || snap.TotalLEDs == 0 {
			frameTimer.Reset(400 * time.Millisecond)
			continue
		}

		isAnimated := cfg.RGB.Mode == config.RGBModeBreathing ||
			cfg.RGB.Mode == config.RGBModeRainbow ||
			cfg.RGB.Mode == config.RGBModeTemp

		if !isAnimated {
			key := makeStaticKey(cfg.RGB, snap.TotalLEDs)
			if key != staticAppliedKey {
				frame := renderRGBFrame(cfg.RGB, snap, 0)
				if err := ctrl.WriteRGBFrame(frame); err == nil {
					staticAppliedKey = key
				}
			}
			frameTimer.Reset(500 * time.Millisecond)
			continue
		}

		elapsed := time.Since(e.rgbStart).Seconds()
		frame := renderRGBFrame(cfg.RGB, snap, elapsed)
		_ = ctrl.WriteRGBFrame(frame)
		frameTimer.Reset(40 * time.Millisecond)
	}
}

func (e *Engine) msiRGBLoop() {
	defer e.wg.Done()

	var (
		lastAppliedKey string
		lastConnectTry time.Time
	)

	frameTimer := time.NewTimer(100 * time.Millisecond)
	defer frameTimer.Stop()

	for {
		select {
		case <-e.stopCh:
			return
		case <-e.msiWake:
			lastAppliedKey = ""
		case <-frameTimer.C:
		}

		e.mu.RLock()
		cfg := e.cfg
		corsairSnap := e.snap
		ctrl := e.msiCtrl
		e.mu.RUnlock()

		if ctrl == nil {
			if time.Since(lastConnectTry) >= 5*time.Second || lastConnectTry.IsZero() {
				lastConnectTry = time.Now()
				ctrl = e.ensureMSIConnected()
			}
			if ctrl == nil {
				frameTimer.Reset(1 * time.Second)
				continue
			}
			lastAppliedKey = ""
		}

		if !cfg.RGB.SyncMSI {
			lastAppliedKey = ""
			frameTimer.Reset(500 * time.Millisecond)
			continue
		}

		if cfg.RGB.Mode == config.RGBModeRainbow {
			elapsed := time.Since(e.rgbStart).Seconds()
			palette := renderPalette(cfg.RGB, corsairSnap, 6, elapsed)
			msiCols := make([]msi.RGB, len(palette))
			for i, c := range palette {
				msiCols[i] = msi.RGB{R: c.R, G: c.G, B: c.B}
			}
			if err := ctrl.SetGradientColors(msiCols); err != nil {
				e.disconnectMSIWithErr(err)
			}
			frameTimer.Reset(65 * time.Millisecond)
			continue
		}

		elapsed := time.Since(e.rgbStart).Seconds()
		col := renderUniformColor(cfg.RGB, corsairSnap, elapsed)
		isOff := cfg.RGB.Mode == config.RGBModeOff || cfg.RGB.Brightness == 0
		key := makeUniformColorKey(col, isOff)

		if key != lastAppliedKey {
			if err := ctrl.SetSolidColor(msi.RGB{R: col.R, G: col.G, B: col.B}, isOff); err != nil {
				e.disconnectMSIWithErr(err)
				frameTimer.Reset(1 * time.Second)
				continue
			}
			lastAppliedKey = key
		}

		if cfg.RGB.Mode == config.RGBModeBreathing {
			frameTimer.Reset(65 * time.Millisecond)
		} else {
			frameTimer.Reset(400 * time.Millisecond)
		}
	}
}

func (e *Engine) ramRGBLoop() {
	defer e.wg.Done()

	var (
		lastAppliedKey string
		lastConnectTry time.Time
	)

	frameTimer := time.NewTimer(150 * time.Millisecond)
	defer frameTimer.Stop()

	for {
		select {
		case <-e.stopCh:
			return
		case <-e.ramWake:
			lastAppliedKey = ""
		case <-frameTimer.C:
		}

		e.mu.RLock()
		cfg := e.cfg
		corsairSnap := e.snap
		ramSnap := e.ramSnap
		ctrl := e.ramCtrl
		e.mu.RUnlock()

		if ctrl == nil {
			if time.Since(lastConnectTry) >= 5*time.Second || lastConnectTry.IsZero() {
				lastConnectTry = time.Now()
				ctrl = e.ensureRAMConnected()
				if ctrl != nil {
					ramSnap = ctrl.Snapshot()
				}
			}
			if ctrl == nil {
				frameTimer.Reset(1 * time.Second)
				continue
			}
			lastAppliedKey = ""
		}

		if !cfg.RGB.SyncRAM || ramSnap.TotalLEDs == 0 {
			lastAppliedKey = ""
			frameTimer.Reset(500 * time.Millisecond)
			continue
		}

		if cfg.RGB.Mode == config.RGBModeRainbow {
			elapsed := time.Since(e.rgbStart).Seconds()
			palette := renderPalette(cfg.RGB, corsairSnap, ramSnap.TotalLEDs, elapsed)
			ramCols := make([]eneram.RGB, len(palette))
			for i, c := range palette {
				ramCols[i] = eneram.RGB{R: c.R, G: c.G, B: c.B}
			}
			if err := ctrl.WriteFrame(ramCols); err != nil {
				e.disconnectRAMWithErr(err)
			}
			frameTimer.Reset(90 * time.Millisecond)
			continue
		}

		elapsed := time.Since(e.rgbStart).Seconds()
		col := renderUniformColor(cfg.RGB, corsairSnap, elapsed)
		isOff := cfg.RGB.Mode == config.RGBModeOff || cfg.RGB.Brightness == 0
		key := makeUniformColorKey(col, isOff)

		if key != lastAppliedKey {
			ramCols := make([]eneram.RGB, ramSnap.TotalLEDs)
			if !isOff {
				for i := range ramCols {
					ramCols[i] = eneram.RGB{R: col.R, G: col.G, B: col.B}
				}
			}
			if err := ctrl.WriteFrame(ramCols); err != nil {
				e.disconnectRAMWithErr(err)
				frameTimer.Reset(1 * time.Second)
				continue
			}
			lastAppliedKey = key
		}

		if cfg.RGB.Mode == config.RGBModeBreathing {
			frameTimer.Reset(90 * time.Millisecond)
		} else {
			frameTimer.Reset(400 * time.Millisecond)
		}
	}
}

func makeStaticKey(r config.RGBConfig, totalLEDs int) string {
	return string([]byte{
		byte(len(r.Mode)),
		r.Mode[0],
		r.Brightness,
		r.Color.R,
		r.Color.G,
		r.Color.B,
		byte(totalLEDs >> 8),
		byte(totalLEDs & 0xFF),
	})
}

func makeUniformColorKey(c corsair.RGB, off bool) string {
	offByte := byte(0)
	if off {
		offByte = 1
	}
	return string([]byte{offByte, c.R, c.G, c.B})
}

func renderUniformColor(r config.RGBConfig, snap corsair.Snapshot, elapsedSec float64) corsair.RGB {
	if r.Mode == config.RGBModeOff || r.Brightness == 0 {
		return corsair.RGB{}
	}
	bright := float64(r.Brightness) / 100.0
	speedFactor := 0.25 + (float64(r.Speed)/100.0)*2.25

	switch r.Mode {
	case config.RGBModeStatic:
		return scaleColor(r.Color, bright)
	case config.RGBModeBreathing:
		wave := 0.56 + 0.44*math.Sin(elapsedSec*speedFactor*math.Pi)
		return scaleColor(r.Color, bright*wave)
	case config.RGBModeTemp:
		temp := snap.CoolantTempC
		if !snap.HasCoolant {
			temp = 32.0
		}
		t := (temp - 26.0) / 18.0
		if t < 0 {
			t = 0
		}
		if t > 1 {
			t = 1
		}
		hue := (1.0 - t) * 210.0
		rr, gg, bb := hsvToRGB(hue, 1.0, bright)
		return corsair.RGB{R: rr, G: gg, B: bb}
	default:
		return scaleColor(r.Color, bright)
	}
}

// Preview uses the same color mapping as the hardware workers.
func Preview(st State, count int, now time.Time) []corsair.RGB {
	return renderPalette(st.Config.RGB, st.Hardware, count, float64(now.UnixMilli())/1000)
}

func renderPalette(r config.RGBConfig, snap corsair.Snapshot, n int, elapsedSec float64) []corsair.RGB {
	out := make([]corsair.RGB, n)
	if n == 0 || r.Mode == config.RGBModeOff || r.Brightness == 0 {
		return out
	}
	if r.Mode == config.RGBModeRainbow {
		bright := float64(r.Brightness) / 100.0
		speedFactor := 0.25 + (float64(r.Speed)/100.0)*2.25
		baseHue := math.Mod(elapsedSec*speedFactor*60.0, 360.0)
		for i := 0; i < n; i++ {
			hue := math.Mod(baseHue+(float64(i)/float64(n))*360.0, 360.0)
			rr, gg, bb := hsvToRGB(hue, 1.0, bright)
			out[i] = corsair.RGB{R: rr, G: gg, B: bb}
		}
		return out
	}
	c := renderUniformColor(r, snap, elapsedSec)
	for i := range out {
		out[i] = c
	}
	return out
}

func renderRGBFrame(r config.RGBConfig, snap corsair.Snapshot, elapsedSec float64) []corsair.RGB {
	return renderPalette(r, snap, snap.TotalLEDs, elapsedSec)
}

func scaleColor(c config.ColorRGB, factor float64) corsair.RGB {
	clamp := func(v float64) uint8 {
		if v <= 0 {
			return 0
		}
		if v >= 255 {
			return 255
		}
		return uint8(v + 0.5)
	}
	return corsair.RGB{
		R: clamp(float64(c.R) * factor),
		G: clamp(float64(c.G) * factor),
		B: clamp(float64(c.B) * factor),
	}
}

func hsvToRGB(h, s, v float64) (uint8, uint8, uint8) {
	c := v * s
	x := c * (1 - math.Abs(math.Mod(h/60.0, 2)-1))
	m := v - c
	var r, g, b float64
	switch {
	case h < 60:
		r, g, b = c, x, 0
	case h < 120:
		r, g, b = x, c, 0
	case h < 180:
		r, g, b = 0, c, x
	case h < 240:
		r, g, b = 0, x, c
	case h < 300:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	return uint8((r+m)*255 + 0.5), uint8((g+m)*255 + 0.5), uint8((b+m)*255 + 0.5)
}
