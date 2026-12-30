# Corsair Lite

A lightweight, **100% pure-Go** (`CGO_ENABLED=0`) Windows system tray application with a native GPU-accelerated UI (no Electron, no WebView, no web server) to replace Corsair iCUE for **Corsair Commander CORE** AIO hubs (`VID 0x1B1C`, `PID 0x0C1C` / `0x0C32` / `0x0C2A`).

Controls your **AIO pump**, **connected PWM fans**, **coolant temperature curves**, and **RGB LEDs** from a single tiny binary using one serialized USB HID connection—eliminating the USB conflicts that happen when combining separate fan and RGB tools.

## Orbit dashboard

![Orbit dashboard rendered by Gio with sample readings](docs/orbit.png)

Orbit opens on **Dashboard**. Pick 1, 5, 15 or 60 minutes to view temperature and power history. The charts expand as samples arrive, up to the selected window. Each bar shows the average for one time interval. Hover to inspect it. Min and max use the original readings, and gaps indicate missing data. History stays in memory while the app runs in the tray and resets on exit.

Use the sliders icon beside the time ranges to hide sensors or reorder them within each section. **Reset** restores the original arrangement. The selected time window and layout are saved automatically.

- **Temperatures** shows coolant, Ryzen CPU and NVIDIA GPU readings. Scroll down for chiplets, NVMe drives, PSU sensors and the external probe where available.
- **Cooling performance** shows pump and fan RPM. Colored rings represent commanded duty where available. Select the profile beside the heading to open Cooling.
- **System usage** shows CPU and GPU load, graphics clock, RAM and VRAM use. **Power** shows GPU board power and total PSU DC output. The GPU is part of the PSU total.

Sensors appear when detected. System counters use Windows APIs, GPU readings use the NVIDIA driver's NVML library and NVMe temperatures use the Windows storage API. Most counters update every 1.5 seconds. Drive temperatures refresh about every 10 seconds.

**Cooling** contains automatic curves and manual pump and fan sliders. **RGB lighting** previews the selected effect and controls device sync. **Settings** lists connected hardware and includes start-minimized and quit controls. Closing the window keeps the workers running. Quitting restores hardware mode.

## Features

- **Pure Go, Zero CGO:** Compiles cleanly on Windows with `CGO_ENABLED=0` using native Win32 HID (`setupapi.dll` + `hid.dll`), native Win32 System Tray (`Shell_NotifyIconW`), and [Gio](https://gioui.org) Direct3D 11 UI.
- **Zero-GPU Background Mode:** Closing the control panel destroys the D3D window completely and minimizes to the system tray while cooling curves and RGB continue running quietly.
- **Cooling & Safety:**
  - Live coolant temperature, NVIDIA GPU temperature (via pure-Go `nvml.dll`), pump RPM, and per-fan RPM telemetry.
  - Optional Ryzen CPU and Corsair RM650i readings on the dashboard and in the tray tooltip. These sensors run independently of the cooling loop and never change fan or pump targets.
  - Built-in coolant and GPU fan curves (**Quiet**, **Balanced**, **Performance**) plus **Manual** mode (sync all fans or control individually).
  - Fans can ramp on the higher of **Coolant** and **GPU** curves (`max(coolant, gpu)`) with asymmetric GPU smoothing so fans respond quickly under load without hunting, while the AIO pump stays driven by coolant temp.
  - Hard **50% minimum pump duty safety floor** and automatic **100% thermal emergency ramp** at 48°C coolant (and 88°C GPU for fans when GPU ramping is enabled).
  - Restores Commander CORE **Hardware Mode** cleanly on exit or Windows shutdown.
- **RGB Lighting:**
  - Automatic detection of connected AIO pump cap LEDs and Corsair RGB fan channels (QL, LL, HD, ML PRO, 8-LED, strips).
  - **MSI Mystic Light 185-byte USB HID motherboard sync** (`VID 0x1462`, e.g. MSI Prestige X570 Creation `MS-7C36`) — zero kernel driver required, pure USB HID feature reports (volatile RAM updates only, no flash wear).
  - **ENE SMBus RGB RAM sync** (e.g. G.Skill Trident Z Neo / RGB) over AMD PIIX4 SMBus via `WinRing0x64` with cross-app SMBus mutex locking (`Global\Access_SMBUS.HTP.Method`).
  - Modes: **Static**, **Breathing**, **Rainbow**, **Coolant Temp Reactive**, and **Off** — synchronized across Commander CORE, MSI motherboard, and RAM with per-device enable toggles.
  - Brightness, effect speed, color swatches, and RGB sliders.
- **System Tray:**
  - Live tooltip with available coolant, pump, CPU, GPU and PSU readings.
  - Left-click to toggle the control panel; right-click for quick cooling & RGB preset switching.

## Prerequisites

- **Close and disable Corsair iCUE** (including `CorsairService` in Windows Services) before running `corsair-lite`, as only one app can communicate with the Commander CORE USB HID interface at a time.
- **Close and disable MSI Center / `Mystic_Light_Service`** if syncing MSI motherboard or ENE RAM RGB, to avoid HID and SMBus conflicts.
- **RAM RGB (ENE SMBus):** requires `WinRing0x64` (`\\.\WinRing0_1_2_0`) on AMD PIIX4 SMBus (`0x0B00`/`0x0B20`).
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

To check the CPU or PSU alone without taking control of the Commander CORE, run either command.

```powershell
go run ./cmd/probe -device cpu
go run ./cmd/probe -device psu
```

The CPU reader supports AMD Vermeer (family 19h, model 21h) with the 1022:1480 host bridge and an existing accessible WinRing0 driver. It reads Tctl/Tdie and up to two chiplet temperatures. Corsair Lite does not install or start a driver. The CPU card stays hidden when the driver or processor is unsupported.

The USB-connected RM650i (1B1C:1C0A) reports total DC output in watts, two temperatures and fan RPM. Wall consumption also includes conversion losses. The monitor leaves the PSU's fan and protection settings alone. Close other PSU monitoring software before probing the device.

To inspect your connected Corsair HID devices, firmware version, RPMs, coolant temperature, and RGB channels from the terminal:

```powershell
go run ./cmd/probe
```

## Configuration

Settings are saved automatically to `%APPDATA%\corsair-lite\config.json`.

## Credits & Protocol References

Temperature decoding and USB message formats follow the [Linux k10temp](https://github.com/torvalds/linux/blob/master/drivers/hwmon/k10temp.c) and [corsair-psu](https://github.com/torvalds/linux/blob/master/drivers/hwmon/corsair-psu.c) sensor drivers.

Commander CORE USB HID protocol reverse-engineering builds on the work of the open-source community, particularly [OpenLinkHub](https://github.com/jurkovic-nikola/OpenLinkHub), [liquidctl](https://github.com/liquidctl/liquidctl), and [OpenRGB](https://gitlab.com/CalcProgrammer1/OpenRGB).

## License

MIT — see [LICENSE](LICENSE).
