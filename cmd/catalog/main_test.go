package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"
)

// The index must decode, the way Silo reads it (json field tags), back to the
// manifest it was written from.
func TestIndexRoundTrip(t *testing.T) {
	raw, err := os.ReadFile("../../manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var want pluginv1.PluginManifest
	if err := protojson.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	want.Checksum = ""

	dist := t.TempDir()
	for _, p := range want.GetSupportedPlatforms() {
		if err := os.WriteFile(filepath.Join(dist, "plugin-"+p.GetOs()+"-"+p.GetArch()), []byte(p.GetOs()+p.GetArch()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out := filepath.Join(t.TempDir(), "manifest.json")
	if err := run(want.GetVersion(), "https://github.com/o/r", dist, "../../manifest.json", out); err != nil {
		t.Fatal(err)
	}
	data, _ := os.ReadFile(out)
	var got index
	if err := json.Unmarshal(data, &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Plugins) != 1 || !proto.Equal(got.Plugins[0].Manifest, &want) {
		t.Fatalf("manifest did not survive the round trip")
	}
	b := got.Plugins[0].Binaries["linux/amd64"]
	if b.URL != "https://github.com/o/r/releases/download/v"+want.GetVersion()+"/plugin-linux-amd64" || len(b.Checksum) != 64 {
		t.Fatalf("binary %+v", b)
	}
	if err := run("9.9.9", "https://github.com/o/r", dist, "../../manifest.json", out); err == nil {
		t.Fatalf("a version that disagrees with manifest.json must be refused")
	}
}
