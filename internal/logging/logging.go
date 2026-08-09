package logging

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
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
	handler := slog.NewJSONHandler(io.MultiWriter(os.Stdout, w), &slog.HandlerOptions{Level: lv})
	logger := slog.New(handler)
	slog.SetDefault(logger)
	return logger, w, nil
}

func Event(logger *slog.Logger, level slog.Level, message string, attrs map[string]any) {
	args := make([]any, 0, len(attrs)*2)
	for k, v := range attrs {
		args = append(args, k, v)
	}
	logger.Log(context.Background(), level, message, args...)
}
