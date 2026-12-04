package handler

import (
	"context"
	"errors"
	"net/url"
	"os"
	"path"

	"github.com/cloudwego/hertz/pkg/app"
	"github.com/cloudwego/hertz/pkg/common/utils"

	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/webfiles"
)

// FilesHandler 文件面板的 HTTP 绑定层；安全与业务规则在 internal/webfiles。
type FilesHandler struct {
	svc *webfiles.Service
}

// NewFilesHandler 构造 FilesHandler；homeDir 无法解析时返回错误（调用方决定降级）。
func NewFilesHandler(homeDir string) (*FilesHandler, error) {
	svc, err := webfiles.NewService(homeDir)
	if err != nil {
		return nil, err
	}
	return &FilesHandler{svc: svc}, nil
}

// writeFilesError 把 webfiles 错误映射为 OpenAI 错误信封。
// 文件面板不在 OpenAI 标准内，未覆盖的细分错误保留原 code 字符串，
// 只把 type 归一到对应的 HTTP 类。
func writeFilesError(rc *app.RequestContext, err error) {
	switch {
	case errors.Is(err, webfiles.ErrNotFound):
		errbody.Write(rc, 404, "文件或目录不存在", errbody.TypeInvalidRequest, "", "not_found")
	case errors.Is(err, webfiles.ErrReadOnly):
		errbody.Write(rc, 403, "该文件为只读", errbody.TypePermission, "", "read_only")
	case errors.Is(err, webfiles.ErrForbidden):
		errbody.Write(rc, 403, "该位置不允许此操作",
			errbody.TypePermission, "", errbody.CodeInsufficientPermissions)
	case errors.Is(err, webfiles.ErrExists):
		errbody.Write(rc, 409, "同名文件或目录已存在", errbody.TypeInvalidRequest, "", "exists")
	case errors.Is(err, webfiles.ErrNotEmpty):
		errbody.Write(rc, 409, "目录非空，无法删除", errbody.TypeInvalidRequest, "", "not_empty")
	case errors.Is(err, webfiles.ErrTooLarge):
		errbody.Write(rc, 413, "内容超出大小限制", errbody.TypeInvalidRequest, "", errbody.CodeFileTooLarge)
	case errors.Is(err, webfiles.ErrInvalid):
		errbody.Write(rc, 400, "参数非法", errbody.TypeInvalidRequest, "", errbody.CodeInvalidRequest)
	default:
		errbody.Write(rc, 500, "内部错误", errbody.TypeAPI, "", errbody.CodeInternalError)
	}
}

// List 处理 GET /web/files/list?path=
func (h *FilesHandler) List(ctx context.Context, rc *app.RequestContext) {
	rel := rc.Query("path")
	entries, err := h.svc.List(rel)
	if err != nil {
		writeFilesError(rc, err)
		return
	}
	rc.JSON(200, utils.H{"status": "success", "path": rel, "home": h.svc.Home(), "entries": entries})
}

// Content 处理 GET /web/files/content?path=
func (h *FilesHandler) Content(ctx context.Context, rc *app.RequestContext) {
	fc, err := h.svc.Read(rc.Query("path"))
	if err != nil {
		writeFilesError(rc, err)
		return
	}
	rc.JSON(200, utils.H{
		"status": "success", "path": fc.Path,
		"readonly": fc.Readonly, "binary": fc.Binary, "content": fc.Content,
	})
}

// Save 处理 PUT /web/files/content
func (h *FilesHandler) Save(ctx context.Context, rc *app.RequestContext) {
	var req struct {
		Path    string `json:"path"`
		Content string `json:"content"`
	}
	if err := rc.BindJSON(&req); err != nil {
		errbody.Write(rc, 400, "请求体解析失败", errbody.TypeInvalidRequest, "", errbody.CodeInvalidRequest)
		return
	}
	if err := h.svc.Write(req.Path, req.Content); err != nil {
		writeFilesError(rc, err)
		return
	}
	rc.JSON(200, utils.H{"status": "success"})
}

// Rename 处理 POST /web/files/rename
func (h *FilesHandler) Rename(ctx context.Context, rc *app.RequestContext) {
	var req struct {
		From string `json:"from"`
		To   string `json:"to"`
	}
	if err := rc.BindJSON(&req); err != nil {
		errbody.Write(rc, 400, "请求体解析失败", errbody.TypeInvalidRequest, "", errbody.CodeInvalidRequest)
		return
	}
	if err := h.svc.Rename(req.From, req.To); err != nil {
		writeFilesError(rc, err)
		return
	}
	rc.JSON(200, utils.H{"status": "success"})
}

