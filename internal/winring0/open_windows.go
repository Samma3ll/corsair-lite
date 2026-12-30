//go:build windows

// Package winring0 opens an already installed driver. It never loads or installs one.
package winring0

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Open verifies the driver interface. The caller owns the returned handle.
func Open() (windows.Handle, error) {
	pathPtr, err := windows.UTF16PtrFromString(`\\.\WinRing0_1_2_0`)
	if err != nil {
		return 0, err
	}
	h, err := windows.CreateFile(
		pathPtr,
		windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE,
		nil,
		windows.OPEN_EXISTING,
		windows.FILE_ATTRIBUTE_NORMAL,
		0,
	)
	if err != nil || h == windows.InvalidHandle {
		return 0, fmt.Errorf("open WinRing0 driver (\\\\.\\WinRing0_1_2_0): %w", err)
	}

	var ver uint32
	var returned uint32
	err = windows.DeviceIoControl(
		h,
		0x9C402000, // IOCTL_OLS_GET_DRIVER_VERSION
		nil, 0,
		(*byte)(unsafe.Pointer(&ver)), uint32(unsafe.Sizeof(ver)),
		&returned,
		nil,
	)
	if err != nil {
		_ = windows.CloseHandle(h)
		return 0, fmt.Errorf("WinRing0 GetDriverVersion failed: %w", err)
	}

	return h, nil
}
