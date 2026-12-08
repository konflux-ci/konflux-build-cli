package tektonbundle

import (
	"fmt"
	"os"
	"path/filepath"

	l "github.com/konflux-ci/konflux-build-cli/pkg/logger"
)

type preparedBundle struct {
	Files   []string // Final source files or rendered Kustomize output to publish.
	TaskDir string   // Directory of the first original selected file, before rendering.
	Version string
}

// prepareBundle requires a source opened by absolute path, a nonempty selection
// relative to that source, and an existing workDir.
func (c *TektonBundlePush) prepareBundle(source *os.Root, sourceFiles []string, workDir string) (preparedBundle, error) {
	override, err := newStepImageOverride(c.Params.StepsImage, c.Params.StepsImageStepNames)
	if err != nil {
		return preparedBundle{}, err
	}
	if err := applyStepImageOverridesInPlace(source, sourceFiles, override, workDir); err != nil {
		return preparedBundle{}, fmt.Errorf("replacing task step images: %w", err)
	}

	sourcePaths := make([]string, 0, len(sourceFiles))
	for _, file := range sourceFiles {
		sourcePaths = append(sourcePaths, filepath.Join(source.Name(), file))
	}
	manifests, err := buildKustomization(sourcePaths, workDir)
	if err != nil {
		return preparedBundle{}, err
	}
	versionFile := manifests.Files[0]
	if manifests.Rendered {
		l.Logger.Infof("Task is kustomized, using taskVersionFile %q", versionFile)
	}

	version, err := readBundleVersion(versionFile, manifests.Rendered)
	if err != nil {
		return preparedBundle{}, err
	}
	l.Logger.Infof("Got task version %q", version)
	return preparedBundle{
		Files:   manifests.Files,
		TaskDir: filepath.Dir(sourcePaths[0]),
		Version: version,
	}, nil
}
