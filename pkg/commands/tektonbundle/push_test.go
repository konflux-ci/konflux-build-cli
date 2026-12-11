package tektonbundle

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/konflux-ci/konflux-build-cli/pkg/cliwrappers"
	"github.com/konflux-ci/konflux-build-cli/pkg/common"
	. "github.com/onsi/gomega"
	"github.com/opencontainers/go-digest"
)

type mockTknCli func(*cliwrappers.TknPushArgs) (string, string, error)

func (m mockTknCli) Push(args *cliwrappers.TknPushArgs) (string, string, error) {
	return m(args)
}

func TestTektonBundlePushRun(t *testing.T) {
	g := NewWithT(t)
	const image = "registry.example.com:5000/team/bundle"
	const revision = "abc123"
	const manifest = `apiVersion: tekton.dev/v1
kind: Task
metadata:
  name: build
  labels:
    app.kubernetes.io/version: "1.0"
spec:
  steps:
    - name: build
      image: busybox
      command: ["true"]
`
	sourceDir := t.TempDir()
	taskPath := filepath.Join(sourceDir, "task.yaml")
	g.Expect(os.WriteFile(taskPath, []byte(manifest), 0o600)).To(Succeed())

	pushedDigest := digest.FromString("pushed bundle").String()
	tkn := mockTknCli(func(args *cliwrappers.TknPushArgs) (string, string, error) {
		g.Expect(args.DestinationImage).To(Equal(image + ":latest"))
		g.Expect(args.EncodedFilenames).To(Equal([]string{taskPath}))
		g.Expect(args.EncodedAnnotations).To(ContainElements(
			"org.opencontainers.image.revision="+revision,
			"org.opencontainers.image.version=1.0",
		))
		return "Pushed Tekton Bundle to " + image + "@" + pushedDigest, "", nil
	})
	resultPath := filepath.Join(t.TempDir(), "IMAGE_REF")
	cmd := TektonBundlePush{
		Params: &TektonBundlePushParams{
			Image:              image,
			Source:             sourceDir,
			Context:            "task.yaml",
			URL:                "https://example.com/team/repo",
			Revision:           revision,
			ResultPathImageRef: resultPath,
		},
		CliWrappers:   TektonBundlePushCliWrappers{TknCli: tkn},
		ResultsWriter: common.NewResultsWriter(),
	}

	g.Expect(cmd.Run()).To(Succeed())
	g.Expect(os.ReadFile(resultPath)).To(Equal([]byte(image + ":latest@" + pushedDigest)))
}

func TestExtractBundleDigest(t *testing.T) {
	const image = "registry.example.com/team/bundle"
	const announcement = "Pushed Tekton Bundle to "
	pushedDigest := digest.FromString("pushed bundle").String()
	otherDigest := digest.FromString("other image").String()
	pushedLine := announcement + image + "@" + pushedDigest

	tests := []struct {
		name       string
		output     string
		wantDigest string
		wantErr    string
	}{
		{
			name:       "ignores a digest from another log line",
			output:     "Resolved " + image + "@" + otherDigest + "\n" + pushedLine,
			wantDigest: pushedDigest,
		},
		{
			name:       "skips an incomplete announcement before the pushed reference",
			output:     announcement + "\n" + pushedLine,
			wantDigest: pushedDigest,
		},
		{
			name:    "rejects a tag-only push announcement",
			output:  announcement + image + ":latest",
			wantErr: "push output does not contain a valid digest",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			got, err := extractBundleDigest(tc.output)
			if tc.wantErr != "" {
				g.Expect(err).To(MatchError(HavePrefix(tc.wantErr)))
				return
			}
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(got).To(Equal(tc.wantDigest))
		})
	}
}

func TestPushBundleRetries(t *testing.T) {
	const image = "registry.example.com/team/bundle:v1"
	pushedDigest := digest.FromString("pushed bundle").String()
	pushErr := errors.New("registry unavailable")
	tests := []struct {
		name           string
		failedAttempts int
		wantAttempts   int
		wantErr        error
	}{
		{name: "succeeds on the second push", failedAttempts: 1, wantAttempts: 2},
		{name: "returns the registry error after three failed pushes", failedAttempts: 3, wantAttempts: 3, wantErr: pushErr},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				g := NewWithT(t)
				attempts := 0
				tkn := mockTknCli(func(*cliwrappers.TknPushArgs) (string, string, error) {
					attempts++
					if attempts <= tc.failedAttempts {
						return "", "", pushErr
					}
					return "Pushed Tekton Bundle to " + image + "@" + pushedDigest, "", nil
				})
				cmd := TektonBundlePush{
					Params:      &TektonBundlePushParams{Image: image},
					CliWrappers: TektonBundlePushCliWrappers{TknCli: tkn},
				}

				result, err := cmd.pushBundle([]string{"task.yaml"}, nil)

				g.Expect(attempts).To(Equal(tc.wantAttempts))
				if tc.wantErr != nil {
					g.Expect(err).To(MatchError(tc.wantErr))
					g.Expect(err).To(MatchError(ContainSubstring(image)))
					return
				}
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(result.ImageDigest).To(Equal(pushedDigest))
			})
		})
	}
}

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
