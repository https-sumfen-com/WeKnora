package main

import (
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/Tencent/WeKnora/internal/skillbridge"
)

func main() {
	listener, err := net.Listen("tcp", "127.0.0.1:8080")
	if err != nil {
		os.Exit(1)
	}
	proxy := skillbridge.NewProxy(os.Stdin, os.Stdout)
	if err := proxy.Ready(); err != nil {
		os.Exit(1)
	}
	server := &http.Server{Handler: proxy, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 5 * time.Second, WriteTimeout: 90 * time.Second, IdleTimeout: 10 * time.Second, ErrorLog: log.New(io.Discard, "", 0)}
	if err := server.Serve(listener); err != nil && err != http.ErrServerClosed {
		os.Exit(1)
	}
}
