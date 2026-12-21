package scryer

import (
	"context"
	"fmt"
	"strings"
)

// Facets (MediaFacetValue).
const (
	FacetMovie  = "MOVIE"
	FacetSeries = "SERIES"
	FacetAnime  = "ANIME"
)

// MediaRequestStatusValue.
const (
	RequestPending  = "PENDING"
	RequestApproved = "APPROVED"
	RequestRejected = "REJECTED"
	RequestCanceled = "CANCELED"
)

// User is the subset of UserPayload the plugin reads.
type User struct {
	ID       string `json:"id"`
	Username string `json:"username"`
}

// Library is the subset of LibraryPayload the plugin reads.
type Library struct {
	ID                             string `json:"id"`
	Facet                          string `json:"facet"`
	Name                           string `json:"name"`
	IsDefault                      bool   `json:"isDefault"`
	QualityProfileID               string `json:"qualityProfileId"`
	RequestQualityProfileDefaultID string `json:"requestQualityProfileDefaultId"`
}

// QualityProfile is the subset of QualityProfilePayload the plugin reads.
type QualityProfile struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

// ExternalID is ExternalIdInput / ExternalIdPayload.
type ExternalID struct {
	Source string `json:"source"`
	Kind   string `json:"kind,omitempty"`
	Value  string `json:"value"`
}

// QueueItem is the subset of DownloadQueueItemPayload the plugin reads.
type QueueItem struct {
	ID               string `json:"id"`
	State            string `json:"state"`
	DisplayState     string `json:"displayState"`
	ProgressPercent  int    `json:"progressPercent"`
	SizeBytes        *int64 `json:"sizeBytes"`
	RemainingSeconds *int   `json:"remainingSeconds"`
	AttentionReason  string `json:"attentionReason"`
}

// MediaFile is the subset of TitleMediaFilePayload the plugin reads.
type MediaFile struct {
	ID string `json:"id"`
}

// Availability is the subset of MovieAvailabilityPayload the plugin reads.
// Status is "available", "waiting" (not out yet; EffectiveDate is when it
// is expected) or "unknown".
type Availability struct {
	Status        string `json:"status"`
	EffectiveDate string `json:"effectiveDate"`
	Estimated     bool   `json:"estimated"`
}

// Title is the subset of TitlePayload the plugin reads.
type Title struct {
	ID                 string        `json:"id"`
	Name               string        `json:"name"`
	Facet              string        `json:"facet"`
	LibraryID          string        `json:"libraryId"`
	Monitored          bool          `json:"monitored"`
	EpisodesOwned      *int          `json:"episodesOwned"`
	EpisodesMonitored  *int          `json:"episodesMonitored"`
	EpisodesTotal      *int          `json:"episodesTotal"`
	MediaFiles         []MediaFile   `json:"mediaFiles"`
	MovieAvailability  *Availability `json:"movieAvailability"`
	DownloadQueueItems []QueueItem   `json:"downloadQueueItems"`
}

// MediaRequest is the subset of MediaRequestPayload the plugin reads.
type MediaRequest struct {
	ID             string `json:"id"`
	Status         string `json:"status"`
	Facet          string `json:"facet"`
	CreatedTitleID string `json:"createdTitleId"`
}

const titleFields = `id name facet libraryId monitored episodesOwned episodesMonitored episodesTotal
  mediaFiles { id }
  movieAvailability { status effectiveDate estimated }
  downloadQueueItems { id state displayState progressPercent sizeBytes remainingSeconds attentionReason }`

// GraphQL operations.
const (
	qAddTitle = `mutation AddTitle($input: AddTitleInput!) {
  addTitle(input: $input) { reusedExistingTitle title { ` + titleFields + ` } }
}`
	qSetMonitored = `mutation SetMonitored($input: SetTitleMonitoredInput!) { setTitleMonitored(input: $input) { id monitored } }`
	qSearch       = `mutation Search($input: TriggerAcquisitionSearchInput!) { triggerAcquisitionSearch(input: $input) { id state } }`
	qTitle        = `query Title($id: ID!) { title(id: $id) { ` + titleFields + ` } }`
	qFind         = `query Find($source: String!, $values: [String!]!) { titlesByExternalIds(source: $source, values: $values) { ` + titleFields + ` } }`
	qSubmit       = `mutation Submit($input: SubmitMediaRequestInput!) { submitMediaRequest(input: $input) { requestId } }`
	qApprove      = `mutation Approve($input: ApproveMediaRequestInput!) { approveMediaRequest(input: $input) { titleId searchError claimError } }`
	qRequests     = `query Requests($facet: MediaFacetValue, $limit: Int, $offset: Int) {
  mediaRequests(facet: $facet, limit: $limit, offset: $offset, order: RECENTLY_UPDATED) { id status facet createdTitleId }
}`
)

