package config

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

func decodeAny(t *testing.T, raw []byte) any {
	t.Helper()
	decoder := json.NewDecoder(strings.NewReader(string(raw)))
	decoder.UseNumber()
	var value any
	if err := decoder.Decode(&value); err != nil {
		t.Fatal(err)
	}
	return value
}

func tempFiles(t *testing.T, dir string) []string {
	t.Helper()
	matches, err := filepath.Glob(filepath.Join(dir, ".config-*"))
	if err != nil {
		t.Fatal(err)
	}
	return matches
}

func TestStorePathResolution(t *testing.T) {
	if got := (*Store)(nil).Path(); got != "" {
		t.Fatalf("nil Store path = %q", got)
	}
	if got := (*Store)(nil).ThemesDir(); got != "" {
		t.Fatalf("nil Store themes dir = %q", got)
	}
	if got := (&Store{}).ThemesDir(); got != "" {
		t.Fatalf("empty Store themes dir = %q", got)
	}
	root := "/tmp/example-root"
	if got, want := NewAt(root).Path(), filepath.Join(root, "config.json"); got != want {
		t.Fatalf("NewAt path = %q, want %q", got, want)
	}
	if got, want := NewAt(root).ThemesDir(), filepath.Join(root, "themes"); got != want {
		t.Fatalf("NewAt themes dir = %q, want %q", got, want)
	}
	tempRoot := filepath.Join(t.TempDir(), "root")
	tempStore := NewAt(tempRoot)
	if got, want := tempStore.ThemesDir(), filepath.Join(tempRoot, "themes"); got != want {
		t.Fatalf("temp themes dir = %q, want %q", got, want)
	}
	if _, err := os.Stat(tempStore.ThemesDir()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("ThemesDir created directory: %v", err)
	}
	userDir, err := os.UserConfigDir()
	if err != nil {
		t.Skipf("os.UserConfigDir unavailable: %v", err)
	}
	store, err := New()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := store.Path(), filepath.Join(userDir, "aerolatch", "config.json"); got != want {
		t.Fatalf("New path = %q, want %q", got, want)
	}
	if got, want := store.ThemesDir(), filepath.Join(userDir, "aerolatch", "themes"); got != want {
		t.Fatalf("New themes dir = %q, want %q", got, want)
	}
}

