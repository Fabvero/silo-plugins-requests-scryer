package scryer

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// Scryer refuses an automatic search that carries any Wanted filter
// (wantedKind, wantedItemId, facet or libraryIds), so TriggerSearch sends
// only the title and the intent.
func TestTriggerSearchSendsOnlyTitleAndIntent(t *testing.T) {
	var input map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Variables struct {
				Input map[string]any `json:"input"`
			} `json:"variables"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatalf("decoding request: %v", err)
		}
		input = body.Variables.Input
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"triggerAcquisitionSearch":{"id":"j1","state":"RUNNING"}}}`))
	}))
	defer srv.Close()

	if err := TriggerSearch(context.Background(), New(srv.URL, "key", srv.Client()), "t1"); err != nil {
		t.Fatalf("TriggerSearch: %v", err)
	}
	want := map[string]any{"titleId": "t1", "intent": "AUTOMATIC"}
	if len(input) != len(want) {
		t.Fatalf("input = %v, want %v", input, want)
	}
	for k, v := range want {
		if input[k] != v {
			t.Errorf("input[%q] = %v, want %v", k, input[k], v)
		}
	}
}
