//go:build windows

// Package perf collects Windows system counters without WMI or external processes.
package perf

import (
	"encoding/binary"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel    = windows.NewLazySystemDLL("kernel32.dll")
	getTimes  = kernel.NewProc("GetSystemTimes")
	getMemory = kernel.NewProc("GlobalMemoryStatusEx")
)

type Drive struct {
	Index int
	Model string
	TempC float64
}

type Snapshot struct {
	CPUPercent        float64
	HasCPU            bool
	RAMUsed, RAMTotal uint64
	Drives            []Drive // immutable once published
}

type times struct{ idle, kernel, user uint64 }
type Monitor struct {
	prev          times
	drives        []Drive
	nextDrivePoll time.Time
}

func utilization(a, b times) (float64, bool) {
	if a.kernel == 0 || b.kernel < a.kernel || b.user < a.user || b.idle < a.idle {
		return 0, false
	}
	total := (b.kernel - a.kernel) + (b.user - a.user)
	idle := b.idle - a.idle
	if total == 0 || idle > total {
		return 0, false
	}
	return 100 * float64(total-idle) / float64(total), true
}

func (m *Monitor) Poll(now time.Time) Snapshot {
	var s Snapshot
	var t times
	if ok, _, _ := getTimes.Call(uintptr(unsafe.Pointer(&t.idle)), uintptr(unsafe.Pointer(&t.kernel)), uintptr(unsafe.Pointer(&t.user))); ok != 0 {
		s.CPUPercent, s.HasCPU = utilization(m.prev, t)
		m.prev = t
	}
	var mem struct {
		Length, Load     uint32
		Total, Available uint64
		Reserved         [5]uint64
	}
	mem.Length = uint32(unsafe.Sizeof(mem))
	if ok, _, _ := getMemory.Call(uintptr(unsafe.Pointer(&mem))); ok != 0 && mem.Total >= mem.Available {
		s.RAMUsed, s.RAMTotal = mem.Total-mem.Available, mem.Total
	}
	if !now.Before(m.nextDrivePoll) {
		m.drives = nvmeDrives()
		m.nextDrivePoll = now.Add(10 * time.Second)
	}
	s.Drives = m.drives
	return s
}

func nvmeDrives() []Drive {
	names := make([]uint16, 65536)
	n, err := windows.QueryDosDevice(nil, &names[0], uint32(len(names)))
	if err != nil {
		return nil
	}
	var drives []Drive
	for rest := names[:n]; len(rest) > 0; {
		i := slices.Index(rest, uint16(0))
		if i <= 0 {
			break
		}
		name := windows.UTF16ToString(rest[:i])
		rest = rest[i+1:]
		suffix, ok := strings.CutPrefix(name, "PhysicalDrive")
		if !ok {
			continue
		}
		index, err := strconv.Atoi(suffix)
		if err != nil || index < 0 {
			continue
		}
		if d, ok := readDrive(index); ok {
			drives = append(drives, d)
		}
	}
	slices.SortFunc(drives, func(a, b Drive) int { return a.Index - b.Index })
	return drives
}

// IOCTL_STORAGE_QUERY_PROPERTY needs only a metadata handle. Read the
// composite temperature (sensor 0), never infer it from another sensor.
func readDrive(index int) (Drive, bool) {
	d := Drive{Index: index}
	path, _ := windows.UTF16PtrFromString(fmt.Sprintf(`\\.\PhysicalDrive%d`, index))
	h, err := windows.CreateFile(path, 0, windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_EXISTING, 0, 0)
	if err != nil {
		return d, false
	}
	defer windows.CloseHandle(h)
	query := func(property byte) []byte {
		in := [12]byte{property}
		var buf [4096]byte
		var n uint32
		if windows.DeviceIoControl(h, 0x2d1400, &in[0], 12, &buf[0], uint32(len(buf)), &n, nil) != nil || n > uint32(len(buf)) {
			return nil
		}
		return buf[:n]
	}
	desc := query(0) // STORAGE_DEVICE_DESCRIPTOR
	if len(desc) < 32 || binary.LittleEndian.Uint32(desc[28:]) != 17 {
		return d, false
	} // BusTypeNvme
	if off := binary.LittleEndian.Uint32(desc[16:]); off > 0 && off < uint32(len(desc)) {
		model, _, _ := strings.Cut(string(desc[off:]), "\x00")
		d.Model = strings.TrimSpace(model)
	}
	var ok bool
	d.TempC, ok = composite(query(52)) // StorageDeviceTemperatureProperty
	return d, ok
}

func composite(buf []byte) (float64, bool) {
	if len(buf) < 24 {
		return 0, false
	}
	count := int(binary.LittleEndian.Uint16(buf[12:]))
	if count > (len(buf)-24)/16 {
		return 0, false
	}
	for i := 0; i < count; i++ {
		entry := buf[24+16*i:]
		if binary.LittleEndian.Uint16(entry) != 0 {
			continue
		}
		t := int16(binary.LittleEndian.Uint16(entry[2:]))
		if t > 0 && t < 150 {
			return float64(t), true
		}
	}
	return 0, false
}
