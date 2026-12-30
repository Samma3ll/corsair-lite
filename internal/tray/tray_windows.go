//go:build windows

package tray

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"math"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"

	"github.com/Samma3ll/corsair-lite/internal/config"
	"github.com/Samma3ll/corsair-lite/internal/engine"
)

var (
	modUser32   = windows.NewLazySystemDLL("user32.dll")
	modShell32  = windows.NewLazySystemDLL("shell32.dll")
	modKernel32 = windows.NewLazySystemDLL("kernel32.dll")

	procRegisterClassExW         = modUser32.NewProc("RegisterClassExW")
	procCreateWindowExW          = modUser32.NewProc("CreateWindowExW")
	procDefWindowProcW           = modUser32.NewProc("DefWindowProcW")
	procGetMessageW              = modUser32.NewProc("GetMessageW")
	procTranslateMessage         = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW         = modUser32.NewProc("DispatchMessageW")
	procPostMessageW             = modUser32.NewProc("PostMessageW")
	procPostQuitMessage          = modUser32.NewProc("PostQuitMessage")
	procDestroyWindow            = modUser32.NewProc("DestroyWindow")
	procCreatePopupMenu          = modUser32.NewProc("CreatePopupMenu")
	procAppendMenuW              = modUser32.NewProc("AppendMenuW")
	procDestroyMenu              = modUser32.NewProc("DestroyMenu")
	procTrackPopupMenu           = modUser32.NewProc("TrackPopupMenu")
	procSetForegroundWindow      = modUser32.NewProc("SetForegroundWindow")
	procGetCursorPos             = modUser32.NewProc("GetCursorPos")
	procCreateIconFromResourceEx = modUser32.NewProc("CreateIconFromResourceEx")
	procDestroyIcon              = modUser32.NewProc("DestroyIcon")
	procShellNotifyIconW         = modShell32.NewProc("Shell_NotifyIconW")
	procGetModuleHandleW         = modKernel32.NewProc("GetModuleHandleW")
)

const (
	wmDestroy         = 0x0002
	wmClose           = 0x0010
	wmQueryEndSession = 0x0011
	wmEndSession      = 0x0016
	wmCommand         = 0x0111
	wmUser            = 0x0400
	wmTrayCallback    = wmUser + 1
	wmUpdateTooltip   = wmUser + 2
	wmQuitTray        = wmUser + 3

	wmLButtonUp     = 0x0202
	wmLButtonDblClk = 0x0203
	wmRButtonUp     = 0x0205

	nimAdd    = 0x00000000
	nimModify = 0x00000001
	nimDelete = 0x00000002

	nifMessage = 0x00000001
	nifIcon    = 0x00000002
	nifTip     = 0x00000004

	mfString    = 0x00000000
	mfGrayed    = 0x00000001
	mfDisabled  = 0x00000002
	mfChecked   = 0x00000008
	mfSeparator = 0x00000800

	tpmRightButton = 0x0002
	tpmBottomAlign = 0x0020
	tpmReturnCmd   = 0x0100
)

const (
	menuIDToggleWindow = 1001
	menuIDCoolQuiet    = 1101
	menuIDCoolBalanced = 1102
	menuIDCoolPerf     = 1103
	menuIDCoolManual   = 1104
	menuIDRGBStatic    = 1201
	menuIDRGBBreathing = 1202
	menuIDRGBRainbow   = 1203
	menuIDRGBTemp      = 1204
	menuIDRGBOff       = 1205
	menuIDQuit         = 1999
)

type wndClassExW struct {
	cbSize        uint32
	style         uint32
	lpfnWndProc   uintptr
	cbClsExtra    int32
	cbWndExtra    int32
	hInstance     uintptr
	hIcon         uintptr
	hCursor       uintptr
	hbrBackground uintptr
	lpszMenuName  *uint16
	lpszClassName *uint16
	hIconSm       uintptr
}

type point struct {
	x, y int32
}

type msg struct {
	hwnd    uintptr
	message uint32
	wParam  uintptr
	lParam  uintptr
	time    uint32
	pt      point
}

type notifyIconDataW struct {
	cbSize           uint32
	hWnd             uintptr
	uID              uint32
	uFlags           uint32
	uCallbackMessage uint32
	hIcon            uintptr
	szTip            [128]uint16
	dwState          uint32
	dwStateMask      uint32
	szInfo           [256]uint16
	uVersion         uint32
	szInfoTitle      [64]uint16
	dwInfoFlags      uint32
	guidItem         windows.GUID
	hBalloonIcon     uintptr
}

