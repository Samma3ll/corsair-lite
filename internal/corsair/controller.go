//go:build windows

package corsair

import (
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/Samma3ll/corsair-lite/internal/hidwin"
)

const (
	VendorID           uint16 = 0x1B1C
	PIDCommanderCore   uint16 = 0x0C1C
	PIDCommanderCoreXT uint16 = 0x0C2A
	PIDCommanderCoreST uint16 = 0x0C32
	MinSafePumpDuty    uint8  = 50
	defaultHIDTimeout         = 1000 * time.Millisecond
)

var (
	cmdOpenEndpoint      = []byte{0x0d, 0x01}
	cmdOpenColorEndpoint = []byte{0x0d, 0x00}
	cmdCloseEndpoint     = []byte{0x05, 0x01, 0x01}
	cmdCloseColorEp      = []byte{0x05, 0x01, 0x00}
	cmdGetFirmware       = []byte{0x02, 0x13}
	cmdGetPumpVersion    = []byte{0x02, 0x57}
	cmdGetRadiatorType   = []byte{0x02, 0x58}
	cmdSoftwareMode      = []byte{0x01, 0x03, 0x00, 0x02}
	cmdHardwareMode      = []byte{0x01, 0x03, 0x00, 0x01}
	cmdWrite             = []byte{0x06, 0x01}
	cmdWriteColor        = []byte{0x06, 0x00}
	cmdWriteColorMore    = []byte{0x07, 0x00}
	cmdRead              = []byte{0x08, 0x01}
	cmdSetLedPorts       = []byte{0x1e}

	modeGetLeds         = []byte{0x20}
	modeGetSpeeds       = []byte{0x17}
	modeSetSpeed        = []byte{0x18}
	modeGetTemperatures = []byte{0x21}
	modeGetFans         = []byte{0x1a}
	modeSetColor        = []byte{0x22}

	dataTypeSetSpeed = []byte{0x07, 0x00}
	dataTypeSetColor = []byte{0x12, 0x00}
)

type aioEntry struct {
	name         string
	pumpVersion  int
	radiatorSize int
}

var knownAIOs = []aioEntry{
	{name: "H100i ELITE CAPELLIX", pumpVersion: 1, radiatorSize: 240},
	{name: "H100i ELITE CAPELLIX", pumpVersion: 2, radiatorSize: 240},
	{name: "H100i ELITE CAPELLIX", pumpVersion: 3, radiatorSize: 240},
	{name: "H100i ELITE CAPELLIX XT", pumpVersion: 5, radiatorSize: 240},
	{name: "H100i ELITE CAPELLIX XT", pumpVersion: 6, radiatorSize: 240},
	{name: "H115i ELITE CAPELLIX", pumpVersion: 1, radiatorSize: 280},
	{name: "H115i ELITE CAPELLIX XT", pumpVersion: 5, radiatorSize: 280},
	{name: "H150i ELITE CAPELLIX", pumpVersion: 1, radiatorSize: 360},
	{name: "H150i ELITE CAPELLIX", pumpVersion: 2, radiatorSize: 360},
	{name: "H150i ELITE CAPELLIX", pumpVersion: 3, radiatorSize: 360},
	{name: "H150i ELITE CAPELLIX XT", pumpVersion: 5, radiatorSize: 360},
	{name: "H150i ELITE CAPELLIX XT", pumpVersion: 6, radiatorSize: 360},
	{name: "H170i ELITE CAPELLIX", pumpVersion: 1, radiatorSize: 420},
	{name: "H170i ELITE CAPELLIX", pumpVersion: 3, radiatorSize: 420},
	{name: "H170i ELITE CAPELLIX XT", pumpVersion: 5, radiatorSize: 420},
}

// FanChannel describes one pump or fan header on the Commander CORE.
type FanChannel struct {
	Index     int
	Name      string
	IsPump    bool
	Connected bool
	RPM       int
	TargetPct uint8
}

// LEDChannel describes one RGB header (channel 0 = AIO pump cap, 1..6 = RGB fan ports).
type LEDChannel struct {
	Index     int
	Name      string
	Connected bool
	LEDCount  int
	Command   byte
}

