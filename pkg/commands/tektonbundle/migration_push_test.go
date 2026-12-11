package tektonbundle

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"

	"github.com/konflux-ci/konflux-build-cli/pkg/cliwrappers"
	. "github.com/onsi/gomega"
	"github.com/opencontainers/go-digest"
)

const migrationRegistryAuth = `{
	"auths": {
		"registry.example.com/team/bundle": {"auth": "repository-token"},
		"registry.example.com": {"auth": "registry-token"}
	}
}`

func TestEnsureMigration(t *testing.T) {
	const bundleImage = "registry.example.com/team/bundle:latest"
	const reference = "registry.example.com/team/bundle:migration-tag"

	existingDigest := digest.FromString("existing migration manifest").String()
	pushedDigest := digest.FromString("pushed migration manifest").String()
	setMigrationRegistryAuth(t, migrationRegistryAuth)

	tests := []struct {
		name          string
		makeDirectory bool
		resolved      *migrationImage
		wantPushes    []string
		wantDigest    string
		wantErr       string
	}{
		{name: "skips a missing migration script"},
		{
			name:          "rejects a directory at the migration script path",
			makeDirectory: true,
			wantErr:       "processing migration: migration file is not a regular file",
		},
		{
			name:       "reuses an existing digest",
			resolved:   &migrationImage{Reference: reference, Digest: existingDigest},
			wantDigest: existingDigest,
		},
		{
			name:       "pushes a migration without a digest",
			resolved:   &migrationImage{Reference: reference, FilePath: "migrations/1.0.sh"},
			wantPushes: []string{reference},
			wantDigest: pushedDigest,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			bundle := preparedBundle{TaskDir: t.TempDir(), Version: "1.0"}
			if tc.makeDirectory {
				path := filepath.Join(bundle.TaskDir, "migrations", "1.0.sh")
				g.Expect(os.MkdirAll(path, 0o755)).To(Succeed())
			}
			var pushedImages []string
			cmd := TektonBundlePush{
				Params: &TektonBundlePushParams{Image: bundleImage},
				CliWrappers: TektonBundlePushCliWrappers{OrasCli: mockOrasCli(func(args *cliwrappers.OrasPushArgs) (string, string, error) {
					pushedImages = append(pushedImages, args.DestinationImage)
					return pushedDigest, "", nil
				})},
			}

			var migration *migrationImage
			var err error
			if tc.resolved == nil {
				migration, err = cmd.ensureMigration(bundle)
			} else {
				resolved := *tc.resolved
				migration, err = cmd.ensureMigrationWithResolver(bundle, func(preparedBundle, string) (*migrationImage, error) {
					return &resolved, nil
				})
			}

			if tc.wantErr == "" {
				g.Expect(err).NotTo(HaveOccurred())
			} else {
				g.Expect(err).To(MatchError(tc.wantErr))
			}
			g.Expect(pushedImages).To(Equal(tc.wantPushes))
			if tc.wantDigest == "" {
				g.Expect(migration).To(BeNil())
				return
			}
			g.Expect(migration).NotTo(BeNil())
			g.Expect(migration.Reference).To(Equal(reference))
			g.Expect(migration.Digest).To(Equal(tc.wantDigest))
		})
	}
}

