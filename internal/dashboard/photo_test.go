package dashboard

import (
	"context"
	"errors"
	"image"
	"image/color"
	"io"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"aerolatch/internal/flight"
	airportphoto "aerolatch/internal/photo"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type photoCall struct {
	registration string
	hex          string
}

type fakePhotoLoader struct {
	mu                sync.Mutex
	calls             []photoCall
	photo             airportphoto.Photo
	err               error
	loaded            func(registration, hex string) (airportphoto.Photo, error)
	loadedWithContext func(ctx context.Context, registration, hex string) (airportphoto.Photo, error)
}

func (f *fakePhotoLoader) Load(ctx context.Context, registration, hex string) (airportphoto.Photo, error) {
	f.mu.Lock()
	f.calls = append(f.calls, photoCall{registration: registration, hex: hex})
	loadedWithContext := f.loadedWithContext
	loaded := f.loaded
	f.mu.Unlock()
	if loadedWithContext != nil {
		return loadedWithContext(ctx, registration, hex)
	}
	if loaded != nil {
		return loaded(registration, hex)
	}
	if f.err != nil {
		return airportphoto.Photo{}, f.err
	}
	if f.photo.Image == nil {
		return syntheticPhoto("Jane Doe"), nil
	}
	return f.photo, nil
}

func (f *fakePhotoLoader) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.calls)
}

func (f *fakePhotoLoader) callList() []photoCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]photoCall(nil), f.calls...)
}

func syntheticPhoto(photographer string) airportphoto.Photo {
	img := image.NewRGBA(image.Rect(0, 0, 60, 40))
	img.Set(0, 0, color.RGBA{R: 200, G: 80, B: 40, A: 255})
	return airportphoto.Photo{
		Image:        img,
		ImageURL:     "https://airport-data.com/photos/synthetic.png",
		Link:         "https://airport-data.com/aircraft/photo/123.html",
		Photographer: photographer,
	}
}

func photoTestModel(at time.Time, theme Theme, catalog *ThemeCatalog) model {
	var m model
	if theme.Name() == "auto" {
		m = newModel(fixture(at), 30*time.Second)
	} else {
		m = newModelWithTheme(fixture(at), 30*time.Second, theme, catalog, nil)
	}
	return m
}

func applyPhotoMsg(t *testing.T, m model, msg tea.Msg) (model, tea.Cmd) {
	t.Helper()
	updated, cmd := m.Update(msg)
	return updated.(model), cmd
}

func executePhotoCommand(t *testing.T, m model, cmd tea.Cmd) (model, tea.Msg) {
	t.Helper()
	if cmd == nil {
		return m, nil
	}
	msg := cmd()
	updated, _ := m.Update(msg)
	return updated.(model), msg
}

func assertPhotoInitSupport(t *testing.T, cmd tea.Cmd, wantSupport bool) {
	t.Helper()
	if cmd == nil {
		t.Fatal("Init returned nil command")
	}
	msg := cmd()
	batch, isBatch := msg.(tea.BatchMsg)
	if !wantSupport {
		if isBatch {
			t.Fatalf("Init returned BatchMsg with %d commands, want tick only", len(batch))
		}
		if _, ok := msg.(tickMsg); !ok {
			t.Fatalf("Init returned %T, want tickMsg", msg)
		}
		return
	}
	if !isBatch || len(batch) != 2 {
		t.Fatalf("Init returned %T len=%d, want tea.BatchMsg of tick + image support", msg, len(batch))
	}
	results := make(chan tea.Msg, len(batch))
	for _, batchCmd := range batch {
		go func(c tea.Cmd) { results <- c() }(batchCmd)
	}
	var sawTick, sawSupport bool
	for range batch {
		switch result := (<-results).(type) {
		case tickMsg:
			sawTick = true
		default:
			_ = result
			sawSupport = true
		}
	}
	if !sawTick || !sawSupport {
		t.Fatalf("Init batch tick=%v image-support=%v, want both", sawTick, sawSupport)
	}
}

func assertNoUnsafeFormatControls(t *testing.T, label, value string, allowNewline bool) {
	t.Helper()
	for _, r := range value {
		if allowNewline && (r == '\n' || r == '\r') {
			continue
		}
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			t.Fatalf("%s contains unsafe control/format %U: %q", label, r, value)
		}
	}
}

func setupPhotoModel(t *testing.T, loader PhotoLoader, protocol tea.ImageProtocol, width, height int) (model, tea.Cmd) {
	t.Helper()
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	m := newModel(fixture(at), 30*time.Second)
	m.photoEnabled = true
	m.photoLoader = loader
	m.photoContext = context.Background()
	m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: width, Height: height})
	m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: protocol, CellWidth: 10, CellHeight: 20})
	m, cmd := applyPhotoMsg(t, m, snapshotMsg(fixture(at)))
	return m, cmd
}

func loadedPhotoModel(t *testing.T, loader PhotoLoader, protocol tea.ImageProtocol, width, height int) model {
	t.Helper()
	m, cmd := setupPhotoModel(t, loader, protocol, width, height)
	m, _ = executePhotoCommand(t, m, cmd)
	return m
}

func TestTrackPhotoSupportAndDisabledGating(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Run("photo disabled by default with loader assigned", func(t *testing.T) {
		loader := &fakePhotoLoader{}
		m := newModel(fixture(at), 30*time.Second)
		m.photoLoader = loader
		m.photoContext = context.Background()
		m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 32})
		m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		m, cmd := applyPhotoMsg(t, m, snapshotMsg(fixture(at)))
		if m.photoEnabled {
			t.Fatal("photo unexpectedly enabled")
		}
		if cmd != nil || loader.count() != 0 {
			t.Fatalf("disabled photo issued command=%v calls=%d", cmd != nil, loader.count())
		}
		if next := m.maybePhotoCommand(); next != nil {
			t.Fatal("disabled photo allowed manual lookup")
		}
		view := m.View()
		if len(view.Images) != 0 || strings.Contains(ansi.Strip(view.Content), "Photo:") {
			t.Fatalf("disabled photo rendered image or caption: %d %q", len(view.Images), ansi.Strip(view.Content))
		}
	})

	t.Run("enabled photo with nil loader does not request or render", func(t *testing.T) {
		m := newModel(fixture(at), 30*time.Second)
		m.photoEnabled = true
		m.photoLoader = nil
		m.photoContext = context.Background()
		m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 32})
		m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		m, cmd := applyPhotoMsg(t, m, snapshotMsg(fixture(at)))
		if cmd != nil {
			t.Fatal("enabled photo with nil loader issued command")
		}
		if view := m.View(); len(view.Images) != 0 || strings.Contains(ansi.Strip(view.Content), "Photo:") {
			t.Fatalf("enabled photo with nil loader rendered image or caption: %d %q", len(view.Images), ansi.Strip(view.Content))
		}
	})

	for _, tc := range []struct {
		name     string
		protocol tea.ImageProtocol
	}{
		{"half blocks", tea.ImageProtocolHalfBlocks},
		{"auto before support", tea.ImageProtocolAuto},
	} {
		t.Run(tc.name+" does not request", func(t *testing.T) {
			loader := &fakePhotoLoader{}
			m := newModel(fixture(at), 30*time.Second)
			m.photoEnabled = true
			m.photoLoader = loader
			m.photoContext = context.Background()
			m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 32})
			if tc.protocol != tea.ImageProtocolAuto {
				m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tc.protocol, CellWidth: 10, CellHeight: 20})
			}
			m, cmd := applyPhotoMsg(t, m, snapshotMsg(fixture(at)))
			if cmd != nil || loader.count() != 0 {
				t.Fatalf("unsupported protocol issued request cmd=%v calls=%d", cmd != nil, loader.count())
			}
			if view := m.View(); len(view.Images) != 0 {
				t.Fatalf("unsupported protocol rendered View.Images: %+v", view.Images)
			}
		})
	}

	t.Run("loading state hides image", func(t *testing.T) {
		loader := &fakePhotoLoader{}
		m, cmd := setupPhotoModel(t, loader, tea.ImageProtocolKitty, 120, 32)
		if cmd == nil || loader.count() != 0 {
			t.Fatalf("loading setup cmd=%v calls=%d", cmd != nil, loader.count())
		}
		if view := m.View(); len(view.Images) != 0 {
			t.Fatalf("loading state rendered View.Images: %+v", view.Images)
		}
	})

	for _, tc := range []struct {
		name     string
		protocol tea.ImageProtocol
	}{
		{"kitty", tea.ImageProtocolKitty},
		{"sixel", tea.ImageProtocolSixel},
		{"iterm2", tea.ImageProtocolITerm2},
	} {
		t.Run(tc.name+" supported requests and renders", func(t *testing.T) {
			loader := &fakePhotoLoader{}
			m := loadedPhotoModel(t, loader, tc.protocol, 120, 32)
			if loader.count() != 1 {
				t.Fatalf("loader calls = %d, want 1", loader.count())
			}
			calls := loader.callList()
			if calls[0].registration != "SE-RTG" || calls[0].hex != "4aca87" {
				t.Fatalf("loader identity = %+v", calls[0])
			}
			view := m.View()
			if len(view.Images) != 1 {
				t.Fatalf("View.Images = %d, want 1", len(view.Images))
			}
			if !strings.Contains(ansi.Strip(view.Content), "Photo: Jane Doe · airport-data.com") {
				t.Fatalf("credit missing from view:\n%s", ansi.Strip(view.Content))
			}
		})
	}
}

