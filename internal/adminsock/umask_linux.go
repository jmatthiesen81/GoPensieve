package adminsock

import "syscall"

// umask sets the process umask so the socket is created with mode 0600.
func umask(mask int) int { return syscall.Umask(mask) }
