// Command gen_asset regenerates the embedded compact Natural Earth asset from
// the pinned source GeoJSON files.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	"aerolatch/internal/geodata"
)

const defaultOutPath = "internal/geodata/embedded/assets/ne_50m_v5_1_2.bin"

type assetWriter func(landPath, boundaryPath, outPath string) (geodata.Stats, error)

func main() {
	os.Exit(run(os.Args[1:], os.Stdout, os.Stderr, geodata.WritePinnedAsset))
}

func run(args []string, stdout, stderr io.Writer, write assetWriter) int {
	flags := flag.NewFlagSet("gen_asset", flag.ContinueOnError)
	flags.SetOutput(stderr)
	land := flags.String("land", "", "path to pinned ne_50m_land.geojson")
	boundaries := flags.String("boundaries", "", "path to pinned ne_50m_admin_0_boundary_lines_land.geojson")
	out := flags.String("out", defaultOutPath, "output compact asset path")
	flags.Usage = func() {
		fmt.Fprintln(flags.Output(), "usage: go run ./internal/geodata/cmd/gen_asset -land <land.geojson> -boundaries <boundaries.geojson> [-out <asset.bin>]")
		flags.PrintDefaults()
	}
	if err := flags.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *land == "" || *boundaries == "" {
		flags.Usage()
		return 2
	}
	stats, err := write(*land, *boundaries, *out)
	if err != nil {
		fmt.Fprintf(stderr, "geodata generation failed: %v\n", err)
		return 1
	}
	fmt.Fprintf(stdout, "wrote %s: %d bytes, %d lines (%d coastlines, %d boundaries), %d points, raw payload %d bytes\n",
		*out, stats.EncodedBytes, stats.Lines, stats.CoastlineLines, stats.BoundaryLines,
		stats.Points, stats.RawBytes)
	fmt.Fprintf(stdout, "asset sha256: %s\n", stats.EncodedSHA256)
	return 0
}
