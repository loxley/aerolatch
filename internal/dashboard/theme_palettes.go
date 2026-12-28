package dashboard

// Explicit TUI theme palettes. Each palette records its upstream source commit and
// any contrast-adjusted tokens derived from the same official hue. Auto continues
// to use the terminal-adaptive tokens in theme.go. Where listed per-theme
// comments name contrast-adjusted or derived tokens, surfaces/selection and other
// tokens are lightness-adjusted variants of the same official upstream roles.
// All explicit palettes pass the deterministic contrast tests in theme_explicit_test.go.

// ThemePalette is the fixed color-token definition for an explicit theme.
type ThemePalette struct {
	Canvas, Surface, SurfaceSelected, Rule, Ink, Muted, Subtle, Accent, Brand, Good, Warn, Bad string
}

var paletteDefinitions = map[string]ThemePalette{
	// catppuccin-latte: Catppuccin palette.json (MIT, catppuccin/palette commit 07d02aa110ef9eb7e7427afca5c73ba9cf7f8ebd).
	// Contrast-adjusted from official roles: surface, ink, muted, accent, brand, good, warn, bad, subtle.
	"catppuccin-latte": {
		Canvas:          "#eff1f5",
		Surface:         "#DFE2EA",
		SurfaceSelected: "#bcc0cc",
		Rule:            "#acb0be",
		Ink:             "#4A4D67",
		Muted:           "#5A5D75",
		Subtle:          "#7B7F93",
		Accent:          "#11696E",
		Brand:           "#0B56ED",
		Good:            "#2E731F",
		Warn:            "#8C5912",
		Bad:             "#C70E36",
	},
	// catppuccin-frappe: Catppuccin palette.json (MIT, catppuccin/palette commit 07d02aa110ef9eb7e7427afca5c73ba9cf7f8ebd).
	"catppuccin-frappe": {
		Canvas:          "#303446",
		Surface:         "#292c3c",
		SurfaceSelected: "#51576d",
		Rule:            "#626880",
		Ink:             "#c6d0f5",
		Muted:           "#b5bfe2",
		Subtle:          "#838ba7",
		Accent:          "#81c8be",
		Brand:           "#8caaee",
		Good:            "#a6d189",
		Warn:            "#e5c890",
		Bad:             "#e78284",
	},
	// catppuccin-macchiato: Catppuccin palette.json (MIT, catppuccin/palette commit 07d02aa110ef9eb7e7427afca5c73ba9cf7f8ebd).
	"catppuccin-macchiato": {
		Canvas:          "#24273a",
		Surface:         "#1e2030",
		SurfaceSelected: "#494d64",
		Rule:            "#5b6078",
		Ink:             "#cad3f5",
		Muted:           "#b8c0e0",
		Subtle:          "#8087a2",
		Accent:          "#8bd5ca",
		Brand:           "#8aadf4",
		Good:            "#a6da95",
		Warn:            "#eed49f",
		Bad:             "#ed8796",
	},
	// catppuccin-mocha: Catppuccin palette.json (MIT, catppuccin/palette commit 07d02aa110ef9eb7e7427afca5c73ba9cf7f8ebd).
	// Contrast-adjusted from official roles: surface.
	"catppuccin-mocha": {
		Canvas:          "#1e1e2e",
		Surface:         "#28283D",
		SurfaceSelected: "#45475a",
		Rule:            "#585b70",
		Ink:             "#cdd6f4",
		Muted:           "#bac2de",
		Subtle:          "#7f849c",
		Accent:          "#94e2d5",
		Brand:           "#89b4fa",
		Good:            "#a6e3a1",
		Warn:            "#f9e2af",
		Bad:             "#f38ba8",
	},
	// tokyo-night: Tokyo Night README palette table (MIT, tokyo-night/tokyo-night-vscode-theme commit 7c0f11eaef322f293621ca7befe462214b7ea468).
	// Contrast-adjusted from official roles: subtle.
	"tokyo-night": {
		Canvas:          "#1a1b26",
		Surface:         "#24283b",
		SurfaceSelected: "#414868",
		Rule:            "#414868",
		Ink:             "#c0caf5",
		Muted:           "#9aa5ce",
		Subtle:          "#66709F",
		Accent:          "#7dcfff",
		Brand:           "#7aa2f7",
		Good:            "#9ece6a",
		Warn:            "#e0af68",
		Bad:             "#f7768e",
	},
	// nord: Nord src/nord.css (MIT, nordtheme/nord commit 1cef71605416a222e57225b544540ce0fcec18d4).
	// Contrast-adjusted from official roles: brand, bad, surfaceSelected.
	"nord": {
		Canvas:          "#2e3440",
		Surface:         "#3b4252",
		SurfaceSelected: "#464F62",
		Rule:            "#4c566a",
		Ink:             "#eceff4",
		Muted:           "#d8dee9",
		Subtle:          "#81a1c1",
		Accent:          "#88c0d0",
		Brand:           "#96B1CC",
		Good:            "#a3be8c",
		Warn:            "#ebcb8b",
		Bad:             "#D89FA4",
	},
	// gruvbox-dark: Gruvbox colors/gruvbox.vim (MIT/X11, morhetz/gruvbox commit ef8864bb42bf244f0295d1c5a403b27e3d139695).
	// Contrast-adjusted from official roles: brand, bad.
	"gruvbox-dark": {
		Canvas:          "#282828",
		Surface:         "#3c3836",
		SurfaceSelected: "#504945",
		Rule:            "#665c54",
		Ink:             "#ebdbb2",
		Muted:           "#bdae93",
		Subtle:          "#928374",
		Accent:          "#8ec07c",
		Brand:           "#88A99C",
		Good:            "#b8bb26",
		Warn:            "#fabd2f",
		Bad:             "#FC7C6D",
	},
	// gruvbox-light: Gruvbox colors/gruvbox.vim (MIT/X11, morhetz/gruvbox commit ef8864bb42bf244f0295d1c5a403b27e3d139695).
	// Contrast-adjusted from official roles: accent, good, warn.
	"gruvbox-light": {
		Canvas:          "#fbf1c7",
		Surface:         "#f2e5bc",
		SurfaceSelected: "#d5c4a1",
		Rule:            "#bdae93",
		Ink:             "#3c3836",
		Muted:           "#504945",
		Subtle:          "#7c6f64",
		Accent:          "#3B6D4E",
		Brand:           "#8f3f71",
		Good:            "#6D680D",
		Warn:            "#8D5C10",
		Bad:             "#9d0006",
	},
	// solarized-dark: Solarized README color table (MIT, altercation/solarized commit 62f656a02f93c5190a8753159e34b385588d5ff3).
	// Contrast-adjusted from official roles: surfaceSelected, muted, accent, brand, good, warn, bad, subtle.
	"solarized-dark": {
		Canvas:          "#002b36",
		Surface:         "#073642",
		SurfaceSelected: "#1f4d59",
		Rule:            "#586e75",
		Ink:             "#eee8d5",
		Muted:           "#94A2A2",
		Subtle:          "#657E86",
		Accent:          "#2EB2A8",
		Brand:           "#49A1DE",
		Good:            "#8EA400",
		Warn:            "#C29300",
		Bad:             "#E87876",
	},
	// solarized-light: Solarized README color table (MIT, altercation/solarized commit 62f656a02f93c5190a8753159e34b385588d5ff3).
	// Contrast-adjusted from official roles: surfaceSelected, muted, accent, brand, good, warn, bad.
	"solarized-light": {
		Canvas:          "#fdf6e3",
		Surface:         "#eee8d5",
		SurfaceSelected: "#d3cbb8",
		Rule:            "#93a1a1",
		Ink:             "#073642",
		Muted:           "#546A70",
		Subtle:          "#657b83",
		Accent:          "#1E726C",
		Brand:           "#1E6CA4",
		Good:            "#606E00",
		Warn:            "#826300",
		Bad:             "#C92522",
	},
	// dracula: Dracula README OSS palette (MIT, dracula/dracula-theme commit f7dd2bb6a8a35637a398e8a8a3a0bab5174aa18d).
	// Derived/contrast-adjusted from official roles: surface and surfaceSelected are derived from current-line/selection #44475a (upstream selection equals current-line); muted, subtle, and bad are contrast-adjusted; other tokens official.
	"dracula": {
		Canvas:          "#282a36",
		Surface:         "#343746",
		SurfaceSelected: "#52566e",
		Rule:            "#44475a",
		Ink:             "#f8f8f2",
		Muted:           "#bdc4e6",
		Subtle:          "#7f87b2",
		Accent:          "#8be9fd",
		Brand:           "#bd93f9",
		Good:            "#50fa7b",
		Warn:            "#ffb86c",
		Bad:             "#FF7575",
	},
}
