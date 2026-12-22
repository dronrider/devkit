package main

import (
	"errors"
	"net"
)

func runtimePeerUID(_ *net.UnixConn) (uint32, error) {
	return 0, errors.New("проверка UID для автоматической установки доступна на Linux")
}
