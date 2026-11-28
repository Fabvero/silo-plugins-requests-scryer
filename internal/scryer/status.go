package scryer

import (
	"time"
)

// Silo target statuses.
const (
	StatusQueued      = "queued"
	StatusDownloading = "downloading"
	StatusCompleted   = "completed"
	StatusFailed      = "failed"
)

// Download phases, as the Silo host names them.
const (
	PhaseQueued        = "queued"
	PhaseDownloading   = "downloading"
	PhasePaused        = "paused"
	PhaseStalled       = "stalled"
	PhaseImporting     = "importing"
	PhaseImportBlocked = "import_blocked"
)

// etaUnknown is the remaining time download clients report when they have no
// estimate (qBittorrent's 8640000 s, 100 days). It and anything above it are
// not passed on as an ETA.
const etaUnknown = 8640000

// Progress aggregates a title's in-flight downloads.
type Progress struct {
	Phase               string
	BytesTotal          int64
	BytesLeft           int64
	Downloads           int
	EstimatedCompletion *time.Time
}

// Evaluation is a title's state mapped to Silo's vocabulary.
type Evaluation struct {
	Status         string
	ExternalStatus string
	Message        string
	Progress       *Progress
	// Wording tells requesters where the title is when Scryer knows more
	// than the status says. Nil keeps Silo's own words.
	Wording *Wording
}

// Wording is a short requester-facing status: Label is one to three words
// (at most 24 characters), Detail one sentence (at most 140). Silo shows it
// to everyone who can see the request, so it never names releases,
// indexers, download clients or paths.
type Wording struct {
	Label  string
	Detail string
}

// Requester-facing wordings.
var (
	WordingSearching       = &Wording{"Searching", "Scryer is looking for a release."}
	WordingNotMonitored    = &Wording{"Not monitored", "Scryer is not monitoring this title yet."}
	WordingPartial         = &Wording{"Partly available", "Some episodes are in; Scryer is getting the rest."}
	WordingNeedsAttention  = &Wording{"Needs attention", "The download needs an administrator's attention in Scryer."}
	WordingAwaitingApprove = &Wording{"Awaiting approval", "The request is waiting for approval in Scryer."}
)

// notOutYet words a movie that is not released yet, with its expected date
// when Scryer has one.
func notOutYet(a *Availability) *Wording {
	w := &Wording{Label: "Not out yet", Detail: "Scryer grabs it once it's out."}
	if a == nil || a.EffectiveDate == "" {
		return w
	}
	d, err := time.Parse("2006-01-02", a.EffectiveDate)
	if err != nil {
		return w
	}
	when := d.Format("January 2, 2006")
	if a.Estimated {
		when = "around " + when
	}
	w.Detail = "Scryer grabs it once it's out, expected " + when + "."
	return w
}

// queuePhase maps a DownloadDisplayStateValue to a Silo phase. ok is false
// for items that are no longer in flight (done, ignored, failed, removing).
func queuePhase(displayState string) (phase string, ok bool) {
	switch displayState {
	case "QUEUED":
		return PhaseQueued, true
	case "DOWNLOADING":
		return PhaseDownloading, true
	case "PAUSED":
		return PhasePaused, true
	case "WARNING":
		return PhaseStalled, true
	case "POST_PROCESSING", "IMPORTING", "IMPORT_PENDING":
		return PhaseImporting, true
	case "IMPORT_BLOCKED", "IMPORT_FAILED":
		return PhaseImportBlocked, true
	default: // COMPLETED, IMPORTED_SEEDING, FAILED, IGNORED, REMOVING, REMOVE_FAILED
		return "", false
	}
}

// phasePrecedence orders phases for aggregation, first wins: something that
// needs attention beats something that is moving, which beats waiting.
var phasePrecedence = []string{PhaseImportBlocked, PhaseStalled, PhaseDownloading, PhaseImporting, PhasePaused, PhaseQueued}

func rank(phase string) int {
	for i, p := range phasePrecedence {
		if p == phase {
			return i
		}
	}
	return len(phasePrecedence)
}

// EvaluateProgress aggregates in-flight queue items; nil when none.
func EvaluateProgress(items []QueueItem, now time.Time) (*Progress, string) {
	var p *Progress
	attention := ""
	var maxRemaining int
	for _, it := range items {
		phase, ok := queuePhase(it.DisplayState)
		if !ok {
			continue
		}
		if p == nil {
			p = &Progress{Phase: phase}
		} else if rank(phase) < rank(p.Phase) {
			p.Phase = phase
		}
		p.Downloads++
		if it.SizeBytes != nil && *it.SizeBytes > 0 {
			size := *it.SizeBytes
			pct := min(max(it.ProgressPercent, 0), 100)
			p.BytesTotal += size
			p.BytesLeft += size * int64(100-pct) / 100
		}
		if it.RemainingSeconds != nil && *it.RemainingSeconds < etaUnknown && *it.RemainingSeconds > maxRemaining {
			maxRemaining = *it.RemainingSeconds
		}
		if attention == "" && it.AttentionReason != "" {
			attention = it.AttentionReason
		}
	}
	if p != nil && maxRemaining > 0 {
		eta := now.Add(time.Duration(maxRemaining) * time.Second)
		p.EstimatedCompletion = &eta
	}
	return p, attention
}

func deref(p *int) int {
	if p == nil {
		return 0
	}
	return *p
}

// EvaluateTitle maps a Scryer title onto Silo's target status. A movie is
// completed once it has a media file; a series once it owns every monitored
// episode (or every episode when Scryer reports none monitored).
func EvaluateTitle(t *Title, now time.Time) Evaluation {
	if t == nil {
		return Evaluation{Status: StatusFailed, ExternalStatus: "missing", Message: "title no longer present in Scryer"}
	}

	if t.Facet == FacetMovie {
		if len(t.MediaFiles) > 0 {
			return Evaluation{Status: StatusCompleted, ExternalStatus: "available"}
		}
	} else {
		owned := deref(t.EpisodesOwned)
		want := deref(t.EpisodesMonitored)
		if want == 0 {
			want = deref(t.EpisodesTotal)
		}
		if want > 0 && owned >= want {
			return Evaluation{Status: StatusCompleted, ExternalStatus: "available"}
		}
	}

	prog, attention := EvaluateProgress(t.DownloadQueueItems, now)
	if prog != nil {
		status := StatusDownloading
		if prog.Phase == PhaseQueued {
			status = StatusQueued
		}
		ev := Evaluation{Status: status, ExternalStatus: prog.Phase, Message: attention, Progress: prog}
		if prog.Phase == PhaseImportBlocked || prog.Phase == PhaseStalled {
			ev.Wording = WordingNeedsAttention
		}
		return ev
	}

	ev := Evaluation{Status: StatusQueued, ExternalStatus: "wanted", Wording: WordingSearching}
	switch {
	case !t.Monitored:
		ev.ExternalStatus = "unmonitored"
		ev.Message = "title is not monitored in Scryer"
		ev.Wording = WordingNotMonitored
	case t.Facet == FacetMovie && t.MovieAvailability != nil && t.MovieAvailability.Status == "waiting":
		ev.ExternalStatus = "not_released"
		ev.Wording = notOutYet(t.MovieAvailability)
	case t.Facet != FacetMovie && deref(t.EpisodesOwned) > 0:
		// Some episodes are in, the rest are still wanted.
		ev.Status = StatusDownloading
		ev.ExternalStatus = "partial"
		ev.Wording = WordingPartial
	}
	return ev
}
