package cli

import (
	"context"

	"aerolatch/internal/recording"
	"aerolatch/internal/trackweb"
)

func replayTrackHTML(ctx context.Context, reader *recording.TrackReader, outputPath, basemap string) error {
	return trackweb.Export(ctx, reader, outputPath, trackweb.Options{Basemap: basemap})
}
