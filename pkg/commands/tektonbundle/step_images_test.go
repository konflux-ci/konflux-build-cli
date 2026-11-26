package tektonbundle

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	. "github.com/onsi/gomega"
	"sigs.k8s.io/kustomize/kyaml/kio"
	"sigs.k8s.io/kustomize/kyaml/yaml"
)

func TestApplyStepImageOverrides(t *testing.T) {
	const original = `apiVersion: tekton.dev/v1
kind: Task
metadata:
  name: example
spec:
  steps:
    - name: build
      image: ubuntu
    - name: test
      image: alpine
    - name: script
      script: echo no image
---
apiVersion: tekton.dev/v1
kind: Task
metadata:
  name: second
spec:
  steps:
    - name: publish
      image: busybox
`
	tests := []struct {
		name     string
		selector string
		want     map[string]string
	}{
		{
			name: "empty selector replaces all images",
			want: map[string]string{"build": "replacement", "test": "replacement", "publish": "replacement"},
		},
		{
			name:     "include selector replaces matching steps",
			selector: "build,publish",
			want:     map[string]string{"build": "replacement", "test": "alpine", "publish": "replacement"},
		},
		{
			name:     "exclude selector replaces other steps",
			selector: "!build !publish",
			want:     map[string]string{"build": "ubuntu", "test": "replacement", "publish": "busybox"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := NewWithT(t)
			inputDir := t.TempDir()
			inputPath := filepath.Join(inputDir, "task.yaml")
			g.Expect(os.WriteFile(inputPath, []byte(original), 0o600)).To(Succeed())
			source, err := os.OpenRoot(inputDir)
			g.Expect(err).NotTo(HaveOccurred())
			t.Cleanup(func() { g.Expect(source.Close()).To(Succeed()) })
			workDir := t.TempDir()

			override, err := newStepImageOverride("replacement", tt.selector)
			g.Expect(err).NotTo(HaveOccurred())
			files, err := applyStepImageOverrides(source, []string{"task.yaml"}, override, workDir)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(files).To(HaveLen(1))
			g.Expect(files[0]).NotTo(Equal(inputPath))

			updated, err := os.ReadFile(files[0])
			g.Expect(err).NotTo(HaveOccurred())
			resources, err := (&kio.ByteReader{Reader: strings.NewReader(string(updated))}).Read()
			g.Expect(err).NotTo(HaveOccurred())
			got := make(map[string]string)
			for _, resource := range resources {
				steps, err := resource.Pipe(yaml.Lookup("spec", "steps"))
				g.Expect(err).NotTo(HaveOccurred())
				elements, err := steps.Elements()
				g.Expect(err).NotTo(HaveOccurred())
				for _, step := range elements {
					name, err := step.Pipe(yaml.Lookup("name"))
					g.Expect(err).NotTo(HaveOccurred())
					image, err := step.Pipe(yaml.Lookup("image"))
					g.Expect(err).NotTo(HaveOccurred())
					if image != nil {
						got[name.YNode().Value] = image.YNode().Value
					}
				}
			}
			g.Expect(got).To(Equal(tt.want))

			originalAfter, err := os.ReadFile(inputPath)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(string(originalAfter)).To(Equal(original))
		})
	}
}

func TestApplyStepImageOverridesInPlaceStagesAllFiles(t *testing.T) {
	g := NewWithT(t)
	sourceDir := t.TempDir()
	firstPath := filepath.Join(sourceDir, "first.yaml")
	secondPath := filepath.Join(sourceDir, "second.yaml")
	const original = "kind: Task\nspec:\n  steps:\n    - name: build\n      image: original:v1\n"
	g.Expect(os.WriteFile(firstPath, []byte(original), 0o600)).To(Succeed())
	g.Expect(os.WriteFile(secondPath, []byte("kind: [invalid\n"), 0o600)).To(Succeed())
	source, err := os.OpenRoot(sourceDir)
	g.Expect(err).NotTo(HaveOccurred())
	t.Cleanup(func() { g.Expect(source.Close()).To(Succeed()) })
	override, err := newStepImageOverride("replacement:v1", "")
	g.Expect(err).NotTo(HaveOccurred())

	err = applyStepImageOverridesInPlace(source, []string{"first.yaml", "second.yaml"}, override, t.TempDir())

	g.Expect(err).To(MatchError(ContainSubstring("decoding task file")))
	contents, err := os.ReadFile(firstPath)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(string(contents)).To(Equal(original))
}

func TestApplyStepImageOverridesInPlaceConfinesSourceAccess(t *testing.T) {
	const original = "kind: Task\nspec:\n  steps:\n    - name: build\n      image: original:v1\n"
	for _, test := range []struct {
		name     string
		redirect bool
	}{
		{name: "updates a selected source file"},
		{name: "rejects a symlink introduced after selection", redirect: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			g := NewWithT(t)
			parent := t.TempDir()
			sourceDir := filepath.Join(parent, "source")
			sourceFile := filepath.Join(sourceDir, "task.yaml")
			outsideFile := filepath.Join(parent, "outside.yaml")
			g.Expect(os.Mkdir(sourceDir, 0o755)).To(Succeed())
			g.Expect(os.WriteFile(sourceFile, []byte(original), 0o600)).To(Succeed())
			g.Expect(os.WriteFile(outsideFile, []byte(original), 0o600)).To(Succeed())
			t.Chdir(parent)
			source, err := os.OpenRoot("source")
			g.Expect(err).NotTo(HaveOccurred())
			t.Cleanup(func() { g.Expect(source.Close()).To(Succeed()) })
			files, err := resolveFiles(source, "task.yaml")
			g.Expect(err).NotTo(HaveOccurred())
			override, err := newStepImageOverride("replacement:v1", "")
			g.Expect(err).NotTo(HaveOccurred())
			if test.redirect {
				g.Expect(os.Remove(sourceFile)).To(Succeed())
				g.Expect(os.Symlink(filepath.Join("..", "outside.yaml"), sourceFile)).To(Succeed())
			}

			err = applyStepImageOverridesInPlace(source, files, override, t.TempDir())

			if test.redirect {
				g.Expect(err).To(MatchError(ContainSubstring("reading task file")))
			} else {
				g.Expect(err).NotTo(HaveOccurred())
				contents, err := os.ReadFile(sourceFile)
				g.Expect(err).NotTo(HaveOccurred())
				g.Expect(string(contents)).To(ContainSubstring("image: replacement:v1"))
			}
			contents, err := os.ReadFile(outsideFile)
			g.Expect(err).NotTo(HaveOccurred())
			g.Expect(string(contents)).To(Equal(original))
		})
	}
}
