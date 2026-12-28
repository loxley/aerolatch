package dashboard

import (
	"testing"

	"charm.land/lipgloss/v2"
)

func TestThemeTokensAdaptToDarkAndLightThemes(t *testing.T) {
	cases := []struct {
		name    string
		hint    string
		surface string
		ink     string
		accent  string
		good    string
		warn    string
		bad     string
	}{
		{
			name: "light", hint: "0;15",
			surface: "#E2E8F0", ink: "#0F172A",
			accent: "#007A80", good: "#087A36", warn: "#996000", bad: "#B52540",
		},
		{
			name: "dark", hint: "15;0",
			surface: "#1B2A3A", ink: "#E6EEF5",
			accent: "#63E6DF", good: "#80ED99", warn: "#F5C76B", bad: "#FF728A",
		},
		{
			name: "fallback dark", hint: "",
			surface: "#1B2A3A", ink: "#E6EEF5",
			accent: "#63E6DF", good: "#80ED99", warn: "#F5C76B", bad: "#FF728A",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("COLORFGBG", tc.hint)
			p := newPalette()
			checks := []struct {
				name string
				got  any
				want any
			}{
				{"surface", p.tokens.surface, lipgloss.Color(tc.surface)},
				{"ink", p.tokens.ink, lipgloss.Color(tc.ink)},
				{"accent", p.tokens.accent, lipgloss.Color(tc.accent)},
				{"good", p.tokens.good, lipgloss.Color(tc.good)},
				{"warn", p.tokens.warn, lipgloss.Color(tc.warn)},
				{"bad", p.tokens.bad, lipgloss.Color(tc.bad)},
			}
			for _, check := range checks {
				if check.got != check.want {
					t.Errorf("%s token = %v, want %v", check.name, check.got, check.want)
				}
			}
			if got := p.surfaceTone(toneNeutral, false).GetBackground(); got != p.tokens.surface {
				t.Errorf("surface background = %v, want %v", got, p.tokens.surface)
			}
			if got := p.surfaceTone(toneAccent, true).GetForeground(); got != p.tokens.accent {
				t.Errorf("surface accent foreground = %v, want %v", got, p.tokens.accent)
			}
			for name, style := range map[string]lipgloss.Style{"ink": p.ink, "brand": p.brand, "accent": p.accent} {
				if _, ok := style.GetBackground().(lipgloss.NoColor); !ok {
					t.Errorf("%s text style painted a background: %v", name, style.GetBackground())
				}
			}
			if got := p.defaultTone(toneWarn, true); got.GetForeground() != p.tokens.warn || !got.GetBold() {
				t.Errorf("warn tone style = fg %v bold %v", got.GetForeground(), got.GetBold())
			}
			if got := p.defaultTone(toneBad, false).GetForeground(); got != p.tokens.bad {
				t.Errorf("bad tone foreground = %v, want %v", got, p.tokens.bad)
			}
			if got := p.defaultTone(toneSubtle, false).GetForeground(); got != p.tokens.subtle {
				t.Errorf("subtle tone foreground = %v, want %v", got, p.tokens.subtle)
			}
			if got := p.defaultTone(toneMuted, false).GetForeground(); got != p.tokens.muted {
				t.Errorf("muted tone foreground = %v, want %v", got, p.tokens.muted)
			}
			if got := p.defaultTone(toneGood, false).GetForeground(); got != p.tokens.good {
				t.Errorf("good tone foreground = %v, want %v", got, p.tokens.good)
			}
			if got := p.defaultTone(toneNeutral, false).GetForeground(); got != p.tokens.ink {
				t.Errorf("neutral tone foreground = %v, want %v", got, p.tokens.ink)
			}
		})
	}
}
