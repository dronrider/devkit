package main

import (
	"errors"
	"net"
	"syscall"
	"unsafe"
)

func runtimePeerUID(conn *net.UnixConn) (uint32, error) {
	raw, err := conn.SyscallConn()
	if err != nil {
		return 0, err
	}
	// XNU returns struct xucred for getsockopt(SOL_LOCAL, LOCAL_PEERCRED).
	var credentials struct {
		Version uint32
		UID     uint32
		Groups  int16
		IDs     [16]uint32
	}
	size := uint32(unsafe.Sizeof(credentials))
	var socketErr syscall.Errno
	if err := raw.Control(func(fd uintptr) {
		const solLocal, localPeerCred = 0, 1
		_, _, socketErr = syscall.Syscall6(syscall.SYS_GETSOCKOPT, fd, solLocal, localPeerCred,
			uintptr(unsafe.Pointer(&credentials)), uintptr(unsafe.Pointer(&size)), 0)
	}); err != nil {
		return 0, err
	}
	if socketErr != 0 {
		return 0, socketErr
	}
	if size != uint32(unsafe.Sizeof(credentials)) || credentials.Version != 0 {
		return 0, errors.New("ядро не подтвердило UID клиента Unix-сокета")
	}
	return credentials.UID, nil
}