func TestTrackPhotoInitNonNilOnlyWhenPhotoStateConfigured(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	loader := &fakePhotoLoader{}
	for _, tc := range []struct {
		name        string
		enabled     bool
		replay      bool
		wantSupport bool
	}{
		{"default disabled", false, false, false},
		{"live enabled", true, false, true},
		{"replay", true, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := newModel(fixture(at), 30*time.Second)
			m.photoEnabled = tc.enabled
			m.photoLoader = loader
			m.replay = tc.replay
			assertPhotoInitSupport(t, m.Init(), tc.wantSupport)
		})
	}
}

func TestTrackPhotoLayoutGeometryAttributionAndHelp(t *testing.T) {
	loader := &fakePhotoLoader{}
	m := loadedPhotoModel(t, loader, tea.ImageProtocolKitty, 120, 32)
	layout := m.trackBodyLayout(trackContentWidth(120), m.viewAvailableBody())
	headerRows := len(m.headerLines(viewportWidth(120)))
	view := m.View()
	if len(view.Images) != 1 {
		t.Fatalf("View.Images = %d", len(view.Images))
	}
	img := view.Images[0]
	if img.X != 1+trackContentWidth(120)+photoGutter || img.Y != headerRows+layout.metricStart {
		t.Fatalf("image origin = (%d,%d), want (%d,%d)", img.X, img.Y, 1+trackContentWidth(120)+photoGutter, headerRows+layout.metricStart)
	}
	if img.Width != 38 || img.Height < minPhotoImageRows || img.Height != layout.metricRows-1 {
		t.Fatalf("image dimensions = %dx%d, want 38x%d", img.Width, img.Height, layout.metricRows-1)
	}
	if img.Image == nil || img.Width < minPhotoWidth || img.Width > maxPhotoWidth {
		t.Fatalf("image box invalid: %+v", img)
	}
	assertViewFits(t, ansi.Strip(view.Content), 120, 32)
	lines := strings.Split(ansi.Strip(view.Content), "\n")
	if !strings.Contains(lines[img.Y], strings.Repeat(" ", 1)) {
		t.Fatalf("image top row missing: %q", lines[img.Y])
	}
	credit := "Photo: Jane Doe · airport-data.com"
	if got := strings.TrimSpace(lines[img.Y+img.Height]); got != credit {
		t.Fatalf("caption row = %q, want %q", got, credit)
	}
	if !strings.Contains(ansi.Strip(view.Content), credit) {
		t.Fatalf("attribution missing:\n%s", ansi.Strip(view.Content))
	}
	panel, ok := m.photoPanel(layout.metricRows)
	if !ok || len(panel.lines) != layout.metricRows {
		t.Fatalf("photo panel = %d lines ok=%v, want %d", len(panel.lines), ok, layout.metricRows)
	}
	wantCaption := m.styles.defaultTone(toneSubtle, false).Render(credit)
	if !strings.Contains(panel.lines[len(panel.lines)-1], wantCaption) {
		t.Fatalf("caption did not use palette subtle tone: %q", panel.lines[len(panel.lines)-1])
	}

	help := ansi.Strip(m.help(110))
	for _, want := range []string{"AIRCRAFT PHOTO", credit, "Photo page: https://airport-data.com/aircraft/photo/123.html"} {
		if !strings.Contains(help, want) {
			t.Fatalf("help missing %q:\n%s", want, help)
		}
	}
	// Opening help removes the image while keeping photo details in Help.
	m = apply(m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if view := m.View(); len(view.Images) != 0 {
		t.Fatalf("help kept View.Images: %+v", view.Images)
	}
	if !strings.Contains(ansi.Strip(m.View().Content), "AIRCRAFT PHOTO") {
		t.Fatalf("help view lost photo details:\n%s", ansi.Strip(m.View().Content))
	}
}

func TestTrackPhotoMinimumWidthCaptionWrappingAndUnknownPhotographer(t *testing.T) {
	loader := &fakePhotoLoader{photo: syntheticPhoto("Jane Doe")}
	m := loadedPhotoModel(t, loader, tea.ImageProtocolKitty, 106, 32)
	view := m.View()
	if len(view.Images) != 1 {
		t.Fatalf("minimum width photo View.Images = %d", len(view.Images))
	}
	img := view.Images[0]
	layout := m.trackBodyLayout(trackContentWidth(106), m.viewAvailableBody())
	if img.Width != 24 || img.X != 1+trackContentWidth(106)+photoGutter {
		t.Fatalf("minimum width image box = %+v", img)
	}
	if img.Height != layout.metricRows-2 || img.Height < minPhotoImageRows {
		t.Fatalf("minimum width image height = %d, want %d", img.Height, layout.metricRows-2)
	}
	plain := ansi.Strip(view.Content)
	lines := strings.Split(plain, "\n")
	rightColumns := func(line string) string {
		runes := []rune(line)
		if img.X >= len(runes) {
			return ""
		}
		return strings.TrimSpace(string(runes[img.X:]))
	}
	captionTop := rightColumns(lines[img.Y+img.Height])
	captionBottom := rightColumns(lines[img.Y+img.Height+1])
	credit := strings.Join(strings.Fields(captionTop+" "+captionBottom), " ")
	if credit != "Photo: Jane Doe · airport-data.com" {
		t.Fatalf("wrapped caption = %q, top=%q bottom=%q", credit, captionTop, captionBottom)
	}
	if !strings.Contains(captionTop, "Photo: Jane Doe") || !strings.Contains(captionBottom, "airport-data.com") {
		t.Fatalf("wrapped credit lines = %q / %q", captionTop, captionBottom)
	}

	unknownLoader := &fakePhotoLoader{photo: syntheticPhoto("")}
	unknown := loadedPhotoModel(t, unknownLoader, tea.ImageProtocolKitty, 120, 32)
	flattened := strings.Join(strings.Fields(ansi.Strip(unknown.View().Content)), " ")
	if !strings.Contains(flattened, "Photo: Unknown photographer · airport-data.com") {
		t.Fatalf("unknown photographer fallback credit missing:\n%s", ansi.Strip(unknown.View().Content))
	}

	longLoader := &fakePhotoLoader{photo: syntheticPhoto("Alexandria Catherine Montgomery")}
	long := loadedPhotoModel(t, longLoader, tea.ImageProtocolKitty, 106, 32)
	longView := long.View()
	if len(longView.Images) != 1 || longView.Images[0].Height < minPhotoImageRows {
		t.Fatalf("long photographer image = %+v", longView.Images)
	}
	longLines := strings.Split(ansi.Strip(longView.Content), "\n")
	longCaptionStart := longView.Images[0].Y + longView.Images[0].Height
	var captionParts []string
	for _, line := range longLines[longCaptionStart:] {
		captionParts = append(captionParts, rightColumns(line))
	}
	longFlat := strings.Join(strings.Fields(strings.Join(captionParts, " ")), " ")
	if longFlat != "Photo: Alexandria Catherine Montgomery · airport-data.com" {
		t.Fatalf("long photographer credit = %q:\n%s", longFlat, ansi.Strip(longView.Content))
	}
}

func TestTrackPhotoSanitizesCreditAndHelpLink(t *testing.T) {
	multiline := airportphoto.Photo{
		Image:        syntheticPhoto("x").Image,
		Photographer: "\x1b[31mJane\x1b[0m\nDoe\t\u202e\u2066\u200b\u2069\u200e\ufeff",
		Link:         "https://airport-data.com/photo/\x1b[31m1\u202e\u2066\u200b\n",
	}
	loader := &fakePhotoLoader{photo: multiline}
	m := loadedPhotoModel(t, loader, tea.ImageProtocolKitty, 120, 32)
	raw := m.View().Content
	plainView := ansi.Strip(raw)
	if strings.Contains(raw, "\x1b[31m") || strings.Contains(plainView, "Jane\nDoe") {
		t.Fatalf("photographer control sequence leaked into view: %q", raw)
	}
	assertNoUnsafeFormatControls(t, "rendered view", plainView, true)
	if !strings.Contains(strings.Join(strings.Fields(plainView), " "), "Photo: Jane Doe · airport-data.com") {
		t.Fatalf("sanitized credit missing:\n%s", plainView)
	}
	helpRaw := m.help(110)
	helpPlain := ansi.Strip(helpRaw)
	if strings.Contains(helpRaw, "\x1b[31m") || strings.Contains(helpPlain, "photo/\n1") {
		t.Fatalf("link control sequence leaked into help: %q", helpRaw)
	}
	assertNoUnsafeFormatControls(t, "rendered help", helpPlain, true)
	for _, line := range m.photoHelpLines() {
		assertNoUnsafeFormatControls(t, "photo help line", line, false)
	}
	if !strings.Contains(helpPlain, "Photo page: https://airport-data.com/photo/1") {
		t.Fatalf("sanitized link missing from help:\n%s", helpPlain)
	}
	if got := photoCredit(multiline.Photographer); got != "Photo: Jane Doe · airport-data.com" {
		t.Fatalf("sanitized credit = %q", got)
	}
	assertNoUnsafeFormatControls(t, "photo credit", photoCredit(multiline.Photographer), false)
	if got := photoCredit("\u202e\u2066\u200b\t\n"); got != "Photo: Unknown photographer · airport-data.com" {
		t.Fatalf("format-only photographer credit = %q", got)
	}
	if cleaned := clean(multiline.Link); strings.ContainsAny(cleaned, "\u202e\u2066\u200b\n") {
		t.Fatalf("cleaned link retained unsafe runes: %q", cleaned)
	}
}

func TestTrackPhotoThemeCanvasAndTones(t *testing.T) {
	for _, tc := range []struct {
		name  string
		theme Theme
	}{
		{"auto", Theme{}},
		{"nord", Theme{id: "nord"}},
		{"gruvbox-light", Theme{id: "gruvbox-light"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
			loader := &fakePhotoLoader{}
			m := photoTestModel(at, tc.theme, BuiltInThemeCatalog())
			m.photoEnabled = true
			m.photoLoader = loader
			m.photoContext = context.Background()
			m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 32})
			m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
			m, cmd := applyPhotoMsg(t, m, snapshotMsg(fixture(at)))
			m, _ = executePhotoCommand(t, m, cmd)
			view := m.View()
			if len(view.Images) != 1 {
				t.Fatalf("View.Images = %d", len(view.Images))
			}
			plain := ansi.Strip(view.Content)
			if !strings.Contains(plain, "Photo: Jane Doe · airport-data.com") {
				t.Fatalf("theme %s missing credit:\n%s", tc.name, plain)
			}
			panel, ok := m.photoPanel(len(m.metricSection(trackContentWidth(120))))
			if !ok {
				t.Fatal("photo panel missing")
			}
			wantCaption := m.styles.defaultTone(toneSubtle, false).Render("Photo: Jane Doe · airport-data.com")
			if !strings.Contains(panel.lines[len(panel.lines)-1], wantCaption) {
				t.Fatalf("theme %s caption tone missing: %q", tc.name, panel.lines[len(panel.lines)-1])
			}
			rawRows := strings.Split(view.Content, "\n")
			row := rawRows[view.Images[0].Y]
			_, backgrounds := lineBackgrounds(t, row)
			for col := view.Images[0].X; col < view.Images[0].X+view.Images[0].Width; col++ {
				if col >= len(backgrounds) {
					t.Fatalf("image box cell %d missing from row backgrounds (len=%d)", col, len(backgrounds))
				}
				if !m.styles.hasCanvas() {
					if backgrounds[col] != "" {
						t.Fatalf("auto image box cell %d background = %q, want default", col, backgrounds[col])
					}
					continue
				}
				_, expected := lineBackgrounds(t, m.styles.paintCanvasLine(" ", 1, sgrColor("48", m.styles.tokens.canvas), sgrColor("38", m.styles.tokens.ink)))
				if len(expected) != 1 || expected[0] == "" || backgrounds[col] != expected[0] {
					t.Fatalf("theme %s image box cell %d background = %q, want canvas %q", tc.name, col, backgrounds[col], expected)
				}
			}
			if m.styles.hasCanvas() {
				return
			}
		})
	}
}

