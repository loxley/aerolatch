package dashboard

import (
	"aerolatch/internal/flight"

	tea "charm.land/bubbletea/v2"
)

// WebLauncher opens the loopback live browser view for the current tracking
// session. Launch returns the capability URL even when opening the local
// browser fails; the error is UI-safe and token-redacted.
type WebLauncher interface {
	Launch() (url string, openerErr error)
}

// DetailWebLauncherFactory creates one web launcher for a new nearby detail
// session. Returning nil disables the web key for that detail view.
type DetailWebLauncherFactory func(flight.Selection) WebLauncher

type webLaunchMsg struct {
	url string
	err error
}

func launchWebCommand(launcher WebLauncher) tea.Cmd {
	return func() tea.Msg {
		if launcher == nil {
			return webLaunchMsg{}
		}
		url, err := launcher.Launch()
		return webLaunchMsg{url: url, err: err}
	}
}

func closeWebLauncher(launcher WebLauncher) {
	if launcher == nil {
		return
	}
	switch closer := launcher.(type) {
	case interface{ Close() }:
		closer.Close()
	case interface{ Close() error }:
		_ = closer.Close()
	}
}
