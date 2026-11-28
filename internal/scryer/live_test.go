//go:build live

package scryer

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// Run with: SCRYER_URL=... SCRYER_API_KEY=... go test -tags live ./internal/scryer
// Read-only: queries run for real; mutations are sent without variables so
// Scryer validates the document and rejects it before executing anything.
func TestLiveSchema(t *testing.T) {
	c := New(os.Getenv("SCRYER_URL"), os.Getenv("SCRYER_API_KEY"), nil)
	ctx := context.Background()

	user, version, err := Me(ctx, c)
	if err != nil {
		t.Fatalf("me: %v", err)
	}
	t.Logf("Scryer %s as %s", version, user.Username)
	libs, err := Libraries(ctx, c)
	if err != nil || len(libs) == 0 {
		t.Fatalf("libraries: %v %v", libs, err)
	}
	profiles, err := QualityProfiles(ctx, c)
	if err != nil || len(profiles) == 0 {
		t.Fatalf("profiles: %v %v", profiles, err)
	}
	titles, err := FindTitles(ctx, c, "tmdb", []string{"19913", "114479"})
	if err != nil {
		t.Fatalf("titlesByExternalIds: %v", err)
	}
	for _, ti := range titles {
		got, err := GetTitle(ctx, c, ti.ID)
		if err != nil || got == nil {
			t.Fatalf("title: %v", err)
		}
		ev := EvaluateTitle(got, time.Now())
		t.Logf("%s (%s): %s/%s %s", got.Name, got.Facet, ev.Status, ev.ExternalStatus, ev.Message)
	}
	// SCRYER_TITLE_ID optionally names one more title to evaluate, e.g. a
	// movie that is not out yet.
	if id := os.Getenv("SCRYER_TITLE_ID"); id != "" {
		got, err := GetTitle(ctx, c, id)
		if err != nil || got == nil {
			t.Fatalf("title %s: %v", id, err)
		}
		ev := EvaluateTitle(got, time.Now())
		t.Logf("%s: %s/%s wording=%+v", got.Name, ev.Status, ev.ExternalStatus, ev.Wording)
	}
	if missing, err := GetTitle(ctx, c, "00000000-0000-0000-0000-000000000000"); err != nil || missing != nil {
		t.Logf("unknown title id: %v %v (want nil, nil)", missing, err)
	}
	if _, err := FindMediaRequest(ctx, c, "none", ""); err != nil {
		t.Fatalf("mediaRequests: %v", err)
	}
	for name, q := range map[string]string{"addTitle": qAddTitle, "setTitleMonitored": qSetMonitored, "trigger": qSearch, "submit": qSubmit, "approve": qApprove} {
		err := c.Do(ctx, q, map[string]any{}, nil)
		if err == nil {
			t.Fatalf("%s: executed without input?!", name)
		}
		msg := strings.ToLower(err.Error())
		if strings.Contains(msg, "unknown field") || strings.Contains(msg, "cannot query field") || strings.Contains(msg, "unknown argument") || strings.Contains(msg, "unknown type") {
			t.Fatalf("%s: schema mismatch: %v", name, err)
		}
		t.Logf("%s rejected as expected: %v", name, err)
	}
}
