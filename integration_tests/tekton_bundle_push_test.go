package integration_tests

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	. "github.com/onsi/gomega"
	ocidigest "github.com/opencontainers/go-digest"
	imagespecv1 "github.com/opencontainers/image-spec/specs-go/v1"

	. "github.com/konflux-ci/konflux-build-cli/integration_tests/framework"
)

// Reimplements the ShellSpec cases from
// https://github.com/konflux-ci/build-definitions/blob/f3b87b703732efa79a19a331d47339ae586d2b40/task/tkn-bundle/0.2/spec/tkn-bundle_spec.sh.

const replacementStepImage = "registry.io/repository/replaced:latest"

type TektonBundlePushParams struct {
	Image      string
	SourceDir  string // Host directory containing the bundle source.
	Home       string
	URL        string
	Revision   string
	Context    string
	StepsImage string
	StepNames  string
}

type TektonBundlePushResults struct {
	Stderr      string
	ImageDigest string
	ImageURL    string
	ImageRef    string
}

func RunTektonBundlePush(params TektonBundlePushParams, imageRegistry ImageRegistry) (TektonBundlePushResults, error) {
	const source = "/tmp/source"
	const digestPath = "/tmp/result-image-digest"
	const urlPath = "/tmp/result-image-url"
	const refPath = "/tmp/result-image-ref"

	var results TektonBundlePushResults
	container := NewBuildCliRunnerContainer("tekton-bundle-push", TaskRunnerImageRef)
	defer container.DeleteIfExists()
	if params.Home != "" {
		container.AddEnv("HOME", params.Home)
	}
	if err := container.StartWithRegistryIntegration(imageRegistry); err != nil {
		return results, fmt.Errorf("starting bundle push container: %w", err)
	}
	if err := container.CopyFileIntoContainer(params.SourceDir, source); err != nil {
		return results, fmt.Errorf("copying bundle source: %w", err)
	}

	args := []string{
		"tkn-bundle", "push",
		"--image", params.Image,
		"--source", source,
		"--url", params.URL,
		"--revision", params.Revision,
		"--result-path-image-digest", digestPath,
		"--result-path-image-url", urlPath,
		"--result-path-image-ref", refPath,
	}
	if params.Context != "" {
		args = append(args, "--context", params.Context)
	}
	if params.StepsImage != "" {
		args = append(args, "--steps-image", params.StepsImage)
	}
	if params.StepNames != "" {
		args = append(args, "--steps-image-step-names", params.StepNames)
	}

	var err error
	_, results.Stderr, err = container.ExecuteBuildCliWithOutput(args...)
	if err != nil {
		return results, err
	}

	results.ImageDigest, err = container.GetTaskResultValue(digestPath)
	if err != nil {
		return results, fmt.Errorf("reading image digest result: %w", err)
	}
	results.ImageURL, err = container.GetTaskResultValue(urlPath)
	if err != nil {
		return results, fmt.Errorf("reading image URL result: %w", err)
	}
	results.ImageRef, err = container.GetTaskResultValue(refPath)
	if err != nil {
		return results, fmt.Errorf("reading image reference result: %w", err)
	}
	return results, nil
}