// RGB represents an 8-bit RGB color.
type RGB struct {
	R, G, B uint8
}

// Snapshot is an immutable point-in-time view of hardware telemetry.
type Snapshot struct {
	Connected    bool
	Product      string
	AIOType      string
	Firmware     string
	Serial       string
	CoolantTempC float64
	HasCoolant   bool
	ProbeTempC   float64
	HasProbe     bool
	Fans         []FanChannel
	LEDs         []LEDChannel
	TotalLEDs    int
	LastUpdated  time.Time
	LastError    string
}

// FanSlot maps a hardware channel to a manual duty setting. CORE XT has
// no pump on channel zero, so its first fan starts at zero.
func (s Snapshot) FanSlot(index int) int {
	if len(s.Fans) > 0 && s.Fans[0].IsPump {
		index--
	}
	return index
}

// Controller owns exclusive serialized access to a Corsair Commander CORE USB HID device.
type Controller struct {
	mu           sync.Mutex
	dev          *hidwin.Device
	reportLen    int
	maxChunkSize int
	hasPump      bool

	Product  string
	AIOType  string
	Firmware string
	Serial   string

	fans         []FanChannel
	leds         []LEDChannel
	totalLEDs    int
	coolantTempC float64
	hasCoolant   bool
	probeTempC   float64
	hasProbe     bool
	colorReady   bool
	closed       bool
}

// FindAndOpen locates a Corsair Commander CORE (0x0C1C / 0x0C32 / 0x0C2A) and initializes it.
func FindAndOpen() (*Controller, error) {
	infos, err := hidwin.Enumerate(VendorID, 0)
	if err != nil {
		return nil, fmt.Errorf("enumerate HID: %w", err)
	}

	var chosen *hidwin.DeviceInfo
	for i := range infos {
		info := infos[i]
		if info.ProductID != PIDCommanderCore && info.ProductID != PIDCommanderCoreST && info.ProductID != PIDCommanderCoreXT {
			continue
		}
		// Commander CORE exposes MI_00 (control/RGB, 97-byte or 65-byte report) and MI_01.
		// Prefer MI_00 with report length >= 65.
		pathLower := strings.ToLower(info.Path)
		if strings.Contains(pathLower, "mi_00") && info.OutputReportByteLength >= 65 {
			chosen = &info
			break
		}
		if chosen == nil && info.OutputReportByteLength >= 65 {
			c := info
			chosen = &c
		}
	}

	if chosen == nil {
		return nil, errors.New("no Corsair Commander CORE found (VID 0x1B1C, PID 0x0C1C/0x0C32/0x0C2A)")
	}

	dev, err := hidwin.OpenPath(*chosen)
	if err != nil {
		return nil, fmt.Errorf("open Commander CORE: %w", err)
	}

	reportLen := dev.OutputReportByteLength - 1
	if reportLen <= 0 {
		if chosen.ProductID == PIDCommanderCore {
			reportLen = 96
		} else {
			reportLen = 64
		}
	}

	c := &Controller{
		dev:          dev,
		reportLen:    reportLen,
		maxChunkSize: reportLen - 3, // 0x08 + 2-byte command header
		hasPump:      chosen.ProductID != PIDCommanderCoreXT,
		Product:      chosen.Product,
		Serial:       chosen.Serial,
	}
	if c.Product == "" {
		c.Product = "Corsair Commander CORE"
	}

	if err := c.initialize(); err != nil {
		_ = dev.Close()
		return nil, err
	}
	return c, nil
}

