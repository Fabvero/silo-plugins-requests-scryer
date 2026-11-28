// Command catalog writes the Silo plugin repository index (catalog/manifest.json)
// for one release: the plugin manifest at that version plus the URL and
// SHA-256 of each release binary. Silo reads the index from a public URL and
// offers (or applies) updates to plugins installed from it.
//
//	go run ./cmd/catalog -version 0.3.0 -repo https://github.com/OWNER/REPO -dist dist -out catalog/manifest.json
package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"sort"
	"strings"

	pluginv1 "github.com/Silo-Server/silo-plugin-sdk/pkg/pluginproto/silo/plugin/v1"
	"google.golang.org/protobuf/encoding/protojson"
)

// catalogPackage mirrors Silo's plugins.CatalogPackage.
type catalogPackage struct {
	Manifest     *pluginv1.PluginManifest  `json:"manifest"`
	RepoURL      string                    `json:"repo_url,omitempty"`
	ChecksumsURL string                    `json:"checksums_url,omitempty"`
	Binaries     map[string]platformBinary `json:"binaries"`
	Tag          string                    `json:"tag,omitempty"`
}

type platformBinary struct {
	URL      string `json:"url"`
	Checksum string `json:"checksum"`
}

type index struct {
	Plugins []catalogPackage `json:"plugins"`
}

func main() {
	var version, repo, dist, manifestPath, out string
	flag.StringVar(&version, "version", "", "release version, without the leading v")
	flag.StringVar(&repo, "repo", "", "GitHub repository URL, e.g. https://github.com/OWNER/REPO")
	flag.StringVar(&dist, "dist", "dist", "directory holding plugin-<os>-<arch> binaries")
	flag.StringVar(&manifestPath, "manifest", "manifest.json", "plugin manifest")
	flag.StringVar(&out, "out", "catalog/manifest.json", "index to write")
	flag.Parse()
	if err := run(version, strings.TrimRight(repo, "/"), dist, manifestPath, out); err != nil {
		log.Fatal(err)
	}
}

func run(version, repo, dist, manifestPath, out string) error {
	if version == "" || repo == "" {
		return fmt.Errorf("-version and -repo are required")
	}
	raw, err := os.ReadFile(manifestPath)
	if err != nil {
		return err
	}
	var m pluginv1.PluginManifest
	if err := (protojson.UnmarshalOptions{DiscardUnknown: false}).Unmarshal(raw, &m); err != nil {
		return fmt.Errorf("read %s: %w", manifestPath, err)
	}
	if m.GetVersion() != version {
		return fmt.Errorf("%s says version %q, the release is %q", manifestPath, m.GetVersion(), version)
	}
	// The checksum belongs to each binary, not to the listing.
	m.Checksum = ""

	tag := "v" + version
	download := repo + "/releases/download/" + tag + "/"
	pkg := catalogPackage{
		Manifest:     &m,
		RepoURL:      repo,
		ChecksumsURL: download + "checksums.txt",
		Binaries:     map[string]platformBinary{},
		Tag:          tag,
	}
	for _, p := range m.GetSupportedPlatforms() {
		name := fmt.Sprintf("plugin-%s-%s", p.GetOs(), p.GetArch())
		sum, err := sha256File(filepath.Join(dist, name))
		if err != nil {
			return fmt.Errorf("binary for %s/%s: %w", p.GetOs(), p.GetArch(), err)
		}
		pkg.Binaries[p.GetOs()+"/"+p.GetArch()] = platformBinary{URL: download + name, Checksum: sum}
	}

	// Silo decodes the manifest with encoding/json field tags (enums as
	// numbers), the way the community catalog lists it, not with protojson.
	data, err := json.MarshalIndent(index{Plugins: []catalogPackage{pkg}}, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(out, append(data, '\n'), 0o644); err != nil {
		return err
	}
	keys := make([]string, 0, len(pkg.Binaries))
	for k := range pkg.Binaries {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	fmt.Printf("wrote %s: %s %s for %s\n", out, m.GetPluginId(), version, strings.Join(keys, ", "))
	return nil
}

func sha256File(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}
