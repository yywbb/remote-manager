//go:build !windows

package main

// disableQuickEdit 在非 Windows 平台上不执行任何操作
func disableQuickEdit() {}
