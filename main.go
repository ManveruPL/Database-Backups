package main

import (
	"context"
	"embed"
	"fmt"
	"os"

	"github.com/ManveruPL/Database-Backups/internal/crypto"
	"github.com/ManveruPL/Database-Backups/internal/storage"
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
	dbPath, err := storage.DefaultDBPath()
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to resolve database path: %v\n", err)
		os.Exit(1)
	}
	vault, err := crypto.OpenDefaultVault(storage.DefaultSaltPath(dbPath))
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to open credential vault: %v\n", err)
		os.Exit(1)
	}
	store, err := storage.Open(dbPath, vault)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Failed to open database: %v\n", err)
		os.Exit(1)
	}

	startMinimized := hasArg("--minimized")
	if settings, sErr := store.GetAppSettings(context.Background()); sErr == nil && settings.StartMinimized {
		startMinimized = true
	}

	app := NewApp(store, startMinimized)

	err = wails.Run(&options.App{
		Title:         "Database Backups",
		Width:         1220,
		Height:        780,
		MinWidth:      940,
		MinHeight:     620,
		StartHidden:   startMinimized,
		AssetServer:   &assetserver.Options{Assets: assets},
		OnStartup:     app.startup,
		OnBeforeClose: app.beforeClose,
		OnShutdown:    app.shutdown,
		Bind:          []any{app},
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Application error: %v\n", err)
		os.Exit(1)
	}
}