func TestPushMigrationImage(t *testing.T) {
	const image = "registry.example.com/team/bundle:migration-1.0-checksum-100"
	manifestDigest := digest.FromString("pushed manifest").String()
	pushErr := errors.New("registry unavailable")
	setMigrationRegistryAuth(t, migrationRegistryAuth)

	tests := []struct {
		name           string
		output         string
		failedAttempts int
		wantAttempts   int
		wantErr        string
	}{
		{name: "retries a failed push and records the digest", output: "\t" + manifestDigest + "\n", failedAttempts: 1, wantAttempts: 2},
		{name: "returns an error after three failed pushes", failedAttempts: 3, wantAttempts: 3, wantErr: "ORAS push failed: registry unavailable"},
		{name: "rejects invalid digest output", output: "bad digest", wantAttempts: 1, wantErr: "parsing ORAS push digest"},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			scriptDir := t.TempDir()
			migration := &migrationImage{Reference: image, FilePath: filepath.Join(scriptDir, "1.0.sh")}

			// Advance the clock through retry delays without waiting for them.
			synctest.Test(t, func(t *testing.T) {
				g := NewWithT(t)
				var attempts int
				var registryConfig string
				oras := mockOrasCli(func(args *cliwrappers.OrasPushArgs) (string, string, error) {
					attempts++
					registryConfig = args.RegistryConfig
					g.Expect(args.DestinationImage).To(Equal(image))
					g.Expect(args.FileName).To(Equal("1.0.sh"))
					g.Expect(args.Workdir).To(Equal(scriptDir))
					g.Expect(args.Annotations).To(Equal([]string{"dev.konflux-ci.task.is-migration=true"}))
					g.Expect(args.Format).To(Equal("go-template"))
					g.Expect(args.Template).To(Equal("{{.digest}}"))

					config, err := os.ReadFile(registryConfig)
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(config).To(MatchJSON(`{"auths":{"registry.example.com":{"auth":"repository-token"}}}`))
					if attempts <= tc.failedAttempts {
						return "", "", pushErr
					}
					return tc.output, "", nil
				})
				cmd := TektonBundlePush{CliWrappers: TektonBundlePushCliWrappers{OrasCli: oras}}

				err := cmd.pushMigrationImage(migration)

				g.Expect(attempts).To(Equal(tc.wantAttempts))
				_, statErr := os.Stat(registryConfig)
				g.Expect(statErr).To(MatchError(os.ErrNotExist))
				if tc.wantErr == "" {
					g.Expect(err).NotTo(HaveOccurred())
					g.Expect(migration.Digest).To(Equal(manifestDigest))
				} else {
					g.Expect(err).To(MatchError(HavePrefix(tc.wantErr)))
					g.Expect(migration.Digest).To(BeEmpty())
				}
			})
		})
	}
}

func TestPushMigrationImageFailsBeforeCallingORAS(t *testing.T) {
	tests := []struct {
		name        string
		authConfig  string
		missingORAS bool
		missingTmp  bool
		wantErr     string
	}{
		{
			name:        "ORAS executable is missing",
			missingORAS: true,
			wantErr:     "oras CLI is not available",
		},
		{
			name:       "registry credentials are missing",
			authConfig: `{"auths":{}}`,
			wantErr:    "selecting registry authentication: registry authentication is not configured for registry.example.com/team/bundle",
		},
		{
			name:       "temporary registry config cannot be created",
			authConfig: migrationRegistryAuth,
			missingTmp: true,
			wantErr:    "creating registry config file:",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			g := NewWithT(t)
			cmd := TektonBundlePush{}
			if tc.missingORAS {
				t.Setenv("PATH", t.TempDir())
			} else {
				setMigrationRegistryAuth(t, tc.authConfig)
				cmd.CliWrappers.OrasCli = mockOrasCli(func(*cliwrappers.OrasPushArgs) (string, string, error) {
					t.Fatal("unexpected ORAS push")
					return "", "", nil
				})
			}
			if tc.missingTmp {
				missingDir := filepath.Join(t.TempDir(), "missing")
				t.Setenv("TMPDIR", missingDir)
				t.Setenv("TMP", missingDir)
			}

			err := cmd.pushMigrationImage(&migrationImage{Reference: "registry.example.com/team/bundle:migration-tag"})

			g.Expect(err).To(MatchError(HavePrefix(tc.wantErr)))
			if tc.missingTmp {
				g.Expect(err).To(MatchError(os.ErrNotExist))
			}
		})
	}
}

func setMigrationRegistryAuth(t *testing.T, content string) {
	t.Helper()
	g := NewWithT(t)
	configDir := t.TempDir()
	t.Setenv("DOCKER_CONFIG", configDir)
	g.Expect(os.WriteFile(filepath.Join(configDir, "config.json"), []byte(content), 0o600)).To(Succeed())
}

type mockOrasCli func(*cliwrappers.OrasPushArgs) (string, string, error)

func (m mockOrasCli) Push(args *cliwrappers.OrasPushArgs) (string, string, error) {
	return m(args)
}
