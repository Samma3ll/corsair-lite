//go:build windows

package engine

import (
	"time"

	"github.com/Samma3ll/corsair-lite/internal/cpu"
	"github.com/Samma3ll/corsair-lite/internal/psu"
)

type monitor[T any] interface {
	Poll() (T, error)
	Close()
}

// Each device reconnects independently. Never present an old sample as live.
type sensor[T any] struct {
	open   func() (monitor[T], error)
	device monitor[T]
	retry  time.Time
}

func (s *sensor[T]) close() {
	if s.device != nil {
		s.device.Close()
		s.device = nil
	}
}

func (s *sensor[T]) sample(now time.Time) T {
	var empty T
	if s.device == nil {
		if now.Before(s.retry) {
			return empty
		}
		device, err := s.open()
		if err != nil {
			s.retry = now.Add(30 * time.Second)
			return empty
		}
		s.device = device
	}
	v, err := s.device.Poll()
	if err != nil {
		s.close()
		s.retry = now.Add(3 * time.Second)
		return empty
	}
	return v
}

// Sensor I/O must never delay the cooling loop or change PWM targets.
func (e *Engine) telemetryLoop() {
	defer e.wg.Done()
	processor := sensor[cpu.Snapshot]{open: func() (monitor[cpu.Snapshot], error) { return cpu.Open() }}
	power := sensor[psu.Snapshot]{open: func() (monitor[psu.Snapshot], error) { return psu.Open() }}
	defer processor.close()
	defer power.close()
	ticker := time.NewTicker(1500 * time.Millisecond)
	defer ticker.Stop()
	for {
		now := time.Now()
		c, p := processor.sample(now), power.sample(now)
		e.mu.Lock()
		changed := e.cpuSnap != c || e.psuSnap != p
		e.cpuSnap, e.psuSnap = c, p
		e.mu.Unlock()
		if changed {
			e.notify()
		}
		select {
		case <-e.stopCh:
			return
		case <-ticker.C:
		}
	}
}
