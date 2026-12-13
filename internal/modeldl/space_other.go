//go:build !linux && !darwin && !freebsd && !windows

package modeldl

func diskFree(string) (uint64, bool) { return 0, false }
