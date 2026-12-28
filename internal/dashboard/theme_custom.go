package dashboard

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	maxCustomThemeFiles     = 64
	maxCustomThemeFileBytes = 16 * 1024
	maxCustomThemeIDLength  = 32
	maxCustomThemeNameRunes = 48
)

var (
	customThemeIDPattern    = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	customThemeColorPattern = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
)

var customThemeTokenOrder = []string{
	"canvas", "surface", "surfaceSelected", "rule", "ink", "muted", "subtle", "accent", "brand", "good", "warn", "bad",
}

// ThemeCatalogLoadResult contains the merged catalog and deterministic
// diagnostics from custom theme discovery.
type ThemeCatalogLoadResult struct {
	Catalog     *ThemeCatalog
	Diagnostics []string
	invalid     map[string][]string
}

// InvalidThemeDiagnostics returns sanitized diagnostics for a rejected custom
// theme name, keyed case-insensitively by filename stem. The returned slice is
// a defensive copy.
func (r ThemeCatalogLoadResult) InvalidThemeDiagnostics(name string) []string {
	key := strings.ToLower(strings.TrimSpace(name))
	if key == "" || len(r.invalid) == 0 {
		return nil
	}
	return append([]string(nil), r.invalid[key]...)
}

type customThemeDocument struct {
	name       string
	nameSet    bool
	extends    string
	extendsSet bool
	colors     map[string]string
	colorsSet  bool
}

type customThemeFieldIssue struct {
	Field  string
	Reason string
}

type customThemeSchemaError struct {
	field  string
	reason string
}

func (e *customThemeSchemaError) Error() string { return e.reason }

func sanitizeDiagnosticReason(value string) string {
	cleaned := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return '?'
		}
		return r
	}, value)
	return strings.TrimSpace(cleaned)
}

func themeDiagnostic(filename, field, reason string) string {
	message := "theme " + strconv.QuoteToASCII(filename)
	if field != "" {
		message += ": field " + strconv.QuoteToASCII(field)
	}
	if reason = sanitizeDiagnosticReason(reason); reason != "" {
		message += ": " + reason
	}
	return message
}

func themeErrorReason(err error) string {
	if err == nil {
		return "unknown error"
	}
	var pathErr *os.PathError
	if errors.As(err, &pathErr) && pathErr.Err != nil {
		return themeErrorReason(pathErr.Err)
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) && linkErr.Err != nil {
		return themeErrorReason(linkErr.Err)
	}
	return sanitizeDiagnosticReason(err.Error())
}

func validCustomThemeID(id string) bool {
	return len(id) <= maxCustomThemeIDLength && customThemeIDPattern.MatchString(id)
}

func reservedCustomThemeID(id string) bool {
	if id == "auto" {
		return true
	}
	_, ok := BuiltInThemeCatalog().Lookup(id)
	return ok
}

// LoadThemeCatalog loads built-in themes and top-level custom theme files from
// themesDir. Missing directories are normal; invalid files are skipped with
// sanitized diagnostics. It never creates or modifies theme files.
func LoadThemeCatalog(themesDir string) ThemeCatalogLoadResult {
	result := ThemeCatalogLoadResult{Catalog: BuiltInThemeCatalog(), invalid: map[string][]string{}}
	if themesDir == "" {
		return result
	}
	root, err := os.OpenRoot(themesDir)
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			result.Diagnostics = append(result.Diagnostics, "themes directory: "+themeErrorReason(err))
		}
		return result
	}
	defer root.Close()
	dir, err := root.Open(".")
	if err != nil {
		if !errors.Is(err, os.ErrNotExist) {
			result.Diagnostics = append(result.Diagnostics, "themes directory: "+themeErrorReason(err))
		}
		return result
	}
	entries, readErr := dir.ReadDir(-1)
	closeErr := dir.Close()
	if readErr != nil {
		result.Diagnostics = append(result.Diagnostics, "themes directory: cannot read entries: "+themeErrorReason(readErr))
		return result
	}
	if closeErr != nil {
		result.Diagnostics = append(result.Diagnostics, "themes directory: cannot close directory: "+themeErrorReason(closeErr))
		return result
	}

	var candidates []string
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
			continue
		}
		candidates = append(candidates, name)
	}
	sort.Strings(candidates)
	if len(candidates) > maxCustomThemeFiles {
		result.Diagnostics = append(result.Diagnostics, fmt.Sprintf(
			"themes directory: %d candidate theme files exceed limit of %d; only the first %d are considered",
			len(candidates), maxCustomThemeFiles, maxCustomThemeFiles))
		candidates = candidates[:maxCustomThemeFiles]
	}

	var loaded []ThemeEntry
	for _, name := range candidates {
		entry, diagnostics, ok := loadCustomThemeFile(root, name)
		result.Diagnostics = append(result.Diagnostics, diagnostics...)
		if !ok {
			stem := strings.ToLower(strings.TrimSuffix(name, ".json"))
			result.invalid[stem] = append(result.invalid[stem], diagnostics...)
			continue
		}
		loaded = append(loaded, entry)
	}
	sort.Slice(loaded, func(i, j int) bool { return loaded[i].ID < loaded[j].ID })
	builtInEntries := BuiltInThemeCatalog().Entries()
	merged := make([]ThemeEntry, 0, len(builtInEntries)+len(loaded))
	merged = append(merged, builtInEntries...)
	merged = append(merged, loaded...)
	catalog, err := buildCatalog(merged)
	if err != nil {
		result.Diagnostics = append(result.Diagnostics, "themes directory: "+sanitizeDiagnosticReason(err.Error()))
		return result
	}
	result.Catalog = catalog
	return result
}

