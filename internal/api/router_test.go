package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/app/server"
	"github.com/cloudwego/hertz/pkg/common/ut"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/api/handler"
	"github.com/zfd81/groot/internal/api/middleware"
	"github.com/zfd81/groot/internal/api/websession"
	"github.com/zfd81/groot/internal/config"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/monitoring"
	"github.com/zfd81/groot/internal/ratelimit"
)

// assertJSONEnvelope 校验响应是 OpenAI 错误信封：状态码、Content-Type 与四个字段齐全。
func assertJSONEnvelope(t *testing.T, w *ut.ResponseRecorder, status int, code string) {
	t.Helper()
	resp := w.Result()
	if resp.StatusCode() != status {
		t.Fatalf("status = %d, want %d; body=%s", resp.StatusCode(), status, resp.Body())
	}
	if ct := string(resp.Header.ContentType()); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	raw := resp.Body()
	var envl errbody.Envelope
	if err := json.Unmarshal(raw, &envl); err != nil {
		t.Fatalf("响应体不是合法 JSON: %v; body=%s", err, raw)
	}
	// 四字段齐全：message / type / param / code 都必须出现在 JSON 里（无值时是 null）
	var top map[string]json.RawMessage
	if err := json.Unmarshal(raw, &top); err != nil {
		t.Fatalf("解析响应体失败: %v", err)
	}
	inner, ok := top["error"]
	if !ok {
		t.Fatalf("响应体缺少 error 对象: %s", raw)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(inner, &fields); err != nil {
		t.Fatalf("解析 error 对象失败: %v", err)
	}
	for _, k := range []string{"message", "type", "param", "code"} {
		if _, ok := fields[k]; !ok {
			t.Errorf("错误信封缺少字段 %s: %s", k, raw)
		}
	}
	if envl.Error.Type != errbody.TypeInvalidRequest {
		t.Errorf("type = %q, want %q", envl.Error.Type, errbody.TypeInvalidRequest)
	}
	if envl.Error.Code == nil || *envl.Error.Code != code {
		t.Errorf("code = %v, want %s", envl.Error.Code, code)
	}
}

// TestNoRoute_ReturnsJSONEnvelope 未匹配路径返回 404 信封，而不是框架默认的纯文本。
func TestNoRoute_ReturnsJSONEnvelope(t *testing.T) {
	h := server.New()
	registerFallbackHandlers(h)

	w := ut.PerformRequest(h.Engine, consts.MethodGet, "/no/such/path", nil)
	assertJSONEnvelope(t, w, consts.StatusNotFound, errbody.CodeInvalidRequest)
}

// TestNoMethod_ReturnsJSONEnvelope 开启 HandleMethodNotAllowed 时方法不匹配返回 405 信封。
// 生产配置不开启该选项（见 NewServer），这里只验证 NoMethod 兜底本身可用。
func TestNoMethod_ReturnsJSONEnvelope(t *testing.T) {
	h := server.New(server.WithHandleMethodNotAllowed(true))
	registerFallbackHandlers(h)
	h.GET("/only-get", func(ctx context.Context, rc *app.RequestContext) {
		rc.String(consts.StatusOK, "ok")
	})

	w := ut.PerformRequest(h.Engine, consts.MethodPost, "/only-get", nil)
	assertJSONEnvelope(t, w, consts.StatusMethodNotAllowed, errbody.CodeInvalidRequest)
}

// TestMethodMismatch_Returns404 生产配置（未开启 HandleMethodNotAllowed）下，
// 方法不匹配落到 NoRoute 返回 404 信封：该分支只含全局中间件，若改走 405 会绕过
// 挂在路由分组上的鉴权中间件，让无凭证请求探测到路径是否存在。
func TestMethodMismatch_Returns404(t *testing.T) {
	h := server.New()
	registerFallbackHandlers(h)
	h.GET("/only-get", func(ctx context.Context, rc *app.RequestContext) {
		rc.String(consts.StatusOK, "ok")
	})

	w := ut.PerformRequest(h.Engine, consts.MethodPost, "/only-get", nil)
	assertJSONEnvelope(t, w, consts.StatusNotFound, errbody.CodeInvalidRequest)
}

// TestMonitoringOverview_Unauthorized_Returns401 未登录请求 /web/monitoring/overview 返回 401。
func TestMonitoringOverview_Unauthorized_Returns401(t *testing.T) {
	h := server.New()
	store := websession.NewStore(time.Hour)
	limiter, err := ratelimit.New(config.RateLimitConfig{})
	if err != nil {
		t.Fatalf("ratelimit.New: %v", err)
	}
	t.Cleanup(limiter.Stop)
	RegisterRoutes(h,
		middleware.NewAuthMiddleware(config.SecurityConfig{}, store, nil, logger.NewNop()),
		middleware.NewRateLimitMiddleware(limiter), store,
		&handler.ChatHandler{}, &handler.StatusHandler{}, &handler.DetailHandler{},
		&handler.StopHandler{}, &handler.SessionHandler{}, &handler.HealthHandler{},
		&handler.SkillsHandler{}, &handler.AgentsHandler{}, &handler.ToolsHandler{},
		&handler.ModelsHandler{}, &handler.ModelsPublicHandler{}, &handler.WebAuthHandler{},
		&handler.APIKeysHandler{}, &handler.ClusterHandler{}, &handler.LogsHandler{}, nil,
		&handler.SyncHandler{}, &handler.TranscriptionHandler{}, &handler.SpeechHandler{},
		&handler.ImageHandler{}, &handler.SettingHandler{},
		handler.NewMonitoringHandler(nil, func() string { return "" }, logger.NewNop()),
		handler.NewMonitoringLocalHandler(nil, routerLocalSecrets("shared-route-secret"), nil, logger.NewNop()), nil,
	)

	w := ut.PerformRequest(h.Engine, consts.MethodGet, "/web/monitoring/overview", nil)
	if w.Result().StatusCode() != consts.StatusUnauthorized {
		t.Fatalf("status = %d, want 401", w.Result().StatusCode())
	}
	var envl errbody.Envelope
	if err := json.Unmarshal(w.Result().Body(), &envl); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, w.Result().Body())
	}
	if envl.Error.Type != errbody.TypeAuthentication {
		t.Errorf("error.type = %q, want %q", envl.Error.Type, errbody.TypeAuthentication)
	}
}

