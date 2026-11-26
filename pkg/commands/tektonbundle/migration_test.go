package tektonbundle

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	. "github.com/onsi/gomega"
)

func TestResolveMigrationImageCreatesTag(t *testing.T) {
	g := NewWithT(t)
	taskDir := t.TempDir()
	const taskVersion = "2.0"
	const image = "registry.example.com/team/bundle:latest"
	content := []byte("migration script")
	writeMigrationScript(g, taskDir, taskVersion, content)

	tag := fmt.Sprintf("migration-%s-%x-0", taskVersion, sha256.Sum256(content))
	got, err := resolveMigrationImage(preparedBundle{TaskDir: taskDir, Version: taskVersion}, image)
	g.Expect(err).NotTo(HaveOccurred())
	g.Expect(got).To(Equal(&migrationImage{
		FilePath:  filepath.Join(taskDir, "migrations", taskVersion+".sh"),
		Tag:       tag,
		Reference: "registry.example.com/team/bundle:" + tag,
	}))
}

func TestResolveMigrationImageSkipsMissingMigration(t *testing.T) {
	taskDir := t.TempDir()

	t.Run("empty version", func(t *testing.T) {
		g := NewWithT(t)
		got, err := resolveMigrationImage(preparedBundle{TaskDir: taskDir}, "registry.example.com/team/bundle:latest")
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(got).To(BeNil())
	})

	t.Run("script does not exist", func(t *testing.T) {
		g := NewWithT(t)
		got, err := resolveMigrationImage(preparedBundle{TaskDir: taskDir, Version: "1.0"}, "registry.example.com/team/bundle:latest")
		g.Expect(err).NotTo(HaveOccurred())
		g.Expect(got).To(BeNil())
	})
}

func TestResolveMigrationImageReportsScriptOpenError(t *testing.T) {
	g := NewWithT(t)
	bundle := preparedBundle{TaskDir: t.TempDir(), Version: "1.0"}
	migrationsDir := filepath.Join(bundle.TaskDir, "migrations")
	scriptPath := filepath.Join(migrationsDir, "1.0.sh")
	g.Expect(os.Mkdir(migrationsDir, 0o755)).To(Succeed())
	g.Expect(os.Symlink("1.0.sh", scriptPath)).To(Succeed())

	migration, err := resolveMigrationImage(bundle, "registry.example.com/team/bundle:latest")

	g.Expect(err).To(MatchError(HavePrefix(fmt.Sprintf("opening migration file %q:", scriptPath))))
	g.Expect(migration).To(BeNil())
}

func writeMigrationScript(g *WithT, taskDir, version string, content []byte) {
	migrationsDir := filepath.Join(taskDir, "migrations")
	g.Expect(os.MkdirAll(migrationsDir, 0o755)).To(Succeed())
	g.Expect(os.WriteFile(filepath.Join(migrationsDir, version+".sh"), content, 0o600)).To(Succeed())
}