func TestTrackPhotoTransitionsRemoveImagesWithoutDuplicateRequests(t *testing.T) {
	loader := &fakePhotoLoader{}
	m := loadedPhotoModel(t, loader, tea.ImageProtocolKitty, 120, 32)
	if len(m.View().Images) != 1 {
		t.Fatal("initial photo image missing")
	}
	// Help/picker/scrolled transitions remove View.Images while preserving cache.
	m, _ = applyPhotoMsg(t, m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if len(m.View().Images) != 0 {
		t.Fatal("help kept image")
	}
	m, _ = applyPhotoMsg(t, m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if len(m.View().Images) != 1 {
		t.Fatal("closing help did not restore cached image")
	}
	m, _ = applyPhotoMsg(t, m, tea.KeyPressMsg{Code: 'T', Text: "T"})
	if len(m.View().Images) != 0 {
		t.Fatal("picker kept image")
	}
	m, _ = applyPhotoMsg(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if len(m.View().Images) != 1 {
		t.Fatal("closing picker did not restore cached image")
	}
	m, _ = applyPhotoMsg(t, m, tea.KeyPressMsg{Code: tea.KeyPgDown})
	if len(m.View().Images) != 1 {
		t.Fatal("PgDown on non-overflowing 120x32 body hid cached image")
	}
	m, _ = applyPhotoMsg(t, m, tea.KeyPressMsg{Code: tea.KeyHome, Text: "g"})
	if len(m.View().Images) != 1 {
		t.Fatal("Home changed cached image on non-overflowing body")
	}
	m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 80, Height: 24})
	if len(m.View().Images) != 0 {
		t.Fatal("narrow resize kept image")
	}
	m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 24})
	if len(m.View().Images) != 0 {
		t.Fatal("short resize kept image")
	}
	m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 32})
	if len(m.View().Images) != 1 {
		t.Fatal("restored size did not restore cached image")
	}
	m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolHalfBlocks, CellWidth: 10, CellHeight: 20})
	if len(m.View().Images) != 0 {
		t.Fatal("HalfBlocks support kept image")
	}
	m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolSixel, CellWidth: 12, CellHeight: 24})
	if len(m.View().Images) != 1 {
		t.Fatal("Sixel support update did not restore cached image")
	}
	if m.photoCellWidth != 12 || m.photoCellHeight != 24 {
		t.Fatalf("cell dimensions not stored: %dx%d", m.photoCellWidth, m.photoCellHeight)
	}
	errorSnapshot := fixture(time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC))
	errorSnapshot.Status, errorSnapshot.Error = "retrying", "rate limit"
	m, _ = applyPhotoMsg(t, m, snapshotMsg(errorSnapshot))
	if len(m.View().Images) != 0 {
		t.Fatal("feed error state kept image")
	}
	m, _ = applyPhotoMsg(t, m, snapshotMsg(fixture(time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC))))
	if len(m.View().Images) != 1 {
		t.Fatal("recovered snapshot did not restore cached image")
	}
	m, _ = applyPhotoMsg(t, m, doneMsg{})
	if len(m.View().Images) != 0 {
		t.Fatal("finished view kept image")
	}
	if loader.count() != 1 {
		t.Fatalf("transitions caused duplicate loader calls: %d", loader.count())
	}
}