func (c *Controller) initialize() error {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.dev.Flush()

	// Query firmware version
	fw, err := c.transferLocked(cmdGetFirmware, nil)
	if err != nil {
		return fmt.Errorf("get firmware: %w", err)
	}
	if len(fw) >= 7 {
		v1, v2, v3 := int(fw[3]), int(fw[4]), int(binary.LittleEndian.Uint16(fw[5:7]))
		c.Firmware = fmt.Sprintf("%d.%d.%d", v1, v2, v3)
	}

	// Switch to Software Mode so we can read/write telemetry, speeds, and direct RGB
	if _, err := c.transferLocked(cmdSoftwareMode, nil); err != nil {
		return fmt.Errorf("enter software mode: %w", err)
	}

	// Detect AIO model (pump version + radiator size)
	c.detectAIOLocked()

	// Initialize LED port detection
	for i := 0; i <= 6; i++ {
		_, _ = c.transferLocked([]byte{0x14, byte(i), 0x01}, nil)
	}
	time.Sleep(250 * time.Millisecond)

	// Discover connected LED devices
	if err := c.discoverLEDsLocked(); err != nil {
		return fmt.Errorf("discover LEDs: %w", err)
	}

	// Configure LED ports based on detected LED devices
	c.configureLEDPortsLocked()

	// Discover connected fan/pump channels
	if err := c.discoverFansLocked(); err != nil {
		return fmt.Errorf("discover fans: %w", err)
	}

	// Initial telemetry poll
	_ = c.pollTelemetryLocked()

	// Open the dedicated color endpoint (channel 0x00) for streaming RGB
	if err := c.openColorEndpointLocked(); err != nil {
		return fmt.Errorf("open color endpoint: %w", err)
	}

	return nil
}

func (c *Controller) detectAIOLocked() {
	if !c.hasPump {
		c.AIOType = "Commander CORE XT"
		return
	}
	pvResp, err1 := c.transferLocked(cmdGetPumpVersion, nil)
	radResp, err2 := c.transferLocked(cmdGetRadiatorType, nil)
	if err1 != nil || err2 != nil || len(pvResp) < 4 || len(radResp) < 5 {
		c.AIOType = "Corsair Elite AIO"
		return
	}
	pv := int(pvResp[3])
	rad := int(binary.LittleEndian.Uint16(radResp[3:5]))
	for _, entry := range knownAIOs {
		if entry.pumpVersion == pv && entry.radiatorSize == rad {
			c.AIOType = entry.name
			return
		}
	}
	c.AIOType = fmt.Sprintf("Corsair AIO (%dmm, v%d)", rad, pv)
}

func (c *Controller) discoverLEDsLocked() error {
	resp, err := c.readEndpointLocked(modeGetLeds)
	if err != nil {
		return err
	}
	if len(resp) < 6+7*4 {
		return fmt.Errorf("LED response too short (%d bytes)", len(resp))
	}

	ld := resp[6:]
	c.leds = make([]LEDChannel, 0, 7)
	c.totalLEDs = 0

	for i := 0; i < 7; i++ {
		off := i * 4
		connected := ld[off] == 2
		numLEDs := int(binary.LittleEndian.Uint16(ld[off+2 : off+4]))

		ch := LEDChannel{
			Index:     i,
			Connected: connected && numLEDs > 0,
		}
		if i == 0 && c.hasPump {
			ch.Name = "AIO Pump Cap"
		} else {
			ch.Name = fmt.Sprintf("RGB Port %d", i)
		}

		if ch.Connected {
			ch.LEDCount = numLEDs
			ch.Command, ch.Name = classifyLEDDevice(i, c.hasPump, numLEDs)
			c.totalLEDs += numLEDs
		}
		c.leds = append(c.leds, ch)
	}
	return nil
}

func classifyLEDDevice(index int, hasPump bool, numLEDs int) (byte, string) {
	if index == 0 && hasPump {
		return 0x08, fmt.Sprintf("AIO Pump (%d LEDs)", numLEDs)
	}
	switch numLEDs {
	case 4:
		return 0x03, fmt.Sprintf("Port %d - ML PRO RGB (4 LEDs)", index)
	case 8:
		return 0x05, fmt.Sprintf("Port %d - 8-LED Fan (8 LEDs)", index)
	case 10:
		return 0x01, fmt.Sprintf("Port %d - RGB Strip (10 LEDs)", index)
	case 12:
		return 0x04, fmt.Sprintf("Port %d - HD RGB Fan (12 LEDs)", index)
	case 16:
		return 0x02, fmt.Sprintf("Port %d - LL RGB Fan (16 LEDs)", index)
	case 21, 24, 29, 33:
		return 0x08, fmt.Sprintf("Port %d - Pump/Cap (%d LEDs)", index, numLEDs)
	case 34:
		return 0x06, fmt.Sprintf("Port %d - QL RGB Fan (34 LEDs)", index)
	default:
		return 0x05, fmt.Sprintf("Port %d - Corsair RGB (%d LEDs)", index, numLEDs)
	}
}

