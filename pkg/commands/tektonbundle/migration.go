package tektonbundle

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	l "github.com/konflux-ci/konflux-build-cli/pkg/logger"
	"go.podman.io/image/v5/docker"
	"go.podman.io/image/v5/docker/reference"
)

type migrationImage struct {
	Reference string
	FilePath  string
	Tag       string
	Digest    string
}

// resolveMigrationImage computes the destination for the bundle's optional migration script.
func resolveMigrationImage(bundle preparedBundle, image string) (*migrationImage, error) {
	if bundle.Version == "" {
		return nil, nil
	}

	migrationFilePath := filepath.Join(bundle.TaskDir, "migrations", bundle.Version+".sh")
	migrationFilePath = filepath.Clean(migrationFilePath)
	migrationFile, err := os.Open(migrationFilePath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("opening migration file %q: %w", migrationFilePath, err)
	}
	defer func() {
		err := migrationFile.Close()
		if err != nil {
			l.Logger.WithError(err).Error("error closing a file")
		}
	}()

	migrationFileInfo, err := migrationFile.Stat()
	if err != nil {
		return nil, fmt.Errorf("checking migration file %q: %w", migrationFilePath, err)
	}
	if !migrationFileInfo.Mode().IsRegular() {
		return nil, errors.New("migration file is not a regular file")
	}

	hash := sha256.New()
	if _, err := io.Copy(hash, migrationFile); err != nil {
		return nil, fmt.Errorf("hashing migration file %q: %w", migrationFilePath, err)
	}

	imageRef, err := docker.ParseReference("//" + image)
	if err != nil {
		return nil, fmt.Errorf("parsing image reference %q: %w", image, err)
	}

	// Keep the numeric suffix until downstream consumers accept tags without it.
	tag := fmt.Sprintf("migration-%s-%x-0", bundle.Version, hash.Sum(nil))
	return &migrationImage{
		Reference: reference.TrimNamed(imageRef.DockerReference()).Name() + ":" + tag,
		FilePath:  migrationFilePath,
		Tag:       tag,
	}, nil
}
