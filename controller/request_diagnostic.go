package controller

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/QuantumNous/new-api/common"
	"github.com/QuantumNous/new-api/model"
	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

// Administrator authentication is supplied by the existing /api/log route group.
func GetRequestDiagnostics(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	id := c.Param("request_id")
	if id == "" || common.DiagnosticID(id) == "" {
		common.ApiErrorStatus(c, 400, common.NewMessage("Invalid request ID"))
		return
	}
	sink := model.DiagnosticSink
	if sink == nil {
		common.ApiErrorStatus(c, 503, common.NewMessage("Request diagnostics are unavailable"))
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	if c.Query("body") == "1" {
		raw, e := sink.Store.Body(ctx, id)
		if errors.Is(e, gorm.ErrRecordNotFound) {
			c.Status(404)
			return
		}
		if e != nil {
			c.Status(503)
			return
		}
		c.Header("Content-Disposition", "attachment; filename=request-body.bin")
		c.Data(http.StatusOK, "application/octet-stream", raw)
		return
	}
	records, e := sink.Store.Query(ctx, id)
	if errors.Is(e, gorm.ErrRecordNotFound) {
		c.Status(404)
		return
	}
	if e != nil {
		c.Status(503)
		return
	}
	c.JSON(200, gin.H{"success": true, "data": gin.H{"records": records, "persistence_failures": sink.Failures.Load(), "dropped_records": sink.Dropped.Load()}})
}
