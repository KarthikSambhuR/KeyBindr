<p align="center">
  <img src="logo.png" alt="Key Bindr Logo" width="180" />
</p>

<h1 align="center">Key Bindr</h1>

<p align="center">
  A minimal, zero-dependency, low-level Windows key remapper written in Go.<br/>
  No UI. Pure JSON configuration. System tray only.
</p>

---

## Features

- **Lowest user-space level (`WH_KEYBOARD_LL` + `SendInput`)**: Intercepts, buffers/discards, and injects keystrokes before applications or Windows shortcuts see them.
- **Dedicated `copilot` mode**: Detects the Copilot hardware chord (`LWin + LShift + F23`) within `< 50 ms` (`copilot_timeout_ms`). Supports **hold-to-hold** for single-key/modifier targets (e.g., mapping `copilot` → `rctrl` lets you hold Copilot as Right Ctrl for `Ctrl+C`, `Ctrl+V`, etc.). Falls back to normal `Win` behavior if the chord is not completed within 50 ms.
- **Zero-delay single-key remaps**: Single-key mappings like `apps` → `lalt+space` trigger immediately with 0 ms latency. When only `apps` and `copilot` are configured, the general combo buffer is bypassed completely.
- **Smart multi-key & modifier-only combos**:
  - **Fast press (`< 100 ms` between keys)**: Discards all keys in the combo before they reach the OS, fires the target combo, and discards the real key-ups on release.
  - **Slow press (`>= 100 ms` between keys)**: Plays keys normally until the final key completes the combo, then sends synthetic key-ups for the already-played keys, discards the completing key, fires the target combo, and discards the real key-ups on release.
  - **Modifier-only combos**: Supports combinations like `lctrl+lshift` or `ctrl+alt`.
- **First-run auto-setup**: Automatically generates `settings.json` and `mappings.json` next to `KeyBindr.exe` on first launch.
- **Minimal tray presence**: Lives in the Windows system tray with a single **Exit** option.
- **Run on startup**: Configurable via `start_on_startup` in `settings.json` (`HKCU\Software\Microsoft\Windows\CurrentVersion\Run`).

---

## Configuration

On first launch, `KeyBindr.exe` creates `settings.json` and `mappings.json` in its directory if they do not already exist.

### `settings.json`

```json
{
  "start_on_startup": false,
  "combo_timeout_ms": 100,
  "copilot_timeout_ms": 50
}
```

| Field | Default | Description |
| :--- | :--- | :--- |
| `start_on_startup` | `false` | Adds/removes `KeyBindr` in `HKCU\Software\Microsoft\Windows\CurrentVersion\Run` |
| `combo_timeout_ms` | `100` | Max delay (ms) between keys in general multi-key combos before flushing normally |
| `copilot_timeout_ms` | `50` | Max window (ms) to detect the `LWin + LShift + F23` Copilot key chord |

### `mappings.json`

```json
{
  "mappings": {
    "apps": "lalt+space",
    "copilot": "rctrl"
  }
}
```

#### Supported Key Names

- **Special**: `copilot`, `apps` (`context`, `contextmenu`)
- **Generic modifiers** (trigger matches left or right): `ctrl`, `shift`, `alt`, `win`
- **Side-specific modifiers**: `lctrl`, `rctrl`, `lshift`, `rshift`, `lalt`, `ralt` (`altgr`), `lwin`, `rwin`
- **Letters & Digits**: `a`–`z`, `0`–`9`
- **Function keys**: `f1`–`f24`
- **Navigation & Editing**: `space`, `enter`, `tab`, `esc`, `backspace`, `capslock`, `insert`, `delete`, `home`, `end`, `pgup`, `pgdn`, `left`, `up`, `right`, `down`, `printscreen`, `pause`, `numlock`, `scrolllock`
- **Numpad & Media**: `num0`–`num9`, `numadd`, `numsub`, `nummul`, `numdiv`, `numdec`, `volumemute`, `volumedown`, `volumeup`, `medianext`, `mediaprev`, `mediastop`, `mediaplay`

---

## Build & Test

Requires Go 1.24+ on Windows (`windows/amd64`):

```powershell
# Run unit tests
go test -v ./...

# Build standalone GUI-less Windows binary
go build -ldflags="-H windowsgui -s -w" -o KeyBindr.exe .
```

---

## License

[MIT](LICENSE)