func loadCustomThemeFile(root *os.Root, filename string) (ThemeEntry, []string, bool) {
	id := strings.TrimSuffix(filename, ".json")
	if !validCustomThemeID(id) {
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", "theme ID must be 1-32 lowercase ASCII letters/digits separated by single hyphens")}, false
	}
	if reservedCustomThemeID(id) {
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", "theme ID is reserved for a built-in theme")}, false
	}
	info, err := root.Lstat(filename)
	if err != nil {
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", "cannot inspect file: "+themeErrorReason(err))}, false
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", "symlink entries are not allowed")}, false
	}
	if !info.Mode().IsRegular() {
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", "must be a regular file")}, false
	}
	if info.Size() > maxCustomThemeFileBytes {
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", fmt.Sprintf("file exceeds %d-byte limit", maxCustomThemeFileBytes))}, false
	}
	file, err := root.Open(filename)
	if err != nil {
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", "cannot read file: "+themeErrorReason(err))}, false
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxCustomThemeFileBytes+1))
	closeErr := file.Close()
	if readErr != nil {
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", "cannot read file: "+themeErrorReason(readErr))}, false
	}
	if closeErr != nil {
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", "cannot close file: "+themeErrorReason(closeErr))}, false
	}
	if len(data) > maxCustomThemeFileBytes {
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", fmt.Sprintf("file exceeds %d-byte limit", maxCustomThemeFileBytes))}, false
	}
	doc, err := parseCustomThemeDocument(data)
	if err != nil {
		var schemaErr *customThemeSchemaError
		if errors.As(err, &schemaErr) {
			return ThemeEntry{}, []string{themeDiagnostic(filename, schemaErr.field, schemaErr.reason)}, false
		}
		return ThemeEntry{}, []string{themeDiagnostic(filename, "", "cannot parse theme: "+themeErrorReason(err))}, false
	}
	entry, issues := buildCustomThemeEntry(id, doc)
	if len(issues) > 0 {
		diagnostics := make([]string, 0, len(issues))
		for _, issue := range issues {
			diagnostics = append(diagnostics, themeDiagnostic(filename, issue.Field, issue.Reason))
		}
		return ThemeEntry{}, diagnostics, false
	}
	return entry, nil, true
}

func parseCustomThemeDocument(data []byte) (customThemeDocument, error) {
	var doc customThemeDocument
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.UseNumber()
	token, err := decoder.Token()
	if err != nil {
		return doc, &customThemeSchemaError{reason: "invalid JSON: " + sanitizeDiagnosticReason(err.Error())}
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return doc, &customThemeSchemaError{reason: "root must be a JSON object"}
	}
	seen := map[string]bool{}
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return doc, &customThemeSchemaError{reason: "invalid JSON: " + sanitizeDiagnosticReason(err.Error())}
		}
		key, ok := keyToken.(string)
		if !ok {
			return doc, &customThemeSchemaError{reason: "invalid JSON object key"}
		}
		if seen[key] {
			return doc, &customThemeSchemaError{field: key, reason: "duplicate field"}
		}
		seen[key] = true
		switch key {
		case "name":
			value, err := decodeCustomThemeString(decoder, "name")
			if err != nil {
				return doc, err
			}
			doc.name, doc.nameSet = value, true
		case "extends":
			value, err := decodeCustomThemeString(decoder, "extends")
			if err != nil {
				return doc, err
			}
			doc.extends, doc.extendsSet = value, true
		case "colors":
			colors, err := decodeCustomThemeColors(decoder)
			if err != nil {
				return doc, err
			}
			doc.colors, doc.colorsSet = colors, true
		default:
			return doc, &customThemeSchemaError{field: key, reason: "unknown field (field names are case-sensitive)"}
		}
	}
	token, err = decoder.Token()
	if err != nil {
		return doc, &customThemeSchemaError{reason: "invalid JSON: " + sanitizeDiagnosticReason(err.Error())}
	}
	if delim, ok := token.(json.Delim); !ok || delim != '}' {
		return doc, &customThemeSchemaError{reason: "invalid JSON object terminator"}
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return doc, &customThemeSchemaError{reason: "trailing data after JSON object"}
	}
	return doc, nil
}