func photoOverflowSnapshot(at time.Time) flight.Snapshot {
	s := matchedSwedaviaFixture(at)
	s.Aircraft[0].Navigation = &flight.NavigationIntegrity{NIC: ptr(8), RadiusM: ptr(186), NACp: ptr(10)}
	return s
}

func TestTrackPhotoUsesEffectiveScrollOffset(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Run("tall non-overflowing body keeps photo and lookup after PgDown", func(t *testing.T) {
		loader := &fakePhotoLoader{}
		m := newModel(fixture(at), 30*time.Second)
		m.photoEnabled = true
		m.photoLoader = loader
		m.photoContext = context.Background()
		m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 60})
		m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		m, _ = applyPhotoMsg(t, m, tea.KeyPressMsg{Code: tea.KeyPgDown})
		if m.bodyOffset == 0 {
			t.Fatal("PgDown did not change raw bodyOffset")
		}
		m, cmd := applyPhotoMsg(t, m, snapshotMsg(fixture(at)))
		available := m.viewAvailableBody()
		layout := m.trackBodyLayout(trackContentWidth(120), available)
		if len(layout.lines) > available {
			t.Fatalf("tall test fixture overflows: body=%d available=%d", len(layout.lines), available)
		}
		if effective := m.effectiveBodyOffset(len(layout.lines), available); effective != 0 {
			t.Fatalf("tall body effective offset = %d, want 0", effective)
		}
		if cmd == nil {
			t.Fatal("tall non-overflowing PgDown blocked photo lookup")
		}
		m, _ = executePhotoCommand(t, m, cmd)
		if len(m.View().Images) != 1 {
			t.Fatalf("tall non-overflowing PgDown hid photo: images=%d", len(m.View().Images))
		}
		if loader.count() != 1 {
			t.Fatalf("tall lookup loader calls = %d, want 1", loader.count())
		}
	})
	t.Run("overflowing body hides photo and Home restores it", func(t *testing.T) {
		loader := &fakePhotoLoader{}
		snapshot := photoOverflowSnapshot(at)
		m := newModel(snapshot, 30*time.Second)
		m.photoEnabled = true
		m.photoLoader = loader
		m.photoContext = context.Background()
		m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 28})
		m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		m, cmd := applyPhotoMsg(t, m, snapshotMsg(snapshot))
		if cmd == nil {
			t.Fatal("overflow fixture did not issue photo lookup")
		}
		m, _ = executePhotoCommand(t, m, cmd)
		available := m.viewAvailableBody()
		layout := m.trackBodyLayout(trackContentWidth(120), available)
		if len(layout.lines) <= available {
			t.Fatalf("overflow test fixture does not overflow: body=%d available=%d", len(layout.lines), available)
		}
		if len(m.View().Images) != 1 {
			t.Fatal("initial photo image missing")
		}
		m, _ = applyPhotoMsg(t, m, tea.KeyPressMsg{Code: tea.KeyPgDown})
		if effective := m.effectiveBodyOffset(len(layout.lines), available); effective == 0 {
			t.Fatal("PgDown did not produce effective scroll offset")
		}
		if len(m.View().Images) != 0 {
			t.Fatal("scrolled overflowing body kept image")
		}
		m, _ = applyPhotoMsg(t, m, tea.KeyPressMsg{Code: tea.KeyHome, Text: "g"})
		if len(m.View().Images) != 1 {
			t.Fatal("Home did not restore photo image")
		}
	})
	t.Run("overflowing scrolled body blocks lookup until Home", func(t *testing.T) {
		loader := &fakePhotoLoader{}
		snapshot := photoOverflowSnapshot(at)
		m := newModel(snapshot, 30*time.Second)
		m.photoLoader = loader
		m.photoContext = context.Background()
		m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 28})
		m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		m, _ = applyPhotoMsg(t, m, snapshotMsg(snapshot))
		m.photoEnabled = true
		available := m.viewAvailableBody()
		layout := m.trackBodyLayout(trackContentWidth(120), available)
		if len(layout.lines) <= available {
			t.Fatalf("overflow gating fixture does not overflow: body=%d available=%d", len(layout.lines), available)
		}
		m, pagedCmd := applyPhotoMsg(t, m, tea.KeyPressMsg{Code: tea.KeyPgDown})
		if effective := m.effectiveBodyOffset(len(layout.lines), available); effective == 0 {
			t.Fatal("PgDown did not produce effective scroll offset")
		}
		if pagedCmd != nil || m.photoLoadingKey != "" {
			t.Fatalf("overflowing scrolled body allowed photo lookup: cmd=%v loading=%q", pagedCmd != nil, m.photoLoadingKey)
		}
		m, homeCmd := applyPhotoMsg(t, m, tea.KeyPressMsg{Code: tea.KeyHome, Text: "g"})
		if homeCmd == nil {
			t.Fatal("Home did not restore photo lookup eligibility")
		}
		if loader.count() != 0 {
			t.Fatalf("scrolled gating test executed loader: calls=%d", loader.count())
		}
	})
}

func TestTrackPhotoIdentityChangeFailureCacheAndStaleResponse(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	t.Run("identity change and stale response", func(t *testing.T) {
		loader := &fakePhotoLoader{}
		base := newModel(fixture(at), 30*time.Second)
		base.photoEnabled = true
		base.photoLoader = loader
		base.photoContext = context.Background()
		base, _ = applyPhotoMsg(t, base, tea.WindowSizeMsg{Width: 120, Height: 32})
		base, _ = applyPhotoMsg(t, base, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		first := fixture(at)
		base, pendingA := applyPhotoMsg(t, base, snapshotMsg(first))
		if pendingA == nil {
			t.Fatal("first identity did not issue lookup")
		}
		_, _, keyA, ok := base.photoIdentity()
		if !ok {
			t.Fatal("missing first identity key")
		}

		second := fixture(at)
		second.Aircraft[0].Hex = "def456"
		second.Aircraft[0].Registration = "SE-NEW"
		base, pendingB := applyPhotoMsg(t, base, snapshotMsg(second))
		if pendingB == nil {
			t.Fatal("second identity did not issue lookup")
		}
		if len(base.View().Images) != 0 {
			t.Fatal("new identity showed old cached image")
		}
		stale := photoResultMsg{key: keyA, result: syntheticPhoto("Old Identity")}
		base, _ = applyPhotoMsg(t, base, stale)
		if _, exists := base.photoCache[keyA]; exists {
			t.Fatal("stale response cached for old identity")
		}
		if len(base.View().Images) != 0 {
			t.Fatal("stale response rendered image")
		}
		base, resultB := executePhotoCommand(t, base, pendingB)
		if _, ok := resultB.(photoResultMsg); !ok {
			t.Fatalf("second command result = %T", resultB)
		}
		if len(base.View().Images) != 1 {
			t.Fatal("new identity image missing after lookup")
		}
		if !strings.Contains(ansi.Strip(base.View().Content), "Photo: Jane Doe · airport-data.com") {
			t.Fatal("new identity credit missing")
		}
		if loader.count() != 1 {
			t.Fatalf("pending command executions = %d, want 1", loader.count())
		}
	})

	t.Run("failure cached no retry on ticks or snapshots", func(t *testing.T) {
		loader := &fakePhotoLoader{err: errors.New("not found")}
		m, cmd := setupPhotoModel(t, loader, tea.ImageProtocolKitty, 120, 32)
		m, msg := executePhotoCommand(t, m, cmd)
		if _, ok := msg.(photoResultMsg); !ok {
			t.Fatalf("failure command result = %T", msg)
		}
		if len(m.View().Images) != 0 {
			t.Fatal("failed photo rendered image")
		}
		_, nextCmd := applyPhotoMsg(t, m, snapshotMsg(fixture(time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC))))
		if nextCmd != nil {
			t.Fatal("cached failure triggered retry on snapshot")
		}
		m, _ = applyPhotoMsg(t, m, tickMsg(time.Date(2026, 12, 29, 12, 0, 1, 0, time.UTC)))
		if cmd := m.maybePhotoCommand(); cmd != nil {
			t.Fatal("cached failure triggered retry on tick")
		}
		if loader.count() != 1 {
			t.Fatalf("loader calls after cached failure = %d, want 1", loader.count())
		}
	})

	t.Run("stale and ambiguous states never fetch", func(t *testing.T) {
		loader := &fakePhotoLoader{}
		m := newModel(fixture(at), 30*time.Second)
		m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: 120, Height: 32})
		// Accept the snapshot before enabling photo support/state so no lookup starts yet.
		m, _ = applyPhotoMsg(t, m, snapshotMsg(fixture(at)))
		m.photoEnabled = true
		m.photoLoader = loader
		m.photoContext = context.Background()
		m, _ = applyPhotoMsg(t, m, tickMsg(at.Add(100*time.Second)))
		m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		if cmd := m.maybePhotoCommand(); cmd != nil {
			t.Fatal("stale state issued photo lookup")
		}
		if loader.count() != 0 {
			t.Fatalf("stale state loader calls = %d", loader.count())
		}

		ambiguous := fixture(at)
		ambiguous.Status = "multiple_matches"
		ambiguous.Aircraft = append(ambiguous.Aircraft, ambiguous.Aircraft[0])
		ambiguous.Aircraft[1].Hex = "other1"
		m2 := newModel(ambiguous, 30*time.Second)
		m2.photoEnabled = true
		m2.photoLoader = loader
		m2.photoContext = context.Background()
		m2, _ = applyPhotoMsg(t, m2, tea.WindowSizeMsg{Width: 120, Height: 32})
		m2, _ = applyPhotoMsg(t, m2, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		m2, cmd := applyPhotoMsg(t, m2, snapshotMsg(ambiguous))
		if cmd != nil || loader.count() != 0 {
			t.Fatalf("ambiguous state issued lookup cmd=%v calls=%d", cmd != nil, loader.count())
		}
	})
}

