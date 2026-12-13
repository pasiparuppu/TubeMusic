//go:build windows && (amd64 || arm64)

package widevine

import (
	"fmt"
	"syscall"
	"unsafe"
)

const loadWithAlteredSearchPath = 0x00000008

var (
	modKernel32        = syscall.NewLazyDLL("kernel32.dll")
	procLoadLibraryExW = modKernel32.NewProc("LoadLibraryExW")
)

func openLibrary(path string) (uintptr, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	r1, _, callErr := procLoadLibraryExW.Call(uintptr(unsafe.Pointer(p)), 0, loadWithAlteredSearchPath)
	if r1 == 0 {
		return 0, fmt.Errorf("LoadLibraryExW(%q): %w", path, callErr)
	}
	return r1, nil
}

func librarySymbol(handle uintptr, name string) (uintptr, error) {
	return syscall.GetProcAddress(syscall.Handle(handle), name)
}

func newCallback(fn any) uintptr {
	return syscall.NewCallback(fn)
}

func callC(fn uintptr, args ...uintptr) uintptr {
	r1, _, _ := syscall.SyscallN(fn, args...)
	return r1
}
