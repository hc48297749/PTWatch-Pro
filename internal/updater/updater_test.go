package updater

import (
	"archive/zip"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestNewerVersion(t *testing.T) {
	tests := []struct {
		candidate string
		current   string
		want      bool
	}{
		{"2.1.0", "2.0.1", true},
		{"2.1.1", "2.1.0", true},
		{"2.0.10", "2.0.9", true},
		{"2.0.1", "2.0.1", false},
		{"2.0.0", "2.0.1", false},
		{"2.1.0-beta.2", "2.1.0-beta.1", true},
		{"2.1.0", "2.1.0-beta.2", true},
		{"bad", "2.0.1", false},
	}
	for _, test := range tests {
		if got := newerVersion(test.candidate, test.current); got != test.want {
			t.Fatalf("newerVersion(%q, %q) = %v, want %v", test.candidate, test.current, got, test.want)
		}
	}
}

func currentELF(t *testing.T) []byte {
	t.Helper()
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func packageBytes(t *testing.T, manifest Manifest, binary []byte) []byte {
	t.Helper()
	var buffer bytes.Buffer
	archive := zip.NewWriter(&buffer)
	manifestRaw, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	entry, _ := archive.Create("manifest.json")
	_, _ = entry.Write(manifestRaw)
	entry, _ = archive.Create("ptwatch")
	_, _ = entry.Write(binary)
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestStagePackageAndActivate(t *testing.T) {
	t.Setenv(managedEnv, "1")
	binary := currentELF(t)
	sum := sha256.Sum256(binary)
	manifest := Manifest{Format: PackageFormat, Product: Product, Version: "99.0.0", OS: runtime.GOOS, Arch: runtime.GOARCH, SHA256: hex.EncodeToString(sum[:])}
	raw := packageBytes(t, manifest, binary)
	originalValidator := validateExecutable
	validateExecutable = func(path, version string) error { return nil }
	t.Cleanup(func() { validateExecutable = originalValidator })
	dataDir := t.TempDir()
	got, err := StagePackage(bytes.NewReader(raw), int64(len(raw)), dataDir, "2.0.1")
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != manifest.Version {
		t.Fatalf("staged version %q", got.Version)
	}
	if err := activatePending(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, runtimeDirectory, "current", "ptwatch")); err != nil {
		t.Fatal(err)
	}
	if err := MarkHealthy(dataDir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dataDir, runtimeDirectory, "probation")); !os.IsNotExist(err) {
		t.Fatalf("probation marker was not removed: %v", err)
	}
}

func TestStageRejectsWrongChecksumAndDowngrade(t *testing.T) {
	t.Setenv(managedEnv, "1")
	binary := currentELF(t)
	manifest := Manifest{Format: PackageFormat, Product: Product, Version: "1.0.0", OS: runtime.GOOS, Arch: runtime.GOARCH, SHA256: string(make([]byte, 64))}
	raw := packageBytes(t, manifest, binary)
	if _, err := StagePackage(bytes.NewReader(raw), int64(len(raw)), t.TempDir(), "2.0.1"); err == nil {
		t.Fatal("expected downgrade rejection")
	}
	manifest.Version = "99.0.0"
	raw = packageBytes(t, manifest, binary)
	if _, err := StagePackage(bytes.NewReader(raw), int64(len(raw)), t.TempDir(), "2.0.1"); err == nil {
		t.Fatal("expected checksum rejection")
	}
}

func TestRollbackRestoresPrevious(t *testing.T) {
	dataDir := t.TempDir()
	root := runtimeRoot(dataDir)
	for path, content := range map[string]string{
		filepath.Join(root, "current", "ptwatch"):  "broken",
		filepath.Join(root, "previous", "ptwatch"): "working",
		filepath.Join(root, "probation"):           "pending",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := rollback(dataDir, "test failure"); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "current", "ptwatch"))
	if err != nil || string(raw) != "working" {
		t.Fatalf("previous version not restored: %q, %v", raw, err)
	}
}

func TestNewerFullImageWinsOverOlderRuntime(t *testing.T) {
	dataDir := t.TempDir()
	currentDir := filepath.Join(runtimeRoot(dataDir), "current")
	if err := os.MkdirAll(currentDir, 0700); err != nil {
		t.Fatal(err)
	}
	current := filepath.Join(currentDir, "ptwatch")
	if err := os.WriteFile(current, []byte("runtime"), 0700); err != nil {
		t.Fatal(err)
	}
	manifestRaw, _ := json.Marshal(Manifest{Format: PackageFormat, Product: Product, Version: "2.1.1", OS: "linux", Arch: runtime.GOARCH, SHA256: strings.Repeat("0", 64)})
	if err := os.WriteFile(filepath.Join(currentDir, "manifest.json"), manifestRaw, 0600); err != nil {
		t.Fatal(err)
	}
	if got := executableFor(dataDir, "/image/ptwatch", "2.1.0"); got != current {
		t.Fatalf("newer runtime was not selected: %q", got)
	}
	if got := executableFor(dataDir, "/image/ptwatch", "2.2.0"); got != "/image/ptwatch" {
		t.Fatalf("older runtime overrode newer image: %q", got)
	}
}
