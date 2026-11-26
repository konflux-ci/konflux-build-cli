package tektonbundle

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/distribution/distribution/v3/registry/api/errcode"
	. "github.com/onsi/gomega"
	"github.com/opencontainers/go-digest"
	"go.podman.io/image/v5/docker"
	"go.podman.io/image/v5/docker/reference"
	"go.podman.io/image/v5/types"
)

func TestResolveMigrationImageReusesMatchingImage(t *testing.T) {
	g := NewWithT(t)
	taskDir := t.TempDir()
	const taskVersion = "1.2.3"
	const image = "registry.example.com/team/bundle:latest"
	content := []byte("#!/bin/sh\necho migrate\n")
	writeMigrationScript(g, taskDir, taskVersion, content)

	checksum := fmt.Sprintf("%x", sha256.Sum256(content))
	tagPrefix := fmt.Sprintf("migration-%s-%s-", taskVersion, checksum)
	newestTag := tagPrefix + "1700000000"
	manifestDigest := "sha256:" + strings.Repeat("a", 64)

	got, err := resolveMigrationImageWithSearch(preparedBundle{TaskDir: taskDir, Version: taskVersion}, image, func(_ context.Context, ref types.ImageReference, prefix string) ([]registryTag, error) {
		g.Expect(prefix).To(Equal(tagPrefix))
		g.Expect(reference.TrimNamed(ref.DockerReference()).Name()).To(Equal("registry.example.com/team/bundle"))
		return []registryTag{{Name: newestTag, Digest: manifestDigest}}, nil
	})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(got).NotTo(BeNil())
	g.Expect(got.Reference).To(Equal("registry.example.com/team/bundle:" + newestTag))
	g.Expect(got.FilePath).To(Equal(filepath.Join(taskDir, "migrations", taskVersion+".sh")))
	g.Expect(got.Tag).To(Equal(newestTag))
	g.Expect(got.Digest).To(Equal(manifestDigest))
}

func TestResolveMigrationImageCreatesTagWhenNoMatchExists(t *testing.T) {
	g := NewWithT(t)
	taskDir := t.TempDir()
	const taskVersion = "2.0"
	const image = "registry.example.com/team/bundle:latest"
	content := []byte("migration script")
	writeMigrationScript(g, taskDir, taskVersion, content)

	checksum := fmt.Sprintf("%x", sha256.Sum256(content))
	tagPrefix := fmt.Sprintf("migration-%s-%s-", taskVersion, checksum)
	got, err := resolveMigrationImageWithSearch(preparedBundle{TaskDir: taskDir, Version: taskVersion}, image, func(_ context.Context, _ types.ImageReference, prefix string) ([]registryTag, error) {
		g.Expect(prefix).To(Equal(tagPrefix))
		return nil, nil
	})
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(got).NotTo(BeNil())
	g.Expect(got.Digest).To(BeEmpty())
	g.Expect(got.Tag).To(HavePrefix(tagPrefix))

	_, err = strconv.ParseInt(strings.TrimPrefix(got.Tag, tagPrefix), 10, 64)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(got.Reference).To(Equal("registry.example.com/team/bundle:" + got.Tag))
}

func TestResolveMigrationImageSkipsMissingMigration(t *testing.T) {
	taskDir := t.TempDir()
	search := func(context.Context, types.ImageReference, string) ([]registryTag, error) {
		panic("unexpected migration tag search for missing migration")
	}

	t.Run("empty version", func(t *testing.T) {
		g := NewWithT(t)
		got, err := resolveMigrationImageWithSearch(preparedBundle{TaskDir: taskDir}, "registry.example.com/team/bundle:latest", search)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(got).To(BeNil())
	})

	t.Run("script does not exist", func(t *testing.T) {
		g := NewWithT(t)
		got, err := resolveMigrationImageWithSearch(preparedBundle{TaskDir: taskDir, Version: "1.0"}, "registry.example.com/team/bundle:latest", search)
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(got).To(BeNil())
	})
}

