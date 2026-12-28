//go:build windows

package tray

import (
	_ "embed"
	"runtime"

	"github.com/energye/systray"
)

//go:embed icon_windows.ico
var trayIcon []byte

// Start launches the Win32 system tray loop on its own OS-locked goroutine
// so it runs cleanly alongside Wails v2's WebView2 loop.
func (c *Controller) Start() {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	c.mu.Unlock()

	go func() {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		systray.Run(func() {
			c.setupMenu(trayIcon)
		}, func() {
			c.mu.Lock()
			c.ready = false
			c.mu.Unlock()
		})
	}()
}

// Stop terminates the Windows system tray loop.
func (c *Controller) Stop() {
	c.mu.Lock()
	started := c.started
	c.started = false
	c.ready = false
	c.mu.Unlock()
	if started {
		systray.Quit()
	}
}
