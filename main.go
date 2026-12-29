package main

import (
	"embed"
	"fmt"
	"os"

	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
)

//go:embed all:frontend/dist
var assets embed.FS

func hasArg(flag string) bool {
	for _, a := range os.Args[1:] {
		if a == flag {
			return true
		}
	}
	return false
}

func main() {
	startMinimized := hasArg("--minimized")
	app := NewApp(startMinimized)

	err := wails.Run(&options.App{
		Title:         "Database Backups",
		Width:         1220,
		Height:        780,
		MinWidth:      940,
		MinHeight:     620,
		StartHidden:   startMinimized,
		AssetServer:   &assetserver.Options{Assets: assets},
		OnStartup:     app.startup,
		OnBeforeClose: app.beforeClose,
		OnShutdown: app.shutdown,
		SingleInstanceLock: &options.SingleInstanceLock{
			UniqueId:               "com.manverupl.databasebackups",
			OnSecondInstanceLaunch: app.onSecondInstanceLaunch,
		},
		Bind: []any{app},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Application error: %v\n", err)
		os.Exit(1)
	}
}
