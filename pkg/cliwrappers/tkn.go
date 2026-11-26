package cliwrappers

import (
	"errors"
	"fmt"
	"os"
	"strings"

	l "github.com/konflux-ci/konflux-build-cli/pkg/logger"
)

const tknExecutableName string = "tkn"

type TknPushArgs struct {
	DestinationImage   string
	EncodedFilenames   []string // One CSV field per --filenames flag.
	EncodedAnnotations []string // One CSV-encoded key=value per --annotate flag.
	DockerConfigDir    string   // Directory containing config.json.
}

var errEmptyBundleFilename = errors.New("bundle filename must not be empty")

// ValidateTknBundleFilename returns an error if the raw filename is empty or contains a newline.
// It returns nil for all other filenames.
func ValidateTknBundleFilename(filename string) error {
	if filename == "" {
		return errEmptyBundleFilename
	}
	if strings.ContainsRune(filename, '\n') {
		return fmt.Errorf("bundle filename %q contains a newline", filename)
	}
	return nil
}

var tknLog = l.Logger.WithField("logger", "TknCli")

type TknCliInterface interface {
	Push(args *TknPushArgs) (stdout, stderr string, err error)
}

type TknCli struct {
	Executor CliExecutorInterface
}

var _ TknCliInterface = &TknCli{}

func NewTknCli(executor CliExecutorInterface) (*TknCli, error) {
	cliAvailable, err := CheckCliToolAvailable(tknExecutableName)
	if err != nil {
		return nil, err
	}
	if !cliAvailable {
		return nil, fmt.Errorf("required executable %q not found in PATH", tknExecutableName)
	}

	return &TknCli{
		Executor: executor,
	}, nil
}

func (b *TknCli) Push(args *TknPushArgs) (stdout, stderr string, err error) {
	if args == nil {
		return "", "", fmt.Errorf("push args must not be nil")
	}
	if args.DestinationImage == "" {
		return "", "", fmt.Errorf("destination image must not be empty")
	}
	if len(args.EncodedFilenames) == 0 {
		return "", "", fmt.Errorf("at least one bundle file is required")
	}

	tknArgs := []string{"bundle", "push", args.DestinationImage}
	for _, filename := range args.EncodedFilenames {
		if filename == `""` {
			return "", "", errEmptyBundleFilename
		}
		if err := ValidateTknBundleFilename(filename); err != nil {
			return "", "", err
		}
		tknArgs = append(tknArgs, "--filenames", filename)
	}

	for _, annotation := range args.EncodedAnnotations {
		tknArgs = append(tknArgs, "--annotate", annotation)
	}

	tknLog.Debugf("Running command:\n%s", shellJoin("tkn", tknArgs...))
	cmd := Cmd{
		Name:      "tkn",
		Args:      tknArgs,
		LogOutput: true,
	}

	if args.DockerConfigDir != "" {
		cmd.Env = append(os.Environ(), "DOCKER_CONFIG="+args.DockerConfigDir)
	}

	stdout, stderr, exitCode, err := b.Executor.Execute(cmd)
	if err != nil {
		return stdout, stderr, fmt.Errorf(
			"tkn bundle push failed with exit code %d: %w", exitCode, err,
		)
	}

	return stdout, stderr, nil
}
