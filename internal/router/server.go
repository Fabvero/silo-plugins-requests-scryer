// Package router implements the request_router.v1 RPCs over a Scryer
// backend. The Server holds no state and stores no credentials; every call
// carries its own connections.
package router

import (
	"context"
	"errors"
	"fmt"
	"log"
	"strconv"
	"strings"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/Fabvero/silo-plugins-requests-scryer/internal/scryer"
)

// Server implements the request_router.v1 RPCs. It is stateless.
type Server struct {
	pluginv1.UnimplementedRequestRouterServer
	now func() time.Time
}

// New returns a ready-to-serve request router.
func New() *Server { return &Server{now: time.Now} }

// External id prefixes: a target points either at a Scryer title or, while
// it waits for approval, at a Scryer media request.
const (
	prefixTitle   = "title:"
	prefixRequest = "request:"
)

// item is the Silo request translated to Scryer's identifiers.
type item struct {
	Name    string
	Year    *int
	IsAnime bool
	Series  bool
	TMDBID  *int
	TVDBID  string
	IMDBID  string
}

func itemFromDescriptor(d *pluginv1.RequestDescriptor) (item, error) {
	it := item{
		Name:    strings.TrimSpace(d.GetTitle()),
		IsAnime: d.GetIsAnime(),
		Series:  d.GetMediaType() == "series",
	}
	if y := int(d.GetYear()); y > 0 {
		it.Year = &y
	}
	ids := d.GetExternalIds()
	if n, err := strconv.Atoi(strings.TrimSpace(ids["tmdb"])); err == nil && n > 0 {
		it.TMDBID = &n
	}
	if v := strings.TrimSpace(ids["tvdb"]); v != "" && v != "0" {
		it.TVDBID = v
	}
	if v := strings.TrimSpace(ids["imdb"]); strings.HasPrefix(v, "tt") {
		it.IMDBID = v
	}
	if it.TMDBID == nil && it.TVDBID == "" && it.IMDBID == "" {
		return it, errors.New("request has no TMDB, TVDB or IMDb id; Scryer needs one to identify the title")
	}
	if it.Name == "" {
		it.Name = "Unknown title"
	}
	return it, nil
}

// externalIDs lists the request's ids in Scryer's ExternalIdInput form.
func (it item) externalIDs() []scryer.ExternalID {
	kind := "movie"
	if it.Series {
		kind = "series"
	}
	var out []scryer.ExternalID
	if it.TMDBID != nil {
		out = append(out, scryer.ExternalID{Source: "tmdb", Kind: kind, Value: strconv.Itoa(*it.TMDBID)})
	}
	if it.TVDBID != "" {
		out = append(out, scryer.ExternalID{Source: "tvdb", Kind: kind, Value: it.TVDBID})
	}
	if it.IMDBID != "" {
		out = append(out, scryer.ExternalID{Source: "imdb", Kind: kind, Value: it.IMDBID})
	}
	return out
}

// resolveLibrary picks the facet and library a request goes to. Anime series
// go to the ANIME facet when anime routing is on and Scryer has an anime
// library; otherwise they are plain series.
func resolveLibrary(libs []scryer.Library, conn Connection, it item) (string, *scryer.Library, error) {
	facet := scryer.FacetMovie
	if it.Series {
		facet = scryer.FacetSeries
		if it.IsAnime && conn.AnimeRouting {
			if conn.Libraries[scryer.FacetAnime] != "" || scryer.DefaultLibrary(libs, scryer.FacetAnime) != nil {
				facet = scryer.FacetAnime
			}
		}
	}
	f := fieldsFor(facet)
	if id := conn.Libraries[facet]; id != "" {
		lib := scryer.LibraryByID(libs, id)
		if lib == nil {
			return facet, nil, fmt.Errorf("%s: Scryer has no library with id %q", f.LibraryKey, id)
		}
		if !strings.EqualFold(lib.Facet, facet) {
			return facet, nil, fmt.Errorf("%s: library %q holds %s, not %s", f.LibraryKey, lib.Name, strings.ToLower(lib.Facet), f.DisplayName)
		}
		return facet, lib, nil
	}
	lib := scryer.DefaultLibrary(libs, facet)
	if lib == nil {
		return facet, nil, fmt.Errorf("Scryer has no %s library", f.DisplayName)
	}
	return facet, lib, nil
}

// outcome is the result of fulfilling one request on one connection; every
// matching quality shares it, since Scryer keeps one title per library.
type outcome struct {
	ExternalID     string
	Status         string
	ExternalStatus string
	Message        string
	Wording        *scryer.Wording
}

