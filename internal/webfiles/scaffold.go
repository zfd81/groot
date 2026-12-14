// internal/webfiles/scaffold.go
package webfiles

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"

	"github.com/zfd81/groot/internal/agentdir"
	"github.com/zfd81/groot/internal/plugin"
)

// scaffoldNameRe 创建名称：ASCII 字母开头（不能以数字开头），之后仅字母、数字、下划线、连字符，≤64 字符。
// 比 validFileName 更严——名称会成为 skill/mcp/agent 的标识符。
var scaffoldNameRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)

const skillTemplate = `---
name: %q
description: ""
---

# %s
`

const mcpTemplate = `{
  "name": %q,
  "type": "stdio",
  "description": "",
  "isActive": false,
  "command": "",
  "args": []
}
`

const agentTemplate = `---
description: ""
---
`

// Scaffold 按模板创建 skill / mcp / agent / plugin，返回主文件的相对路径。
//
// kind=plugin 创建 plugins/<name>/，含 app/__init__.py、app/main.py、
// requirements.txt；名称规则比其它类型更严（见 plugin.ValidPluginName），
// 且不接受 agent 参数、要求 plugins/ 已初始化。
// kind=agent 创建 agents/<name>/，含 agent.md 模板、mcp/ 与 skills/；
// 名称须是合法的 Agent 名（见 validAgentName），且不接受 agent 参数。
// kind=skill|mcp 把资源创建到某个 Agent 的目录下：
// agents/<agent>/skills/<name>/SKILL.md、agents/<agent>/mcp/<name>.json，
// 与加载器按固定名称查找的目录一致；agent 为空时取默认 Agent。
//
// 目标已存在返回 ErrExists；名称或类型非法返回 ErrInvalid
// （Plugin 名称非法返回带具体原因的 *ImportError）；
// 指定的 Agent 目录不存在返回 ErrNotFound。
func (s *Service) Scaffold(kind, name, agentName string) (string, error) {
	// Plugin 的名称规则与其它资源不同，先分流，避免通用规则先行拒绝或放行错误名称。
	if kind == "plugin" {
		return s.scaffoldPlugin(name, agentName)
	}
	if !scaffoldNameRe.MatchString(name) {
		return "", ErrInvalid
	}
	switch kind {
	case "skill", "mcp":
		base, err := s.scaffoldBase(agentName)
		if err != nil {
			return "", err
		}
		if kind == "skill" {
			dir := base + agentdir.SkillsDir + "/" + name
			abs, _, err := s.res.Resolve(dir)
			if err != nil {
				return "", err
			}
			content := fmt.Sprintf(skillTemplate, name, name)
			if err := scaffoldDir(abs, nil, "SKILL.md", content); err != nil {
				return "", err
			}
			return dir + "/SKILL.md", nil
		}
		rel := base + agentdir.MCPDir + "/" + name + ".json"
		abs, _, err := s.res.Resolve(rel)
		if err != nil {
			return "", err
		}
		if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
			return "", err
		}
		// O_EXCL 原子化"不存在才创建"，避免 Lstat 与创建之间的竞态。
		f, err := os.OpenFile(abs, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			if os.IsExist(err) {
				return "", ErrExists
			}
			return "", err
		}
		if _, err := f.WriteString(fmt.Sprintf(mcpTemplate, name)); err != nil {
			f.Close()
			os.Remove(abs)
			return "", err
		}
		if err := f.Close(); err != nil {
			os.Remove(abs)
			return "", err
		}
		return rel, nil
	case "agent":
		// Agent 不嵌套：新建 Agent 不接受归属 Agent。
		// skill / mcp 名称沿用 scaffoldNameRe 的 64 字符上限，Agent 名另受 validAgentName 约束。
		if agentName != "" || !validAgentName(name) {
			return "", ErrInvalid
		}
		dir := agentdir.AgentsDir + "/" + name
		abs, _, err := s.res.Resolve(dir)
		if err != nil {
			return "", err
		}
		subs := []string{agentdir.MCPDir, agentdir.SkillsDir}
		if err := scaffoldDir(abs, subs, agentdir.DefinitionFile, agentTemplate); err != nil {
			return "", err
		}
		return dir + "/" + agentdir.DefinitionFile, nil
	default:
		return "", ErrInvalid
	}
}

// invalidPluginNameReason 是插件名不合法时返回给调用方的具体原因。
const invalidPluginNameReason = "插件名只能包含小写字母、数字、下划线和连字符，且不能是保留名 healthz"

// scaffoldPlugin 按内嵌模板创建 plugins/<name>/，返回入口文件的相对路径。
// 插件不归属某个 Agent；名称沿用插件目录规则，并要求 plugins/ 已初始化。
func (s *Service) scaffoldPlugin(name, agentName string) (string, error) {
	if agentName != "" {
		return "", ErrInvalid
	}
	if !plugin.ValidPluginName(name) {
		return "", &ImportError{Status: 400, Code: "invalid_request", Reason: invalidPluginNameReason}
	}

	pluginsDir := plugin.PluginsDir(s.res.Home())
	info, err := os.Stat(pluginsDir)
	if err != nil {
		if os.IsNotExist(err) {
			return "", ErrPluginsNotInitialized
		}
		return "", err
	}
	if !info.IsDir() {
		return "", ErrPluginsNotInitialized
	}

	if plugin.PluginNameConflicts(pluginsDir, name, "") {
		return "", ErrExists
	}
	if _, err := plugin.CreatePlugin(pluginsDir, name); err != nil {
		// CreatePlugin 的并发占位失败也映射为 ErrExists；不依赖错误文本。
		if _, statErr := os.Stat(filepath.Join(pluginsDir, name)); statErr == nil {
			return "", ErrExists
		}
		return "", err
	}
	return "plugins/" + name + "/app/main.py", nil
}

// scaffoldBase 返回 skill / mcp 所属 Agent 目录的相对前缀，形如 "agents/<agent>/"。
// agent 为空时取默认 Agent。Agent 名称沿用 scaffoldNameRe 校验，
// 天然排除路径分隔符与 ".."；Agent 目录必须已存在且是目录。
func (s *Service) scaffoldBase(agentName string) (string, error) {
	// 省略或写成 groot 的任一大小写形式都指默认 Agent，统一成规范名，
	// 返回的路径与注册表使用的目录名一致。
	if agentName == "" || isMainAgentName(agentName) {
		agentName = agentdir.MainAgentName
	}
	if !scaffoldNameRe.MatchString(agentName) {
		return "", ErrInvalid
	}
	dir := agentdir.AgentsDir + "/" + agentName
	abs, _, err := s.res.Resolve(dir)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", ErrNotFound
	}
	return dir + "/", nil
}

// scaffoldDir 原子认领目录 abs（os.Mkdir，已存在 → ErrExists），
// 再创建子目录 subs 并写入主文件；认领后任何失败回滚删除整个目录。
func scaffoldDir(abs string, subs []string, mainFile, content string) error {
	if err := os.MkdirAll(filepath.Dir(abs), 0o755); err != nil {
		return err
	}
	// os.Mkdir 原子化"不存在才创建"，避免 Lstat 与创建之间的竞态。
	if err := os.Mkdir(abs, 0o755); err != nil {
		if os.IsExist(err) {
			return ErrExists
		}
		return err
	}
	// 目录归本次调用所有，后续失败回滚安全。
	for _, sub := range subs {
		if err := os.Mkdir(filepath.Join(abs, sub), 0o755); err != nil {
			os.RemoveAll(abs)
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(abs, mainFile), []byte(content), 0o644); err != nil {
		os.RemoveAll(abs)
		return err
	}
	return nil
}
