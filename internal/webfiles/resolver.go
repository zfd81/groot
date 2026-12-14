// Package webfiles 实现 Web 文件面板的文件系统访问层：
// 路径安全解析（防穿越/防符号链接逃逸）、可见性与权限规则、文件操作。
package webfiles

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// 对外统一的错误，handler 依据它们映射 HTTP 状态码。
var (
	ErrNotFound  = errors.New("not found")           // 不存在 / 越界 / 隐藏
	ErrReadOnly  = errors.New("read only")           // 只读文件的写操作
	ErrForbidden = errors.New("forbidden")           // 白名单之外的新建/上传
	ErrExists    = errors.New("already exists")      // 目标已存在
	ErrNotEmpty  = errors.New("directory not empty") // 删除非空目录
	ErrTooLarge  = errors.New("too large")           // 超出大小限制
	ErrInvalid   = errors.New("invalid request")     // 参数非法
)

const (
	// MaxTextSize 在线读取/保存文本的大小上限。
	MaxTextSize = 2 * 1024 * 1024
	// MaxUploadSize 单文件上传大小上限。
	MaxUploadSize = 20 * 1024 * 1024
)

// Resolver 把请求中的相对路径安全解析为 home 内的绝对路径，
// 并承载隐藏、只读、写白名单三类规则。
type Resolver struct {
	home string // 已经过 EvalSymlinks 的绝对路径
}

// NewResolver 构造 Resolver；homeDir 必须存在。
func NewResolver(homeDir string) (*Resolver, error) {
	abs, err := filepath.Abs(homeDir)
	if err != nil {
		return nil, err
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(real)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("webfiles: home is not a directory: " + real)
	}
	return &Resolver{home: real}, nil
}

// Home 返回 home 目录的绝对路径（供前端路径栏展示）。
func (r *Resolver) Home() string { return r.home }

// Normalize 清洗请求路径：以 "/" 锚定后 Clean，任何 ".." 都无法越过根。
// 返回统一 "/" 分隔、无前导斜杠的相对路径（"" 表示 home 根）。
func Normalize(rel string) (string, error) {
	if strings.ContainsRune(rel, 0) {
		return "", ErrNotFound
	}
	rel = strings.ReplaceAll(rel, "\\", "/")
	cleaned := filepath.ToSlash(filepath.Clean("/" + rel))
	n := strings.TrimPrefix(cleaned, "/")
	// 防 NTFS ADS（"name:stream"）与 Windows 尾点/尾空格剥离
	// （"name." / "name " 会被文件系统折叠成 "name"），全平台统一拒绝。
	if n != "" {
		for _, seg := range strings.Split(n, "/") {
			if strings.Contains(seg, ":") || strings.HasSuffix(seg, ".") || strings.HasSuffix(seg, " ") {
				return "", ErrNotFound
			}
		}
	}
	return n, nil
}

// Resolve 返回 rel 的绝对路径与归一化相对路径。
// 目标无需已存在（供创建类操作使用），但已存在的祖先若经符号链接
// 逃出 home，或路径命中隐藏规则，返回 ErrNotFound。
func (r *Resolver) Resolve(rel string) (abs string, normalized string, err error) {
	n, err := Normalize(rel)
	if err != nil {
		return "", "", err
	}
	if r.Hidden(n) {
		return "", "", ErrNotFound
	}
	abs = filepath.Join(r.home, filepath.FromSlash(n))
	if err := r.verifyReal(abs); err != nil {
		return "", "", err
	}
	// 隐藏文件的任何符号链接别名一律不可见。
	if r.Hidden(r.RealRel(abs, n)) {
		return "", "", ErrNotFound
	}
	return abs, n, nil
}

// RealRel 返回 abs 解析符号链接后的 home 相对路径（"/"分隔，根为 ""）；
// abs 不存在或解析失败时返回请求路径 n 本身。
// 用于对"别名"复查 Hidden/ReadOnly 规则。
func (r *Resolver) RealRel(abs, n string) string {
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return n
	}
	rel, err := filepath.Rel(r.home, real)
	if err != nil || rel == "." {
		if rel == "." {
			return ""
		}
		return n
	}
	return filepath.ToSlash(rel)
}

