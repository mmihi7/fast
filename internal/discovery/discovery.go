package discovery

import (
	"fmt"
	"os"

	"github.com/grandcat/zeroconf"
)

// ServiceName is the mDNS service type Docket advertises on the venue LAN.
// The agent was previously advertised as "_fast._tcp"; nothing in the workspace
// consumes it, so the rename is safe.
const ServiceName = "_docket._tcp"

// Server advertises Docket via mDNS.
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
		ServiceName,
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
