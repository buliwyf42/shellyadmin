package mcp

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"shellyadmin/internal/db"
	"shellyadmin/internal/middleware"
	"shellyadmin/internal/services"
	"shellyadmin/internal/services/audit"
)

// Build constructs the MCP HTTP listener wrapping a freshly built
// *services.AppService over the shared *db.DB. The returned *http.Server
// has the same timeouts as the main API listener and is owned by the
// caller; cmd/shellyctl/main.go runs it in a goroutine and Shutdown()s
// it during signal handling.
//
// token must be non-empty — Build returns an error otherwise. Callers
// gate construction on the operator having set SHELLYADMIN_MCP_TOKEN.
//
// version is the resolved app version stamped on the MCP Implementation
// announce message so clients can record which build they're talking to.
func Build(database *db.DB, dataDir, token, bind, port, version string) (*http.Server, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("mcp: token is required")
	}
	if port == "" {
		port = "8081"
	}
	if bind == "" {
		bind = "0.0.0.0"
	}

	svc := services.NewAppService(database, dataDir, func(ctx context.Context, level, msg string) {
		_ = database.AddLogWithAttrs(level, services.SanitizeLogMessage(msg), middleware.FromContext(ctx), audit.RiskFromContext(ctx))
	})
	return BuildWithService(svc, token, bind, port, version)
}

// BuildWithService is Build on an existing AppService. Production must use
// this with the process-wide service: a second AppService has its own
// provision/firmware reservation maps, job-spawn mutex and lifecycle
// context, so the per-device interlock between an SPA provision and an MCP
// firmware install would not hold, and MCP-started jobs would escape
// Stop(). Build (fresh service) stays for tests and standalone use.
func BuildWithService(svc *services.AppService, token, bind, port, version string) (*http.Server, error) {
	if strings.TrimSpace(token) == "" {
		return nil, errors.New("mcp: token is required")
	}
	if port == "" {
		port = "8081"
	}
	if bind == "" {
		bind = "0.0.0.0"
	}

	server := mcp.NewServer(&mcp.Implementation{
		Name:    "shellyadmin",
		Version: version,
	}, nil)
	register(server, svc)

	// Stateless: no Mcp-Session-Id is issued or checked, so a client that
	// connected before a container recreate keeps working against the new
	// process instead of getting 404 on its in-memory session id. Safe here
	// because no tool makes a server->client request (sampling, elicitation).
	// Price: a connected client sees added or changed tools only after it
	// reconnects. See ADR-0011.
	streamable := mcp.NewStreamableHTTPHandler(func(_ *http.Request) *mcp.Server {
		return server
	}, &mcp.StreamableHTTPOptions{Stateless: true})

	// S8 — rate-limit the MCP listener at the same token-bucket cadence as
	// the SPA API (300/min/IP), but with a separate counter store so the
	// two surfaces don't starve each other. A stolen MCP token without
	// this would have unbounded RPS even though SPA traffic is gated.
	handler := middleware.MCPRateLimitMiddleware(auth(token, requestIDMiddleware(streamable)))

	httpSrv := &http.Server{
		Addr:              net.JoinHostPort(bind, port),
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	return httpSrv, nil
}

// requestIDMiddleware ensures every MCP tool handler sees a stable
// X-Request-ID in its context. Honours a sane client-supplied header
// (8–64 chars of [A-Za-z0-9_-]); otherwise generates a fresh 16-char
// hex token. Echoes the value back on the response so operators can
// correlate audit rows with client-side traces.
func requestIDMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := middleware.SanitizeInbound(r.Header.Get(middleware.HeaderRequestID))
		if id == "" {
			id = middleware.NewRequestID()
		}
		w.Header().Set(middleware.HeaderRequestID, id)
		ctx := middleware.WithRequestID(r.Context(), id)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
