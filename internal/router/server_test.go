package router

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/types/known/structpb"
)

// stub is a fake Scryer GraphQL endpoint. Each handler is keyed by the root
// field the operation calls.
type stub struct {
	mu    sync.Mutex
	calls []call
	reply map[string]string // root field -> JSON for data.<field>
}

type call struct {
	Field string
	Vars  map[string]any
	Auth  string
}

var roots = []string{"addTitle", "setTitleMonitored", "triggerAcquisitionSearch", "submitMediaRequest",
	"approveMediaRequest", "mediaRequests", "titlesByExternalIds", "title(", "libraries", "qualityProfileSettings", "me"}

func (s *stub) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/graphql" {
			http.NotFound(w, r)
			return
		}
		var body struct {
			Query     string         `json:"query"`
			Variables map[string]any `json:"variables"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		// Operation bodies start after the first "{"; match the first root.
		q := body.Query[strings.Index(body.Query, "{"):]
		field := ""
		for _, f := range roots {
			if strings.Contains(q, f) {
				field = strings.TrimSuffix(f, "(")
				break
			}
		}
		s.mu.Lock()
		s.calls = append(s.calls, call{Field: field, Vars: body.Variables, Auth: r.Header.Get("Authorization")})
		reply, ok := s.reply[field]
		s.mu.Unlock()
		if !ok {
			t.Errorf("unexpected operation %q", body.Query)
			_, _ = w.Write([]byte(`{"errors":[{"message":"unexpected"}]}`))
			return
		}
		if field == "me" || field == "libraries" && strings.Contains(q, "qualityProfileSettings") {
			_, _ = w.Write([]byte(`{"data":` + reply + `}`))
			return
		}
		if strings.HasPrefix(reply, `{"errors"`) {
			_, _ = w.Write([]byte(reply))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"` + field + `":` + reply + `}}`))
	})
}

func (s *stub) fields() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, c := range s.calls {
		out = append(out, c.Field)
	}
	return out
}

func (s *stub) find(field string) *call {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.calls {
		if s.calls[i].Field == field {
			return &s.calls[i]
		}
	}
	return nil
}

const libsJSON = `[
 {"id":"movie_default_library","facet":"MOVIE","name":"Movies","isDefault":true,"qualityProfileId":"wizard-MOVIE","requestQualityProfileDefaultId":"wizard-MOVIE"},
 {"id":"fr","facet":"MOVIE","name":"Movies FR","isDefault":false,"qualityProfileId":"wizard-MOVIE","requestQualityProfileDefaultId":"wizard-MOVIE"},
 {"id":"series_default_library","facet":"SERIES","name":"Series","isDefault":true,"qualityProfileId":"wizard-SERIES","requestQualityProfileDefaultId":"wizard-SERIES"},
 {"id":"anime_default_library","facet":"ANIME","name":"Anime","isDefault":true,"qualityProfileId":"wizard-ANIME","requestQualityProfileDefaultId":"wizard-ANIME"}]`

func conn(t *testing.T, url string, cfg map[string]any) *pluginv1.RouterConnection {
	t.Helper()
	st, err := structpb.NewStruct(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return &pluginv1.RouterConnection{Id: "c1", BaseUrl: url, ApiKey: "secret", Config: st}
}

func newServer() *Server {
	return &Server{now: func() time.Time { return time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC) }}
}