func failed(err error) outcome {
	return outcome{Status: scryer.StatusFailed, Message: err.Error()}
}

// Fulfill adds the title to (or requests it from) each connection whose tier
// matches a requested quality. One failing connection never aborts the others.
func (s *Server) Fulfill(ctx context.Context, req *pluginv1.FulfillRequest) (*pluginv1.FulfillResponse, error) {
	it, err := itemFromDescriptor(req.GetRequest())
	if err != nil {
		return &pluginv1.FulfillResponse{Message: err.Error()}, nil
	}

	var targets []*pluginv1.FulfillmentTarget
	for _, c := range req.GetConnections() {
		conn := connectionFromRouter(c)
		var qualities []*pluginv1.RequestedQuality
		for _, q := range req.GetQualities() {
			if q.GetIs4K() == conn.Handles4K {
				qualities = append(qualities, q)
			}
		}
		if len(qualities) == 0 {
			continue
		}
		out := s.fulfillConnection(ctx, scryer.New(conn.BaseURL, conn.APIKey, nil), conn, it)
		for _, q := range qualities {
			targets = append(targets, &pluginv1.FulfillmentTarget{
				Quality:        q.GetId(),
				ConnectionId:   conn.ID,
				ExternalId:     out.ExternalID,
				ExternalStatus: out.ExternalStatus,
				Status:         out.Status,
				Message:        out.Message,
				Wording:        wording(out.Status, out.Wording),
			})
		}
	}
	if len(targets) == 0 {
		return &pluginv1.FulfillResponse{Message: "no Scryer connection handles the requested quality (a 4K connection takes only 4K qualities, any other only non-4K ones)"}, nil
	}
	return &pluginv1.FulfillResponse{Targets: targets}, nil
}

func (s *Server) fulfillConnection(ctx context.Context, client *scryer.Client, conn Connection, it item) outcome {
	libs, err := scryer.Libraries(ctx, client)
	if err != nil {
		return failed(err)
	}
	facet, lib, err := resolveLibrary(libs, conn, it)
	if err != nil {
		return failed(err)
	}
	if conn.Mode == modeRequest {
		return s.submitRequest(ctx, client, conn, it, facet, lib)
	}
	return s.addDirect(ctx, client, conn, it, facet, lib)
}

func monitorTypeFor(conn Connection, facet string) string {
	if facet == scryer.FacetMovie {
		return ""
	}
	if conn.SeriesMonitor != "" {
		return conn.SeriesMonitor
	}
	return "ALL_EPISODES"
}

// addDirect adds the title to the library, monitored, and starts a search:
// the Radarr/Sonarr way. Scryer reuses a title already in the library.
func (s *Server) addDirect(ctx context.Context, client *scryer.Client, conn Connection, it item, facet string, lib *scryer.Library) outcome {
	in := scryer.AddTitleInput{
		Name:      it.Name,
		Facet:     facet,
		LibraryID: lib.ID,
		Monitored: true,
		Tags:      conn.Tags,
		TMDBID:    it.TMDBID,
		TVDBID:    it.TVDBID,
		IMDBID:    it.IMDBID,
		Year:      it.Year,
	}
	opts := scryer.TitleOptions{QualityProfileID: conn.Profiles[facet], MonitorType: monitorTypeFor(conn, facet)}
	if opts != (scryer.TitleOptions{}) {
		in.Options = &opts
	}
	res, err := scryer.AddTitle(ctx, client, in)
	if err != nil {
		return failed(err)
	}
	title := res.Title
	out := outcome{ExternalID: prefixTitle + title.ID, Status: scryer.StatusQueued, Message: "added to Scryer"}
	if res.ReusedExistingTitle {
		out.Message = "already in Scryer"
		if !title.Monitored {
			if err := scryer.SetTitleMonitored(ctx, client, title.ID, true); err != nil {
				log.Printf("scryer: could not monitor title %s: %v", title.ID, err)
				out.Message = "already in Scryer, but it could not be set to monitored: " + err.Error()
			} else {
				title.Monitored = true
			}
		}
	}
	ev := scryer.EvaluateTitle(&title, s.now())
	out.ExternalStatus = ev.ExternalStatus
	out.Wording = ev.Wording
	if ev.Status != scryer.StatusCompleted && conn.SearchOnAdd {
		if err := scryer.TriggerSearch(ctx, client, title.ID); err != nil {
			log.Printf("scryer: search for title %s failed: %v", title.ID, err)
			out.Message += "; the search could not be started: " + err.Error()
		}
	}
	return out
}