func TestResolveMigrationImagePropagatesSearchError(t *testing.T) {
	g := NewWithT(t)
	taskDir := t.TempDir()
	writeMigrationScript(g, taskDir, "1.0", []byte("migration"))
	wantErr := errors.New("registry unavailable")

	_, err := resolveMigrationImageWithSearch(preparedBundle{TaskDir: taskDir, Version: "1.0"}, "registry.example.com/team/bundle:latest", func(context.Context, types.ImageReference, string) ([]registryTag, error) {
		return nil, wantErr
	})
	g.Expect(err).To(MatchError(wantErr))
}

func TestResolveMigrationImageReportsScriptOpenError(t *testing.T) {
	g := NewWithT(t)
	bundle := preparedBundle{TaskDir: t.TempDir(), Version: "1.0"}
	migrationsDir := filepath.Join(bundle.TaskDir, "migrations")
	scriptPath := filepath.Join(migrationsDir, "1.0.sh")
	g.Expect(os.Mkdir(migrationsDir, 0o755)).To(Succeed())
	g.Expect(os.Symlink("1.0.sh", scriptPath)).To(Succeed())

	migration, err := resolveMigrationImageWithSearch(bundle, "registry.example.com/team/bundle:latest", func(context.Context, types.ImageReference, string) ([]registryTag, error) {
		t.Fatal("unexpected registry lookup after opening the migration script failed")
		return nil, nil
	})

	g.Expect(err).To(MatchError(HavePrefix(fmt.Sprintf("opening migration file %q:", scriptPath))))
	g.Expect(migration).To(BeNil())
}

// TestSearchAvailableTags verifies tag selection, manifest digest calculation,
// and error handling for registry and image source operations.
func TestSearchAvailableTags(t *testing.T) {
	const repository = "//registry.example.com/team/bundle"
	const prefix = "migration-1.0-sha256-"
	const newestTag = prefix + "100"

	manifest := []byte(`{"schemaVersion":2}`)
	wantDigest := fmt.Sprintf("sha256:%x", sha256.Sum256(manifest))
	listErr := errors.New("registry unavailable")
	openErr := errors.New("cannot open image")
	manifestErr := errors.New("cannot read manifest")
	closeErr := errors.New("cannot close image source")

	tests := []struct {
		name        string
		tags        []string
		listErr     error
		openErr     error
		manifestErr error
		closeErr    error
		wantTag     string
		wantErr     error
	}{
		{
			name:    "returns the newest matching tag and its manifest digest",
			tags:    []string{prefix + "20", "migration-2.0-sha256-200", newestTag, prefix + "3"},
			wantTag: newestTag,
		},
		{
			name: "skips opening an image when no tags match",
			tags: []string{"latest", "migration-2.0-sha256-200"},
		},
		{
			name:    "treats a missing repository as empty",
			listErr: errcode.Errors{errcode.ErrorCodeNameUnknown.WithDetail("bundle")},
		},
		{
			name:    "reports a tag listing failure",
			listErr: listErr,
			wantErr: listErr,
		},
		{
			name:    "reports an image source open failure",
			tags:    []string{newestTag},
			openErr: openErr,
			wantTag: newestTag,
			wantErr: openErr,
		},
		{
			name:        "closes the image source after a manifest read failure",
			tags:        []string{newestTag},
			manifestErr: manifestErr,
			wantTag:     newestTag,
			wantErr:     manifestErr,
		},
		{
			name:     "reports an image source close failure",
			tags:     []string{newestTag},
			closeErr: closeErr,
			wantTag:  newestTag,
			wantErr:  closeErr,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			imageRef, err := docker.ParseReference(repository + ":latest")
			g.Expect(err).NotTo(HaveOccurred())

			source := &mockMigrationImageSource{
				manifest:    manifest,
				manifestErr: tc.manifestErr,
				closeErr:    tc.closeErr,
			}
			listTags := func(_ context.Context, _ *types.SystemContext, ref types.ImageReference) ([]string, error) {
				g.Expect(ref).To(Equal(imageRef))
				return tc.tags, tc.listErr
			}
			var openedRefs []string
			openImageSource := func(ref types.ImageReference, _ context.Context, _ *types.SystemContext) (types.ImageSource, error) {
				openedRefs = append(openedRefs, ref.StringWithinTransport())
				if tc.openErr != nil {
					return nil, tc.openErr
				}
				return source, nil
			}

			tags, err := searchAvailableTagsWithRegistry(t.Context(), imageRef, prefix, listTags, openImageSource)

			if tc.wantTag == "" {
				g.Expect(openedRefs).To(BeEmpty())
			} else {
				g.Expect(openedRefs).To(Equal([]string{repository + ":" + tc.wantTag}))
				g.Expect(source.closed).To(Equal(tc.openErr == nil))
			}
			if tc.wantErr != nil {
				g.Expect(err).To(MatchError(tc.wantErr))
				g.Expect(tags).To(BeEmpty())
				return
			}
			g.Expect(err).NotTo(HaveOccurred())
			if tc.wantTag == "" {
				g.Expect(tags).To(BeEmpty())
				return
			}
			g.Expect(tags).To(HaveLen(1))
			g.Expect(tags[0].Name).To(Equal(tc.wantTag))
			g.Expect(tags[0].Digest).To(Equal(wantDigest))
		})
	}
}

