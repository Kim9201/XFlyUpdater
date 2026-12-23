//go:build windows

package main

import (
	"math"
	"syscall"
	"unsafe"
)

type rect struct {
	Left, Top, Right, Bottom int32
}

// preferredWindowSize aims at roughly one sixth of the usable desktop area.
// The aspect ratio stays close to 3:2 so the compact update list remains
// readable without turning into a tall narrow panel.
//
// On this high-DPI test machine Wails scales the initial dimensions passed to
// options.App before creating the native window. Dividing by the empirically
// measured virtualised scale yields a native window of about 1500x1012 physical
// pixels on a 3840x2280 work area (roughly one sixth of the screen). The page
// itself fills 100% of the WebView viewport, so WebView2 applies the real DPI.
func preferredWindowSize() (int, int) {
	user32 := syscall.NewLazyDLL("user32.dll")
	const spiGetWorkArea = 0x0030
	var work rect
	ok, _, _ := user32.NewProc("SystemParametersInfoW").Call(spiGetWorkArea, 0, uintptr(unsafe.Pointer(&work)), 0)
	if ok == 0 {
		return 640, 426
	}
	sw, sh := float64(work.Right-work.Left), float64(work.Bottom-work.Top)
	if sw <= 0 || sh <= 0 {
		return 640, 426
	}
	// Two managed products make a slightly wider, shorter window feel better
	// while still keeping the area at roughly one sixth of the work area.
	const aspect = 1.94
	area := sw * sh / 6.0
	w := int(math.Round(math.Sqrt(area * aspect)))
	h := int(math.Round(float64(w) / aspect))
	if w < 600 {
		w = 600
		h = int(math.Round(float64(w) / aspect))
	}
	if w > 820 {
		w = 820
		h = int(math.Round(float64(w) / aspect))
	}
	// Empirically measured ratio between requested Wails dimensions and the
	// native outer window on this Windows DPI configuration.
	const wailsInitialScale = 1.366667
	return int(math.Round(float64(w) / wailsInitialScale)), int(math.Round(float64(h) / wailsInitialScale))
}