func (c *Controller) configureLEDPortsLocked() {
	buf := []byte{0x0d, 0x00, 0x07}
	for i := 0; i <= 6; i++ {
		if i < len(c.leds) && c.leds[i].Connected && c.leds[i].LEDCount > 0 {
			buf = append(buf, 0x01, c.leds[i].Command)
		} else {
			buf = append(buf, 0x00)
		}
	}
	_, _ = c.writeEndpointLocked(cmdSetLedPorts, nil, buf, false)
}

func (c *Controller) discoverFansLocked() error {
	resp, err := c.readEndpointLocked(modeGetFans)
	if err != nil {
		return err
	}
	if len(resp) < 7 {
		return fmt.Errorf("fan discovery response too short (%d bytes)", len(resp))
	}

	amount := int(resp[5])
	if amount > 7 {
		amount = 7
	}
	c.fans = make([]FanChannel, 0, amount)
	for i := 0; i < amount; i++ {
		if 6+i >= len(resp) {
			break
		}
		status := resp[6+i]
		// 0x07 = connected & spinning; 0x02 = connected (0 RPM / no tach)
		connected := status == 0x07 || status == 0x02
		isPump := c.hasPump && i == 0
		name := fmt.Sprintf("Fan %d", i)
		if isPump {
			name = "AIO Pump"
		} else if !c.hasPump {
			name = fmt.Sprintf("Fan %d", i+1)
		}
		defaultTarget := uint8(50)
		if isPump {
			defaultTarget = 75
		}
		c.fans = append(c.fans, FanChannel{
			Index:     i,
			Name:      name,
			IsPump:    isPump,
			Connected: connected,
			TargetPct: defaultTarget,
		})
	}
	return nil
}

func (c *Controller) openColorEndpointLocked() error {
	_, _ = c.transferLocked(cmdCloseColorEp, modeSetColor)
	if _, err := c.transferLocked(cmdOpenColorEndpoint, modeSetColor); err != nil {
		return err
	}
	c.colorReady = true
	return nil
}

// Poll refreshes all fan/pump RPMs and coolant/probe temperatures and returns a snapshot.
func (c *Controller) Poll() (Snapshot, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return Snapshot{}, errors.New("controller closed")
	}

	err := c.pollTelemetryLocked()
	snap := c.snapshotLocked()
	if err != nil {
		snap.LastError = err.Error()
	}
	return snap, err
}

func (c *Controller) pollTelemetryLocked() error {
	// Read connected fan statuses + speeds
	channelsResp, err := c.readEndpointLocked(modeGetFans)
	if err != nil {
		return fmt.Errorf("read fan statuses: %w", err)
	}
	speedsResp, err := c.readEndpointLocked(modeGetSpeeds)
	if err != nil {
		return fmt.Errorf("read speeds: %w", err)
	}

	if len(channelsResp) >= 7 && len(speedsResp) >= 8 {
		amount := int(channelsResp[5])
		if amount > len(c.fans) {
			amount = len(c.fans)
		}
		for i := 0; i < amount; i++ {
			status := channelsResp[6+i]
			c.fans[i].Connected = status == 0x07 || status == 0x02
			off := 6 + i*2
			if c.fans[i].Connected && off+2 <= len(speedsResp) {
				rpm := int(binary.LittleEndian.Uint16(speedsResp[off : off+2]))
				if rpm >= 0 && rpm < 15000 {
					c.fans[i].RPM = rpm
				}
			} else {
				c.fans[i].RPM = 0
			}
		}
	}

	// Read temperatures (sensor 0 = AIO coolant on Commander CORE; sensor 1 = external probe)
	tempsResp, err := c.readEndpointLocked(modeGetTemperatures)
	if err != nil {
		return fmt.Errorf("read temperatures: %w", err)
	}
	if len(tempsResp) >= 9 {
		amount := int(tempsResp[5])
		if amount > 4 {
			amount = 4
		}
		for i := 0; i < amount; i++ {
			off := 6 + i*3
			if off+3 > len(tempsResp) {
				break
			}
			status := tempsResp[off]
			if status == 0x00 {
				rawTemp := int16(binary.LittleEndian.Uint16(tempsResp[off+1 : off+3]))
				tempC := float64(rawTemp) / 10.0
				if tempC > 5.0 && tempC < 95.0 {
					if i == 0 && c.hasPump {
						c.coolantTempC = tempC
						c.hasCoolant = true
					} else {
						c.probeTempC = tempC
						c.hasProbe = true
					}
				}
			}
		}
	}

	return nil
}

