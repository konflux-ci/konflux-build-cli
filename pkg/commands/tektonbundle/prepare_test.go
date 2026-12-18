package tektonbundle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/konflux-ci/konflux-build-cli/pkg/cliwrappers"
	. "github.com/onsi/gomega"
	"github.com/opencontainers/go-digest"
	"sigs.k8s.io/kustomize/kyaml/kio"
)

func TestPrepareBundleUsesSourceRoot(t *testing.T) {
	g := NewWithT(t)
	sourceDir := t.TempDir()
	taskPath := filepath.Join(sourceDir, "task.yaml")
	const task = `apiVersion: tekton.dev/v1
kind: Task
metadata:
  name: example
  labels:
    app.kubernetes.io/version: "1.0.0"
spec:
  steps:
    - name: build
      image: original:v1
`
	g.Expect(os.WriteFile(taskPath, []byte(task), 0o600)).To(Succeed())
	source, err := os.OpenRoot(sourceDir)
	g.Expect(err).NotTo(HaveOccurred())
	t.Cleanup(func() { g.Expect(source.Close()).To(Succeed()) })
	files, err := resolveFiles(source, ".")
	g.Expect(err).NotTo(HaveOccurred())
	command := TektonBundlePush{Params: &TektonBundlePushParams{StepsImage: "replacement:v1"}}

	bundle, err := command.prepareBundle(source, files, t.TempDir())

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(bundle.Files).To(Equal([]string{taskPath}))
	g.Expect(bundle.TaskDir).To(Equal(sourceDir))
	g.Expect(bundle.Version).To(Equal("1.0.0"))
	content, err := os.ReadFile(taskPath)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(string(content)).To(ContainSubstring("image: replacement:v1"))
}

func TestPrepareBundleUsesRenderedKustomization(t *testing.T) {
	g := NewWithT(t)
	sourceDir := t.TempDir()

	const task = `apiVersion: tekton.dev/v1
kind: Task
metadata:
  name: example
  labels:
    app.kubernetes.io/version: "1.0.0"
spec:
  steps:
    - name: build
      image: alpine
`
	const pipeline = `apiVersion: tekton.dev/v1
kind: Pipeline
metadata:
  name: example
  labels:
    app.kubernetes.io/version: "9.0.0"
`
	const kustomization = `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - pipeline.yaml
  - task.yaml
patches:
  - target:
      kind: Task
    patch: |
      - op: replace
        path: /metadata/labels/app.kubernetes.io~1version
        value: "2.0.0"
`
	const version = "2.0.0"
	const script = "#!/bin/sh\necho migrate\n"
	writeMigrationScript(g, sourceDir, version, []byte(script))
	g.Expect(os.WriteFile(filepath.Join(sourceDir, "task.yaml"), []byte(task), 0o600)).To(Succeed())
	g.Expect(os.WriteFile(filepath.Join(sourceDir, "pipeline.yaml"), []byte(pipeline), 0o600)).To(Succeed())
	g.Expect(os.WriteFile(filepath.Join(sourceDir, "kustomization.yaml"), []byte(kustomization), 0o600)).To(Succeed())
	source, err := os.OpenRoot(sourceDir)
	g.Expect(err).NotTo(HaveOccurred())
	t.Cleanup(func() { g.Expect(source.Close()).To(Succeed()) })
	command := TektonBundlePush{Params: &TektonBundlePushParams{}}

	bundle, err := command.prepareBundle(source, []string{"task.yaml"}, t.TempDir())

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(bundle.Version).To(Equal(version))
	g.Expect(bundle.Files).To(HaveLen(1))
	content, err := os.ReadFile(bundle.Files[0])
	g.Expect(err).NotTo(HaveOccurred())
	resources, err := kio.FromBytes(content)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(resources).To(HaveLen(2))
	g.Expect([]string{resources[0].GetKind(), resources[1].GetKind()}).To(ConsistOf("Task", "Pipeline"))

	tag := "migration-" + version + "-" + digest.FromString(script).Encoded() + "-0"
	manifestDigest := digest.FromString("migration manifest").String()
	setMigrationRegistryAuth(t, migrationRegistryAuth)
	command.Params.Image = "registry.example.com/team/bundle:latest"
	command.CliWrappers.OrasCli = mockOrasCli(func(*cliwrappers.OrasPushArgs) (string, string, error) {
		return manifestDigest, "", nil
	})
	migration, err := command.ensureMigration(bundle)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(migration).NotTo(BeNil())
	g.Expect(migration.FilePath).To(Equal(filepath.Join(sourceDir, "migrations", version+".sh")))
	annots, err := assembleAnnotations(sourceInfo{URL: "https://example.com", Revision: "main", Context: "task.yaml"}, bundle, migration)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(annots.values).To(HaveKeyWithValue("org.opencontainers.image.version", version))
	g.Expect(annots.values).To(HaveKeyWithValue("dev.konflux-ci.task.migration.tag", tag))
	g.Expect(annots.values).To(HaveKeyWithValue("dev.konflux-ci.task.migration.digest", manifestDigest))
}

