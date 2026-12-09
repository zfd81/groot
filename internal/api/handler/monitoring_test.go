package handler

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/monitoring"
)

// fakeOverviewService is a test double for the overview service.
type fakeOverviewService struct {
	ov  monitoring.Overview
	err error
}

func (f *fakeOverviewService) Snapshot(ctx context.Context, selfID string) (monitoring.Overview, error) {
	return f.ov, f.err
}

// serveMonitoring builds a GET request and runs the handler.
func serveMonitoring(h *MonitoringHandler) *app.RequestContext {
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	h.Serve(context.Background(), rc)
	return rc
}

// TestMonitoringHandler_Success 200 响应包含 self、server_time、hosts。
func TestMonitoringHandler_Success(t *testing.T) {
	svc := &fakeOverviewService{
		ov: monitoring.Overview{
			Self:       "r1",
			ServerTime: 1799999999000,
			Hosts:      []monitoring.Host{},
		},
	}
	h := NewMonitoringHandler(svc, func() string { return "r1" }, logger.NewNop())
	rc := serveMonitoring(h)

	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status = %d, want 200; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	var resp monitoring.Overview
	if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, rc.Response.Body())
	}
	if resp.Self != "r1" {
		t.Errorf("self = %q, want r1", resp.Self)
	}
	if resp.ServerTime != 1799999999000 {
		t.Errorf("server_time = %d, want 1799999999000", resp.ServerTime)
	}
}

// TestMonitoringHandler_SelfPassedToService selfID 从 selfID 函数传给 service。
func TestMonitoringHandler_SelfPassedToService(t *testing.T) {
	var gotSelf string
	svc := &captureOverviewService{
		onSnapshot: func(selfID string) {
			gotSelf = selfID
		},
		ov: monitoring.Overview{Hosts: []monitoring.Host{}},
	}
	h := NewMonitoringHandler(svc, func() string { return "my-reg-id" }, logger.NewNop())
	serveMonitoring(h)
	if gotSelf != "my-reg-id" {
		t.Errorf("selfID passed to service = %q, want my-reg-id", gotSelf)
	}
}

// TestMonitoringHandler_EmptySelf 空 self 传给 service 且响应 current 全为 false。
func TestMonitoringHandler_EmptySelf(t *testing.T) {
	var gotSelf string
	svc := &captureOverviewService{
		onSnapshot: func(selfID string) { gotSelf = selfID },
		ov: monitoring.Overview{
			Self: "",
			Hosts: []monitoring.Host{{
				HostID: "host-a", Current: false,
				Instances: []monitoring.Instance{{RegID: "r1", Current: false}},
			}},
		},
	}
	h := NewMonitoringHandler(svc, func() string { return "" }, logger.NewNop())
	rc := serveMonitoring(h)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status = %d, want 200 even with empty self; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if gotSelf != "" {
		t.Errorf("selfID = %q, want empty", gotSelf)
	}
	var resp monitoring.Overview
	if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Self != "" || len(resp.Hosts) != 1 || resp.Hosts[0].Current || resp.Hosts[0].Instances[0].Current {
		t.Errorf("response = %+v, want empty self and all current false", resp)
	}
}

func TestMonitoringHandler_NilServiceReturnsEmptySnapshot(t *testing.T) {
	h := NewMonitoringHandler(nil, func() string { return "" }, logger.NewNop())
	rc := serveMonitoring(h)

	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status = %d, want 200; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	var resp monitoring.Overview
	if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Self != "" || resp.ServerTime != 0 || resp.Hosts == nil || len(resp.Hosts) != 0 {
		t.Errorf("response = %+v, want empty snapshot with [] hosts", resp)
	}
}

// TestMonitoringHandler_DBError_Returns500 数据库错误返回统一 500 错误信封。
func TestMonitoringHandler_DBError_Returns500(t *testing.T) {
	svc := &fakeOverviewService{err: errors.New("db connection refused")}
	h := NewMonitoringHandler(svc, func() string { return "r1" }, logger.NewNop())
	rc := serveMonitoring(h)

	if rc.Response.StatusCode() != 500 {
		t.Fatalf("status = %d, want 500; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	var envl errbody.Envelope
	if err := json.Unmarshal(rc.Response.Body(), &envl); err != nil {
		t.Fatalf("unmarshal envelope: %v body=%s", err, rc.Response.Body())
	}
	if envl.Error.Type != errbody.TypeAPI {
		t.Errorf("error.type = %q, want %q", envl.Error.Type, errbody.TypeAPI)
	}
	if envl.Error.Code == nil || *envl.Error.Code != errbody.CodeInternalError {
		t.Errorf("error.code = %v, want %s", envl.Error.Code, errbody.CodeInternalError)
	}
}

// TestMonitoringHandler_NilSelfIDFunc selfID 为 nil 时视为空串。
func TestMonitoringHandler_NilSelfIDFunc(t *testing.T) {
	svc := &fakeOverviewService{
		ov: monitoring.Overview{Self: "", Hosts: []monitoring.Host{}},
	}
	h := NewMonitoringHandler(svc, nil, logger.NewNop())
	rc := serveMonitoring(h)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status = %d, want 200 with nil selfID func; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
}

// captureOverviewService captures the selfID argument.
type captureOverviewService struct {
	onSnapshot func(selfID string)
	ov         monitoring.Overview
}

func (c *captureOverviewService) Snapshot(ctx context.Context, selfID string) (monitoring.Overview, error) {
	if c.onSnapshot != nil {
		c.onSnapshot(selfID)
	}
	return c.ov, nil
}
