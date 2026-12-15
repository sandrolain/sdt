package toolbox

import (
	"os"
	"path/filepath"
	"testing"
)

func TestScopedEnvLoadsNearestFileOnlyForApprovedCommands(t *testing.T) {
	base := contextTempDir(t)
	root := filepath.Join(base, "project")
	nested := filepath.Join(root, "nested")
	if err := os.MkdirAll(nested, 0o750); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(root, ".env"), "SDTX_ROOT_ONLY=from-root\nSDTX_PROJECT_ROOT_ONLY=from-root\nSDTX_NEAREST=from-root\nSDTX_EMPTY=from-file\n")
	writeTestFile(t, filepath.Join(nested, ".env"), "SDTX_NEAREST=from-nearest\n")
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(nested); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })
	t.Setenv("SDTX_NEAREST", "from-shell")
	t.Setenv("SDTX_EMPTY", "")
	t.Setenv("SDTX_ROOT_ONLY", "")
	t.Setenv("SDTX_PROJECT_ROOT_ONLY", "")
	for _, key := range []string{"SDTX_ROOT_ONLY", "SDTX_PROJECT_ROOT_ONLY", "SDTX_NEAREST", "SDTX_EMPTY"} {
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}
	// Restore explicit values after clearing them so this test can also prove
	// that an existing empty shell value wins over dotenv.
	t.Setenv("SDTX_NEAREST", "from-shell")
	t.Setenv("SDTX_EMPTY", "")

	noEnv, _ := rootCmd.PersistentFlags().GetBool("no-env")
	t.Cleanup(func() { _ = rootCmd.PersistentFlags().Set("no-env", boolString(noEnv)) })
	if err := rootCmd.PersistentFlags().Set("no-env", "false"); err != nil {
		t.Fatal(err)
	}
	initScopedEnv(httpCmd)
	if got, _ := os.LookupEnv("SDTX_NEAREST"); got != "from-shell" {
		t.Fatalf("existing shell value = %q, want from-shell", got)
	}
	if got, _ := os.LookupEnv("SDTX_EMPTY"); got != "" {
		t.Fatalf("existing empty shell value = %q, want empty", got)
	}
	if _, ok := os.LookupEnv("SDTX_ROOT_ONLY"); ok {
		t.Fatal("loader fell back to the parent .env for a missing key")
	}
	projectRootChild := filepath.Join(root, "project-root-child")
	if err := os.MkdirAll(projectRootChild, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(projectRootChild); err != nil {
		t.Fatal(err)
	}
	initScopedEnv(ipInfoCmd)
	if got := os.Getenv("SDTX_PROJECT_ROOT_ONLY"); got != "from-root" {
		t.Fatalf("project-root dotenv value = %q, want from-root", got)
	}
	if err := os.Chdir(nested); err != nil {
		t.Fatal(err)
	}

	if err := os.Unsetenv("SDTX_NEAREST"); err != nil {
		t.Fatal(err)
	}
	initScopedEnv(parallelCmd)
	if got := os.Getenv("SDTX_NEAREST"); got != "from-nearest" {
		t.Fatalf("nearest dotenv value = %q, want from-nearest", got)
	}

	if err := os.Unsetenv("SDTX_EMPTY"); err != nil {
		t.Fatal(err)
	}
	initScopedEnv(sha256Cmd)
	if _, ok := os.LookupEnv("SDTX_EMPTY"); ok {
		t.Fatal("unapproved command loaded dotenv")
	}
}

func TestScopedEnvNoEnvBypassesLoading(t *testing.T) {
	dir := contextTempDir(t)
	original, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(original) })
	writeTestFile(t, filepath.Join(dir, ".env"), "SDTX_DISABLED=loaded\n")
	t.Setenv("SDTX_DISABLED", "")
	if err := os.Unsetenv("SDTX_DISABLED"); err != nil {
		t.Fatal(err)
	}
	previous, _ := rootCmd.PersistentFlags().GetBool("no-env")
	t.Cleanup(func() { _ = rootCmd.PersistentFlags().Set("no-env", boolString(previous)) })
	if err := rootCmd.PersistentFlags().Set("no-env", "true"); err != nil {
		t.Fatal(err)
	}
	initScopedEnv(httpCmd)
	if _, ok := os.LookupEnv("SDTX_DISABLED"); ok {
		t.Fatal("--no-env did not bypass dotenv loading")
	}
}

func boolString(value bool) string {
	if value {
		return "true"
	}
	return "false"
}
