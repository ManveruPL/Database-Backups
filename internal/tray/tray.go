package tray

import (
	"sync"

	"github.com/energye/systray"
)

// Callbacks connects system tray actions to the host Wails application.
type Callbacks struct {
	OnShow      func()
	OnRunAllDue func()
	OnQuit      func()
}

// Controller manages the cross-platform system tray icon and menu lifecycle.
type Controller struct {
	cb      Callbacks
	mu      sync.Mutex
	started bool
	ready   bool
	tooltip string
	endFn   func()
}

// New creates a tray Controller with the given action callbacks.
func New(cb Callbacks) *Controller {
	return &Controller{
		cb:      cb,
		tooltip: "Netivo DB Backup",
	}
}

// UpdateTooltip safely updates the tray icon hover tooltip text.
// If the tray is not ready yet, the text is queued and applied onReady.
func (c *Controller) UpdateTooltip(text string) {
	if text == "" {
		text = "Netivo DB Backup"
	}
	c.mu.Lock()
	c.tooltip = text
	ready := c.ready
	c.mu.Unlock()
	if ready {
		systray.SetTooltip(text)
	}
}

func (c *Controller) setupMenu(iconBytes []byte) {
	systray.SetIcon(iconBytes)
	systray.SetTitle("Netivo DB Backup")

	c.mu.Lock()
	c.ready = true
	tip := c.tooltip
	c.mu.Unlock()
	systray.SetTooltip(tip)

	systray.SetOnClick(func(_ systray.IMenu) {
		if c.cb.OnShow != nil {
			c.cb.OnShow()
		}
	})
	systray.SetOnDClick(func(_ systray.IMenu) {
		if c.cb.OnShow != nil {
			c.cb.OnShow()
		}
	})

	openItem := systray.AddMenuItem("Open Netivo DB Backup", "Show the main application window")
	openItem.Click(func() {
		if c.cb.OnShow != nil {
			c.cb.OnShow()
		}
	})

	runDueItem := systray.AddMenuItem("Run All Due", "Trigger overdue scheduled backups now")
	runDueItem.Click(func() {
		if c.cb.OnRunAllDue != nil {
			c.cb.OnRunAllDue()
		}
	})

	systray.AddSeparator()

	quitItem := systray.AddMenuItem("Quit", "Exit Netivo DB Backup and stop the scheduler")
	quitItem.Click(func() {
		if c.cb.OnQuit != nil {
			c.cb.OnQuit()
		}
	})
}
