//go:build windows

package hidwin

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modSetupAPI = windows.NewLazySystemDLL("setupapi.dll")
	modHid      = windows.NewLazySystemDLL("hid.dll")

	procSetupDiGetClassDevsW             = modSetupAPI.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceInterfaces      = modSetupAPI.NewProc("SetupDiEnumDeviceInterfaces")
	procSetupDiGetDeviceInterfaceDetailW = modSetupAPI.NewProc("SetupDiGetDeviceInterfaceDetailW")
	procSetupDiDestroyDeviceInfoList     = modSetupAPI.NewProc("SetupDiDestroyDeviceInfoList")

	procHidDGetHidGuid            = modHid.NewProc("HidD_GetHidGuid")
	procHidDGetAttributes         = modHid.NewProc("HidD_GetAttributes")
	procHidDGetPreparsedData      = modHid.NewProc("HidD_GetPreparsedData")
	procHidDFreePreparsedData     = modHid.NewProc("HidD_FreePreparsedData")
	procHidPGetCaps               = modHid.NewProc("HidP_GetCaps")
	procHidDGetManufacturerString = modHid.NewProc("HidD_GetManufacturerString")
	procHidDGetProductString      = modHid.NewProc("HidD_GetProductString")
	procHidDGetSerialNumberString = modHid.NewProc("HidD_GetSerialNumberString")
	procHidDFlushQueue            = modHid.NewProc("HidD_FlushQueue")
	procHidDGetFeature            = modHid.NewProc("HidD_GetFeature")
	procHidDSetFeature            = modHid.NewProc("HidD_SetFeature")
)

const (
	digcfPresent         = 0x00000002
	digcfDeviceInterface = 0x00000010
	hidpStatusSuccess    = 0x00110000
)

type spDeviceInterfaceData struct {
	cbSize             uint32
	interfaceClassGuid windows.GUID
	flags              uint32
	reserved           uintptr
}

type hiddAttributes struct {
	size          uint32
	vendorID      uint16
	productID     uint16
	versionNumber uint16
}

type hidpCaps struct {
	usage                     uint16
	usagePage                 uint16
	inputReportByteLength     uint16
	outputReportByteLength    uint16
	featureReportByteLength   uint16
	reserved                  [17]uint16
	numberLinkCollectionNodes uint16
	numberInputButtonCaps     uint16
	numberInputValueCaps      uint16
	numberInputDataIndices    uint16
	numberOutputButtonCaps    uint16
	numberOutputValueCaps     uint16
	numberOutputDataIndices   uint16
	numberFeatureButtonCaps   uint16
	numberFeatureValueCaps    uint16
	numberFeatureDataIndices  uint16
}

// DeviceInfo describes an enumerated Windows HID interface.
type DeviceInfo struct {
	Path                    string
	VendorID                uint16
	ProductID               uint16
	VersionNumber           uint16
	UsagePage               uint16
	Usage                   uint16
	InputReportByteLength   uint16
	OutputReportByteLength  uint16
	FeatureReportByteLength uint16
	Manufacturer            string
	Product                 string
	Serial                  string
}

// Device wraps an open Windows HID handle using overlapped I/O so reads/writes support timeouts.
type Device struct {
	mu                      sync.Mutex
	handle                  windows.Handle
	readEvent               windows.Handle
	writeEvent              windows.Handle
	InputReportByteLength   int
	OutputReportByteLength  int
	FeatureReportByteLength int
	Info                    DeviceInfo
	closed                  bool
}

