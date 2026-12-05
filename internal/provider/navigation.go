package provider

import (
	"encoding/json"
	"strings"

	"aerolatch/internal/flight"
)

// Decode optional metadata separately so a provider schema change or bad value
// cannot make an otherwise usable aircraft report fail.
type feedNavigation struct {
	NIC        json.RawMessage `json:"nic"`
	Radius     json.RawMessage `json:"rc"`
	NACp       json.RawMessage `json:"nac_p"`
	SIL        json.RawMessage `json:"sil"`
	SILType    json.RawMessage `json:"sil_type"`
	Version    json.RawMessage `json:"version"`
	ReportType json.RawMessage `json:"type"`
	MLAT       json.RawMessage `json:"mlat"`
	TISB       json.RawMessage `json:"tisb"`
}

func (n feedNavigation) normalize() *flight.NavigationIntegrity {
	metadata := flight.NavigationIntegrity{
		NIC:         navigationNumber(n.NIC, 11),
		RadiusM:     navigationNumber(n.Radius, 65535), // Unsigned 16-bit metres in readsb.
		NACp:        navigationNumber(n.NACp, 11),
		SIL:         navigationNumber(n.SIL, 3),
		SILType:     strings.TrimSpace(navigationValue[string](n.SILType)),
		ADSBVersion: navigationNumber(n.Version, 7), // Keep reserved encodings as reported.
		ReportType:  strings.TrimSpace(navigationValue[string](n.ReportType)),
		MLATFields:  navigationFields(n.MLAT),
		TISBFields:  navigationFields(n.TISB),
	}
	if metadata.NIC == nil && metadata.RadiusM == nil && metadata.NACp == nil &&
		metadata.SIL == nil && metadata.SILType == "" && metadata.ADSBVersion == nil &&
		metadata.ReportType == "" && len(metadata.MLATFields) == 0 && len(metadata.TISBFields) == 0 {
		return nil
	}
	return &metadata
}

func navigationValue[T any](raw json.RawMessage) T {
	var value T
	if len(raw) != 0 && json.Unmarshal(raw, &value) == nil {
		return value
	}
	var missing T
	return missing
}

func navigationNumber(raw json.RawMessage, maxValue int) *int {
	value := navigationValue[*int](raw)
	if value == nil || *value < 0 || *value > maxValue {
		return nil
	}
	return value
}

func navigationFields(raw json.RawMessage) []string {
	fields := navigationValue[[]string](raw)
	filtered := fields[:0]
	for _, field := range fields {
		if field = strings.TrimSpace(field); field != "" {
			filtered = append(filtered, field)
		}
	}
	return filtered
}
