package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"aerolatch/internal/config"
)

func useTestThemeConfigRoot(t *testing.T) {
	t.Helper()
	root := os.Getenv("AEROLATCH_TEST_CONFIG_ROOT")
	if root == "" {
		return
	}
	original := newThemeConfigStore
	newThemeConfigStore = func() (*config.Store, error) { return config.NewAt(root), nil }
	t.Cleanup(func() { newThemeConfigStore = original })
}

func TestResolveTUIThemePrecedenceAndValidation(t *testing.T) {
	theme, err := resolveTUITheme("  NoRd  ", true, "dracula")
	if err != nil || theme.Name() != "nord" {
		t.Fatalf("flag precedence = %q, %v", theme.Name(), err)
	}
	theme, err = resolveTUITheme("", false, "  DRACULA ")
	if err != nil || theme.Name() != "dracula" {
		t.Fatalf("env precedence = %q, %v", theme.Name(), err)
	}
	theme, err = resolveTUITheme("", false, "   ")
	if err != nil || theme.Name() != "auto" {
		t.Fatalf("blank env = %q, %v", theme.Name(), err)
	}
	if _, err := resolveTUITheme("  ", true, "nord"); err == nil || !strings.Contains(err.Error(), "theme name") {
		t.Fatalf("blank explicit flag error = %v", err)
	}
	for _, tc := range []struct {
		flagSet bool
		flag    string
		env     string
	}{
		{true, "unknown-theme", "nord"},
		{false, "", "unknown-theme"},
	} {
		_, err := resolveTUITheme(tc.flag, tc.flagSet, tc.env)
		if err == nil || !strings.Contains(err.Error(), "unknown-theme") || !strings.Contains(err.Error(), "catppuccin-mocha") {
			t.Fatalf("invalid theme error = %v", err)
		}
	}
}

func TestCLIThemeFlagValidationAndNonTUIIgnore(t *testing.T) {
	commands := []struct {
		name string
		args []string
	}{
		{"track", []string{"track", "--hex", "abc001"}},
		{"nearby", []string{"nearby", "--lat", "59.33", "--lon", "18.07"}},
		{"replay", []string{"replay", "missing.ndjson"}},
	}
	for _, tc := range commands {
		t.Run(tc.name+"/flag requires tui", func(t *testing.T) {
			var out, errOut bytes.Buffer
			args := append(append([]string{}, tc.args...), "--theme", "nord")
			err := Run(context.Background(), args, &out, &errOut)
			if err == nil || !strings.Contains(err.Error(), "--theme requires --tui") {
				t.Fatalf("error = %v", err)
			}
		})
		t.Run(tc.name+"/explicit blank", func(t *testing.T) {
			var out, errOut bytes.Buffer
			args := append(append([]string{}, tc.args...), "--tui", "--theme", "   ")
			err := Run(context.Background(), args, &out, &errOut)
			if err == nil || !strings.Contains(err.Error(), "theme name") {
				t.Fatalf("error = %v", err)
			}
		})
		t.Run(tc.name+"/invalid flag", func(t *testing.T) {
			var out, errOut bytes.Buffer
			args := append(append([]string{}, tc.args...), "--tui", "--theme", "bad-theme")
			err := Run(context.Background(), args, &out, &errOut)
			if err == nil || !strings.Contains(err.Error(), "bad-theme") || !strings.Contains(err.Error(), "dracula") {
				t.Fatalf("error = %v", err)
			}
		})
		t.Run(tc.name+"/invalid env with tui", func(t *testing.T) {
			t.Setenv("AEROLATCH_THEME", "bad-env")
			var out, errOut bytes.Buffer
			args := append(append([]string{}, tc.args...), "--tui")
			err := Run(context.Background(), args, &out, &errOut)
			if err == nil || !strings.Contains(err.Error(), "bad-env") || !strings.Contains(err.Error(), "solarized-light") {
				t.Fatalf("error = %v", err)
			}
		})
	}
	// Non-TUI paths ignore invalid AEROLATCH_THEME and fail only for their real input validation.
	t.Setenv("AEROLATCH_THEME", "invalid-env-theme")
	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"track", []string{"track", "!", "--once"}, "flight number"},
		{"nearby", []string{"nearby", "--lat", "999", "--lon", "18", "--once"}, "coordinates"},
		{"replay", []string{"replay", "missing-file.ndjson", "--summary"}, "missing-file.ndjson"},
	} {
		t.Run(tc.name+"/non-tui ignores env", func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := Run(context.Background(), tc.args, &out, &errOut)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v", err)
			}
			if strings.Contains(err.Error(), "invalid-env-theme") || strings.Contains(err.Error(), "catppuccin") {
				t.Fatalf("non-TUI path leaked theme validation: %v", err)
			}
		})
	}
}