// Enumerate returns all present HID interfaces matching vid/pid (0 acts as a wildcard).
func Enumerate(vid, pid uint16) ([]DeviceInfo, error) {
	var hidGUID windows.GUID
	procHidDGetHidGuid.Call(uintptr(unsafe.Pointer(&hidGUID)))

	devInfoSet, _, err := procSetupDiGetClassDevsW.Call(
		uintptr(unsafe.Pointer(&hidGUID)),
		0,
		0,
		digcfPresent|digcfDeviceInterface,
	)
	if devInfoSet == uintptr(windows.InvalidHandle) {
		return nil, fmt.Errorf("SetupDiGetClassDevsW failed: %w", err)
	}
	defer procSetupDiDestroyDeviceInfoList.Call(devInfoSet)

	var results []DeviceInfo
	for index := uint32(0); ; index++ {
		var ifaceData spDeviceInterfaceData
		ifaceData.cbSize = uint32(unsafe.Sizeof(ifaceData))

		r1, _, callErr := procSetupDiEnumDeviceInterfaces.Call(
			devInfoSet,
			0,
			uintptr(unsafe.Pointer(&hidGUID)),
			uintptr(index),
			uintptr(unsafe.Pointer(&ifaceData)),
		)
		if r1 == 0 {
			if errors.Is(callErr, windows.ERROR_NO_MORE_ITEMS) {
				break
			}
			break
		}

		var requiredSize uint32
		procSetupDiGetDeviceInterfaceDetailW.Call(
			devInfoSet,
			uintptr(unsafe.Pointer(&ifaceData)),
			0,
			0,
			uintptr(unsafe.Pointer(&requiredSize)),
			0,
		)
		if requiredSize <= 4 {
			continue
		}

		buf := make([]byte, requiredSize)
		// On 64-bit Windows, SP_DEVICE_INTERFACE_DETAIL_DATA_W.cbSize is 8 (4 bytes cbSize + 2 bytes WCHAR + 2 bytes struct padding).
		cbSize := uint32(8)
		if unsafe.Sizeof(uintptr(0)) == 4 {
			cbSize = 6
		}
		*(*uint32)(unsafe.Pointer(&buf[0])) = cbSize

		r1, _, _ = procSetupDiGetDeviceInterfaceDetailW.Call(
			devInfoSet,
			uintptr(unsafe.Pointer(&ifaceData)),
			uintptr(unsafe.Pointer(&buf[0])),
			uintptr(requiredSize),
			0,
			0,
		)
		if r1 == 0 {
			continue
		}

		pathSlice := unsafe.Slice((*uint16)(unsafe.Pointer(&buf[4])), (requiredSize-4)/2)
		devPath := windows.UTF16ToString(pathSlice)

		info, ok := inspectPath(devPath, vid, pid)
		if ok {
			results = append(results, info)
		}
	}

	return results, nil
}

func inspectPath(devPath string, filterVID, filterPID uint16) (DeviceInfo, bool) {
	pathPtr, err := windows.UTF16PtrFromString(devPath)
	if err != nil {
		return DeviceInfo{}, false
	}

	// Open with 0 desired access to query metadata without needing exclusive access.
	h, err := windows.CreateFile(
		pathPtr,
		0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		0,
		0,
	)
	if err != nil || h == windows.InvalidHandle {
		return DeviceInfo{}, false
	}
	defer windows.CloseHandle(h)

	var attrs hiddAttributes
	attrs.size = uint32(unsafe.Sizeof(attrs))
	r1, _, _ := procHidDGetAttributes.Call(uintptr(h), uintptr(unsafe.Pointer(&attrs)))
	if r1 == 0 {
		return DeviceInfo{}, false
	}

	if filterVID != 0 && attrs.vendorID != filterVID {
		return DeviceInfo{}, false
	}
	if filterPID != 0 && attrs.productID != filterPID {
		return DeviceInfo{}, false
	}

	info := DeviceInfo{
		Path:          devPath,
		VendorID:      attrs.vendorID,
		ProductID:     attrs.productID,
		VersionNumber: attrs.versionNumber,
		Manufacturer:  queryHIDString(procHidDGetManufacturerString, h),
		Product:       queryHIDString(procHidDGetProductString, h),
		Serial:        queryHIDString(procHidDGetSerialNumberString, h),
	}

	var preparsed uintptr
	r1, _, _ = procHidDGetPreparsedData.Call(uintptr(h), uintptr(unsafe.Pointer(&preparsed)))
	if r1 != 0 && preparsed != 0 {
		defer procHidDFreePreparsedData.Call(preparsed)
		var caps hidpCaps
		status, _, _ := procHidPGetCaps.Call(preparsed, uintptr(unsafe.Pointer(&caps)))
		if uint32(status) == hidpStatusSuccess {
			info.UsagePage = caps.usagePage
			info.Usage = caps.usage
			info.InputReportByteLength = caps.inputReportByteLength
			info.OutputReportByteLength = caps.outputReportByteLength
			info.FeatureReportByteLength = caps.featureReportByteLength
		}
	}

	return info, true
}

func queryHIDString(proc *windows.LazyProc, h windows.Handle) string {
	var buf [128]uint16
	r1, _, _ := proc.Call(uintptr(h), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)*2))
	if r1 == 0 {
		return ""
	}
	return strings.TrimSpace(windows.UTF16ToString(buf[:]))
}

// OpenPath opens a specific HID interface path for overlapped read/write I/O.
func OpenPath(info DeviceInfo) (*Device, error) {
	pathPtr, err := windows.UTF16PtrFromString(info.Path)
	if err != nil {
		return nil, err
	}

	h, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_FLAG_OVERLAPPED,
		0,
	)
	if err != nil {
		return nil, fmt.Errorf("open HID device %s: %w", info.Path, err)
	}

	readEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("create read event: %w", err)
	}
	writeEv, err := windows.CreateEvent(nil, 1, 0, nil)
	if err != nil {
		windows.CloseHandle(readEv)
		windows.CloseHandle(h)
		return nil, fmt.Errorf("create write event: %w", err)
	}

	return &Device{
		handle:                  h,
		readEvent:               readEv,
		writeEvent:              writeEv,
		InputReportByteLength:   int(info.InputReportByteLength),
		OutputReportByteLength:  int(info.OutputReportByteLength),
		FeatureReportByteLength: int(info.FeatureReportByteLength),
		Info:                    info,
	}, nil
}

