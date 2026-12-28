package dashboard

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"unicode"
)

func testPaletteJSON(p ThemePalette) string {
	return fmt.Sprintf(
		`{"canvas":%q,"surface":%q,"surfaceSelected":%q,"rule":%q,"ink":%q,"muted":%q,"subtle":%q,"accent":%q,"brand":%q,"good":%q,"warn":%q,"bad":%q}`,
		p.Canvas, p.Surface, p.SurfaceSelected, p.Rule, p.Ink, p.Muted, p.Subtle, p.Accent, p.Brand, p.Good, p.Warn, p.Bad,
	)
}

func testStandaloneThemeJSON(name string, p ThemePalette) string {
	return fmt.Sprintf(`{"name":%q,"colors":%s}`, name, testPaletteJSON(p))
}

func testInheritedThemeJSON(name, base string, overrides map[string]string) string {
	var fields []string
	for _, token := range customThemeTokenOrder {
		if value, ok := overrides[token]; ok {
			fields = append(fields, fmt.Sprintf("%q:%q", token, value))
		}
	}
	return fmt.Sprintf(`{"name":%q,"extends":%q,"colors":{%s}}`, name, base, strings.Join(fields, ","))
}

func writeThemeFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func loadThemeFiles(t *testing.T, files map[string]string) ThemeCatalogLoadResult {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "themes")
	writeThemeFiles(t, dir, files)
	return LoadThemeCatalog(dir)
}

func customThemeIDs(c *ThemeCatalog) []string {
	var ids []string
	for _, entry := range c.Entries() {
		if entry.Source == ThemeSourceCustom {
			ids = append(ids, entry.ID)
		}
	}
	return ids
}

func requireNoRawControls(t *testing.T, diagnostics []string) {
	t.Helper()
	for _, diagnostic := range diagnostics {
		if strings.IndexFunc(diagnostic, unicode.IsControl) >= 0 {
			t.Fatalf("diagnostic contains raw control characters: %q", diagnostic)
		}
	}
}

func TestLoadThemeCatalogExamples(t *testing.T) {
	result := LoadThemeCatalog(filepath.Join("..", "..", "docs", "themes", "examples"))
	if len(result.Diagnostics) != 0 {
		t.Fatalf("examples diagnostics = %v", result.Diagnostics)
	}
	if got := customThemeIDs(result.Catalog); !reflect.DeepEqual(got, []string{"harbor-night", "rose-pine-dawn"}) {
		t.Fatalf("custom entry order = %v", got)
	}
	if got := len(result.Catalog.Entries()); got != len(BuiltInThemeCatalog().Entries())+2 {
		t.Fatalf("catalog entries = %d", got)
	}
	harbor, ok := result.Catalog.Lookup("harbor-night")
	if !ok {
		t.Fatal("harbor-night not found")
	}
	wantHarbor := paletteDefinitions["tokyo-night"]
	wantHarbor.Accent = "#94E2D5"
	wantHarbor.Brand = "#89B4FA"
	if harbor.Label != "Harbor Night" || harbor.Classification != ThemeClassDark || harbor.Source != ThemeSourceCustom || harbor.Palette != wantHarbor {
		t.Fatalf("harbor-night = %+v", harbor)
	}
	rosePine, ok := result.Catalog.Lookup("rose-pine-dawn")
	if !ok {
		t.Fatal("rose-pine-dawn not found")
	}
	wantRosePine := ThemePalette{
		Canvas: "#FAF4ED", Surface: "#F2E9E1", SurfaceSelected: "#DDD7D6", Rule: "#CECACD",
		Ink: "#464261", Muted: "#6A6783", Subtle: "#8A8498", Accent: "#286983",
		Brand: "#785F94", Good: "#42717A", Warn: "#975D10", Bad: "#A44F67",
	}
	if rosePine.Label != "Rosé Pine Dawn" || rosePine.Classification != ThemeClassLight || rosePine.Source != ThemeSourceCustom || rosePine.Palette != wantRosePine {
		t.Fatalf("rose-pine-dawn = %+v", rosePine)
	}
	if theme, err := result.Catalog.ResolveTheme("rose-pine-dawn"); err != nil || theme.Name() != "rose-pine-dawn" {
		t.Fatalf("rose-pine-dawn resolve = %q, %v", theme.Name(), err)
	}
}

