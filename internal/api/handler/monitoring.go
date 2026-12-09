package handler

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/monitoring"
)

// OverviewServicer is the subset of monitoring.OverviewService used by the handler.
type OverviewServicer interface {
	Snapshot(ctx context.Context, selfID string) (monitoring.Overview, error)
}

// MonitoringHandler serves GET /web/monitoring/overview.
type MonitoringHandler struct {
	svc    OverviewServicer
	selfID func() string
	log    *logger.Logger
}

// NewMonitoringHandler creates the handler.
//   - svc provides the aggregated snapshot
//   - selfID returns this instance's reg_id; nil is treated as empty string
//   - log is optional; nil uses a no-op logger
func NewMonitoringHandler(svc OverviewServicer, selfID func() string, log *logger.Logger) *MonitoringHandler {
	if log == nil {
		log = logger.NewNop()
	}
	if selfID == nil {
		selfID = func() string { return "" }
	}
	return &MonitoringHandler{svc: svc, selfID: selfID, log: log}
}

// Serve handles GET /web/monitoring/overview.
// Returns 200 with the overview JSON, or 500 with a unified error envelope on DB failure.
func (h *MonitoringHandler) Serve(ctx context.Context, rc *app.RequestContext) {
	if h.svc == nil {
		rc.JSON(200, monitoring.Overview{Self: h.selfID(), Hosts: []monitoring.Host{}})
		return
	}
	ov, err := h.svc.Snapshot(ctx, h.selfID())
	if err != nil {
		h.log.Error("读取监控快照失败", zap.Error(err))
		errbody.Write(rc, 500, "读取监控数据失败", errbody.TypeAPI, "", errbody.CodeInternalError)
		return
	}
	rc.JSON(200, ov)
}