// submitRequest files the request in Scryer's request queue and, when the
// connection auto-approves, approves it straight away.
func (s *Server) submitRequest(ctx context.Context, client *scryer.Client, conn Connection, it item, facet string, lib *scryer.Library) outcome {
	profile := conn.Profiles[facet]
	if profile == "" {
		profile = lib.RequestQualityProfileDefaultID
	}
	if profile == "" {
		profile = lib.QualityProfileID
	}
	monitor := monitorTypeFor(conn, facet)
	reqID, err := scryer.SubmitMediaRequest(ctx, client, scryer.SubmitMediaRequestInput{
		LibraryID:                 lib.ID,
		Facet:                     facet,
		Title:                     it.Name,
		ExternalIDs:               it.externalIDs(),
		Year:                      it.Year,
		RequestedQualityProfileID: profile,
		RequestedMonitorType:      monitor,
	})
	if err != nil {
		return failed(err)
	}
	pending := outcome{ExternalID: prefixRequest + reqID, Status: scryer.StatusQueued, ExternalStatus: "pending", Message: "awaiting approval in Scryer", Wording: scryer.WordingAwaitingApprove}
	if !conn.AutoApprove {
		return pending
	}

	ar, err := scryer.ApproveMediaRequest(ctx, client, reqID, profile, monitor)
	if err == nil && ar.TitleID != "" {
		out := outcome{ExternalID: prefixTitle + ar.TitleID, Status: scryer.StatusQueued, ExternalStatus: "approved", Message: "requested and approved in Scryer"}
		if ar.SearchError != "" {
			out.Message += "; search: " + ar.SearchError
		}
		return out
	}
	// Scryer's request rules may already have approved it, or the approval
	// failed: look the request up before giving up on auto-approval.
	if mr, ferr := scryer.FindMediaRequest(ctx, client, reqID, facet); ferr == nil && mr != nil && mr.CreatedTitleID != "" {
		return outcome{ExternalID: prefixTitle + mr.CreatedTitleID, Status: scryer.StatusQueued, ExternalStatus: "approved", Message: "requested in Scryer"}
	}
	if err != nil {
		pending.Message = "submitted to Scryer, but auto-approval failed: " + err.Error()
	}
	return pending
}

// CheckStatus maps each target's Scryer title (or request) back to Silo.
// Targets whose connection is missing, or whose probe errors, are skipped so
// one unreachable connection does not blank the whole response.
func (s *Server) CheckStatus(ctx context.Context, req *pluginv1.CheckStatusRequest) (*pluginv1.CheckStatusResponse, error) {
	clients := map[string]*scryer.Client{}
	for _, c := range req.GetConnections() {
		conn := connectionFromRouter(c)
		clients[conn.ID] = scryer.New(conn.BaseURL, conn.APIKey, nil)
	}
	titles := map[string]scryer.Evaluation{} // cache: several qualities share a title

	var statuses []*pluginv1.TargetStatus
	for _, tref := range req.GetTargets() {
		client, ok := clients[tref.GetConnectionId()]
		if !ok {
			continue
		}
		ev, ok := s.evaluateTarget(ctx, client, tref.GetConnectionId(), tref.GetExternalId(), titles)
		if !ok {
			continue
		}
		st := &pluginv1.TargetStatus{
			Quality:        tref.GetQuality(),
			ConnectionId:   tref.GetConnectionId(),
			Status:         ev.Status,
			ExternalStatus: ev.ExternalStatus,
			Message:        ev.Message,
			Wording:        wording(ev.Status, ev.Wording),
		}
		if ev.Status == scryer.StatusQueued || ev.Status == scryer.StatusDownloading {
			st.Progress = downloadProgress(ev.Progress)
		}
		statuses = append(statuses, st)
	}
	return &pluginv1.CheckStatusResponse{Statuses: statuses}, nil
}

