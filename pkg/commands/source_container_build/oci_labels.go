package source_container_build

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	digest "github.com/opencontainers/go-digest"
	specs "github.com/opencontainers/image-spec/specs-go/v1"
)

const quayExpiresAfterLabel = "quay.expires-after"

// setOCIImageConfigLabel adds or updates the requested label in an OCI image
// configuration. Updating the config changes its digest, so the manifest and
// index descriptors are updated as well.
//
// The blobs are re-encoded through the image-spec structs, so any field those
// structs don't model would be dropped. That doesn't happen in practice: the
// layout is created from scratch by gobsi, which writes only spec fields.
func setOCIImageConfigLabel(layoutDir, imageTag, label, value string) error {
	indexPath := filepath.Join(layoutDir, "index.json")
	indexBytes, err := os.ReadFile(indexPath) //nolint:gosec // path is built from the gobsi output directory
	if err != nil {
		return fmt.Errorf("reading OCI image index: %w", err)
	}

	var index specs.Index
	if err := json.Unmarshal(indexBytes, &index); err != nil {
		return fmt.Errorf("decoding OCI image index: %w", err)
	}

	manifestIndex := -1
	for i, descriptor := range index.Manifests {
		if descriptor.Annotations[specs.AnnotationRefName] != imageTag {
			continue
		}
		if manifestIndex != -1 {
			return fmt.Errorf("OCI image tag %q has multiple manifests", imageTag)
		}
		manifestIndex = i
	}
	if manifestIndex == -1 {
		return fmt.Errorf("OCI image tag %q was not found", imageTag)
	}

	manifestDescriptor := index.Manifests[manifestIndex]
	manifestBytes, err := readOCILayoutBlob(layoutDir, manifestDescriptor.Digest)
	if err != nil {
		return fmt.Errorf("reading manifest for OCI image tag %q: %w", imageTag, err)
	}

	var manifest specs.Manifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil {
		return fmt.Errorf("decoding manifest for OCI image tag %q: %w", imageTag, err)
	}

	configBytes, err := readOCILayoutBlob(layoutDir, manifest.Config.Digest)
	if err != nil {
		return fmt.Errorf("reading config for OCI image tag %q: %w", imageTag, err)
	}

	var imageConfig specs.Image
	if err := json.Unmarshal(configBytes, &imageConfig); err != nil {
		return fmt.Errorf("decoding config for OCI image tag %q: %w", imageTag, err)
	}
	if imageConfig.Config.Labels == nil {
		imageConfig.Config.Labels = make(map[string]string)
	}
	imageConfig.Config.Labels[label] = value

	configBytes, err = json.Marshal(imageConfig)
	if err != nil {
		return fmt.Errorf("encoding config for OCI image tag %q: %w", imageTag, err)
	}
	configDigest := digest.FromBytes(configBytes)
	if err := writeOCILayoutBlob(layoutDir, configDigest, configBytes); err != nil {
		return fmt.Errorf("writing updated config for OCI image tag %q: %w", imageTag, err)
	}

	manifest.Config.Digest = configDigest
	manifest.Config.Size = int64(len(configBytes))
	manifestBytes, err = json.Marshal(manifest)
	if err != nil {
		return fmt.Errorf("encoding manifest for OCI image tag %q: %w", imageTag, err)
	}
	manifestDigest := digest.FromBytes(manifestBytes)
	if err := writeOCILayoutBlob(layoutDir, manifestDigest, manifestBytes); err != nil {
		return fmt.Errorf("writing updated manifest for OCI image tag %q: %w", imageTag, err)
	}

	index.Manifests[manifestIndex].Digest = manifestDigest
	index.Manifests[manifestIndex].Size = int64(len(manifestBytes))
	indexBytes, err = json.MarshalIndent(index, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding updated OCI image index: %w", err)
	}
	if err := os.WriteFile(indexPath, indexBytes, 0o644); err != nil {
		return fmt.Errorf("writing updated OCI image index: %w", err)
	}

	return nil
}

func readOCILayoutBlob(layoutDir string, blobDigest digest.Digest) ([]byte, error) {
	if err := blobDigest.Validate(); err != nil {
		return nil, fmt.Errorf("invalid OCI blob digest %q: %w", blobDigest, err)
	}

	blobPath := filepath.Join(
		layoutDir,
		"blobs",
		blobDigest.Algorithm().String(),
		blobDigest.Encoded(),
	)
	return os.ReadFile(blobPath) //nolint:gosec // path is built from the gobsi output directory and a validated digest
}

func writeOCILayoutBlob(layoutDir string, blobDigest digest.Digest, data []byte) error {
	if err := blobDigest.Validate(); err != nil {
		return fmt.Errorf("invalid OCI blob digest %q: %w", blobDigest, err)
	}

	blobPath := filepath.Join(
		layoutDir,
		"blobs",
		blobDigest.Algorithm().String(),
		blobDigest.Encoded(),
	)
	if err := os.MkdirAll(filepath.Dir(blobPath), 0o755); err != nil {
		return err
	}
	return os.WriteFile(blobPath, data, 0o644)
}
