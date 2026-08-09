//go:build windows

package updater

import "os"

func supervisorSignals() []os.Signal { return []os.Signal{os.Interrupt} }
