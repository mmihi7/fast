package discovery

import (
	"fmt"
	"os"

	"github.com/grandcat/zeroconf"
)

// Server advertises FAST via mDNS.
type Server struct {
	server *zeroconf.Server
}

// New creates and starts an mDNS discovery server.
func New(instanceName string, port int) (*Server, error) {
	host, _ := os.Hostname()
	if instanceName == "" {
		instanceName = host
	}

	srv, err := zeroconf.Register(
		instanceName,
		"_fast._tcp",
		"local.",
		port,
		[]string{"path=/", "version=1.0"},
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf("mdns register: %w", err)
	}
	return &Server{server: srv}, nil
}

// Shutdown stops the mDNS advertisement.
func (s *Server) Shutdown() {
	if s.server != nil {
		s.server.Shutdown()
	}
}
