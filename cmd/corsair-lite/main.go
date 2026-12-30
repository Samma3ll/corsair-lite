//go:build windows

package main

import (
	"flag"
	"fmt"
	"os"
	"sync"

	"gioui.org/app"
	"golang.org/x/sys/windows"

	"github.com/Samma3ll/corsair-lite/internal/config"
	"github.com/Samma3ll/corsair-lite/internal/engine"
	"github.com/Samma3ll/corsair-lite/internal/tray"
	"github.com/Samma3ll/corsair-lite/internal/ui"
)

func main() {
	startMinFlag := flag.Bool("minimized", false, "Start minimized in the system tray")
	flag.Parse()

	// Prevent duplicate instances fighting over the Commander CORE USB HID handle.
	mutexName, _ := windows.UTF16PtrFromString("Local\\CorsairLiteSingleInstanceMutex")
	mutexHandle, err := windows.CreateMutex(nil, false, mutexName)
	if err == windows.ERROR_ALREADY_EXISTS {
		if mutexHandle != 0 {
			_ = windows.CloseHandle(mutexHandle)
		}
		os.Exit(0)
	}
	if mutexHandle != 0 {
		defer windows.CloseHandle(mutexHandle)
	}

	cfg := config.Load()
	eng := engine.New(cfg)

	var (
		quitOnce sync.Once
		tr       *tray.Tray
		uiMgr    *ui.Manager
	)

	quitApp := func() {
		quitOnce.Do(func() {
			if uiMgr != nil {
				uiMgr.CloseWindow()
			}
			eng.Stop() // Restores Commander CORE Hardware Mode cleanly
			if tr != nil {
				tr.Stop()
			}
			os.Exit(0)
		})
	}

	uiMgr = ui.NewManager(eng, quitApp)

	tr = tray.Start(tray.Callbacks{
		OnToggleWindow: func() {
			uiMgr.Toggle()
		},
		IsWindowOpen: func() bool {
			return uiMgr.IsOpen()
		},
		OnSetCooling: func(preset string) {
			eng.UpdateConfig(func(c *config.Config) {
				c.CoolingPreset = preset
			})
		},
		OnSetRGBMode: func(mode string) {
			eng.UpdateConfig(func(c *config.Config) {
				c.RGB.Mode = mode
			})
		},
		OnQuit: quitApp,
		GetState: func() engine.State {
			return eng.State()
		},
	})

	eng.Subscribe(func(st engine.State) {
		uiMgr.Invalidate()
		if !st.Hardware.Connected {
			tr.UpdateTooltip("Corsair Lite — Commander CORE disconnected")
			return
		}
		pumpRPM := 0
		for _, f := range st.Hardware.Fans {
			if f.IsPump {
				pumpRPM = f.RPM
				break
			}
		}
		if st.Hardware.HasCoolant {
			tr.UpdateTooltip(fmt.Sprintf("Corsair Lite — %.1f°C | Pump %d RPM", st.Hardware.CoolantTempC, pumpRPM))
		} else {
			tr.UpdateTooltip(fmt.Sprintf("Corsair Lite — Pump %d RPM", pumpRPM))
		}
	})

	eng.Start()

	if !*startMinFlag && !cfg.StartMinimized {
		uiMgr.Show()
	}

	app.Main()
}
