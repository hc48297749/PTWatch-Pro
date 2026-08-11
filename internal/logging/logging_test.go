package logging

import (
	"os"
	"strings"
	"testing"
)

func TestSetupAndGuardWriteStructuredPanicLog(t *testing.T) {
	dir := t.TempDir()
	logger, closer, err := Setup(dir, "debug", 1)
	if err != nil {
		t.Fatal(err)
	}
	logger.Info("普通日志", "site_id", "fixture")
	Guard("test-worker", func() { panic("fixture panic") }, "job", "collect")
	err = Protect("test-error-worker", func() error { panic("fixture error panic") })
	if err == nil || !strings.Contains(err.Error(), "运行时异常") {
		t.Fatalf("Protect did not convert panic to error: %v", err)
	}
	if err := closer.Close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(Path(dir))
	if err != nil {
		t.Fatal(err)
	}
	text := string(raw)
	for _, want := range []string{"普通日志", "捕获未处理运行时异常", "fixture panic", "fixture error panic", "test-worker", "site_id"} {
		if !strings.Contains(text, want) {
			t.Fatalf("log missing %q: %s", want, text)
		}
	}
}
