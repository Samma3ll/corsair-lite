//go:build windows

package smbus

import (
	"encoding/binary"
	"errors"
	"fmt"
	"sync"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// WinRing0 IOCTL codes (OpenLibSys OlsIoctl.h, OLS_TYPE = 40000 = 0x9C40).
const (
	ioctlOlsGetDriverVersion = 0x9C402000 // CTL_CODE(40000, 0x800, METHOD_BUFFERED, FILE_ANY_ACCESS)
	ioctlOlsReadIOPortByte   = 0x9C4060CC // CTL_CODE(40000, 0x833, METHOD_BUFFERED, FILE_READ_ACCESS)
	ioctlOlsWriteIOPortByte  = 0x9C40A0D8 // CTL_CODE(40000, 0x836, METHOD_BUFFERED, FILE_WRITE_ACCESS)
)

// AMD PIIX4 SMBus register offsets from base port (typically 0x0B00 and 0x0B20 on X570/AM4/AM5).
const (
	smbHstSts  uint16 = 0
	smbHstCnt  uint16 = 2
	smbHstCmd  uint16 = 3
	smbHstAdd  uint16 = 4
	smbHstDat0 uint16 = 5
	smbHstDat1 uint16 = 6
	smbBlkDat  uint16 = 7

	piix4Quick     byte = 0x00
	piix4Byte      byte = 0x04
	piix4ByteData  byte = 0x08
	piix4WordData  byte = 0x0C
	piix4BlockData byte = 0x14

	smbusWrite byte = 0
	smbusRead  byte = 1

	maxBlockLen = 32
)

var (
	ErrBusy     = errors.New("SMBus busy")
	ErrTimeout  = errors.New("SMBus timeout")
	ErrNoDevice = errors.New("SMBus no response (ENXIO)")
	ErrIO       = errors.New("SMBus bus error (EIO)")
)

// WinRing0 provides safe serialized port I/O access via the installed WinRing0x64 kernel driver.
type WinRing0 struct {
	mu          sync.Mutex
	handle      windows.Handle
	globalMutex windows.Handle
	closed      bool
}

// OpenWinRing0 opens \\.\WinRing0_1_2_0 and validates it responds to GetDriverVersion.
func OpenWinRing0() (*WinRing0, error) {
	pathPtr, err := windows.UTF16PtrFromString(`\\.\WinRing0_1_2_0`)
	if err != nil {
		return nil, err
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
		return nil, fmt.Errorf("open WinRing0 driver (\\\\.\\WinRing0_1_2_0): %w", err)
	}

	var ver uint32
	var returned uint32
	err = windows.DeviceIoControl(
		h,
		ioctlOlsGetDriverVersion,
		nil, 0,
		(*byte)(unsafe.Pointer(&ver)), uint32(unsafe.Sizeof(ver)),
		&returned,
		nil,
	)
	if err != nil {
		_ = windows.CloseHandle(h)
		return nil, fmt.Errorf("WinRing0 GetDriverVersion failed: %w", err)
	}

	// Best-effort acquire handle to the standard Windows cross-app SMBus mutex
	// used by HWiNFO, CPU-Z, OpenRGB, LibreHardwareMonitor, etc.
	var gMutex windows.Handle
	if namePtr, err := windows.UTF16PtrFromString(`Global\Access_SMBUS.HTP.Method`); err == nil {
		if mh, err := windows.CreateMutex(nil, false, namePtr); err == nil {
			gMutex = mh
		} else if mh, err := windows.OpenMutex(windows.SYNCHRONIZE, false, namePtr); err == nil {
			gMutex = mh
		}
	}

	return &WinRing0{
		handle:      h,
		globalMutex: gMutex,
	}, nil
}

// Close closes the WinRing0 device handle and optional global SMBus mutex handle.
func (w *WinRing0) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return nil
	}
	w.closed = true
	if w.globalMutex != 0 {
		_ = windows.CloseHandle(w.globalMutex)
		w.globalMutex = 0
	}
	return windows.CloseHandle(w.handle)
}

