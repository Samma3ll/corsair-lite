//go:build windows

// Package cpu reads temperature telemetry on Vermeer desktop Ryzen processors.
package cpu

import (
	"encoding/binary"
	"errors"
	"fmt"
	"runtime"
	"strings"

	"github.com/Samma3ll/corsair-lite/internal/winring0"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
)

type Snapshot struct {
	Available bool
	TempC     float64 // Tctl/Tdie
	CCD       [2]float64
	HasCCD    [2]bool
}

// Monitor is owned by a single polling goroutine.
type Monitor struct {
	driver, pci windows.Handle
}

func Open() (*Monitor, error) {
	k, err := registry.OpenKey(registry.LOCAL_MACHINE, `HARDWARE\DESCRIPTION\System\CentralProcessor\0`, registry.QUERY_VALUE)
	if err != nil {
		return nil, err
	}
	defer k.Close()
	vendor, _, err := k.GetStringValue("VendorIdentifier")
	if err != nil {
		return nil, err
	}
	id, _, err := k.GetStringValue("Identifier")
	if err != nil {
		return nil, err
	}
	if vendor != "AuthenticAMD" || !strings.HasPrefix(id, "AMD64 Family 25 Model 33 Stepping ") {
		return nil, errors.New("CPU temperature requires AMD Family 19h Model 21h")
	}
	driver, err := winring0.Open()
	if err != nil {
		return nil, err
	}
	name, _ := windows.UTF16PtrFromString(`Global\Access_PCI`)
	pci, err := windows.CreateMutexEx(nil, name, 0, windows.SYNCHRONIZE|windows.MUTEX_MODIFY_STATE)
	if err != nil && !errors.Is(err, windows.ERROR_ALREADY_EXISTS) {
		windows.CloseHandle(driver)
		return nil, fmt.Errorf("open PCI mutex: %w", err)
	}
	return &Monitor{driver: driver, pci: pci}, nil
}

func (m *Monitor) Close() {
	windows.CloseHandle(m.pci)
	windows.CloseHandle(m.driver)
}

func (m *Monitor) readRoot(offset uint32) (uint32, error) {
	var in [8]byte // PCI 00:00.0, DWORD offset in bytes
	binary.LittleEndian.PutUint32(in[4:], offset)
	var out [4]byte
	var n uint32
	if err := windows.DeviceIoControl(m.driver, 0x9C406144, &in[0], 8, &out[0], 4, &n, nil); err != nil {
		return 0, fmt.Errorf("read AMD root bridge: %w", err)
	}
	if n != 4 {
		return 0, fmt.Errorf("short PCI reply: %d bytes", n)
	}
	return binary.LittleEndian.Uint32(out[:]), nil
}

func (m *Monitor) Poll() (Snapshot, error) {
	// Windows mutex ownership is per thread. Keep each SMN selector/data pair
	// together, and skip the sample if another hardware monitor owns the bus.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	wait, err := windows.WaitForSingleObject(m.pci, 50)
	if err != nil {
		return Snapshot{}, err
	}
	if wait != windows.WAIT_OBJECT_0 && wait != windows.WAIT_ABANDONED {
		return Snapshot{}, errors.New("PCI bus busy")
	}
	defer windows.ReleaseMutex(m.pci)
	id, err := m.readRoot(0)
	if err != nil {
		return Snapshot{}, err
	}
	if id != 0x14801022 {
		return Snapshot{}, fmt.Errorf("unsupported AMD root bridge %08x", id)
	}

	// Vermeer Tctl and CCD1/2, as documented by Linux k10temp. Only the
	// SMN address selector (0x60) is written, never the data register (0x64).
	var s Snapshot
	for i, addr := range [...]uint32{0x59800, 0x59954, 0x59958} {
		var selector [12]byte
		binary.LittleEndian.PutUint32(selector[4:], 0x60)
		binary.LittleEndian.PutUint32(selector[8:], addr)
		var n uint32
		if err := windows.DeviceIoControl(m.driver, 0x9C40A148, &selector[0], 12, nil, 0, &n, nil); err != nil {
			return Snapshot{}, fmt.Errorf("select Ryzen temperature sensor: %w", err)
		}
		raw, err := m.readRoot(0x64)
		if err != nil {
			return Snapshot{}, err
		}
		if i == 0 {
			s.TempC, s.Available = decodeTemp(raw, false)
			if !s.Available {
				return Snapshot{}, errors.New("invalid Ryzen temperature sample")
			}
		} else {
			s.CCD[i-1], s.HasCCD[i-1] = decodeTemp(raw, true)
		}
	}
	return s, nil
}

func decodeTemp(raw uint32, ccd bool) (float64, bool) {
	if raw == 0 || raw == 0xffffffff {
		return 0, false
	}
	t := float64(raw>>21) / 8
	if ccd {
		if raw&(1<<11) == 0 {
			return 0, false
		}
		t = float64(raw&0x7ff)/8 - 49
	} else if raw&(1<<19) != 0 || raw&(3<<16) == 3<<16 {
		t -= 49
	}
	if t <= 0 || t > 125 {
		return 0, false
	}
	return t, true
}
