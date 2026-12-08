package tektonbundle

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"sigs.k8s.io/kustomize/api/krusty"
	"sigs.k8s.io/kustomize/kyaml/filesys"
)

type bundleManifests struct {
	Files    []string
	Rendered bool
}

// buildKustomization renders the Kustomization beside the first selected file
// into workDir. If there is no Kustomization, it returns the original files.
func buildKustomization(files []string, workDir string) (bundleManifests, error) {
	buildDir, err := sourceKustomizationDir(files)
	if err != nil {
		return bundleManifests{}, err
	}
	if buildDir == "" {
		return bundleManifests{Files: files}, nil
	}
	// Match the original task's kubectl kustomize invocation.
	resources, err := krusty.MakeKustomizer(krusty.MakeDefaultOptions()).Run(filesys.MakeFsOnDisk(), buildDir)
	if err != nil {
		return bundleManifests{}, fmt.Errorf("building bundle kustomization: %w", err)
	}
	bundle, err := resources.AsYaml()
	if err != nil {
		return bundleManifests{}, fmt.Errorf("encoding bundle resources: %w", err)
	}
	bundlePath := filepath.Join(workDir, "bundle.yaml")
	if err := os.WriteFile(bundlePath, bundle, 0o600); err != nil {
		return bundleManifests{}, fmt.Errorf("writing bundle resources: %w", err)
	}
	return bundleManifests{Files: []string{bundlePath}, Rendered: true}, nil
}

// sourceKustomizationDir checks for a Kustomization beside the first selected
// file, regardless of whether that Kustomization was selected or excluded.
// Later selected directories do not affect the task's Kustomization.
func sourceKustomizationDir(files []string) (string, error) {
	if len(files) == 0 {
		return "", nil
	}
	buildDir := filepath.Dir(files[0])
	for _, name := range []string{"kustomization.yaml", "kustomization.yml"} {
		path := filepath.Join(buildDir, name)
		info, err := os.Stat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return "", fmt.Errorf("checking source kustomization %q: %w", path, err)
		}
		if info.Mode().IsRegular() {
			return buildDir, nil
		}
	}
	return "", nil
}