// Me returns the API key's user. A nil user (anonymous) is an error: a key
// that does not authenticate must not pass a connection test.
func Me(ctx context.Context, c *Client) (*User, string, error) {
	var out struct {
		Me      *User  `json:"me"`
		Version string `json:"scryerVersion"`
	}
	if err := c.Do(ctx, `query { me { id username } scryerVersion }`, nil, &out); err != nil {
		return nil, "", err
	}
	if out.Me == nil || out.Me.ID == "" {
		return nil, "", fmt.Errorf("scryer: the API key did not authenticate a user")
	}
	return out.Me, out.Version, nil
}

// Libraries lists every library the API key can see.
func Libraries(ctx context.Context, c *Client) ([]Library, error) {
	var out struct {
		Libraries []Library `json:"libraries"`
	}
	err := c.Do(ctx, `query { libraries { id facet name isDefault qualityProfileId requestQualityProfileDefaultId } }`, nil, &out)
	return out.Libraries, err
}

// QualityProfiles lists Scryer's quality profiles.
func QualityProfiles(ctx context.Context, c *Client) ([]QualityProfile, error) {
	var out struct {
		Settings struct {
			Profiles []QualityProfile `json:"profiles"`
		} `json:"qualityProfileSettings"`
	}
	err := c.Do(ctx, `query { qualityProfileSettings { profiles { id name } } }`, nil, &out)
	return out.Settings.Profiles, err
}

// TitleOptions is TitleOptionsInput (the fields the plugin sets).
type TitleOptions struct {
	QualityProfileID string `json:"qualityProfileId,omitempty"`
	MonitorType      string `json:"monitorType,omitempty"`
}

// AddTitleInput is the subset of AddTitleInput the plugin sends.
type AddTitleInput struct {
	Name        string        `json:"name"`
	Facet       string        `json:"facet"`
	LibraryID   string        `json:"libraryId,omitempty"`
	Monitored   bool          `json:"monitored"`
	Tags        []string      `json:"tags"`
	Options     *TitleOptions `json:"options,omitempty"`
	ExternalIDs []ExternalID  `json:"externalIds,omitempty"`
	TMDBID      *int          `json:"tmdbId,omitempty"`
	TVDBID      string        `json:"tvdbId,omitempty"`
	IMDBID      string        `json:"imdbId,omitempty"`
	Year        *int          `json:"year,omitempty"`
}

// AddTitleResult is the subset of AddTitleResult the plugin reads.
type AddTitleResult struct {
	Title               Title `json:"title"`
	ReusedExistingTitle bool  `json:"reusedExistingTitle"`
}

// AddTitle creates the title, or returns the existing one in that library.
func AddTitle(ctx context.Context, c *Client, in AddTitleInput) (*AddTitleResult, error) {
	if in.Tags == nil {
		in.Tags = []string{}
	}
	var out struct {
		AddTitle AddTitleResult `json:"addTitle"`
	}
	if err := c.Do(ctx, qAddTitle, map[string]any{"input": in}, &out); err != nil {
		return nil, err
	}
	if out.AddTitle.Title.ID == "" {
		return nil, fmt.Errorf("scryer: addTitle returned no title id")
	}
	return &out.AddTitle, nil
}

// SetTitleMonitored turns monitoring on or off for one title.
func SetTitleMonitored(ctx context.Context, c *Client, titleID string, monitored bool) error {
	return c.Do(ctx, qSetMonitored, map[string]any{"input": map[string]any{"titleId": titleID, "monitored": monitored}}, nil)
}

// TriggerSearch starts Scryer's automatic search for a title's missing media.
// Scryer refuses an automatic search that also carries a Wanted filter such
// as wantedKind, so the input names only the title and the intent.
func TriggerSearch(ctx context.Context, c *Client, titleID string) error {
	in := map[string]any{"titleId": titleID, "intent": "AUTOMATIC"}
	return c.Do(ctx, qSearch, map[string]any{"input": in}, nil)
}

