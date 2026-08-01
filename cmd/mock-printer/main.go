package main

import (
	"fmt"
	"io"
	"net"
	"os"
)

// mock-printer simulates a thermal receipt printer for testing.
// It accepts TCP connections on port 9100 and discards/acks data.
func main() {
	addr := ":9100"
	if len(os.Args) > 1 {
		addr = os.Args[1]
	}

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Fprintf(os.Stderr, "failed to listen: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("mock-printer listening on %s\n", addr)

	for {
		conn, err := ln.Accept()
		if err != nil {
			fmt.Printf("accept error: %v\n", err)
			continue
		}
		go handle(conn)
	}
}

func handle(conn net.Conn) {
	defer conn.Close()
	n, _ := io.Copy(io.Discard, conn)
	fmt.Printf("mock-printer: received %d bytes\n", n)
}
