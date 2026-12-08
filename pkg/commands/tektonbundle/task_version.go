package tektonbundle

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"go.yaml.in/yaml/v3"
	kyaml "sigs.k8s.io/kustomize/kyaml/yaml"
)

const labelActualTaskVersion = "app.kubernetes.io/version"
const taskKind = "Task"

// readBundleVersion uses the first Task's version when reading a rendered bundle.
// For other inputs, it uses the version labels in document order.
func readBundleVersion(taskFile string, rendered bool) (string, error) {
	version, err := getTaskVersion(taskFile, rendered)
	if err != nil {
		return "", fmt.Errorf("reading task version: %w", err)
	}
	if version == "" {
		manifest, err := kyaml.ReadFile(taskFile)
		if err != nil {
			return "", fmt.Errorf("reading bundle file %q: %w", taskFile, err)
		}
		if manifest.GetKind() == taskKind {
			return "", fmt.Errorf("label %q is not set in task file %q", labelActualTaskVersion, taskFile)
		}
	}
	return version, nil
}

func getTaskVersion(taskFile string, preferTaskVersion bool) (string, error) {
	// #nosec G304 -- reading caller-selected task files is required by this command.
	task, err := os.ReadFile(taskFile)
	if err != nil {
		return "", fmt.Errorf("reading task file: %w", err)
	}

	var versions []string
	var firstTaskVersion string
	decoder := yaml.NewDecoder(bytes.NewReader(task))
	for {
		var manifest struct {
			Kind     string `yaml:"kind"`
			Metadata struct {
				Labels map[string]string `yaml:"labels"`
			} `yaml:"metadata"`
		}
		if err := decoder.Decode(&manifest); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			return "", fmt.Errorf("parsing task file: %w", err)
		}

		version := strings.Join(strings.Fields(manifest.Metadata.Labels[labelActualTaskVersion]), "")
		if preferTaskVersion && manifest.Kind == taskKind && firstTaskVersion == "" {
			if version == "" {
				return "", fmt.Errorf("label %q is not set in task file %q", labelActualTaskVersion, taskFile)
			}
			firstTaskVersion = version
		}
		versions = append(versions, version)
	}

	if firstTaskVersion != "" {
		return firstTaskVersion, nil
	}
	return strings.Join(versions, "---"), nil
}
