package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
	_ "time/tzdata"

	"ptwatchpro/internal/app"
	"ptwatchpro/internal/config"
	"ptwatchpro/internal/logging"
	"ptwatchpro/internal/platform"
	"ptwatchpro/internal/updater"
	webui "ptwatchpro/internal/web"
)

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	_ = cmd.Start()
}

func newApp(c config.Config) (*app.App, string, error) {
	a, password, err := app.New(c.DataDir, c.DatabaseDSN)
	if err != nil {
		return nil, "", err
	}
	settings, err := a.Store.LoadSettings()
	if err != nil {
		return nil, "", err
	}
	_, cfgErr := os.Stat(filepath.Join(c.DataDir, "config.json"))
	hasConfig := cfgErr == nil
	if hasConfig || os.Getenv("PTWATCH_COLLECTION_MINUTES") != "" {
		settings.CollectionMinutes = c.CollectionMinutes
	}
	if hasConfig || os.Getenv("PTWATCH_HISTORY_RETENTION_DAYS") != "" {
		settings.HistoryRetentionDays = c.HistoryRetentionDays
	}
	if hasConfig || os.Getenv("TZ") != "" {
		settings.Timezone = c.Timezone
	}
	if err := a.Store.SaveSettings(settings); err != nil {
		return nil, "", err
	}
	return a, password, nil
}

func runServer(ctx context.Context, c config.Config) error {
	logger, closer, err := logging.Setup(c.DataDir, c.LogLevel, c.LogMaxMB)
	if err != nil {
		return err
	}
	defer closer.Close()
	a, password, err := newApp(c)
	if err != nil {
		return err
	}
	defer a.Store.Close()
	if password != "" {
		logger.Info("application initialized", "version", app.Version, "initial_password_file", filepath.Join(c.DataDir, "initial-password.txt"))
	}
	a.StartScheduler(ctx)
	srv := &http.Server{Addr: c.Listen, Handler: webui.New(a, webui.Config{TrustProxy: c.TrustProxy, BasePath: c.BasePath, Timezone: c.Timezone}).Handler(), ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 90 * time.Second}
	errCh := make(chan error, 1)
	go func() {
		err := logging.Protect("http-server", func() error {
			logger.Info("server listening", "version", app.Version, "listen", c.Listen, "base_path", c.BasePath)
			if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				return err
			}
			return nil
		})
		if err != nil {
			select {
			case errCh <- err:
			default:
				logger.Error("HTTP 服务异常退出但错误通道已占用", "error", err)
			}
		}
	}()
	startupTimer := time.NewTimer(800 * time.Millisecond)
	select {
	case err := <-errCh:
		startupTimer.Stop()
		return err
	case <-startupTimer.C:
		if err := updater.MarkHealthy(c.DataDir); err != nil {
			logger.Error("could not confirm upgraded runtime", "error", err)
		}
	case <-ctx.Done():
		startupTimer.Stop()
	}
	if c.OpenBrowser {
		go logging.Guard("open-browser", func() { time.Sleep(700 * time.Millisecond); openBrowser(c.PublicURL()) })
	}
	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdown); err != nil {
		logger.Error("server shutdown", "error", err)
	}
	a.Wait()
	logger.Info("application stopped")
	return nil
}

func cli(c config.Config, args []string) error {
	if len(args) == 0 {
		return errors.New("missing command")
	}
	if args[0] == "version" {
		fmt.Println(app.Version)
		return nil
	}
	a, _, err := newApp(c)
	if err != nil {
		return err
	}
	defer a.Store.Close()
	switch args[0] {
	case "backup", "export":
		path, err := a.Store.BackupArchive()
		if err == nil {
			fmt.Println(path)
		}
		return err
	case "restore", "import":
		if len(args) < 2 {
			return errors.New("usage: ptwatch restore <backup.zip>")
		}
		if err := a.Store.RestoreArchive(args[1]); err != nil {
			return err
		}
		fmt.Println("restore completed; restart PTWatch Pro")
		return nil
	case "collect":
		res := a.RefreshAll(context.Background())
		failed := 0
		for _, r := range res {
			fmt.Printf("%s: %s\n", r.Name, r.Message)
			if !r.Success {
				failed++
			}
		}
		if failed > 0 {
			return fmt.Errorf("%d sites failed", failed)
		}
		return nil
	}
	return fmt.Errorf("unknown command %q", args[0])
}

func runMain() {
	if len(os.Args) > 1 && os.Args[1] == "launcher" {
		dataDir := strings.TrimSpace(os.Getenv("PTWATCH_DATA"))
		if dataDir == "" {
			dataDir = "data"
		}
		os.Exit(updater.Supervise(dataDir, app.Version, os.Args[2:]))
	}
	c, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if len(os.Args) > 1 && !strings.HasPrefix(os.Args[1], "-") {
		if err := cli(c, os.Args[1:]); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		return
	}
	run := func(ctx context.Context) error { return runServer(ctx, c) }
	if platform.IsService() {
		if err := platform.RunService("PTWatchPro", run); err != nil {
			slog.Error("windows service stopped", "error", err)
			os.Exit(1)
		}
		return
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	if err := run(ctx); err != nil {
		slog.Error("PTWatch Pro stopped with error", "error", err)
		os.Exit(1)
	}
}

func main() {
	exitCode := 0
	func() {
		defer func() {
			if recovered := recover(); recovered != nil {
				// 最外层兜底用于启动、迁移等尚未进入 HTTP 中间件的运行时异常。
				logging.Panic("main", recovered)
				exitCode = 1
			}
		}()
		runMain()
	}()
	if exitCode != 0 {
		os.Exit(exitCode)
	}
}