// verifyReal 自 abs 起向上找到第一个已存在的路径，解析符号链接后
// 校验其真实位置仍在 home 内。
func (r *Resolver) verifyReal(abs string) error {
	p := abs
	for {
		real, err := filepath.EvalSymlinks(p)
		if err == nil {
			if real != r.home && !strings.HasPrefix(real, r.home+string(filepath.Separator)) {
				return ErrNotFound
			}
			return nil
		}
		if !os.IsNotExist(err) {
			// 权限错误、ENOTDIR 等一律按不存在处理（fail-closed），不向外泄露细节。
			return ErrNotFound
		}
		parent := filepath.Dir(p)
		if parent == p {
			return ErrNotFound
		}
		p = parent
	}
}

// Hidden 判定归一化路径 n 是否对外不可见（n 必须是 Normalize/Resolve 的返回值）：
//   - home 根下基名以 groot.db 开头的条目，大小写不敏感、前缀匹配
//     （fail-safe，覆盖 -wal/-shm 及任何备份副本）；
//   - 任一路径段以 .groot-import- 开头（工作空间导入的临时目录）；
//   - plugins/ 下的 .sdk、.venv、_template（插件基础设施）。
//
// 后两类按路径段匹配，任意深度都生效；plugins 的比较大小写不敏感。
func (r *Resolver) Hidden(n string) bool {
	if n == "" {
		return false
	}
	segs := strings.Split(n, "/")
	if len(segs) == 1 && strings.HasPrefix(strings.ToLower(n), "groot.db") {
		return true
	}
	for _, seg := range segs {
		if strings.HasPrefix(strings.ToLower(seg), ".groot-import-") {
			return true
		}
	}
	if len(segs) >= 2 && strings.EqualFold(segs[0], "plugins") {
		switch strings.ToLower(segs[1]) {
		case ".sdk", ".venv", "_template":
			return true
		}
	}
	return false
}

// ReadOnly 判定 n 是否只读（n 必须是 Normalize/Resolve 的返回值）：
// home 根下的 bootstrap.yaml（当前配置），以及老部署迁移后遗留的
// config.yaml 与 env.yaml —— 遗留文件已不生效，面板上改它只会造成误解。
// 大小写不敏感。
func (r *Resolver) ReadOnly(n string) bool {
	return strings.EqualFold(n, "bootstrap.yaml") ||
		strings.EqualFold(n, "config.yaml") ||
		strings.EqualFold(n, "env.yaml")
}

// hasDotDotSegment 判定未归一化输入是否含 "." / ".." 段。
func hasDotDotSegment(n string) bool {
	for _, p := range strings.Split(n, "/") {
		if p == "." || p == ".." {
			return true
		}
	}
	return false
}

// CanUploadFile 判定能否把单个文件上传到目录 n（n 必须是 Normalize/Resolve
// 的返回值）。home 根、agents 与 plugins 两个一级目录、agents/<name> 自身、
// agents/<name>/skills 结构性目录都不接受文件上传；其余目录允许。
// 隐藏路径与含 "." / ".." 段的未归一化输入一律拒绝。
func (r *Resolver) CanUploadFile(n string) bool {
	if n == "" || hasDotDotSegment(n) || r.Hidden(n) {
		return false
	}
	segs := strings.Split(n, "/")
	if len(segs) == 1 {
		return !strings.EqualFold(segs[0], "agents") && !strings.EqualFold(segs[0], "plugins")
	}
	switch {
	case strings.EqualFold(segs[0], "agents"):
		if len(segs) == 2 {
			return false
		}
		if len(segs) == 3 && strings.EqualFold(segs[2], "skills") {
			return false
		}
		return true
	case strings.EqualFold(segs[0], "plugins"):
		return true
	default:
		return true
	}
}

// CanUploadDir 判定能否把目录（多段 relpath）上传到目录 n。
// 目录上传只允许落在 plugins/<name> 及其子目录下，避免在 agents 等
// 结构性目录中批量造出无法整体删除的中间目录。
func (r *Resolver) CanUploadDir(n string) bool {
	if n == "" || hasDotDotSegment(n) || r.Hidden(n) {
		return false
	}
	segs := strings.Split(n, "/")
	return len(segs) >= 2 && strings.EqualFold(segs[0], "plugins")
}
