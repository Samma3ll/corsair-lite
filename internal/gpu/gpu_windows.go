//go:build windows

package gpu

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

const (
	nvmlSuccess        = 0
	nvmlTemperatureGPU = 0
)

// Snapshot is an immutable point-in-time view of GPU temperature telemetry.
type Snapshot struct {
	Available                                   bool
	Name                                        string
	TempC                                       float64
	Count                                       int
	LastError                                   string
	Load, ClockMHz, FanRPM, FanPercent          uint32
	HasLoad, HasClock, HasFanRPM, HasFanPercent bool
	MemoryUsed, MemoryTotal                     uint64
	PowerW                                      float64
	HasPower                                    bool
}

type nvmlDevice struct {
	handle uintptr
	name   string
}

// Monitor reads NVIDIA GPU temperatures directly from nvml.dll using pure-Go Win32 syscalls (zero CGO).
type Monitor struct {
	mu      sync.Mutex
	dll     *windows.DLL
	inited  bool
	closed  bool
	devices []nvmlDevice

	procShutdown                         *windows.Proc
	procGetTemp                          *windows.Proc
	util, memory, power, clock, fan, rpm *windows.Proc
}

// Open locates nvml.dll, initializes NVML, and enumerates installed NVIDIA GPUs.
func Open() (*Monitor, error) {
	dll, err := loadNVML()
	if err != nil {
		return nil, err
	}

	m, err := initMonitor(dll)
	if err != nil {
		dll.Release()
	}
	return m, err
}

func initMonitor(dll *windows.DLL) (*Monitor, error) {
	procInit := findProc(dll, "nvmlInit_v2", "nvmlInit")
	procShutdown := findProc(dll, "nvmlShutdown")
	procCount := findProc(dll, "nvmlDeviceGetCount_v2", "nvmlDeviceGetCount")
	procHandle := findProc(dll, "nvmlDeviceGetHandleByIndex_v2", "nvmlDeviceGetHandleByIndex")
	procName := findProc(dll, "nvmlDeviceGetName")
	procTemp := findProc(dll, "nvmlDeviceGetTemperature")

	if procInit == nil || procShutdown == nil || procCount == nil || procHandle == nil || procTemp == nil {
		return nil, errors.New("nvml.dll missing required NVML entry points")
	}

	if r, _, _ := procInit.Call(); r != nvmlSuccess {
		return nil, fmt.Errorf("nvmlInit failed (code %d)", r)
	}

	var count uint32
	if r, _, _ := procCount.Call(uintptr(unsafe.Pointer(&count))); r != nvmlSuccess {
		procShutdown.Call()
		return nil, fmt.Errorf("nvmlDeviceGetCount failed (code %d)", r)
	}
	if count == 0 {
		procShutdown.Call()
		return nil, errors.New("no NVIDIA GPUs detected by NVML")
	}

	devices := make([]nvmlDevice, 0, count)
	for i := uint32(0); i < count; i++ {
		var h uintptr
		if r, _, _ := procHandle.Call(uintptr(i), uintptr(unsafe.Pointer(&h))); r != nvmlSuccess || h == 0 {
			continue
		}
		name := fmt.Sprintf("NVIDIA GPU %d", i)
		if procName != nil {
			var nameBuf [96]byte
			if r, _, _ := procName.Call(h, uintptr(unsafe.Pointer(&nameBuf[0])), uintptr(len(nameBuf))); r == nvmlSuccess {
				if parsed := cString(nameBuf[:]); parsed != "" {
					name = parsed
				}
			}
		}
		devices = append(devices, nvmlDevice{
			handle: h,
			name:   name,
		})
	}

	if len(devices) == 0 {
		procShutdown.Call()
		return nil, errors.New("failed to open any NVIDIA GPU handle")
	}

	return &Monitor{
		dll:          dll,
		inited:       true,
		devices:      devices,
		procShutdown: procShutdown,
		procGetTemp:  procTemp,
		util:         findProc(dll, "nvmlDeviceGetUtilizationRates"),
		memory:       findProc(dll, "nvmlDeviceGetMemoryInfo"),
		power:        findProc(dll, "nvmlDeviceGetPowerUsage"),
		clock:        findProc(dll, "nvmlDeviceGetClockInfo"),
		fan:          findProc(dll, "nvmlDeviceGetFanSpeed"),
		rpm:          findProc(dll, "nvmlDeviceGetFanSpeedRPM"),
	}, nil
}

