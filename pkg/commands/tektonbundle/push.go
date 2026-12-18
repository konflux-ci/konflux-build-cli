package tektonbundle

import (
	"encoding/csv"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/konflux-ci/konflux-build-cli/pkg/cliwrappers"
	"github.com/konflux-ci/konflux-build-cli/pkg/common"
	"github.com/spf13/cobra"

	l "github.com/konflux-ci/konflux-build-cli/pkg/logger"
)

type TektonBundlePushCliWrappers struct {
	TknCli  cliwrappers.TknCliInterface
	OrasCli cliwrappers.OrasCliInterface
}

type TektonBundlePush struct {
	Params        *TektonBundlePushParams
	CliWrappers   TektonBundlePushCliWrappers
	ResultsWriter common.ResultsWriterInterface
}

func (c *TektonBundlePush) Run() error {
	common.LogParameters(TektonBundlePushParamsConfig, c.Params, "url")

	if err := c.validateParams(); err != nil {
		return err
	}

	repositoryURL, err := repositoryAnnotationURL(c.Params.URL)
	if err != nil {
		return err
	}

	sourceDir, err := filepath.Abs(c.Params.Source)
	if err != nil {
		return fmt.Errorf("resolving source directory: %w", err)
	}
	sourceRoot, err := os.OpenRoot(sourceDir)
	if err != nil {
		return fmt.Errorf("opening source: %w", err)
	}
	defer func() { _ = sourceRoot.Close() }()

	sourceFiles, err := resolveFiles(sourceRoot, c.Params.Context)
	if err != nil {
		return fmt.Errorf("resolving bundle files: %w", err)
	}
	l.Logger.Debugf("Resolved bundle files: %v", sourceFiles)

	workDir, err := os.MkdirTemp("", "tekton-bundle-push-*")
	if err != nil {
		return fmt.Errorf("creating bundle working directory: %w", err)
	}
	defer func() {
		if err := os.RemoveAll(workDir); err != nil {
			l.Logger.Warnf("removing bundle working directory %q: %s", workDir, err)
		}
	}()

	bundle, err := c.prepareBundle(sourceRoot, sourceFiles, workDir)
	if err != nil {
		return err
	}

	migration, err := c.ensureMigration(bundle)
	if err != nil {
		return err
	}

	source := sourceInfo{
		URL:      repositoryURL,
		Revision: c.Params.Revision,
		Context:  c.Params.Context,
	}
	annots, err := assembleAnnotations(source, bundle, migration)
	if err != nil {
		return err
	}
	l.Logger.Info("Added annotations:")
	for _, key := range annots.keys {
		l.Logger.Infof("- %s=%s", key, annots.values[key])
	}

	result, err := c.pushBundle(bundle.Files, annots.values)
	if err != nil {
		return err
	}

	return c.writeResults(result)
}

// repositoryAnnotationURL returns the public location used in bundle annotations.
func repositoryAnnotationURL(remote string) (string, error) {
	if u, err := url.Parse(remote); err == nil && u.Scheme != "" && u.Hostname() != "" {
		location := url.URL{Scheme: u.Scheme, Host: u.Host, Path: u.Path, RawPath: u.RawPath}
		return location.String(), nil
	}
	if page := scpRepositoryPage(remote); page != nil {
		return page.String(), nil
	}
	return "", errors.New("invalid Git repository URL: expected an absolute URL with a host or an SCP-style Git remote")
}

// Capture the host and path from [user@]host:path.
var scpRemote = regexp.MustCompile(`^(?:[\w.+-]+@)?([\w-][\w.-]*|\[[0-9A-Fa-f:]+\]):([^\\\r\n]+)$`)

// scpRepositoryPage returns the HTTPS page for an SCP-style remote, or nil for an invalid remote.
func scpRepositoryPage(remote string) *url.URL {
	if end := strings.IndexAny(remote, "?#"); end >= 0 {
		remote = remote[:end]
	}
	parts := scpRemote.FindStringSubmatch(remote)
	if parts == nil {
		return nil
	}
	host, path := parts[1], parts[2]
	// Exclude drive-letter paths and Git's helper::address syntax.
	if strings.HasPrefix(remote[1:], ":/") || strings.HasPrefix(path, ":") {
		return nil
	}
	path = strings.TrimPrefix(path, "/")
	first, _, _ := strings.Cut(path, "/")
	// user:password@host/repo could expose a password as the first path component.
	if first == "" || strings.Contains(first, "@") {
		return nil
	}
	return &url.URL{Scheme: "https", Host: host, Path: "/" + strings.TrimSuffix(path, ".git")}
}

func extractBundleDigest(pushOutput string) (string, error) {
	const outputPrefix = "Pushed Tekton Bundle to "
	for line := range strings.SplitSeq(pushOutput, "\n") {
		_, pushedReference, found := strings.Cut(line, outputPrefix)
		if !found {
			continue
		}

		fields := strings.Fields(strings.TrimSpace(pushedReference))
		if len(fields) == 0 {
			continue
		}
		digest := common.GetImageDigest(fields[0])
		if common.IsImageDigestValid(digest) {
			return digest, nil
		}
	}

	return "", fmt.Errorf("push output does not contain a valid digest after %q", outputPrefix)
}