// GetTitle returns the title, or nil when Scryer no longer has it.
func GetTitle(ctx context.Context, c *Client, id string) (*Title, error) {
	var out struct {
		Title *Title `json:"title"`
	}
	if err := c.Do(ctx, qTitle, map[string]any{"id": id}, &out); err != nil {
		return nil, err
	}
	return out.Title, nil
}

// FindTitles returns the titles carrying one of the external ids.
func FindTitles(ctx context.Context, c *Client, source string, values []string) ([]Title, error) {
	var out struct {
		Titles []Title `json:"titlesByExternalIds"`
	}
	err := c.Do(ctx, qFind, map[string]any{"source": source, "values": values}, &out)
	return out.Titles, err
}

// SubmitMediaRequestInput is the subset of SubmitMediaRequestInput the plugin sends.
type SubmitMediaRequestInput struct {
	LibraryID                 string       `json:"libraryId"`
	Facet                     string       `json:"facet"`
	Title                     string       `json:"title"`
	ExternalIDs               []ExternalID `json:"externalIds"`
	Year                      *int         `json:"year,omitempty"`
	RequestedQualityProfileID string       `json:"requestedQualityProfileId,omitempty"`
	RequestedMonitorType      string       `json:"requestedMonitorType,omitempty"`
}

// SubmitMediaRequest files a request in Scryer's own request queue.
func SubmitMediaRequest(ctx context.Context, c *Client, in SubmitMediaRequestInput) (string, error) {
	var out struct {
		Submit struct {
			RequestID string `json:"requestId"`
		} `json:"submitMediaRequest"`
	}
	if err := c.Do(ctx, qSubmit, map[string]any{"input": in}, &out); err != nil {
		return "", err
	}
	if out.Submit.RequestID == "" {
		return "", fmt.Errorf("scryer: submitMediaRequest returned no request id")
	}
	return out.Submit.RequestID, nil
}

// ApproveResult is the subset of ApproveMediaRequestPayload the plugin reads.
type ApproveResult struct {
	TitleID     string `json:"titleId"`
	SearchError string `json:"searchError"`
	ClaimError  string `json:"claimError"`
}

// ApproveMediaRequest approves a pending request, which creates the title and
// starts its search.
func ApproveMediaRequest(ctx context.Context, c *Client, requestID, qualityProfileID, monitorType string) (*ApproveResult, error) {
	in := map[string]any{"requestId": requestID, "qualityProfileId": qualityProfileID}
	if monitorType != "" {
		in["monitorType"] = monitorType
	}
	var out struct {
		Approve ApproveResult `json:"approveMediaRequest"`
	}
	if err := c.Do(ctx, qApprove, map[string]any{"input": in}, &out); err != nil {
		return nil, err
	}
	return &out.Approve, nil
}

// FindMediaRequest scans Scryer's requests (most recently updated first) for
// id. It returns nil when no request has that id.
func FindMediaRequest(ctx context.Context, c *Client, id, facet string) (*MediaRequest, error) {
	const page = 200
	vars := map[string]any{"limit": page}
	if facet != "" {
		vars["facet"] = facet
	}
	for offset := 0; offset < 5*page; offset += page {
		vars["offset"] = offset
		var out struct {
			Requests []MediaRequest `json:"mediaRequests"`
		}
		if err := c.Do(ctx, qRequests, vars, &out); err != nil {
			return nil, err
		}
		for i := range out.Requests {
			if out.Requests[i].ID == id {
				return &out.Requests[i], nil
			}
		}
		if len(out.Requests) < page {
			break
		}
	}
	return nil, nil
}

// DefaultLibrary returns the facet's default library, else its first one.
func DefaultLibrary(libs []Library, facet string) *Library {
	var first *Library
	for i := range libs {
		if !strings.EqualFold(libs[i].Facet, facet) {
			continue
		}
		if libs[i].IsDefault {
			return &libs[i]
		}
		if first == nil {
			first = &libs[i]
		}
	}
	return first
}

// LibraryByID returns the library with that id, or nil.
func LibraryByID(libs []Library, id string) *Library {
	for i := range libs {
		if libs[i].ID == id {
			return &libs[i]
		}
	}
	return nil
}
