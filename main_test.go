package main

import (
	"testing"

	publicmanifest "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginsdk/manifest"
)

func TestEmbeddedManifestLoads(t *testing.T) {
	m, err := publicmanifest.LoadWithChecksum(manifestJSON, version)
	if err != nil {
		t.Fatalf("LoadWithChecksum: %v", err)
	}
	if m.GetPluginId() != "silo.requests.scryer" {
		t.Fatalf("plugin_id: got %q", m.GetPluginId())
	}
	caps := m.GetCapabilities()
	if len(caps) != 1 || caps[0].GetType() != "request_router.v1" || caps[0].GetId() != "scryer" {
		t.Fatalf("capabilities: %v", caps)
	}
	if !caps[0].GetRequestRouter().GetReportsDownloadProgress() {
		t.Fatalf("reports_download_progress: want true")
	}
	if w := caps[0].GetRequestRouter().GetWording(); w.GetStep() != "Scryer" || w.GetQueued().GetLabel() == "" {
		t.Fatalf("wording: %+v", w)
	}
	if caps[0].GetRequestRouter().GetSupportsSeasons() {
		t.Fatalf("supports_seasons: want false (whole series only)")
	}
	for _, f := range caps[0].GetConfigSchema()[0].GetAdminForm().GetFields() {
		for _, o := range f.GetOptions() {
			if o.GetValue() == "" {
				t.Fatalf("%s: option with an empty value", f.GetKey())
			}
		}
	}
}
