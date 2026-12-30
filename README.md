# Corsair Lite

A lightweight, **100% pure-Go** (`CGO_ENABLED=0`) Windows system tray application with a native GPU-accelerated UI (no Electron, no WebView, no web server) to replace Corsair iCUE for **Corsair Commander CORE** AIO hubs (`VID 0x1B1C`, `PID 0x0C1C` / `0x0C32` / `0x0C2A`).

Controls your **AIO pump**, **connected PWM fans**, **coolant temperature curves**, and **RGB LEDs** from a single tiny binary using one serialized USB HID connection—eliminating the USB conflicts that happen when combining separate fan and RGB tools.

## Features

- **Pure Go, Zero CGO:** Compiles cleanly on Windows with `CGO_ENABLED=0` using native Win32 HID (`setupapi.dll` + `hid.dll`), native Win32 System Tray (`Shell_NotifyIconW`), and [Gio](https://gioui.org) Direct3D 11 UI.
- **Zero-GPU Background Mode:** Closing the control panel destroys the D3D window completely and minimizes to the system tray while cooling curves and RGB continue running quietly.
- **Cooling & Safety:**
  - Live coolant temperature, pump RPM, and per-fan RPM telemetry.
  - Built-in coolant-temperature curves (**Quiet**, **Balanced**, **Performance**) plus **Manual** mode (sync all fans or control individually).
  - Hard **50% minimum pump duty safety floor** and automatic **100% thermal emergency ramp** at 48°C coolant.
  - Restores Commander CORE **Hardware Mode** cleanly on exit or Windows shutdown.
- **RGB Lighting:**
  - Automatic detection of connected AIO pump cap LEDs and Corsair RGB fan channels (QL, LL, HD, ML PRO, 8-LED, strips).
  - Modes: **Static**, **Breathing**, **Rainbow**, **Coolant Temp Reactive**, and **Off**.
  - Brightness, effect speed, color swatches, and RGB sliders.
- **System Tray:**
  - Live hover tooltip showing coolant temp and pump RPM.
  - Left-click to toggle the control panel; right-click for quick cooling & RGB preset switching.

## Prerequisites

- **Close and disable Corsair iCUE** (including `CorsairService` in Windows Services) before running `corsair-lite`, as only one app can communicate with the Commander CORE USB HID interface at a time.
- Go 1.24+ (no GCC / MinGW needed).

## Build & Run

```powershell
# Build the tray + native GUI executable (no console window)
$env:CGO_ENABLED = "0"
go build -ldflags="-H=windowsgui -s -w" -o corsair-lite.exe ./cmd/corsair-lite

# Launch (add -minimized to start directly in the system tray)
.\corsair-lite.exe
```

### Diagnostic Hardware Probe

To inspect your connected Corsair HID devices, firmware version, RPMs, coolant temperature, and RGB channels from the terminal:

```powershell
go run ./cmd/probe
```

## Configuration

Settings are saved automatically to `%APPDATA%\corsair-lite\config.json`.

## Credits & Protocol References

Commander CORE USB HID protocol reverse-engineering builds on the work of the open-source community, particularly [OpenLinkHub](https://github.com/jurkovic-nikola/OpenLinkHub), [liquidctl](https://github.com/liquidctl/liquidctl), and [OpenRGB](https://gitlab.com/CalcProgrammer1/OpenRGB).

## License

MIT — see [LICENSE](LICENSE).
