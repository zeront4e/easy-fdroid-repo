//go:build windows

package main

import "fmt"

// acquireRepoLock is not implemented on Windows: the tool targets Linux
// (the release binaries are linux/amd64 and linux/arm64). It returns an
// error instead of silently running without serialization.
func acquireRepoLock(repoDir string) (func(), error) {
	return nil, fmt.Errorf("concurrent-add locking is not supported on Windows; use a Linux host for %s", repoDir)
}
