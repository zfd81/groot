package sync

import (
	"path"
	"strings"
)

// ignoredBaseNames 是操作系统或工具自动生成的文件名,不属于用户配置,
// 不参与同步:既不推送到数据库,也不从数据库拉取到本地。
//
//   - .DS_Store  macOS Finder 的目录元数据(每次打开目录都会重新生成)
//   - Thumbs.db  Windows 资源管理器的缩略图缓存
var ignoredBaseNames = map[string]bool{
	".DS_Store": true,
	"Thumbs.db": true,
}

// IsIgnoredPath 判断路径对应的文件是否应从同步中排除。
// 参数可以是相对路径或绝对路径：暂存目录、`.tmp` 与系统生成文件按路径段或
// basename 判断，两者都适用；plugins 的排除规则只对以 "plugins/" 开头的
// 相对路径生效，绝对路径需由调用方先转换为相对路径。
//
// 排除三类:
//   - plugins 下的基础设施与运行资产 见 isPluginExcludedRel
//   - *.tmp    sync 自己原子写用的中转产物(上次 pull 崩溃可能留下残留)
//   - 系统生成文件 见 ignoredBaseNames,以及 macOS 的 AppleDouble 副本 ._*
//
// 本地与远端两侧都用这个判断,保证一个被忽略的文件不会因为只在一侧过滤
// 而被判成差异——否则本地过滤掉的 .DS_Store 会在远端侧显示为「数据库独有」
// 并被 pull 重新写回本地。
func IsIgnoredPath(p string) bool {
	p = strings.ReplaceAll(p, "\\", "/")
	if hasImportStagingSegment(p) {
		return true
	}
	if isPluginExcludedRel(p) {
		return true
	}
	name := path.Base(p)
	if strings.HasSuffix(name, ".tmp") {
		return true
	}
	if ignoredBaseNames[name] {
		return true
	}
	// AppleDouble:macOS 在非 HFS 文件系统上为每个文件存放元数据的伴随文件。
	// 只认 "._" 前缀且名字更长的情况,避免把 "._" 本身之外的正常文件误伤。
	return strings.HasPrefix(name, "._") && len(name) > 2
}

// hasImportStagingSegment 判断路径任一段是否以 .groot-import- 开头
// （大小写不敏感）。导入暂存目录可能出现在任意层级——agents 根、
// agents/<name>/skills、agents/<name>/mcp 或 plugins/<name> 之下——
// 都是节点本地的临时产物，对外不可见、不参与同步。
// 判定与 internal/webfiles 的隐藏规则保持一致。
func hasImportStagingSegment(p string) bool {
	for _, seg := range strings.Split(p, "/") {
		if strings.HasPrefix(strings.ToLower(seg), ".groot-import-") {
			return true
		}
	}
	return false
}

// isPluginExcludedRel 判断相对路径是否属于 plugins 下不参与同步的内容。
// 规则只在路径以 "plugins/" 开头时生效：
//
//   - 插件基础设施(.sdk、.venv、_template、.groot-import-*)，见 isPluginSystemRel
//   - 插件根下的 models 目录及内容(<plugin>/models/...)
//   - 任意层级名为 __pycache__ 的目录
//   - 以 .pyc 结尾的缓存文件
//
// Skill 的 models 目录与 plugins/plugin.yaml 不受影响。
func isPluginExcludedRel(p string) bool {
	rel, ok := strings.CutPrefix(p, pluginsDir+"/")
	if !ok {
		return false
	}
	if isPluginSystemRel(p) {
		return true
	}
	segments := strings.Split(rel, "/")
	// 插件名之后的第一段是 models：运行资产，体积大，不进数据库。
	if len(segments) >= 2 && segments[1] == "models" {
		return true
	}
	for _, seg := range segments {
		if seg == "__pycache__" {
			return true
		}
	}
	return strings.HasSuffix(segments[len(segments)-1], ".pyc")
}