type mockMigrationImageSource struct {
	types.ImageSource
	manifest    []byte
	manifestErr error
	closeErr    error
	closed      bool
}

// GetManifest returns the configured manifest and read error.
func (s *mockMigrationImageSource) GetManifest(context.Context, *digest.Digest) ([]byte, string, error) {
	return s.manifest, "", s.manifestErr
}

// Close records that the source was closed and returns the configured close error.
func (s *mockMigrationImageSource) Close() error {
	s.closed = true
	return s.closeErr
}

func TestIsUnknownRepositoryError(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{
			name: "registry reports missing repository",
			err:  fmt.Errorf("fetching tags list: %w", errcode.Errors{errcode.ErrorCodeNameUnknown.WithDetail("repo")}),
			want: true,
		},
		{
			name: "registry reports a single missing repository error",
			err:  errcode.ErrorCodeNameUnknown.WithDetail("repo"),
			want: true,
		},
		{
			name: "recognizes a wrapped error from another Distribution version",
			err: fmt.Errorf("fetching tags list: %w", registryAPIError{
				Code: "NAME_UNKNOWN", Message: "repository name not known to registry",
			}),
			want: true,
		},
		{
			name: "permission error from another Distribution version",
			err:  registryAPIError{Code: "DENIED", Message: "requested access to the resource is denied"},
		},
		{
			name: "registry reports a different error",
			err:  fmt.Errorf("fetching tags list: %w", errcode.Errors{errcode.ErrorCodeManifestUnknown.WithDetail("tag")}),
		},
		{name: "non-registry error", err: errors.New("connection refused")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			g.Expect(isUnknownRepositoryError(tt.err)).To(Equal(tt.want))
		})
	}
}

// registryAPIError models a registry error from another Distribution library version.
type registryAPIError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (e registryAPIError) Error() string {
	return e.Message
}

func TestMatchingMigrationTagsSortsNewestFirst(t *testing.T) {
	g := NewWithT(t)
	const prefix = "migration-1.0-sha256-"
	tags := matchingMigrationTags([]string{
		prefix + "20",
		"migration-1x0-sha256-99",
		prefix + "not-a-timestamp",
		prefix + "100",
		prefix + "3",
	}, prefix)

	g.Expect(tags).To(HaveLen(3))
	g.Expect([]string{tags[0].Name, tags[1].Name, tags[2].Name}).To(Equal([]string{
		prefix + "100",
		prefix + "20",
		prefix + "3",
	}))
}

func writeMigrationScript(g *WithT, taskDir, version string, content []byte) {
	migrationsDir := filepath.Join(taskDir, "migrations")
	g.Expect(os.MkdirAll(migrationsDir, 0o755)).To(Succeed())
	g.Expect(os.WriteFile(filepath.Join(migrationsDir, version+".sh"), content, 0o600)).To(Succeed())
}
