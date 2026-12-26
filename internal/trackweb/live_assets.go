package trackweb

import _ "embed"

//go:embed assets/live_core.js
var liveCoreJS string

//go:embed assets/live_app.js
var liveAppJS string

//go:embed assets/live_map_app.js
var liveMapAppJS string

type liveAsset struct {
	contentType string
	body        string
}

func liveAssetFor(name string) (liveAsset, bool) {
	switch name {
	case "live_core.js":
		return liveAsset{contentType: "text/javascript; charset=utf-8", body: liveCoreJS}, true
	case "live_app.js":
		return liveAsset{contentType: "text/javascript; charset=utf-8", body: liveAppJS}, true
	case "live_map_app.js":
		return liveAsset{contentType: "text/javascript; charset=utf-8", body: liveMapAppJS}, true
	case "maplibre-gl.js":
		return liveAsset{contentType: "text/javascript; charset=utf-8", body: mapLibreGLJS}, true
	case "maplibre-gl.css":
		return liveAsset{contentType: "text/css; charset=utf-8", body: mapLibreGLCSS}, true
	case "LICENSE-maplibre-gl.txt":
		return liveAsset{contentType: "text/plain; charset=utf-8", body: mapLibreGLLicense}, true
	default:
		return liveAsset{}, false
	}
}