// SetSpeeds applies fixed PWM percentages (0..100) to the specified channel indices.
// Channel 0 (pump) is clamped to at least MinSafePumpDuty (50%) for safety.
func (c *Controller) SetSpeeds(targets map[int]uint8) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("controller closed")
	}
	if len(targets) == 0 {
		return nil
	}

	// Deterministic channel order
	var keys []int
	for i := 0; i < 7; i++ {
		if _, ok := targets[i]; ok {
			keys = append(keys, i)
		}
	}

	buf := make([]byte, len(keys)*4+1)
	buf[0] = byte(len(keys))
	pos := 1
	for _, ch := range keys {
		duty := targets[ch]
		if duty > 100 {
			duty = 100
		}
		if c.hasPump && ch == 0 && duty < MinSafePumpDuty {
			duty = MinSafePumpDuty
		}
		buf[pos] = byte(ch)
		buf[pos+1] = 0x00 // fixed duty mode
		buf[pos+2] = duty
		buf[pos+3] = 0x00
		pos += 4

		if ch >= 0 && ch < len(c.fans) {
			c.fans[ch].TargetPct = duty
		}
	}

	_, err := c.writeEndpointLocked(modeSetSpeed, dataTypeSetSpeed, buf, true)
	return err
}

// WriteRGBFrame writes a full RGB LED frame (length == TotalLEDs) to all connected LEDs.
func (c *Controller) WriteRGBFrame(pixels []RGB) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return errors.New("controller closed")
	}
	if c.totalLEDs == 0 {
		return nil
	}
	if !c.colorReady {
		if err := c.openColorEndpointLocked(); err != nil {
			return err
		}
	}

	raw := make([]byte, c.totalLEDs*3)
	for i := 0; i < c.totalLEDs && i < len(pixels); i++ {
		raw[i*3] = pixels[i].R
		raw[i*3+1] = pixels[i].G
		raw[i*3+2] = pixels[i].B
	}

	// Build payload: [lenLE(2), 0x00, 0x00, dataTypeSetColor(2), rgbBytes...]
	payload := make([]byte, 4+len(dataTypeSetColor)+len(raw))
	binary.LittleEndian.PutUint16(payload[0:2], uint16(len(raw)+len(dataTypeSetColor)))
	copy(payload[4:4+len(dataTypeSetColor)], dataTypeSetColor)
	copy(payload[4+len(dataTypeSetColor):], raw)

	// Split into report-sized chunks
	for offset, chunkIdx := 0, 0; offset < len(payload); offset, chunkIdx = offset+c.maxChunkSize, chunkIdx+1 {
		end := offset + c.maxChunkSize
		if end > len(payload) {
			end = len(payload)
		}
		chunk := payload[offset:end]
		var err error
		if chunkIdx == 0 {
			_, err = c.transferLocked(cmdWriteColor, chunk)
		} else {
			_, err = c.transferLocked(cmdWriteColorMore, chunk)
		}
		if err != nil {
			return fmt.Errorf("write color chunk %d: %w", chunkIdx, err)
		}
	}
	return nil
}

