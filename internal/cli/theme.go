package cli

import (
	"errors"
	"fmt"
	"io"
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
	return resolveTUIThemeWithCatalog(flagValue, flagSet, envValue, savedValue, dashboard.BuiltInThemeCatalog(), dashboard.ThemeCatalogLoadResult{})
}

func resolveTUIThemeWithCatalog(flagValue string, flagSet bool, envValue, savedValue string, catalog *dashboard.ThemeCatalog, loaded dashboard.ThemeCatalogLoadResult) (dashboard.Theme, error) {
	if catalog == nil {
		catalog = dashboard.BuiltInThemeCatalog()
	}
	resolveExplicit := func(value string) (dashboard.Theme, error) {
		theme, err := catalog.ResolveTheme(value)
		if err == nil {
			return theme, nil
		}
		if diagnostics := loaded.InvalidThemeDiagnostics(value); len(diagnostics) > 0 {
			return dashboard.Theme{}, fmt.Errorf("theme %q is invalid: %s", strings.TrimSpace(value), strings.Join(diagnostics, "; "))
		}
		return dashboard.Theme{}, err
	}
	if flagSet {
		if strings.TrimSpace(flagValue) == "" {
			return dashboard.Theme{}, errors.New("--theme requires a theme name or auto")
		}
		return resolveExplicit(flagValue)
	}
	if strings.TrimSpace(envValue) != "" {
		return resolveExplicit(envValue)
	}
	if strings.TrimSpace(savedValue) != "" {
		if theme, err := catalog.ResolveTheme(savedValue); err == nil {
			return theme, nil
		}
	}
	return dashboard.Theme{}, nil
}

func resolveCLITheme(flagValue string, flagSet bool) (dashboard.Theme, dashboard.ThemePersister, error) {
	theme, _, persister, err := resolveCLIThemeWithDiagnostics(flagValue, flagSet, io.Discard)
	return theme, persister, err
}

// resolveCLIThemeWithDiagnostics resolves precedence flag > environment >
// saved config > auto against the merged built-in and custom catalog, emits
// custom-theme diagnostics to errOut, and returns the persister injected into
// the TUI picker. It must only be called on TUI paths; non-TUI commands never
// read config or theme files.
func resolveCLIThemeWithDiagnostics(flagValue string, flagSet bool, errOut io.Writer) (dashboard.Theme, *dashboard.ThemeCatalog, dashboard.ThemePersister, error) {
	if errOut == nil {
		errOut = io.Discard
	}
	envValue := os.Getenv("AEROLATCH_THEME")
	override := flagSet || strings.TrimSpace(envValue) != ""
	var saved string
	var persister dashboard.ThemePersister
	catalog := dashboard.BuiltInThemeCatalog()
	var loaded dashboard.ThemeCatalogLoadResult
	store, storeErr := newThemeConfigStore()
	if storeErr != nil || store == nil {
		if storeErr == nil {
			storeErr = errors.New("config directory unavailable")
		}
		persister = failingThemePersister{err: storeErr}
	} else {
		persister = store
		loaded = dashboard.LoadThemeCatalog(store.ThemesDir())
		catalog = loaded.Catalog
		if catalog == nil {
			catalog = dashboard.BuiltInThemeCatalog()
		}
		for _, diagnostic := range loaded.Diagnostics {
			fmt.Fprintln(errOut, "theme: warning:", diagnostic)
		}
		if !override {
			saved = store.LoadTheme()
		}
	}
	theme, err := resolveTUIThemeWithCatalog(flagValue, flagSet, envValue, saved, catalog, loaded)
	if err != nil {
		return dashboard.Theme{}, catalog, nil, err
	}
	return theme, catalog, persister, nil
}
