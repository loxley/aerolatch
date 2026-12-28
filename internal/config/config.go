// Package config reads and writes Aerolatch's per-user TUI configuration.
package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// Store accesses <root>/config.json under the per-user application config root.
type Store struct {
	path string
}

// renameConfigFile and userConfigDir are replaceable in tests.
var renameConfigFile = os.Rename
var userConfigDir = os.UserConfigDir

// wrappedConfigError keeps error wrapping for errors.Is/errors.As while
// presenting a concise user-facing reason without long config or temp paths.
type wrappedConfigError struct {
	message string
	err     error
}

func (e *wrappedConfigError) Error() string {
	return e.message + ": " + conciseErrorReason(e.err)
}

func (e *wrappedConfigError) Unwrap() error { return e.err }

func wrapConfigError(message string, err error) error {
	return &wrappedConfigError{message: message, err: err}
}

func conciseErrorReason(err error) string {
	var pathErr *os.PathError
	if errors.As(err, &pathErr) {
		return conciseErrorReason(pathErr.Err)
	}
	var linkErr *os.LinkError
	if errors.As(err, &linkErr) {
		return conciseErrorReason(linkErr.Err)
	}
	return err.Error()
}

// New returns a Store rooted at os.UserConfigDir()/aerolatch.
func New() (*Store, error) {
	dir, err := userConfigDir()
	if err != nil {
		return nil, fmt.Errorf("resolve user config directory: %w", err)
	}
	return NewAt(filepath.Join(dir, "aerolatch")), nil
}

// NewAt returns a Store rooted at an explicit directory.
func NewAt(root string) *Store {
	return &Store{path: filepath.Join(root, "config.json")}
}

// Path returns the config file path, or an empty string for a nil Store.
func (s *Store) Path() string {
	if s == nil {
		return ""
	}
	return s.path
}

// ThemesDir returns the custom-theme directory under the same application
// config root as config.json, or an empty string for a nil or empty Store.
// It does not create or inspect the directory.
func (s *Store) ThemesDir() string {
	if s == nil || s.path == "" {
		return ""
	}
	return filepath.Join(filepath.Dir(s.path), "themes")
}

func decodeObject(data []byte) (map[string]json.RawMessage, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return nil, errors.New("config must be a JSON object")
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(trimmed, &object); err != nil {
		return nil, fmt.Errorf("invalid JSON: %w", err)
	}
	return object, nil
}

func themeString(raw json.RawMessage) (string, error) {
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", fmt.Errorf("invalid theme value: %w", err)
	}
	theme, ok := value.(string)
	if !ok {
		return "", errors.New("theme must be a string")
	}
	return theme, nil
}

// LoadTheme returns the saved theme string, or an empty string when the file is
// missing, unreadable, malformed, not an object, or has a non-string theme.
// Unknown theme values are returned for the caller to resolve or reject.
func (s *Store) LoadTheme() string {
	if s == nil || s.path == "" {
		return ""
	}
	data, err := os.ReadFile(s.path)
	if err != nil {
		return ""
	}
	object, err := decodeObject(data)
	if err != nil {
		return ""
	}
	raw, ok := object["theme"]
	if !ok {
		return ""
	}
	theme, err := themeString(raw)
	if err != nil {
		return ""
	}
	return theme
}

// SaveTheme atomically writes the canonical theme ID while preserving unknown
// top-level settings from an existing valid config object. Existing malformed,
// unreadable, non-object, or non-string-theme config files are never overwritten.
func (s *Store) SaveTheme(theme string) error {
	if s == nil || s.path == "" {
		return errors.New("config store is unavailable")
	}
	if strings.TrimSpace(theme) == "" {
		return errors.New("theme ID must not be empty")
	}
	object := map[string]json.RawMessage{}
	data, err := os.ReadFile(s.path)
	switch {
	case err == nil:
		object, err = decodeObject(data)
		if err != nil {
			return wrapConfigError("read existing config", err)
		}
		if raw, ok := object["theme"]; ok {
			if _, err := themeString(raw); err != nil {
				return wrapConfigError("read existing config", err)
			}
		}
	case errors.Is(err, os.ErrNotExist):
	default:
		return wrapConfigError("read existing config", err)
	}
	encodedTheme, err := json.Marshal(theme)
	if err != nil {
		return fmt.Errorf("encode theme: %w", err)
	}
	object["theme"] = encodedTheme
	encoded, err := json.MarshalIndent(object, "", "  ")
	if err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	encoded = append(encoded, '\n')
	return writeConfigAtomic(s.path, encoded)
}

func writeConfigAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return wrapConfigError("create config directory", err)
	}
	temp, err := os.CreateTemp(dir, ".config-*.tmp")
	if err != nil {
		return wrapConfigError("create temporary config", err)
	}
	tempPath := temp.Name()
	renamed := false
	defer func() {
		if !renamed {
			_ = temp.Close()
			_ = os.Remove(tempPath)
		}
	}()
	if err := temp.Chmod(0o600); err != nil {
		return wrapConfigError("set config permissions", err)
	}
	if _, err := temp.Write(data); err != nil {
		return wrapConfigError("write temporary config", err)
	}
	if err := temp.Sync(); err != nil {
		return wrapConfigError("sync temporary config", err)
	}
	if err := temp.Close(); err != nil {
		return wrapConfigError("close temporary config", err)
	}
	if err := renameConfigFile(tempPath, path); err != nil {
		return wrapConfigError("replace config", err)
	}
	renamed = true
	// Best effort: some platforms/filesystems do not support syncing directories.
	if dirFile, err := os.Open(dir); err == nil {
		_ = dirFile.Sync()
		_ = dirFile.Close()
	}
	return nil
}
