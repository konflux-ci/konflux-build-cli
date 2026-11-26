package tektonbundle

import (
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"
	"github.com/opencontainers/go-digest"
)

func TestTektonBundlePushValidation(t *testing.T) {
	g := NewWithT(t)
	sourceDir := t.TempDir()
	sourceFile := filepath.Join(sourceDir, "task.yaml")
	g.Expect(os.WriteFile(sourceFile, nil, 0o600)).To(Succeed())

	const taggedImage = "quay.io/mock/bundle:v1"
	digestImage := "quay.io/mock/bundle@" + digest.FromString("bundle").String()
	tests := []struct {
		name      string
		params    TektonBundlePushParams
		wantImage string
		wantErr   string
	}{
		{
			name:      "preserves a digest-pinned image",
			params:    TektonBundlePushParams{Image: digestImage, Source: sourceDir},
			wantImage: digestImage,
		},
		{
			name:    "rejects an unqualified image",
			params:  TektonBundlePushParams{Image: "mock/bundle", Source: sourceDir},
			wantErr: "invalid image",
		},
		{
			name:    "rejects a missing source",
			params:  TektonBundlePushParams{Image: taggedImage, Source: filepath.Join(sourceDir, "missing")},
			wantErr: "checking source directory",
		},
		{
			name:    "rejects a file as the source",
			params:  TektonBundlePushParams{Image: taggedImage, Source: sourceFile},
			wantErr: "is not a directory",
		},
		{
			name: "rejects mixed step includes and excludes",
			params: TektonBundlePushParams{
				Image:               taggedImage,
				Source:              sourceDir,
				StepsImage:          "quay.io/mock/tools:v1",
				StepsImageStepNames: "build,!test",
			},
			wantErr: "cannot mix include and exclude",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			cmd := TektonBundlePush{Params: &tc.params}

			err := cmd.validateParams()

			if tc.wantErr != "" {
				g.Expect(err).To(MatchError(ContainSubstring(tc.wantErr)))
				return
			}
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(cmd.Params.Image).To(Equal(tc.wantImage))
		})
	}
}
