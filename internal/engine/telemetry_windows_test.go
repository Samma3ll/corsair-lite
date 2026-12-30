//go:build windows

package engine

import (
	"errors"
	"os"
	"testing"
	"time"

	"github.com/Samma3ll/corsair-lite/internal/config"
)

type testMonitor struct {
	err    error
	closed int
}

func (m *testMonitor) Poll() (int, error) { return 73, m.err }
func (m *testMonitor) Close()             { m.closed++ }

func TestSensorRecovery(t *testing.T) {
	now := time.Now()
	var m testMonitor
	opens := 0
	s := sensor[int]{open: func() (monitor[int], error) {
		opens++
		if opens == 1 {
			return nil, errors.New("missing")
		}
		return &m, nil
	}}
	if s.sample(now) != 0 || s.sample(now.Add(time.Second)) != 0 || opens != 1 {
		t.Fatal("missing sensor retried too early")
	}
	now = now.Add(30 * time.Second)
	if s.sample(now) != 73 || s.sample(now) != 73 || opens != 2 {
		t.Fatal("failed to reuse monitor")
	}
	m.err = errors.New("disconnected")
	if s.sample(now) != 0 || m.closed != 1 {
		t.Fatal("stale reading or leaked device")
	}
	m.err = nil
	if s.sample(now) != 0 || s.sample(now.Add(3*time.Second)) != 73 || opens != 3 {
		t.Fatal("failed to reconnect")
	}
	s.close()
	if m.closed != 2 {
		t.Fatal("failed to close replacement")
	}
}

// Opt-in hardware check. Only start the CPU and PSU monitors, never the
// Commander CORE, MSI or RAM control loops.
func TestLiveTelemetry(t *testing.T) {
	if os.Getenv("CORSAIR_LITE_TEST_SENSORS") != "1" {
		t.Skip("requires Vermeer and RM650i")
	}
	e := New(config.Default())
	e.wg.Add(1)
	go e.telemetryLoop()
	defer e.Stop()
	for i := 0; i < 5; i++ {
		e.pollGPU()
		time.Sleep(1600 * time.Millisecond)
		st := e.State()
		if i == 4 {
			t.Logf("System %+v, NVIDIA %+v", st.Perf, st.GPU)
			if !st.Perf.HasCPU || st.Perf.RAMTotal == 0 || e.Trend("cpu", time.Minute).Samples < 3 {
				t.Fatal("expected system counters and CPU history")
			}
		}
		if !st.CPU.Available || !st.PSU.Available {
			t.Fatalf("sensor unavailable: %+v %+v", st.CPU, st.PSU)
		}
		t.Logf("CPU %.1f°C, CCD %v, PSU %.1f W DC, temperatures %v, fan %d RPM", st.CPU.TempC, st.CPU.CCD, st.PSU.OutputW, st.PSU.TempC, st.PSU.FanRPM)
	}
}
