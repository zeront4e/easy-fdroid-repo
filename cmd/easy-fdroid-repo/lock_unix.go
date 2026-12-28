//go:build !windows

package main

import (
	"fmt"
	"os"
	"path/filepath"
	"syscall"
)

// acquireRepoLock takes an exclusive, non-blocking flock on a lock file in
// repoDir, serializing concurrent adds. The lock file is deliberately left
// behind after release: removing it while another process may already hold
// a flock on it would let a third process lock a fresh inode concurrently.
// A process killed while holding the lock releases the flock automatically,
// leaving only a harmless empty file.
func acquireRepoLock(repoDir string) (func(), error) {
	if err := os.MkdirAll(repoDir, 0o755); err != nil {
		return nil, err
	}

	lockPath := filepath.Join(repoDir, ".easy-fdroid-repo.lock")

	f, err := os.OpenFile(lockPath, os.O_CREATE|os.O_RDWR|syscall.O_NOFOLLOW, 0o644)

	if err != nil {
		return nil, err
	}

	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()

		return nil, fmt.Errorf("another easy-fdroid-repo add is already running for %s: %w", repoDir, err)
	}

	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		
		_ = f.Close()
	}, nil
}
