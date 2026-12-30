//go:build windows

package msi

import (
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/Samma3ll/corsair-lite/internal/hidwin"
)

const (
	VendorID uint16 = 0x1462

	// FeaturePacket185Len is the exact byte length of the MSI Mystic Light 185-byte feature report (Report ID 0x52).
	FeaturePacket185Len = 185
	ReportIDSettings    = 0x52

	ModeDisable byte = 0x00
	ModeStatic  byte = 0x01

	// SpeedAndBrightnessFlags: brightness=10 (100%, shifted << 2 => 0x28), speed=0.
	FlagsBrightness100 byte = 10 << 2 // 0x28

	ColorFlagUseCustomColor   byte = 1 << 7 // 0x80
	ColorFlagSyncOnboard      byte = 1 << 0 // 0x01
	defaultHIDTimeout              = 500 * time.Millisecond
)

// Byte offsets inside the 185-byte MSI Mystic Light FeaturePacket_185.
const (
	offJRGB1             = 1
	offJPipe1            = 11
	offJPipe2            = 21
	offJRainbow1         = 31 // 11 bytes (10-byte ZoneData + cycle_or_led_num)
	offJRainbow2         = 42 // 11 bytes (10-byte ZoneData + cycle_or_led_num)
	offJCorsair          = 53 // 11 bytes (CorsairZoneData)
	offJCorsairOuterLL   = 64 // 10 bytes
	offOnboardMaster     = 74 // 10 bytes
	offOnboard1          = 84 // 10 bytes
	offOnboard2          = 94
	offOnboard3          = 104
	offOnboard4          = 114
	offOnboard5          = 124
	offOnboard6          = 134
	offOnboard7          = 144
	offOnboard8          = 154
	offOnboard9          = 164
	offJRGB2             = 174
	offSaveData          = 184
)

// RGB represents an 8-bit RGB color.
type RGB struct {
	R, G, B uint8
}

// Snapshot is an immutable view of the MSI motherboard Mystic Light controller state.
type Snapshot struct {
	Connected bool
	Product   string
	ProductID uint16
	Firmware  string
	Zones     []string
	LastError string
}

// boardInfo maps known MSI 185-byte PIDs to friendly names & onboard LED counts.
type boardInfo struct {
	name        string
	onboardLEDs int
	zones       []string
}

var knownBoards = map[uint16]boardInfo{
	0x7B93: {name: "MSI MPG X570 GAMING PRO CARBON WIFI", onboardLEDs: 6, zones: []string{"Onboard", "Pipe 1", "JRGB1", "JRAINBOW1", "JRAINBOW2", "JCORSAIR"}},
	0x7C34: {name: "MSI MEG X570 GODLIKE", onboardLEDs: 0, zones: []string{"Pipe 1", "Pipe 2", "JRGB1", "JRAINBOW1", "JRAINBOW2", "JCORSAIR"}},
	0x7C35: {name: "MSI MEG X570 ACE", onboardLEDs: 0, zones: []string{"Pipe 1", "JRGB1", "JRAINBOW1", "JRAINBOW2", "JCORSAIR"}},
	0x7C36: {name: "MSI PRESTIGE X570 CREATION (MS-7C36)", onboardLEDs: 6, zones: []string{"Onboard", "Pipe 1", "JRGB1", "JRAINBOW1", "JRAINBOW2", "JCORSAIR"}},
	0x7C37: {name: "MSI MPG X570 GAMING PLUS", onboardLEDs: 6, zones: []string{"Onboard", "JRGB1", "JRGB2", "JRAINBOW1", "JRAINBOW2"}},
	0x7C56: {name: "MSI MPG B550 GAMING PLUS", onboardLEDs: 6, zones: []string{"Onboard", "JRGB1", "JRAINBOW1", "JRAINBOW2"}},
	0x7C84: {name: "MSI MAG X570 TOMAHAWK WIFI", onboardLEDs: 6, zones: []string{"Onboard", "JRGB1", "JRGB2", "JRAINBOW1", "JRAINBOW2"}},
	0x7C90: {name: "MSI MPG B550 GAMING CARBON WIFI", onboardLEDs: 6, zones: []string{"Onboard", "Pipe 1", "JRGB1", "JRAINBOW1", "JRAINBOW2", "JCORSAIR"}},
	0x7C91: {name: "MSI MAG B550 TOMAHAWK", onboardLEDs: 6, zones: []string{"Onboard", "JRGB1", "JRGB2", "JRAINBOW1", "JRAINBOW2"}},
}

