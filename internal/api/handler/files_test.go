package handler

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/protocol/consts"

	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/webfiles"
)

// newFilesHandlerForTest 在临时 home 上构造 FilesHandler。
func newFilesHandlerForTest(t *testing.T) (*FilesHandler, string) {
	t.Helper()
	home := t.TempDir()
	for _, p := range []string{"agents/groot/skills/demo", "agents/groot/mcp", "logs"} {
		if err := os.MkdirAll(filepath.Join(home, p), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(home, "agents/groot/agent.md"), []byte("memo"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "config.yaml"), []byte("port: 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "groot.db"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	h, err := NewFilesHandler(home)
	if err != nil {
		t.Fatalf("NewFilesHandler: %v", err)
	}
	return h, home
}

// getCtx 构造带 query 参数的 GET 上下文。
func getCtx(query string) *app.RequestContext {
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodGet)
	rc.Request.SetRequestURI("/web/files/x?" + query)
	return rc
}

// jsonCtx 构造带 JSON body 的上下文。
func jsonCtx(method, body string) *app.RequestContext {
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(method)
	rc.Request.Header.SetContentTypeBytes([]byte("application/json"))
	rc.Request.SetBody([]byte(body))
	return rc
}

// assertEnvelopeError 断言响应为期望的 OpenAI 错误封套：状态码、type 与 code。
// Task 16 涉及的 Web/定时任务 handler 测试共用。
func assertEnvelopeError(t *testing.T, rc *app.RequestContext, status int, typ, code string) {
	t.Helper()
	if got := rc.Response.StatusCode(); got != status {
		t.Fatalf("status = %d, want %d; body=%s", got, status, rc.Response.Body())
	}
	envl := envelopeOf(t, rc).Error
	if envl.Type != typ {
		t.Errorf("type = %q, want %s; body=%s", envl.Type, typ, rc.Response.Body())
	}
	if code == "" {
		if envl.Code != nil {
			t.Errorf("code = %q, want null; body=%s", *envl.Code, rc.Response.Body())
		}
		return
	}
	if envl.Code == nil || *envl.Code != code {
		t.Errorf("code = %v, want %s; body=%s", envl.Code, code, rc.Response.Body())
	}
}

// TestFilesHandler_List 验证列表成功响应与 home 字段。
func TestFilesHandler_List(t *testing.T) {
	h, _ := newFilesHandlerForTest(t)
	rc := getCtx("path=")
	h.List(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	var resp struct {
		Status  string `json:"status"`
		Home    string `json:"home"`
		Entries []struct {
			Name string `json:"name"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(rc.Response.Body(), &resp); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if resp.Status != "success" || resp.Home == "" {
		t.Errorf("resp = %+v", resp)
	}
	for _, e := range resp.Entries {
		if e.Name == "groot.db" {
			t.Error("列表泄露了 groot.db")
		}
	}
}

// TestFilesHandler_ErrorMapping 验证错误封套映射：404/403/413/400。
func TestFilesHandler_ErrorMapping(t *testing.T) {
	h, home := newFilesHandlerForTest(t)

	rc := getCtx("path=groot.db")
	h.Content(context.Background(), rc)
	assertEnvelopeError(t, rc, 404, errbody.TypeInvalidRequest, "not_found")

	rc = jsonCtx(consts.MethodPut, `{"path":"config.yaml","content":"x"}`)
	h.Save(context.Background(), rc)
	assertEnvelopeError(t, rc, 403, errbody.TypePermission, "read_only")

	// 内容超出读取上限 → 413 file_too_large
	big := filepath.Join(home, "agents", "groot", "mcp", "big.txt")
	if err := os.WriteFile(big, bytes.Repeat([]byte("x"), webfiles.MaxTextSize+1), 0o644); err != nil {
		t.Fatal(err)
	}
	rc = getCtx("path=agents/groot/mcp/big.txt")
	h.Content(context.Background(), rc)
	assertEnvelopeError(t, rc, 413, errbody.TypeInvalidRequest, errbody.CodeFileTooLarge)

	rc = jsonCtx(consts.MethodPut, `not-json`)
	h.Save(context.Background(), rc)
	assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)
}

// TestFilesHandler_SaveAndScaffold 验证保存与 scaffold 成功路径。
func TestFilesHandler_SaveAndScaffold(t *testing.T) {
	h, home := newFilesHandlerForTest(t)

	rc := jsonCtx(consts.MethodPut, `{"path":"agents/groot/agent.md","content":"new"}`)
	h.Save(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("save status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	data, _ := os.ReadFile(filepath.Join(home, "agents/groot/agent.md"))
	if string(data) != "new" {
		t.Errorf("保存未生效: %q", data)
	}

	rc = jsonCtx(consts.MethodPost, `{"kind":"skill","name":"fresh"}`)
	h.Scaffold(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("scaffold status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	var resp struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(rc.Response.Body(), &resp)
	if resp.Path != "agents/groot/skills/fresh/SKILL.md" {
		t.Errorf("scaffold path = %q", resp.Path)
	}
	if _, err := os.Stat(filepath.Join(home, "agents/groot/skills/fresh/SKILL.md")); err != nil {
		t.Errorf("默认 Agent 的 skill 未生成: %v", err)
	}
}

// deleteCtx 构造带 query 参数的 DELETE 上下文。
func deleteCtx(query string) *app.RequestContext {
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodDelete)
	rc.Request.SetRequestURI("/web/files?" + query)
	return rc
}

// multipartCtx 构造 multipart 上传上下文；withPath 为 false 时不写 path 字段。
func multipartCtx(t *testing.T, withPath bool, dir, filename, content string) *app.RequestContext {
	t.Helper()
	return multipartRelpathCtx(t, withPath, dir, "", filename, content)
}

// multipartRelpathCtx 在 multipartCtx 基础上附带 relpath 表单字段（空串则不带），
// 供目录上传的接线用例使用。
func multipartRelpathCtx(t *testing.T, withPath bool, dir, relpath, filename, content string) *app.RequestContext {
	t.Helper()
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	if withPath {
		if err := w.WriteField("path", dir); err != nil {
			t.Fatal(err)
		}
	}
	if relpath != "" {
		if err := w.WriteField("relpath", relpath); err != nil {
			t.Fatal(err)
		}
	}
	fw, err := w.CreateFormFile("file", filename)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := fw.Write([]byte(content)); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	rc := app.NewContext(0)
	rc.Request.Header.SetMethod(consts.MethodPost)
	rc.Request.Header.SetContentTypeBytes([]byte(w.FormDataContentType()))
	rc.Request.Header.SetContentLength(buf.Len())
	rc.Request.SetBody(buf.Bytes())
	return rc
}

// TestFilesHandler_Delete 验证删除文件成功、非空目录拒绝与一级目录禁删。
func TestFilesHandler_Delete(t *testing.T) {
	h, home := newFilesHandlerForTest(t)
	target := filepath.Join(home, "agents", "groot", "skills", "demo", "tmp.txt")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	// 非空的 skill 目录 → 409 not_empty
	rc := deleteCtx("path=agents/groot/skills/demo")
	h.Delete(context.Background(), rc)
	assertEnvelopeError(t, rc, 409, errbody.TypeInvalidRequest, "not_empty")

	rc = deleteCtx("path=agents/groot/skills/demo/tmp.txt")
	h.Delete(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("delete status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Errorf("文件未被删除: %v", err)
	}

	// home 一级目录（即使为空）→ 403 forbidden
	for _, p := range []string{"logs", "agents"} {
		rc = deleteCtx("path=" + p)
		h.Delete(context.Background(), rc)
		assertEnvelopeError(t, rc, 403, errbody.TypePermission, errbody.CodeInsufficientPermissions)
	}
}

// TestFilesHandler_DeleteAgent 验证 Agent 目录的删除：非默认 Agent 整体递归删除（200），
// 默认 Agent 的目录、定义文件与资源目录 → 403。
func TestFilesHandler_DeleteAgent(t *testing.T) {
	h, home := newFilesHandlerForTest(t)
	for _, f := range []string{"agents/bot/agent.md", "agents/bot/mcp/x.json", "agents/bot/skills/s/SKILL.md"} {
		p := filepath.Join(home, filepath.FromSlash(f))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	for _, p := range []string{"agents/groot", "agents/Groot", "agents/groot/agent.md", "agents/groot/mcp", "agents/bot/skills"} {
		rc := deleteCtx("path=" + p)
		h.Delete(context.Background(), rc)
		assertEnvelopeError(t, rc, 403, errbody.TypePermission, errbody.CodeInsufficientPermissions)
	}
	if _, err := os.Stat(filepath.Join(home, "agents/groot/agent.md")); err != nil {
		t.Errorf("默认 Agent 的定义文件不应被删除: %v", err)
	}

	rc := deleteCtx("path=agents/bot")
	h.Delete(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("delete agent status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if _, err := os.Lstat(filepath.Join(home, "agents/bot")); !os.IsNotExist(err) {
		t.Errorf("Agent 目录应被整体删除, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(home, "agents/groot/skills/demo")); err != nil {
		t.Errorf("默认 Agent 的内容不应受影响: %v", err)
	}
}

// TestFilesHandler_Rename 验证改名成功、受保护条目 403、非法 Agent 名 400 与目标已存在冲突。
func TestFilesHandler_Rename(t *testing.T) {
	h, home := newFilesHandlerForTest(t)
	demo := filepath.Join(home, "agents", "groot", "skills", "demo")

	// 普通文件改名成功
	if err := os.WriteFile(filepath.Join(demo, "r.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	rc := jsonCtx(consts.MethodPost, `{"from":"agents/groot/skills/demo/r.txt","to":"agents/groot/skills/demo/r2.txt"}`)
	h.Rename(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("rename status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if _, err := os.Stat(filepath.Join(demo, "r2.txt")); err != nil {
		t.Errorf("改名未生效: %v", err)
	}

	// 默认 Agent 的目录与定义文件、资源目录、一级目录禁止改名
	for _, body := range []string{
		`{"from":"agents/groot/agent.md","to":"agents/groot/agent2.md"}`,
		`{"from":"agents/groot","to":"agents/groot2"}`,
		`{"from":"agents/groot/mcp","to":"agents/groot/mcp2"}`,
		`{"from":"logs","to":"logs2"}`,
	} {
		rc = jsonCtx(consts.MethodPost, body)
		h.Rename(context.Background(), rc)
		assertEnvelopeError(t, rc, 403, errbody.TypePermission, errbody.CodeInsufficientPermissions)
	}

	// 非默认 Agent 的目录可以改名；新名字不能是默认 Agent 的名字
	if err := os.MkdirAll(filepath.Join(home, "agents", "bot"), 0o755); err != nil {
		t.Fatal(err)
	}
	rc = jsonCtx(consts.MethodPost, `{"from":"agents/bot","to":"agents/Groot"}`)
	h.Rename(context.Background(), rc)
	assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)
	rc = jsonCtx(consts.MethodPost, `{"from":"agents/bot","to":"agents/bot2"}`)
	h.Rename(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("rename agent status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if _, err := os.Stat(filepath.Join(home, "agents", "bot2")); err != nil {
		t.Errorf("Agent 改名未生效: %v", err)
	}

	for _, name := range []string{"a.txt", "b.txt"} {
		if err := os.WriteFile(filepath.Join(demo, name), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	rc = jsonCtx(consts.MethodPost, `{"from":"agents/groot/skills/demo/a.txt","to":"agents/groot/skills/demo/b.txt"}`)
	h.Rename(context.Background(), rc)
	assertEnvelopeError(t, rc, 409, errbody.TypeInvalidRequest, "exists")
}

// TestFilesHandler_Upload 验证上传：缺 file 字段 400、home 根 403、子目录 200。
func TestFilesHandler_Upload(t *testing.T) {
	h, home := newFilesHandlerForTest(t)

	rc := jsonCtx(consts.MethodPost, `{}`)
	h.Upload(context.Background(), rc)
	assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)

	// 工作空间根目录不接受上传：根下的一级目录是结构性目录，面板删不掉也改不了名。
	rc = multipartCtx(t, true, "", "root.txt", "data")
	h.Upload(context.Background(), rc)
	assertEnvelopeError(t, rc, 403, errbody.TypePermission, errbody.CodeInsufficientPermissions)
	if _, err := os.Lstat(filepath.Join(home, "root.txt")); !os.IsNotExist(err) {
		t.Errorf("根目录不应残留 root.txt, got %v", err)
	}

	rc = multipartCtx(t, true, "agents/groot/mcp", "up.txt", "data")
	h.Upload(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("upload status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	data, err := os.ReadFile(filepath.Join(home, "agents", "groot", "mcp", "up.txt"))
	if err != nil || string(data) != "data" {
		t.Errorf("上传内容不对: %q err=%v", data, err)
	}

	// 普通上传不会建目录：带路径的文件名必须落成目标目录下的 c.txt，且不得
	// 建出 a/b。该行为主要由标准库保证（Part.FileName 已施加 filepath.Base，
	// 目录部分在到达 handler 前就被剥掉），代码里的 path.Base 是额外兜底，
	// 无法通过 HTTP 层单独观测——这条用例锁的是端到端行为本身。
	rc = multipartCtx(t, true, "agents/groot/mcp", "a/b/c.txt", "data")
	h.Upload(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("带路径文件名上传 status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if _, err := os.Stat(filepath.Join(home, "agents", "groot", "mcp", "c.txt")); err != nil {
		t.Errorf("未落到 agents/groot/mcp/c.txt: %v", err)
	}
	if _, err := os.Lstat(filepath.Join(home, "agents", "groot", "mcp", "a")); !os.IsNotExist(err) {
		t.Errorf("普通上传不应建出目录 agents/groot/mcp/a, got %v", err)
	}

	// relpath 接线：这是目录上传在 Upload 端的唯一新逻辑（表单字段透传给
	// UploadTarget）。键名打错时回退分支会静默接管、退化成平铺文件名，
	// 所以这条用例必须走真实的 multipart 字段，锁住键名与透传两件事。
	rc = multipartRelpathCtx(t, true, "agents/groot/mcp", "A/sub/note.md", "note.md", "nested")
	h.Upload(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("relpath 上传 status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	data, err = os.ReadFile(filepath.Join(home, "agents", "groot", "mcp", "A", "sub", "note.md"))
	if err != nil || string(data) != "nested" {
		t.Errorf("relpath 内容未落到 agents/groot/mcp/A/sub/note.md: %q err=%v", data, err)
	}

	// relpath 带绝对路径：首段空串不过 validName，整体 400 且不建目录
	rc = multipartRelpathCtx(t, true, "agents/groot/mcp", "/etc/passwd", "passwd", "x")
	h.Upload(context.Background(), rc)
	assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)
	if _, err := os.Lstat(filepath.Join(home, "agents", "groot", "mcp", "etc")); !os.IsNotExist(err) {
		t.Errorf("非法 relpath 不应建出 agents/groot/mcp/etc, got %v", err)
	}
}

// TestFilesHandler_Download 验证下载成功响应头与 body、目录返回 404。
func TestFilesHandler_Download(t *testing.T) {
	h, _ := newFilesHandlerForTest(t)

	rc := getCtx("path=agents/groot/agent.md")
	h.Download(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("download status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if cd := rc.Response.Header.Get("Content-Disposition"); !strings.Contains(cd, "attachment") {
		t.Errorf("Content-Disposition = %q", cd)
	}
	if body := string(rc.Response.Body()); body != "memo" {
		t.Errorf("body = %q, want memo", body)
	}

	rc = getCtx("path=agents/groot/skills")
	h.Download(context.Background(), rc)
	assertEnvelopeError(t, rc, 404, errbody.TypeInvalidRequest, "not_found")
}

// TestFilesHandler_UploadPrepare 验证目录上传占位端点：成功、重名 409、
// 父目录不存在 404、home 根 403、非法名 400、非法 JSON 400。
func TestFilesHandler_UploadPrepare(t *testing.T) {
	h, home := newFilesHandlerForTest(t)

	rc := jsonCtx(consts.MethodPost, `{"path":"agents/groot/skills","name":"uploaded-dir"}`)
	h.UploadPrepare(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("prepare status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	if info, err := os.Stat(filepath.Join(home, "agents", "groot", "skills", "uploaded-dir")); err != nil || !info.IsDir() {
		t.Fatalf("目录未被创建: err=%v", err)
	}

	// 重名 → 409，前端据此终止整批上传
	rc = jsonCtx(consts.MethodPost, `{"path":"agents/groot/skills","name":"uploaded-dir"}`)
	h.UploadPrepare(context.Background(), rc)
	assertEnvelopeError(t, rc, 409, errbody.TypeInvalidRequest, "exists")

	rc = jsonCtx(consts.MethodPost, `{"path":"nope","name":"x"}`)
	h.UploadPrepare(context.Background(), rc)
	assertEnvelopeError(t, rc, 404, errbody.TypeInvalidRequest, "not_found")

	// 工作空间根目录不接受上传，占位同样被拒
	rc = jsonCtx(consts.MethodPost, `{"path":"","name":"x"}`)
	h.UploadPrepare(context.Background(), rc)
	assertEnvelopeError(t, rc, 403, errbody.TypePermission, errbody.CodeInsufficientPermissions)
	if _, err := os.Lstat(filepath.Join(home, "x")); !os.IsNotExist(err) {
		t.Errorf("根目录不应残留 x, got %v", err)
	}

	for _, name := range []string{"../evil", ".hidden", ""} {
		body, _ := json.Marshal(map[string]string{"path": "agents/groot/skills", "name": name})
		rc = jsonCtx(consts.MethodPost, string(body))
		h.UploadPrepare(context.Background(), rc)
		assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)
	}

	rc = jsonCtx(consts.MethodPost, `{"path":`)
	h.UploadPrepare(context.Background(), rc)
	assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)
}

// TestFilesHandler_ScaffoldForAgent 验证 agent 字段透传：
// Agent 存在时 skill/mcp 落到 agents/<agent>/ 下，Agent 不存在返回 404；
// 新建 Agent 的名字不能是默认 Agent 的名字或超过长度上限。
func TestFilesHandler_ScaffoldForAgent(t *testing.T) {
	h, home := newFilesHandlerForTest(t)

	rc := jsonCtx(consts.MethodPost, `{"kind":"agent","name":"bot"}`)
	h.Scaffold(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("scaffold agent status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}

	rc = jsonCtx(consts.MethodPost, `{"kind":"mcp","name":"px","agent":"bot"}`)
	h.Scaffold(context.Background(), rc)
	if rc.Response.StatusCode() != 200 {
		t.Fatalf("scaffold mcp for agent status = %d body=%s", rc.Response.StatusCode(), rc.Response.Body())
	}
	var resp struct {
		Path string `json:"path"`
	}
	_ = json.Unmarshal(rc.Response.Body(), &resp)
	if resp.Path != "agents/bot/mcp/px.json" {
		t.Errorf("scaffold path = %q", resp.Path)
	}
	if _, err := os.Stat(filepath.Join(home, "agents/bot/mcp/px.json")); err != nil {
		t.Errorf("Agent 的 mcp 未生成: %v", err)
	}

	rc = jsonCtx(consts.MethodPost, `{"kind":"skill","name":"s","agent":"ghost"}`)
	h.Scaffold(context.Background(), rc)
	assertEnvelopeError(t, rc, 404, errbody.TypeInvalidRequest, "not_found")

	for _, body := range []string{
		`{"kind":"agent","name":"n","agent":"bot"}`,
		`{"kind":"agent","name":"Groot"}`,
		`{"kind":"agent","name":"` + strings.Repeat("a", 32) + `"}`,
	} {
		rc = jsonCtx(consts.MethodPost, body)
		h.Scaffold(context.Background(), rc)
		assertEnvelopeError(t, rc, 400, errbody.TypeInvalidRequest, errbody.CodeInvalidRequest)
	}
}
