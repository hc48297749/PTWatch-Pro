//go:build !windows

package platform

import "context"

func IsService() bool                                            { return false }
func RunService(_ string, run func(context.Context) error) error { return run(context.Background()) }
