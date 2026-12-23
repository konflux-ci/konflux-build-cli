package source_container_build

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/konflux-ci/konflux-build-cli/pkg/cliwrappers"
	digest "github.com/opencontainers/go-digest"
	ocispecs "github.com/opencontainers/image-spec/specs-go"
	specs "github.com/opencontainers/image-spec/specs-go/v1"
)

func TestSourceContainerBuildSetsExpiryLabelBeforePush(t *testing.T) {
	scb, skopeoCli, gobsiCli := setupBuild(t)
	scb.Params.QuayImageExpiresAfter = "1h"

	var imageLayoutDir string
	gobsiCli.BuildFunc = func(args *cliwrappers.GobsiBuildArgs) error {
		imageLayoutDir = args.OutputDir
		return writeTestSourceImageLayout(t, imageLayoutDir)
	}

	copyCalls := 0
	skopeoCli.CopyFunc = func(args *cliwrappers.SkopeoCopyArgs) error {
		copyCalls++
		if args.SourceTransport != cliwrappers.SkopeoTransportOCI {
			return fmt.Errorf("source transport = %q, want OCI", args.SourceTransport)
		}
		if got := readTestImageConfig(t, imageLayoutDir).Config.Labels[quayExpiresAfterLabel]; got != "1h" {
			return fmt.Errorf("expiry label = %q, want 1h", got)
		}
		return os.WriteFile(args.DigestFile, []byte(testSourceImageDigest), 0o644)
	}

	result := scb.build()
	if result.Status != statusSuccess {
		t.Fatalf("build status = %q, want %q; message: %s", result.Status, statusSuccess, result.Message)
	}
	if copyCalls != 1 {
		t.Errorf("Skopeo copy calls = %d, want 1", copyCalls)
	}
}

