//go:build windows

package eneram

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Samma3ll/corsair-lite/internal/smbus"
)

// ENE SMBus internal 16-bit register map (matching OpenRGB ENESMBusController).
const (
	regDeviceName    uint16 = 0x1000 // 16-byte ASCII model string (e.g. "AUDA0-E6K5-0101", "DIMM_LED-0102")
	regMicronCheck   uint16 = 0x1030 // Skip if "Micron"
	regConfigTable   uint16 = 0x1C00 // 64-byte config table; byte 0x02 = LED count
	regColorsDirect  uint16 = 0x8000 // Gen 1 direct RGB buffer (R, B, G per LED)
	regColorsDirect2 uint16 = 0x8100 // Gen 2 direct RGB buffer (R, B, G per LED)
	regDirect        uint16 = 0x8020 // 0x01 = Direct mode, 0x00 = Hardware effect mode
	regApply         uint16 = 0x80A0 // 0x01 = Apply changes (volatile), 0xAA = Save to flash
	regSlotIndex     uint16 = 0x80F8 // Unmapped RAM slot index (at address 0x77)
	regI2CAddress    uint16 = 0x80F9 // Remapped 8-bit I2C address (addr << 1)

	applyVal byte = 0x01

	cfgLEDCountOffset = 0x02
)

// Standard AMD X570/AM4/AM5 PIIX4 SMBus base ports.
var piix4Ports = []uint16{0x0B00, 0x0B20}

// Standard ENE DRAM SMBus 7-bit address candidates (exact list from OpenRGB ENESMBusControllerDetect).
// Vendor tools like MSI Mystic Light and ASUS Aura remap DIMMs into these addresses.
var eneDRAMAddresses = []uint8{
	0x70, 0x71, 0x72, 0x73, 0x74, 0x75, 0x76, 0x77,
	0x4F, 0x66, 0x67, 0x39, 0x3A, 0x3B, 0x3C, 0x3D,
}

// RGB represents an 8-bit RGB color.
type RGB struct {
	R, G, B uint8
}

// StickInfo describes one detected ENE RGB RAM stick.
type StickInfo struct {
	BusPort   uint16
	Address   uint8
	Version   string
	LEDCount  int
	DirectReg uint16
}

// Snapshot is an immutable summary of detected ENE DRAM RGB controllers.
type Snapshot struct {
	Connected bool
	Sticks    []StickInfo
	TotalLEDs int
	LastError string
}

type stickHandle struct {
	info      StickInfo
	bus       *smbus.PIIX4
	directSet bool
}

// Controller manages all detected ENE SMBus RGB RAM modules over AMD PIIX4 SMBus.
type Controller struct {
	mu     sync.Mutex
	io     *smbus.WinRing0
	sticks []stickHandle
	closed bool
}

// FindAndOpen opens WinRing0x64, scans AMD PIIX4 SMBus banks for ENE DRAM RGB modules, and returns a Controller.
func FindAndOpen() (*Controller, error) {
	io, err := smbus.OpenWinRing0()
	if err != nil {
		return nil, err
	}

	var sticks []stickHandle
	for _, port := range piix4Ports {
		bus := smbus.NewPIIX4(io, port)
		if !bus.ProbeReady() {
			continue
		}

		// Remap any unmapped ENE DIMMs sitting at default address 0x77, matching OpenRGB.
		remapDefaultENESticks(bus)

		for _, addr := range eneDRAMAddresses {
			info, ok := probeENEStick(bus, addr)
			if ok {
				sticks = append(sticks, stickHandle{
					info: info,
					bus:  bus,
				})
			}
			time.Sleep(1 * time.Millisecond)
		}
	}

	if len(sticks) == 0 {
		_ = io.Close()
		return nil, errors.New("no ENE RGB RAM modules detected on AMD SMBus (0x0B00/0x0B20)")
	}

	return &Controller{
		io:     io,
		sticks: sticks,
	}, nil
}

func remapDefaultENESticks(bus *smbus.PIIX4) {
	addrIdx := -1
	for slot := uint8(0); slot < 8; slot++ {
		if _, err := bus.ReceiveByte(0x77); err != nil {
			break
		}
		var target uint8
		foundFree := false
		for {
			addrIdx++
			if addrIdx >= len(eneDRAMAddresses) {
				break
			}
			cand := eneDRAMAddresses[addrIdx]
			if cand == 0x77 {
				continue
			}
			if _, err := bus.ReceiveByte(cand); err != nil {
				target = cand
				foundFree = true
				break
			}
		}
		if !foundFree {
			break
		}
		_ = eneRegWrite(bus, 0x77, regSlotIndex, slot)
		_ = eneRegWrite(bus, 0x77, regI2CAddress, target<<1)
		time.Sleep(2 * time.Millisecond)
	}
}

