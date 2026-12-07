// Package instancelock enforces that only one process uses a data directory
// (docs/en/storage.md). The lock is an exclusive, non-blocking flock that the
// kernel releases automatically when the process exits or crashes.
package instancelock

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// FileName is the lock file inside the data directory.
const FileName = ".instance.lock"

// ErrLocked means another process holds the lock.
var ErrLocked = errors.New("data directory is in use by another GoPensieve instance")

// Lock is a held instance lock.
type Lock struct {
	f *os.File
}

// Acquire takes the lock in dir and writes diagnostic information into it.
func Acquire(dir, version string) (*Lock, error) {
	if err := os.MkdirAll(dir, 0o750); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	if err := checkFilesystem(dir); err != nil {
		return nil, err
	}
	path := filepath.Join(dir, FileName)
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o640)
	if err != nil {
		return nil, fmt.Errorf("open lock file: %w", err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		holder, _ := os.ReadFile(path)
		_ = f.Close()
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%w (%s)", ErrLocked, strings.TrimSpace(string(holder)))
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	host, _ := os.Hostname()
	info := fmt.Sprintf("host=%s pid=%d started=%s version=%s\n", host, os.Getpid(), time.Now().UTC().Format(time.RFC3339), version)
	if err := f.Truncate(0); err == nil {
		_, _ = f.WriteAt([]byte(info), 0)
		_ = f.Sync()
	}
	return &Lock{f: f}, nil
}

// Held reports whether the lock is still held by this process.
func (l *Lock) Held() bool { return l != nil && l.f != nil }

// Release frees the lock.
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	if cerr := l.f.Close(); err == nil {
		err = cerr
	}
	l.f = nil
	return err
}

// Filesystem magic numbers on which flock or SQLite WAL are unreliable.
const (
	nfsMagic  = 0x6969
	smbMagic  = 0x517b
	cifsMagic = 0xff534d42
	smb2Magic = 0xfe534d42
)

func checkFilesystem(dir string) error {
	var st syscall.Statfs_t
	if err := syscall.Statfs(dir, &st); err != nil {
		return fmt.Errorf("statfs %s: %w", dir, err)
	}
	switch uint32(st.Type) {
	case nfsMagic, smbMagic, cifsMagic, smb2Magic:
		return fmt.Errorf("data directory %s is on a network filesystem (NFS/SMB), which is not supported: use a local volume", dir)
	}
	return nil
}
