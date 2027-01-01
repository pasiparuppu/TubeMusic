//go:build windows

package app

import (
	"hash/fnv"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"
)

var (
	modAdvapi32      = syscall.NewLazyDLL("advapi32.dll")
	procRegEnumKeyEx = modAdvapi32.NewProc("RegEnumKeyExW")
	procRegSetValue  = modAdvapi32.NewProc("RegSetValueExW")
)

const (
	notifyIconSettingsKey = `Control Panel\NotifyIconSettings`
	regErrNoMoreItems     = syscall.Errno(259)
)

// playTrayUID matches mygo's Windows tray numbering for an icon with ID.
func playTrayUID(id string) uint32 {
	h := fnv.New32a()
	h.Write([]byte(id))
	return h.Sum32() | 1<<31
}

// promotePlayTray promotes the Windows 11 notification-area Play/Pause icon
// out of the overflow menu onto the taskbar the first time Windows registers
// it (when IsPromoted is unset), while respecting an explicit user choice if
// IsPromoted is already present.
func promotePlayTray(id string) {
	exe, err := os.Executable()
	if err != nil || exe == "" {
		return
	}
	uid := playTrayUID(id)
	go func() {
		for _, delay := range []time.Duration{250 * time.Millisecond, 750 * time.Millisecond, 1500 * time.Millisecond} {
			time.Sleep(delay)
			if promoteNotifyIcon(exe, uid) {
				return
			}
		}
	}()
}

// promoteNotifyIcon finds the NotifyIconSettings subkey matching exe and uid
// and sets IsPromoted=1 if it has not been configured yet. Returns true once
// the matching subkey is found.
func promoteNotifyIcon(exe string, uid uint32) bool {
	rootPath, err := syscall.UTF16PtrFromString(notifyIconSettingsKey)
	if err != nil {
		return false
	}
	var root syscall.Handle
	if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, rootPath, 0, syscall.KEY_ENUMERATE_SUB_KEYS, &root) != nil {
		return false
	}
	defer syscall.RegCloseKey(root)

	baseSuffix := `\` + strings.ToLower(filepath.Base(exe))
	var nameBuf [256]uint16
	for idx := uint32(0); ; idx++ {
		n := uint32(len(nameBuf))
		r, _, _ := procRegEnumKeyEx.Call(
			uintptr(root),
			uintptr(idx),
			uintptr(unsafe.Pointer(&nameBuf[0])),
			uintptr(unsafe.Pointer(&n)),
			0, 0, 0, 0,
		)
		if syscall.Errno(r) == regErrNoMoreItems {
			break
		}
		if r != 0 {
			continue
		}
		subName := syscall.UTF16ToString(nameBuf[:n])
		subPath, err := syscall.UTF16PtrFromString(notifyIconSettingsKey + `\` + subName)
		if err != nil {
			continue
		}
		var sub syscall.Handle
		if syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, subPath, 0, syscall.KEY_READ|syscall.KEY_SET_VALUE, &sub) != nil {
			continue
		}
		gotUID, okUID := regReadDWORD(sub, "UID")
		gotExe, okExe := regReadString(sub, "ExecutablePath")
		matched := okUID && gotUID == uid && okExe && matchesTrayExe(gotExe, exe, baseSuffix)
		if matched {
			// Only promote when IsPromoted has never been set, so turning it
			// off in Windows Settings stays respected.
			if _, exists := regReadDWORD(sub, "IsPromoted"); !exists {
				val := uint32(1)
				valName, _ := syscall.UTF16PtrFromString("IsPromoted")
				procRegSetValue.Call(
					uintptr(sub),
					uintptr(unsafe.Pointer(valName)),
					0,
					syscall.REG_DWORD,
					uintptr(unsafe.Pointer(&val)),
					4,
				)
			}
			syscall.RegCloseKey(sub)
			return true
		}
		syscall.RegCloseKey(sub)
	}
	return false
}

// matchesTrayExe reports whether a NotifyIconSettings ExecutablePath matches
// exe: exact path match, or a Windows KnownFolder GUID path (starting with
// "{") ending with the same executable filename.
func matchesTrayExe(regPath, exe, baseSuffix string) bool {
	if strings.EqualFold(regPath, exe) {
		return true
	}
	return strings.HasPrefix(regPath, "{") && strings.HasSuffix(strings.ToLower(regPath), baseSuffix)
}

func regReadDWORD(key syscall.Handle, name string) (uint32, bool) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return 0, false
	}
	var v, typ uint32
	n := uint32(4)
	if syscall.RegQueryValueEx(key, p, nil, &typ, (*byte)(unsafe.Pointer(&v)), &n) != nil || typ != syscall.REG_DWORD {
		return 0, false
	}
	return v, true
}

func regReadString(key syscall.Handle, name string) (string, bool) {
	p, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false
	}
	var typ, n uint32
	if syscall.RegQueryValueEx(key, p, nil, &typ, nil, &n) != nil || (typ != syscall.REG_SZ && typ != syscall.REG_EXPAND_SZ) || n < 2 {
		return "", false
	}
	buf := make([]uint16, n/2)
	if syscall.RegQueryValueEx(key, p, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &n) != nil {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}