func withThemeConfigRoot(t *testing.T, root string) {
	t.Helper()
	original := newThemeConfigStore
	newThemeConfigStore = func() (*config.Store, error) { return config.NewAt(root), nil }
	t.Cleanup(func() { newThemeConfigStore = original })
}

func TestResolveTUIThemeConfigPrecedenceAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name    string
		flag    string
		flagSet bool
		env     string
		saved   string
		want    string
		wantErr bool
	}{
		{name: "flag over env and saved", flag: "nord", flagSet: true, env: "dracula", saved: "tokyo-night", want: "nord"},
		{name: "env over saved", env: " DRACULA ", saved: "tokyo-night", want: "dracula"},
		{name: "saved over auto", env: "  ", saved: "gruvbox-light", want: "gruvbox-light"},
		{name: "blank env falls through to saved", env: "   ", saved: "dracula", want: "dracula"},
		{name: "blank env and no saved is auto", env: "   ", saved: "  ", want: "auto"},
		{name: "unknown saved falls back to auto", saved: "not-a-theme", want: "auto"},
		{name: "invalid saved type/empty string falls back", saved: "", want: "auto"},
		{name: "flag auto overrides saved", flag: "auto", flagSet: true, saved: "dracula", want: "auto"},
		{name: "blank explicit flag rejected", flag: "  ", flagSet: true, saved: "dracula", wantErr: true},
		{name: "invalid env rejected even with saved", env: "bad-env", saved: "dracula", wantErr: true},
		{name: "invalid flag rejected even with saved", flag: "bad-flag", flagSet: true, saved: "dracula", wantErr: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			theme, err := resolveTUIThemeWithConfig(tc.flag, tc.flagSet, tc.env, tc.saved)
			if tc.wantErr {
				if err == nil {
					t.Fatalf("error = nil, theme=%q", theme.Name())
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if theme.Name() != tc.want {
				t.Fatalf("theme = %q, want %q", theme.Name(), tc.want)
			}
		})
	}
}

