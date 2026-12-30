//go:build windows

package main

import (
	"fmt"
	"os"

	"github.com/Samma3ll/corsair-lite/internal/corsair"
	"github.com/Samma3ll/corsair-lite/internal/hidwin"
)

func main() {
	fmt.Println("=== Enumerating Corsair HID devices (VID 0x1B1C) ===")
	devs, err := hidwin.Enumerate(corsair.VendorID, 0)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Enumerate error: %v\n", err)
		os.Exit(1)
	}
	for i, d := range devs {
		fmt.Printf("[%d] VID=%04X PID=%04X UsagePage=%04X Usage=%04X In=%d Out=%d Product=%q Serial=%q\n    Path: %s\n",
			i, d.VendorID, d.ProductID, d.UsagePage, d.Usage, d.InputReportByteLength, d.OutputReportByteLength,
			d.Product, d.Serial, d.Path)
	}

	fmt.Println("\n=== Probing Commander CORE ===")
	ctrl, err := corsair.FindAndOpen()
	if err != nil {
		fmt.Fprintf(os.Stderr, "FindAndOpen error: %v\n", err)
		os.Exit(1)
	}
	defer func() {
		fmt.Println("\nRestoring Hardware Mode and closing...")
		_ = ctrl.Close()
	}()

	snap, err := ctrl.Poll()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Poll warning: %v\n", err)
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
