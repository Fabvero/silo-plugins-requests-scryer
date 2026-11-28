package router

import (
	"fmt"
	"strings"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"

	"github.com/Fabvero/silo-plugins-requests-scryer/internal/scryer"
)

// Config keys.
const (
	keyMode                 = "mode"
	keyAutoApprove          = "auto_approve"
	keyHandles4K            = "is_4k"
	keySearchOnAdd          = "search_on_add"
	keyAnimeRouting         = "anime_routing"
	keySeriesMonitor        = "series_monitor"
	keyTags                 = "tags"
	keyMovieLibrary         = "movie_library_id"
	keySeriesLibrary        = "series_library_id"
	keyAnimeLibrary         = "anime_library_id"
	keyMovieQualityProfile  = "movie_quality_profile_id"
	keySeriesQualityProfile = "series_quality_profile_id"
	keyAnimeQualityProfile  = "anime_profile_id"
)

// Modes.
const (
	modeDirect  = "direct"  // addTitle + search, like Radarr/Sonarr
	modeRequest = "request" // Scryer's own request queue
)

// optDefault is the select value for "Scryer default". It is not empty
// because Silo's route editor cannot show a select option whose value is empty.
const optDefault = "default"

// facetFields names the library and quality profile keys of one facet.
type facetFields struct {
	Facet       string
	LibraryKey  string
	ProfileKey  string
	DisplayName string
}

var allFacetFields = []facetFields{
	{scryer.FacetMovie, keyMovieLibrary, keyMovieQualityProfile, "movies"},
	{scryer.FacetSeries, keySeriesLibrary, keySeriesQualityProfile, "series"},
	{scryer.FacetAnime, keyAnimeLibrary, keyAnimeQualityProfile, "anime"},
}

func fieldsFor(facet string) facetFields {
	for _, f := range allFacetFields {
		if f.Facet == facet {
			return f
		}
	}
	return allFacetFields[0]
}

// Connection is the per-call Scryer connection: base URL + API key (host
// chrome) plus plugin_config fields.
type Connection struct {
	ID      string
	BaseURL string
	APIKey  string

	Mode          string
	AutoApprove   bool
	Handles4K     bool
	SearchOnAdd   bool
	AnimeRouting  bool
	SeriesMonitor string
	Tags          []string

	Libraries map[string]string // facet -> library id ("" = Scryer default)
	Profiles  map[string]string // facet -> quality profile id ("" = library default)
}

func str(m map[string]any, key string) string {
	if v, ok := m[key].(string); ok {
		return strings.TrimSpace(v)
	}
	return ""
}

func boolOr(m map[string]any, key string, def bool) bool {
	if v, ok := m[key].(bool); ok {
		return v
	}
	return def
}

func selection(v string) string {
	if strings.EqualFold(v, optDefault) {
		return ""
	}
	return v
}

func connectionFromRouter(c *pluginv1.RouterConnection) Connection {
	conn := Connection{
		ID:           c.GetId(),
		BaseURL:      c.GetBaseUrl(),
		APIKey:       c.GetApiKey(),
		Mode:         modeDirect,
		AutoApprove:  true,
		SearchOnAdd:  true,
		AnimeRouting: true,
		Libraries:    map[string]string{},
		Profiles:     map[string]string{},
	}
	m := map[string]any{}
	if cfg := c.GetConfig(); cfg != nil {
		m = cfg.AsMap()
	}
	if str(m, keyMode) == modeRequest {
		conn.Mode = modeRequest
	}
	conn.AutoApprove = boolOr(m, keyAutoApprove, true)
	// "handles_4k" is what plugin 0.1.0 saved before the key became is_4k,
	// the name Silo itself reads and sets per routed tier.
	conn.Handles4K = boolOr(m, keyHandles4K, boolOr(m, "handles_4k", false))
	conn.SearchOnAdd = boolOr(m, keySearchOnAdd, true)
	conn.AnimeRouting = boolOr(m, keyAnimeRouting, true)
	conn.SeriesMonitor = selection(str(m, keySeriesMonitor))
	for _, t := range strings.Split(str(m, keyTags), ",") {
		if t = strings.TrimSpace(t); t != "" {
			conn.Tags = append(conn.Tags, t)
		}
	}
	for _, f := range allFacetFields {
		conn.Libraries[f.Facet] = selection(str(m, f.LibraryKey))
		conn.Profiles[f.Facet] = selection(str(m, f.ProfileKey))
	}
	return conn
}

// seriesMonitorTypes are the MonitorTypeValue choices offered for series.
var seriesMonitorTypes = map[string]bool{
	"ALL_EPISODES":                true,
	"FUTURE_EPISODES":             true,
	"MISSING_AND_FUTURE_EPISODES": true,
}

func validateStatic(conn Connection) map[string]string {
	errs := map[string]string{}
	if conn.SeriesMonitor != "" && !seriesMonitorTypes[conn.SeriesMonitor] {
		errs[keySeriesMonitor] = fmt.Sprintf("%q is not a supported monitor type", conn.SeriesMonitor)
	}
	return errs
}