func (w *WinRing0) lockBus() func() {
	w.mu.Lock()
	lockedGlobal := false
	if w.globalMutex != 0 {
		ev, err := windows.WaitForSingleObject(w.globalMutex, 1000)
		if err == nil && (ev == windows.WAIT_OBJECT_0 || ev == uint32(windows.WAIT_ABANDONED)) {
			lockedGlobal = true
		}
	}
	return func() {
		if lockedGlobal && w.globalMutex != 0 {
			_ = windows.ReleaseMutex(w.globalMutex)
		}
		w.mu.Unlock()
	}
}

func (w *WinRing0) readIOByteLocked(port uint16) (byte, error) {
	if w.closed {
		return 0, errors.New("WinRing0 closed")
	}
	var inBuf [4]byte
	binary.LittleEndian.PutUint32(inBuf[:], uint32(port))
	var outBuf [4]byte
	var returned uint32
	err := windows.DeviceIoControl(
		w.handle,
		ioctlOlsReadIOPortByte,
		&inBuf[0], uint32(len(inBuf)),
		&outBuf[0], uint32(len(outBuf)),
		&returned,
		nil,
	)
	if err != nil {
		return 0, fmt.Errorf("ReadIOByte(0x%04X): %w", port, err)
	}
	return outBuf[0], nil
}

func (w *WinRing0) writeIOByteLocked(port uint16, val byte) error {
	if w.closed {
		return errors.New("WinRing0 closed")
	}
	// OLS_WRITE_IO_PORT_INPUT: { uint32 PortNumber; byte CharData } = 5 bytes
	var inBuf [5]byte
	binary.LittleEndian.PutUint32(inBuf[0:4], uint32(port))
	inBuf[4] = val
	var returned uint32
	err := windows.DeviceIoControl(
		w.handle,
		ioctlOlsWriteIOPortByte,
		&inBuf[0], uint32(len(inBuf)),
		nil, 0,
		&returned,
		nil,
	)
	if err != nil {
		return fmt.Errorf("WriteIOByte(0x%04X, 0x%02X): %w", port, val, err)
	}
	return nil
}

// PIIX4 represents one AMD/PIIX4 SMBus port bank (e.g. 0x0B00 or 0x0B20).
type PIIX4 struct {
	io   *WinRing0
	base uint16
}

// NewPIIX4 binds an AMD PIIX4 SMBus controller at the given I/O base port (e.g. 0x0B00 or 0x0B20).
func NewPIIX4(io *WinRing0, basePort uint16) *PIIX4 {
	return &PIIX4{io: io, base: basePort}
}

// BasePort returns the I/O base address (e.g. 0x0B00).
func (p *PIIX4) BasePort() uint16 {
	return p.base
}

// ProbeReady checks whether the PIIX4 I/O port bank looks alive (status != 0xFF).
func (p *PIIX4) ProbeReady() bool {
	unlock := p.io.lockBus()
	defer unlock()
	sts, err := p.io.readIOByteLocked(p.base + smbHstSts)
	return err == nil && sts != 0xFF
}

func (p *PIIX4) transactionLocked() error {
	cnt, err := p.io.readIOByteLocked(p.base + smbHstCnt)
	if err != nil {
		return err
	}
	// Start transaction by setting bit 6 (0x40)
	if err := p.io.writeIOByteLocked(p.base+smbHstCnt, cnt|0x40); err != nil {
		return err
	}

	// Poll SMBHSTSTS until INTER (bit 1) is set and HOST_BUSY (bit 0) is clear (temp & 0x03 == 0x02)
	// or an error bit (bits 2..4) appears.
	deadline := time.Now().Add(40 * time.Millisecond)
	var temp byte
	for {
		temp, err = p.io.readIOByteLocked(p.base + smbHstSts)
		if err != nil {
			return err
		}
		if (temp & 0x03) == 0x02 {
			break
		}
		if (temp&0x1C) != 0 && (temp&0x01) == 0 {
			break
		}
		if time.Now().After(deadline) {
			break
		}
	}
	// Final re-read in case of preemption
	temp, err = p.io.readIOByteLocked(p.base + smbHstSts)
	if err != nil {
		return err
	}

	var result error
	if temp&0x01 != 0 {
		result = ErrTimeout
	}
	if temp&0x10 != 0 || temp&0x08 != 0 {
		result = ErrIO
	}
	if temp&0x04 != 0 {
		result = ErrNoDevice
	}

	// Clear status flags by writing back non-zero status
	if cur, err := p.io.readIOByteLocked(p.base + smbHstSts); err == nil && cur != 0 {
		_ = p.io.writeIOByteLocked(p.base+smbHstSts, cur)
	}
	return result
}

