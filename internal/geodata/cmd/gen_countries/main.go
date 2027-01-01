// Command gen_countries regenerates the embedded compact Natural Earth country
// asset from the pinned source GeoJSON file.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"aerolatch/internal/geodata"
)

const defaultOutPath = "internal/geodata/embedded/assets/ne_50m_admin_0_countries_v5_1_2.bin"

type assetWriter func(countryPath, outPath string) (geodata.CountryStats, error)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, geodata.WritePinnedCountriesAsset))
}

func run(args []string, stdout, stderr io.Writer, write assetWriter) int {
	flags := flag.NewFlagSet("gen_countries", flag.ContinueOnError)
	flags.SetOutput(stderr)
	countries := flags.String("countries", "", "path to pinned ne_50m_admin_0_countries.geojson")
	out := flags.String("out", defaultOutPath, "output compact country asset path")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "usage: go run ./internal/geodata/cmd/gen_countries -countries <countries.geojson> [-out <asset.bin>]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *countries == "" {
		flags.Usage()
		return 2
	}
	stats, err := write(*countries, *out)
	if err != nil {
		fmt.Fprintf(stderr, "country geodata generation failed: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout,
		"wrote %s: %d bytes, %d countries, %d polygons, %d rings, %d points, raw payload %d bytes\n",
		*out, stats.EncodedBytes, stats.Countries, stats.Polygons, stats.Rings, stats.Points, stats.RawBytes)
	fmt.Fprintf(stdout, "asset sha256: %s\n", stats.EncodedSHA256)
	return 0
}
