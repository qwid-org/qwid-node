package main

import (
	"errors"
	"log"
	"net"
	"net/http"
	"os"
	"runtime"
	"syscall"

	"github.com/qwid-org/qwid-node/cmd/gui/desktop"
	"github.com/qwid-org/qwid-node/cmd/webui/localui"
)

func init() { runtime.LockOSThread() }

func main() {
	ip := "127.0.0.1"
	if len(os.Args) > 1 {
		ip = os.Args[1]
	}
	// The browser checkout opens the local signer on port 8080. When a
	// standalone Web UI already owns it, keep that signer and give Qt its own port.
	listener, err := net.Listen("tcp4", "127.0.0.1:8080")
	if errors.Is(err, syscall.EADDRINUSE) {
		listener, err = net.Listen("tcp4", "127.0.0.1:0")
	}
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()
	localui.InitNode(ip)
	addr := listener.Addr().String()
	server := localui.NewServer(addr)
	go func() {
		if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
			log.Fatal(err)
		}
	}()
	defer server.Close()
	desktop.Run("http://" + addr + "/")
}