func TestPrepareBundleKustomizationDeterminesBundleContents(t *testing.T) {
	g := NewWithT(t)
	sourceDir := t.TempDir()
	for _, dir := range []string{"overlay", "other"} {
		g.Expect(os.Mkdir(filepath.Join(sourceDir, dir), 0o700)).To(Succeed())
	}
	for _, path := range []string{"overlay/build.yaml", "overlay/debug.yaml", "other/release.yaml"} {
		name := filepath.Base(path)
		pipeline := "apiVersion: tekton.dev/v1\nkind: Pipeline\nmetadata:\n  name: " + strings.TrimSuffix(name, ".yaml") + "\n"
		g.Expect(os.WriteFile(filepath.Join(sourceDir, path), []byte(pipeline), 0o600)).To(Succeed())
	}
	writeSourceKustomization(t, filepath.Join(sourceDir, "overlay"), []string{"build.yaml", "debug.yaml"})
	source, err := os.OpenRoot(sourceDir)
	g.Expect(err).NotTo(HaveOccurred())
	t.Cleanup(func() { g.Expect(source.Close()).To(Succeed()) })

	for _, tc := range []struct {
		name     string
		context  string
		selected []string
	}{
		{"selected resource in another directory", "overlay/build.yaml,other/release.yaml", []string{"overlay/build.yaml", "other/release.yaml"}},
		{"excluded resource referenced by the Kustomization", "overlay,!overlay/debug.yaml", []string{"overlay/build.yaml", "overlay/kustomization.yaml"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			files, err := resolveFiles(source, tc.context)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(files).To(Equal(tc.selected))

			command := TektonBundlePush{Params: &TektonBundlePushParams{Context: tc.context}}
			bundle, err := command.prepareBundle(source, files, t.TempDir())
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(bundle.Files).To(HaveLen(1))
			content, err := os.ReadFile(bundle.Files[0])
			g.Expect(err).NotTo(HaveOccurred())
			resources, err := kio.FromBytes(content)
			g.Expect(err).NotTo(HaveOccurred())
			var names []string
			for _, resource := range resources {
				names = append(names, resource.GetName())
			}
			g.Expect(names).To(ConsistOf("build", "debug"))
		})
	}
}

func TestPrepareBundleReportsKustomizationDiscoveryErrors(t *testing.T) {
	g := NewWithT(t)
	sourceDir := t.TempDir()
	g.Expect(os.WriteFile(filepath.Join(sourceDir, "pipeline.yaml"), []byte("kind: Pipeline\n"), 0o600)).To(Succeed())
	const name = "kustomization.yaml"
	g.Expect(os.Symlink(name, filepath.Join(sourceDir, name))).To(Succeed())
	source, err := os.OpenRoot(sourceDir)
	g.Expect(err).NotTo(HaveOccurred())
	t.Cleanup(func() { g.Expect(source.Close()).To(Succeed()) })
	command := TektonBundlePush{Params: &TektonBundlePushParams{}}

	bundle, err := command.prepareBundle(source, []string{"pipeline.yaml"}, t.TempDir())

	g.Expect(err).To(MatchError(ContainSubstring("checking source kustomization")))
	g.Expect(bundle.Files).To(BeEmpty())
}
