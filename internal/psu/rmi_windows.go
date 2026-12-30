//go:build windows

// Package psu reads Corsair RM650i telemetry over its dedicated USB interface.
package psu

import (
	"encoding/binary"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/Samma3ll/corsair-lite/internal/hidwin"
)

type Snapshot struct {
	Available bool
	OutputW   float64 // DC power delivered to the computer
	TempC     [2]float64
	HasTemp   [2]bool
	FanRPM    int
	HasFan    bool
}

// Monitor is owned by a single polling goroutine.
type Monitor struct {
	dev *hidwin.Device
}

func Open() (*Monitor, error) {
	devices, err := hidwin.Enumerate(0x1b1c, 0x1c0a)
	if err != nil {
		return nil, err
	}
	info, err := selectInterface(devices)
	if err != nil {
		return nil, err
	}
	dev, err := hidwin.OpenPath(info)
	if err != nil {
		return nil, err
	}
	m := &Monitor{dev: dev}
	dev.Flush()
	// Start the HID session only. Never set fan mode, OCP or rail selection.
	if _, err := m.exchange(0xfe, 0x03); err != nil {
		m.Close()
		return nil, fmt.Errorf("RM650i handshake: %w", err)
	}
	return m, nil
}

func selectInterface(devices []hidwin.DeviceInfo) (hidwin.DeviceInfo, error) {
	err := errors.New("Corsair RM650i USB interface not found")
	for _, info := range devices {
		if info.InputReportByteLength == 65 && info.OutputReportByteLength == 65 {
			return info, nil
		}
		err = fmt.Errorf("unexpected RM650i report lengths %d/%d", info.InputReportByteLength, info.OutputReportByteLength)
	}
	return hidwin.DeviceInfo{}, err
}

func (m *Monitor) Close() { m.dev.Close() }

func (m *Monitor) exchange(first, second byte) (uint16, error) {
	const timeout = 300 * time.Millisecond
	if err := m.dev.WriteReport([]byte{0, first, second}, timeout); err != nil {
		return 0, err
	}
	reply, err := m.dev.ReadReport(timeout)
	if err != nil {
		return 0, err
	}
	return parseReply(reply, first, second)
}

func parseReply(reply []byte, first, second byte) (uint16, error) {
	if len(reply) < 5 || reply[0] != 0 || reply[1] != first || reply[2] != second {
		return 0, fmt.Errorf("unexpected RM650i response to %02x %02x", first, second)
	}
	return binary.LittleEndian.Uint16(reply[3:5]), nil
}

// PMBus LINEAR11 packs a signed 5-bit exponent and signed 11-bit mantissa.
func linear11(raw uint16) float64 {
	return math.Ldexp(float64(int16(raw<<5)>>5), int(int16(raw)>>11))
}

func (m *Monitor) Poll() (Snapshot, error) {
	raw, err := m.exchange(0x03, 0xee)
	if err != nil {
		return Snapshot{}, fmt.Errorf("read RM650i output power: %w", err)
	}
	watts := linear11(raw)
	if watts <= 0 || watts > 1300 {
		return Snapshot{}, fmt.Errorf("invalid RM650i power reading %.2f W", watts)
	}
	s := Snapshot{Available: true, OutputW: watts}
	for i, cmd := range [...]byte{0x8d, 0x8e, 0x90} {
		v, err := m.exchange(0x03, cmd)
		if err != nil {
			continue
		}
		value := linear11(v)
		if i < 2 {
			if value > 0 && value < 150 {
				s.TempC[i], s.HasTemp[i] = value, true
			}
		} else if value >= 0 && value < 10000 {
			s.FanRPM, s.HasFan = int(math.Round(value)), true
		}
	}
	return s, nil
}
