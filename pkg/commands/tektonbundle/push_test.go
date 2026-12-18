package tektonbundle

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/konflux-ci/konflux-build-cli/pkg/cliwrappers"
	"github.com/konflux-ci/konflux-build-cli/pkg/common"
	"github.com/konflux-ci/konflux-build-cli/pkg/logger"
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
	for _, name := range []string{"README.md", "TROUBLESHOOTING.md", "USAGE.md"} {
		g.Expect(os.WriteFile(filepath.Join(sourceDir, name), nil, 0o600)).To(Succeed())
	}

	pushedDigest := digest.FromString("pushed bundle").String()
	tests := []struct {
		name, remote, expected string
	}{
		{
			name:     "HTTPS with credentials",
			remote:   "https://private-user:private-password@example.com/team/repo?token=private-query#private-fragment",
			expected: "https://example.com/team/repo",
		},
		{
			name:     "absolute SSH URL",
			remote:   "ssh://git@example.com:2222/team%2Frepo.git",
			expected: "ssh://example.com:2222/team%2Frepo.git",
		},
		{
			name:     "SCP with user",
			remote:   "git@github.com:org/repo.git",
			expected: "https://github.com/org/repo",
		},
		{
			name:     "SCP without user",
			remote:   "git.example.com:team/repo.git?private-query#private-fragment",
			expected: "https://git.example.com/team/repo",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			logs := capturePushLogs(t)
			treeURL := tc.expected + "/tree/" + revision + "/task.yaml"
			tkn := mockTknCli(func(args *cliwrappers.TknPushArgs) (string, string, error) {
				g.Expect(args.DestinationImage).To(Equal(image + ":latest"))
				g.Expect(args.EncodedFilenames).To(Equal([]string{taskPath}))
				g.Expect(args.EncodedAnnotations).To(ContainElements(
					"org.opencontainers.image.source="+tc.expected,
					"org.opencontainers.image.url="+treeURL,
					"org.opencontainers.image.documentation="+treeURL+"/README.md",
					"dev.tekton.docs.troubleshooting="+treeURL+"/TROUBLESHOOTING.md",
					"dev.tekton.docs.usage="+treeURL+"/USAGE.md",
					"org.opencontainers.image.revision="+revision,
					"org.opencontainers.image.version=1.0",
				))
				g.Expect(strings.Join(args.EncodedAnnotations, "\n")).NotTo(Or(ContainSubstring("private-"), ContainSubstring("git@")))
				return "Pushed Tekton Bundle to " + image + "@" + pushedDigest, "", nil
			})
			resultPath := filepath.Join(t.TempDir(), "IMAGE_REF")
			cmd := TektonBundlePush{
				Params: &TektonBundlePushParams{
					Image:              image,
					Source:             sourceDir,
					Context:            "task.yaml",
					URL:                tc.remote,
					Revision:           revision,
					ResultPathImageRef: resultPath,
				},
				CliWrappers:   TektonBundlePushCliWrappers{TknCli: tkn},
				ResultsWriter: common.NewResultsWriter(),
			}

			g.Expect(cmd.Run()).To(Succeed())
			g.Expect(logs.String()).To(ContainSubstring("org.opencontainers.image.source=" + tc.expected))
			g.Expect(logs.String()).NotTo(Or(ContainSubstring("private-"), ContainSubstring("git@")))
			g.Expect(os.ReadFile(resultPath)).To(Equal([]byte(image + ":latest@" + pushedDigest)))
		})
	}
}

func TestTektonBundlePushRejectsInvalidURL(t *testing.T) {
	g := NewWithT(t)
	logs := capturePushLogs(t)
	for _, rawURL := range []string{
		"https://private-user:%zz@example.com/repo",
		"private-user:private-password@example.com/repo",
		"private-relative-path",
		"C:/private-repo",
		"ext::private-command",
	} {
		cmd := TektonBundlePush{Params: &TektonBundlePushParams{
			Image: "registry.example.com/team/bundle:v1", Source: t.TempDir(), URL: rawURL,
		}}

		g.Expect(cmd.Run()).To(MatchError("invalid Git repository URL: expected an absolute URL with a host or an SCP-style Git remote"))
		g.Expect(logs.String()).NotTo(ContainSubstring("private-"))
	}
}

func capturePushLogs(t *testing.T) *bytes.Buffer {
	t.Helper()
	previous := logger.Logger.Out
	t.Cleanup(func() { logger.Logger.SetOutput(previous) })
	var logs bytes.Buffer
	logger.Logger.SetOutput(&logs)
	return &logs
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