// Controller manages serialized access to an MSI Mystic Light 185-byte USB HID motherboard controller.
type Controller struct {
	mu          sync.Mutex
	dev         *hidwin.Device
	product     string
	productID   uint16
	firmware    string
	onboardLEDs int
	zones       []string
	basePacket  [FeaturePacket185Len]byte
	closed      bool
}

// FindAndOpen discovers an MSI Mystic Light 185-byte HID controller (VID 0x1462) and initializes it.
func FindAndOpen() (*Controller, error) {
	infos, err := hidwin.Enumerate(VendorID, 0)
	if err != nil {
		return nil, fmt.Errorf("enumerate MSI HID: %w", err)
	}
	if len(infos) == 0 {
		return nil, errors.New("no MSI Mystic Light HID device found (VID 0x1462)")
	}

	var lastErr error
	for _, info := range infos {
		if info.FeatureReportByteLength < FeaturePacket185Len {
			continue
		}
		dev, err := hidwin.OpenPath(info)
		if err != nil {
			lastErr = err
			continue
		}

		pkt, err := dev.GetFeature(ReportIDSettings, FeaturePacket185Len)
		if err != nil || len(pkt) != FeaturePacket185Len || pkt[0] != ReportIDSettings {
			_ = dev.Close()
			if err != nil {
				lastErr = err
			}
			continue
		}

		c := &Controller{
			dev:         dev,
			productID:   info.ProductID,
			onboardLEDs: 6,
			zones:       []string{"Onboard", "Pipe 1", "JRGB1", "JRGB2", "JRAINBOW1", "JRAINBOW2"},
		}
		copy(c.basePacket[:], pkt)
		c.basePacket[offSaveData] = 0

		if b, ok := knownBoards[info.ProductID]; ok {
			c.product = b.name
			c.onboardLEDs = b.onboardLEDs
			c.zones = append([]string(nil), b.zones...)
		} else if info.Product != "" {
			c.product = fmt.Sprintf("%s (MS-%04X)", info.Product, info.ProductID)
		} else {
			c.product = fmt.Sprintf("MSI Mystic Light (MS-%04X)", info.ProductID)
		}

		c.readFirmwareLocked()
		return c, nil
	}

	if lastErr != nil {
		return nil, fmt.Errorf("open MSI Mystic Light HID: %w", lastErr)
	}
	return nil, errors.New("no compatible MSI Mystic Light 185-byte HID controller found")
}

func (c *Controller) readFirmwareLocked() {
	if c.dev.OutputReportByteLength < 64 || c.dev.InputReportByteLength < 64 {
		return
	}
	c.dev.Flush()

	readVer := func(cmd byte) (string, bool) {
		req := make([]byte, 64)
		req[0] = 0x01
		req[1] = cmd
		for i := 2; i < len(req); i++ {
			req[i] = 0xCC
		}
		if err := c.dev.WriteReport(req, defaultHIDTimeout); err != nil {
			return "", false
		}
		resp, err := c.dev.ReadReport(defaultHIDTimeout)
		if err != nil || len(resp) < 3 {
			return "", false
		}
		v := resp[2]
		return fmt.Sprintf("%d.%d", v>>4, v&0x0F), true
	}

	ap, ok1 := readVer(0xB0)
	ld, ok2 := readVer(0xB6)
	if ok1 && ok2 {
		c.firmware = fmt.Sprintf("AP %s / LD %s", ap, ld)
	} else if ok1 {
		c.firmware = "AP " + ap
	}
}

// Snapshot returns the controller's current metadata.
func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	z := make([]string, len(c.zones))
	copy(z, c.zones)
	return Snapshot{
		Connected: !c.closed,
		Product:   c.product,
		ProductID: c.productID,
		Firmware:  c.firmware,
		Zones:     z,
	}
}

