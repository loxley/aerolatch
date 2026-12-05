// Package interference compares reported ADS-B navigation quality across
// successive nearby observations. A Monitor belongs to one nearby polling run.
package interference

import (
	"slices"
	"strings"
	"time"

	"aerolatch/internal/flight"
	"aerolatch/internal/nearby"
)

const (
	observationWindow = 120 * time.Second
	baselineWindow    = 10 * time.Minute
	minPersistence    = 20 * time.Second
	absenceLimit      = 5 * time.Minute
	minAircraft       = 3
	maxAircraft       = 256
	maxSamples        = 128 // Enough for the baseline window at the minimum 5s polling interval.
)

const Caveat = "Experimental ADS-B feed pattern; cause unknown. Cannot establish jamming or spoofing."

const (
	nic = iota
	nacp
	radius
	metricCount
)

var metricNames = [metricCount]string{"nic", "nac_p", "rc_m"}

type metrics [metricCount]int // -1 means missing; category zero is a reported value.

type sample struct {
	fix    time.Time
	values metrics
}

type degradation struct {
	firstPoll time.Time
	firstFix  time.Time
	confirmed bool
}

type aircraftHistory struct {
	lastSeen time.Time
	samples  []sample
	drops    [metricCount]degradation
}

type Monitor struct {
	aircraft map[string]*aircraftHistory
	lastPoll time.Time
}

// Observe accepts one poll at its check time. Rows are deduplicated by nearby.Rows.
// Pass nil rows after a failed poll; retained observations are never evidence.
func (m *Monitor) Observe(at time.Time, rows []flight.NearbyAircraft) *flight.InterferenceAssessment {
	result := &flight.InterferenceAssessment{
		State: flight.InterferenceInsufficient, Reason: "Need three aircraft with comparable reports.",
		Caveat: Caveat, Observed: len(rows), WindowFrom: at.Add(-observationWindow), WindowTo: at,
	}
	if !at.After(m.lastPoll) {
		result.Reason = "Poll time did not advance."
		return result
	}
	if m.aircraft == nil {
		m.aircraft = make(map[string]*aircraftHistory)
	}
	for hex, h := range m.aircraft {
		if at.Sub(h.lastSeen) > absenceLimit {
			delete(m.aircraft, hex)
		} else if at.Sub(m.lastPoll) > observationWindow {
			clear(h.drops[:])
		}
	}
	m.lastPoll = at
	for _, row := range rows {
		if !nearby.Fresh(row.Aircraft, at) || row.PositionUpdated.After(at) {
			continue
		}
		values, eligible := positionMetrics(row.Navigation)
		if !eligible {
			continue
		}
		result.Eligible++
		h := m.aircraft[row.Hex]
		if h == nil {
			if len(m.aircraft) >= maxAircraft {
				continue
			}
			h = &aircraftHistory{}
			m.aircraft[row.Hex] = h
		}
		h.lastSeen = at
		evidence, comparable := h.observe(at, *row.PositionUpdated, values)
		if !comparable {
			continue
		}
		result.Comparable++
		expires := row.PositionUpdated.Add(nearby.MaxFixAge)
		if row.LastContact != nil && row.LastContact.Before(*row.PositionUpdated) {
			expires = row.LastContact.Add(nearby.MaxFixAge)
		}
		if result.ValidUntil == nil || expires.Before(*result.ValidUntil) {
			result.ValidUntil = &expires
		}
		if len(evidence.Changes) != 0 {
			evidence.Hex = row.Hex
			result.Evidence = append(result.Evidence, evidence)
		}
	}
	for _, h := range m.aircraft {
		if !h.lastSeen.Equal(at) {
			clear(h.drops[:])
		}
	}
	slices.SortFunc(result.Evidence, func(a, b flight.InterferenceEvidence) int {
		return strings.Compare(a.Hex, b.Hex)
	})
	result.Degraded = len(result.Evidence)
	if result.Comparable < minAircraft {
		return result
	}
	cluster := markCluster(result.Evidence, result.WindowFrom)
	switch {
	case cluster >= minAircraft:
		result.Cluster = cluster
		result.State, result.Reason = flight.InterferencePossible, "Sustained drops overlapped across at least three aircraft."
	case result.Degraded > 0:
		result.State, result.Reason = flight.InterferenceDegradation, "Sustained drops without a three-aircraft overlap."
	default:
		result.State, result.Reason = flight.InterferenceNone, "No sustained drops among comparable reports."
	}
	return result
}

