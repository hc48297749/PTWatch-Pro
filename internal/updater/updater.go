package updater

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"debug/elf"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"ptwatchpro/internal/logging"
)

const (
	Product          = "ptwatch-pro"
	PackageFormat    = 1
	MaxPackageBytes  = 64 << 20
	RestartExitCode  = 75
	managedEnv       = "PTWATCH_MANAGED_UPDATE"
	runtimeDirectory = "runtime"
)

type Manifest struct {
	Format  int    `json:"format"`
	Product string `json:"product"`
	Version string `json:"version"`
	OS      string `json:"os"`
	Arch    string `json:"arch"`
	SHA256  string `json:"sha256"`
}

type Status struct {
	Managed      bool
	OS           string
	Arch         string
	LastRollback string
}

func Managed() bool { return os.Getenv(managedEnv) == "1" }

func CurrentStatus(dataDir string) Status {
	status := Status{Managed: Managed(), OS: runtime.GOOS, Arch: runtime.GOARCH}
	raw, err := os.ReadFile(filepath.Join(dataDir, runtimeDirectory, "last-rollback.txt"))
	if err == nil {
		status.LastRollback = strings.TrimSpace(string(raw))
	}
	return status
}

func runtimeRoot(dataDir string) string { return filepath.Join(dataDir, runtimeDirectory) }

func decodeManifest(raw []byte) (Manifest, error) {
	var manifest Manifest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return manifest, fmt.Errorf("升级清单无效: %w", err)
	}
	if decoder.Decode(&struct{}{}) != io.EOF {
		return manifest, errors.New("升级清单包含多余内容")
	}
	if manifest.Format != PackageFormat || manifest.Product != Product {
		return manifest, errors.New("不是 PTWatch Pro 升级包")
	}
	if manifest.Version == "" || manifest.OS == "" || manifest.Arch == "" {
		return manifest, errors.New("升级清单缺少版本或平台")
	}
	if len(manifest.SHA256) != sha256.Size*2 {
		return manifest, errors.New("升级清单的 SHA-256 无效")
	}
	if _, err := hex.DecodeString(manifest.SHA256); err != nil {
		return manifest, errors.New("升级清单的 SHA-256 无效")
	}
	return manifest, nil
}

func readZipEntry(file *zip.File, limit int64) ([]byte, error) {
	if file.UncompressedSize64 > uint64(limit) {
		return nil, errors.New("升级包中的文件过大")
	}
	r, err := file.Open()
	if err != nil {
		return nil, err
	}
	defer r.Close()
	raw, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(raw)) > limit {
		return nil, errors.New("升级包中的文件过大")
	}
	return raw, nil
}

func expectedELFMachine(arch string) (elf.Machine, bool) {
	switch arch {
	case "arm64":
		return elf.EM_AARCH64, true
	case "amd64":
		return elf.EM_X86_64, true
	default:
		return 0, false
	}
}

func verifyELF(binary []byte, arch string) error {
	expected, ok := expectedELFMachine(arch)
	if !ok {
		return fmt.Errorf("不支持的处理器架构 %s", arch)
	}
	f, err := elf.NewFile(bytes.NewReader(binary))
	if err != nil {
		return fmt.Errorf("升级包中的程序不是有效的 Linux ELF: %w", err)
	}
	defer f.Close()
	if f.Machine != expected {
		return fmt.Errorf("程序架构不匹配: 需要 %s，实际是 %s", arch, f.Machine)
	}
	return nil
}

func numericVersion(version string) ([]int, string, bool) {
	version = strings.TrimPrefix(strings.TrimSpace(version), "v")
	core, prerelease, _ := strings.Cut(version, "-")
	parts := strings.Split(core, ".")
	if len(parts) < 2 || len(parts) > 3 {
		return nil, "", false
	}
	values := make([]int, 3)
	for i, part := range parts {
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 {
			return nil, "", false
		}
		values[i] = value
	}
	return values, prerelease, true
}

func newerVersion(candidate, current string) bool {
	a, apre, aok := numericVersion(candidate)
	b, bpre, bok := numericVersion(current)
	if !aok || !bok {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}
	if apre == bpre {
		return false
	}
	if apre == "" {
		return true
	}
	if bpre == "" {
		return false
	}
	return apre > bpre
}

var validateExecutable = func(path, version string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "version")
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if ctx.Err() != nil {
		return errors.New("验证升级程序超时")
	}
	if err != nil {
		return fmt.Errorf("升级程序无法执行: %w", err)
	}
	if strings.TrimSpace(string(out)) != version {
		return fmt.Errorf("升级程序版本不符: 期望 %s，实际输出 %s", version, strings.TrimSpace(string(out)))
	}
	return nil
}

