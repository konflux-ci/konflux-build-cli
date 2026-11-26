package cliwrappers_test

import (
	"errors"
	"os"
	"os/exec"
	"testing"

	. "github.com/onsi/gomega"

	"github.com/konflux-ci/konflux-build-cli/pkg/cliwrappers"
)

func TestNewTknCli_MissingExecutable(t *testing.T) {
	g := NewWithT(t)
	t.Setenv("PATH", t.TempDir())

	tknCli, err := cliwrappers.NewTknCli(&mockExecutor{})

	g.Expect(tknCli).To(BeNil())
	g.Expect(err).To(MatchError(
		`required executable "tkn" not found in PATH`,
	))
}

// TestTknCli_PushRejectsQuotedEmptyFilename checks that an empty CSV field fails before tkn runs.
func TestTknCli_PushRejectsQuotedEmptyFilename(t *testing.T) {
	g := NewWithT(t)
	executor := &mockExecutor{executeFunc: func(cliwrappers.Cmd) (string, string, int, error) {
		t.Fatal("tkn ran with an empty filename")
		return "", "", 0, nil
	}}
	tknCli := &cliwrappers.TknCli{Executor: executor}

	_, _, err := tknCli.Push(&cliwrappers.TknPushArgs{
		DestinationImage: "registry.example.com/org/bundle:latest",
		EncodedFilenames: []string{`""`},
	})

	g.Expect(err).To(MatchError("bundle filename must not be empty"))
}

func TestTknCli_PushUsesDockerConfigDir(t *testing.T) {
	g := NewWithT(t)

	t.Setenv("DOCKER_CONFIG", "/old/config")
	configDir := t.TempDir()
	inheritedPath := os.Getenv("PATH")
	executed := false
	executor := &mockExecutor{
		executeFunc: func(cmd cliwrappers.Cmd) (string, string, int, error) {
			executed = true
			// Environ applies os/exec's last-value-wins behavior for duplicate keys.
			child := &exec.Cmd{Env: cmd.Env}
			env := child.Environ()
			g.Expect(env).To(ContainElement("DOCKER_CONFIG=" + configDir))
			g.Expect(env).NotTo(ContainElement("DOCKER_CONFIG=/old/config"))
			g.Expect(env).To(ContainElement("PATH=" + inheritedPath))
			g.Expect(os.Getenv("DOCKER_CONFIG")).To(Equal("/old/config"))

			return "", "", 0, nil
		},
	}

	tknCli := &cliwrappers.TknCli{Executor: executor}

	_, _, err := tknCli.Push(&cliwrappers.TknPushArgs{
		DestinationImage: "registry.example.com/org/bundle:latest",
		EncodedFilenames: []string{"tasks/build.yaml"},
		DockerConfigDir:  configDir,
	})

	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(executed).To(BeTrue())
	g.Expect(os.Getenv("DOCKER_CONFIG")).To(Equal("/old/config"))
}

func TestTknCli_PushReturnsExecutionError(t *testing.T) {
	g := NewWithT(t)
	executionErr := errors.New("process failed")
	executor := &mockExecutor{
		executeFunc: func(cmd cliwrappers.Cmd) (string, string, int, error) {
			return "partial output", "auth failed", 1, executionErr
		},
	}
	tknCli := &cliwrappers.TknCli{Executor: executor}

	stdout, stderr, err := tknCli.Push(&cliwrappers.TknPushArgs{
		DestinationImage: "registry.example.com/org/bundle:latest",
		EncodedFilenames: []string{"tasks/build.yaml"},
	})

	g.Expect(stdout).To(Equal("partial output"))
	g.Expect(stderr).To(Equal("auth failed"))
	g.Expect(err).To(HaveOccurred())
	g.Expect(err.Error()).To(ContainSubstring("exit code 1"))
	g.Expect(errors.Is(err, executionErr)).To(BeTrue())
}