// Snapshot returns the last known state without hitting USB.
func (c *Controller) Snapshot() Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.snapshotLocked()
}

func (c *Controller) snapshotLocked() Snapshot {
	fans := make([]FanChannel, len(c.fans))
	copy(fans, c.fans)
	leds := make([]LEDChannel, len(c.leds))
	copy(leds, c.leds)

	return Snapshot{
		Connected:    !c.closed,
		Product:      c.Product,
		AIOType:      c.AIOType,
		Firmware:     c.Firmware,
		Serial:       c.Serial,
		CoolantTempC: c.coolantTempC,
		HasCoolant:   c.hasCoolant,
		ProbeTempC:   c.probeTempC,
		HasProbe:     c.hasProbe,
		Fans:         fans,
		LEDs:         leds,
		TotalLEDs:    c.totalLEDs,
		LastUpdated:  time.Now(),
	}
}

// Close returns the Commander CORE to Hardware Mode (restoring onboard safety curves & lighting) and closes the HID handle.
func (c *Controller) Close() error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed {
		return nil
	}
	// Restore hardware mode so pump/fans keep running safely after exit.
	_, _ = c.transferLocked(cmdCloseColorEp, modeSetColor)
	_, _ = c.transferLocked(cmdHardwareMode, nil)
	c.closed = true
	return c.dev.Close()
}

func (c *Controller) readEndpointLocked(endpoint []byte) ([]byte, error) {
	if _, err := c.transferLocked(cmdCloseEndpoint, endpoint); err != nil {
		return nil, err
	}
	if _, err := c.transferLocked(cmdOpenEndpoint, endpoint); err != nil {
		return nil, err
	}
	data, err := c.transferLocked(cmdRead, endpoint)
	if err != nil {
		_, _ = c.transferLocked(cmdCloseEndpoint, endpoint)
		return nil, err
	}
	_, _ = c.transferLocked(cmdCloseEndpoint, endpoint)
	return data, nil
}

func (c *Controller) writeEndpointLocked(endpoint, dataType, data []byte, includeTypeInLen bool) ([]byte, error) {
	payload := make([]byte, 4+len(dataType)+len(data))
	dataLen := len(data)
	if includeTypeInLen {
		dataLen += len(dataType)
	}
	binary.LittleEndian.PutUint16(payload[0:2], uint16(dataLen))
	copy(payload[4:4+len(dataType)], dataType)
	copy(payload[4+len(dataType):], data)

	if _, err := c.transferLocked(cmdCloseEndpoint, endpoint); err != nil {
		return nil, err
	}
	if _, err := c.transferLocked(cmdOpenEndpoint, endpoint); err != nil {
		return nil, err
	}
	resp, err := c.transferLocked(cmdWrite, payload)
	if err != nil {
		_, _ = c.transferLocked(cmdCloseEndpoint, endpoint)
		return nil, err
	}
	_, _ = c.transferLocked(cmdCloseEndpoint, endpoint)
	return resp, nil
}

func (c *Controller) transferLocked(cmd, payload []byte) ([]byte, error) {
	// Windows HID WriteReport expects byte 0 = Report ID (0x00), followed by reportLen bytes.
	bufW := make([]byte, c.reportLen+1)
	bufW[0] = 0x00
	bufW[1] = 0x08
	copy(bufW[2:], cmd)
	if len(payload) > 0 {
		copy(bufW[2+len(cmd):], payload)
	}

	if err := c.dev.WriteReport(bufW, defaultHIDTimeout); err != nil {
		return nil, err
	}

	// Read response; skip stray async packets where payload[0] != 0x00.
	for attempt := 0; attempt < 6; attempt++ {
		raw, err := c.dev.ReadReport(defaultHIDTimeout)
		if err != nil {
			return nil, err
		}
		// Strip Windows leading Report ID byte (0x00).
		if len(raw) > c.reportLen {
			raw = raw[1:]
		}
		if len(raw) > 0 && raw[0] == 0x00 {
			return raw, nil
		}
	}
	return nil, errors.New("timed out waiting for matching HID response")
}
