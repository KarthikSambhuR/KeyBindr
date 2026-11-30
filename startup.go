package main

import (
	"fmt"
	"os"
	"syscall"
	"unsafe"
)

const (
	runRegistryPath = `Software\Microsoft\Windows\CurrentVersion\Run`
	startupAppName  = "KeyBindr"
)

// ApplyStartupSetting adds or removes KeyBindr from HKCU\...\Run based on enabled.
func ApplyStartupSetting(enabled bool) error {
	subkeyPtr, err := syscall.UTF16PtrFromString(runRegistryPath)
	if err != nil {
		return err
	}
	var hKey uintptr
	ret, _, _ := procRegOpenKeyExW.Call(
		HKEY_CURRENT_USER,
		uintptr(unsafe.Pointer(subkeyPtr)),
		0,
		KEY_SET_VALUE,
		uintptr(unsafe.Pointer(&hKey)),
	)
	if ret != 0 {
		return fmt.Errorf("RegOpenKeyExW failed with code %d", ret)
	}
	defer procRegCloseKey.Call(hKey)

	valNamePtr, err := syscall.UTF16PtrFromString(startupAppName)
	if err != nil {
		return err
	}

	if !enabled {
		// Ignore ERROR_FILE_NOT_FOUND (2) when already absent.
		ret, _, _ = procRegDeleteValueW.Call(hKey, uintptr(unsafe.Pointer(valNamePtr)))
		if ret != 0 && ret != 2 {
			return fmt.Errorf("RegDeleteValueW failed with code %d", ret)
		}
		return nil
	}

	exePath, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := `"` + exePath + `"`
	cmdUTF16, err := syscall.UTF16FromString(cmd)
	if err != nil {
		return err
	}
	byteLen := len(cmdUTF16) * 2
	ret, _, _ = procRegSetValueExW.Call(
		hKey,
		uintptr(unsafe.Pointer(valNamePtr)),
		0,
		REG_SZ,
		uintptr(unsafe.Pointer(&cmdUTF16[0])),
		uintptr(byteLen),
	)
	if ret != 0 {
		return fmt.Errorf("RegSetValueExW failed with code %d", ret)
	}
	return nil
}
