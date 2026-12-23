package main

import (
	"embed"
	"fmt"
	"log"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/options/windows"
)

//go:embed all:frontend/dist
var assets embed.FS

func main() {
	root, err := dataDirectory()
	if err != nil {
		log.Fatal(err)
	}
	width, height := preferredWindowSize()
	app := NewApp(root)
	// The initial background matches the light theme; the UI sets the saved
	// palette before the hidden window is shown.
	background := &options.RGBA{R: 0xF8, G: 0xF6, B: 0xF0, A: 1}
	err = wails.Run(&options.App{
		Title:            "XFlyUpdater",
		Width:            width,
		Height:           height,
		MinWidth:         width,
		MinHeight:        height,
		MaxWidth:         width,
		MaxHeight:        height,
		DisableResize:    true,
		Frameless:        true,
		StartHidden:      true,
		BackgroundColour: background,
		AssetServer:      &assetserver.Options{Assets: assets},
		OnStartup:        app.startup,
		OnDomReady:       app.domReady,
		Bind:             []interface{}{app},
		Windows: &windows.Options{
			WebviewUserDataPath:               root + string(os.PathSeparator) + "webview",
			DisableFramelessWindowDecorations: false,
			IsZoomControlEnabled:              false,
			DisablePinchZoom:                  true,
		},
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "XFS Update Center:", err)
		os.Exit(1)
	}
}
