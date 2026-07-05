// Package app holds process-level wiring concerns shared by the entrypoint,
// such as resolving which roles (HTTP server, NATS worker) the process runs.
package app

import (
	"fmt"
	"strings"
)

// Mode selects which roles the localization process runs.
type Mode string

const (
	// ModeServer runs only the Connect HTTP API server.
	ModeServer Mode = "server"
	// ModeWorker runs only the NATS consumers.
	ModeWorker Mode = "worker"
	// ModeAll runs the HTTP server and the NATS consumers in one process.
	ModeAll Mode = "all"
)

// ResolveMode maps the TARGET environment value to a Mode.
//
// Semantics:
//   - unset/empty or "all" -> ModeAll (server + worker in one process)
//   - "server" or "localization-server" -> ModeServer
//   - "worker" or "localization-worker" -> ModeWorker
//
// Any other value is an error so a typo fails fast instead of silently
// running the wrong role set.
func ResolveMode(target string) (Mode, error) {
	switch strings.ToLower(strings.TrimSpace(target)) {
	case "", "all":
		return ModeAll, nil
	case "server", "localization-server":
		return ModeServer, nil
	case "worker", "localization-worker":
		return ModeWorker, nil
	default:
		return "", fmt.Errorf("unsupported TARGET %q (expected one of: all, server, worker, or empty)", target)
	}
}

// RunsServer reports whether the mode includes the Connect HTTP API server.
func (m Mode) RunsServer() bool {
	return m == ModeServer || m == ModeAll
}

// RunsWorker reports whether the mode includes the NATS consumers.
func (m Mode) RunsWorker() bool {
	return m == ModeWorker || m == ModeAll
}
