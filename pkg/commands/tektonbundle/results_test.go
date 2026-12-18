package tektonbundle

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/konflux-ci/konflux-build-cli/pkg/common"
	. "github.com/onsi/gomega"
)

func TestWriteBundleResults(t *testing.T) {
	const imageURL = "registry.example.com/team/bundle:latest"
	const imageDigest = "sha256:e7afdb605d0685d214876ae9d13ae0cc15da3a766be86e919fecee4032b9783b"
	result := TektonBundlePushResult{
		ImageURL:    imageURL,
		ImageDigest: imageDigest,
		ImageRef:    imageURL + "@" + imageDigest,
	}
	jsonErr := errors.New("cannot encode result")
	tests := []struct {
		name       string
		jsonErr    error
		wantWrites int
		wantErr    string
	}{
		{name: "writes all results and prints JSON", wantWrites: 3},
		{name: "creating JSON fails", jsonErr: jsonErr, wantErr: "creating bundle push result JSON: cannot encode result"},
		{name: "writing image URL fails", wantErr: "writing bundle image URL result"},
		{name: "writing image digest fails", wantWrites: 1, wantErr: "writing bundle image digest result"},
		{name: "writing image reference fails", wantWrites: 2, wantErr: "writing bundle image reference result"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			dir := t.TempDir()
			paths := []string{
				filepath.Join(dir, "image-url"),
				filepath.Join(dir, "image-digest"),
				filepath.Join(dir, "image-ref"),
			}
			var writer common.ResultsWriterInterface = common.NewResultsWriter()
			if tc.jsonErr != nil {
				writer = &failingBundleJSONWriter{err: tc.jsonErr}
			} else if tc.wantErr != "" {
				paths[tc.wantWrites] = filepath.Join(dir, "missing-directory", filepath.Base(paths[tc.wantWrites]))
			}
			cmd := TektonBundlePush{
				Params: &TektonBundlePushParams{
					ResultPathImageURL:    paths[0],
					ResultPathImageDigest: paths[1],
					ResultPathImageRef:    paths[2],
				},
				ResultsWriter: writer,
			}

			stdout, err := os.Create(filepath.Join(dir, "stdout"))
			g.Expect(err).NotTo(HaveOccurred())
			previous := os.Stdout
			os.Stdout = stdout
			defer func() {
				os.Stdout = previous
				_ = stdout.Close()
			}()

			writeErr := cmd.writeResults(result)

			printed, err := os.ReadFile(stdout.Name())
			g.Expect(err).NotTo(HaveOccurred())
			if tc.wantErr == "" {
				g.Expect(writeErr).NotTo(HaveOccurred())
				var output map[string]string
				g.Expect(json.Unmarshal(printed, &output)).To(Succeed())
				g.Expect(output).To(Equal(map[string]string{
					"image_url":    result.ImageURL,
					"image_digest": result.ImageDigest,
					"image_ref":    result.ImageRef,
				}))
			} else {
				g.Expect(writeErr).To(MatchError(HavePrefix(tc.wantErr)))
				if tc.jsonErr != nil {
					g.Expect(writeErr).To(MatchError(tc.jsonErr))
				} else {
					g.Expect(writeErr).To(MatchError(os.ErrNotExist))
				}
				g.Expect(printed).To(BeEmpty())
			}
			wantValues := []string{result.ImageURL, result.ImageDigest, result.ImageRef}
			for i, path := range paths {
				value, err := os.ReadFile(path)
				if i < tc.wantWrites {
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(string(value)).To(Equal(wantValues[i]), "result file %s", path)
				} else {
					g.Expect(err).To(MatchError(os.ErrNotExist), "result file %s", path)
				}
			}
		})
	}
}

type failingBundleJSONWriter struct {
	common.ResultsWriter
	err error
}

func (w *failingBundleJSONWriter) CreateResultJson(any) (string, error) {
	return "", w.err
}
