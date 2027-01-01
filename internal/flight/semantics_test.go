package flight

import "testing"

func TestUniqueAircraftSemantics(t *testing.T) {
	t.Run("single current aircraft", func(t *testing.T) {
		s := Snapshot{Aircraft: []Aircraft{{Hex: "current"}}, LastObserved: []Aircraft{{Hex: "retained"}}}
		got, retained := s.UniqueAircraft()
		if got == nil || got.Hex != "current" || retained {
			t.Fatalf("UniqueAircraft() = %+v, %v; want current aircraft, false", got, retained)
		}
	})

	t.Run("single retained aircraft only when no current", func(t *testing.T) {
		s := Snapshot{LastObserved: []Aircraft{{Hex: "retained"}}}
		got, retained := s.UniqueAircraft()
		if got == nil || got.Hex != "retained" || !retained {
			t.Fatalf("UniqueAircraft() = %+v, %v; want retained aircraft, true", got, retained)
		}
	})

	t.Run("multiple or ambiguous observations are not guessed", func(t *testing.T) {
		cases := []struct {
			name      string
			snapshot  Snapshot
			wantRet   bool
			wantAircr bool
		}{
			{"no aircraft", Snapshot{}, false, false},
			{"multiple current", Snapshot{Aircraft: []Aircraft{{Hex: "a"}, {Hex: "b"}}}, false, false},
			{"multiple retained", Snapshot{LastObserved: []Aircraft{{Hex: "a"}, {Hex: "b"}}}, false, false},
		}
		for _, tc := range cases {
			got, retained := tc.snapshot.UniqueAircraft()
			if (got != nil) != tc.wantAircr || retained != tc.wantRet {
				t.Fatalf("%s: UniqueAircraft() = %+v, %v; want present=%v retained=%v", tc.name, got, retained, tc.wantAircr, tc.wantRet)
			}
		}
	})
}

func TestMatchedSwedaviaFlightSemantics(t *testing.T) {
	valid := &AirportReport{
		Source: "Swedavia", Match: "matched",
		Flight: &ScheduledFlight{FlightID: "SK1"},
	}
	if got, ok := (Snapshot{AirportReport: valid}).MatchedSwedaviaFlight(); !ok || got != valid.Flight {
		t.Fatalf("MatchedSwedaviaFlight() = %+v, %v; want matched flight", got, ok)
	}
	cases := []struct {
		name   string
		report *AirportReport
	}{
		{"nil report", nil},
		{"not matched", &AirportReport{Source: "Swedavia", Match: "ambiguous", Flight: valid.Flight}},
		{"wrong source", &AirportReport{Source: "Other", Match: "matched", Flight: valid.Flight}},
		{"stale", &AirportReport{Source: "Swedavia", Match: "matched", Stale: true, Flight: valid.Flight}},
		{"nil flight", &AirportReport{Source: "Swedavia", Match: "matched"}},
	}
	for _, tc := range cases {
		if got, ok := (Snapshot{AirportReport: tc.report}).MatchedSwedaviaFlight(); ok || got != nil {
			t.Fatalf("%s: MatchedSwedaviaFlight() = %+v, %v; want nil, false", tc.name, got, ok)
		}
	}
}

func TestDestinationAndRouteSourceLabels(t *testing.T) {
	for _, tc := range []struct {
		source string
		want   string
	}{
		{"user_override", "override"},
		{"swedavia", "Swedavia"},
		{"adsbdb", "adsbdb"},
		{"", ""},
		{"  custom\n source  ", "custom source"},
	} {
		if got := DestinationSourceName(tc.source); got != tc.want {
			t.Fatalf("DestinationSourceName(%q) = %q, want %q", tc.source, got, tc.want)
		}
	}
	for _, tc := range []struct {
		source string
		want   string
	}{
		{"user_override", "override"},
		{"swedavia", "Swedavia"},
		{"adsbdb", "adsbdb reference"},
		{"", "adsbdb reference"},
	} {
		if got := DestinationSourceLabel(tc.source); got != tc.want {
			t.Fatalf("DestinationSourceLabel(%q) = %q, want %q", tc.source, got, tc.want)
		}
	}
	for _, tc := range []struct {
		source string
		want   string
	}{
		{"Swedavia", "Swedavia"},
		{"adsbdb", "adsbdb"},
		{"", ""},
		{"  custom\n source  ", "custom source"},
	} {
		if got := RouteSourceName(tc.source); got != tc.want {
			t.Fatalf("RouteSourceName(%q) = %q, want %q", tc.source, got, tc.want)
		}
	}
}
