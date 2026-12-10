package handler

import (
	"context"
	"os"
	"path/filepath"

	"github.com/cloudwego/eino/adk/middlewares/skill"
	"github.com/cloudwego/hertz/pkg/app"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/agent"
	"github.com/zfd81/groot/internal/agentdir"
	"github.com/zfd81/groot/internal/api/errbody"
	"github.com/zfd81/groot/internal/api/types"
	"github.com/zfd81/groot/internal/logger"
)

// defaultAgentDescription 是默认 Agent 未写 description 时 /agents 返回的固定文案。
const defaultAgentDescription = "默认 Agent"

// AgentsHandler 处理 GET /web/agents 与 GET /web/agents/:name/definition。
// 全部数据来自 Agent 注册表。
//
// 持有 *logger.Logger 是为了在 Backend.List 失败的降级路径打日志，
// 让运维能从日志定位是哪个 Agent 的 skill backend 出了问题，而不是
// 看到一个空数组就以为没配 skill。
// 之所以用 Info 而非 Error：失败已被降级（返回空 slice），接口仍 200，
// 与 server.go 中限流器初始化失败的处理一致——属于「降级提示」而非
// 影响请求语义的错误。logger.Logger 当前未暴露 Warn 等级。
type AgentsHandler struct {
	registry *agent.AgentRegistry
	log      *logger.Logger
}

// NewAgentsHandler 构造 AgentsHandler。
// log 为 nil 时使用 logger.NewNop() 兜底（不应在生产路径出现 nil；测试可显式传 NewNop()）。
func NewAgentsHandler(reg *agent.AgentRegistry, log *logger.Logger) *AgentsHandler {
	if log == nil {
		log = logger.NewNop()
	}
	return &AgentsHandler{registry: reg, log: log}
}

// Serve 输出 200 JSON：{"agents":[{name,description,model,skills:[{name,description}],agents:[name]}]}
// 顺序为注册表的顺序：groot 在首位，其余按名称升序。agents 是该 Agent 可委派的名单。
// model 为该 Agent 定义中配置的 model 字段原值，未配置时为空字符串（字段始终输出）。
// skills 列表读取失败时降级为空数组（不返 5xx）。
func (h *AgentsHandler) Serve(ctx context.Context, rc *app.RequestContext) {
	resp := types.AgentsResponse{Agents: []types.AgentInfo{}}
	if h.registry != nil {
		for _, name := range h.registry.Names() {
			e, def, ok := h.registry.Get(name)
			if !ok {
				// 注册表关闭时条目被摘下
				continue
			}
			description := def.Description
			if description == "" && e.Name == agent.MainAgentName {
				description = defaultAgentDescription
			}
			delegates := h.registry.Delegates(e.Name, []string{e.Name})
			agents := make([]string, len(delegates))
			for i, d := range delegates {
				agents[i] = d.Name
			}
			resp.Agents = append(resp.Agents, types.AgentInfo{
				Name:        e.Name,
				Description: description,
				Model:       def.Model,
				Skills:      h.listAgentSkills(ctx, e.Name, e.SkillBK),
				Agents:      agents,
			})
		}
	}
	rc.JSON(200, resp)
}

// Definition 处理 GET /web/agents/:name/definition，返回 Agent 定义文件原文。
//
// name 必须命中注册表，命中后读该 Agent 目录下的 agent.md。
// 「必须命中注册表」同时兜住了路径穿越——注册表键来自启动期目录扫描，
// 不可能包含路径分隔符，未注册的任意 name 直接 404。
//
// 文件读取失败（不存在/无权限）统一 404，不向客户端暴露磁盘细节；
// 具体原因进日志供运维排查。每次请求实时读盘，返回文件的当前内容；
// 执行使用的是注册表启动时加载的定义，文件改动在重启后生效。
func (h *AgentsHandler) Definition(ctx context.Context, rc *app.RequestContext) {
	name := rc.Param("name")

	entry, _, ok := lookupAgent(h.registry, name)
	if !ok {
		errbody.Write(rc, 404, "Agent 不存在", errbody.TypeInvalidRequest, "", errbody.CodeInvalidRequest)
		return
	}

	path := filepath.Join(entry.Dir, agentdir.DefinitionFile)
	content, err := os.ReadFile(path)
	if err != nil {
		h.log.Info("读取 Agent 定义文件失败",
			zap.String("agent", entry.Name),
			zap.String("path", path),
			zap.Error(err))
		errbody.Write(rc, 404, "Agent 定义文件不存在", errbody.TypeInvalidRequest, "", errbody.CodeInvalidRequest)
		return
	}

	rc.JSON(200, types.AgentDefinitionResponse{
		Name:    entry.Name,
		File:    agentdir.DefinitionFile,
		Content: string(content),
	})
}

// lookupAgent 按请求给出的 Agent 名取注册表条目与定义；name 为空取 groot。
// 注册表缺失（服务端配置异常，生产路径不应出现）与未命中同样返回 ok=false。
func lookupAgent(reg *agent.AgentRegistry, name string) (*agent.AgentEntry, agent.AgentDefinition, bool) {
	if reg == nil {
		return nil, agent.AgentDefinition{}, false
	}
	return reg.Get(name)
}

// writeUnknownAgent 写出 400 unknown_agent；param 是携带 Agent 名的请求字段或请求头。
func writeUnknownAgent(rc *app.RequestContext, name, param string) {
	errbody.Write(rc, 400, "Unknown agent: "+coalesceAgentName(name),
		errbody.TypeInvalidRequest, param, errbody.CodeUnknownAgent)
}

// listAgentSkills 把 skill.Backend.List 的结果转换成 types.SkillInfo 列表。
//
// 契约：
//   - be == nil 或 List 失败时返回空 slice（保持响应可解析；不返 5xx，与 SkillsHandler 一致）。
//   - 失败路径会打日志带上 agent name 让运维能定位故障来源；空数组不再静默。
//
// 之所以失败也返回空而不是 5xx：/agents 是聚合枚举接口，单个 Agent
// 的 skill 加载抖动不应影响其它 Agent 的可见性；运维通过 GET /web/skills
// 与日志再去精细排查。
func (h *AgentsHandler) listAgentSkills(ctx context.Context, agentName string, be skill.Backend) []types.SkillInfo {
	if be == nil {
		return []types.SkillInfo{}
	}
	matters, err := be.List(ctx)
	if err != nil {
		// 降级而非 5xx：单个 Agent 的 skill 列表抖动不该影响 /agents 整体响应。
		// 用 Info 与项目内其它「失败已降级」日志（如限流器初始化失败）保持一致。
		h.log.Info("列举 Agent skills 失败，返回空数组",
			zap.String("agent", agentName),
			zap.Error(err))
		return []types.SkillInfo{}
	}
	out := make([]types.SkillInfo, len(matters))
	for i, m := range matters {
		out[i] = types.SkillInfo{
			Name:        m.Name,
			Description: m.Description,
		}
	}
	return out
}