func TestLoadThemeFallbacks(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content *string
		want    string
	}{
		{name: "missing", want: ""},
		{name: "valid", content: stringPtr(`{"theme":"dracula","future":true}`), want: "dracula"},
		{name: "unknown value", content: stringPtr(`{"theme":"future-theme"}`), want: "future-theme"},
		{name: "missing field", content: stringPtr(`{"other":true}`), want: ""},
		{name: "malformed", content: stringPtr(`{"theme":`), want: ""},
		{name: "array", content: stringPtr(`["dracula"]`), want: ""},
		{name: "null", content: stringPtr(`null`), want: ""},
		{name: "string", content: stringPtr(`"dracula"`), want: ""},
		{name: "number theme", content: stringPtr(`{"theme":1}`), want: ""},
		{name: "null theme", content: stringPtr(`{"theme":null}`), want: ""},
		{name: "array theme", content: stringPtr(`{"theme":["dracula"]}`), want: ""},
		{name: "object theme", content: stringPtr(`{"theme":{"id":"dracula"}}`), want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			store := NewAt(root)
			if tc.content != nil {
				if err := os.WriteFile(store.Path(), []byte(*tc.content), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			if got := store.LoadTheme(); got != tc.want {
				t.Fatalf("LoadTheme = %q, want %q", got, tc.want)
			}
		})
	}
	t.Run("unreadable", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX permissions not applicable")
		}
		root := t.TempDir()
		store := NewAt(root)
		if err := os.WriteFile(store.Path(), []byte(`{"theme":"dracula"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(store.Path(), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(store.Path(), 0o600) })
		if os.Geteuid() != 0 {
			if got := store.LoadTheme(); got != "" {
				t.Fatalf("unreadable LoadTheme = %q, want empty", got)
			}
		}
	})
}

func stringPtr(value string) *string { return &value }

func TestSaveThemeCreatesAtomicConfigAndPermissions(t *testing.T) {
	root := filepath.Join(t.TempDir(), "aerolatch")
	store := NewAt(root)
	if err := store.SaveTheme("dracula"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	var document map[string]json.RawMessage
	if err := json.Unmarshal(data, &document); err != nil {
		t.Fatal(err)
	}
	var theme string
	if err := json.Unmarshal(document["theme"], &theme); err != nil || theme != "dracula" {
		t.Fatalf("saved theme = %q, %v", theme, err)
	}
	if matches := tempFiles(t, root); len(matches) != 0 {
		t.Fatalf("temporary files left behind: %v", matches)
	}
	if _, err := os.Stat(filepath.Join(root, "themes")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("themes directory must not be created: %v", err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(store.Path())
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode().Perm() != 0o600 {
			t.Fatalf("config mode = %o, want 600", info.Mode().Perm())
		}
		dirInfo, err := os.Stat(root)
		if err != nil {
			t.Fatal(err)
		}
		if dirInfo.Mode().Perm() != 0o700 {
			t.Fatalf("config dir mode = %o, want 700", dirInfo.Mode().Perm())
		}
	}
}

func TestSaveThemePreservesUnknownSettings(t *testing.T) {
	root := t.TempDir()
	store := NewAt(root)
	initial := []byte(`{"theme":"future-theme","unknown":{"nested":[1,true,{"x":"y"}]},"count":12345678901234567890}`)
	if err := os.WriteFile(store.Path(), initial, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.SaveTheme("nord"); err != nil {
		t.Fatal(err)
	}
	updated, err := os.ReadFile(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	before := decodeAny(t, initial).(map[string]any)
	after := decodeAny(t, updated).(map[string]any)
	if after["theme"] != "nord" {
		t.Fatalf("theme = %v", after["theme"])
	}
	if !reflect.DeepEqual(before["unknown"], after["unknown"]) {
		t.Fatalf("unknown setting changed: %v -> %v", before["unknown"], after["unknown"])
	}
	if !reflect.DeepEqual(before["count"], after["count"]) {
		t.Fatalf("unknown number changed: %v -> %v", before["count"], after["count"])
	}
	if got := store.LoadTheme(); got != "nord" {
		t.Fatalf("LoadTheme after save = %q", got)
	}
}

func TestSaveThemeRefusesInvalidExistingConfigWithoutOverwrite(t *testing.T) {
	for _, tc := range []struct {
		name    string
		content string
	}{
		{name: "malformed", content: `{"theme":`},
		{name: "array", content: `[]`},
		{name: "null", content: `null`},
		{name: "string", content: `"dracula"`},
		{name: "non-string number theme", content: `{"theme":1,"keep":true}`},
		{name: "non-string null theme", content: `{"theme":null,"keep":true}`},
		{name: "non-string object theme", content: `{"theme":{},"keep":true}`},
		{name: "non-string array theme", content: `{"theme":[],"keep":true}`},
		{name: "trailing content", content: `{"theme":"nord"} {}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			store := NewAt(root)
			if err := os.WriteFile(store.Path(), []byte(tc.content), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := store.SaveTheme("dracula"); err == nil {
				t.Fatal("SaveTheme succeeded for invalid existing config")
			}
			after, err := os.ReadFile(store.Path())
			if err != nil {
				t.Fatal(err)
			}
			if string(after) != tc.content {
				t.Fatalf("existing config was modified: %q -> %q", tc.content, after)
			}
			if matches := tempFiles(t, root); len(matches) != 0 {
				t.Fatalf("temporary files left behind: %v", matches)
			}
		})
	}
	t.Run("path is directory", func(t *testing.T) {
		root := t.TempDir()
		store := NewAt(root)
		if err := os.Mkdir(store.Path(), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := store.SaveTheme("dracula"); err == nil {
			t.Fatal("SaveTheme succeeded when config path is a directory")
		}
		if info, err := os.Stat(store.Path()); err != nil || !info.IsDir() {
			t.Fatalf("config path changed: %v, info=%v", err, info)
		}
		if matches := tempFiles(t, root); len(matches) != 0 {
			t.Fatalf("temporary files left behind: %v", matches)
		}
	})
	t.Run("unreadable existing config", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("POSIX permissions not applicable")
		}
		root := t.TempDir()
		store := NewAt(root)
		content := []byte(`{"theme":"nord"}`)
		if err := os.WriteFile(store.Path(), content, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(store.Path(), 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(store.Path(), 0o600) })
		if os.Geteuid() == 0 {
			t.Skip("root bypasses file permissions")
		}
		if err := store.SaveTheme("dracula"); err == nil {
			t.Fatal("SaveTheme succeeded for unreadable config")
		}
		if err := os.Chmod(store.Path(), 0o600); err != nil {
			t.Fatal(err)
		}
		after, err := os.ReadFile(store.Path())
		if err != nil {
			t.Fatal(err)
		}
		if string(after) != string(content) {
			t.Fatalf("unreadable config was modified: %q", after)
		}
	})
}

func TestSaveThemeRenameFailureCleansUpTempFile(t *testing.T) {
	root := t.TempDir()
	store := NewAt(root)
	original := renameConfigFile
	renameConfigFile = func(oldPath, newPath string) error {
		if _, err := os.Stat(oldPath); err != nil {
			t.Fatalf("temporary file missing during rename: %v", err)
		}
		return io.ErrUnexpectedEOF
	}
	t.Cleanup(func() { renameConfigFile = original })
	if err := store.SaveTheme("dracula"); err == nil || !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("SaveTheme error = %v", err)
	}
	if _, err := os.Stat(store.Path()); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("config file exists after failed rename: %v", err)
	}
	if matches := tempFiles(t, root); len(matches) != 0 {
		t.Fatalf("temporary files left behind: %v", matches)
	}
}

