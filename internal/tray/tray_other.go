//go:build !windows

package tray

import (
	_ "embed"

	"github.com/energye/systray"
)

//go:embed icon_other.png
var trayIcon []byte

// Start initializes energye/systray in external-loop mode so it does not conflict
// with Wails v2's Cocoa (macOS) or GTK (Linux) main loop.
func (c *Controller) Start() {
	c.mu.Lock()
	if c.started {
		c.mu.Unlock()
		return
	}
	c.started = true
	c.mu.Unlock()

	startFn, endFn := systray.RunWithExternalLoop(func() {
		c.setupMenu(trayIcon)
	}, func() {
		c.mu.Lock()
		c.ready = false
		c.mu.Unlock()
	})
	c.mu.Lock()
	c.endFn = endFn
	c.mu.Unlock()
	startFn()
}

// Stop tears down the external-loop system tray.
func (c *Controller) Stop() {
	c.mu.Lock()
	endFn := c.endFn
	c.endFn = nil
	c.started = false
	c.ready = false
	c.mu.Unlock()
	if endFn != nil {
		endFn()
	}
}
