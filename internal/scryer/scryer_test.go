package scryer

import (
	"testing"
	"time"
)

func TestEndpoint(t *testing.T) {
	for in, want := range map[string]string{
		"mm.example.net":                 "https://mm.example.net/graphql",
		"http://10.0.0.2:8080/":          "http://10.0.0.2:8080/graphql",
		"https://mm.example.net/graphql": "https://mm.example.net/graphql",
		"https://example.net/scryer/":    "https://example.net/scryer/graphql",
		"":                               "",
	} {
		if got := Endpoint(in); got != want {
			t.Errorf("Endpoint(%q) = %q, want %q", in, got, want)
		}
	}
}

func ip(n int) *int { return &n }

func TestEvaluateTitle(t *testing.T) {
	now := time.Now()
	cases := []struct {
		name   string
		title  *Title
		status string
		ext    string
	}{
		{"missing", nil, StatusFailed, "missing"},
		{"movie with file", &Title{Facet: FacetMovie, Monitored: true, MediaFiles: []MediaFile{{ID: "f"}}}, StatusCompleted, "available"},
		{"movie wanted", &Title{Facet: FacetMovie, Monitored: true}, StatusQueued, "wanted"},
		{"movie unmonitored", &Title{Facet: FacetMovie}, StatusQueued, "unmonitored"},
		{"series complete", &Title{Facet: FacetSeries, Monitored: true, EpisodesOwned: ip(8), EpisodesMonitored: ip(8), EpisodesTotal: ip(10)}, StatusCompleted, "available"},
		{"series none monitored uses total", &Title{Facet: FacetSeries, Monitored: true, EpisodesOwned: ip(8), EpisodesMonitored: ip(0), EpisodesTotal: ip(8)}, StatusCompleted, "available"},
		{"series partial", &Title{Facet: FacetSeries, Monitored: true, EpisodesOwned: ip(3), EpisodesMonitored: ip(8)}, StatusDownloading, "partial"},
		{"queued download", &Title{Facet: FacetMovie, Monitored: true, DownloadQueueItems: []QueueItem{{DisplayState: "QUEUED"}}}, StatusQueued, PhaseQueued},
		{"import blocked wins", &Title{Facet: FacetMovie, Monitored: true, DownloadQueueItems: []QueueItem{{DisplayState: "DOWNLOADING"}, {DisplayState: "IMPORT_BLOCKED", AttentionReason: "no match"}}}, StatusDownloading, PhaseImportBlocked},
		{"finished download ignored", &Title{Facet: FacetMovie, Monitored: true, DownloadQueueItems: []QueueItem{{DisplayState: "IMPORTED_SEEDING"}}}, StatusQueued, "wanted"},
	}
	for _, c := range cases {
		ev := EvaluateTitle(c.title, now)
		if ev.Status != c.status || ev.ExternalStatus != c.ext {
			t.Errorf("%s: got %s/%s want %s/%s", c.name, ev.Status, ev.ExternalStatus, c.status, c.ext)
		}
	}
}

func TestWordingNotOutYet(t *testing.T) {
	ti := &Title{Facet: FacetMovie, Monitored: true, MovieAvailability: &Availability{Status: "waiting", EffectiveDate: "2027-03-13", Estimated: true}}
	ev := EvaluateTitle(ti, time.Now())
	if ev.Status != StatusQueued || ev.ExternalStatus != "not_released" || ev.Wording == nil ||
		ev.Wording.Label != "Not out yet" || ev.Wording.Detail != "Scryer grabs it once it's out, expected around March 13, 2027." {
		t.Fatalf("got %+v %+v", ev, ev.Wording)
	}
	if ev := EvaluateTitle(&Title{Facet: FacetMovie, Monitored: true, MovieAvailability: &Availability{Status: "available"}}, time.Now()); ev.Wording != WordingSearching {
		t.Fatalf("released movie: %+v", ev.Wording)
	}
	if ev := EvaluateTitle(&Title{Facet: FacetMovie, MediaFiles: []MediaFile{{ID: "f"}}}, time.Now()); ev.Wording != nil {
		t.Fatalf("completed title must carry no wording: %+v", ev.Wording)
	}
}

// Silo drops wording over 24 (label) or 140 (detail) characters.
func TestWordingLimits(t *testing.T) {
	all := []*Wording{WordingSearching, WordingNotMonitored, WordingPartial, WordingNeedsAttention, WordingAwaitingApprove,
		notOutYet(nil), notOutYet(&Availability{EffectiveDate: "2027-09-30", Estimated: true})}
	for _, w := range all {
		if n := len([]rune(w.Label)); n == 0 || n > 24 {
			t.Errorf("label %q: %d chars", w.Label, n)
		}
		if n := len([]rune(w.Detail)); n > 140 {
			t.Errorf("detail %q: %d chars", w.Detail, n)
		}
	}
}

func TestProgressIgnoresUnknownETA(t *testing.T) {
	size := int64(1000)
	unknown, known := 8640000, 600
	p, _ := EvaluateProgress([]QueueItem{{DisplayState: "DOWNLOADING", SizeBytes: &size, RemainingSeconds: &unknown}}, time.Now())
	if p == nil || p.EstimatedCompletion != nil {
		t.Fatalf("unknown ETA must not be reported: %+v", p)
	}
	now := time.Now()
	p, _ = EvaluateProgress([]QueueItem{{DisplayState: "DOWNLOADING", RemainingSeconds: &unknown}, {DisplayState: "DOWNLOADING", RemainingSeconds: &known}}, now)
	if p.EstimatedCompletion == nil || !p.EstimatedCompletion.Equal(now.Add(600*time.Second)) {
		t.Fatalf("known ETA lost: %+v", p)
	}
}
