package cli

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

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
