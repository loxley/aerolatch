package cli

import (
	"errors"
	"os"
	"strings"

	"aerolatch/internal/config"
	"aerolatch/internal/dashboard"
)

// newThemeConfigStore is replaceable in tests for deterministic config roots.
var newThemeConfigStore = config.New

type failingThemePersister struct{ err error }

func (f failingThemePersister) SaveTheme(string) error {
	if f.err != nil {
		return f.err
	}
	return errors.New("theme persistence unavailable")
}

func resolveTUITheme(flagValue string, flagSet bool, envValue string) (dashboard.Theme, error) {
	return resolveTUIThemeWithConfig(flagValue, flagSet, envValue, "")
}

func resolveTUIThemeWithConfig(flagValue string, flagSet bool, envValue, savedValue string) (dashboard.Theme, error) {
	if flagSet {
		if strings.TrimSpace(flagValue) == "" {
			return dashboard.Theme{}, errors.New("--theme requires a theme name or auto")
		}
		return dashboard.ResolveTheme(flagValue)
	}
	if strings.TrimSpace(envValue) != "" {
		return dashboard.ResolveTheme(envValue)
	}
	if strings.TrimSpace(savedValue) != "" {
		if theme, err := dashboard.ResolveTheme(savedValue); err == nil {
			return theme, nil
		}
	}
	return dashboard.Theme{}, nil
}

// resolveCLITheme resolves precedence flag > environment > saved config > auto
// and returns the persister injected into the TUI picker. It must only be
// called on TUI paths; non-TUI commands never read the config file.
func resolveCLITheme(flagValue string, flagSet bool) (dashboard.Theme, dashboard.ThemePersister, error) {
	envValue := os.Getenv("AEROLATCH_THEME")
	override := flagSet || strings.TrimSpace(envValue) != ""
	var saved string
	var persister dashboard.ThemePersister
	store, storeErr := newThemeConfigStore()
	if storeErr != nil || store == nil {
		if storeErr == nil {
			storeErr = errors.New("config directory unavailable")
		}
		persister = failingThemePersister{err: storeErr}
	} else {
		persister = store
		if !override {
			saved = store.LoadTheme()
		}
	}
	theme, err := resolveTUIThemeWithConfig(flagValue, flagSet, envValue, saved)
	if err != nil {
		return dashboard.Theme{}, nil, err
	}
	return theme, persister, nil
}
