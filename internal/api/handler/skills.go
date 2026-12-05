package handler

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/agent"
	"github.com/zfd81/groot/internal/api/types"
	"github.com/zfd81/groot/internal/logger"
)

// SkillsHandler 处理 GET /web/skills：列出 X-Agent-Name 指定的 Agent 的 skills，
// 省略时取 groot。数据来自注册表中对应条目；未命中注册表返回 400 unknown_agent。
type SkillsHandler struct {
	registry *agent.AgentRegistry
	log      *logger.Logger
}

// NewSkillsHandler 构造 SkillsHandler。
// log 为 nil 时使用 logger.NewNop() 兜底（不应在生产路径出现）。
func NewSkillsHandler(reg *agent.AgentRegistry, log *logger.Logger) *SkillsHandler {
	if log == nil {
		log = logger.NewNop()
	}
	return &SkillsHandler{registry: reg, log: log}
}

// Serve 处理 skills 请求。
func (h *SkillsHandler) Serve(ctx context.Context, rc *app.RequestContext) {
	requestedAgent := string(rc.GetHeader("X-Agent-Name"))
	entry, _, ok := lookupAgent(h.registry, requestedAgent)
	if !ok {
		writeUnknownAgent(rc, requestedAgent, "X-Agent-Name")
		return
	}
	backend := entry.SkillBK
	if backend == nil {
		rc.JSON(200, types.SkillsResponse{Skills: []types.SkillInfo{}, Total: 0})
		return
	}
	matters, err := backend.List(ctx)
	if err != nil {
		// 失败降级：返回 200 + 空数组，与 SkillsResponse 的标准形态保持一致；
		// 故障细节通过日志暴露给运维。
		h.log.Info("列举 skills 失败，返回空数组",
			zap.String("agent", entry.Name),
			zap.Error(err))
		rc.JSON(200, types.SkillsResponse{Skills: []types.SkillInfo{}, Total: 0})
		return
	}
	skillInfos := make([]types.SkillInfo, len(matters))
	for i, m := range matters {
		skillInfos[i] = types.SkillInfo{
			Name:        m.Name,
			Description: m.Description,
		}
	}
	rc.JSON(200, types.SkillsResponse{Skills: skillInfos, Total: len(skillInfos)})
}

// coalesceAgentName 把省略的 Agent 名映射为 groot：请求不指定 Agent 即由 groot 执行。
func coalesceAgentName(name string) string {
	if name == "" {
		return agent.MainAgentName
	}
	return name
}
