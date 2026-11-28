package main

import (
	"runtime"
	"syscall"
	"unsafe"
)

var moveFileEx = syscall.NewLazyDLL("kernel32.dll").NewProc("MoveFileExW")

func replaceFile(from, to string) error {
	source, err := syscall.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	destination, err := syscall.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	const replaceExisting = 1
	const writeThrough = 8
	result, _, callErr := moveFileEx.Call(uintptr(unsafe.Pointer(source)), uintptr(unsafe.Pointer(destination)), replaceExisting|writeThrough)
	runtime.KeepAlive(source)
	runtime.KeepAlive(destination)
	if result == 0 {
		return callErr
	}
	return nil
}