func positionMetrics(n *flight.NavigationIntegrity) (metrics, bool) {
	values := metrics{-1, -1, -1}
	if n == nil || n.ReportType != "adsb_icao" {
		return values, false
	}
	for i, value := range [metricCount]*int{n.NIC, n.NACp, n.RadiusM} {
		if value != nil {
			values[i] = *value
		}
	}
	for _, field := range slices.Concat(n.MLATFields, n.TISBFields) {
		switch strings.ToLower(field) {
		case "lat", "lon", "position":
			return values, false
		case "nic":
			values[nic] = -1
		case "nac_p", "nacp":
			values[nacp] = -1
		case "rc", "rc_m":
			values[radius] = -1
		}
	}
	if values[radius] == 0 {
		values[radius] = -1
	}
	return values, values[nic] >= 0 || values[nacp] >= 0
}

func (h *aircraftHistory) observe(at, fix time.Time, current metrics) (flight.InterferenceEvidence, bool) {
	evidence := flight.InterferenceEvidence{LastFix: fix}
	newFix := true
	if len(h.samples) > 0 {
		last := h.samples[len(h.samples)-1]
		if fix.Before(last.fix) || (fix.Equal(last.fix) && last.values != current) {
			clear(h.drops[:])
			return evidence, false
		}
		newFix = fix.After(last.fix)
		if fix.Sub(last.fix) > observationWindow {
			clear(h.drops[:])
		}
	}
	cutoff := at.Add(-baselineWindow)
	for len(h.samples) > 0 && h.samples[0].fix.Before(cutoff) {
		h.samples = h.samples[1:]
	}
	baseline := metrics{-1, -1, -1}
	for _, previous := range h.samples {
		if !previous.fix.Before(fix) {
			break
		}
		baseline[nic] = max(baseline[nic], previous.values[nic])
		baseline[nacp] = max(baseline[nacp], previous.values[nacp])
		r := previous.values[radius]
		if r > 0 && (baseline[radius] < 0 || r < baseline[radius]) {
			baseline[radius] = r
		}
	}
	comparable := false
	for i, value := range current {
		canCompare := baseline[i] > 0 && value >= 0
		comparable = comparable || canCompare
		drop := &h.drops[i]
		if !canCompare || !degraded(i, baseline[i], value) {
			*drop = degradation{}
			continue
		}
		if newFix {
			if drop.firstFix.IsZero() {
				*drop = degradation{firstPoll: at, firstFix: fix}
			}
			drop.confirmed = at.Sub(drop.firstPoll) >= minPersistence && fix.Sub(drop.firstFix) >= minPersistence
		}
		if drop.confirmed {
			if evidence.FirstFix.IsZero() || drop.firstFix.Before(evidence.FirstFix) {
				evidence.FirstFix = drop.firstFix
			}
			evidence.Changes = append(evidence.Changes, flight.InterferenceChange{
				Field: metricNames[i], Baseline: baseline[i], Current: value,
			})
		}
	}
	if newFix {
		if len(h.samples) == maxSamples {
			copy(h.samples, h.samples[1:])
			h.samples = h.samples[:len(h.samples)-1]
		}
		h.samples = append(h.samples, sample{fix: fix, values: current})
	}
	return evidence, comparable
}

func degraded(metric, baseline, current int) bool {
	switch metric {
	case nic:
		return baseline-current >= 2
	case nacp:
		return baseline-current >= 3
	default:
		return current >= 500 && current >= 2*baseline
	}
}

// A common intersection starts at the latest start in the set (or at the
// cutoff). Look for the largest set with a common time, not chained pairwise
// overlaps. If equally large sets exist, use the most recent intersection.
func markCluster(evidence []flight.InterferenceEvidence, cutoff time.Time) int {
	var bestAt time.Time
	best := 0
	for _, candidate := range evidence {
		start := candidate.FirstFix
		if start.Before(cutoff) {
			start = cutoff
		}
		count := 0
		for _, other := range evidence {
			if covers(other, start) {
				count++
			}
		}
		if count > best || (count == best && start.After(bestAt)) {
			best, bestAt = count, start
		}
	}
	if best >= minAircraft {
		for i := range evidence {
			evidence[i].InCluster = covers(evidence[i], bestAt)
		}
	}
	return best
}

func covers(e flight.InterferenceEvidence, at time.Time) bool {
	return !e.FirstFix.After(at) && !e.LastFix.Before(at)
}
