package handler

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"
	"github.com/cloudwego/hertz/pkg/route/param"

	"github.com/zfd81/groot/internal/db"
	"github.com/zfd81/groot/internal/logger"
	"github.com/zfd81/groot/internal/memory"
	"github.com/zfd81/groot/internal/repo/memorydb"
)

// newDetailContext 构造 GET /chat/{sid}/{cid} 的 RequestContext；cid 为空时只注入 sid。
func newDetailContext(sid, cid string) *app.RequestContext {
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	uri := "/chat/" + sid
	if cid != "" {
		uri += "/" + cid
	}
	rc.Request.SetRequestURI(uri)
	rc.Params = append(rc.Params, param.Param{Key: "sid", Value: sid})
	if cid != "" {
		rc.Params = append(rc.Params, param.Param{Key: "cid", Value: cid})
	}
	return rc
}

// seedChat 创建归属 (tenant,user) 的会话 sid，并在其下写入一条对话记录 cid。
func seedChat(t *testing.T, mem *memory.Manager, sid, tenant, user, cid string) {
	t.Helper()
	if err := mem.CreateSession(sid, tenant, user, ""); err != nil {
		t.Fatalf("CreateSession(%s): %v", sid, err)
	}
	err := mem.SaveChatRecord(sid, &memory.ChatRecord{
		ChatID:      cid,
		Instruction: "hello",
		Result:      "world",
		Status:      "completed",
		StartedAt:   time.Now(),
	})
	if err != nil {
		t.Fatalf("SaveChatRecord(%s/%s): %v", sid, cid, err)
	}
}