// Delete 处理 DELETE /web/files?path=
func (h *FilesHandler) Delete(ctx context.Context, rc *app.RequestContext) {
	if err := h.svc.Delete(rc.Query("path")); err != nil {
		writeFilesError(rc, err)
		return
	}
	rc.JSON(200, utils.H{"status": "success"})
}

// UploadPrepare 处理 POST /web/files/upload/prepare：为目录上传创建目标根目录。
// 目录已存在时返回 409，前端据此终止整批上传。它是上传流程的内部原语，
// 不要把它当通用建目录 API 复用，详见 webfiles.Service.Mkdir 的说明。
//
// 前端仅凭 409 状态码判定「目录已存在」。这个推理成立的前提是 Mkdir 的
// 错误集只有 ErrExists 会映射到 409；若日后 Mkdir 引入其他映射为 409 的
// 错误（如 ErrNotEmpty），前端判定需同步改为检查响应体的 status 字段。
func (h *FilesHandler) UploadPrepare(ctx context.Context, rc *app.RequestContext) {
	var req struct {
		Path string `json:"path"`
		Name string `json:"name"`
	}
	if err := rc.BindJSON(&req); err != nil {
		errbody.Write(rc, 400, "请求体解析失败", errbody.TypeInvalidRequest, "", errbody.CodeInvalidRequest)
		return
	}
	if err := h.svc.Mkdir(req.Path, req.Name); err != nil {
		writeFilesError(rc, err)
		return
	}
	rc.JSON(200, utils.H{"status": "success"})
}

// Upload 处理 POST /web/files/upload（multipart：path=目标目录, file=文件）
func (h *FilesHandler) Upload(ctx context.Context, rc *app.RequestContext) {
	fh, err := rc.FormFile("file")
	if err != nil {
		errbody.Write(rc, 400, "缺少 file 字段", errbody.TypeInvalidRequest, "file", errbody.CodeInvalidRequest)
		return
	}
	// relpath 承载目录上传时文件在所选目录内的相对路径（如 "A/sub/note.md"），
	// 建目录的能力只挂在这个字段上。普通单文件上传不带它，此时只取文件名：
	// 标准库 Part.FileName 自 Go 1.17 起已对文件名施加 filepath.Base，这里的
	// path.Base 是不依赖该实现细节、且不随操作系统变化的显式兜底。
	relpath := rc.PostForm("relpath")
	if relpath == "" {
		relpath = path.Base(fh.Filename)
	}
	dst, err := h.svc.UploadTarget(rc.PostForm("path"), relpath, fh.Size)
	if err != nil {
		writeFilesError(rc, err)
		return
	}
	if err := rc.SaveUploadedFile(fh, dst); err != nil {
		errbody.Write(rc, 500, "内部错误", errbody.TypeAPI, "", errbody.CodeInternalError)
		return
	}
	rc.JSON(200, utils.H{"status": "success"})
}

// Download 处理 GET /web/files/download?path=
func (h *FilesHandler) Download(ctx context.Context, rc *app.RequestContext) {
	abs, name, err := h.svc.DownloadPath(rc.Query("path"))
	if err != nil {
		writeFilesError(rc, err)
		return
	}
	// 校验与响应之间文件可能被删（竞态），自己打开文件以保证错误响应形态一致
	f, err := os.Open(abs)
	if err != nil {
		writeFilesError(rc, webfiles.ErrNotFound)
		return
	}
	info, err := f.Stat()
	if err != nil {
		f.Close()
		writeFilesError(rc, webfiles.ErrNotFound)
		return
	}
	rc.Response.Header.Set("Content-Disposition",
		`attachment; filename*=UTF-8''`+url.PathEscape(name))
	rc.SetContentType("application/octet-stream")
	// f 由 hertz 在响应体读完后关闭（SetBodyStream 对 io.Closer 的约定），不能提前 Close
	rc.SetBodyStream(f, int(info.Size()))
}

// Scaffold 处理 POST /web/files/scaffold：{kind, name, agent?}
func (h *FilesHandler) Scaffold(ctx context.Context, rc *app.RequestContext) {
	var req struct {
		Kind  string `json:"kind"`
		Name  string `json:"name"`
		Agent string `json:"agent"` // 可选：skill/mcp 所属的 Agent，创建到 agents/<agent>/ 下；省略时取默认 Agent groot
	}
	if err := rc.BindJSON(&req); err != nil {
		errbody.Write(rc, 400, "请求体解析失败", errbody.TypeInvalidRequest, "", errbody.CodeInvalidRequest)
		return
	}
	rel, err := h.svc.Scaffold(req.Kind, req.Name, req.Agent)
	if err != nil {
		writeFilesError(rc, err)
		return
	}
	rc.JSON(200, utils.H{"status": "success", "path": rel})
}
