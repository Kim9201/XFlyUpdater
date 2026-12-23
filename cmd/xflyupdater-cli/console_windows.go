//go:build windows

package main

import "golang.org/x/sys/windows"

func enableConsoleUTF8() {
	// Best effort: when launched by double-click, use UTF-8 for Chinese output.
	_ = windows.SetConsoleOutputCP(65001)
	_ = windows.SetConsoleCP(65001)
}
