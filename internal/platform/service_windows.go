//go:build windows

package platform

import (
	"context"
	"golang.org/x/sys/windows/svc"

	"ptwatchpro/internal/logging"
)

func IsService() bool { v, _ := svc.IsWindowsService(); return v }

type handler struct{ run func(context.Context) error }

func (h handler) Execute(_ []string, req <-chan svc.ChangeRequest, changes chan<- svc.Status) (bool, uint32) {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	changes <- svc.Status{State: svc.StartPending}
	go func() {
		// Windows 服务回调运行在独立协程，异常必须转换为服务退出码并写入统一日志。
		done <- logging.Protect("windows-service", func() error { return h.run(ctx) })
	}()
	changes <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				changes <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				changes <- svc.Status{State: svc.StopPending}
				cancel()
			}
		case err := <-done:
			if err != nil {
				return true, 1
			}
			return false, 0
		}
	}
}
func RunService(name string, run func(context.Context) error) error {
	return svc.Run(name, handler{run: run})
}