func TestLoadThemeCatalogInheritedStandaloneAndOrder(t *testing.T) {
	standalone := paletteDefinitions["solarized-light"]
	standalone.Accent = strings.ToLower(standalone.Accent)
	files := map[string]string{
		"zeta.json":   testInheritedThemeJSON("  Zeta  ", "nord", map[string]string{"accent": "#ffffff"}),
		"alpha.json":  testStandaloneThemeJSON("Alpha", standalone),
		"middle.json": testInheritedThemeJSON("Middle", "tokyo-night", map[string]string{"brand": "#89b4fa"}),
		"bad.json":    `{"name":"Bad"}`,
	}
	result := loadThemeFiles(t, files)
	if got := customThemeIDs(result.Catalog); !reflect.DeepEqual(got, []string{"alpha", "middle", "zeta"}) {
		t.Fatalf("custom order = %v", got)
	}
	if len(result.Diagnostics) == 0 {
		t.Fatal("expected bad.json diagnostic")
	}
	alpha, _ := result.Catalog.Lookup("alpha")
	if alpha.Label != "Alpha" || alpha.Classification != ThemeClassLight || alpha.Source != ThemeSourceCustom {
		t.Fatalf("alpha metadata = %+v", alpha)
	}
	for token, want := range map[string]string{
		"canvas": standalone.Canvas, "surface": standalone.Surface, "surfaceSelected": standalone.SurfaceSelected,
		"rule": standalone.Rule, "ink": standalone.Ink, "muted": standalone.Muted, "subtle": standalone.Subtle,
		"accent": standalone.Accent, "brand": standalone.Brand, "good": standalone.Good, "warn": standalone.Warn, "bad": standalone.Bad,
	} {
		if got := *themePaletteField(&alpha.Palette, token); got != strings.ToUpper(want) {
			t.Fatalf("alpha token %s = %q, want uppercase %q", token, got, strings.ToUpper(want))
		}
	}
	middle, _ := result.Catalog.Lookup("middle")
	base := paletteDefinitions["tokyo-night"]
	if middle.Palette.Canvas != base.Canvas || middle.Palette.Brand != "#89B4FA" || middle.Classification != ThemeClassDark {
		t.Fatalf("middle = %+v", middle)
	}
	zeta, _ := result.Catalog.Lookup("zeta")
	if zeta.Label != "Zeta" || zeta.Palette.Accent != "#FFFFFF" || zeta.Palette.Canvas != paletteDefinitions["nord"].Canvas {
		t.Fatalf("zeta = %+v", zeta)
	}
}

func TestLoadThemeCatalogCanvasOverrideFlipsClassification(t *testing.T) {
	dark := paletteDefinitions["solarized-dark"]
	darkOverrides := map[string]string{
		"canvas": dark.Canvas, "surface": dark.Surface, "surfaceSelected": dark.SurfaceSelected, "rule": dark.Rule,
		"ink": dark.Ink, "muted": dark.Muted, "subtle": dark.Subtle, "accent": dark.Accent,
		"brand": dark.Brand, "good": dark.Good, "warn": dark.Warn, "bad": dark.Bad,
	}
	light := paletteDefinitions["solarized-light"]
	lightOverrides := map[string]string{
		"canvas": light.Canvas, "surface": light.Surface, "surfaceSelected": light.SurfaceSelected, "rule": light.Rule,
		"ink": light.Ink, "muted": light.Muted, "subtle": light.Subtle, "accent": light.Accent,
		"brand": light.Brand, "good": light.Good, "warn": light.Warn, "bad": light.Bad,
	}
	result := loadThemeFiles(t, map[string]string{
		"dark-flip.json":  testInheritedThemeJSON("Dark Flip", "solarized-light", darkOverrides),
		"light-flip.json": testInheritedThemeJSON("Light Flip", "solarized-dark", lightOverrides),
	})
	if len(result.Diagnostics) != 0 {
		t.Fatalf("diagnostics = %v", result.Diagnostics)
	}
	darkEntry, _ := result.Catalog.Lookup("dark-flip")
	lightEntry, _ := result.Catalog.Lookup("light-flip")
	if darkEntry.Classification != ThemeClassDark || lightEntry.Classification != ThemeClassLight {
		t.Fatalf("flipped classifications = %s / %s", darkEntry.Classification, lightEntry.Classification)
	}
}