func TestTrackPhotoDoesNotStartLookupWhenHiddenOrNarrow(t *testing.T) {
	at := time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name   string
		width  int
		height int
		setup  func(*model)
	}{
		{name: "help open", width: 120, height: 32, setup: func(m *model) { m.showHelp = true }},
		{name: "picker open", width: 120, height: 32, setup: func(m *model) { m.themeState.openPicker() }},
		{name: "narrow", width: 80, height: 24},
		{name: "too short", width: 120, height: 24},
		{name: "replay", width: 120, height: 32, setup: func(m *model) { m.replay = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loader := &fakePhotoLoader{}
			m := newModel(fixture(at), 30*time.Second)
			m.photoEnabled = true
			m.photoLoader = loader
			m.photoContext = context.Background()
			m, _ = applyPhotoMsg(t, m, tea.WindowSizeMsg{Width: tc.width, Height: tc.height})
			m, _ = applyPhotoMsg(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
			if tc.setup != nil {
				tc.setup(&m)
			}
			m, cmd := applyPhotoMsg(t, m, snapshotMsg(fixture(at)))
			if cmd != nil || loader.count() != 0 {
				t.Fatalf("hidden/narrow state issued photo lookup cmd=%v calls=%d", cmd != nil, loader.count())
			}
			if view := m.View(); len(view.Images) != 0 {
				t.Fatalf("hidden/narrow state rendered View.Images: %+v", view.Images)
			}
			if tc.name == "help open" {
				m.showHelp = false
				if cmd := m.maybePhotoCommand(); cmd == nil {
					t.Fatal("closing help did not allow eligible photo lookup")
				}
			}
		})
	}
}

func TestTrackPhotoCacheBoundAndCreditWrapping(t *testing.T) {
	m := newModel(flight.Snapshot{}, 30*time.Second)
	for i := 0; i < photoCacheLimit+3; i++ {
		key := "identity-" + string(rune('a'+i))
		m.cachePhotoResult(key, syntheticPhoto("P"), nil)
	}
	if len(m.photoCache) != photoCacheLimit || len(m.photoCacheOrder) != photoCacheLimit {
		t.Fatalf("cache size = %d order=%d, want %d", len(m.photoCache), len(m.photoCacheOrder), photoCacheLimit)
	}
	if _, ok := m.photoCache["identity-a"]; ok {
		t.Fatal("oldest cache entry was not evicted")
	}
	if got := photoCreditLines("Jane Doe", 24); len(got) != 2 || got[0] != "Photo: Jane Doe ·" || got[1] != "airport-data.com" {
		t.Fatalf("wrapped credit = %q", got)
	}
	if got := photoCreditLines("", 38); len(got) < 1 || !strings.Contains(strings.Join(got, " "), "Photo: Unknown photographer · airport-data.com") {
		t.Fatalf("unknown credit = %q", got)
	}
	longWord := strings.Repeat("X", 30)
	if got := photoCreditLines(longWord, 38); len(got) != 2 || ansiWidth(got[0]) > 38 || !strings.Contains(got[1], "airport-data.com") {
		t.Fatalf("single long photographer wrapping = %q", got)
	}
	parts := splitPhotoWord(strings.Repeat("X", 25), 10)
	if len(parts) != 3 || parts[0] != strings.Repeat("X", 10) || parts[2] != strings.Repeat("X", 5) {
		t.Fatalf("split long word = %q", parts)
	}
	if got := splitPhotoWord("word", 0); got != nil {
		t.Fatalf("zero-width split = %q", got)
	}
}

func nearbyPhotoBrowserTime() time.Time {
	return time.Date(2026, 12, 29, 12, 0, 0, 0, time.UTC)
}

func updatePhotoBrowser(t *testing.T, m browserModel, msg tea.Msg) (browserModel, tea.Cmd) {
	t.Helper()
	next, cmd := m.Update(msg)
	updated, ok := next.(browserModel)
	if !ok {
		t.Fatalf("browser update returned %T", next)
	}
	return updated, cmd
}

func newNearbyPhotoBrowser(t *testing.T, loader PhotoLoader, width, height int) browserModel {
	t.Helper()
	at := nearbyPhotoBrowserTime()
	s := richNearbySnapshot(at)
	m := browserModel{
		nearby:       newNearbyModel(s, 10*time.Second),
		initial:      s,
		interval:     10 * time.Second,
		generation:   1,
		transition:   func(browserRequest) tea.Cmd { return nil },
		photoContext: context.Background(),
	}
	if loader != nil {
		m.photoLoader = loader
		m.photoStore = newPhotoCacheStore()
	}
	m, _ = updatePhotoBrowser(t, m, tea.WindowSizeMsg{Width: width, Height: height})
	m, _ = updatePhotoBrowser(t, m, browserData{generation: m.generation, snapshot: s})
	return m
}

func photoDetailSnapshot(hex string) flight.Snapshot {
	at := nearbyPhotoBrowserTime()
	s := fixture(at)
	for _, row := range richNearbySnapshot(at).Aircraft {
		if row.Hex != hex {
			continue
		}
		s.Query = row.Hex
		s.Callsign = row.Callsign
		s.Aircraft[0].Hex = row.Hex
		s.Aircraft[0].Registration = row.Registration
		s.Aircraft[0].Callsign = row.Callsign
		s.Aircraft[0].Type = row.Type
		return s
	}
	return s
}

func selectNearbyPhotoRow(t *testing.T, m browserModel, hex string) browserModel {
	t.Helper()
	rows := m.nearby.rows()
	target := -1
	for i, row := range rows {
		if row.Hex == hex {
			target = i
		}
	}
	if target < 0 {
		t.Fatalf("nearby selection %q not available in rows %+v", hex, rows)
	}
	current := m.nearby.index(rows)
	for current < target {
		m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: tea.KeyDown})
		current++
	}
	for current > target {
		m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: tea.KeyUp})
		current--
	}
	if m.nearby.selected != hex {
		t.Fatalf("nearby selection = %q, want %q", m.nearby.selected, hex)
	}
	return m
}

