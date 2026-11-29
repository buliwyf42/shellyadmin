package api

import (
	"errors"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/gin-gonic/gin"

	"shellyadmin/internal/middleware"
	"shellyadmin/internal/models"
	"shellyadmin/internal/services"
)

// GetDevices returns the fleet inventory as the slim DeviceListView shape
// (M8 — docs/plans/phase-4b-refactor-block.md Block 4b.2). Compliance
// verdicts + per-component counts are stamped on the underlying
// models.Device by AppService.GetDevices() before the projection runs.
func (h *Handler) GetDevices(c *gin.Context) {
	devices, err := h.service.GetDevices()
	if err != nil {
		h.respondError(c, http.StatusInternalServerError, "internal error", err)
		return
	}
	c.JSON(http.StatusOK, models.ToListViews(devices))
}

// GetDeviceDetail returns the full per-device detail (raw config +
// raw status snapshots plus the compliance result). Target accepts
// MAC, IP, or device name.
func (h *Handler) GetDeviceDetail(c *gin.Context) {
	detail, err := h.service.GetDeviceDetail(c.Param("target"))
	if err != nil {
		h.respondUserError(c, http.StatusNotFound, err)
		return
	}
	c.JSON(http.StatusOK, detail)
}

// ListDeviceActions returns the catalog of `Shelly.ListMethods`-derived
// per-device actions that the operator can trigger from the Device
// Detail page.
func (h *Handler) ListDeviceActions(c *gin.Context) {
	actions, err := h.service.ListDeviceActions(c.Param("target"))
	if err != nil {
		h.respondUserError(c, http.StatusNotFound, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"actions": actions})
}

// ExecuteDeviceAction runs a named action against a specific device.
// The action surface and risk catalog live in
// services.ExecuteDeviceAction; the handler is a thin pass-through.
func (h *Handler) ExecuteDeviceAction(c *gin.Context) {
	var req services.DeviceActionRequest
	if err := decodeJSON(c, &req, 4*1024); err != nil && !errors.Is(err, io.EOF) {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if firmwareClassAction(c.Param("action")) && !patHasScope(c, scopeFirmwareWrite) {
		abortMissingScope(c, scopeFirmwareWrite)
		return
	}
	result, err := h.service.ExecuteDeviceAction(c.Request.Context(), c.Param("target"), c.Param("action"), req)
	if err != nil {
		h.respondUserError(c, http.StatusBadRequest, err)
		return
	}
	c.JSON(http.StatusOK, result)
}

// RefreshDevices kicks off a refresh of every known device. Returns the
// updated inventory (DeviceListView shape) once the job completes.
func (h *Handler) RefreshDevices(c *gin.Context) {
	devices, err := h.service.RefreshDevices(c.Request.Context())
	if err != nil {
		h.respondError(c, http.StatusInternalServerError, "internal error", err)
		return
	}
	c.JSON(http.StatusOK, models.ToListViews(devices))
}

// RefreshDevice refreshes a single device. Target accepts MAC, IP, or
// device name. Returns the post-refresh inventory in DeviceListView shape.
func (h *Handler) RefreshDevice(c *gin.Context) {
	var req struct {
		Target string `json:"target"`
	}
	if err := decodeJSON(c, &req, 4*1024); err != nil || req.Target == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "target required"})
		return
	}
	devices, err := h.service.RefreshDevice(c.Request.Context(), req.Target)
	if err != nil {
		h.respondUserError(c, http.StatusBadRequest, err)
		return
	}
	c.JSON(http.StatusOK, models.ToListViews(devices))
}

// ForgetDevice removes a device row from the inventory entirely. The
// device is not contacted; only the local record is dropped.
func (h *Handler) ForgetDevice(c *gin.Context) {
	var req struct {
		Target string `json:"target"`
	}
	if err := decodeJSON(c, &req, 4*1024); err != nil || req.Target == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "target required"})
		return
	}
	if err := h.service.ForgetDevice(req.Target); err != nil {
		h.respondError(c, http.StatusInternalServerError, "internal error", err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"ok": true})
}

// BulkAction is the multi-device action surface used by the Devices
// page. dry_run=true returns the preview (eligible / skipped / risk);
// dry_run=false executes against every eligible target.
func (h *Handler) BulkAction(c *gin.Context) {
	var req services.BulkActionRequest
	if err := decodeJSON(c, &req, 16*1024); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request"})
		return
	}
	if firmwareClassAction(req.Action) && !patHasScope(c, scopeFirmwareWrite) {
		abortMissingScope(c, scopeFirmwareWrite)
		return
	}
	if req.DryRun {
		preview, err := h.service.PreviewBulkAction(req)
		if err != nil {
			h.respondUserError(c, http.StatusBadRequest, err)
			return
		}
		c.JSON(http.StatusOK, gin.H{"dry_run": true, "preview": preview})
		return
	}
	results, err := h.service.BulkAction(c.Request.Context(), req)
	if err != nil {
		h.respondUserError(c, http.StatusBadRequest, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"dry_run": false, "results": results})
}

// scopeFirmwareWrite is the scope POST /api/firmware/update requires.
const scopeFirmwareWrite = "firmware:write"

// firmwareClassAction reports whether a device or bulk action installs,
// rolls back or schedules firmware. These sit on devices:write routes but do
// what POST /api/firmware/update does, so a PAT needs firmware:write for them
// as well.
func firmwareClassAction(action string) bool {
	base, _, _ := strings.Cut(strings.TrimSpace(action), ":")
	switch base {
	case "firmware_update", "ota_revert", "set_auto_update":
		return true
	}
	return false
}

// patHasScope is true for cookie sessions (all scopes) and for PATs that hold
// scope or admin. RequireScope already gated the route itself.
func patHasScope(c *gin.Context, scope string) bool {
	if middleware.AuthMethod(c) != middleware.AuthMethodPAT {
		return true
	}
	granted := middleware.PATScopes(c)
	return slices.Contains(granted, scope) || slices.Contains(granted, middleware.ScopeAdmin)
}

func abortMissingScope(c *gin.Context, scope string) {
	c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"error": "missing scope", "required_scope": scope})
}