func NewTektonBundlePush(cmd *cobra.Command) (*TektonBundlePush, error) {
	pushCmd := &TektonBundlePush{}
	params := &TektonBundlePushParams{}
	if err := common.ParseParameters(cmd, TektonBundlePushParamsConfig, params); err != nil {
		return nil, err
	}
	pushCmd.Params = params
	if err := pushCmd.initCliWrappers(); err != nil {
		return nil, err
	}
	pushCmd.ResultsWriter = common.NewResultsWriter()
	return pushCmd, nil
}

func (c *TektonBundlePush) initCliWrappers() error {
	executor := cliwrappers.NewCliExecutor()
	tknCli, err := cliwrappers.NewTknCli(executor)
	if err != nil {
		return err
	}
	c.CliWrappers.TknCli = tknCli
	return nil
}

// encodeTknCSVValue encodes a single CSV field for tkn bundle push's --filenames
// and --annotate flags. It removes the record terminator and preserves embedded
// commas, quotes, and line breaks in annotation values.
func encodeTknCSVValue(value string) (string, error) {
	var output strings.Builder
	writer := csv.NewWriter(&output)

	if err := writer.Write([]string{value}); err != nil {
		return "", err
	}
	writer.Flush()
	if err := writer.Error(); err != nil {
		return "", err
	}

	return strings.TrimSuffix(output.String(), "\n"), nil
}

// NewTknPushArgs returns push arguments with CSV-encoded filenames and annotations.
// It returns nil and an error if a filename is empty or contains a newline, or if CSV encoding fails.
func NewTknPushArgs(image string, files []string, annotations map[string]string) (*cliwrappers.TknPushArgs, error) {
	args := &cliwrappers.TknPushArgs{DestinationImage: image}
	for _, file := range files {
		if err := cliwrappers.ValidateTknBundleFilename(file); err != nil {
			return nil, err
		}
		encoded, err := encodeTknCSVValue(file)
		if err != nil {
			return nil, fmt.Errorf("encoding bundle filename: %w", err)
		}
		args.EncodedFilenames = append(args.EncodedFilenames, encoded)
	}
	for _, key := range slices.Sorted(maps.Keys(annotations)) {
		encoded, err := encodeTknCSVValue(key + "=" + annotations[key])
		if err != nil {
			return nil, fmt.Errorf("encoding annotation %q: %w", key, err)
		}
		args.EncodedAnnotations = append(args.EncodedAnnotations, encoded)
	}
	return args, nil
}

func (c *TektonBundlePush) pushBundle(files []string, annotationMap map[string]string) (TektonBundlePushResult, error) {
	l.Logger.Infof("Pushing bundle %s to registry", c.Params.Image)
	if c.CliWrappers.TknCli == nil {
		l.Logger.Errorf("Failed to push bundle %s to registry", c.Params.Image)
		return TektonBundlePushResult{}, fmt.Errorf("pushing bundle %q to registry: tkn CLI wrapper is not configured", c.Params.Image)
	}

	args, err := NewTknPushArgs(c.Params.Image, files, annotationMap)
	if err != nil {
		return TektonBundlePushResult{}, err
	}
	retryer := cliwrappers.NewRetryer(func() (string, string, int, error) {
		stdout, stderr, err := c.CliWrappers.TknCli.Push(args)
		if err != nil {
			return stdout, stderr, 1, err
		}
		return stdout, stderr, 0, nil
	}).WithConstantDelay(time.Second).WithMaxAttempts(3)
	stdout, _, _, err := retryer.Run()
	if err != nil {
		l.Logger.Errorf("Failed to push bundle %s to registry", c.Params.Image)
		return TektonBundlePushResult{}, fmt.Errorf("pushing bundle %q to registry: %w", c.Params.Image, err)
	}
	l.Logger.Debugf("tkn bundle push stdout:\n%s", stdout)
	imageDigest, err := extractBundleDigest(stdout)
	if err != nil {
		return TektonBundlePushResult{}, fmt.Errorf("extracting bundle digest: %w", err)
	}
	return TektonBundlePushResult{
		ImageURL:    c.Params.Image,
		ImageDigest: imageDigest,
		ImageRef:    c.Params.Image + "@" + imageDigest,
	}, nil
}

func (c *TektonBundlePush) validateParams() error {
	// validate the image
	if ok := common.IsNormalizedRef(c.Params.Image); !ok {
		return fmt.Errorf("invalid image: %q", c.Params.Image)
	}
	// validate the source
	info, err := os.Stat(c.Params.Source)
	if err != nil {
		return fmt.Errorf("checking source directory: %w", err)
	}
	if !info.IsDir() {
		return fmt.Errorf("source path %q is not a directory", info.Name())
	}

	if _, err := newStepImageOverride(c.Params.StepsImage, c.Params.StepsImageStepNames); err != nil {
		return err
	}

	// The reference is valid, so an error here means it has neither a tag nor a digest.
	if err := common.ValidateImageHasTagOrDigest(c.Params.Image); err != nil {
		c.Params.Image += ":latest"
	}
	return nil
}
