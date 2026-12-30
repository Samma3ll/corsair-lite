//go:build windows

package main

import (
	"flag"
	"fmt"
	"strings"

	"github.com/Samma3ll/corsair-lite/internal/corsair"
	"github.com/Samma3ll/corsair-lite/internal/cpu"
	"github.com/Samma3ll/corsair-lite/internal/eneram"
	"github.com/Samma3ll/corsair-lite/internal/gpu"
	"github.com/Samma3ll/corsair-lite/internal/hidwin"
	"github.com/Samma3ll/corsair-lite/internal/msi"
	"github.com/Samma3ll/corsair-lite/internal/psu"
)

func main() {
	target := flag.String("device", "all", "Device to probe: all, corsair, cpu, gpu, msi, psu, ram")
	flag.Parse()

	switch strings.ToLower(*target) {
	case "corsair":
		probeCorsair()
	case "cpu":
		probeCPU()
	case "psu":
		probePSU()
	case "gpu":
		probeGPU()
	case "msi":
		probeMSI()
	case "ram":
		probeRAM()
	case "all":
		probeCorsair()
		probeCPU()
		probePSU()
		probeGPU()
		probeMSI()
		probeRAM()
	default:
		flag.Usage()
	}
}

func probePSU() {
	mon, err := psu.Open()
	if err != nil {
		fmt.Println("PSU unavailable:", err)
		return
	}
	defer mon.Close()
	s, err := mon.Poll()
	if err != nil {
		fmt.Println("PSU read failed:", err)
		return
	}
	fmt.Printf("Corsair RM650i DC output: %.1f W\n", s.OutputW)
	for i, ok := range s.HasTemp {
		if ok {
			fmt.Printf("  Temperature %d: %.1f°C\n", i+1, s.TempC[i])
		}
	}
	if s.HasFan {
		fmt.Printf("  PSU fan: %d RPM\n", s.FanRPM)
	}
}

func probeCPU() {
	mon, err := cpu.Open()
	if err != nil {
		fmt.Println("CPU unavailable:", err)
		return
	}
	defer mon.Close()
	s, err := mon.Poll()
	if err != nil {
		fmt.Println("CPU read failed:", err)
		return
	}
	fmt.Printf("Ryzen CPU (Tctl/Tdie): %.1f°C\n", s.TempC)
	for i, ok := range s.HasCCD {
		if ok {
			fmt.Printf("  CCD%d: %.1f°C\n", i+1, s.CCD[i])
		}
	}
}

func probeCorsair() {
	fmt.Println("=== Enumerating Corsair HID devices (VID 0x1B1C) ===")
	devs, err := hidwin.Enumerate(corsair.VendorID, 0)
	if err != nil {
		fmt.Printf("Enumerate error: %v\n", err)
		return
	}
	for i, d := range devs {
		fmt.Printf("[%d] VID=%04X PID=%04X UsagePage=%04X Usage=%04X In=%d Out=%d Feat=%d Product=%q Serial=%q\n    Path: %s\n",
			i, d.VendorID, d.ProductID, d.UsagePage, d.Usage,
			d.InputReportByteLength, d.OutputReportByteLength, d.FeatureReportByteLength,
			d.Product, d.Serial, d.Path)
	}

	fmt.Println("\n=== Probing Commander CORE ===")
	ctrl, err := corsair.FindAndOpen()
	if err != nil {
		fmt.Printf("Commander CORE unavailable: %v\n", err)
		return
	}
	defer func() {
		fmt.Println("Restoring Commander CORE Hardware Mode and closing...")
		_ = ctrl.Close()
	}()

	snap, err := ctrl.Poll()
	if err != nil {
		fmt.Printf("Poll warning: %v\n", err)
	}

	fmt.Printf("Product  : %s\n", snap.Product)
	fmt.Printf("AIO Model: %s\n", snap.AIOType)
	fmt.Printf("Firmware : %s\n", snap.Firmware)
	fmt.Printf("Serial   : %s\n", snap.Serial)
	if snap.HasCoolant {
		fmt.Printf("Coolant  : %.1f °C\n", snap.CoolantTempC)
	}
	if snap.HasProbe {
		fmt.Printf("Probe    : %.1f °C\n", snap.ProbeTempC)
	}

	fmt.Println("\n--- Fans / Pump ---")
	for _, f := range snap.Fans {
		if f.Connected {
			fmt.Printf("  Ch %d (%s): %d RPM\n", f.Index, f.Name, f.RPM)
		} else {
			fmt.Printf("  Ch %d (%s): not connected\n", f.Index, f.Name)
		}
	}

	fmt.Printf("\n--- RGB Channels (Total LEDs: %d) ---\n", snap.TotalLEDs)
	for _, l := range snap.LEDs {
		if l.Connected {
			fmt.Printf("  Port %d (%s): %d LEDs (cmd=0x%02X)\n", l.Index, l.Name, l.LEDCount, l.Command)
		} else {
			fmt.Printf("  Port %d (%s): empty\n", l.Index, l.Name)
		}
	}
}

func probeMSI() {
	fmt.Println("\n=== Probing MSI Mystic Light Motherboard (VID 0x1462) ===")
	ctrl, err := msi.FindAndOpen()
	if err != nil {
		fmt.Printf("MSI Mystic Light unavailable: %v\n", err)
		return
	}
	defer func() { _ = ctrl.Close() }()

	snap := ctrl.Snapshot()
	fmt.Printf("Product  : %s\n", snap.Product)
	fmt.Printf("PID      : 0x%04X\n", snap.ProductID)
	if snap.Firmware != "" {
		fmt.Printf("Firmware : %s\n", snap.Firmware)
	}
	fmt.Printf("Zones    : %s\n", strings.Join(snap.Zones, ", "))
}

func probeRAM() {
	fmt.Println("\n=== Probing ENE SMBus RGB RAM ===")
	ctrl, err := eneram.FindAndOpen()
	if err != nil {
		fmt.Printf("ENE RAM unavailable: %v\n", err)
		return
	}
	defer func() { _ = ctrl.Close() }()

	snap := ctrl.Snapshot()
	fmt.Printf("Detected %d stick(s), %d LEDs total:\n", len(snap.Sticks), snap.TotalLEDs)
	for i, s := range snap.Sticks {
		fmt.Printf("  Stick %d: Bus=0x%04X Addr=0x%02X Version=%q LEDs=%d DirectReg=0x%04X\n",
			i+1, s.BusPort, s.Address, s.Version, s.LEDCount, s.DirectReg)
	}
}

func probeGPU() {
	fmt.Println("\n=== Probing NVIDIA GPU Temperature (NVML) ===")
	mon, err := gpu.Open()
	if err != nil {
		fmt.Printf("GPU telemetry unavailable: %v\n", err)
		return
	}
	defer func() { _ = mon.Close() }()

	snap, err := mon.Poll()
	if err != nil {
		fmt.Printf("GPU poll error: %v\n", err)
		return
	}
	fmt.Printf("GPU      : %s (count=%d)\n", snap.Name, snap.Count)
	fmt.Printf("Temp     : %.0f °C\n", snap.TempC)
}