// Flush discards any queued input reports on the HID handle.
func (d *Device) Flush() {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	procHidDFlushQueue.Call(uintptr(d.handle))
}

// GetFeature reads a HID feature report with the given Report ID and length (including byte 0 = reportID).
func (d *Device) GetFeature(reportID byte, length int) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, errors.New("hid device is closed")
	}
	if length <= 0 {
		length = d.FeatureReportByteLength
	}
	if length <= 0 {
		return nil, errors.New("invalid feature report length")
	}
	buf := make([]byte, length)
	buf[0] = reportID
	r1, _, err := procHidDGetFeature.Call(uintptr(d.handle), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)))
	if r1 == 0 {
		return nil, fmt.Errorf("HidD_GetFeature(0x%02X, %d): %w", reportID, length, err)
	}
	return buf, nil
}

// SetFeature writes a HID feature report (byte 0 must be the Report ID).
func (d *Device) SetFeature(data []byte) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errors.New("hid device is closed")
	}
	if len(data) == 0 {
		return errors.New("empty feature report")
	}
	r1, _, err := procHidDSetFeature.Call(uintptr(d.handle), uintptr(unsafe.Pointer(&data[0])), uintptr(len(data)))
	if r1 == 0 {
		return fmt.Errorf("HidD_SetFeature(0x%02X, %d): %w", data[0], len(data), err)
	}
	return nil
}

// WriteReport sends a HID output report (including leading Report ID byte at index 0).
// If data is shorter than OutputReportByteLength it is zero-padded automatically.
func (d *Device) WriteReport(data []byte, timeout time.Duration) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return errors.New("hid device is closed")
	}

	bufLen := d.OutputReportByteLength
	if bufLen <= 0 {
		bufLen = len(data)
	}
	buf := make([]byte, bufLen)
	copy(buf, data)

	_ = windows.ResetEvent(d.writeEvent)
	ov := windows.Overlapped{HEvent: d.writeEvent}

	var written uint32
	err := windows.WriteFile(d.handle, buf, &written, &ov)
	if err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
		return fmt.Errorf("WriteFile: %w", err)
	}

	waitMs := uint32(timeout.Milliseconds())
	if waitMs == 0 {
		waitMs = 1000
	}
	ev, err := windows.WaitForSingleObject(d.writeEvent, waitMs)
	if err != nil {
		_ = windows.CancelIoEx(d.handle, &ov)
		return fmt.Errorf("wait write: %w", err)
	}
	if ev == uint32(windows.WAIT_TIMEOUT) {
		_ = windows.CancelIoEx(d.handle, &ov)
		return errors.New("HID write timed out")
	}

	if err := windows.GetOverlappedResult(d.handle, &ov, &written, false); err != nil {
		return fmt.Errorf("GetOverlappedResult(write): %w", err)
	}
	return nil
}

// ReadReport reads one HID input report (including leading Report ID byte at index 0).
func (d *Device) ReadReport(timeout time.Duration) ([]byte, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil, errors.New("hid device is closed")
	}

	bufLen := d.InputReportByteLength
	if bufLen <= 0 {
		bufLen = 97
	}
	buf := make([]byte, bufLen)

	_ = windows.ResetEvent(d.readEvent)
	ov := windows.Overlapped{HEvent: d.readEvent}

	var readBytes uint32
	err := windows.ReadFile(d.handle, buf, &readBytes, &ov)
	if err != nil && !errors.Is(err, windows.ERROR_IO_PENDING) {
		return nil, fmt.Errorf("ReadFile: %w", err)
	}

	waitMs := uint32(timeout.Milliseconds())
	if waitMs == 0 {
		waitMs = 1000
	}
	ev, err := windows.WaitForSingleObject(d.readEvent, waitMs)
	if err != nil {
		_ = windows.CancelIoEx(d.handle, &ov)
		return nil, fmt.Errorf("wait read: %w", err)
	}
	if ev == uint32(windows.WAIT_TIMEOUT) {
		_ = windows.CancelIoEx(d.handle, &ov)
		return nil, errors.New("HID read timed out")
	}

	if err := windows.GetOverlappedResult(d.handle, &ov, &readBytes, false); err != nil {
		return nil, fmt.Errorf("GetOverlappedResult(read): %w", err)
	}
	return buf[:readBytes], nil
}

// Close releases the HID handle and synchronization events.
func (d *Device) Close() error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return nil
	}
	d.closed = true
	_ = windows.CloseHandle(d.readEvent)
	_ = windows.CloseHandle(d.writeEvent)
	return windows.CloseHandle(d.handle)
}
