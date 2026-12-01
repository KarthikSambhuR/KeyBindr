package main

import (
	"syscall"
	"unsafe"
)

const (
	wmTrayCallback = WM_APP + 1
	menuExitID     = 1001
	trayTimerID    = 1
)

type TrayApp struct {
	hwnd      uintptr
	hIcon     uintptr
	nid       NOTIFYICONDATAW
	onTimer   func()
	onDestroy func()
}

var activeTrayApp *TrayApp

func NewTrayApp(onTimer func(), onDestroy func()) (*TrayApp, error) {
	app := &TrayApp{
		onTimer:   onTimer,
		onDestroy: onDestroy,
	}
	activeTrayApp = app

	hInst := getModuleHandle()
	className, err := syscall.UTF16PtrFromString("KeyBindrTrayClass")
	if err != nil {
		return nil, err
	}

	wc := WNDCLASSEXW{
		CbSize:        uint32(unsafe.Sizeof(WNDCLASSEXW{})),
		LpfnWndProc:   syscall.NewCallback(trayWndProc),
		HInstance:     hInst,
		LpszClassName: className,
	}
	procRegisterClassExW.Call(uintptr(unsafe.Pointer(&wc)))

	winName, _ := syscall.UTF16PtrFromString("KeyBindr")
	hwnd, _, err := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		uintptr(unsafe.Pointer(winName)),
		0,
		0, 0, 0, 0,
		0, 0, hInst, 0,
	)
	if hwnd == 0 {
		return nil, err
	}
	app.hwnd = hwnd
	app.hIcon = loadAppIcon(hInst)

	tip, _ := syscall.UTF16FromString("KeyBindr")
	app.nid = NOTIFYICONDATAW{
		CbSize:           uint32(unsafe.Sizeof(NOTIFYICONDATAW{})),
		HWnd:             hwnd,
		UID:              1,
		UFlags:           NIF_MESSAGE | NIF_ICON | NIF_TIP,
		UCallbackMessage: wmTrayCallback,
		HIcon:            app.hIcon,
	}
	copy(app.nid.SzTip[:], tip)

	procShellNotifyIconW.Call(NIM_ADD, uintptr(unsafe.Pointer(&app.nid)))
	return app, nil
}

func (t *TrayApp) ArmTimer(ms uint32) {
	if t.hwnd != 0 {
		setTimer(t.hwnd, trayTimerID, ms)
	}
}

func (t *TrayApp) CancelTimer() {
	if t.hwnd != 0 {
		killTimer(t.hwnd, trayTimerID)
	}
}

func (t *TrayApp) Close() {
	if t.hwnd != 0 {
		procShellNotifyIconW.Call(NIM_DELETE, uintptr(unsafe.Pointer(&t.nid)))
		procDestroyWindow.Call(t.hwnd)
		t.hwnd = 0
	}
	if t.hIcon != 0 {
		procDestroyIcon.Call(t.hIcon)
		t.hIcon = 0
	}
}

func trayWndProc(hwnd uintptr, msg uint32, wParam, lParam uintptr) uintptr {
	switch msg {
	case wmTrayCallback:
		if lParam == WM_LBUTTONUP || lParam == WM_RBUTTONUP {
			showExitMenu(hwnd)
		}
		return 0
	case WM_COMMAND:
		if uint32(wParam&0xFFFF) == menuExitID {
			if activeTrayApp != nil {
				activeTrayApp.Close()
			}
			procPostQuitMessage.Call(0)
			return 0
		}
	case WM_TIMER:
		if wParam == trayTimerID && activeTrayApp != nil {
			activeTrayApp.CancelTimer()
			if activeTrayApp.onTimer != nil {
				activeTrayApp.onTimer()
			}
		}
		return 0
	case WM_DESTROY:
		if activeTrayApp != nil && activeTrayApp.onDestroy != nil {
			activeTrayApp.onDestroy()
		}
		procPostQuitMessage.Call(0)
		return 0
	}
	r, _, _ := procDefWindowProcW.Call(hwnd, uintptr(msg), wParam, lParam)
	return r
}

func showExitMenu(hwnd uintptr) {
	hMenu, _, _ := procCreatePopupMenu.Call()
	if hMenu == 0 {
		return
	}
	defer procDestroyMenu.Call(hMenu)

	exitText, _ := syscall.UTF16PtrFromString("Exit")
	procAppendMenuW.Call(hMenu, MF_STRING, menuExitID, uintptr(unsafe.Pointer(exitText)))

	var pt POINT
	procGetCursorPos.Call(uintptr(unsafe.Pointer(&pt)))
	procSetForegroundWindow.Call(hwnd)
	procTrackPopupMenu.Call(
		hMenu,
		TPM_BOTTOMALIGN|TPM_LEFTALIGN|TPM_RIGHTBUTTON,
		uintptr(pt.X),
		uintptr(pt.Y),
		0,
		hwnd,
		0,
	)
}

func loadAppIcon(hInst uintptr) uintptr {
	// Resource ID 1 is embedded from icon.ico via rsrc_windows_amd64.syso.
	hIcon, _, _ := procLoadImageW.Call(
		hInst,
		uintptr(1),
		IMAGE_ICON,
		0,
		0,
		LR_DEFAULTSIZE|LR_SHARED,
	)
	if hIcon != 0 {
		return hIcon
	}
	return createTrayIcon()
}

// createTrayIcon builds a fallback 16x16 monochrome [ ] + [ ] icon in memory.
func createTrayIcon() uintptr {
	const w, h = 16, 16
	pixels := make([]uint32, w*h)
	const (
		bg    = 0xFF000000
		white = 0xFFFFFFFF
	)
	for i := range pixels {
		pixels[i] = bg
	}
	// Left solid keycap (x: 1..5, y: 5..10)
	for y := 5; y <= 10; y++ {
		for x := 1; x <= 5; x++ {
			pixels[y*w+x] = white
		}
	}
	// Plus sign (center at x=8, y=7..8)
	pixels[7*w+7] = white
	pixels[7*w+8] = white
	pixels[7*w+9] = white
	pixels[6*w+8] = white
	pixels[8*w+8] = white
	// Right hollow keycap (x: 11..14, y: 5..10)
	for y := 5; y <= 10; y++ {
		for x := 11; x <= 14; x++ {
			if y == 5 || y == 10 || x == 11 || x == 14 {
				pixels[y*w+x] = white
			}
		}
	}

	hbmColor, _, _ := procCreateBitmap.Call(w, h, 1, 32, uintptr(unsafe.Pointer(&pixels[0])))
	maskBits := make([]byte, (w*h)/8)
	hbmMask, _, _ := procCreateBitmap.Call(w, h, 1, 1, uintptr(unsafe.Pointer(&maskBits[0])))

	ii := ICONINFO{
		FIcon:    1,
		HbmMask:  hbmMask,
		HbmColor: hbmColor,
	}
	hIcon, _, _ := procCreateIconIndirect.Call(uintptr(unsafe.Pointer(&ii)))
	if hbmColor != 0 {
		procDeleteObject.Call(hbmColor)
	}
	if hbmMask != 0 {
		procDeleteObject.Call(hbmMask)
	}
	return hIcon
}