func TestTektonBundlePush(t *testing.T) {
	SetupGomega(t)
	imageRegistry := SetupImageRegistry(t)
	fixturesDir := filepath.Join(FindRepoRoot(), "integration_tests", "tkn-bundle")
	defaultSource := prepareTaskFixtures(t, fixturesDir)
	defaultTasks := []string{"test1", "test2", "test3"}

	tests := []struct {
		name            string
		untagged        bool
		context         string
		home            string
		stepsImage      string
		stepNames       string
		sourceDir       string
		wantTasks       []string
		wantSteps       []string // step=image pairs read back from the pushed bundle
		wantAnnotations map[string]string
		wantExitCode    int
		wantErr         string
	}{
		{name: "push untagged bundle to latest", untagged: true, wantTasks: defaultTasks},
		{
			name:      "push Tasks from directory context",
			context:   "sub",
			wantTasks: []string{"test3"},
		},
		{
			name:      "push Task from file context",
			context:   "test2.yml",
			wantTasks: []string{"test2"},
		},
		{
			name:      "push Tasks from file and directory context",
			context:   "test2.yml,sub",
			wantTasks: []string{"test2", "test3"},
		},
		{
			name:      "push Tasks from negated context",
			context:   "!sub",
			wantTasks: []string{"test1", "test2"},
		},
		{
			name:    "write manifest annotations with Task descriptions",
			context: "test1.yaml,test2.yml",
			wantAnnotations: map[string]string{
				"org.opencontainers.image.source":      "https://example.com",
				"org.opencontainers.image.revision":    "main",
				"org.opencontainers.image.url":         "https://example.com/tree/main/test1.yaml,test2.yml",
				"org.opencontainers.image.version":     "0.1",
				"org.opencontainers.image.description": "Build the application\n---\nRun integration checks",
			},
		},
		{
			// Step image override applies before Kustomize renders the Task, so the patch wins.
			name:       "apply step image override before Kustomization",
			sourceDir:  fixturesDir,
			context:    "kustomized-task/kustomization.yaml,kustomized-task/task.yaml",
			stepsImage: replacementStepImage,
			stepNames:  "build",
			wantTasks:  []string{"kustomized"},
			wantSteps:  []string{"build=alpine"},
			wantAnnotations: map[string]string{
				"org.opencontainers.image.version":     "2.0",
				"org.opencontainers.image.description": "Rendered description",
			},
		},
		{
			// Registry authentication is injected into HOME by the runner, so HOME must be writable.
			name:      "push with custom HOME",
			home:      "/tmp/summer-home",
			wantTasks: defaultTasks,
		},
		{
			name:       "replace all step images",
			stepsImage: replacementStepImage,
			wantSteps: []string{
				"build=" + replacementStepImage, "test=" + replacementStepImage,
				"test2-step=" + replacementStepImage, "test3-step=" + replacementStepImage,
			},
		},
		{
			name:       "replace named step image",
			stepsImage: replacementStepImage,
			stepNames:  "build",
			wantSteps: []string{
				"build=" + replacementStepImage, "test=alpine", "test2-step=ubuntu", "test3-step=ubuntu",
			},
		},
		{
			name:       "replace comma-separated step images",
			stepsImage: replacementStepImage,
			stepNames:  "build,test",
			wantSteps: []string{
				"build=" + replacementStepImage, "test=" + replacementStepImage,
				"test2-step=ubuntu", "test3-step=ubuntu",
			},
		},
		{
			name:       "replace space-separated step images",
			stepsImage: replacementStepImage,
			stepNames:  "build test",
			wantSteps: []string{
				"build=" + replacementStepImage, "test=" + replacementStepImage,
				"test2-step=ubuntu", "test3-step=ubuntu",
			},
		},
		{
			name:       "exclude single step image",
			stepsImage: replacementStepImage,
			stepNames:  "!build",
			wantSteps: []string{
				"build=ubuntu", "test=" + replacementStepImage,
				"test2-step=" + replacementStepImage, "test3-step=" + replacementStepImage,
			},
		},
		{
			name:       "exclude multiple step images",
			stepsImage: replacementStepImage,
			stepNames:  "!build,!test",
			wantSteps: []string{
				"build=ubuntu", "test=alpine",
				"test2-step=" + replacementStepImage, "test3-step=" + replacementStepImage,
			},
		},
		{
			name:       "nonexistent step name leaves images unchanged",
			stepsImage: replacementStepImage,
			stepNames:  "nonexistent",
			wantSteps: []string{
				"build=ubuntu", "test=alpine", "test2-step=ubuntu", "test3-step=ubuntu",
			},
		},
		{
			name:         "mixed include and exclude step names fail",
			stepsImage:   replacementStepImage,
			stepNames:    "build,!test",
			wantExitCode: 1,
			wantErr:      "STEPS_IMAGE_STEP_NAMES cannot mix include and exclude (!) entries",
		},
	}

	reader := NewTestRunnerContainer("tekton-bundle-reader", TaskRunnerImageRef)
	reader.AddNetwork("host")
	t.Cleanup(func() { reader.DeleteIfExists() })
	Expect(reader.StartWithRegistryIntegration(imageRegistry)).To(Succeed())

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			SetupGomega(t)

			source := tc.sourceDir
			if source == "" {
				source = defaultSource
			}

			imageRepo := imageRegistry.GetTestNamespace() + "test-tekton-bundle"
			tag := "latest"
			image := imageRepo
			if !tc.untagged {
				tag = GenerateUniqueTag(t)
				image = imageRepo + ":" + tag
			}
			results, err := RunTektonBundlePush(TektonBundlePushParams{
				Image:      image,
				SourceDir:  source,
				Home:       tc.home,
				URL:        "https://example.com",
				Revision:   "main",
				Context:    tc.context,
				StepsImage: tc.stepsImage,
				StepNames:  tc.stepNames,
			}, imageRegistry)

			if tc.wantExitCode != 0 {
				exitErr, ok := errors.AsType[*exec.ExitError](err)
				Expect(ok).To(BeTrue(), "expected a command exit error, got %v", err)
				Expect(exitErr.ExitCode()).To(Equal(tc.wantExitCode))
				Expect(results.Stderr).To(ContainSubstring(tc.wantErr))
				return
			}
			Expect(err).To(Succeed(), "stderr: %s", results.Stderr)

			manifest, manifestDigest := readTektonBundleManifest(t, imageRegistry, imageRepo, tag)
			wantImageURL := imageRepo + ":" + tag
			wantImageRef := wantImageURL + "@" + manifestDigest.String()
			Expect(results.ImageDigest).To(Equal(manifestDigest.String()))
			Expect(results.ImageURL).To(Equal(wantImageURL))
			Expect(results.ImageRef).To(Equal(wantImageRef))

			for key, value := range tc.wantAnnotations {
				Expect(manifest.Annotations).To(HaveKeyWithValue(key, value))
			}

			if tc.wantTasks != nil || tc.wantSteps != nil {
				tasks, steps := readTektonBundleTasks(t, reader, imageRepo+"@"+manifestDigest.String())
				if tc.wantTasks != nil {
					Expect(tasks).To(ConsistOf(tc.wantTasks))
				}
				if tc.wantSteps != nil {
					Expect(steps).To(ConsistOf(tc.wantSteps))
				}
			}
		})
	}
}

