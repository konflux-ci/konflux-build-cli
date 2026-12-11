package cmd

import (
	tknbundle "github.com/konflux-ci/konflux-build-cli/cmd/tektonbundle"
	"github.com/spf13/cobra"
)

var tektonBundleGroup = &cobra.Command{
	Use:    "tkn-bundle",
	Short:  "A sub command group to work with Tekton bundles",
	Hidden: false,
}

func init() {
	tektonBundleGroup.AddCommand(tknbundle.TektonBundlePushCmd)
}