func TestResolveCLIThemeUsesTempConfigAndPersister(t *testing.T) {
	root := t.TempDir()
	withThemeConfigRoot(t, root)
	store := config.NewAt(root)
	if err := os.WriteFile(store.Path(), []byte(`{"unknown":{"keep":true},"theme":"unknown-value"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AEROLATCH_THEME", "")
	theme, persister, err := resolveCLITheme("", false)
	if err != nil {
		t.Fatal(err)
	}
	if theme.Name() != "auto" {
		t.Fatalf("invalid saved theme resolved to %q, want auto", theme.Name())
	}
	if persister == nil {
		t.Fatal("nil persister")
	}
	if err := persister.SaveTheme("nord"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"keep": true`) || !strings.Contains(string(data), `"theme": "nord"`) {
		t.Fatalf("saved config = %s", data)
	}
	theme, _, err = resolveCLITheme("", false)
	if err != nil || theme.Name() != "nord" {
		t.Fatalf("saved config theme = %q, %v", theme.Name(), err)
	}
	t.Setenv("AEROLATCH_THEME", "  tokyo-night  ")
	theme, _, err = resolveCLITheme("", false)
	if err != nil || theme.Name() != "tokyo-night" {
		t.Fatalf("env override theme = %q, %v", theme.Name(), err)
	}
	theme, _, err = resolveCLITheme("dracula", true)
	if err != nil || theme.Name() != "dracula" {
		t.Fatalf("flag override theme = %q, %v", theme.Name(), err)
	}
	// Saving from the picker must not override explicit flag/env precedence later.
	if err := store.SaveTheme("solarized-light"); err != nil {
		t.Fatal(err)
	}
	theme, _, err = resolveCLITheme("", false)
	if err != nil || theme.Name() != "tokyo-night" {
		t.Fatalf("env precedence after save = %q, %v", theme.Name(), err)
	}
	t.Setenv("AEROLATCH_THEME", "   ")
	theme, _, err = resolveCLITheme("", false)
	if err != nil || theme.Name() != "solarized-light" {
		t.Fatalf("blank env saved fallback = %q, %v", theme.Name(), err)
	}
}

func TestResolveCLIThemeExplicitAutoOverridesSavedConfig(t *testing.T) {
	root := t.TempDir()
	withThemeConfigRoot(t, root)
	store := config.NewAt(root)
	saved := []byte(`{"theme":"solarized-light","keep":true}`)
	if err := os.WriteFile(store.Path(), saved, 0o600); err != nil {
		t.Fatal(err)
	}
	assertSavedConfigUnchanged := func() {
		t.Helper()
		data, err := os.ReadFile(store.Path())
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(data, saved) {
			t.Fatalf("saved config changed: %q, want %q", data, saved)
		}
	}

	t.Setenv("AEROLATCH_THEME", "")
	theme, _, err := resolveCLITheme("", false)
	if err != nil || theme.Name() != "solarized-light" {
		t.Fatalf("saved config theme = %q, %v", theme.Name(), err)
	}
	assertSavedConfigUnchanged()

	theme, _, err = resolveCLITheme("auto", true)
	if err != nil || theme.Name() != "auto" {
		t.Fatalf("explicit --theme auto = %q, %v", theme.Name(), err)
	}
	assertSavedConfigUnchanged()

	t.Setenv("AEROLATCH_THEME", "auto")
	theme, _, err = resolveCLITheme("", false)
	if err != nil || theme.Name() != "auto" {
		t.Fatalf("explicit AEROLATCH_THEME=auto = %q, %v", theme.Name(), err)
	}
	assertSavedConfigUnchanged()

	t.Setenv("AEROLATCH_THEME", "")
	theme, _, err = resolveCLITheme("", false)
	if err != nil || theme.Name() != "solarized-light" {
		t.Fatalf("saved config after explicit auto = %q, %v", theme.Name(), err)
	}
	assertSavedConfigUnchanged()
}

func TestResolveCLIThemeMalformedConfigFallsBackAndRefusesSave(t *testing.T) {
	root := t.TempDir()
	withThemeConfigRoot(t, root)
	store := config.NewAt(root)
	malformed := []byte(`{"theme":`)
	if err := os.WriteFile(store.Path(), malformed, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AEROLATCH_THEME", "")
	theme, persister, err := resolveCLITheme("", false)
	if err != nil {
		t.Fatal(err)
	}
	if theme.Name() != "auto" {
		t.Fatalf("malformed config theme = %q, want auto", theme.Name())
	}
	if persister == nil {
		t.Fatal("nil persister")
	}
	if err := persister.SaveTheme("dracula"); err == nil {
		t.Fatal("malformed config was overwritten")
	}
	after, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	if string(after) != string(malformed) {
		t.Fatalf("malformed config changed: %q", after)
	}
}

func TestResolveCLIThemeStoreFailureAndFailingPersister(t *testing.T) {
	original := newThemeConfigStore
	newThemeConfigStore = func() (*config.Store, error) { return nil, errors.New("no config root") }
	t.Cleanup(func() { newThemeConfigStore = original })
	t.Setenv("AEROLATCH_THEME", "")
	theme, persister, err := resolveCLITheme("", false)
	if err != nil || theme.Name() != "auto" {
		t.Fatalf("store failure startup = %q, %v", theme.Name(), err)
	}
	if persister == nil || persister.SaveTheme("dracula") == nil || !strings.Contains(persister.SaveTheme("dracula").Error(), "no config root") {
		t.Fatal("store failure did not surface through persister")
	}
}

func TestCLINonTUICommandsDoNotAccessThemeConfig(t *testing.T) {
	original := newThemeConfigStore
	calls := 0
	newThemeConfigStore = func() (*config.Store, error) {
		calls++
		return nil, errors.New("non-TUI accessed config")
	}
	t.Cleanup(func() { newThemeConfigStore = original })
	t.Setenv("AEROLATCH_THEME", "invalid-env")
	for _, tc := range []struct {
		name string
		args []string
	}{
		{name: "track once", args: []string{"track", "!", "--once"}},
		{name: "nearby once", args: []string{"nearby", "--lat", "999", "--lon", "18", "--once"}},
		{name: "replay summary", args: []string{"replay", filepath.Join(t.TempDir(), "missing.ndjson"), "--summary"}},
		{name: "theme requires tui", args: []string{"track", "--hex", "abc001", "--theme", "nord"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			err := Run(context.Background(), tc.args, &out, &errOut)
			if err == nil {
				t.Fatal("command succeeded, want validation error")
			}
			if strings.Contains(err.Error(), "non-TUI accessed config") || strings.Contains(err.Error(), "invalid-env") {
				t.Fatalf("unexpected config/theme error: %v", err)
			}
		})
	}
	if calls != 0 {
		t.Fatalf("non-TUI paths constructed config store %d times", calls)
	}
}

const cliHarborNightTheme = `{
  "name": "Harbor Night",
  "extends": "tokyo-night",
  "colors": {
    "accent": "#94E2D5",
    "brand": "#89B4FA"
  }
}`

const cliRosePineDawnTheme = `{
  "name": "Rosé Pine Dawn",
  "colors": {
    "canvas": "#FAF4ED",
    "surface": "#F2E9E1",
    "surfaceSelected": "#DDD7D6",
    "rule": "#CECACD",
    "ink": "#464261",
    "muted": "#6A6783",
    "subtle": "#8A8498",
    "accent": "#286983",
    "brand": "#785F94",
    "good": "#42717A",
    "warn": "#975D10",
    "bad": "#A44F67"
  }
}`

func writeCLIThemeFile(t *testing.T, root, name, content string) string {
	t.Helper()
	dir := filepath.Join(root, "themes")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func writeCLIConfig(t *testing.T, root string, content []byte) string {
	t.Helper()
	path := config.NewAt(root).Path()
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestResolveCLIThemeCustomCatalogDiagnosticsAndPersistence(t *testing.T) {
	root := t.TempDir()
	withThemeConfigRoot(t, root)
	writeCLIThemeFile(t, root, "harbor-night.json", cliHarborNightTheme)
	writeCLIThemeFile(t, root, "rose-pine-dawn.json", cliRosePineDawnTheme)
	writeCLIThemeFile(t, root, "broken.json", `{"name":"Broken"}`)
	configPath := writeCLIConfig(t, root, []byte(`{"theme":"harbor-night","keep":"yes"}`))
	t.Setenv("AEROLATCH_THEME", "")

	var errOut bytes.Buffer
	theme, catalog, persister, err := resolveCLIThemeWithDiagnostics("", false, &errOut)
	if err != nil {
		t.Fatal(err)
	}
	if theme.Name() != "harbor-night" {
		t.Fatalf("saved custom theme = %q", theme.Name())
	}
	if catalog == nil {
		t.Fatal("nil custom catalog")
	}
	for _, id := range []string{"harbor-night", "rose-pine-dawn"} {
		entry, ok := catalog.Lookup(id)
		if !ok || entry.Source != "custom" {
			t.Fatalf("catalog custom %q = %+v, ok=%v", id, entry, ok)
		}
	}
	if _, ok := catalog.Lookup("broken"); ok {
		t.Fatal("invalid custom theme loaded")
	}
	warnings := errOut.String()
	if !strings.Contains(warnings, "theme: warning:") || !strings.Contains(warnings, `theme "broken.json"`) || !strings.Contains(warnings, "missing required tokens:") {
		t.Fatalf("diagnostics output = %q", warnings)
	}
	if strings.Contains(warnings, "harbor-night.json") || strings.Contains(warnings, "rose-pine-dawn.json") {
		t.Fatalf("valid theme produced warning: %q", warnings)
	}
	if persister == nil {
		t.Fatal("nil persister")
	}
	if err := persister.SaveTheme("rose-pine-dawn"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]any
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	if document["theme"] != "rose-pine-dawn" || document["keep"] != "yes" {
		t.Fatalf("saved config = %s", data)
	}
	theme, _, _, err = resolveCLIThemeWithDiagnostics("", false, io.Discard)
	if err != nil || theme.Name() != "rose-pine-dawn" {
		t.Fatalf("saved replacement = %q, %v", theme.Name(), err)
	}
	theme, _, _, err = resolveCLIThemeWithDiagnostics("harbor-night", true, io.Discard)
	if err != nil || theme.Name() != "harbor-night" {
		t.Fatalf("explicit custom flag = %q, %v", theme.Name(), err)
	}
	t.Setenv("AEROLATCH_THEME", "rose-pine-dawn")
	theme, _, _, err = resolveCLIThemeWithDiagnostics("", false, io.Discard)
	if err != nil || theme.Name() != "rose-pine-dawn" {
		t.Fatalf("explicit custom env = %q, %v", theme.Name(), err)
	}
	t.Setenv("AEROLATCH_THEME", "")
}

func TestResolveCLIThemeInvalidCustomDiagnostics(t *testing.T) {
	root := t.TempDir()
	withThemeConfigRoot(t, root)
	writeCLIThemeFile(t, root, "broken.json", `{"name":"Broken"}`)
	writeCLIThemeFile(t, root, "harbor-night.json", cliHarborNightTheme)
	writeCLIConfig(t, root, []byte(`{"theme":"broken","keep":"yes"}`))
	t.Setenv("AEROLATCH_THEME", "")

	for _, tc := range []struct {
		name    string
		flag    string
		flagSet bool
		env     string
	}{
		{name: "flag", flag: "broken", flagSet: true},
		{name: "environment", env: " BROKEN "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("AEROLATCH_THEME", tc.env)
			var errOut bytes.Buffer
			_, _, _, err := resolveCLIThemeWithDiagnostics(tc.flag, tc.flagSet, &errOut)
			if err == nil {
				t.Fatal("explicit invalid custom theme succeeded")
			}
			for _, want := range []string{"broken", `theme "broken.json"`, "missing required tokens:"} {
				if !strings.Contains(err.Error(), want) {
					t.Fatalf("error missing %q: %v", want, err)
				}
			}
			if !strings.Contains(errOut.String(), `theme "broken.json"`) {
				t.Fatalf("startup warning missing diagnostic: %q", errOut.String())
			}
		})
	}
	t.Setenv("AEROLATCH_THEME", "")
	var errOut bytes.Buffer
	theme, _, _, err := resolveCLIThemeWithDiagnostics("", false, &errOut)
	if err != nil || theme.Name() != "auto" {
		t.Fatalf("saved invalid custom fallback = %q, %v", theme.Name(), err)
	}
	if !strings.Contains(errOut.String(), `theme "broken.json"`) {
		t.Fatalf("saved invalid warning missing: %q", errOut.String())
	}
	// Unknown names still report the merged available catalog.
	_, _, _, err = resolveCLIThemeWithDiagnostics("nope", true, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "harbor-night") || !strings.Contains(err.Error(), "catppuccin-mocha") || strings.Contains(err.Error(), "broken") {
		t.Fatalf("unknown theme error = %v", err)
	}
}

func TestResolveCLIThemeRemovalFallbackAndReplacement(t *testing.T) {
	const configFixture = `{"theme":"harbor-night","keep":"yes","unknown":{"nested":true}}`

	assertSavedConfig := func(t *testing.T, path, wantTheme string) {
		t.Helper()
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		var document map[string]any
		if err := json.Unmarshal(data, &document); err != nil {
			t.Fatal(err)
		}
		if document["theme"] != wantTheme || document["keep"] != "yes" {
			t.Fatalf("saved config = %s", data)
		}
		if !reflect.DeepEqual(document["unknown"], map[string]any{"nested": true}) {
			t.Fatalf("unknown settings changed: %#v", document["unknown"])
		}
	}

	t.Run("clean removal", func(t *testing.T) {
		root := t.TempDir()
		withThemeConfigRoot(t, root)
		themePath := writeCLIThemeFile(t, root, "harbor-night.json", cliHarborNightTheme)
		configPath := writeCLIConfig(t, root, []byte(configFixture))
		t.Setenv("AEROLATCH_THEME", "")

		theme, _, _, err := resolveCLIThemeWithDiagnostics("", false, io.Discard)
		if err != nil || theme.Name() != "harbor-night" {
			t.Fatalf("initial custom resolution = %q, %v", theme.Name(), err)
		}
		if err := os.Remove(themePath); err != nil {
			t.Fatal(err)
		}
		theme, _, persister, err := resolveCLIThemeWithDiagnostics("", false, io.Discard)
		if err != nil || theme.Name() != "auto" {
			t.Fatalf("removed custom fallback = %q, %v", theme.Name(), err)
		}
		if _, err := os.Stat(themePath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("theme file recreated after removal: %v", err)
		}
		if err := persister.SaveTheme("nord"); err != nil {
			t.Fatal(err)
		}
		assertSavedConfig(t, configPath, "nord")
		if _, err := os.Stat(themePath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("saving config recreated theme file: %v", err)
		}
		entries, err := os.ReadDir(filepath.Join(root, "themes"))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("themes directory entry created after removal: %v", entries)
		}
		theme, _, _, err = resolveCLIThemeWithDiagnostics("", false, io.Discard)
		if err != nil || theme.Name() != "nord" {
			t.Fatalf("saved replacement resolution = %q, %v", theme.Name(), err)
		}
	})

	t.Run("invalidated file warning", func(t *testing.T) {
		root := t.TempDir()
		withThemeConfigRoot(t, root)
		writeCLIThemeFile(t, root, "harbor-night.json", cliHarborNightTheme)
		configPath := writeCLIConfig(t, root, []byte(configFixture))
		t.Setenv("AEROLATCH_THEME", "")
		if theme, _, _, err := resolveCLIThemeWithDiagnostics("", false, io.Discard); err != nil || theme.Name() != "harbor-night" {
			t.Fatalf("initial custom resolution = %q, %v", theme.Name(), err)
		}
		invalid := []byte(`{"name":"Harbor Night","extends":"tokyo-night","colors":{}}`)
		themePath := filepath.Join(root, "themes", "harbor-night.json")
		if err := os.WriteFile(themePath, invalid, 0o600); err != nil {
			t.Fatal(err)
		}
		var errOut bytes.Buffer
		theme, _, persister, err := resolveCLIThemeWithDiagnostics("", false, &errOut)
		if err != nil || theme.Name() != "auto" {
			t.Fatalf("invalid custom fallback = %q, %v", theme.Name(), err)
		}
		if !strings.Contains(errOut.String(), `theme "harbor-night.json"`) || !strings.Contains(errOut.String(), "extends requires non-empty color overrides") {
			t.Fatalf("invalid custom warning = %q", errOut.String())
		}
		after, err := os.ReadFile(themePath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(after, invalid) {
			t.Fatalf("invalid theme file modified: %q", after)
		}
		if err := persister.SaveTheme("solarized-light"); err != nil {
			t.Fatal(err)
		}
		assertSavedConfig(t, configPath, "solarized-light")
		after, err = os.ReadFile(themePath)
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(after, invalid) {
			t.Fatalf("saving config modified invalid theme file: %q", after)
		}
		entries, err := os.ReadDir(filepath.Join(root, "themes"))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 1 || entries[0].Name() != "harbor-night.json" {
			t.Fatalf("theme files changed after save: %v", entries)
		}
		errOut.Reset()
		theme, _, _, err = resolveCLIThemeWithDiagnostics("", false, &errOut)
		if err != nil || theme.Name() != "solarized-light" {
			t.Fatalf("saved replacement after invalid file = %q, %v", theme.Name(), err)
		}
		if !strings.Contains(errOut.String(), `theme "harbor-night.json"`) {
			t.Fatalf("restart warning missing for invalid theme: %q", errOut.String())
		}
	})
}

func TestCLINonTUICommandsDoNotReadCustomThemes(t *testing.T) {
	root := t.TempDir()
	withThemeConfigRoot(t, root)
	writeCLIThemeFile(t, root, "broken.json", `{"name":"Broken"}`)
	configPath := writeCLIConfig(t, root, []byte(`{"theme":"nord","keep":"yes"}`))
	before, err := os.ReadFile(configPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("AEROLATCH_THEME", "broken")
	var out, errOut bytes.Buffer
	err = Run(context.Background(), []string{"track", "!", "--once"}, &out, &errOut)
	if err == nil || !strings.Contains(err.Error(), "flight number") {
		t.Fatalf("non-TUI validation error = %v", err)
	}
	if strings.Contains(errOut.String(), "theme: warning:") || strings.Contains(errOut.String(), "broken.json") {
		t.Fatalf("non-TUI path read custom themes: %q", errOut.String())
	}
	after, readErr := os.ReadFile(configPath)
	if readErr != nil || !bytes.Equal(after, before) {
		t.Fatalf("non-TUI path changed config: %q, %v", after, readErr)
	}
}