func readTektonBundleTasks(t *testing.T, container *TestRunnerContainer, imageRef string) (taskNames, stepImages []string) {
	t.Helper()
	objects, stderr, err := container.ExecuteCommandWithOutput("tkn", "bundle", "list", imageRef, "task", "-o=json")
	Expect(err).To(Succeed(), "stderr: %s", stderr)

	// tkn prints each Task as a separate JSON document.
	decoder := json.NewDecoder(strings.NewReader(objects))
	for {
		var task struct {
			Metadata struct {
				Name string `json:"name"`
			} `json:"metadata"`
			Spec struct {
				Steps []struct {
					Name  string `json:"name"`
					Image string `json:"image"`
				} `json:"steps"`
			} `json:"spec"`
		}
		err := decoder.Decode(&task)
		if errors.Is(err, io.EOF) {
			return taskNames, stepImages
		}
		Expect(err).To(Succeed())
		taskNames = append(taskNames, task.Metadata.Name)
		for _, step := range task.Spec.Steps {
			stepImages = append(stepImages, step.Name+"="+step.Image)
		}
	}
}

// Stage both YAML extensions and a nested Task for the context selection cases.
func prepareTaskFixtures(t *testing.T, fixturesDir string) string {
	t.Helper()
	source := t.TempDir()
	Expect(os.Mkdir(filepath.Join(source, "sub"), 0o755)).To(Succeed())
	for fixture, destination := range map[string]string{
		"test1.yaml": "test1.yaml",
		"test2.yaml": "test2.yml",
		"test3.yaml": "sub/test3.yaml",
	} {
		contents, err := os.ReadFile(filepath.Join(fixturesDir, fixture))
		Expect(err).To(Succeed())
		Expect(os.WriteFile(filepath.Join(source, destination), contents, 0o644)).To(Succeed())
	}
	return source
}

func readTektonBundleManifest(t *testing.T, registry ImageRegistry, imageRepo, tag string) (imagespecv1.Manifest, ocidigest.Digest) {
	t.Helper()
	data, err := GetImageManifest(registry, imageRepo, tag)
	Expect(err).To(Succeed())
	var manifest imagespecv1.Manifest
	Expect(json.Unmarshal(data, &manifest)).To(Succeed())
	return manifest, ocidigest.FromBytes(data)
}