// routerLocalSecrets is deterministic configuration at the route boundary.
// It is not the production Settings reader and never signs with previous.
type routerLocalSecrets string

func (s routerLocalSecrets) MonitoringSecrets(context.Context) (string, string, error) {
	return string(s), "", nil
}

type routerLocalSnapshot struct {
	calls int
}

func (s *routerLocalSnapshot) Snapshot(context.Context) (monitoring.LocalSnapshot, error) {
	s.calls++
	return monitoring.LocalSnapshot{
		RegID: "local-instance", HostID: "server-a", Hostname: "server-a",
		SampledAt: 1796800000000, ActiveChats: 0, CompletedChats: 0,
	}, nil
}

func performMonitoringRequest(h *server.Hertz, req *http.Request) *ut.ResponseRecorder {
	headers := make([]ut.Header, 0, len(req.Header))
	for key, values := range req.Header {
		for _, value := range values {
			headers = append(headers, ut.Header{Key: key, Value: value})
		}
	}
	return ut.PerformRequest(h.Engine, consts.MethodGet, req.URL.Path, nil, headers...)
}

func TestMonitoringLocalRoute_DoesNotUseWebSessionOrAPIKey(t *testing.T) {
	h := server.New()
	store := websession.NewStore(time.Hour)
	limiter, err := ratelimit.New(config.RateLimitConfig{})
	if err != nil {
		t.Fatalf("ratelimit.New: %v", err)
	}
	t.Cleanup(limiter.Stop)
	local := &routerLocalSnapshot{}
	RegisterRoutes(h,
		middleware.NewAuthMiddleware(config.SecurityConfig{}, store, nil, logger.NewNop()),
		middleware.NewRateLimitMiddleware(limiter), store,
		&handler.ChatHandler{}, &handler.StatusHandler{}, &handler.DetailHandler{},
		&handler.StopHandler{}, &handler.SessionHandler{}, &handler.HealthHandler{},
		&handler.SkillsHandler{}, &handler.AgentsHandler{}, &handler.ToolsHandler{},
		&handler.ModelsHandler{}, &handler.ModelsPublicHandler{}, &handler.WebAuthHandler{},
		&handler.APIKeysHandler{}, &handler.ClusterHandler{}, &handler.LogsHandler{}, nil,
		&handler.SyncHandler{}, &handler.TranscriptionHandler{}, &handler.SpeechHandler{},
		&handler.ImageHandler{}, &handler.SettingHandler{},
		handler.NewMonitoringHandler(nil, func() string { return "local-instance" }, logger.NewNop()),
		handler.NewMonitoringLocalHandler(local, routerLocalSecrets("shared-route-secret"),
			func() string { return "local-instance" }, logger.NewNop()), nil,
	)

	// A valid business session must not unlock the local instance endpoint.
	cookieReq, err := http.NewRequest(http.MethodGet, "http://example.invalid/web/monitoring/local", nil)
	if err != nil {
		t.Fatal(err)
	}
	cookieReq.Header.Set("Cookie", websession.CookieName+"="+store.Create("web-user"))
	w := ut.PerformRequest(h.Engine, consts.MethodGet, "/web/monitoring/local", nil,
		ut.Header{Key: "Cookie", Value: cookieReq.Header.Get("Cookie")})
	if w.Result().StatusCode() != consts.StatusUnauthorized {
		t.Fatalf("valid-cookie local status = %d, want 401", w.Result().StatusCode())
	}
	req, err := http.NewRequest(http.MethodGet, "http://example.invalid/web/monitoring/local", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Cookie", websession.CookieName+"=invalid-web-cookie")
	req.Header.Set("Authorization", "Bearer unrelated-business-api-key")
	w = performMonitoringRequest(h, req)
	if w.Result().StatusCode() != consts.StatusUnauthorized {
		t.Fatalf("cookie/API-key local status = %d, want 401", w.Result().StatusCode())
	}
	if local.calls != 0 {
		t.Fatalf("cookie/API-key caused %d local samples, want 0", local.calls)
	}

	// The requester is a different cluster member; its signed identity is not
	// required to equal this instance's ID.
	now := time.Now()
	req, err = http.NewRequest(http.MethodGet, "http://example.invalid/web/monitoring/local", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Groot-Reg-ID", "another-cluster-instance")
	req.Header.Set("X-Groot-Timestamp", strconv.FormatInt(now.Unix(), 10))
	req.Header.Set("X-Groot-Signature", monitoring.SignLocalRequest("another-cluster-instance", now, "shared-route-secret"))
	w = performMonitoringRequest(h, req)
	if w.Result().StatusCode() != consts.StatusOK {
		t.Fatalf("HMAC local status = %d, want 200; body=%s", w.Result().StatusCode(), w.Result().Body())
	}
	var snapshot monitoring.LocalSnapshot
	if err := json.Unmarshal(w.Result().Body(), &snapshot); err != nil || snapshot.RegID != "local-instance" {
		t.Fatalf("HMAC local response = %+v, err=%v", snapshot, err)
	}
	if local.calls != 1 {
		t.Fatalf("HMAC local samples = %d, want 1", local.calls)
	}

	// HMAC is scoped to the fixed local request string. It grants no Web
	// session and cannot be replayed as authorization for the overview.
	overviewSignedReq, err := http.NewRequest(http.MethodGet, "http://example.invalid/web/monitoring/overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	overviewSignedReq.Header.Set("X-Groot-Reg-ID", "another-cluster-instance")
	overviewSignedReq.Header.Set("X-Groot-Timestamp", strconv.FormatInt(now.Unix(), 10))
	overviewSignedReq.Header.Set("X-Groot-Signature", monitoring.SignLocalRequest("another-cluster-instance", now, "shared-route-secret"))
	w = performMonitoringRequest(h, overviewSignedReq)
	if w.Result().StatusCode() != consts.StatusUnauthorized {
		t.Fatalf("signed overview without session status = %d, want 401", w.Result().StatusCode())
	}
	overviewReq, err := http.NewRequest(http.MethodGet, "http://example.invalid/web/monitoring/overview", nil)
	if err != nil {
		t.Fatal(err)
	}
	overviewReq.Header.Set("Cookie", websession.CookieName+"="+store.Create("web-user"))
	w = performMonitoringRequest(h, overviewReq)
	if w.Result().StatusCode() != consts.StatusOK {
		t.Fatalf("session overview status = %d, want 200; body=%s", w.Result().StatusCode(), w.Result().Body())
	}
}
