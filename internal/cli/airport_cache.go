package cli

import (
	"fmt"
	"io"
	"net/http"

	"aerolatch/internal/provider"
)

// newAirportCache is replaceable in tests to isolate CLI invocations from the
// real per-user cache directory.
var newAirportCache = provider.NewAirportCache

func airportCacheOptions(noCache, refresh bool, errOut io.Writer) provider.AirportCacheOptions {
	options := provider.AirportCacheOptions{NoCache: noCache, Refresh: refresh}
	if errOut != nil {
		options.Warn = func(message string) {
			_, _ = fmt.Fprintln(errOut, message)
		}
	}
	return options
}

func newAirportLookup(client *http.Client, noCache, refresh bool, errOut io.Writer) provider.Airports {
	return provider.Airports{
		Client: client,
		Cache:  newAirportCache(airportCacheOptions(noCache, refresh, errOut)),
	}
}