func TestLoadThemeCatalogSchemaDiagnostics(t *testing.T) {
	valid := paletteDefinitions["solarized-light"]
	validJSON := testStandaloneThemeJSON("Valid", valid)
	validColors := testPaletteJSON(valid)
	dupTop := strings.Replace(validJSON, `"name":`, `"name":"Duplicate","name":`, 1)
	dupColors := strings.Replace(validColors, `"canvas":`, `"canvas":"#000000","canvas":`, 1)
	wrongCaseField := strings.Replace(validJSON, `"name":`, `"Name":`, 1)
	wrongCaseToken := strings.Replace(validColors, `"canvas":`, `"Canvas":`, 1)
	unknownField := strings.Replace(validJSON, `"name":`, `"extra":"value","name":`, 1)
	unknownToken := strings.Replace(validColors, `"canvas":`, `"glow":"#FFFFFF","canvas":`, 1)
	badColorA := strings.Replace(validColors, fmt.Sprintf(`"canvas":%q`, valid.Canvas), `"canvas":"#FFF"`, 1)
	badColorB := strings.Replace(validColors, fmt.Sprintf(`"canvas":%q`, valid.Canvas), `"canvas":"#GGGGGG"`, 1)
	badColorC := strings.Replace(validColors, fmt.Sprintf(`"canvas":%q`, valid.Canvas), `"canvas":" #FFFFFF"`, 1)
	badColorType := strings.Replace(validColors, fmt.Sprintf(`"canvas":%q`, valid.Canvas), `"canvas":123`, 1)

	for _, tc := range []struct {
		name     string
		filename string
		content  string
		want     []string
	}{
		{name: "malformed", filename: "bad.json", content: `{"name":`, want: []string{"invalid JSON"}},
		{name: "trailing data", filename: "bad.json", content: validJSON + ` {}`, want: []string{"trailing data after JSON object"}},
		{name: "trailing garbage", filename: "bad.json", content: validJSON + ` garbage`, want: []string{"trailing data after JSON object"}},
		{name: "root array", filename: "bad.json", content: `[]`, want: []string{"root must be a JSON object"}},
		{name: "root null", filename: "bad.json", content: `null`, want: []string{"root must be a JSON object"}},
		{name: "root string", filename: "bad.json", content: `"theme"`, want: []string{"root must be a JSON object"}},
		{name: "duplicate top-level key", filename: "bad.json", content: dupTop, want: []string{`field "name"`, "duplicate field"}},
		{name: "duplicate colors key", filename: "bad.json", content: fmt.Sprintf(`{"name":"Dup","colors":%s}`, dupColors), want: []string{`field "colors.canvas"`, "duplicate field"}},
		{name: "wrong-case top-level field", filename: "bad.json", content: wrongCaseField, want: []string{`field "Name"`, "unknown field"}},
		{name: "wrong-case color token", filename: "bad.json", content: fmt.Sprintf(`{"name":"Dup","colors":%s}`, wrongCaseToken), want: []string{`field "colors.Canvas"`, "unknown color token"}},
		{name: "unknown top-level field", filename: "bad.json", content: unknownField, want: []string{`field "extra"`, "unknown field"}},
		{name: "unknown color token", filename: "bad.json", content: fmt.Sprintf(`{"name":"Dup","colors":%s}`, unknownToken), want: []string{`field "colors.glow"`, "unknown color token"}},
		{name: "name wrong type", filename: "bad.json", content: fmt.Sprintf(`{"name":1,"colors":%s}`, validColors), want: []string{`field "name"`, "must be a string"}},
		{name: "extends wrong type", filename: "bad.json", content: fmt.Sprintf(`{"name":"Bad","extends":true,"colors":%s}`, validColors), want: []string{`field "extends"`, "must be a string"}},
		{name: "colors wrong type", filename: "bad.json", content: `{"name":"Bad","colors":[]}`, want: []string{`field "colors"`, "must be an object"}},
		{name: "color value wrong type", filename: "bad.json", content: fmt.Sprintf(`{"name":"Bad","colors":%s}`, badColorType), want: []string{`field "colors.canvas"`, "must be a string"}},
		{name: "short color", filename: "bad.json", content: fmt.Sprintf(`{"name":"Bad","colors":%s}`, badColorA), want: []string{`field "colors.canvas"`, "#RRGGBB"}},
		{name: "non-hex color", filename: "bad.json", content: fmt.Sprintf(`{"name":"Bad","colors":%s}`, badColorB), want: []string{`field "colors.canvas"`, "#RRGGBB"}},
		{name: "whitespace color", filename: "bad.json", content: fmt.Sprintf(`{"name":"Bad","colors":%s}`, badColorC), want: []string{`field "colors.canvas"`, "#RRGGBB"}},
		{name: "missing name", filename: "bad.json", content: fmt.Sprintf(`{"colors":%s}`, validColors), want: []string{`field "name"`, "missing required field"}},
		{name: "empty name", filename: "bad.json", content: fmt.Sprintf(`{"name":"   ","colors":%s}`, validColors), want: []string{`field "name"`, "must not be empty"}},
		{name: "control name", filename: "bad.json", content: fmt.Sprintf(`{"name":"Bad\u001b[31m","colors":%s}`, validColors), want: []string{`field "name"`, "must not contain control characters"}},
		{name: "long name", filename: "bad.json", content: fmt.Sprintf(`{"name":%q,"colors":%s}`, strings.Repeat("A", 49), validColors), want: []string{`field "name"`, "at most 48 characters"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result := loadThemeFiles(t, map[string]string{tc.filename: tc.content})
			if len(result.Diagnostics) == 0 {
				t.Fatal("expected diagnostic")
			}
			requireNoRawControls(t, result.Diagnostics)
			joined := strings.Join(result.Diagnostics, "\n")
			for _, want := range tc.want {
				if !strings.Contains(joined, want) {
					t.Fatalf("diagnostics missing %q:\n%s", want, joined)
				}
			}
			if got := customThemeIDs(result.Catalog); len(got) != 0 {
				t.Fatalf("invalid file loaded: %v", got)
			}
			if strings.Contains(joined, string(os.PathSeparator)) {
				t.Fatalf("diagnostics leaked absolute path: %s", joined)
			}
		})
	}
}