func enterNearbyPhotoDetail(t *testing.T, m browserModel, hex string) (browserModel, tea.Cmd) {
	t.Helper()
	m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: tea.KeyEnter})
	if !m.detailMode {
		t.Fatal("Enter did not open nearby detail")
	}
	return updatePhotoBrowser(t, m, browserData{generation: m.generation, snapshot: photoDetailSnapshot(hex)})
}

func reloadNearbyPhotoList(t *testing.T, m browserModel) browserModel {
	t.Helper()
	at := nearbyPhotoBrowserTime()
	m, _ = updatePhotoBrowser(t, m, browserData{generation: m.generation, snapshot: richNearbySnapshot(at)})
	return m
}

func TestNearbyPhotoListNeverRequestsOrDisplaysPhotos(t *testing.T) {
	loader := &fakePhotoLoader{}
	m := newNearbyPhotoBrowser(t, loader, 120, 32)
	m, cmd := updatePhotoBrowser(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	if cmd != nil {
		t.Fatal("nearby list support update issued a command")
	}
	if m.detailMode {
		t.Fatal("nearby list unexpectedly entered detail")
	}
	if loader.count() != 0 {
		t.Fatalf("nearby list photo requests = %d, want 0", loader.count())
	}
	view := m.View()
	if len(view.Images) != 0 {
		t.Fatalf("nearby list rendered View.Images: %+v", view.Images)
	}
	plain := ansi.Strip(view.Content)
	if strings.Contains(plain, "Photo:") || strings.Contains(plain, "Photo page:") {
		t.Fatalf("nearby list rendered photo text:\n%s", plain)
	}
	if !strings.Contains(plain, "AEROLATCH / NEARBY") || !strings.Contains(plain, "SAS123") {
		t.Fatalf("nearby list layout missing:\n%s", plain)
	}
	// Further list updates and a second snapshot still never fetch or render.
	m, cmd = updatePhotoBrowser(t, m, nearbyMsg(richNearbySnapshot(nearbyPhotoBrowserTime())))
	if cmd != nil || loader.count() != 0 {
		t.Fatalf("nearby list update issued photo lookup: cmd=%v calls=%d", cmd != nil, loader.count())
	}
	if len(m.View().Images) != 0 {
		t.Fatal("nearby list update rendered an image")
	}
}

func TestNearbyPhotoDetailTransitionAttributionHelpAndReturn(t *testing.T) {
	loader := &fakePhotoLoader{}
	m := newNearbyPhotoBrowser(t, loader, 120, 32)
	m, _ = updatePhotoBrowser(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	m, cmd := enterNearbyPhotoDetail(t, m, "abc001")
	if !m.detailMode || !m.detail.photoEnabled || m.detail.photoLoader != loader || m.detail.photoStore != m.photoStore {
		t.Fatalf("detail photo wiring = mode:%v enabled:%v loader:%v store:%v", m.detailMode, m.detail.photoEnabled, m.detail.photoLoader, m.detail.photoStore)
	}
	if m.detail.photoSession == 0 || m.detail.photoContext == nil {
		t.Fatalf("detail photo session/context not initialized")
	}
	if loader.count() != 0 {
		t.Fatalf("initial detail placeholder fetched photo: calls=%d", loader.count())
	}
	if len(m.View().Images) != 0 || strings.Contains(ansi.Strip(m.View().Content), "Photo:") {
		t.Fatal("initial detail placeholder displayed photo")
	}
	if cmd == nil {
		t.Fatal("live detail snapshot did not issue photo lookup")
	}
	if loader.count() != 0 {
		t.Fatalf("photo lookup executed before command ran: calls=%d", loader.count())
	}
	photoMsg := cmd()
	m, nextCmd := updatePhotoBrowser(t, m, photoMsg)
	if nextCmd != nil {
		t.Fatalf("accepted photo result issued another command: %v", nextCmd != nil)
	}
	if loader.count() != 1 {
		t.Fatalf("loader calls = %d, want 1", loader.count())
	}
	calls := loader.callList()
	if calls[0].registration != "SE-ABC" || calls[0].hex != "abc001" {
		t.Fatalf("lookup identity = %+v, want SE-ABC/abc001", calls[0])
	}
	view := m.View()
	if len(view.Images) != 1 {
		t.Fatalf("detail View.Images = %d, want 1", len(view.Images))
	}
	if view.Images[0].Image == nil || view.Images[0].Width < minPhotoWidth || view.Images[0].Width > maxPhotoWidth {
		t.Fatalf("detail image box = %+v", view.Images[0])
	}
	credit := "Photo: Jane Doe · airport-data.com"
	if !strings.Contains(ansi.Strip(view.Content), credit) {
		t.Fatalf("detail credit missing:\n%s", ansi.Strip(view.Content))
	}
	help := ansi.Strip(m.detail.help(110))
	for _, want := range []string{"AIRCRAFT PHOTO", credit, "Photo page: https://airport-data.com/aircraft/photo/123.html"} {
		if !strings.Contains(help, want) {
			t.Fatalf("detail help missing %q:\n%s", want, help)
		}
	}
	m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if len(m.View().Images) != 0 {
		t.Fatal("detail help kept View.Images")
	}
	m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: '?', Text: "?"})
	if len(m.View().Images) != 1 {
		t.Fatal("closing detail help did not restore cached image")
	}
	detailCtx := m.detail.photoContext
	m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.detailMode {
		t.Fatal("Esc did not return to nearby list")
	}
	if detailCtx == nil || detailCtx.Err() != context.Canceled {
		t.Fatalf("detail photo context not canceled: %v", detailCtx)
	}
	if m.detail.photoEnabled || m.detail.photoContext != nil || m.detail.photoLoadingKey != "" || m.detail.photoSession != 0 {
		t.Fatalf("detail photo state not cleared: %+v", m.detail)
	}
	returned := m.View()
	if len(returned.Images) != 0 {
		t.Fatalf("returning to nearby kept View.Images: %+v", returned.Images)
	}
	plain := ansi.Strip(returned.Content)
	if strings.Contains(plain, "Photo:") || strings.Contains(plain, "Photo page:") || !strings.Contains(plain, "AEROLATCH / NEARBY") {
		t.Fatalf("returned nearby view incorrect:\n%s", plain)
	}
	if loader.count() != 1 {
		t.Fatalf("return to nearby caused photo request: calls=%d", loader.count())
	}
}

func TestNearbyPhotoMapReturnDetachesPhotoAndPreservesMapState(t *testing.T) {
	loader := &fakePhotoLoader{}
	m := newNearbyPhotoBrowser(t, loader, 120, 32)
	m, _ = updatePhotoBrowser(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: 'm', Text: "m"})
	if !m.nearby.mapMode {
		t.Fatal("m did not enter Map mode")
	}
	m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: 'l', Text: "l"})
	if !m.nearby.mapCameraUser {
		t.Fatal("map pan did not mark user camera")
	}
	previousCamera := m.nearby.mapCamera
	previousWidth, previousHeight := m.nearby.width, m.nearby.height
	previousSelected := m.nearby.selected
	m, cmd := enterNearbyPhotoDetail(t, m, previousSelected)
	if !m.detailMode || !m.detail.photoEnabled || cmd == nil {
		t.Fatalf("Map detail/photo setup = mode:%v enabled:%v cmd:%v", m.detailMode, m.detail.photoEnabled, cmd != nil)
	}
	detailCtx := m.detail.photoContext
	if detailCtx == nil {
		t.Fatal("detail photo context missing")
	}
	m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.detailMode {
		t.Fatal("Esc did not return to Map")
	}
	if detailCtx.Err() != context.Canceled || m.detail.photoEnabled || m.detail.photoContext != nil ||
		m.detail.photoLoader != nil || m.detail.photoStore != nil || m.detail.photoSession != 0 {
		t.Fatalf("return did not detach photo state: ctx=%v enabled=%v loader=%v store=%v session=%d",
			detailCtx.Err(), m.detail.photoEnabled, m.detail.photoLoader, m.detail.photoStore, m.detail.photoSession)
	}
	if !m.nearby.mapMode || m.nearby.mapCamera != previousCamera || !m.nearby.mapCameraUser {
		t.Fatalf("return lost map state: mode=%v camera=%+v user=%v want=%+v",
			m.nearby.mapMode, m.nearby.mapCamera, m.nearby.mapCameraUser, previousCamera)
	}
	if m.nearby.selected != previousSelected || m.nearby.width != previousWidth || m.nearby.height != previousHeight {
		t.Fatalf("return lost nearby selection/size: selected=%q size=%dx%d", m.nearby.selected, m.nearby.width, m.nearby.height)
	}
	if view := m.View(); len(view.Images) != 0 || strings.Contains(ansi.Strip(view.Content), "Photo:") {
		t.Fatal("returned Map rendered detail photo state")
	}
}

