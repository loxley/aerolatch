package dashboard

import (
	"strings"
	"unicode"

	"aerolatch/internal/flight"

	"github.com/charmbracelet/x/ansi"
)

const (
	airportRoleOrigin            = "Origin airport"
	airportRoleDestination       = "Destination airport"
	airportRoleUsingDestination  = "Using destination"
	airportRoleReferenceOrigin   = "Reference origin airport"
	airportRoleReferenceDest     = "Reference destination airport"
	airportRoleMatchedRouteDest  = "Matched airport route destination"
	airportNameMainOverrideLabel = "Using destination: "
)

type airportNameEntry struct {
	role        string
	code        string
	name        string
	mainVisible bool
}

func (e airportNameEntry) display() string {
	switch {
	case e.code == "":
		return e.name
	case e.name == "":
		return e.code
	default:
		return e.code + " · " + e.name
	}
}

func cleanAirportName(value string) string {
	value = ansi.Strip(value)
	value = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, value)
	return strings.Join(strings.Fields(value), " ")
}

func airportDisplayParts(a flight.Airport) (code, name string) {
	code = cleanAirportName(airport(a))
	if code == "?" {
		code = ""
	}
	name = cleanAirportName(a.Name)
	if code == "" {
		code, name = name, ""
	}
	if code != "" && name != "" && strings.EqualFold(code, name) {
		name = ""
	}
	return code, name
}

func airportEntryKey(code, name string) string {
	if code != "" {
		return strings.ToUpper(code)
	}
	return strings.ToUpper(name)
}

func addAirportNameEntry(entries []airportNameEntry, entry airportNameEntry, allowNameUpgrade bool) []airportNameEntry {
	if entry.code == "" && entry.name == "" {
		return entries
	}
	key := airportEntryKey(entry.code, entry.name)
	for i := range entries {
		if airportEntryKey(entries[i].code, entries[i].name) != key {
			continue
		}
		if allowNameUpgrade && entries[i].name == "" && entry.name != "" {
			entries[i].name = entry.name
		}
		return entries
	}
	return append(entries, entry)
}

func (m model) airportNameEntries(rp routePresentation) []airportNameEntry {
	resolved := m.effectiveRoute()
	entries := []airportNameEntry{}
	if code, name := airportDisplayParts(rp.originAirport); code != "" || name != "" {
		entries = addAirportNameEntry(entries, airportNameEntry{role: airportRoleOrigin, code: code, name: name, mainVisible: true}, true)
	}
	if code, name := airportDisplayParts(rp.destinationAirport); code != "" || name != "" {
		entries = addAirportNameEntry(entries, airportNameEntry{role: airportRoleDestination, code: code, name: name, mainVisible: true}, true)
	}
	if resolved.ReferenceDestination != nil {
		role := airportRoleReferenceDest
		if resolved.MatchedSwedavia {
			role = airportRoleMatchedRouteDest
		}
		if code, name := airportDisplayParts(resolved.ReferenceDestination.Airport); code != "" || name != "" {
			entries = addAirportNameEntry(entries, airportNameEntry{role: role, code: code, name: name}, false)
		}
	}
	if resolved.MatchedReferenceMismatch && resolved.ReferenceRouteOrigin != nil && resolved.ReferenceRouteDestination != nil {
		if code, name := airportDisplayParts(resolved.ReferenceRouteOrigin.Airport); code != "" || name != "" {
			entries = addAirportNameEntry(entries, airportNameEntry{role: airportRoleReferenceOrigin, code: code, name: name}, false)
		}
		if code, name := airportDisplayParts(resolved.ReferenceRouteDestination.Airport); code != "" || name != "" {
			entries = addAirportNameEntry(entries, airportNameEntry{role: airportRoleReferenceDest, code: code, name: name}, false)
		}
	}
	return entries
}

func (m model) airportNameLines(width int, rp routePresentation) []string {
	entries := m.airportNameEntries(rp)
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		if !entry.mainVisible {
			continue
		}
		spans := make([]inlineSpan, 0, 5)
		if entry.role == airportRoleUsingDestination {
			spans = append(spans, inlineSpan{text: airportNameMainOverrideLabel, tone: toneMuted})
		}
		if entry.code != "" {
			spans = append(spans, inlineSpan{text: entry.code, tone: toneNeutral, bold: true})
		}
		if entry.code != "" && entry.name != "" {
			spans = append(spans, inlineSpan{text: " · ", tone: toneSubtle})
		}
		if entry.name != "" {
			spans = append(spans, inlineSpan{text: entry.name, tone: toneMuted})
		}
		lines = append(lines, renderInlineSpans(m.styles, width, spans...))
	}
	return lines
}

func wrapAirportHelpLine(line string, limit int) []string {
	if limit <= 0 {
		return []string{line}
	}
	words := strings.Fields(line)
	if len(words) == 0 {
		return []string{line}
	}
	lines := make([]string, 0, 1)
	current := ""
	for _, word := range words {
		if current == "" {
			current = word
			continue
		}
		candidate := current + " " + word
		if ansiWidth(candidate) <= limit {
			current = candidate
			continue
		}
		lines = append(lines, current)
		current = word
	}
	if current != "" {
		lines = append(lines, current)
	}
	return lines
}

func (m model) airportHelpLines() []string {
	entries := m.airportNameEntries(m.routeState())
	lines := make([]string, 0, len(entries))
	for _, entry := range entries {
		if entry.code == "" && entry.name == "" {
			continue
		}
		lines = append(lines, entry.role+": "+entry.display())
	}
	return lines
}