func StagePackage(reader io.ReaderAt, size int64, dataDir, currentVersion string) (Manifest, error) {
	var manifest Manifest
	if !Managed() {
		return manifest, errors.New("当前安装方式不支持原地升级，请先安装带升级器的 Docker 版本")
	}
	if size <= 0 || size > MaxPackageBytes {
		return manifest, fmt.Errorf("升级包大小必须小于 %d MiB", MaxPackageBytes>>20)
	}
	archive, err := zip.NewReader(reader, size)
	if err != nil {
		return manifest, errors.New("升级包无法打开或已损坏")
	}
	var manifestRaw, binary []byte
	seen := map[string]bool{}
	for _, entry := range archive.File {
		if entry.FileInfo().IsDir() {
			continue
		}
		if seen[entry.Name] {
			return manifest, errors.New("升级包包含重复文件")
		}
		seen[entry.Name] = true
		switch entry.Name {
		case "manifest.json":
			manifestRaw, err = readZipEntry(entry, 64<<10)
		case "ptwatch":
			binary, err = readZipEntry(entry, MaxPackageBytes)
		default:
			return manifest, fmt.Errorf("升级包包含不允许的文件 %q", entry.Name)
		}
		if err != nil {
			return manifest, err
		}
	}
	if len(manifestRaw) == 0 || len(binary) == 0 {
		return manifest, errors.New("升级包缺少 manifest.json 或 ptwatch")
	}
	manifest, err = decodeManifest(manifestRaw)
	if err != nil {
		return manifest, err
	}
	if manifest.OS != runtime.GOOS || manifest.Arch != runtime.GOARCH {
		return manifest, fmt.Errorf("升级包平台不匹配: 本机是 %s/%s，升级包是 %s/%s", runtime.GOOS, runtime.GOARCH, manifest.OS, manifest.Arch)
	}
	if manifest.OS != "linux" {
		return manifest, errors.New("当前仅支持 Linux Docker 原地升级")
	}
	if !newerVersion(manifest.Version, currentVersion) {
		return manifest, fmt.Errorf("只能升级到更高版本: 当前 %s，升级包 %s", currentVersion, manifest.Version)
	}
	sum := sha256.Sum256(binary)
	if !strings.EqualFold(hex.EncodeToString(sum[:]), manifest.SHA256) {
		return manifest, errors.New("升级包 SHA-256 校验失败，文件可能损坏")
	}
	if err := verifyELF(binary, manifest.Arch); err != nil {
		return manifest, err
	}

	root := runtimeRoot(dataDir)
	if err := os.MkdirAll(root, 0700); err != nil {
		return manifest, fmt.Errorf("无法创建升级目录: %w", err)
	}
	staging, err := os.MkdirTemp(root, ".staging-")
	if err != nil {
		return manifest, err
	}
	defer os.RemoveAll(staging)
	candidate := filepath.Join(staging, "ptwatch")
	if err := os.WriteFile(candidate, binary, 0700); err != nil {
		return manifest, err
	}
	if err := os.WriteFile(filepath.Join(staging, "manifest.json"), manifestRaw, 0600); err != nil {
		return manifest, err
	}
	if err := validateExecutable(candidate, manifest.Version); err != nil {
		return manifest, err
	}
	pending := filepath.Join(root, "pending")
	oldPending := filepath.Join(root, ".pending-old")
	_ = os.RemoveAll(oldPending)
	if _, err := os.Stat(pending); err == nil {
		if err := os.Rename(pending, oldPending); err != nil {
			return manifest, err
		}
	}
	if err := os.Rename(staging, pending); err != nil {
		_ = os.Rename(oldPending, pending)
		return manifest, err
	}
	_ = os.RemoveAll(oldPending)
	return manifest, nil
}

func CancelPending(dataDir string) { _ = os.RemoveAll(filepath.Join(runtimeRoot(dataDir), "pending")) }

func activatePending(dataDir string) error {
	root := runtimeRoot(dataDir)
	pending := filepath.Join(root, "pending")
	current := filepath.Join(root, "current")
	previous := filepath.Join(root, "previous")
	if _, err := os.Stat(filepath.Join(pending, "ptwatch")); err != nil {
		return errors.New("没有已验证的待安装升级包")
	}
	_ = os.RemoveAll(previous)
	if _, err := os.Stat(current); err == nil {
		if err := os.Rename(current, previous); err != nil {
			return err
		}
	}
	if err := os.Rename(pending, current); err != nil {
		_ = os.Rename(previous, current)
		return err
	}
	if err := os.WriteFile(filepath.Join(root, "probation"), []byte(time.Now().UTC().Format(time.RFC3339Nano)), 0600); err != nil {
		_ = rollback(dataDir, "无法写入升级确认状态")
		return err
	}
	_ = os.Remove(filepath.Join(root, "last-rollback.txt"))
	return nil
}