// evaluateTarget returns ok=false on a transient error (retry next cycle).
func (s *Server) evaluateTarget(ctx context.Context, client *scryer.Client, connID, externalID string, cache map[string]scryer.Evaluation) (scryer.Evaluation, bool) {
	switch {
	case strings.HasPrefix(externalID, prefixTitle):
		return s.evaluateTitle(ctx, client, connID, strings.TrimPrefix(externalID, prefixTitle), cache)
	case strings.HasPrefix(externalID, prefixRequest):
		id := strings.TrimPrefix(externalID, prefixRequest)
		mr, err := scryer.FindMediaRequest(ctx, client, id, "")
		if err != nil {
			log.Printf("scryer: request %s lookup failed: %v", id, err)
			return scryer.Evaluation{}, false
		}
		if mr == nil {
			return scryer.Evaluation{Status: scryer.StatusFailed, ExternalStatus: "missing", Message: "request no longer present in Scryer"}, true
		}
		switch mr.Status {
		case scryer.RequestRejected:
			return scryer.Evaluation{Status: scryer.StatusFailed, ExternalStatus: "rejected", Message: "request rejected in Scryer"}, true
		case scryer.RequestCanceled:
			return scryer.Evaluation{Status: scryer.StatusFailed, ExternalStatus: "canceled", Message: "request canceled in Scryer"}, true
		case scryer.RequestApproved:
			if mr.CreatedTitleID != "" {
				return s.evaluateTitle(ctx, client, connID, mr.CreatedTitleID, cache)
			}
			return scryer.Evaluation{Status: scryer.StatusQueued, ExternalStatus: "approved"}, true
		default:
			return scryer.Evaluation{Status: scryer.StatusQueued, ExternalStatus: "pending", Message: "awaiting approval in Scryer", Wording: scryer.WordingAwaitingApprove}, true
		}
	default:
		return scryer.Evaluation{}, false
	}
}

func (s *Server) evaluateTitle(ctx context.Context, client *scryer.Client, connID, id string, cache map[string]scryer.Evaluation) (scryer.Evaluation, bool) {
	key := connID + "/" + id
	if ev, ok := cache[key]; ok {
		return ev, true
	}
	t, err := scryer.GetTitle(ctx, client, id)
	if err != nil {
		log.Printf("scryer: title %s lookup failed: %v", id, err)
		return scryer.Evaluation{}, false
	}
	ev := scryer.EvaluateTitle(t, s.now())
	cache[key] = ev
	return ev, true
}

// wording converts a requester-facing wording to the wire message. Silo
// accepts it only while the target is queued or downloading.
func wording(status string, w *scryer.Wording) *pluginv1.RequestStatusWording {
	if w == nil || (status != scryer.StatusQueued && status != scryer.StatusDownloading) {
		return nil
	}
	return &pluginv1.RequestStatusWording{Label: w.Label, Detail: w.Detail}
}

func downloadProgress(p *scryer.Progress) *pluginv1.DownloadProgress {
	if p == nil {
		return nil
	}
	out := &pluginv1.DownloadProgress{
		Phase:      p.Phase,
		BytesTotal: p.BytesTotal,
		BytesLeft:  p.BytesLeft,
		Downloads:  int32(p.Downloads),
	}
	if p.EstimatedCompletion != nil {
		out.EstimatedCompletion = timestamppb.New(*p.EstimatedCompletion)
	}
	return out
}

// TestConnection checks the URL and API key, then the configured libraries
// and quality profiles. Failure is Ok:false + message, never a gRPC error.
func (s *Server) TestConnection(ctx context.Context, req *pluginv1.TestConnectionRequest) (*pluginv1.TestConnectionResponse, error) {
	conn := connectionFromRouter(req.GetConnection())
	client := scryer.New(conn.BaseURL, conn.APIKey, nil)
	user, version, err := scryer.Me(ctx, client)
	if err != nil {
		if scryer.IsAuthError(err) {
			return &pluginv1.TestConnectionResponse{Ok: false, Message: "Scryer refused the API key: " + err.Error()}, nil
		}
		return &pluginv1.TestConnectionResponse{Ok: false, Message: err.Error()}, nil
	}
	fieldErrs := validateStatic(conn)
	remote, err := remoteFieldErrors(ctx, client, conn)
	if err != nil {
		return &pluginv1.TestConnectionResponse{Ok: false, Message: "connected, but could not read Scryer's libraries and quality profiles: " + err.Error()}, nil
	}
	for k, v := range remote {
		fieldErrs[k] = v
	}
	if msgs := sortedMessages(fieldErrs); len(msgs) > 0 {
		return &pluginv1.TestConnectionResponse{Ok: false, Message: strings.Join(msgs, "; ")}, nil
	}
	return &pluginv1.TestConnectionResponse{Ok: true, Message: fmt.Sprintf("connected to Scryer %s as %s", version, user.Username)}, nil
}

