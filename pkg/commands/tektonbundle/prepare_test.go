package tektonbundle

import (
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"
	kyaml "sigs.k8s.io/kustomize/kyaml/yaml"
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

	const pipeline = `apiVersion: tekton.dev/v1
kind: Pipeline
metadata:
  name: example
  labels:
    app.kubernetes.io/version: "1.0.0"
`
	const kustomization = `apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
  - pipeline.yaml
patches:
  - target:
      kind: Pipeline
    patch: |
      - op: replace
        path: /kind
        value: Task
      - op: replace
        path: /metadata/labels/app.kubernetes.io~1version
        value: "2.0.0"
`
	g.Expect(os.WriteFile(filepath.Join(sourceDir, "pipeline.yaml"), []byte(pipeline), 0o600)).To(Succeed())
	g.Expect(os.WriteFile(filepath.Join(sourceDir, "kustomization.yaml"), []byte(kustomization), 0o600)).To(Succeed())
	source, err := os.OpenRoot(sourceDir)
	g.Expect(err).NotTo(HaveOccurred())
	t.Cleanup(func() { g.Expect(source.Close()).To(Succeed()) })
	command := TektonBundlePush{Params: &TektonBundlePushParams{}}

	bundle, err := command.prepareBundle(source, []string{"pipeline.yaml"}, t.TempDir())

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(bundle.Version).To(Equal("2.0.0"))
	manifest, err := kyaml.ReadFile(bundle.Files[0])
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(manifest.GetKind()).To(Equal("Task"))
}