func decodeCustomThemeString(decoder *json.Decoder, field string) (string, error) {
	token, err := decoder.Token()
	if err != nil {
		return "", &customThemeSchemaError{field: field, reason: "invalid JSON: " + sanitizeDiagnosticReason(err.Error())}
	}
	value, ok := token.(string)
	if !ok {
		return "", &customThemeSchemaError{field: field, reason: "must be a string"}
	}
	return value, nil
}

func decodeCustomThemeColors(decoder *json.Decoder) (map[string]string, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, &customThemeSchemaError{field: "colors", reason: "invalid JSON: " + sanitizeDiagnosticReason(err.Error())}
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return nil, &customThemeSchemaError{field: "colors", reason: "must be an object"}
	}
	colors := map[string]string{}
	seen := map[string]bool{}
	for decoder.More() {
		keyToken, err := decoder.Token()
		if err != nil {
			return nil, &customThemeSchemaError{field: "colors", reason: "invalid JSON: " + sanitizeDiagnosticReason(err.Error())}
		}
		key, ok := keyToken.(string)
		if !ok {
			return nil, &customThemeSchemaError{field: "colors", reason: "invalid JSON object key"}
		}
		field := "colors." + key
		if seen[key] {
			return nil, &customThemeSchemaError{field: field, reason: "duplicate field"}
		}
		seen[key] = true
		if themePaletteField(&ThemePalette{}, key) == nil {
			return nil, &customThemeSchemaError{field: field, reason: "unknown color token (names are case-sensitive)"}
		}
		value, err := decodeCustomThemeString(decoder, field)
		if err != nil {
			return nil, err
		}
		if !customThemeColorPattern.MatchString(value) {
			return nil, &customThemeSchemaError{field: field, reason: "must be a #RRGGBB color"}
		}
		colors[key] = strings.ToUpper(value)
	}
	token, err = decoder.Token()
	if err != nil {
		return nil, &customThemeSchemaError{field: "colors", reason: "invalid JSON: " + sanitizeDiagnosticReason(err.Error())}
	}
	if delim, ok := token.(json.Delim); !ok || delim != '}' {
		return nil, &customThemeSchemaError{field: "colors", reason: "invalid JSON object terminator"}
	}
	return colors, nil
}

func containsThemeControl(value string) bool {
	return strings.IndexFunc(value, unicode.IsControl) >= 0
}

func buildCustomThemeEntry(id string, doc customThemeDocument) (ThemeEntry, []customThemeFieldIssue) {
	var issues []customThemeFieldIssue
	add := func(field, reason string) {
		issues = append(issues, customThemeFieldIssue{Field: field, Reason: reason})
	}

	name := doc.name
	if !doc.nameSet {
		add("name", "missing required field")
	} else if containsThemeControl(name) {
		add("name", "must not contain control characters")
	} else {
		name = strings.TrimSpace(name)
		switch {
		case name == "":
			add("name", "must not be empty")
		case utf8.RuneCountInString(name) > maxCustomThemeNameRunes:
			add("name", fmt.Sprintf("must be at most %d characters", maxCustomThemeNameRunes))
		}
	}

	var baseID string
	if doc.extendsSet {
		raw := doc.extends
		switch {
		case strings.TrimSpace(raw) == "":
			add("extends", "must name a non-empty built-in theme ID")
		case raw == "auto":
			add("extends", "must name an explicit built-in theme, not auto")
		default:
			if _, ok := paletteDefinitions[raw]; !ok {
				add("extends", fmt.Sprintf("unknown built-in theme %s; custom inheritance is not supported", strconv.QuoteToASCII(sanitizeDiagnosticReason(raw))))
			} else {
				baseID = raw
			}
		}
	}

	var palette ThemePalette
	paletteResolved := false
	if doc.extendsSet {
		if baseID != "" {
			if !doc.colorsSet || len(doc.colors) == 0 {
				add("colors", "extends requires non-empty color overrides")
			} else {
				palette = paletteDefinitions[baseID]
				for _, token := range customThemeTokenOrder {
					if value, ok := doc.colors[token]; ok {
						*themePaletteField(&palette, token) = value
					}
				}
				paletteResolved = true
			}
		}
	} else {
		var missing []string
		for _, token := range customThemeTokenOrder {
			if _, ok := doc.colors[token]; !ok {
				missing = append(missing, token)
			}
		}
		if !doc.colorsSet || len(missing) > 0 {
			add("colors", "missing required tokens: "+strings.Join(missing, ", "))
		} else {
			for _, token := range customThemeTokenOrder {
				*themePaletteField(&palette, token) = doc.colors[token]
			}
			paletteResolved = true
		}
	}

	if paletteResolved {
		for _, issue := range validateThemePalette(palette) {
			add("colors."+issue.Token, issue.Reason)
		}
	}
	if len(issues) > 0 {
		return ThemeEntry{}, issues
	}
	return ThemeEntry{
		ID:             id,
		Label:          name,
		Classification: classifyThemeCanvas(palette.Canvas),
		Palette:        palette,
		Source:         ThemeSourceCustom,
	}, nil
}