// ListConfigOptions fills the library and quality profile selects from
// Scryer. A Scryer that cannot be reached gets no options, and the form falls
// back to each field's static "Scryer default" option.
func (s *Server) ListConfigOptions(ctx context.Context, req *pluginv1.ListConfigOptionsRequest) (*pluginv1.ListConfigOptionsResponse, error) {
	conn := connectionFromRouter(req.GetConnection())
	if strings.TrimSpace(conn.BaseURL) == "" {
		return &pluginv1.ListConfigOptionsResponse{}, nil
	}
	ctx, cancel := lookupContext(ctx)
	defer cancel()
	client := scryer.New(conn.BaseURL, conn.APIKey, nil)
	out := map[string]*pluginv1.ConfigOptionList{}

	if libs, err := scryer.Libraries(ctx, client); err == nil {
		for _, f := range allFacetFields {
			def := "Scryer default"
			var opts []*pluginv1.ConfigOption
			for _, l := range libs {
				if !strings.EqualFold(l.Facet, f.Facet) {
					continue
				}
				if l.IsDefault {
					def = fmt.Sprintf("Scryer default (%s)", l.Name)
				}
				opts = append(opts, &pluginv1.ConfigOption{Value: l.ID, Label: l.Name})
			}
			out[f.LibraryKey] = &pluginv1.ConfigOptionList{Options: append([]*pluginv1.ConfigOption{{Value: optDefault, Label: def}}, opts...)}
		}
	}
	if profiles, err := scryer.QualityProfiles(ctx, client); err == nil {
		for _, f := range allFacetFields {
			opts := []*pluginv1.ConfigOption{{Value: optDefault, Label: "Library default"}}
			for _, p := range profiles {
				opts = append(opts, &pluginv1.ConfigOption{Value: p.ID, Label: p.Name})
			}
			out[f.ProfileKey] = &pluginv1.ConfigOptionList{Options: opts}
		}
	}
	return &pluginv1.ListConfigOptionsResponse{OptionsByField: out}, nil
}

// Validate checks the config at save time. An unreachable Scryer does not
// block the save; Fulfill and TestConnection check again.
func (s *Server) Validate(ctx context.Context, req *pluginv1.ValidateRequest) (*pluginv1.ValidateResponse, error) {
	conn := connectionFromRouter(req.GetConnection())
	fieldErrs := validateStatic(conn)
	if strings.TrimSpace(conn.BaseURL) != "" {
		ctx, cancel := lookupContext(ctx)
		defer cancel()
		if remote, err := remoteFieldErrors(ctx, scryer.New(conn.BaseURL, conn.APIKey, nil), conn); err == nil {
			for k, v := range remote {
				fieldErrs[k] = v
			}
		}
	}
	if len(fieldErrs) == 0 {
		return &pluginv1.ValidateResponse{}, nil
	}
	return &pluginv1.ValidateResponse{FieldErrors: fieldErrs}, nil
}

// remoteFieldErrors checks configured libraries and profiles against Scryer.
func remoteFieldErrors(ctx context.Context, client *scryer.Client, conn Connection) (map[string]string, error) {
	errs := map[string]string{}
	libs, err := scryer.Libraries(ctx, client)
	if err != nil {
		return nil, err
	}
	profiles, err := scryer.QualityProfiles(ctx, client)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	for _, p := range profiles {
		known[p.ID] = true
	}
	for _, f := range allFacetFields {
		if id := conn.Libraries[f.Facet]; id != "" {
			lib := scryer.LibraryByID(libs, id)
			switch {
			case lib == nil:
				errs[f.LibraryKey] = fmt.Sprintf("Scryer has no library with id %q", id)
			case !strings.EqualFold(lib.Facet, f.Facet):
				errs[f.LibraryKey] = fmt.Sprintf("library %q holds %s, not %s", lib.Name, strings.ToLower(lib.Facet), f.DisplayName)
			}
		}
		if id := conn.Profiles[f.Facet]; id != "" && !known[id] {
			errs[f.ProfileKey] = fmt.Sprintf("Scryer has no quality profile with id %q", id)
		}
	}
	return errs, nil
}

var fieldOrder = []string{
	keySeriesMonitor,
	keyMovieLibrary, keySeriesLibrary, keyAnimeLibrary,
	keyMovieQualityProfile, keySeriesQualityProfile, keyAnimeQualityProfile,
}

func sortedMessages(fieldErrs map[string]string) []string {
	var out []string
	for _, k := range fieldOrder {
		if m, ok := fieldErrs[k]; ok {
			out = append(out, m)
		}
	}
	return out
}

// lookupContext bounds optional lookups so an unreachable Scryer cannot use
// up the host's RPC deadline. Half the remaining time is kept for the reply.
func lookupContext(ctx context.Context) (context.Context, context.CancelFunc) {
	budget := 10 * time.Second
	if deadline, ok := ctx.Deadline(); ok {
		budget = min(budget, time.Until(deadline)/2)
	}
	return context.WithTimeout(ctx, budget)
}
