//go:build !windows

package updater

import (
	"os"
	"syscall"
)

func supervisorSignals() []os.Signal { return []os.Signal{os.Interrupt, syscall.SIGTERM} }
