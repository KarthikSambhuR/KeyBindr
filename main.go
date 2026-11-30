package main

import (
	"log"
	"os"
	"runtime"
	"syscall"
	"time"
	"unsafe"
)

type win32Sink struct {
	tray *TrayApp
}

func (s *win32Sink) SendKey(vk uint16, scan uint16, extended bool, up bool) {
	if scan == 0 {
		scan = mapVirtualKey(vk)
	}
	var flags uint32
	if extended {
		flags |= KEYEVENTF_EXTENDEDKEY
	}
	if up {
		flags |= KEYEVENTF_KEYUP
	}
	in := INPUT{
		Type: INPUT_KEYBOARD,
		Ki: KEYBDINPUT{
			WVk:         vk,
			WScan:       scan,
			DwFlags:     flags,
			DwExtraInfo: keyBindrMagic,
		},
	}
	sendInputs([]INPUT{in})
}

func (s *win32Sink) SendCombo(specs []KeySpec) {
	if len(specs) == 0 {
		return
	}
	inputs := make([]INPUT, 0, len(specs)*2)
	for _, sp := range specs {
		var flags uint32
		if sp.Extended {
			flags |= KEYEVENTF_EXTENDEDKEY
		}
		inputs = append(inputs, INPUT{
			Type: INPUT_KEYBOARD,
			Ki: KEYBDINPUT{
				WVk:         sp.VK,
				WScan:       mapVirtualKey(sp.VK),
				DwFlags:     flags,
				DwExtraInfo: keyBindrMagic,
			},
		})
	}
	for i := len(specs) - 1; i >= 0; i-- {
		sp := specs[i]
		flags := uint32(KEYEVENTF_KEYUP)
		if sp.Extended {
			flags |= KEYEVENTF_EXTENDEDKEY
		}
		inputs = append(inputs, INPUT{
			Type: INPUT_KEYBOARD,
			Ki: KEYBDINPUT{
				WVk:         sp.VK,
				WScan:       mapVirtualKey(sp.VK),
				DwFlags:     flags,
				DwExtraInfo: keyBindrMagic,
			},
		})
	}
	sendInputs(inputs)
}

func (s *win32Sink) ArmTimer(ms uint32) {
	if s.tray != nil {
		s.tray.ArmTimer(ms)
	}
}

func (s *win32Sink) CancelTimer() {
	if s.tray != nil {
		s.tray.CancelTimer()
	}
}

var (
	globalHook   uintptr
	globalEngine *Engine
)

func lowLevelKeyboardProc(nCode int32, wParam uintptr, lParam uintptr) uintptr {
	if nCode >= 0 && globalEngine != nil {
		kbd := (*KBDLLHOOKSTRUCT)(unsafe.Pointer(lParam))
		isUp := wParam == WM_KEYUP || wParam == WM_SYSKEYUP || (kbd.Flags&LLKHF_UP) != 0
		ev := KeyEvent{
			VK:        uint16(kbd.VkCode),
			ScanCode:  uint16(kbd.ScanCode),
			Extended:  (kbd.Flags & LLKHF_EXTENDED) != 0,
			IsUp:      isUp,
			ExtraInfo: kbd.DwExtraInfo,
			Now:       time.Now(),
		}
		if globalEngine.HandleEvent(ev) {
			return 1
		}
	}
	return callNextHookEx(globalHook, nCode, wParam, lParam)
}

func main() {
	// Keep the hook + message loop pinned to a single OS thread as required by Win32.
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	// Ensure only one instance of KeyBindr runs at a time.
	mutex, ok := createSingleInstanceMutex(`Local\KeyBindr_SingleInstance`)
	if !ok {
		return
	}
	if mutex != 0 {
		defer kernel32.NewProc("CloseHandle").Call(mutex)
	}

	settingsPath := ResolveConfigPath("settings.json")
	mappingsPath := ResolveConfigPath("mappings.json")

	settings, err := LoadOrCreateSettings(settingsPath)
	if err != nil {
		log.Fatalf("settings error: %v", err)
	}
	if err := ApplyStartupSetting(settings.StartOnStartup); err != nil {
		// Non-fatal: continue running even if registry write fails.
		_ = err
	}

	rules, err := LoadOrCreateMappings(mappingsPath)
	if err != nil {
		log.Fatalf("mappings error: %v", err)
	}

	sink := &win32Sink{}
	engine := NewEngine(rules, settings, sink)
	globalEngine = engine

	tray, err := NewTrayApp(
		func() {
			engine.OnTimer()
		},
		func() {
			if globalHook != 0 {
				unhookWindowsHookEx(globalHook)
				globalHook = 0
			}
		},
	)
	if err != nil {
		os.Exit(1)
	}
	sink.tray = tray
	defer tray.Close()

	globalHook = setWindowsHookEx(
		WH_KEYBOARD_LL,
		syscall.NewCallback(lowLevelKeyboardProc),
		getModuleHandle(),
		0,
	)
	if globalHook == 0 {
		os.Exit(1)
	}
	defer func() {
		if globalHook != 0 {
			unhookWindowsHookEx(globalHook)
		}
	}()

	var msg MSG
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}
}