func (p *PIIX4) prepareLocked() error {
	sts, err := p.io.readIOByteLocked(p.base + smbHstSts)
	if err != nil {
		return err
	}
	if sts == 0xFF {
		return ErrIO
	}
	if sts != 0x00 {
		if err := p.io.writeIOByteLocked(p.base+smbHstSts, sts); err != nil {
			return err
		}
		sts, err = p.io.readIOByteLocked(p.base + smbHstSts)
		if err != nil {
			return err
		}
		if sts != 0x00 {
			return ErrBusy
		}
	}
	return nil
}

// ReceiveByte executes an SMBus Receive Byte transaction (used to probe presence at addr).
func (p *PIIX4) ReceiveByte(addr uint8) (byte, error) {
	unlock := p.io.lockBus()
	defer unlock()
	if err := p.prepareLocked(); err != nil {
		return 0, err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstAdd, (addr<<1)|smbusRead); err != nil {
		return 0, err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstCnt, piix4Byte&0x1C); err != nil {
		return 0, err
	}
	if err := p.transactionLocked(); err != nil {
		return 0, err
	}
	return p.io.readIOByteLocked(p.base + smbHstDat0)
}

// ReadByteData executes an SMBus Read Byte Data transaction (addr, command).
func (p *PIIX4) ReadByteData(addr, cmd uint8) (byte, error) {
	unlock := p.io.lockBus()
	defer unlock()
	if err := p.prepareLocked(); err != nil {
		return 0, err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstAdd, (addr<<1)|smbusRead); err != nil {
		return 0, err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstCmd, cmd); err != nil {
		return 0, err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstCnt, piix4ByteData&0x1C); err != nil {
		return 0, err
	}
	if err := p.transactionLocked(); err != nil {
		return 0, err
	}
	return p.io.readIOByteLocked(p.base + smbHstDat0)
}

// WriteByteData executes an SMBus Write Byte Data transaction (addr, command, val).
func (p *PIIX4) WriteByteData(addr, cmd, val uint8) error {
	unlock := p.io.lockBus()
	defer unlock()
	if err := p.prepareLocked(); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstAdd, (addr<<1)|smbusWrite); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstCmd, cmd); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstDat0, val); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstCnt, piix4ByteData&0x1C); err != nil {
		return err
	}
	return p.transactionLocked()
}

// WriteWordData executes an SMBus Write Word Data transaction (little-endian word).
func (p *PIIX4) WriteWordData(addr, cmd uint8, val uint16) error {
	unlock := p.io.lockBus()
	defer unlock()
	if err := p.prepareLocked(); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstAdd, (addr<<1)|smbusWrite); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstCmd, cmd); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstDat0, byte(val&0xFF)); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstDat1, byte((val>>8)&0xFF)); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstCnt, piix4WordData&0x1C); err != nil {
		return err
	}
	return p.transactionLocked()
}

// WriteBlockData executes an SMBus Block Write transaction (1..32 bytes).
func (p *PIIX4) WriteBlockData(addr, cmd uint8, data []byte) error {
	if len(data) == 0 || len(data) > maxBlockLen {
		return fmt.Errorf("invalid SMBus block length %d", len(data))
	}
	unlock := p.io.lockBus()
	defer unlock()
	if err := p.prepareLocked(); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstAdd, (addr<<1)|smbusWrite); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstCmd, cmd); err != nil {
		return err
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstDat0, byte(len(data))); err != nil {
		return err
	}
	// Reset internal block data buffer pointer by reading SMBHSTCNT
	if _, err := p.io.readIOByteLocked(p.base + smbHstCnt); err != nil {
		return err
	}
	for _, b := range data {
		if err := p.io.writeIOByteLocked(p.base+smbBlkDat, b); err != nil {
			return err
		}
	}
	if err := p.io.writeIOByteLocked(p.base+smbHstCnt, piix4BlockData&0x1C); err != nil {
		return err
	}
	return p.transactionLocked()
}
