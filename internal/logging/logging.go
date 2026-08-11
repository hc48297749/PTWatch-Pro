package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"runtime/debug"
	"strings"
	"sync"
	"time"
)

var (
	globalMu     sync.RWMutex
	globalLogger = slog.Default()
)

type rollingWriter struct {
	mu   sync.Mutex
	path string
	max  int64
	f    *os.File
}

func (w *rollingWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f == nil {
		f, e := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			return 0, e
		}
		w.f = f
	}
	if st, e := w.f.Stat(); e == nil && st.Size()+int64(len(p)) > w.max {
		_ = w.f.Close()
		stamp := time.Now().Format("20060102-150405")
		_ = os.Rename(w.path, w.path+"."+stamp)
		f, e := os.OpenFile(w.path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
		if e != nil {
			return 0, e
		}
		w.f = f
	}
	return w.f.Write(p)
}
func (w *rollingWriter) Close() error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.f != nil {
		return w.f.Close()
	}
	return nil
}

func Setup(dir, level string, maxMB int64) (*slog.Logger, io.Closer, error) {
	if maxMB <= 0 {
		maxMB = 20
	}
	if err := os.MkdirAll(filepath.Join(dir, "logs"), 0700); err != nil {
		return nil, nil, err
	}
	w := &rollingWriter{path: filepath.Join(dir, "logs", "ptwatch.jsonl"), max: maxMB * 1024 * 1024}
	lv := slog.LevelInfo
	switch strings.ToLower(level) {
	case "debug":
		lv = slog.LevelDebug
	case "warn":
		lv = slog.LevelWarn
	case "error":
		lv = slog.LevelError
	}
	handler := slog.NewJSONHandler(io.MultiWriter(os.Stdout, w), &slog.HandlerOptions{Level: lv, AddSource: true})
	logger := slog.New(handler)
	slog.SetDefault(logger)
	globalMu.Lock()
	globalLogger = logger
	globalMu.Unlock()
	logger.Info("全局日志系统已启动", "log_file", Path(dir), "configured_level", lv.String(), "max_mb", maxMB)
	return logger, w, nil
}

func Path(dir string) string { return filepath.Join(dir, "logs", "ptwatch.jsonl") }

func Default() *slog.Logger {
	globalMu.RLock()
	defer globalMu.RUnlock()
	return globalLogger
}

// Panic 统一记录 panic 值和完整调用栈；调用方负责决定返回 500、继续任务或退出进程。
func Panic(component string, recovered any, attrs ...any) {
	args := []any{"component", component, "panic", fmt.Sprint(recovered), "stack", string(debug.Stack())}
	args = append(args, attrs...)
	Default().Error("捕获未处理运行时异常", args...)
}

// Recover 用于 defer，避免后台协程的单次异常直接终止整个 PTWatch Pro 进程。
func Recover(component string, attrs ...any) {
	if recovered := recover(); recovered != nil {
		Panic(component, recovered, attrs...)
	}
}

func Guard(component string, fn func(), attrs ...any) {
	defer Recover(component, attrs...)
	fn()
}

// Protect 在协程边界执行可能失败的任务；panic 会被记录并转换为普通错误交回调用方。
// Go 的 panic 只能在当前协程恢复，因此所有独立协程都应通过此入口或 Recover 兜底。
func Protect(component string, fn func() error, attrs ...any) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			Panic(component, recovered, attrs...)
			err = fmt.Errorf("%s 发生运行时异常: %v", component, recovered)
		}
	}()
	return fn()
}

func Event(logger *slog.Logger, level slog.Level, message string, attrs map[string]any) {
	if logger == nil {
		logger = Default()
	}
	args := make([]any, 0, len(attrs)*2)
	for k, v := range attrs {
		args = append(args, k, v)
	}
	logger.Log(context.Background(), level, message, args...)
}
