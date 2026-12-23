//go:build !windows

package realcenter

func executableRunning(string) bool { return false }