func rollback(dataDir, reason string) error {
	root := runtimeRoot(dataDir)
	current := filepath.Join(root, "current")
	previous := filepath.Join(root, "previous")
	failed := filepath.Join(root, "failed")
	_ = os.RemoveAll(failed)
	if _, err := os.Stat(current); err == nil {
		if err := os.Rename(current, failed); err != nil {
			return err
		}
	}
	if _, err := os.Stat(previous); err == nil {
		if err := os.Rename(previous, current); err != nil {
			_ = os.Rename(failed, current)
			return err
		}
	}
	_ = os.Remove(filepath.Join(root, "probation"))
	message := time.Now().Format(time.RFC3339) + " " + reason + "\n"
	return os.WriteFile(filepath.Join(root, "last-rollback.txt"), []byte(message), 0600)
}

func MarkHealthy(dataDir string) error {
	if !Managed() {
		return nil
	}
	root := runtimeRoot(dataDir)
	if _, err := os.Stat(filepath.Join(root, "probation")); errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err := os.Remove(filepath.Join(root, "probation")); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.RemoveAll(filepath.Join(root, "failed"))
	return nil
}

func RestartSoon(delay time.Duration) {
	go logging.Guard("upgrade-restart", func() {
		time.Sleep(delay)
		os.Exit(RestartExitCode)
	})
}

func executableFor(dataDir, baseExecutable, baseVersion string) string {
	currentDir := filepath.Join(runtimeRoot(dataDir), "current")
	current := filepath.Join(currentDir, "ptwatch")
	info, err := os.Stat(current)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return baseExecutable
	}
	raw, err := os.ReadFile(filepath.Join(currentDir, "manifest.json"))
	if err != nil {
		return baseExecutable
	}
	manifest, err := decodeManifest(raw)
	if err != nil || !newerVersion(manifest.Version, baseVersion) {
		return baseExecutable
	}
	return current
}

func setEnv(env []string, key, value string) []string {
	prefix := key + "="
	out := make([]string, 0, len(env)+1)
	for _, item := range env {
		if !strings.HasPrefix(item, prefix) {
			out = append(out, item)
		}
	}
	return append(out, prefix+value)
}

func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return exitErr.ExitCode()
	}
	return 1
}

func Supervise(dataDir, baseVersion string, childArgs []string) int {
	baseExecutable, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "upgrade supervisor:", err)
		return 1
	}
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, supervisorSignals()...)
	defer signal.Stop(signals)

	for {
		binary := executableFor(dataDir, baseExecutable, baseVersion)
		cmd := exec.Command(binary, childArgs...)
		cmd.Env = setEnv(os.Environ(), managedEnv, "1")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		if err := cmd.Start(); err != nil {
			if _, probationErr := os.Stat(filepath.Join(runtimeRoot(dataDir), "probation")); probationErr == nil {
				_ = rollback(dataDir, "升级程序无法启动: "+err.Error())
				continue
			}
			fmt.Fprintln(os.Stderr, "upgrade supervisor:", err)
			return 1
		}
		done := make(chan error, 1)
		go func() {
			// 子进程等待发生 panic 时也必须唤醒监督循环，避免升级流程永久卡住。
			done <- logging.Protect("upgrade-child-wait", cmd.Wait)
		}()
		var childErr error
		select {
		case sig := <-signals:
			_ = cmd.Process.Signal(sig)
			select {
			case childErr = <-done:
			case <-time.After(20 * time.Second):
				_ = cmd.Process.Kill()
				childErr = <-done
			}
			return exitCode(childErr)
		case childErr = <-done:
		}

		code := exitCode(childErr)
		if code == RestartExitCode {
			if err := activatePending(dataDir); err != nil {
				fmt.Fprintln(os.Stderr, "upgrade supervisor:", err)
				return 1
			}
			continue
		}
		if _, probationErr := os.Stat(filepath.Join(runtimeRoot(dataDir), "probation")); probationErr == nil {
			_ = rollback(dataDir, fmt.Sprintf("升级程序启动失败，退出码 %d", code))
			continue
		}
		return code
	}
}