func TestLoadThemeCatalogMissingTokensAndExtendsErrors(t *testing.T) {
	t.Run("missing standalone tokens lists all", func(t *testing.T) {
		result := loadThemeFiles(t, map[string]string{
			"missing.json": `{"name":"Missing","colors":{"canvas":"#FDF6E3","ink":"#073642"}}`,
		})
		joined := strings.Join(result.Diagnostics, "\n")
		for _, token := range customThemeTokenOrder {
			if token == "canvas" || token == "ink" {
				continue
			}
			if !strings.Contains(joined, token) {
				t.Fatalf("missing token %q not reported:\n%s", token, joined)
			}
		}
		if !strings.Contains(joined, "missing required tokens:") {
			t.Fatalf("missing-token diagnostic wording:\n%s", joined)
		}
	})
	t.Run("missing colors object lists all tokens", func(t *testing.T) {
		result := loadThemeFiles(t, map[string]string{"no-colors.json": `{"name":"No Colors"}`})
		joined := strings.Join(result.Diagnostics, "\n")
		for _, token := range customThemeTokenOrder {
			if !strings.Contains(joined, token) {
				t.Fatalf("missing token %q not reported:\n%s", token, joined)
			}
		}
	})
	for _, tc := range []struct {
		name, content string
		want          string
	}{
		{name: "empty extends", content: `{"name":"Extends","extends":"","colors":{"accent":"#FFFFFF"}}`, want: "non-empty built-in theme ID"},
		{name: "whitespace extends", content: `{"name":"Extends","extends":"   ","colors":{"accent":"#FFFFFF"}}`, want: "non-empty built-in theme ID"},
		{name: "auto extends", content: `{"name":"Extends","extends":"auto","colors":{"accent":"#FFFFFF"}}`, want: "not auto"},
		{name: "unknown extends", content: `{"name":"Extends","extends":"unknown-base","colors":{"accent":"#FFFFFF"}}`, want: "unknown built-in theme"},
		{name: "wrong case extends", content: `{"name":"Extends","extends":"Tokyo-Night","colors":{"accent":"#FFFFFF"}}`, want: "unknown built-in theme"},
		{name: "custom extends", content: `{"name":"Child","extends":"custom-base","colors":{"accent":"#FFFFFF"}}`, want: "custom inheritance is not supported"},
		{name: "extends without colors", content: `{"name":"Extends","extends":"tokyo-night"}`, want: "extends requires non-empty color overrides"},
		{name: "extends empty colors", content: `{"name":"Extends","extends":"tokyo-night","colors":{}}`, want: "extends requires non-empty color overrides"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string]string{"child.json": tc.content}
			if tc.name == "custom extends" {
				files["custom-base.json"] = testStandaloneThemeJSON("Custom Base", paletteDefinitions["solarized-light"])
			}
			result := loadThemeFiles(t, files)
			joined := strings.Join(result.Diagnostics, "\n")
			if !strings.Contains(joined, tc.want) {
				t.Fatalf("diagnostics = %s, want %q", joined, tc.want)
			}
			requireNoRawControls(t, result.Diagnostics)
			if _, ok := result.Catalog.Lookup("child"); ok {
				t.Fatal("invalid child loaded")
			}
		})
	}
}