// Callbacks decouple the system tray from the UI and engine.
type Callbacks struct {
	OnToggleWindow func()
	IsWindowOpen   func() bool
	OnSetCooling   func(preset string)
	OnSetRGBMode   func(mode string)
	OnQuit         func()
	GetState       func() engine.State
}

// Tray manages a pure-Go Windows notification area icon and popup menu.
type Tray struct {
	cb      Callbacks
	mu      sync.Mutex
	hwnd    uintptr
	hIcon   uintptr
	tooltip string
	readyCh chan struct{}
	doneCh  chan struct{}
}

var (
	globalTrayMu sync.Mutex
	globalTray   *Tray
)

// Start creates the Windows system tray icon on its own OS-locked message loop thread.
func Start(cb Callbacks) *Tray {
	t := &Tray{
		cb:      cb,
		tooltip: "Corsair Lite — Starting...",
		readyCh: make(chan struct{}),
		doneCh:  make(chan struct{}),
	}
	go t.run()
	<-t.readyCh
	return t
}

// UpdateTooltip refreshes the tray icon hover text safely from any goroutine.
func (t *Tray) UpdateTooltip(tip string) {
	t.mu.Lock()
	t.tooltip = tip
	hwnd := t.hwnd
	t.mu.Unlock()

	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmUpdateTooltip, 0, 0)
	}
}

// Stop removes the tray icon and exits the tray message loop.
func (t *Tray) Stop() {
	t.mu.Lock()
	hwnd := t.hwnd
	t.mu.Unlock()
	if hwnd != 0 {
		procPostMessageW.Call(hwnd, wmQuitTray, 0, 0)
	}
	<-t.doneCh
}

func (t *Tray) run() {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	defer close(t.doneCh)

	globalTrayMu.Lock()
	globalTray = t
	globalTrayMu.Unlock()

	hInst, _, _ := procGetModuleHandleW.Call(0)
	className, _ := windows.UTF16PtrFromString("CorsairLiteTrayClass")
	wndName, _ := windows.UTF16PtrFromString("CorsairLiteTray")

	wc := wndClassExW{
		cbSize:        uint32(unsafe.Sizeof(wndClassExW{})),
		lpfnWndProc:   syscall.NewCallback(trayWndProc),
		hInstance:     hInst,
		lpszClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(wndName)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)

	hIcon := createTrayIcon()

	t.mu.Lock()
	t.hwnd = hwnd
	t.hIcon = hIcon
	tip := t.tooltip
	t.mu.Unlock()

	if hwnd != 0 {
		var nid notifyIconDataW
		nid.cbSize = uint32(unsafe.Sizeof(nid))
		nid.hWnd = hwnd
		nid.uID = 1
		nid.uFlags = nifMessage | nifIcon | nifTip
		nid.uCallbackMessage = wmTrayCallback
		nid.hIcon = hIcon
		copyUTF16(nid.szTip[:], tip)
		procShellNotifyIconW.Call(nimAdd, uintptr(unsafe.Pointer(&nid)))
	}

	close(t.readyCh)

	var m msg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&m)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&m)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&m)))
	}

	if hwnd != 0 {
		var nid notifyIconDataW
		nid.cbSize = uint32(unsafe.Sizeof(nid))
		nid.hWnd = hwnd
		nid.uID = 1
		procShellNotifyIconW.Call(nimDelete, uintptr(unsafe.Pointer(&nid)))
	}
	if hIcon != 0 {
		procDestroyIcon.Call(hIcon)
	}
}

func trayWndProc(hwnd, message, wParam, lParam uintptr) uintptr {
	globalTrayMu.Lock()
	t := globalTray
	globalTrayMu.Unlock()

	switch message {
	case wmTrayCallback:
		switch lParam & 0xFFFF {
		case wmLButtonUp, wmLButtonDblClk:
			if t != nil && t.cb.OnToggleWindow != nil {
				go t.cb.OnToggleWindow()
			}
		case wmRButtonUp:
			if t != nil {
				t.showContextMenu(hwnd)
			}
		}
		return 0

	case wmUpdateTooltip:
		if t != nil {
			t.mu.Lock()
			tip := t.tooltip
			t.mu.Unlock()
			var nid notifyIconDataW
			nid.cbSize = uint32(unsafe.Sizeof(nid))
			nid.hWnd = hwnd
			nid.uID = 1
			nid.uFlags = nifTip
			copyUTF16(nid.szTip[:], tip)
			procShellNotifyIconW.Call(nimModify, uintptr(unsafe.Pointer(&nid)))
		}
		return 0

	case wmQuitTray:
		procDestroyWindow.Call(hwnd)
		return 0

	case wmQueryEndSession, wmEndSession:
		if t != nil && t.cb.OnQuit != nil {
			go t.cb.OnQuit()
		}
		return 1

	case wmDestroy:
		procPostQuitMessage.Call(0)
		return 0
	}

	r, _, _ := procDefWindowProcW.Call(hwnd, message, wParam, lParam)
	return r
}

