package dashboard

import (
	"context"
	"errors"
	"strings"
	"sync"

	"aerolatch/internal/photo"

	tea "charm.land/bubbletea/v2"
)

const (
	minPhotoWidth     = 24
	maxPhotoWidth     = 38
	minPhotoImageRows = 8
	photoGutter       = 2
	photoCacheLimit   = 8
	photoFallbackName = "Unknown photographer"
)

// PhotoLoader retrieves one optional aircraft photograph for the selected
// aircraft identity. Returning an error is treated as no photo and cached for
// that identity for the session.
type PhotoLoader interface {
	Load(ctx context.Context, registration, hex string) (photo.Photo, error)
}

type photoResultMsg struct {
	key     string
	session uint64
	result  photo.Photo
	err     error
}

type photoCacheEntry struct {
	result photo.Photo
	err    error
}

// photoCacheStore is a per-browser-session cache shared by detail model
// reconstructions while mutations remain on the Bubble Tea update path.
type photoCacheStore struct {
	mu      sync.Mutex
	entries map[string]photoCacheEntry
	order   []string
}

func newPhotoCacheStore() *photoCacheStore {
	return &photoCacheStore{entries: make(map[string]photoCacheEntry)}
}

func (s *photoCacheStore) get(key string) (photoCacheEntry, bool) {
	if s == nil {
		return photoCacheEntry{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	entry, ok := s.entries[key]
	return entry, ok
}

func (s *photoCacheStore) put(key string, entry photoCacheEntry) {
	if s == nil {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.entries == nil {
		s.entries = make(map[string]photoCacheEntry)
	}
	if _, exists := s.entries[key]; !exists {
		for len(s.order) >= photoCacheLimit && len(s.order) > 0 {
			oldest := s.order[0]
			s.order = s.order[1:]
			delete(s.entries, oldest)
		}
		s.order = append(s.order, key)
	}
	s.entries[key] = entry
}

func (s *photoCacheStore) size() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.entries)
}

type photoPanelLayout struct {
	lines       []string
	image       photo.Photo
	width       int
	imageHeight int
	key         string
}

func (m model) photoProtocolSupported() bool {
	switch m.photoProtocol {
	case tea.ImageProtocolKitty, tea.ImageProtocolSixel, tea.ImageProtocolITerm2:
		return true
	default:
		return false
	}
}

func (m model) photoWidth() (int, bool) {
	if m.width < 38 || m.height < 12 {
		return 0, false
	}
	available := viewportWidth(m.width) - trackContentWidth(m.width) - photoGutter
	if available < minPhotoWidth {
		return 0, false
	}
	return min(maxPhotoWidth, available), true
}

func (m model) photoBaseAllowed() bool {
	if !m.photoEnabled || m.photoLoader == nil || !m.received || m.mapMode {
		return false
	}
	if m.replay || m.finished || m.showHelp || m.themeState.picker.open {
		return false
	}
	switch m.state() {
	case "ERROR", "RETRYING", "CONNECTING":
		return false
	}
	return m.photoProtocolSupported()
}

func (m model) photoIdentity() (registration, hex, key string, ok bool) {
	aircraft, _ := m.aircraft()
	if aircraft == nil {
		return "", "", "", false
	}
	registration = strings.TrimSpace(aircraft.Registration)
	hex = strings.TrimSpace(aircraft.Hex)
	if registration == "" && hex == "" {
		return "", "", "", false
	}
	key = strings.ToUpper(registration) + "|" + strings.ToUpper(hex)
	return registration, hex, key, true
}

func (m model) photoFetchStateAllowed() bool {
	if !m.received {
		return false
	}
	switch m.state() {
	case "LIVE", "LANDED / AIRPORT":
		return true
	default:
		return false
	}
}

// maybePhotoCommand starts at most one lookup per stable identity/session and
// only while the photo can actually be shown in the current live Track layout.
func (m *model) maybePhotoCommand() tea.Cmd {
	if !m.photoEnabled || m.photoLoader == nil || !m.photoBaseAllowed() {
		return nil
	}
	if !m.photoFetchStateAllowed() {
		return nil
	}
	photoWidth, ok := m.photoWidth()
	if !ok {
		return nil
	}
	bodyWidth := trackContentWidth(m.width)
	available := m.viewAvailableBody()
	layout := m.trackBodyLayout(bodyWidth, available)
	if m.effectiveBodyOffset(len(layout.lines), available) != 0 {
		return nil
	}
	metricRows := layout.metricRows
	minCaptionRows := len(photoCreditLines("", photoWidth))
	if metricRows-minCaptionRows < minPhotoImageRows {
		return nil
	}
	registration, hex, key, ok := m.photoIdentity()
	if !ok {
		return nil
	}
	if _, exists := m.cachedPhoto(key); exists {
		return nil
	}
	if m.photoLoadingKey == key {
		return nil
	}
	m.photoLoadingKey = key
	loader := m.photoLoader
	ctx := m.photoContext
	if ctx == nil {
		ctx = context.Background()
	}
	session := m.photoSession
	return func() tea.Msg {
		result, err := loader.Load(ctx, registration, hex)
		if err == nil && result.Image == nil {
			err = errors.New("airport-data: missing image")
		}
		return photoResultMsg{key: key, session: session, result: result, err: err}
	}
}

func (m model) cachedPhoto(key string) (photoCacheEntry, bool) {
	if m.photoStore != nil {
		return m.photoStore.get(key)
	}
	entry, ok := m.photoCache[key]
	return entry, ok
}

func (m *model) cachePhotoResult(key string, result photo.Photo, err error) {
	entry := photoCacheEntry{result: result, err: err}
	if m.photoStore != nil {
		m.photoStore.put(key, entry)
		return
	}
	if m.photoCache == nil {
		m.photoCache = make(map[string]photoCacheEntry)
	}
	if _, exists := m.photoCache[key]; !exists {
		for len(m.photoCacheOrder) >= photoCacheLimit && len(m.photoCacheOrder) > 0 {
			oldest := m.photoCacheOrder[0]
			m.photoCacheOrder = m.photoCacheOrder[1:]
			delete(m.photoCache, oldest)
		}
		m.photoCacheOrder = append(m.photoCacheOrder, key)
	}
	m.photoCache[key] = entry
}

func (m *model) acceptPhotoResult(msg photoResultMsg) {
	if msg.session != m.photoSession {
		return
	}
	if m.photoLoadingKey == msg.key {
		m.photoLoadingKey = ""
	}
	_, _, currentKey, ok := m.photoIdentity()
	if !ok || currentKey != msg.key {
		return
	}
	m.cachePhotoResult(msg.key, msg.result, msg.err)
}

func (m model) photoResultForCurrent() (photo.Photo, bool) {
	if !m.photoEnabled || m.photoLoader == nil {
		return photo.Photo{}, false
	}
	_, _, key, ok := m.photoIdentity()
	if !ok {
		return photo.Photo{}, false
	}
	entry, ok := m.cachedPhoto(key)
	if !ok || entry.err != nil || entry.result.Image == nil {
		return photo.Photo{}, false
	}
	return entry.result, true
}

func (m model) photoPanel(metricRows int) (photoPanelLayout, bool) {
	available := m.viewAvailableBody()
	layout := m.trackBodyLayout(trackContentWidth(m.width), available)
	return m.photoPanelAt(metricRows, m.effectiveBodyOffset(len(layout.lines), available))
}

func (m model) photoPanelAt(metricRows, scrollOffset int) (photoPanelLayout, bool) {
	if scrollOffset != 0 || !m.photoBaseAllowed() {
		return photoPanelLayout{}, false
	}
	width, ok := m.photoWidth()
	if !ok {
		return photoPanelLayout{}, false
	}
	_, _, key, ok := m.photoIdentity()
	if !ok {
		return photoPanelLayout{}, false
	}
	entry, ok := m.cachedPhoto(key)
	if !ok || entry.err != nil || entry.result.Image == nil {
		return photoPanelLayout{}, false
	}
	captionLines := photoCreditLines(entry.result.Photographer, width)
	maxImageRows := metricRows - len(captionLines)
	if maxImageRows < minPhotoImageRows {
		return photoPanelLayout{}, false
	}
	imageHeight := maxImageRows
	lines := make([]string, 0, imageHeight+len(captionLines))
	blank := renderInlineSpans(m.styles, width, inlineSpan{text: strings.Repeat(" ", width), tone: toneMuted})
	for i := 0; i < imageHeight; i++ {
		lines = append(lines, blank)
	}
	for _, caption := range captionLines {
		lines = append(lines, renderInlineSpans(m.styles, width, inlineSpan{text: caption, tone: toneSubtle}))
	}
	return photoPanelLayout{
		lines:       lines,
		image:       entry.result,
		width:       width,
		imageHeight: imageHeight,
		key:         key,
	}, true
}

func photoCredit(photographer string) string {
	name := strings.TrimSpace(clean(strings.TrimSpace(photographer)))
	if name == "" {
		name = photoFallbackName
	}
	return "Photo: " + name + " · airport-data.com"
}

func photoCreditLines(photographer string, width int) []string {
	if width <= 0 {
		return nil
	}
	words := strings.Fields(photoCredit(photographer))
	if len(words) == 0 {
		return nil
	}
	var lines []string
	current := ""
	appendLine := func(line string) {
		if line != "" {
			lines = append(lines, line)
		}
	}
	for _, word := range words {
		parts := splitPhotoWord(word, width)
		for i, part := range parts {
			if i == 0 && current != "" && ansiWidth(current)+1+ansiWidth(part) <= width {
				current += " " + part
				continue
			}
			appendLine(current)
			current = part
		}
	}
	appendLine(current)
	if len(lines) == 0 {
		return []string{photoFallbackName}
	}
	return lines
}

func splitPhotoWord(word string, width int) []string {
	if width <= 0 {
		return nil
	}
	if ansiWidth(word) <= width {
		return []string{word}
	}
	var parts []string
	current := ""
	for _, r := range word {
		next := current + string(r)
		if ansiWidth(next) > width && current != "" {
			parts = append(parts, current)
			current = string(r)
		} else {
			current = next
		}
	}
	if current != "" {
		parts = append(parts, current)
	}
	return parts
}

func (m model) photoHelpLines() []string {
	if !m.photoEnabled || m.photoLoader == nil || m.replay || m.mapMode {
		return nil
	}
	result, ok := m.photoResultForCurrent()
	if !ok {
		return nil
	}
	lines := []string{"AIRCRAFT PHOTO", photoCredit(result.Photographer)}
	if link := strings.TrimSpace(clean(result.Link)); link != "" {
		lines = append(lines, "Photo page: "+link)
	}
	return lines
}