func TestLoadThemeCatalogContrastDiagnostics(t *testing.T) {
	dracula := paletteDefinitions["dracula"]
	t.Run("standalone contrast failure", func(t *testing.T) {
		p := paletteDefinitions["solarized-light"]
		p.Ink = p.Canvas
		result := loadThemeFiles(t, map[string]string{"low-contrast.json": testStandaloneThemeJSON("Low Contrast", p)})
		joined := strings.Join(result.Diagnostics, "\n")
		for _, want := range []string{`field "colors.ink"`, "contrast ratio 1.00:1", "below 4.5:1"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("diagnostics missing %q:\n%s", want, joined)
			}
		}
	})
	t.Run("inherited contrast failure", func(t *testing.T) {
		result := loadThemeFiles(t, map[string]string{
			"low-inherited.json": testInheritedThemeJSON("Low Inherited", "dracula", map[string]string{"accent": dracula.Canvas}),
		})
		joined := strings.Join(result.Diagnostics, "\n")
		for _, want := range []string{`field "colors.accent"`, "contrast ratio", "below 4.5:1"} {
			if !strings.Contains(joined, want) {
				t.Fatalf("diagnostics missing %q:\n%s", want, joined)
			}
		}
	})
}

func TestLoadThemeCatalogDiscoveryFiltersAndInvalidIDs(t *testing.T) {
	valid := paletteDefinitions["solarized-light"]
	validJSON := testStandaloneThemeJSON("Valid", valid)
	dir := filepath.Join(t.TempDir(), "themes")
	if err := os.MkdirAll(filepath.Join(dir, "nested"), 0o700); err != nil {
		t.Fatal(err)
	}
	writeThemeFiles(t, dir, map[string]string{
		"good.json":       validJSON,
		"notes.txt":       "ignored",
		".hidden.json":    validJSON,
		"upper.JSON":      validJSON,
		"nested/one.json": validJSON,
	})
	for _, name := range []string{"Bad.json", "bad_name.json", "a--b.json", "-bad.json", "bad-.json", "bad..json", "foo bar.json", strings.Repeat("a", 33) + ".json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(validJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"auto.json", "nord.json", "tokyo-night.json"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(validJSON), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	validLongID := strings.Repeat("a", 32)
	if err := os.WriteFile(filepath.Join(dir, validLongID+".json"), []byte(validJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	result := LoadThemeCatalog(dir)
	if got := customThemeIDs(result.Catalog); !reflect.DeepEqual(got, []string{"good", validLongID}) && !reflect.DeepEqual(got, []string{validLongID, "good"}) {
		t.Fatalf("loaded custom IDs = %v", got)
	}
	joined := strings.Join(result.Diagnostics, "\n")
	for _, name := range []string{"Bad.json", "bad_name.json", "a--b.json", "-bad.json", "bad-.json", "bad..json", "foo bar.json", strings.Repeat("a", 33) + ".json"} {
		if !strings.Contains(joined, `theme "`+name+`"`) || !strings.Contains(joined, "theme ID must be") {
			t.Fatalf("missing invalid ID diagnostic for %s:\n%s", name, joined)
		}
	}
	for _, name := range []string{"auto.json", "nord.json", "tokyo-night.json"} {
		if !strings.Contains(joined, `theme "`+name+`"`) || !strings.Contains(joined, "reserved for a built-in theme") {
			t.Fatalf("missing reserved diagnostic for %s:\n%s", name, joined)
		}
	}
	for _, ignored := range []string{"notes.txt", ".hidden.json", "upper.JSON", "nested/one.json"} {
		if strings.Contains(joined, ignored) {
			t.Fatalf("ignored entry %q produced diagnostic:\n%s", ignored, joined)
		}
	}
	if len(result.Diagnostics) != 11 {
		t.Fatalf("diagnostics count = %d:\n%s", len(result.Diagnostics), joined)
	}
	// Verify deterministic order across repeated loads.
	again := LoadThemeCatalog(dir)
	if !reflect.DeepEqual(result.Diagnostics, again.Diagnostics) {
		t.Fatalf("diagnostics not deterministic:\n%v\n%v", result.Diagnostics, again.Diagnostics)
	}
}

func TestLoadThemeCatalogMissingAndUnreadableDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	result := LoadThemeCatalog(missing)
	if result.Catalog == nil || len(result.Diagnostics) != 0 || len(result.Catalog.Entries()) != 12 {
		t.Fatalf("missing dir result = catalog %v diagnostics %v", result.Catalog, result.Diagnostics)
	}
	if result := LoadThemeCatalog(""); result.Catalog == nil || len(result.Diagnostics) != 0 {
		t.Fatalf("empty dir result = %v", result.Diagnostics)
	}
	notDir := filepath.Join(t.TempDir(), "themes")
	if err := os.WriteFile(notDir, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	result = LoadThemeCatalog(notDir)
	if len(result.Diagnostics) == 0 || !strings.Contains(result.Diagnostics[0], "themes directory") {
		t.Fatalf("not-a-directory diagnostics = %v", result.Diagnostics)
	}
	requireNoRawControls(t, result.Diagnostics)
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	unreadable := filepath.Join(t.TempDir(), "themes")
	if err := os.Mkdir(unreadable, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(unreadable, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(unreadable, 0o700) })
	result = LoadThemeCatalog(unreadable)
	if len(result.Diagnostics) == 0 || !strings.Contains(result.Diagnostics[0], "themes directory") {
		t.Fatalf("unreadable directory diagnostics = %v", result.Diagnostics)
	}
}

func TestLoadThemeCatalogFileLimitsAndEntryTypes(t *testing.T) {
	valid := paletteDefinitions["solarized-light"]
	validJSON := testStandaloneThemeJSON("Valid", valid)

	t.Run("exact size accepted and oversized rejected", func(t *testing.T) {
		exact := validJSON + strings.Repeat(" ", maxCustomThemeFileBytes-len(validJSON))
		if len(exact) != maxCustomThemeFileBytes {
			t.Fatalf("exact fixture length = %d", len(exact))
		}
		over := exact + " "
		result := loadThemeFiles(t, map[string]string{"exact.json": exact, "over.json": over})
		if joined := strings.Join(result.Diagnostics, "\n"); !strings.Contains(joined, "over.json") || !strings.Contains(joined, "exceeds 16384-byte limit") {
			t.Fatalf("oversized diagnostics = %s", joined)
		}
		if _, ok := result.Catalog.Lookup("exact"); !ok {
			t.Fatal("exact-size file rejected")
		}
		if _, ok := result.Catalog.Lookup("over"); ok {
			t.Fatal("oversized file loaded")
		}
	})

	t.Run("non-regular entries rejected", func(t *testing.T) {
		dir := filepath.Join(t.TempDir(), "themes")
		writeThemeFiles(t, dir, map[string]string{"regular.json": validJSON})
		if err := os.Mkdir(filepath.Join(dir, "folder.json"), 0o700); err != nil {
			t.Fatal(err)
		}
		result := LoadThemeCatalog(dir)
		joined := strings.Join(result.Diagnostics, "\n")
		if !strings.Contains(joined, `theme "folder.json"`) || !strings.Contains(joined, "must be a regular file") {
			t.Fatalf("directory diagnostics = %s", joined)
		}
		if _, ok := result.Catalog.Lookup("regular"); !ok {
			t.Fatal("regular file not loaded")
		}
	})

	t.Run("symlink rejected where supported", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlink creation may require privileges on Windows")
		}
		dir := filepath.Join(t.TempDir(), "themes")
		writeThemeFiles(t, dir, map[string]string{"target.json": validJSON})
		if err := os.Symlink(filepath.Join(dir, "target.json"), filepath.Join(dir, "link.json")); err != nil {
			t.Skipf("symlink unavailable: %v", err)
		}
		result := LoadThemeCatalog(dir)
		joined := strings.Join(result.Diagnostics, "\n")
		if !strings.Contains(joined, `theme "link.json"`) || !strings.Contains(joined, "symlink entries are not allowed") {
			t.Fatalf("symlink diagnostics = %s", joined)
		}
		if _, ok := result.Catalog.Lookup("link"); ok {
			t.Fatal("symlink theme loaded")
		}
		if _, ok := result.Catalog.Lookup("target"); !ok {
			t.Fatal("regular target not loaded")
		}
	})

	t.Run("unreadable file rejected", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("POSIX permissions not applicable")
		}
		dir := filepath.Join(t.TempDir(), "themes")
		writeThemeFiles(t, dir, map[string]string{"secret.json": validJSON})
		if err := os.Chmod(filepath.Join(dir, "secret.json"), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(filepath.Join(dir, "secret.json"), 0o600) })
		result := LoadThemeCatalog(dir)
		joined := strings.Join(result.Diagnostics, "\n")
		if !strings.Contains(joined, `theme "secret.json"`) || !strings.Contains(joined, "cannot read file") {
			t.Fatalf("unreadable diagnostics = %s", joined)
		}
		if _, ok := result.Catalog.Lookup("secret"); ok {
			t.Fatal("unreadable theme loaded")
		}
	})

	t.Run("64 candidate file limit", func(t *testing.T) {
		files := map[string]string{}
		for i := 0; i < maxCustomThemeFiles+1; i++ {
			files[fmt.Sprintf("theme-%02d.json", i)] = testStandaloneThemeJSON(fmt.Sprintf("Theme %02d", i), valid)
		}
		result := loadThemeFiles(t, files)
		joined := strings.Join(result.Diagnostics, "\n")
		if !strings.Contains(joined, "exceed limit of 64") || !strings.Contains(joined, "only the first 64 are considered") {
			t.Fatalf("count limit diagnostics = %s", joined)
		}
		if got := len(customThemeIDs(result.Catalog)); got != maxCustomThemeFiles {
			t.Fatalf("loaded custom count = %d, want %d", got, maxCustomThemeFiles)
		}
		if _, ok := result.Catalog.Lookup("theme-00"); !ok {
			t.Fatal("first sorted theme missing")
		}
		if _, ok := result.Catalog.Lookup("theme-63"); !ok {
			t.Fatal("64th sorted theme missing")
		}
		if _, ok := result.Catalog.Lookup("theme-64"); ok {
			t.Fatal("65th theme loaded beyond limit")
		}
	})
}