func TestSetOCIImageConfigLabel(t *testing.T) {
	const (
		imageTag = "latest-source"
		label    = quayExpiresAfterLabel
		value    = "1h"
	)

	layoutDir := t.TempDir()
	configBytes, err := json.Marshal(specs.Image{
		Platform: specs.Platform{Architecture: "amd64", OS: "linux"},
		Config: specs.ImageConfig{
			Labels: map[string]string{"existing.label": "preserved"},
		},
		RootFS: specs.RootFS{Type: "layers", DiffIDs: []digest.Digest{}},
	})
	if err != nil {
		t.Fatal(err)
	}
	configDigest := writeTestOCILayoutBlob(t, layoutDir, configBytes)

	manifestBytes, err := json.Marshal(specs.Manifest{
		Versioned: ocispecs.Versioned{SchemaVersion: 2},
		MediaType: specs.MediaTypeImageManifest,
		Config: specs.Descriptor{
			MediaType: specs.MediaTypeImageConfig,
			Digest:    configDigest,
			Size:      int64(len(configBytes)),
		},
		Layers: []specs.Descriptor{},
	})
	if err != nil {
		t.Fatal(err)
	}
	manifestDigest := writeTestOCILayoutBlob(t, layoutDir, manifestBytes)

	indexBytes, err := json.Marshal(specs.Index{
		Versioned: ocispecs.Versioned{SchemaVersion: 2},
		MediaType: specs.MediaTypeImageIndex,
		Manifests: []specs.Descriptor{{
			MediaType: specs.MediaTypeImageManifest,
			Digest:    manifestDigest,
			Size:      int64(len(manifestBytes)),
			Annotations: map[string]string{
				specs.AnnotationRefName: imageTag,
			},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(layoutDir, "index.json"), indexBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	if err := setOCIImageConfigLabel(layoutDir, imageTag, label, value); err != nil {
		t.Fatalf("setOCIImageConfigLabel() error = %v", err)
	}

	var updatedIndex specs.Index
	readTestJSON(t, filepath.Join(layoutDir, "index.json"), &updatedIndex)
	if len(updatedIndex.Manifests) != 1 {
		t.Fatalf("got %d index manifests, want 1", len(updatedIndex.Manifests))
	}
	updatedManifestBytes, err := readOCILayoutBlob(layoutDir, updatedIndex.Manifests[0].Digest)
	if err != nil {
		t.Fatalf("reading updated manifest: %v", err)
	}
	var updatedManifest specs.Manifest
	if err := json.Unmarshal(updatedManifestBytes, &updatedManifest); err != nil {
		t.Fatalf("decoding updated manifest: %v", err)
	}
	updatedConfigBytes, err := readOCILayoutBlob(layoutDir, updatedManifest.Config.Digest)
	if err != nil {
		t.Fatalf("reading updated config: %v", err)
	}
	var updatedConfig specs.Image
	if err := json.Unmarshal(updatedConfigBytes, &updatedConfig); err != nil {
		t.Fatalf("decoding updated config: %v", err)
	}

	if got := updatedConfig.Config.Labels[label]; got != value {
		t.Errorf("label %q = %q, want %q", label, got, value)
	}
	if got := updatedConfig.Config.Labels["existing.label"]; got != "preserved" {
		t.Errorf("existing label = %q, want preserved", got)
	}
	if got := updatedManifest.Config.Size; got != int64(len(updatedConfigBytes)) {
		t.Errorf("config descriptor size = %d, want %d", got, len(updatedConfigBytes))
	}
	if got := updatedIndex.Manifests[0].Size; got != int64(len(updatedManifestBytes)) {
		t.Errorf("manifest descriptor size = %d, want %d", got, len(updatedManifestBytes))
	}
}

func writeTestSourceImageLayout(t *testing.T, layoutDir string) error {
	t.Helper()

	configBytes, err := json.Marshal(specs.Image{
		Platform: specs.Platform{Architecture: "amd64", OS: "linux"},
		Config:   specs.ImageConfig{},
		RootFS:   specs.RootFS{Type: "layers", DiffIDs: []digest.Digest{}},
	})
	if err != nil {
		return err
	}
	configDigest := writeTestOCILayoutBlob(t, layoutDir, configBytes)

	manifestBytes, err := json.Marshal(specs.Manifest{
		Versioned: ocispecs.Versioned{SchemaVersion: 2},
		MediaType: specs.MediaTypeImageManifest,
		Config: specs.Descriptor{
			MediaType: specs.MediaTypeImageConfig,
			Digest:    configDigest,
			Size:      int64(len(configBytes)),
		},
		Layers: []specs.Descriptor{},
	})
	if err != nil {
		return err
	}
	manifestDigest := writeTestOCILayoutBlob(t, layoutDir, manifestBytes)

	indexBytes, err := json.Marshal(specs.Index{
		Versioned: ocispecs.Versioned{SchemaVersion: 2},
		MediaType: specs.MediaTypeImageIndex,
		Manifests: []specs.Descriptor{{
			MediaType: specs.MediaTypeImageManifest,
			Digest:    manifestDigest,
			Size:      int64(len(manifestBytes)),
			Annotations: map[string]string{
				specs.AnnotationRefName: sourceImageTag,
			},
		}},
	})
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(layoutDir, "index.json"), indexBytes, 0o644)
}

func TestSetOCIImageConfigLabelMissingTag(t *testing.T) {
	layoutDir := t.TempDir()
	indexBytes, err := json.Marshal(specs.Index{
		Versioned: ocispecs.Versioned{SchemaVersion: 2},
		MediaType: specs.MediaTypeImageIndex,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(layoutDir, "index.json"), indexBytes, 0o644); err != nil {
		t.Fatal(err)
	}

	err = setOCIImageConfigLabel(layoutDir, "missing", quayExpiresAfterLabel, "1h")
	if err == nil {
		t.Fatal("setOCIImageConfigLabel() error = nil, want missing-tag error")
	}
}

func readTestImageConfig(t *testing.T, layoutDir string) specs.Image {
	t.Helper()

	var index specs.Index
	readTestJSON(t, filepath.Join(layoutDir, "index.json"), &index)
	for _, descriptor := range index.Manifests {
		if descriptor.Annotations[specs.AnnotationRefName] != sourceImageTag {
			continue
		}
		manifestBytes, err := readOCILayoutBlob(layoutDir, descriptor.Digest)
		if err != nil {
			t.Fatalf("reading test image manifest: %v", err)
		}
		var manifest specs.Manifest
		if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
			t.Fatalf("decoding test image manifest: %v", err)
		}
		configBytes, err := readOCILayoutBlob(layoutDir, manifest.Config.Digest)
		if err != nil {
			t.Fatalf("reading test image config: %v", err)
		}
		var config specs.Image
		if err := json.Unmarshal(configBytes, &config); err != nil {
			t.Fatalf("decoding test image config: %v", err)
		}
		return config
	}
	t.Fatalf("test image tag %q not found", sourceImageTag)
	return specs.Image{}
}

func writeTestOCILayoutBlob(t *testing.T, layoutDir string, data []byte) digest.Digest {
	t.Helper()

	blobDigest := digest.FromBytes(data)
	if err := writeOCILayoutBlob(layoutDir, blobDigest, data); err != nil {
		t.Fatalf("writing OCI test blob: %v", err)
	}
	return blobDigest
}

func readTestJSON(t *testing.T, path string, target any) {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading %s: %v", path, err)
	}
	if err := json.Unmarshal(data, target); err != nil {
		t.Fatalf("decoding %s: %v", path, err)
	}
}
