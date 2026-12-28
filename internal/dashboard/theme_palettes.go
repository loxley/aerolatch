package dashboard

// Explicit TUI theme palettes. Each palette records its upstream source commit and
// any contrast-adjusted tokens derived from the same official hue. Auto continues
// to use the terminal-adaptive tokens in theme.go. Where listed per-theme
// comments name contrast-adjusted or derived tokens, surfaces/selection and other
// tokens are lightness-adjusted variants of the same official upstream roles.
// All explicit palettes pass the deterministic contrast tests in theme_explicit_test.go.

type paletteDefinition struct {
	canvas, surface, surfaceSelected, rule, ink, muted, subtle, accent, brand, good, warn, bad string
}

var paletteDefinitions = map[string]paletteDefinition{
	// catppuccin-latte: Catppuccin palette.json (MIT, catppuccin/palette commit 07d02aa110ef9eb7e7427afca5c73ba9cf7f8ebd).
	// Contrast-adjusted from official roles: surface, ink, muted, accent, brand, good, warn, bad, subtle.
	"catppuccin-latte": {
		canvas:          "#eff1f5",
		surface:         "#DFE2EA",
		surfaceSelected: "#bcc0cc",
		rule:            "#acb0be",
		ink:             "#4A4D67",
		muted:           "#5A5D75",
		subtle:          "#7B7F93",
		accent:          "#11696E",
		brand:           "#0B56ED",
		good:            "#2E731F",
		warn:            "#8C5912",
		bad:             "#C70E36",
	},
	// catppuccin-frappe: Catppuccin palette.json (MIT, catppuccin/palette commit 07d02aa110ef9eb7e7427afca5c73ba9cf7f8ebd).
	"catppuccin-frappe": {
		canvas:          "#303446",
		surface:         "#292c3c",
		surfaceSelected: "#51576d",
		rule:            "#626880",
		ink:             "#c6d0f5",
		muted:           "#b5bfe2",
		subtle:          "#838ba7",
		accent:          "#81c8be",
		brand:           "#8caaee",
		good:            "#a6d189",
		warn:            "#e5c890",
		bad:             "#e78284",
	},
	// catppuccin-macchiato: Catppuccin palette.json (MIT, catppuccin/palette commit 07d02aa110ef9eb7e7427afca5c73ba9cf7f8ebd).
	"catppuccin-macchiato": {
		canvas:          "#24273a",
		surface:         "#1e2030",
		surfaceSelected: "#494d64",
		rule:            "#5b6078",
		ink:             "#cad3f5",
		muted:           "#b8c0e0",
		subtle:          "#8087a2",
		accent:          "#8bd5ca",
		brand:           "#8aadf4",
		good:            "#a6da95",
		warn:            "#eed49f",
		bad:             "#ed8796",
	},
	// catppuccin-mocha: Catppuccin palette.json (MIT, catppuccin/palette commit 07d02aa110ef9eb7e7427afca5c73ba9cf7f8ebd).
	// Contrast-adjusted from official roles: surface.
	"catppuccin-mocha": {
		canvas:          "#1e1e2e",
		surface:         "#28283D",
		surfaceSelected: "#45475a",
		rule:            "#585b70",
		ink:             "#cdd6f4",
		muted:           "#bac2de",
		subtle:          "#7f849c",
		accent:          "#94e2d5",
		brand:           "#89b4fa",
		good:            "#a6e3a1",
		warn:            "#f9e2af",
		bad:             "#f38ba8",
	},
	// tokyo-night: Tokyo Night README palette table (MIT, tokyo-night/tokyo-night-vscode-theme commit 7c0f11eaef322f293621ca7befe462214b7ea468).
	// Contrast-adjusted from official roles: subtle.
	"tokyo-night": {
		canvas:          "#1a1b26",
		surface:         "#24283b",
		surfaceSelected: "#414868",
		rule:            "#414868",
		ink:             "#c0caf5",
		muted:           "#9aa5ce",
		subtle:          "#66709F",
		accent:          "#7dcfff",
		brand:           "#7aa2f7",
		good:            "#9ece6a",
		warn:            "#e0af68",
		bad:             "#f7768e",
	},
	// nord: Nord src/nord.css (MIT, nordtheme/nord commit 1cef71605416a222e57225b544540ce0fcec18d4).
	// Contrast-adjusted from official roles: brand, bad, surfaceSelected.
	"nord": {
		canvas:          "#2e3440",
		surface:         "#3b4252",
		surfaceSelected: "#464F62",
		rule:            "#4c566a",
		ink:             "#eceff4",
		muted:           "#d8dee9",
		subtle:          "#81a1c1",
		accent:          "#88c0d0",
		brand:           "#96B1CC",
		good:            "#a3be8c",
		warn:            "#ebcb8b",
		bad:             "#D89FA4",
	},
	// gruvbox-dark: Gruvbox colors/gruvbox.vim (MIT/X11, morhetz/gruvbox commit ef8864bb42bf244f0295d1c5a403b27e3d139695).
	// Contrast-adjusted from official roles: brand, bad.
	"gruvbox-dark": {
		canvas:          "#282828",
		surface:         "#3c3836",
		surfaceSelected: "#504945",
		rule:            "#665c54",
		ink:             "#ebdbb2",
		muted:           "#bdae93",
		subtle:          "#928374",
		accent:          "#8ec07c",
		brand:           "#88A99C",
		good:            "#b8bb26",
		warn:            "#fabd2f",
		bad:             "#FC7C6D",
	},
	// gruvbox-light: Gruvbox colors/gruvbox.vim (MIT/X11, morhetz/gruvbox commit ef8864bb42bf244f0295d1c5a403b27e3d139695).
	// Contrast-adjusted from official roles: accent, good, warn.
	"gruvbox-light": {
		canvas:          "#fbf1c7",
		surface:         "#f2e5bc",
		surfaceSelected: "#d5c4a1",
		rule:            "#bdae93",
		ink:             "#3c3836",
		muted:           "#504945",
		subtle:          "#7c6f64",
		accent:          "#3B6D4E",
		brand:           "#8f3f71",
		good:            "#6D680D",
		warn:            "#8D5C10",
		bad:             "#9d0006",
	},
	// solarized-dark: Solarized README color table (MIT, altercation/solarized commit 62f656a02f93c5190a8753159e34b385588d5ff3).
	// Contrast-adjusted from official roles: surfaceSelected, muted, accent, brand, good, warn, bad, subtle.
	"solarized-dark": {
		canvas:          "#002b36",
		surface:         "#073642",
		surfaceSelected: "#1f4d59",
		rule:            "#586e75",
		ink:             "#eee8d5",
		muted:           "#94A2A2",
		subtle:          "#657E86",
		accent:          "#2EB2A8",
		brand:           "#49A1DE",
		good:            "#8EA400",
		warn:            "#C29300",
		bad:             "#E87876",
	},
	// solarized-light: Solarized README color table (MIT, altercation/solarized commit 62f656a02f93c5190a8753159e34b385588d5ff3).
	// Contrast-adjusted from official roles: surfaceSelected, muted, accent, brand, good, warn, bad.
	"solarized-light": {
		canvas:          "#fdf6e3",
		surface:         "#eee8d5",
		surfaceSelected: "#d3cbb8",
		rule:            "#93a1a1",
		ink:             "#073642",
		muted:           "#546A70",
		subtle:          "#657b83",
		accent:          "#1E726C",
		brand:           "#1E6CA4",
		good:            "#606E00",
		warn:            "#826300",
		bad:             "#C92522",
	},
	// dracula: Dracula README OSS palette (MIT, dracula/dracula-theme commit f7dd2bb6a8a35637a398e8a8a3a0bab5174aa18d).
	// Derived/contrast-adjusted from official roles: surface and surfaceSelected are derived from current-line/selection #44475a (upstream selection equals current-line); muted, subtle, and bad are contrast-adjusted; other tokens official.
	"dracula": {
		canvas:          "#282a36",
		surface:         "#343746",
		surfaceSelected: "#52566e",
		rule:            "#44475a",
		ink:             "#f8f8f2",
		muted:           "#bdc4e6",
		subtle:          "#7f87b2",
		accent:          "#8be9fd",
		brand:           "#bd93f9",
		good:            "#50fa7b",
		warn:            "#ffb86c",
		bad:             "#FF7575",
	},
}
