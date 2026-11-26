package tektonbundle

import (
	"fmt"
	"os"

	"github.com/konflux-ci/konflux-build-cli/pkg/cliwrappers"
	"github.com/konflux-ci/konflux-build-cli/pkg/common"
)

type TektonBundlePushCliWrappers struct {
	TknCli  cliwrappers.TknCliInterface
	OrasCli cliwrappers.OrasCliInterface
}

type TektonBundlePush struct {
	Params        *TektonBundlePushParams
	CliWrappers   TektonBundlePushCliWrappers
	ResultsWriter common.ResultsWriterInterface
}

func (c *TektonBundlePush) validateParams() error {
	// validate the image
	if ok := common.IsNormalizedRef(c.Params.Image); !ok {
		return fmt.Errorf("invalid image: %q", c.Params.Image)
	}
	// validate the source
	info, err := os.Stat(c.Params.Source)
	if err != nil {
		return fmt.Errorf("checking source directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("source path %q is not a directory", info.Name())
	}

	if _, err := newStepImageOverride(c.Params.StepsImage, c.Params.StepsImageStepNames); err != nil {
		return err
	}

	// The reference is valid, so an error here means it has neither a tag nor a digest.
	if err := common.ValidateImageHasTagOrDigest(c.Params.Image); err != nil {
		c.Params.Image += ":latest"
	}
	return nil
}