func TestNearbyPhotoSupportLearnedDuringDetail(t *testing.T) {
	loader := &fakePhotoLoader{}
	m := newNearbyPhotoBrowser(t, loader, 120, 32)
	m, cmd := enterNearbyPhotoDetail(t, m, "abc001")
	if cmd != nil || loader.count() != 0 {
		t.Fatalf("detail without support fetched photo: cmd=%v calls=%d", cmd != nil, loader.count())
	}
	if len(m.View().Images) != 0 {
		t.Fatal("detail without support rendered an image")
	}
	m, cmd = updatePhotoBrowser(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	if cmd == nil {
		t.Fatal("Kitty support learned in detail did not trigger photo lookup")
	}
	m, _ = updatePhotoBrowser(t, m, cmd())
	if loader.count() != 1 || len(m.View().Images) != 1 {
		t.Fatalf("detail support result calls=%d images=%d", loader.count(), len(m.View().Images))
	}
}

func TestNearbyPhotoReturnCancelsPendingAndIgnoresLateResult(t *testing.T) {
	loader := &fakePhotoLoader{}
	started := make(chan context.Context, 1)
	loader.loadedWithContext = func(ctx context.Context, _, _ string) (airportphoto.Photo, error) {
		started <- ctx
		<-ctx.Done()
		return syntheticPhoto("Late Alice"), nil
	}
	m := newNearbyPhotoBrowser(t, loader, 120, 32)
	m, _ = updatePhotoBrowser(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	m, cmd := enterNearbyPhotoDetail(t, m, "abc001")
	if cmd == nil {
		t.Fatal("detail snapshot did not issue pending photo lookup")
	}
	result := make(chan tea.Msg, 1)
	go func() { result <- cmd() }()
	var lookupCtx context.Context
	select {
	case lookupCtx = <-started:
	case <-time.After(2 * time.Second):
		t.Fatal("photo lookup did not start")
	}
	m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if m.detailMode {
		t.Fatal("Esc did not leave detail")
	}
	if lookupCtx.Err() != context.Canceled {
		t.Fatalf("pending lookup context = %v, want canceled", lookupCtx.Err())
	}
	var stale tea.Msg
	select {
	case stale = <-result:
	case <-time.After(2 * time.Second):
		t.Fatal("pending lookup did not finish after cancellation")
	}
	if _, ok := stale.(photoResultMsg); !ok {
		t.Fatalf("pending lookup result = %T", stale)
	}
	m, _ = updatePhotoBrowser(t, m, stale)
	if m.photoStore.size() != 0 {
		t.Fatalf("late detail result cached after returning: size=%d", m.photoStore.size())
	}
	if view := m.View(); len(view.Images) != 0 || strings.Contains(ansi.Strip(view.Content), "Photo:") {
		t.Fatalf("late result appeared on nearby list: images=%d\n%s", len(view.Images), ansi.Strip(view.Content))
	}
}

func TestNearbyPhotoDifferentAircraftIsolationAndSessionCache(t *testing.T) {
	loader := &fakePhotoLoader{}
	loader.loaded = func(_, hex string) (airportphoto.Photo, error) {
		switch hex {
		case "abc001":
			return syntheticPhoto("Alice A"), nil
		case "abc002":
			return syntheticPhoto("Bob B"), nil
		default:
			return syntheticPhoto("Other"), nil
		}
	}
	m := newNearbyPhotoBrowser(t, loader, 120, 32)
	m, _ = updatePhotoBrowser(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
	m, cmdA := enterNearbyPhotoDetail(t, m, "abc001")
	if cmdA == nil {
		t.Fatal("aircraft A did not issue photo lookup")
	}
	_, _, keyA, ok := m.detail.photoIdentity()
	if !ok {
		t.Fatal("aircraft A identity missing")
	}
	sessionA := m.detail.photoSession
	m, _ = updatePhotoBrowser(t, m, cmdA())
	if view := m.View(); len(view.Images) != 1 || !strings.Contains(ansi.Strip(view.Content), "Photo: Alice A · airport-data.com") {
		t.Fatalf("aircraft A photo missing: images=%d\n%s", len(view.Images), ansi.Strip(view.Content))
	}
	m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	if len(m.View().Images) != 0 {
		t.Fatal("returning from A kept image")
	}
	m = reloadNearbyPhotoList(t, m)
	m = selectNearbyPhotoRow(t, m, "abc002")
	m, cmdB := enterNearbyPhotoDetail(t, m, "abc002")
	if cmdB == nil {
		t.Fatal("aircraft B did not issue independent photo lookup")
	}
	initialB := m.View()
	if len(initialB.Images) != 0 || strings.Contains(ansi.Strip(initialB.Content), "Photo:") || strings.Contains(ansi.Strip(initialB.Content), "Alice") {
		t.Fatalf("aircraft B showed stale A photo/caption before loading:\n%s", ansi.Strip(initialB.Content))
	}
	if strings.Contains(ansi.Strip(m.detail.help(110)), "Alice") || strings.Contains(ansi.Strip(m.detail.help(110)), "AIRCRAFT PHOTO") {
		t.Fatalf("aircraft B help showed stale A photo data:\n%s", ansi.Strip(m.detail.help(110)))
	}
	// A late result from A's retired detail session is ignored on B.
	m, _ = updatePhotoBrowser(t, m, photoResultMsg{key: keyA, session: sessionA, result: syntheticPhoto("Alice Late")})
	if view := m.View(); len(view.Images) != 0 || strings.Contains(ansi.Strip(view.Content), "Photo:") || strings.Contains(ansi.Strip(view.Content), "Alice") {
		t.Fatalf("late A result appeared on B:\n%s", ansi.Strip(view.Content))
	}
	if entry, ok := m.photoStore.get(keyA); !ok || entry.result.Photographer != "Alice A" {
		t.Fatalf("late A result overwrote/wrong cache entry: %+v ok=%v", entry.result.Photographer, ok)
	}
	_, _, keyB, ok := m.detail.photoIdentity()
	if !ok {
		t.Fatal("aircraft B identity missing")
	}
	m, _ = updatePhotoBrowser(t, m, cmdB())
	if view := m.View(); len(view.Images) != 1 || !strings.Contains(ansi.Strip(view.Content), "Photo: Bob B · airport-data.com") || strings.Contains(ansi.Strip(view.Content), "Alice") {
		t.Fatalf("aircraft B photo incorrect: images=%d\n%s", len(view.Images), ansi.Strip(view.Content))
	}
	if loader.count() != 2 {
		t.Fatalf("loader calls after A and B = %d, want 2", loader.count())
	}
	if m.photoStore.size() != 2 {
		t.Fatalf("session cache size = %d, want 2", m.photoStore.size())
	}
	if entry, ok := m.photoStore.get(keyB); !ok || entry.result.Photographer != "Bob B" {
		t.Fatalf("B cache entry = %+v ok=%v", entry.result.Photographer, ok)
	}
	// Re-enter A: cached photo appears without another provider request.
	m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
	m = reloadNearbyPhotoList(t, m)
	m = selectNearbyPhotoRow(t, m, "abc001")
	m, cachedCmd := enterNearbyPhotoDetail(t, m, "abc001")
	if cachedCmd != nil {
		t.Fatal("re-entering A with cached photo issued a new lookup")
	}
	if loader.count() != 2 {
		t.Fatalf("re-entering cached A changed loader calls: %d", loader.count())
	}
	if view := m.View(); len(view.Images) != 1 || !strings.Contains(ansi.Strip(view.Content), "Photo: Alice A · airport-data.com") {
		t.Fatalf("cached A photo missing: images=%d\n%s", len(view.Images), ansi.Strip(view.Content))
	}
}

func TestNearbyPhotoGatingUnsupportedNarrowShortDisabled(t *testing.T) {
	cases := []struct {
		name        string
		loader      *fakePhotoLoader
		protocol    tea.ImageProtocol
		sendSupport bool
		width       int
		height      int
	}{
		{name: "disabled", protocol: tea.ImageProtocolKitty, sendSupport: true, width: 120, height: 32},
		{name: "half blocks", loader: &fakePhotoLoader{}, protocol: tea.ImageProtocolHalfBlocks, sendSupport: true, width: 120, height: 32},
		{name: "narrow", loader: &fakePhotoLoader{}, protocol: tea.ImageProtocolKitty, sendSupport: true, width: 80, height: 32},
		{name: "short", loader: &fakePhotoLoader{}, protocol: tea.ImageProtocolKitty, sendSupport: true, width: 120, height: 24},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var loader PhotoLoader
			if tc.loader != nil {
				loader = tc.loader
			}
			m := newNearbyPhotoBrowser(t, loader, tc.width, tc.height)
			if tc.sendSupport {
				m, _ = updatePhotoBrowser(t, m, tea.ImageSupportMsg{Protocol: tc.protocol, CellWidth: 10, CellHeight: 20})
			}
			m, cmd := enterNearbyPhotoDetail(t, m, "abc001")
			if cmd != nil {
				t.Fatal("gated detail issued photo lookup command")
			}
			if tc.loader != nil && tc.loader.count() != 0 {
				t.Fatalf("gated detail loader calls = %d, want 0", tc.loader.count())
			}
			view := m.View()
			if len(view.Images) != 0 || strings.Contains(ansi.Strip(view.Content), "Photo:") {
				t.Fatalf("gated detail rendered photo: images=%d\n%s", len(view.Images), ansi.Strip(view.Content))
			}
		})
	}
}

func TestNearbyPhotoSessionCacheBoundFailureAndSeparateSessions(t *testing.T) {
	t.Run("shared store bounded ordering", func(t *testing.T) {
		store := newPhotoCacheStore()
		for i := 0; i < photoCacheLimit+3; i++ {
			key := "shared-" + string(rune('a'+i))
			store.put(key, photoCacheEntry{result: syntheticPhoto("P")})
		}
		if store.size() != photoCacheLimit {
			t.Fatalf("shared cache size = %d, want %d", store.size(), photoCacheLimit)
		}
		if _, ok := store.get("shared-a"); ok {
			t.Fatal("oldest shared cache entry was not evicted")
		}
		if got := (*photoCacheStore)(nil).size(); got != 0 {
			t.Fatalf("nil store size = %d", got)
		}
		if _, ok := (*photoCacheStore)(nil).get("x"); ok {
			t.Fatal("nil store returned entry")
		}
		(*photoCacheStore)(nil).put("x", photoCacheEntry{})
	})
	t.Run("failure cached across detail sessions", func(t *testing.T) {
		loader := &fakePhotoLoader{err: errors.New("not found")}
		m := newNearbyPhotoBrowser(t, loader, 120, 32)
		m, _ = updatePhotoBrowser(t, m, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		m, cmd := enterNearbyPhotoDetail(t, m, "abc001")
		if cmd == nil {
			t.Fatal("failure setup did not issue lookup")
		}
		m, _ = updatePhotoBrowser(t, m, cmd())
		if loader.count() != 1 {
			t.Fatalf("failure loader calls = %d, want 1", loader.count())
		}
		if view := m.View(); len(view.Images) != 0 || strings.Contains(ansi.Strip(view.Content), "Photo:") {
			t.Fatal("failed lookup rendered a photo")
		}
		if m.photoStore.size() != 1 {
			t.Fatalf("failure cache size = %d, want 1", m.photoStore.size())
		}
		m, _ = updatePhotoBrowser(t, m, tea.KeyPressMsg{Code: tea.KeyEscape})
		m = reloadNearbyPhotoList(t, m)
		m, cachedCmd := enterNearbyPhotoDetail(t, m, "abc001")
		if cachedCmd != nil {
			t.Fatal("cached failure reissued lookup on re-entry")
		}
		if loader.count() != 1 {
			t.Fatalf("re-entering cached failure changed loader calls: %d", loader.count())
		}
		if view := m.View(); len(view.Images) != 0 || strings.Contains(ansi.Strip(view.Content), "Photo:") {
			t.Fatal("cached failure rendered a photo")
		}
	})
	t.Run("separate browser sessions do not share cache", func(t *testing.T) {
		loader := &fakePhotoLoader{}
		first := newNearbyPhotoBrowser(t, loader, 120, 32)
		first, _ = updatePhotoBrowser(t, first, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		first, cmdFirst := enterNearbyPhotoDetail(t, first, "abc001")
		if cmdFirst == nil {
			t.Fatal("first session did not issue lookup")
		}
		first, _ = updatePhotoBrowser(t, first, cmdFirst())
		if len(first.View().Images) != 1 {
			t.Fatal("first session missing image")
		}
		second := newNearbyPhotoBrowser(t, loader, 120, 32)
		second, _ = updatePhotoBrowser(t, second, tea.ImageSupportMsg{Protocol: tea.ImageProtocolKitty, CellWidth: 10, CellHeight: 20})
		second, cmdSecond := enterNearbyPhotoDetail(t, second, "abc001")
		if cmdSecond == nil {
			t.Fatal("second session reused another session's cache")
		}
		second, _ = updatePhotoBrowser(t, second, cmdSecond())
		if len(second.View().Images) != 1 {
			t.Fatal("second session missing image")
		}
		if loader.count() != 2 {
			t.Fatalf("separate session loader calls = %d, want 2", loader.count())
		}
	})
}

func TestNearbyPhotoBrowserInitRequestsSupportOnlyWhenEnabled(t *testing.T) {
	enabled := browserModel{photoLoader: &fakePhotoLoader{}}
	assertPhotoInitSupport(t, enabled.Init(), true)
	disabled := browserModel{}
	assertPhotoInitSupport(t, disabled.Init(), false)
}

func TestBrowseWithPhotoOptionDefersLookupUntilDetail(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	input, keys := io.Pipe()
	defer input.Close()
	defer keys.Close()
	loader := &fakePhotoLoader{}
	now := time.Now().UTC()
	nearby := richNearbySnapshot(now)
	scanReady := make(chan struct{}, 1)
	scan := func(ctx context.Context, emit func(flight.NearbySnapshot) error) error {
		if err := emit(nearby); err != nil {
			return err
		}
		scanReady <- struct{}{}
		<-ctx.Done()
		return ctx.Err()
	}
	track := func(ctx context.Context, selection flight.Selection, emit func(flight.Snapshot) error) error {
		<-ctx.Done()
		return ctx.Err()
	}
	result := make(chan error, 1)
	go func() {
		result <- BrowseWithOptions(ctx, input, io.Discard, nearby, 10*time.Second, scan, track, BrowseOptions{Photo: loader})
	}()
	select {
	case <-scanReady:
	case <-time.After(3 * time.Second):
		t.Fatal("browse did not emit nearby list")
	}
	if loader.count() != 0 {
		t.Fatalf("browse photo option queried loader on nearby list: calls=%d", loader.count())
	}
	if _, err := io.WriteString(keys, "q"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatalf("browse with photo option failed: %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("browse did not quit from nearby list")
	}
	if loader.count() != 0 {
		t.Fatalf("nearby list session made photo requests: calls=%d", loader.count())
	}
}
