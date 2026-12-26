package analysis

import (
	"unsafe"

	"golang.org/x/sys/windows"
)

func agentMemoryBytes() uint64 {
	proc := windows.NewLazySystemDLL("kernel32.dll").NewProc("GetPhysicallyInstalledSystemMemory")
	if proc.Find() != nil {
		return 0
	}
	var kib uint64
	if ok, _, _ := proc.Call(uintptr(unsafe.Pointer(&kib))); ok == 0 {
		return 0
	}
	return kib << 10
}