func TestFulfillDirectMovie(t *testing.T) {
	s := &stub{reply: map[string]string{
		"libraries":                libsJSON,
		"addTitle":                 `{"reusedExistingTitle":false,"title":{"id":"t1","facet":"MOVIE","monitored":true,"mediaFiles":[],"downloadQueueItems":[]}}`,
		"triggerAcquisitionSearch": `{"id":"j1","state":"RUNNING"}`,
	}}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()

	resp, err := newServer().Fulfill(context.Background(), &pluginv1.FulfillRequest{
		Request:     &pluginv1.RequestDescriptor{MediaType: "movie", Title: "Dune", Year: 2021, ExternalIds: map[string]string{"tmdb": "438631", "imdb": "tt1160419"}},
		Qualities:   []*pluginv1.RequestedQuality{{Id: "1080p"}, {Id: "2160p", Is4K: true}},
		Connections: []*pluginv1.RouterConnection{conn(t, srv.URL, map[string]any{"movie_library_id": "fr", "movie_quality_profile_id": "default", "tags": "silo, req"})},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(resp.GetTargets()) != 1 {
		t.Fatalf("want 1 target (non-4K connection), got %v msg=%q", resp.GetTargets(), resp.GetMessage())
	}
	tg := resp.GetTargets()[0]
	if tg.GetWording().GetLabel() != "Searching" {
		t.Fatalf("wording %+v", tg.GetWording())
	}
	if tg.GetStatus() != "queued" || tg.GetExternalId() != "title:t1" || tg.GetQuality() != "1080p" {
		t.Fatalf("bad target %+v", tg)
	}
	add := s.find("addTitle")
	in := add.Vars["input"].(map[string]any)
	if in["facet"] != "MOVIE" || in["libraryId"] != "fr" || in["tmdbId"] != float64(438631) || in["imdbId"] != "tt1160419" || in["monitored"] != true || in["name"] != "Dune" {
		t.Fatalf("bad addTitle input %+v", in)
	}
	if tags := in["tags"].([]any); len(tags) != 2 || tags[1] != "req" {
		t.Fatalf("tags %+v", in["tags"])
	}
	if _, ok := in["options"]; ok {
		t.Fatalf("movie with default profile must not send options: %+v", in)
	}
	if add.Auth != "Bearer secret" {
		t.Fatalf("auth header %q", add.Auth)
	}
	if got := strings.Join(s.fields(), ","); got != "libraries,addTitle,triggerAcquisitionSearch" {
		t.Fatalf("calls %s", got)
	}
}

func TestFulfillDirectReusedUnmonitoredAnime(t *testing.T) {
	s := &stub{reply: map[string]string{
		"libraries":                libsJSON,
		"addTitle":                 `{"reusedExistingTitle":true,"title":{"id":"t2","facet":"ANIME","monitored":false,"episodesOwned":3,"episodesMonitored":0,"episodesTotal":12,"mediaFiles":[],"downloadQueueItems":[]}}`,
		"setTitleMonitored":        `{"id":"t2","monitored":true}`,
		"triggerAcquisitionSearch": `{"id":"j1","state":"RUNNING"}`,
	}}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()

	resp, _ := newServer().Fulfill(context.Background(), &pluginv1.FulfillRequest{
		Request:     &pluginv1.RequestDescriptor{MediaType: "series", Title: "Frieren", IsAnime: true, ExternalIds: map[string]string{"tvdb": "424536", "tmdb": "209867"}},
		Qualities:   []*pluginv1.RequestedQuality{{Id: "1080p"}},
		Connections: []*pluginv1.RouterConnection{conn(t, srv.URL, map[string]any{"anime_profile_id": "wizard-ANIME"})},
	})
	tg := resp.GetTargets()[0]
	if tg.GetStatus() != "queued" || tg.GetExternalId() != "title:t2" || tg.GetMessage() != "already in Scryer" {
		t.Fatalf("bad target %+v", tg)
	}
	in := s.find("addTitle").Vars["input"].(map[string]any)
	opts := in["options"].(map[string]any)
	if in["facet"] != "ANIME" || in["libraryId"] != "anime_default_library" || in["tvdbId"] != "424536" || opts["qualityProfileId"] != "wizard-ANIME" || opts["monitorType"] != "ALL_EPISODES" {
		t.Fatalf("bad addTitle input %+v", in)
	}
	if s.find("setTitleMonitored") == nil {
		t.Fatalf("reused unmonitored title must be monitored")
	}
}

func TestFulfillNoIDs(t *testing.T) {
	resp, _ := newServer().Fulfill(context.Background(), &pluginv1.FulfillRequest{
		Request:   &pluginv1.RequestDescriptor{MediaType: "movie", Title: "X"},
		Qualities: []*pluginv1.RequestedQuality{{Id: "1080p"}},
	})
	if len(resp.GetTargets()) != 0 || !strings.Contains(resp.GetMessage(), "TMDB") {
		t.Fatalf("got %+v", resp)
	}
}

func TestFulfillWrongLibraryFacet(t *testing.T) {
	s := &stub{reply: map[string]string{"libraries": libsJSON}}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()
	resp, _ := newServer().Fulfill(context.Background(), &pluginv1.FulfillRequest{
		Request:     &pluginv1.RequestDescriptor{MediaType: "series", Title: "X", ExternalIds: map[string]string{"tvdb": "1"}},
		Qualities:   []*pluginv1.RequestedQuality{{Id: "1080p"}},
		Connections: []*pluginv1.RouterConnection{conn(t, srv.URL, map[string]any{"series_library_id": "fr"})},
	})
	tg := resp.GetTargets()[0]
	if tg.GetStatus() != "failed" || !strings.Contains(tg.GetMessage(), "not series") {
		t.Fatalf("bad target %+v", tg)
	}
}

func TestFulfillRequestModeAutoApprove(t *testing.T) {
	s := &stub{reply: map[string]string{
		"libraries":           libsJSON,
		"submitMediaRequest":  `{"requestId":"r9"}`,
		"approveMediaRequest": `{"titleId":"t9","searchError":null,"claimError":null}`,
	}}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()
	resp, _ := newServer().Fulfill(context.Background(), &pluginv1.FulfillRequest{
		Request:     &pluginv1.RequestDescriptor{MediaType: "movie", Title: "Dune", ExternalIds: map[string]string{"tmdb": "438631"}},
		Qualities:   []*pluginv1.RequestedQuality{{Id: "1080p"}},
		Connections: []*pluginv1.RouterConnection{conn(t, srv.URL, map[string]any{"mode": "request"})},
	})
	tg := resp.GetTargets()[0]
	if tg.GetExternalId() != "title:t9" || tg.GetStatus() != "queued" {
		t.Fatalf("bad target %+v", tg)
	}
	in := s.find("submitMediaRequest").Vars["input"].(map[string]any)
	ids := in["externalIds"].([]any)
	if in["libraryId"] != "movie_default_library" || in["requestedQualityProfileId"] != "wizard-MOVIE" || len(ids) != 1 || ids[0].(map[string]any)["source"] != "tmdb" {
		t.Fatalf("bad submit input %+v", in)
	}
	ap := s.find("approveMediaRequest").Vars["input"].(map[string]any)
	if ap["requestId"] != "r9" || ap["qualityProfileId"] != "wizard-MOVIE" {
		t.Fatalf("bad approve input %+v", ap)
	}
}

func TestFulfillRequestModePending(t *testing.T) {
	s := &stub{reply: map[string]string{"libraries": libsJSON, "submitMediaRequest": `{"requestId":"r9"}`}}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()
	resp, _ := newServer().Fulfill(context.Background(), &pluginv1.FulfillRequest{
		Request:     &pluginv1.RequestDescriptor{MediaType: "movie", Title: "Dune", ExternalIds: map[string]string{"tmdb": "438631"}},
		Qualities:   []*pluginv1.RequestedQuality{{Id: "1080p"}},
		Connections: []*pluginv1.RouterConnection{conn(t, srv.URL, map[string]any{"mode": "request", "auto_approve": false})},
	})
	if tg := resp.GetTargets()[0]; tg.GetExternalId() != "request:r9" || tg.GetStatus() != "queued" {
		t.Fatalf("bad target %+v", tg)
	}
}

func TestCheckStatus(t *testing.T) {
	s := &stub{reply: map[string]string{
		"title": `{"id":"t1","facet":"MOVIE","monitored":true,"mediaFiles":[],"downloadQueueItems":[
			{"id":"q1","state":"DOWNLOADING","displayState":"DOWNLOADING","progressPercent":25,"sizeBytes":4000,"remainingSeconds":600}]}`,
		"mediaRequests": `[{"id":"r1","status":"PENDING","facet":"MOVIE"},{"id":"r2","status":"REJECTED","facet":"MOVIE"}]`,
	}}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()
	resp, _ := newServer().CheckStatus(context.Background(), &pluginv1.CheckStatusRequest{
		Targets: []*pluginv1.TargetRef{
			{Quality: "1080p", ConnectionId: "c1", ExternalId: "title:t1"},
			{Quality: "1080p", ConnectionId: "c1", ExternalId: "request:r1"},
			{Quality: "1080p", ConnectionId: "c1", ExternalId: "request:r2"},
			{Quality: "1080p", ConnectionId: "c1", ExternalId: "request:r3"},
			{Quality: "1080p", ConnectionId: "other", ExternalId: "title:t1"},
		},
		Connections: []*pluginv1.RouterConnection{conn(t, srv.URL, nil)},
	})
	st := resp.GetStatuses()
	if len(st) != 4 {
		t.Fatalf("want 4 statuses, got %d", len(st))
	}
	p := st[0].GetProgress()
	if st[0].GetStatus() != "downloading" || p.GetPhase() != "downloading" || p.GetBytesTotal() != 4000 || p.GetBytesLeft() != 3000 || p.GetDownloads() != 1 ||
		!p.GetEstimatedCompletion().AsTime().Equal(time.Date(2026, 11, 28, 12, 10, 0, 0, time.UTC)) {
		t.Fatalf("bad title status %+v", st[0])
	}
	if st[0].GetWording() != nil {
		t.Fatalf("plain download keeps Silo's words: %+v", st[0].GetWording())
	}
	if st[1].GetWording().GetLabel() != "Awaiting approval" || st[2].GetWording() != nil {
		t.Fatalf("request wording %v / %v", st[1].GetWording(), st[2].GetWording())
	}
	if st[1].GetStatus() != "queued" || st[2].GetStatus() != "failed" || st[3].GetStatus() != "failed" {
		t.Fatalf("bad request statuses %v / %v / %v", st[1], st[2], st[3])
	}
}

func TestTestConnection(t *testing.T) {
	s := &stub{reply: map[string]string{
		"me":                     `{"me":{"id":"u1","username":"admin"},"scryerVersion":"0.23.1"}`,
		"libraries":              libsJSON,
		"qualityProfileSettings": `{"profiles":[{"id":"wizard-MOVIE","name":"Movies (1080P)"}]}`,
	}}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()
	ok, _ := newServer().TestConnection(context.Background(), &pluginv1.TestConnectionRequest{Connection: conn(t, srv.URL, nil)})
	if !ok.GetOk() || !strings.Contains(ok.GetMessage(), "0.23.1") {
		t.Fatalf("want ok, got %+v", ok)
	}
	bad, _ := newServer().TestConnection(context.Background(), &pluginv1.TestConnectionRequest{Connection: conn(t, srv.URL, map[string]any{"movie_quality_profile_id": "nope", "anime_library_id": "fr"})})
	if bad.GetOk() || !strings.Contains(bad.GetMessage(), "nope") || !strings.Contains(bad.GetMessage(), "not anime") {
		t.Fatalf("want field errors, got %+v", bad)
	}
}

func TestTestConnectionRejectedKey(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"data":{"me":null},"errors":[{"message":"authentication required","extensions":{"code":"AUTHENTICATION_REQUIRED"}}]}`))
	}))
	defer srv.Close()
	resp, _ := newServer().TestConnection(context.Background(), &pluginv1.TestConnectionRequest{Connection: conn(t, srv.URL, nil)})
	if resp.GetOk() || !strings.Contains(resp.GetMessage(), "refused the API key") {
		t.Fatalf("got %+v", resp)
	}
}

func TestListConfigOptions(t *testing.T) {
	s := &stub{reply: map[string]string{
		"libraries":              libsJSON,
		"qualityProfileSettings": `{"profiles":[{"id":"wizard-MOVIE","name":"Movies (1080P)"}]}`,
	}}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()
	resp, _ := newServer().ListConfigOptions(context.Background(), &pluginv1.ListConfigOptionsRequest{Connection: conn(t, srv.URL, nil)})
	movies := resp.GetOptionsByField()["movie_library_id"].GetOptions()
	if len(movies) != 3 || movies[0].GetValue() != "default" || movies[0].GetLabel() != "Scryer default (Movies)" || movies[2].GetValue() != "fr" {
		t.Fatalf("movie libraries %v", movies)
	}
	if p := resp.GetOptionsByField()["series_quality_profile_id"].GetOptions(); len(p) != 2 {
		t.Fatalf("profiles %v", p)
	}
}

// Silo's advanced routing sends one tier per connection and sets is_4k to
// match it; a route override picks the library.
func TestFulfillRouted4KWithLibraryOverride(t *testing.T) {
	s := &stub{reply: map[string]string{
		"libraries":                libsJSON,
		"addTitle":                 `{"reusedExistingTitle":false,"title":{"id":"t4","facet":"MOVIE","monitored":true}}`,
		"triggerAcquisitionSearch": `{"id":"j","state":"RUNNING"}`,
	}}
	srv := httptest.NewServer(s.handler(t))
	defer srv.Close()
	resp, _ := newServer().Fulfill(context.Background(), &pluginv1.FulfillRequest{
		Request:     &pluginv1.RequestDescriptor{MediaType: "movie", Title: "Amélie", ExternalIds: map[string]string{"tmdb": "194"}},
		Qualities:   []*pluginv1.RequestedQuality{{Id: "2160p", Is4K: true}},
		Connections: []*pluginv1.RouterConnection{conn(t, srv.URL, map[string]any{"is_4k": true, "is_default_4k": true, "movie_library_id": "fr"})},
	})
	if len(resp.GetTargets()) != 1 || resp.GetTargets()[0].GetQuality() != "2160p" {
		t.Fatalf("got %+v", resp)
	}
	if lib := s.find("addTitle").Vars["input"].(map[string]any)["libraryId"]; lib != "fr" {
		t.Fatalf("library %v", lib)
	}
}

// A connection saved by plugin 0.1.0 carries handles_4k instead of is_4k.
func TestLegacyHandles4KKey(t *testing.T) {
	if c := connectionFromRouter(conn(t, "x", map[string]any{"handles_4k": true})); !c.Handles4K {
		t.Fatalf("legacy handles_4k ignored")
	}
	if c := connectionFromRouter(conn(t, "x", map[string]any{"handles_4k": true, "is_4k": false})); c.Handles4K {
		t.Fatalf("is_4k must win over the legacy key")
	}
}