func probeENEStick(bus *smbus.PIIX4, addr uint8) (StickInfo, bool) {
	// Step 1: check if anything ACKs at addr
	if _, err := bus.ReceiveByte(addr); err != nil {
		if _, err2 := bus.ReadByteData(addr, 0x00); err2 != nil {
			return StickInfo{}, false
		}
	}

	// Step 2: verify ENE signature registers 0xA0..0xAF == 0x00..0x0F
	for i := uint8(0xA0); i < 0xB0; i++ {
		val, err := bus.ReadByteData(addr, i)
		if err != nil || val != (i-0xA0) {
			return StickInfo{}, false
		}
	}

	// Step 3: skip Crucial/Micron devices that share the 0xA0..0xAF signature
	var micronBuf [6]byte
	for i := 0; i < len(micronBuf); i++ {
		b, err := eneRegRead(bus, addr, regMicronCheck+uint16(i))
		if err != nil {
			return StickInfo{}, false
		}
		micronBuf[i] = b
	}
	if string(micronBuf[:]) == "Micron" {
		return StickInfo{}, false
	}

	// Step 4: read 16-byte ENE device version string at 0x1000
	var verBuf [16]byte
	for i := 0; i < 16; i++ {
		b, err := eneRegRead(bus, addr, regDeviceName+uint16(i))
		if err != nil {
			return StickInfo{}, false
		}
		if b == 0 {
			break
		}
		verBuf[i] = b
	}
	version := strings.TrimRight(string(verBuf[:]), "\x00 ")

	directReg, known := ClassifyDRAMVersion(version)
	if !known {
		return StickInfo{}, false
	}

	// Step 5: read LED count from config table byte 0x1C02
	ledCountByte, err := eneRegRead(bus, addr, regConfigTable+cfgLEDCountOffset)
	if err != nil || ledCountByte == 0 || ledCountByte > 16 {
		return StickInfo{}, false
	}

	return StickInfo{
		BusPort:   bus.BasePort(),
		Address:   addr,
		Version:   version,
		LEDCount:  int(ledCountByte),
		DirectReg: directReg,
	}, true
}

// ClassifyDRAMVersion returns the ENE direct color base register for known ENE DRAM controller versions.
func ClassifyDRAMVersion(version string) (uint16, bool) {
	switch version {
	case "DIMM_LED-0102", "DIMM_LED-0103":
		return regColorsDirect, true
	case "AUDA0-E6K5-0101":
		return regColorsDirect2, true
	default:
		return 0, false
	}
}

// EncodeENEColors encodes RGB pixels into ENE's native R, B, G byte order.
func EncodeENEColors(pixels []RGB, ledCount int) []byte {
	out := make([]byte, ledCount*3)
	for i := 0; i < ledCount && i < len(pixels); i++ {
		out[i*3+0] = pixels[i].R
		out[i*3+1] = pixels[i].B
		out[i*3+2] = pixels[i].G
	}
	return out
}

func swap16(reg uint16) uint16 {
	return ((reg << 8) & 0xFF00) | ((reg >> 8) & 0x00FF)
}

func eneRegRead(bus *smbus.PIIX4, addr uint8, reg uint16) (byte, error) {
	if err := bus.WriteWordData(addr, 0x00, swap16(reg)); err != nil {
		return 0, err
	}
	return bus.ReadByteData(addr, 0x81)
}

func eneRegWrite(bus *smbus.PIIX4, addr uint8, reg uint16, val byte) error {
	if err := bus.WriteWordData(addr, 0x00, swap16(reg)); err != nil {
		return err
	}
	return bus.WriteByteData(addr, 0x01, val)
}

func eneRegWriteBlock(bus *smbus.PIIX4, addr uint8, reg uint16, data []byte) error {
	if err := bus.WriteWordData(addr, 0x00, swap16(reg)); err != nil {
		return err
	}
	if err := bus.WriteBlockData(addr, 0x03, data); err != nil {
		// Fall back to byte writes if block write fails, matching OpenRGB
		for _, b := range data {
			if bErr := bus.WriteByteData(addr, 0x01, b); bErr != nil {
				return bErr
			}
		}
	}
	return nil
}

// Snapshot returns an immutable view of all detected RAM sticks.
func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	sticks := make([]StickInfo, len(c.sticks))
	total := 0
	for i, s := range c.sticks {
		sticks[i] = s.info
		total += s.info.LEDCount
	}
	return Snapshot{
		Connected: !c.closed && len(c.sticks) > 0,
		Sticks:    sticks,
		TotalLEDs: total,
	}
}

// WriteFrame writes per-LED colors across all detected RAM sticks (concatenated stick 0 LEDs, stick 1 LEDs, ...).
// If pixels has fewer entries than a stick's LED count, the last pixel (or black) is repeated.
func (c *Controller) WriteFrame(pixels []RGB) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("ENE RAM controller closed")
	}

	offset := 0
	var firstErr error
	for idx := range c.sticks {
		st := &c.sticks[idx]
		if !st.directSet {
			if err := eneRegWrite(st.bus, st.info.Address, regDirect, 0x01); err != nil && firstErr == nil {
				firstErr = err
				continue
			}
			if err := eneRegWrite(st.bus, st.info.Address, regApply, applyVal); err != nil && firstErr == nil {
				firstErr = err
				continue
			}
			st.directSet = true
		}

		stickPixels := make([]RGB, st.info.LEDCount)
		for i := 0; i < st.info.LEDCount; i++ {
			if offset+i < len(pixels) {
				stickPixels[i] = pixels[offset+i]
			} else if len(pixels) > 0 {
				stickPixels[i] = pixels[len(pixels)-1]
			}
		}
		offset += st.info.LEDCount

		buf := EncodeENEColors(stickPixels, st.info.LEDCount)
		// Send in 3-byte chunks (matching OpenRGB ENESMBusInterface_i2c_smbus::GetMaxBlock() == 3)
		for pos := 0; pos < len(buf); pos += 3 {
			end := pos + 3
			if end > len(buf) {
				end = len(buf)
			}
			if err := eneRegWriteBlock(st.bus, st.info.Address, st.info.DirectReg+uint16(pos), buf[pos:end]); err != nil {
				if firstErr == nil {
					firstErr = fmt.Errorf("stick 0x%02X write LED %d: %w", st.info.Address, pos/3, err)
				}
				break
			}
		}
	}
	return firstErr
}

// Close closes the underlying WinRing0 handle.
func (c *Controller) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return c.io.Close()
}
