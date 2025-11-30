//go:build windows

package main

import (
	"syscall"
	"unsafe"
)

// disableQuickEdit 禁用 Windows 控制台的 Quick Edit 模式
// Quick Edit 模式会导致程序在用户点击控制台时暂停
func disableQuickEdit() {
	kernel32 := syscall.NewLazyDLL("kernel32.dll")
	setConsoleMode := kernel32.NewProc("SetConsoleMode")
	getConsoleMode := kernel32.NewProc("GetConsoleMode")
	getStdHandle := kernel32.NewProc("GetStdHandle")

	handle, _, _ := getStdHandle.Call(uintptr(0xFFFFFFF6)) // STD_INPUT_HANDLE
	if handle == 0 {
		return
	}

	var mode uint32
	getConsoleMode.Call(handle, uintptr(unsafe.Pointer(&mode)))
	// 禁用 ENABLE_QUICK_EDIT_MODE (0x0040) 和 ENABLE_INSERT_MODE (0x0020)
	mode &^= 0x0040 | 0x0020
	// 启用 ENABLE_EXTENDED_FLAGS (0x0080)
	mode |= 0x0080
	setConsoleMode.Call(handle, uintptr(mode))
}
