package sync

import (
	"errors"
	"fmt"
	"strings"

	"github.com/zfd81/groot/internal/agentdir"
)

// ErrInvalidPath 是路径校验失败的哨兵错误，供调用方（如 HTTP handler）用
// errors.Is 识别后映射 400。具体原因（遍历/白名单/skill 单文件）由
// invalidPathf 生成的错误文本携带。
var ErrInvalidPath = errors.New("sync: invalid path")

// invalidPathError 让校验错误挂上 ErrInvalidPath 哨兵，同时保持用户可见文本
// 不变——CLI 直接打印 err.Error()，若用 %w 追加哨兵，每条错误尾部会多出一段
// 重复的 "sync: invalid path"。
type invalidPathError struct{ msg string }

func (e *invalidPathError) Error() string { return e.msg }
func (e *invalidPathError) Unwrap() error { return ErrInvalidPath }

// invalidPathf 构造挂有 ErrInvalidPath 哨兵的路径校验错误。
func invalidPathf(format string, args ...any) error {
	return &invalidPathError{msg: fmt.Sprintf(format, args...)}
}

// pluginsDir 是 Python 插件在 {GROOT_HOME} 下的根目录名。
const pluginsDir = "plugins"

// SyncableResourceRoots 是受 sync 管理的根路径白名单，全部为纯资源文件。
// 每个 Agent 的定义、MCP 配置与 skill 都位于 agents/<name>/ 之下；
// plugins/<name>/ 是插件代码，plugins/plugin.yaml 是插件全局配置。
// 配置不在此列：bootstrap.yaml 是节点本地的启动配置（含数据库凭据，
// 且各节点可以不同），业务配置经数据库配置表在集群内共享。
var SyncableResourceRoots = []string{agentdir.AgentsDir, pluginsDir}

// ValidateSyncPath 校验用户指定的 path 是否在白名单范围内且符合资源对象操作规则:
//   - 必须以白名单根为前缀
//   - 不允许直接操作 agents/{name}/skills/{skill}/ 之内的路径 (必须操作整个 skill 目录)
//   - 不允许操作 plugins/.sdk、.venv、_template、.groot-import-* 等插件基础设施
//   - 不允许操作 bootstrap.yaml / env.yaml 等白名单之外的路径
func ValidateSyncPath(path string) error {
	if path == "" {
		return invalidPathf("sync: empty path")
	}
	// 路径遍历防护
	if strings.Contains(path, "..") {
		return invalidPathf("sync: path traversal not allowed: %q", path)
	}

	// 校验白名单根
	matched := false
	for _, root := range SyncableResourceRoots {
		if path == root || strings.HasPrefix(path, root+"/") {
			matched = true
			break
		}
	}
	if !matched {
		return invalidPathf("sync: path %q is not in sync whitelist", path)
	}

	// 插件基础设施不参与同步：SDK、虚拟环境、新建模板与导入暂存目录都是
	// 节点本地产物，拉取到其他节点既无意义又可能破坏运行环境。
	if isPluginSystemRel(path) {
		return invalidPathf("sync: path %q 属于插件系统目录，不可同步", path)
	}

	// 任意层级的导入暂存目录（如 agents/.groot-import-*、
	// agents/<name>/skills/.groot-import-*）都是导入过程中的临时候选，
	// 不是可同步的资源对象。
	if hasImportStagingSegment(path) {
		return invalidPathf("sync: path %q is an import staging directory", path)
	}

	// 禁止直接操作 skill 目录内的路径:
	//   agents/{name}/skills/{skill}/XXX → 必须操作 agents/{name}/skills/{skill}
	if isDirectSkillFile(path) {
		return invalidPathf("sync: path %q is inside a skill directory — operate the skill directory instead (e.g. %q)",
			path, parentSkillDir(path))
	}

	return nil
}

// isPluginSystemRel 判断 rel 是否属于 plugins 下的节点本地基础设施：
// .sdk（Python SDK）、.venv（共享虚拟环境）、_template（新建插件模板）与
// .groot-import-*（导入暂存目录）。判断只看 plugins 之后的第一段，大小写不敏感。
// plugins 根自身、plugins/plugin.yaml 与 plugins/<name>/... 均返回 false。
func isPluginSystemRel(rel string) bool {
	rest, ok := strings.CutPrefix(rel, pluginsDir+"/")
	if !ok {
		return false
	}
	segment := rest
	if i := strings.IndexByte(rest, '/'); i >= 0 {
		segment = rest[:i]
	}
	segment = strings.ToLower(segment)
	switch segment {
	case ".sdk", ".venv", "_template":
		return true
	}
	return strings.HasPrefix(segment, ".groot-import-")
}

// isDirectSkillFile 判断 path 是否位于某个 skill 目录之内:
//
//	agents/{name}/skills/{skill}/{file...}  (段数 >= 5,首段 agents,第 3 段 skills)
func isDirectSkillFile(path string) bool {
	parts := strings.Split(path, "/")
	return len(parts) >= 5 && parts[0] == agentdir.AgentsDir && parts[2] == agentdir.SkillsDir
}

// parentSkillDir 返回 path 所属的 skill 目录路径(前 4 段);
// path 不在 skill 目录之内时原样返回。
func parentSkillDir(path string) string {
	if !isDirectSkillFile(path) {
		return path
	}
	return strings.Join(strings.Split(path, "/")[:4], "/")
}
