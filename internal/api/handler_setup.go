package api

import (
	"errors"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/gin-gonic/gin"

	"shellyadmin/internal/services"
)

// minOperatorPasswordLen is the floor for a new operator password set via
// first-run setup or the change-credentials flow. argon2id has no inherent
// length requirement; this is a usability guard against a fat-fingered empty
// or one-character password locking the operator into a trivial credential.
const minOperatorPasswordLen = 8

// SetupStatusResponse is the GET /api/setup/status body. It carries ONLY a
// boolean — never any credential material — because it is served on the
// public (pre-auth) surface so the SPA can choose between the setup screen
// and the login screen on first load.
type SetupStatusResponse struct {
	Configured bool `json:"configured"`
}

// SetupStatus reports whether an operator login exists yet. Public: the SPA
// hits this before authenticating to decide whether to render setup or login.
func (h *Handler) SetupStatus(c *gin.Context) {
	_, _, configured := h.adminCredential()
	c.JSON(http.StatusOK, SetupStatusResponse{Configured: configured})
}

// Setup is the first-run path: with no operator login configured, accept a
// username + password and persist them (argon2id-hashed) as the operator
// account. Public + rate-limited (the only unauthenticated mutation). Once an
// account exists it returns 409 so a second caller cannot overwrite it.
func (h *Handler) Setup(c *gin.Context) {
	if _, _, configured := h.adminCredential(); configured {
		c.JSON(http.StatusConflict, gin.H{"error": "already configured"})
		return
	}
	if reason := crossSiteSetupRequest(c.Request); reason != "" {
		h.logReq(c, "WARN", "first-run setup rejected: "+reason)
		c.JSON(http.StatusForbidden, gin.H{"error": "setup must be sent from the ShellyAdmin page itself"})
		return
	}
	var req struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(c, &req, 4*1024); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if len(req.Password) < minOperatorPasswordLen {
		c.JSON(http.StatusBadRequest, gin.H{"error": "password must be at least 8 characters"})
		return
	}
	if err := h.service.SetupAdminCredential(req.Username, req.Password); err != nil {
		if errors.Is(err, services.ErrAuthAlreadyConfigured) {
			c.JSON(http.StatusConflict, gin.H{"error": "already configured"})
			return
		}
		h.respondError(c, http.StatusInternalServerError, "setup failed", err)
		return
	}
	h.logReq(c, "WARN", "first-run setup completed")
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// crossSiteSetupRequest returns why a setup request looks like it came from
// another site, or "" if it is acceptable. Setup is the one unauthenticated
// mutation and has no CSRF token, so without this a page on any site, opened
// by someone on the LAN, could claim an unconfigured instance with a
// text/plain fetch or form post (CORS "simple" requests need no preflight).
//
//   - Content-Type must be application/json. Browsers send that cross-origin
//     only after a CORS preflight, which this server never answers.
//   - Sec-Fetch-Site, when present, must be same-origin or none.
//   - Origin, when present, must name the host the request was sent to.
//
// ponytail: a DNS-rebinding page is same-origin and passes; a Host allowlist
// would be the next step if that matters.
func crossSiteSetupRequest(r *http.Request) string {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		return "content type is not application/json"
	}
	switch r.Header.Get("Sec-Fetch-Site") {
	case "", "same-origin", "none":
	default:
		return "Sec-Fetch-Site is " + r.Header.Get("Sec-Fetch-Site")
	}
	if origin := r.Header.Get("Origin"); origin != "" {
		u, err := url.Parse(origin)
		if err != nil || !strings.EqualFold(u.Host, r.Host) {
			return "Origin " + origin + " does not match host " + r.Host
		}
	}
	return ""
}