func TestSaveThemeValidation(t *testing.T) {
	if err := (*Store)(nil).SaveTheme("dracula"); err == nil {
		t.Fatal("nil Store SaveTheme succeeded")
	}
	store := NewAt(t.TempDir())
	for _, theme := range []string{"", "   "} {
		if err := store.SaveTheme(theme); err == nil {
			t.Fatalf("SaveTheme(%q) succeeded", theme)
		}
		if _, err := os.Stat(store.Path()); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("config created for invalid theme %q", theme)
		}
	}
}

func TestNewUserConfigDirError(t *testing.T) {
	original := userConfigDir
	userConfigDir = func() (string, error) { return "", errors.New("no home") }
	t.Cleanup(func() { userConfigDir = original })
	if store, err := New(); err == nil || store != nil || !strings.Contains(err.Error(), "resolve user config directory") {
		t.Fatalf("New() = %v, %v", store, err)
	}
}

func TestStoreEmptyAndInvalidRawTheme(t *testing.T) {
	var nilStore *Store
	if got := nilStore.LoadTheme(); got != "" {
		t.Fatalf("nil LoadTheme = %q", got)
	}
	if got := (&Store{}).LoadTheme(); got != "" {
		t.Fatalf("empty Store LoadTheme = %q", got)
	}
	if err := (&Store{}).SaveTheme("dracula"); err == nil {
		t.Fatal("empty Store SaveTheme succeeded")
	}
	if _, err := themeString(json.RawMessage("{")); err == nil || !strings.Contains(err.Error(), "invalid theme value") {
		t.Fatalf("invalid raw theme error = %v", err)
	}
	dirRoot := t.TempDir()
	store := NewAt(dirRoot)
	if err := os.Mkdir(store.Path(), 0o700); err != nil {
		t.Fatal(err)
	}
	if got := store.LoadTheme(); got != "" {
		t.Fatalf("directory config LoadTheme = %q", got)
	}
}

func TestWriteConfigAtomicFailures(t *testing.T) {
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeConfigAtomic(filepath.Join(blocker, "config.json"), []byte("{}")); err == nil || !strings.Contains(err.Error(), "create config directory") {
		t.Fatalf("mkdir failure = %v", err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	if os.Geteuid() == 0 {
		return
	}
	readonly := t.TempDir()
	if err := os.Chmod(readonly, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readonly, 0o700) })
	if err := writeConfigAtomic(filepath.Join(readonly, "config.json"), []byte("{}")); err == nil || !strings.Contains(err.Error(), "create temporary config") {
		t.Fatalf("createtemp failure = %v", err)
	}
}

func TestSaveThemeErrorsOmitLongPathsAndPreserveWrapping(t *testing.T) {
	t.Run("rename link error", func(t *testing.T) {
		longRoot := filepath.Join(t.TempDir(), strings.Repeat("long-directory-segment-", 10))
		store := NewAt(longRoot)
		original := renameConfigFile
		renameConfigFile = func(oldPath, newPath string) error {
			return &os.LinkError{Op: "rename", Old: oldPath, New: newPath, Err: os.ErrPermission}
		}
		t.Cleanup(func() { renameConfigFile = original })
		err := store.SaveTheme("dracula")
		if err == nil {
			t.Fatal("SaveTheme succeeded despite rename permission error")
		}
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("errors.Is(permission) = false: %v", err)
		}
		message := err.Error()
		if !strings.Contains(message, "replace config") || !strings.Contains(strings.ToLower(message), "permission denied") {
			t.Fatalf("concise error message = %q", message)
		}
		if strings.Contains(message, longRoot) || strings.Contains(message, "long-directory-segment-") {
			t.Fatalf("user-facing error leaked long path: %q", message)
		}
		var linkErr *os.LinkError
		if !errors.As(err, &linkErr) || !strings.Contains(linkErr.Old, "long-directory-segment-") || !strings.Contains(linkErr.New, "long-directory-segment-") {
			t.Fatalf("underlying LinkError not preserved: %#v", linkErr)
		}
	})

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		return
	}
	t.Run("nested readonly path error", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), strings.Repeat("long-directory-segment-", 10))
		if err := os.MkdirAll(root, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(root, 0o500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(root, 0o700) })
		store := NewAt(root)
		err := store.SaveTheme("dracula")
		if err == nil {
			t.Fatal("SaveTheme succeeded in read-only directory")
		}
		if !errors.Is(err, os.ErrPermission) {
			t.Fatalf("errors.Is(permission) = false: %v", err)
		}
		message := err.Error()
		if !strings.Contains(message, "create temporary config") || !strings.Contains(strings.ToLower(message), "permission denied") {
			t.Fatalf("concise error message = %q", message)
		}
		if strings.Contains(message, root) || strings.Contains(message, "long-directory-segment-") {
			t.Fatalf("user-facing error leaked long path: %q", message)
		}
		var pathErr *os.PathError
		if !errors.As(err, &pathErr) || pathErr.Path == "" {
			t.Fatalf("underlying PathError not preserved: %#v", pathErr)
		}
		if matches := tempFiles(t, root); len(matches) != 0 {
			t.Fatalf("temporary files left behind: %v", matches)
		}
	})
}
