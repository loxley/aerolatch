package provider

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

func TestSelectedProvidersParseAirborneAndSurfaceReports(t *testing.T) {
	for _, tc := range []struct {
		id, name, baseURL, prefix string
	}{
		{"adsb.lol", "ADSB.lol", "https://api.adsb.lol", ""},
		{"adsb.fi", "ADSB.fi", "https://opendata.adsb.fi/api", "/api"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != tc.prefix+"/v2/callsign/RYR9UJ" {
					t.Errorf("wrong API path: %s", r.URL.Path)
				}
				fmt.Fprint(w, `{"ac":[
					{"hex":"abc001","flight":"RYR9UJ ","t":"B738","alt_baro":3000,"lat":38.5,"lon":-0.8,"gs":170,"seen":0,"seen_pos":2,
					 "type":"adsb_icao","nic":8,"rc":186,"nac_p":9,"sil":3,"sil_type":"perhour","version":2,"mlat":["gs"],"tisb":["track"]},
					{"hex":"abc002","flight":"RYR9UJ","alt_baro":"ground","lat":38.28,"lon":-0.55,"seen":1,"seen_pos":1}
				],"now":1700000000000,"msg":"No error"}`)
			}))
			defer server.Close()
			live, err := NewLive(tc.id, server.Client())
			if err != nil {
				t.Fatal(err)
			}
			if live.Name() != tc.name || live.BaseURL != tc.baseURL {
				t.Fatalf("incorrect selected provider: %+v", live)
			}
			live.BaseURL = server.URL + tc.prefix
			aircraft, err := live.Lookup(context.Background(), callsign("RYR9UJ"))
			if err != nil || len(aircraft) != 2 {
				t.Fatalf("aircraft=%+v, error=%v", aircraft, err)
			}
			if aircraft[0].OnGround == nil || *aircraft[0].OnGround || aircraft[0].PositionUpdated == nil {
				t.Fatalf("airborne report lost evidence required for arrival detection: %+v", aircraft[0])
			}
			if aircraft[1].OnGround == nil || !*aircraft[1].OnGround || aircraft[1].GroundSpeed != nil || aircraft[1].PositionUpdated == nil {
				t.Fatalf("surface report lost evidence or unknown values: %+v", aircraft[1])
			}
			n := aircraft[0].Navigation
			if aircraft[0].Type != "B738" || n == nil || n.ReportType != "adsb_icao" ||
				n.NIC == nil || *n.NIC != 8 || n.RadiusM == nil || *n.RadiusM != 186 || n.NACp == nil || *n.NACp != 9 ||
				n.SIL == nil || *n.SIL != 3 || n.SILType != "perhour" || n.ADSBVersion == nil || *n.ADSBVersion != 2 ||
				!slices.Equal(n.MLATFields, []string{"gs"}) || !slices.Equal(n.TISBFields, []string{"track"}) {
				t.Fatalf("lost or conflated navigation fields: model=%s, metadata=%+v", aircraft[0].Type, n)
			}
			if aircraft[1].Navigation != nil {
				t.Fatalf("invented metadata for aircraft without any navigation fields: %+v", aircraft[1].Navigation)
			}
		})
	}
}

func TestNavigationFieldsAreOptionalAndIndependent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"ac":[
			{"hex":"abc001","flight":"RYR9UJ","gs":170,"nic":0,"rc":0,"nac_p":0,"sil":0,"version":0,"sil_type":null,"type":"mlat","mlat":["lat","lon"]},
			{"hex":"abc002","flight":"RYR9UJ","gs":170,"nic":null,"rc":-1,"nac_p":12,"sil":"3","version":1.5,"sil_type":false,"type":[],"mlat":[1],"tisb":["lat"]},
			{"hex":"abc003","flight":"RYR9UJ","gs":170,"nic":-1,"rc":65536,"nac_p":null,"sil":4,"version":8,"mlat":[],"tisb":null}
		],"now":1700000000000}`)
	}))
	defer server.Close()
	live, _ := NewLive("adsb.lol", server.Client())
	live.BaseURL = server.URL
	aircraft, err := live.Lookup(context.Background(), callsign("RYR9UJ"))
	if err != nil || len(aircraft) != 3 {
		t.Fatalf("optional metadata rejected valid telemetry: %v, %v", aircraft, err)
	}
	zero := aircraft[0].Navigation
	if zero == nil || zero.ReportType != "mlat" || !slices.Equal(zero.MLATFields, []string{"lat", "lon"}) || zero.SILType != "" {
		t.Fatalf("zero report lost provenance: %+v", zero)
	}
	for _, field := range []*int{zero.NIC, zero.RadiusM, zero.NACp, zero.SIL, zero.ADSBVersion} {
		if field == nil || *field != 0 {
			t.Fatalf("zero field is missing or changed: %+v", zero)
		}
	}
	partial := aircraft[1].Navigation
	if partial == nil || !slices.Equal(partial.TISBFields, []string{"lat"}) || len(partial.MLATFields) != 0 ||
		partial.NIC != nil || partial.RadiusM != nil || partial.NACp != nil || partial.SIL != nil || partial.ADSBVersion != nil ||
		partial.SILType != "" || partial.ReportType != "" {
		t.Fatalf("invalid field retained or valid sibling dropped: %+v", partial)
	}
	if aircraft[2].Navigation != nil || aircraft[2].GroundSpeed == nil || *aircraft[2].GroundSpeed != 170 {
		t.Fatalf("all-invalid optional metadata affected telemetry: %+v", aircraft[2])
	}
}

func TestSelectedProviderLabelsInvalidResponses(t *testing.T) {
	for _, body := range []string{
		`invalid JSON`,
		`{"now":1700000000000}`,
		`{"ac":[],"now":1700000000000,"msg":"Invalid query"}`,
		`{"ac":[{"flight":"RYR9UJ","alt_baro":"invalid"}],"now":1700000000000}`,
	} {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) }))
		live, err := NewLive("adsb.fi", server.Client())
		if err != nil {
			t.Fatal(err)
		}
		live.BaseURL = server.URL
		_, err = live.Lookup(context.Background(), callsign("RYR9UJ"))
		server.Close()
		if err == nil || !strings.HasPrefix(err.Error(), "ADSB.fi:") {
			t.Errorf("incorrect response error attribution for %s: %v", body, err)
		}
	}
}