func TestDetail_ForeignSessionIs404(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChat(t, mem, "s1", "crm", "u1", "c1")
	h := NewDetailHandler(mem)

	rc := newDetailContext("s1", "c1")
	setIdentity(rc, "svc", "erp", "u1")
	h.Serve(context.Background(), rc)

	if rc.Response.StatusCode() != 404 {
		t.Fatalf("status = %d, want 404; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if got := string(rc.Response.Body()); got != sessionNotFoundBody {
		t.Fatalf("body = %s, want %s", got, sessionNotFoundBody)
	}
}

func TestDetail_ForeignUserIs404(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChat(t, mem, "s1", "crm", "u1", "c1")
	h := NewDetailHandler(mem)

	rc := newDetailContext("s1", "c1")
	setIdentity(rc, "svc", "crm", "u2")
	h.Serve(context.Background(), rc)

	if rc.Response.StatusCode() != 404 {
		t.Fatalf("status = %d, want 404; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if got := string(rc.Response.Body()); got != sessionNotFoundBody {
		t.Fatalf("body = %s, want %s", got, sessionNotFoundBody)
	}
}

func TestDetail_ForeignChatIs404(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChat(t, mem, "s1", "crm", "u1", "c1")
	seedChat(t, mem, "s2", "crm", "u1", "c2")
	h := NewDetailHandler(mem)

	// s2 归属正确，但 c1 属于 s1 → task_not_found
	rc := newDetailContext("s2", "c1")
	setIdentity(rc, "svc", "crm", "u1")
	h.Serve(context.Background(), rc)

	assertErrorEnvelope(t, rc, 404, "对话记录不存在",
		"invalid_request_error", "", "task_not_found")
}

func TestDetail_OwnerOK(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChat(t, mem, "s1", "crm", "u1", "c1")
	h := NewDetailHandler(mem)

	rc := newDetailContext("s1", "c1")
	setIdentity(rc, "svc", "crm", "u1")
	h.Serve(context.Background(), rc)

	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status = %d, want 200; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
}

func TestDetail_MissingTenantIs403(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChat(t, mem, "s1", "crm", "u1", "c1")
	h := NewDetailHandler(mem)

	rc := newDetailContext("s1", "c1")
	setIdentity(rc, "svc", "", "u1")
	h.Serve(context.Background(), rc)

	if rc.Response.StatusCode() != 403 {
		t.Fatalf("status = %d, want 403; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
}

func TestGetLatest_ForeignSessionIs404(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChat(t, mem, "s1", "crm", "u1", "c1")
	h := NewDetailHandler(mem)

	rc := newDetailContext("s1", "")
	setIdentity(rc, "svc", "erp", "u1")
	h.GetLatest(context.Background(), rc)

	if rc.Response.StatusCode() != 404 {
		t.Fatalf("status = %d, want 404; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if got := string(rc.Response.Body()); got != sessionNotFoundBody {
		t.Fatalf("body = %s, want %s", got, sessionNotFoundBody)
	}
}

func TestGetLatest_OwnerOK(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChat(t, mem, "s1", "crm", "u1", "c1")
	h := NewDetailHandler(mem)

	rc := newDetailContext("s1", "")
	setIdentity(rc, "svc", "crm", "u1")
	h.GetLatest(context.Background(), rc)

	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status = %d, want 200; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
}

func TestGetLatest_WebAdminOK(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChat(t, mem, "s1", "crm", "u1", "c1")
	h := NewDetailHandler(mem)

	rc := newDetailContext("s1", "")
	setIdentity(rc, "web", "", "")
	h.GetLatest(context.Background(), rc)

	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status = %d, want 200; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
}

func TestGetLatest_MissingUserIs400(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChat(t, mem, "s1", "crm", "u1", "c1")
	h := NewDetailHandler(mem)

	rc := newDetailContext("s1", "")
	setIdentity(rc, "svc", "crm", "")
	h.GetLatest(context.Background(), rc)

	if rc.Response.StatusCode() != 400 {
		t.Fatalf("status = %d, want 400; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
}

// newExecutionsContext 构造 GET /chat/{sid}/{cid}/executions 的 RequestContext。
func newExecutionsContext(sid, cid string) *app.RequestContext {
	rc := newDetailContext(sid, cid)
	rc.Request.SetRequestURI("/chat/" + sid + "/" + cid + "/executions")
	return rc
}

// executionsBody 是 executions 接口响应的原始形态；executions 保留原始 JSON 以便区分 [] 与 null。
type executionsBody struct {
	Status     string `json:"status"`
	SessionID  string `json:"session_id"`
	Executions []struct {
		ChatID       string `json:"chat_id"`
		ParentChatID string `json:"parent_chat_id"`
		RootChatID   string `json:"root_chat_id"`
		AgentName    string `json:"agent_name"`
		SessionID    string `json:"session_id"`
		TotalTokens  int    `json:"total_tokens"`
	} `json:"executions"`
	Usage struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
}

func decodeExecutions(t *testing.T, rc *app.RequestContext) executionsBody {
	t.Helper()
	if got := rc.Response.StatusCode(); got != 200 {
		t.Fatalf("status = %d, want 200; body=%s", got, rc.Response.Body())
	}
	var body executionsBody
	if err := json.Unmarshal(rc.Response.Body(), &body); err != nil {
		t.Fatalf("unmarshal: %v body=%s", err, rc.Response.Body())
	}
	return body
}

// seedChatTree 创建归属 (crm,u1) 的会话 s1，并写入一棵三节点的委派树：
// root → root-coder → root-coder-tester，开始时间依次递增。
func seedChatTree(t *testing.T, mem *memory.Manager) {
	t.Helper()
	if err := mem.CreateSession("s1", "crm", "u1", ""); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	base := time.Now().Add(-time.Minute)
	root := &memory.ChatRecord{
		ChatID: "root", Instruction: "做个功能", Result: "完成", Status: "completed", StartedAt: base,
		PromptTokens: 100, CompletionTokens: 10, TotalTokens: 110,
	}
	children := []*memory.ChatRecord{
		{
			ChatID: "root-coder", ParentChatID: "root", AgentName: "coder", Instruction: "写代码",
			Status: "completed", StartedAt: base.Add(time.Second),
			PromptTokens: 20, CompletionTokens: 2, TotalTokens: 22,
		},
		{
			ChatID: "root-coder-tester", ParentChatID: "root-coder", AgentName: "tester", Instruction: "跑测试",
			Status: "failed", StartedAt: base.Add(2 * time.Second),
			PromptTokens: 3, CompletionTokens: 1, TotalTokens: 4,
		},
	}
	if err := mem.SaveChatTree("s1", root, children); err != nil {
		t.Fatalf("SaveChatTree: %v", err)
	}
}

// TestExecutions_ReturnsTreeAndUsage 验证按顶层记录的 chat_id 取回整棵委派树：
// 记录按开始时间升序，usage 是整棵树的 token 合计。
func TestExecutions_ReturnsTreeAndUsage(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChatTree(t, mem)
	h := NewDetailHandler(mem)

	rc := newExecutionsContext("s1", "root")
	setIdentity(rc, "svc", "crm", "u1")
	h.Executions(context.Background(), rc)

	body := decodeExecutions(t, rc)
	if body.Status != "success" || body.SessionID != "s1" {
		t.Errorf("status/session_id = %q/%q, want success/s1", body.Status, body.SessionID)
	}
	want := []struct{ chatID, parent, agentName string }{
		{"root", "", ""},
		{"root-coder", "root", "coder"},
		{"root-coder-tester", "root-coder", "tester"},
	}
	if len(body.Executions) != len(want) {
		t.Fatalf("executions 条数 = %d, want %d; body=%s", len(body.Executions), len(want), rc.Response.Body())
	}
	for i, w := range want {
		got := body.Executions[i]
		if got.ChatID != w.chatID || got.ParentChatID != w.parent || got.AgentName != w.agentName ||
			got.RootChatID != "root" || got.SessionID != "s1" {
			t.Errorf("executions[%d] = %+v, want chat_id=%s parent_chat_id=%s agent_name=%s root_chat_id=root",
				i, got, w.chatID, w.parent, w.agentName)
		}
	}
	if body.Usage.PromptTokens != 123 || body.Usage.CompletionTokens != 13 || body.Usage.TotalTokens != 136 {
		t.Errorf("usage = %+v, want 123/13/136", body.Usage)
	}
}

// TestExecutions_ChildChatIDReturns404 验证 cid 是被委派记录时返回 404。
func TestExecutions_ChildChatIDReturns404(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChatTree(t, mem)
	h := NewDetailHandler(mem)

	rc := newExecutionsContext("s1", "root-coder")
	setIdentity(rc, "svc", "crm", "u1")
	h.Executions(context.Background(), rc)

	assertErrorEnvelope(t, rc, 404, "对话记录不存在",
		"invalid_request_error", "", "task_not_found")
}

// TestExecutions_UnknownChatReturns404 验证 cid 不存在、或属于调用者的另一个会话时返回 404。
func TestExecutions_UnknownChatReturns404(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChatTree(t, mem)
	seedChat(t, mem, "s2", "crm", "u1", "c2")
	h := NewDetailHandler(mem)

	for _, tc := range []struct{ sid, cid string }{{"s1", "nope"}, {"s2", "root"}} {
		rc := newExecutionsContext(tc.sid, tc.cid)
		setIdentity(rc, "svc", "crm", "u1")
		h.Executions(context.Background(), rc)

		assertErrorEnvelope(t, rc, 404, "对话记录不存在",
			"invalid_request_error", "", "task_not_found")
	}
}

// TestExecutions_OwnershipEnforced 验证归属校验与 GET /chat/{sid}/{cid} 相同：
// 其他租户或用户得到 404 会话不存在，缺租户 403，缺用户 400，Web 管理员可读。
func TestExecutions_OwnershipEnforced(t *testing.T) {
	_, mem, _ := newSearchTestHandler(t)
	seedChatTree(t, mem)
	h := NewDetailHandler(mem)

	for _, id := range [][3]string{{"svc", "erp", "u1"}, {"svc", "crm", "u2"}} {
		rc := newExecutionsContext("s1", "root")
		setIdentity(rc, id[0], id[1], id[2])
		h.Executions(context.Background(), rc)
		if rc.Response.StatusCode() != 404 {
			t.Fatalf("%v: status = %d, want 404; body=%s", id, rc.Response.StatusCode(), rc.Response.Body())
		}
		if got := string(rc.Response.Body()); got != sessionNotFoundBody {
			t.Fatalf("%v: body = %s, want %s", id, got, sessionNotFoundBody)
		}
	}

	rc := newExecutionsContext("s1", "root")
	setIdentity(rc, "svc", "", "u1")
	h.Executions(context.Background(), rc)
	if rc.Response.StatusCode() != 403 {
		t.Fatalf("缺租户: status = %d, want 403; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}

	rc = newExecutionsContext("s1", "root")
	setIdentity(rc, "svc", "crm", "")
	h.Executions(context.Background(), rc)
	if rc.Response.StatusCode() != 400 {
		t.Fatalf("缺用户: status = %d, want 400; body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}

	rc = newExecutionsContext("s1", "root")
	setIdentity(rc, "web", "", "")
	h.Executions(context.Background(), rc)
	if got := decodeExecutions(t, rc); len(got.Executions) != 3 {
		t.Fatalf("Web 管理员应读到整棵树，实际 %d 条", len(got.Executions))
	}
}

// TestExecutions_LegacyRecordWithoutRootID 验证既有记录没有 root_chat_id 时，
// 返回该记录自身，usage 取该记录的三项 token。
func TestExecutions_LegacyRecordWithoutRootID(t *testing.T) {
	sqlxDB, dialect, err := db.Open(nil, t.TempDir())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { sqlxDB.Close() })
	mem := memory.NewManager(logger.NewNop(), memorydb.New(sqlxDB, dialect))

	if err := mem.CreateSession("s1", "crm", "u1", ""); err != nil {
		t.Fatalf("CreateSession: %v", err)
	}
	if err := mem.SaveChatRecord("s1", &memory.ChatRecord{
		ChatID: "old", Instruction: "hello", Result: "world", Status: "completed", StartedAt: time.Now(),
		PromptTokens: 7, CompletionTokens: 5, TotalTokens: 12,
	}); err != nil {
		t.Fatalf("SaveChatRecord: %v", err)
	}
	if _, err := sqlxDB.Exec(`UPDATE memory_chats SET root_chat_id = '' WHERE chat_id = 'old'`); err != nil {
		t.Fatalf("清空 root_chat_id: %v", err)
	}

	rc := newExecutionsContext("s1", "old")
	setIdentity(rc, "svc", "crm", "u1")
	NewDetailHandler(mem).Executions(context.Background(), rc)

	body := decodeExecutions(t, rc)
	if len(body.Executions) != 1 || body.Executions[0].ChatID != "old" {
		t.Fatalf("应返回该记录自身，实际 %s", rc.Response.Body())
	}
	if body.Usage.PromptTokens != 7 || body.Usage.CompletionTokens != 5 || body.Usage.TotalTokens != 12 {
		t.Errorf("usage = %+v, want 7/5/12", body.Usage)
	}
	if strings.Contains(string(rc.Response.Body()), `"executions":null`) {
		t.Errorf("executions 不应为 null: %s", rc.Response.Body())
	}
}