// Poll queries the current core temperature of all detected GPUs and reports the hottest one.
func (m *Monitor) Poll() (Snapshot, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed || !m.inited {
		return Snapshot{LastError: "GPU monitor closed"}, errors.New("GPU monitor closed")
	}

	var (
		found     bool
		maxTemp   float64
		hotName   string
		hotHandle uintptr
		lastErr   error
	)

	for _, dev := range m.devices {
		var temp uint32
		r, _, _ := m.procGetTemp.Call(dev.handle, nvmlTemperatureGPU, uintptr(unsafe.Pointer(&temp)))
		if r != nvmlSuccess {
			lastErr = fmt.Errorf("nvmlDeviceGetTemperature failed (code %d)", r)
			continue
		}
		// Reject obviously bogus sensor readings.
		if temp == 0 || temp > 130 {
			continue
		}
		t := float64(temp)
		if !found || t > maxTemp {
			found = true
			maxTemp = t
			hotName = dev.name
			hotHandle = dev.handle
		}
	}

	if !found {
		if lastErr == nil {
			lastErr = errors.New("no valid GPU temperature reading")
		}
		return Snapshot{
			Count:     len(m.devices),
			LastError: lastErr.Error(),
		}, lastErr
	}

	s := Snapshot{
		Available: true,
		Name:      hotName,
		TempC:     maxTemp,
		Count:     len(m.devices),
	}
	m.performance(hotHandle, &s)
	return s, nil
}

// Keep optional counters on the same adapter as the reported temperature.
// Unsupported queries must not disable temperature-based fan control.
func (m *Monitor) performance(h uintptr, s *Snapshot) {
	var rates struct{ GPU, Memory uint32 }
	var mem struct{ Total, Free, Used uint64 }
	var mw uint32
	// nvmlFanSpeedInfo_v1_t, fan index zero
	speed := struct{ Version, Index, RPM uint32 }{Version: 1<<24 | 12}
	if m.util != nil {
		if r, _, _ := m.util.Call(h, uintptr(unsafe.Pointer(&rates))); r == 0 && rates.GPU <= 100 {
			s.Load, s.HasLoad = rates.GPU, true
		}
	}
	if m.memory != nil {
		if r, _, _ := m.memory.Call(h, uintptr(unsafe.Pointer(&mem))); r == 0 && mem.Used <= mem.Total {
			s.MemoryUsed, s.MemoryTotal = mem.Used, mem.Total
		}
	}
	if m.power != nil {
		if r, _, _ := m.power.Call(h, uintptr(unsafe.Pointer(&mw))); r == 0 {
			s.PowerW, s.HasPower = float64(mw)/1000, true
		}
	}
	if m.clock != nil {
		r, _, _ := m.clock.Call(h, 0, uintptr(unsafe.Pointer(&s.ClockMHz)))
		s.HasClock = r == 0
	}
	if m.fan != nil {
		r, _, _ := m.fan.Call(h, uintptr(unsafe.Pointer(&s.FanPercent)))
		s.HasFanPercent = r == 0
	}
	if m.rpm != nil {
		if r, _, _ := m.rpm.Call(h, uintptr(unsafe.Pointer(&speed))); r == 0 {
			s.FanRPM, s.HasFanRPM = speed.RPM, true
		}
	}
}

// Close shuts down the NVML session cleanly.
func (m *Monitor) Close() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.closed {
		return nil
	}
	m.closed = true
	if m.inited && m.procShutdown != nil {
		m.procShutdown.Call()
		m.inited = false
	}
	if m.dll != nil {
		return m.dll.Release()
	}
	return nil
}

func loadNVML() (*windows.DLL, error) {
	path := "nvml.dll"
	handle, err := windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
	if err != nil {
		// Older drivers keep NVML and its dependencies together in NVSMI.
		// Never search the working directory or PATH for either.
		if pf, e := windows.KnownFolderPath(windows.FOLDERID_ProgramFiles, 0); e == nil && filepath.IsAbs(pf) {
			path = filepath.Join(pf, "NVIDIA Corporation", "NVSMI", "nvml.dll")
			handle, err = windows.LoadLibraryEx(path, 0, windows.LOAD_LIBRARY_SEARCH_DLL_LOAD_DIR|windows.LOAD_LIBRARY_SEARCH_SYSTEM32)
		}
	}
	if err != nil {
		return nil, fmt.Errorf("load nvml.dll: %w", err)
	}
	return &windows.DLL{Name: path, Handle: handle}, nil
}

func findProc(dll *windows.DLL, names ...string) *windows.Proc {
	for _, name := range names {
		if p, err := dll.FindProc(name); err == nil {
			return p
		}
	}
	return nil
}

func cString(b []byte) string {
	for i, ch := range b {
		if ch == 0 {
			return strings.TrimSpace(string(b[:i]))
		}
	}
	return strings.TrimSpace(string(b))
}