// publishes a migration script once, reuses it for identical content, and publishes a new
// migration image when the script changes.
func TestTektonBundlePush_MigrationImageLifecycle(t *testing.T) {
	SetupGomega(t)

	imageRegistry := SetupImageRegistry(t)

	source := t.TempDir()
	taskDir := filepath.Join(source, "migration-task")
	const taskVersion = "1.2.3"
	migrationPath := filepath.Join(taskDir, "migrations", taskVersion+".sh")
	const tagAnnotation = "dev.konflux-ci.task.migration.tag"
	const digestAnnotation = "dev.konflux-ci.task.migration.digest"
	scriptHeader := "#!/bin/sh\n# " + GenerateUniqueTag(t) + "\n"
	originalScript := scriptHeader + "echo original\n"
	changedScript := scriptHeader + "echo changed\n"
	Expect(os.MkdirAll(filepath.Dir(migrationPath), 0o755)).To(Succeed())
	Expect(os.WriteFile(filepath.Join(taskDir, "task.yaml"), []byte(`apiVersion: tekton.dev/v1
kind: Task
metadata:
  name: migration-task
  labels:
    app.kubernetes.io/version: "`+taskVersion+`"
spec:
  steps:
    - name: build
      image: ubuntu
`), 0o644)).To(Succeed())
	Expect(os.WriteFile(migrationPath, []byte(originalScript), 0o644)).To(Succeed())

	imageRepo := imageRegistry.GetTestNamespace() + "test-tekton-bundle-migration"
	pushAndReadAnnotations := func(bundleTag string) map[string]string {
		t.Helper()
		results, err := RunTektonBundlePush(TektonBundlePushParams{
			Image:     imageRepo + ":" + bundleTag,
			SourceDir: source,
			URL:       "https://example.com",
			Revision:  "main",
			Context:   "migration-task",
		}, imageRegistry)
		Expect(err).To(Succeed(), "stderr: %s", results.Stderr)

		manifest, _ := readTektonBundleManifest(t, imageRegistry, imageRepo, bundleTag)
		return manifest.Annotations
	}

	first := pushAndReadAnnotations(GenerateUniqueTag(t))
	firstTag, firstDigest := first[tagAnnotation], first[digestAnnotation]
	firstTimestamp := assertMigrationManifest(t, imageRegistry, imageRepo, taskVersion, firstTag, firstDigest, originalScript)

	// Reuse searches the tag list, which can lag behind a successful manifest read.
	Eventually(func() ([]string, error) {
		return ListImageTags(imageRegistry, imageRepo)
	}, 3*time.Minute, 2*time.Second).Should(ContainElement(firstTag))

	// A new publish in a later second would generate a different tag.
	Eventually(func() int64 { return time.Now().Unix() }, 2*time.Second).Should(BeNumerically(">", firstTimestamp))
	second := pushAndReadAnnotations(GenerateUniqueTag(t))
	Expect(second).To(HaveKeyWithValue(tagAnnotation, firstTag))
	Expect(second).To(HaveKeyWithValue(digestAnnotation, firstDigest))

	Expect(os.WriteFile(migrationPath, []byte(changedScript), 0o644)).To(Succeed())
	third := pushAndReadAnnotations(GenerateUniqueTag(t))
	changedTag, changedDigest := third[tagAnnotation], third[digestAnnotation]
	Expect(changedTag).ToNot(Equal(firstTag))
	Expect(changedDigest).ToNot(Equal(firstDigest))
	assertMigrationManifest(t, imageRegistry, imageRepo, taskVersion, changedTag, changedDigest, changedScript)
}

func assertMigrationManifest(t *testing.T, registry ImageRegistry, imageRepo, taskVersion, tag, expectedDigest, script string) int64 {
	t.Helper()
	scriptDigest := ocidigest.FromString(script)
	tagPrefix := "migration-" + taskVersion + "-" + scriptDigest.Encoded() + "-"
	Expect(tag).To(HavePrefix(tagPrefix))
	timestamp, err := strconv.ParseInt(strings.TrimPrefix(tag, tagPrefix), 10, 64)
	Expect(err).To(Succeed())

	manifest, manifestDigest := readTektonBundleManifest(t, registry, imageRepo, tag)
	Expect(manifestDigest.String()).To(Equal(expectedDigest))
	Expect(manifest.Annotations).To(HaveKeyWithValue("dev.konflux-ci.task.is-migration", "true"))
	Expect(manifest.Layers).To(HaveLen(1))
	Expect(manifest.Layers[0].Digest).To(Equal(scriptDigest))
	return timestamp
}