// BuildSolidPacket constructs the 185-byte feature report setting all zones to a uniform static color.
// When off is true (or r==g==b==0), zones are turned off cleanly while keeping save_data = 0 (no flash wear).
func BuildSolidPacket(base [FeaturePacket185Len]byte, col RGB, off bool) [FeaturePacket185Len]byte {
	pkt := base
	pkt[0] = ReportIDSettings
	pkt[offSaveData] = 0

	effect := ModeStatic
	if off || (col.R == 0 && col.G == 0 && col.B == 0) {
		col = RGB{}
		effect = ModeStatic // Black static keeps smooth transitions without flicker
	}

	writeZone := func(offset int, flags byte) {
		pkt[offset+0] = effect
		pkt[offset+1] = col.R
		pkt[offset+2] = col.G
		pkt[offset+3] = col.B
		pkt[offset+4] = FlagsBrightness100
		pkt[offset+5] = col.R
		pkt[offset+6] = col.G
		pkt[offset+7] = col.B
		pkt[offset+8] = flags
		pkt[offset+9] = 0x00
	}

	writeZone(offJRGB1, ColorFlagUseCustomColor)
	writeZone(offJPipe1, ColorFlagUseCustomColor)
	writeZone(offJPipe2, ColorFlagUseCustomColor)
	writeZone(offJRainbow1, ColorFlagUseCustomColor)
	writeZone(offJRainbow2, ColorFlagUseCustomColor)
	writeZone(offJRGB2, ColorFlagUseCustomColor)

	// Corsair header preserves quantity/individual bytes (offsets 58..63)
	pkt[offJCorsair+0] = effect
	pkt[offJCorsair+1] = col.R
	pkt[offJCorsair+2] = col.G
	pkt[offJCorsair+3] = col.B
	pkt[offJCorsair+4] = FlagsBrightness100

	// Onboard master + individual onboard LEDs 1..9
	writeZone(offOnboardMaster, ColorFlagUseCustomColor|ColorFlagSyncOnboard)
	for off := offOnboard1; off <= offOnboard9; off += 10 {
		writeZone(off, ColorFlagUseCustomColor)
	}

	return pkt
}

// BuildGradientPacket constructs a 185-byte feature report where individual motherboard zones
// receive distinct RGB samples (ideal for smooth Rainbow waves across the motherboard).
func BuildGradientPacket(base [FeaturePacket185Len]byte, colors []RGB) [FeaturePacket185Len]byte {
	if len(colors) == 0 {
		return BuildSolidPacket(base, RGB{}, true)
	}
	pick := func(idx int) RGB {
		return colors[idx%len(colors)]
	}

	pkt := BuildSolidPacket(base, pick(0), false)

	writeZoneColor := func(offset int, col RGB, flags byte) {
		pkt[offset+0] = ModeStatic
		pkt[offset+1] = col.R
		pkt[offset+2] = col.G
		pkt[offset+3] = col.B
		pkt[offset+4] = FlagsBrightness100
		pkt[offset+5] = col.R
		pkt[offset+6] = col.G
		pkt[offset+7] = col.B
		pkt[offset+8] = flags
		pkt[offset+9] = 0x00
	}

	// Disable master-to-subzone lock on onboard_led so onboard LEDs 1..6 can display distinct colors.
	writeZoneColor(offOnboardMaster, pick(0), ColorFlagUseCustomColor)
	for i := 0; i < 6; i++ {
		writeZoneColor(offOnboard1+i*10, pick(i), ColorFlagUseCustomColor)
	}
	writeZoneColor(offJPipe1, pick(2), ColorFlagUseCustomColor)
	writeZoneColor(offJPipe2, pick(3), ColorFlagUseCustomColor)
	writeZoneColor(offJRGB1, pick(1), ColorFlagUseCustomColor)
	writeZoneColor(offJRGB2, pick(4), ColorFlagUseCustomColor)
	writeZoneColor(offJRainbow1, pick(2), ColorFlagUseCustomColor)
	writeZoneColor(offJRainbow2, pick(5), ColorFlagUseCustomColor)

	return pkt
}

// SetSolidColor applies a uniform RGB color to all motherboard zones without writing flash.
func (c *Controller) SetSolidColor(col RGB, off bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("MSI controller closed")
	}
	pkt := BuildSolidPacket(c.basePacket, col, off)
	return c.dev.SetFeature(pkt[:])
}

// SetGradientColors applies per-zone colors across onboard LEDs and headers without writing flash.
func (c *Controller) SetGradientColors(colors []RGB) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("MSI controller closed")
	}
	pkt := BuildGradientPacket(c.basePacket, colors)
	return c.dev.SetFeature(pkt[:])
}

// Close releases the HID handle.
func (c *Controller) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	c.closed = true
	return c.dev.Close()
}