func (t *Tray) showContextMenu(hwnd uintptr) {
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)

	var st engine.State
	if t.cb.GetState != nil {
		st = t.cb.GetState()
	}

	// Status line
	statusText := "Commander CORE: Disconnected"
	if st.Hardware.Connected {
		pumpRPM := 0
		for _, f := range st.Hardware.Fans {
			if f.IsPump {
				pumpRPM = f.RPM
				break
			}
		}
		if st.Hardware.HasCoolant && st.GPU.Available {
			statusText = fmt.Sprintf("%s  •  %.1f°C  •  GPU %.0f°C  •  Pump %d RPM", st.Hardware.AIOType, st.Hardware.CoolantTempC, st.GPU.TempC, pumpRPM)
		} else if st.Hardware.HasCoolant {
			statusText = fmt.Sprintf("%s  •  %.1f°C  •  Pump %d RPM", st.Hardware.AIOType, st.Hardware.CoolantTempC, pumpRPM)
		} else if st.GPU.Available {
			statusText = fmt.Sprintf("%s  •  GPU %.0f°C  •  Pump %d RPM", st.Hardware.AIOType, st.GPU.TempC, pumpRPM)
		} else {
			statusText = fmt.Sprintf("%s  •  Pump %d RPM", st.Hardware.AIOType, pumpRPM)
		}
	}
	appendMenuItem(menu, mfString|mfDisabled|mfGrayed, 0, statusText)
	if st.CPU.Available || st.PSU.Available {
		var extra []string
		if st.CPU.Available {
			extra = append(extra, fmt.Sprintf("CPU %.1f°C", st.CPU.TempC))
		}
		if st.PSU.Available {
			extra = append(extra, fmt.Sprintf("PSU output %.0f W", st.PSU.OutputW))
		}
		appendMenuItem(menu, mfString|mfDisabled|mfGrayed, 0, strings.Join(extra, "  •  "))
	}
	appendMenuItem(menu, mfSeparator, 0, "")

	toggleLabel := "Open Control Panel"
	if t.cb.IsWindowOpen != nil && t.cb.IsWindowOpen() {
		toggleLabel = "Hide Control Panel"
	}
	appendMenuItem(menu, mfString, menuIDToggleWindow, toggleLabel)
	appendMenuItem(menu, mfSeparator, 0, "")

	coolPreset := st.Config.CoolingPreset
	appendMenuItem(menu, checkFlag(coolPreset == config.PresetQuiet), menuIDCoolQuiet, "Cooling: Quiet")
	appendMenuItem(menu, checkFlag(coolPreset == config.PresetBalanced), menuIDCoolBalanced, "Cooling: Balanced")
	appendMenuItem(menu, checkFlag(coolPreset == config.PresetPerformance), menuIDCoolPerf, "Cooling: Performance")
	appendMenuItem(menu, checkFlag(coolPreset == config.PresetManual), menuIDCoolManual, "Cooling: Manual")
	appendMenuItem(menu, mfSeparator, 0, "")

	rgbMode := st.Config.RGB.Mode
	appendMenuItem(menu, checkFlag(rgbMode == config.RGBModeStatic), menuIDRGBStatic, "RGB: Static")
	appendMenuItem(menu, checkFlag(rgbMode == config.RGBModeBreathing), menuIDRGBBreathing, "RGB: Breathing")
	appendMenuItem(menu, checkFlag(rgbMode == config.RGBModeRainbow), menuIDRGBRainbow, "RGB: Rainbow")
	appendMenuItem(menu, checkFlag(rgbMode == config.RGBModeTemp), menuIDRGBTemp, "RGB: Coolant Temp")
	appendMenuItem(menu, checkFlag(rgbMode == config.RGBModeOff), menuIDRGBOff, "RGB: Off")
	appendMenuItem(menu, mfSeparator, 0, "")

	appendMenuItem(menu, mfString, menuIDQuit, "Quit (Restore Hardware Mode)")

	var pt point
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)

	cmd, _, _ := procTrackPopupMenu.Call(
		menu,
		tpmRightButton|tpmBottomAlign|tpmReturnCmd,
		uintptr(pt.x),
		uintptr(pt.y),
		0,
		hwnd,
		0,
	)

	switch cmd {
	case menuIDToggleWindow:
		if t.cb.OnToggleWindow != nil {
			go t.cb.OnToggleWindow()
		}
	case menuIDCoolQuiet:
		t.setCooling(config.PresetQuiet)
	case menuIDCoolBalanced:
		t.setCooling(config.PresetBalanced)
	case menuIDCoolPerf:
		t.setCooling(config.PresetPerformance)
	case menuIDCoolManual:
		t.setCooling(config.PresetManual)
	case menuIDRGBStatic:
		t.setRGB(config.RGBModeStatic)
	case menuIDRGBBreathing:
		t.setRGB(config.RGBModeBreathing)
	case menuIDRGBRainbow:
		t.setRGB(config.RGBModeRainbow)
	case menuIDRGBTemp:
		t.setRGB(config.RGBModeTemp)
	case menuIDRGBOff:
		t.setRGB(config.RGBModeOff)
	case menuIDQuit:
		if t.cb.OnQuit != nil {
			go t.cb.OnQuit()
		}
	}
}

