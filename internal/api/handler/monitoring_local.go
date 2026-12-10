package handler

import (
	"context"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/monitoring"
)

// LocalSnapshotter is the local-only sampling operation. It never reads the
// cluster member registry or makes a remote request.
type LocalSnapshotter interface {
	Snapshot(context.Context) (monitoring.LocalSnapshot, error)
}

// SecretProvider aliases the monitoring authentication contract for handler
// assembly without duplicating the key-rotation implementation.
type SecretProvider = monitoring.SecretProvider

// MonitoringLocalHandler authenticates an instance-to-instance HMAC before it
// performs any sampling. The supplied selfID identifies this local instance;
// it is intentionally not compared with the remote requester's signed reg_id.
type MonitoringLocalHandler struct {
	local   LocalSnapshotter
	secrets SecretProvider
	selfID  func() string
	log     *logger.Logger
}

func NewMonitoringLocalHandler(local LocalSnapshotter, secrets SecretProvider, selfID func() string, log *logger.Logger) *MonitoringLocalHandler {
	if log == nil {
		log = logger.NewNop()
	}
	if selfID == nil {
		selfID = func() string { return "" }
	}
	return &MonitoringLocalHandler{local: local, secrets: secrets, selfID: selfID, log: log}
}

func (h *MonitoringLocalHandler) Serve(ctx context.Context, rc *app.RequestContext) {
	if h.local == nil || h.secrets == nil {
		errbody.Write(rc, 401, "监控请求认证失败", errbody.TypeAuthentication, "", errbody.CodeInvalidAPIKey)
		return
	}
	current, previous, err := h.secrets.MonitoringSecrets(ctx)
	if err != nil || current == "" {
		errbody.Write(rc, 401, "监控请求认证失败", errbody.TypeAuthentication, "", errbody.CodeInvalidAPIKey)
		return
	}
	regID := string(rc.GetHeader("X-Groot-Reg-ID"))
	timestamp := string(rc.GetHeader("X-Groot-Timestamp"))
	signature := string(rc.GetHeader("X-Groot-Signature"))
	if !monitoring.VerifyLocalRequest(regID, timestamp, signature, time.Now(), current, previous) {
		errbody.Write(rc, 401, "监控请求认证失败", errbody.TypeAuthentication, "", errbody.CodeInvalidAPIKey)
		return
	}

	snapshot, err := h.local.Snapshot(ctx)
	if err != nil {
		// Sampling errors may contain OS details; only log them server-side and
		// never return a partial snapshot or an authentication secret.
		h.log.Error("读取本机监控快照失败", zap.String("reg_id", h.selfID()), zap.Error(err))
		errbody.Write(rc, 500, "读取监控数据失败", errbody.TypeAPI, "", errbody.CodeInternalError)
		return
	}
	rc.JSON(200, snapshot)
}