func TestLoadThemeCatalogDiagnosticsSanitizationAndInvalidLookup(t *testing.T) {
	valid := paletteDefinitions["solarized-light"]
	content := fmt.Sprintf(`{"name":"Safe","colors":%s}`, strings.Replace(testPaletteJSON(valid), `"canvas":`, `"na\u001b[31me":"x","canvas":`, 1))
	result := loadThemeFiles(t, map[string]string{"broken.json": content})
	if len(result.Diagnostics) == 0 {
		t.Fatal("expected diagnostic")
	}
	requireNoRawControls(t, result.Diagnostics)
	joined := strings.Join(result.Diagnostics, "\n")
	if !strings.Contains(joined, `field "colors.na\x1b[31me"`) {
		t.Fatalf("control field not quoted safely: %s", joined)
	}
	invalid := result.InvalidThemeDiagnostics("broken")
	if !reflect.DeepEqual(invalid, result.Diagnostics) {
		t.Fatalf("invalid lookup = %v, want %v", invalid, result.Diagnostics)
	}
	if got := result.InvalidThemeDiagnostics("missing"); got != nil {
		t.Fatalf("missing invalid lookup = %v", got)
	}
	if got := result.InvalidThemeDiagnostics("   "); got != nil {
		t.Fatalf("blank invalid lookup = %v", got)
	}
	if runtime.GOOS != "windows" {
		controlName := "bad\x1b[31m.json"
		res := loadThemeFiles(t, map[string]string{controlName: testStandaloneThemeJSON("Valid", valid)})
		if len(res.Diagnostics) == 0 {
			t.Fatal("expected invalid filename diagnostic")
		}
		requireNoRawControls(t, res.Diagnostics)
		if !strings.Contains(res.Diagnostics[0], `theme "bad\x1b[31m.json"`) {
			t.Fatalf("control filename not safely quoted: %q", res.Diagnostics[0])
		}
	}
}