func (t *Tray) setCooling(p string) {
	if t.cb.OnSetCooling != nil {
		go t.cb.OnSetCooling(p)
	}
}

func (t *Tray) setRGB(m string) {
	if t.cb.OnSetRGBMode != nil {
		go t.cb.OnSetRGBMode(m)
	}
}

func checkFlag(checked bool) uintptr {
	if checked {
		return mfString | mfChecked
	}
	return mfString
}

func appendMenuItem(menu uintptr, flags, id uintptr, text string) {
	var ptr uintptr
	if text != "" {
		u16, _ := windows.UTF16PtrFromString(text)
		ptr = uintptr(unsafe.Pointer(u16))
	}
	procAppendMenuW.Call(menu, flags, id, ptr)
}

func copyUTF16(dst []uint16, s string) {
	u16, err := windows.UTF16FromString(s)
	if err != nil {
		return
	}
	if len(u16) > len(dst) {
		u16 = u16[:len(dst)]
		u16[len(u16)-1] = 0
	}
	copy(dst, u16)
}

// createTrayIcon synthesizes a crisp 32x32 BGRA icon (dark badge + lavender 3-blade cooling emblem) in memory.
func createTrayIcon() uintptr {
	const w, h = 32, 32

	var buf bytes.Buffer
	// BITMAPINFOHEADER (40 bytes) — height is 2*h for XOR+AND masks in ICO/DIB format
	_ = binary.Write(&buf, binary.LittleEndian, uint32(40))    // biSize
	_ = binary.Write(&buf, binary.LittleEndian, int32(w))      // biWidth
	_ = binary.Write(&buf, binary.LittleEndian, int32(h*2))    // biHeight
	_ = binary.Write(&buf, binary.LittleEndian, uint16(1))     // biPlanes
	_ = binary.Write(&buf, binary.LittleEndian, uint16(32))    // biBitCount
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))     // biCompression (BI_RGB)
	_ = binary.Write(&buf, binary.LittleEndian, uint32(w*h*4)) // biSizeImage
	_ = binary.Write(&buf, binary.LittleEndian, int32(0))
	_ = binary.Write(&buf, binary.LittleEndian, int32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))
	_ = binary.Write(&buf, binary.LittleEndian, uint32(0))

	// Bottom-up BGRA pixels
	cx, cy := float64(w-1)/2.0, float64(h-1)/2.0
	for y := h - 1; y >= 0; y-- {
		for x := 0; x < w; x++ {
			dx := float64(x) - cx
			dy := float64(y) - cy
			r := math.Hypot(dx, dy)

			var rr, gg, bb, aa uint8
			if r <= 14.8 {
				// Orbit background
				rr, gg, bb, aa = 23, 20, 32, 255
				// Lavender ring
				if r >= 12.2 && r <= 14.5 {
					rr, gg, bb, aa = 194, 168, 255, 255
				} else if r <= 3.0 {
					// Center hub
					rr, gg, bb, aa = 247, 244, 255, 255
				} else if r > 3.0 && r < 11.4 {
					// 3 curved fan blades
					angle := math.Atan2(dy, dx) + r*0.11
					blade := math.Sin(angle * 3.0)
					if blade > 0.32 {
						rr, gg, bb, aa = 255, 174, 189, 255
					}
				}
			}
			buf.Write([]byte{bb, gg, rr, aa})
		}
	}

	// 1-bit AND mask (32x32 -> 4 bytes per row = 128 bytes, all zeros since alpha channel handles transparency)
	buf.Write(make([]byte, (w/8)*h))

	raw := buf.Bytes()
	hIcon, _, _ := procCreateIconFromResourceEx.Call(
		uintptr(unsafe.Pointer(&raw[0])),
		uintptr(len(raw)),
		1,          // TRUE = icon
		0x00030000, // version
		w, h,
		0,
	)
	return hIcon
}
