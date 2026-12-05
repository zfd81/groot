package handler

import (
	"context"

	"github.com/cloudwego/hertz/pkg/app"
	"go.uber.org/zap"

	"github.com/zfd81/groot/internal/agent"
	"github.com/zfd81/groot/internal/api/types"
	"github.com/zfd81/groot/internal/logger"
)

// ToolsHandler 处理 GET /web/tools：列出 X-Agent-Name 指定的 Agent 的工具，
// 省略时取 groot。数据来自注册表中对应条目；未命中注册表返回 400 unknown_agent。
type ToolsHandler struct {
	registry *agent.AgentRegistry
	logger   *logger.Logger
}

// NewToolsHandler 构造 ToolsHandler。
// log 为 nil 时使用 logger.NewNop() 兜底（不应在生产路径出现）。
func NewToolsHandler(reg *agent.AgentRegistry, log *logger.Logger) *ToolsHandler {
	if log == nil {
		log = logger.NewNop()
	}
	return &ToolsHandler{
		registry: reg,
		logger:   log,
	}
}

// Serve 处理 tools 请求。
func (h *ToolsHandler) Serve(ctx context.Context, rc *app.RequestContext) {
	requestedAgent := string(rc.GetHeader("X-Agent-Name"))
	entry, _, ok := lookupAgent(h.registry, requestedAgent)
	if !ok {
		writeUnknownAgent(rc, requestedAgent, "X-Agent-Name")
		return
	}
	mgr := entry.MCPManager

	h.logger.Info("API request: /tools", zap.String("agent", entry.Name))

	// 按 MCP 分组
	grouped := make(map[string]types.ToolsGroup)

	// 注册表构建的条目总带 MCP Manager；为 nil 时跳过 MCP 段。
	if mgr != nil {
		mcpTools := mgr.ListTools()
		for _, t := range mcpTools {
			group := grouped[t.MCP]
			group.Tools = append(group.Tools, types.ToolInfo{
				Name:        t.Name,
				Description: t.Description,
			})
			group.Total++
			grouped[t.MCP] = group
		}

		// 确保所有 MCP 都显示（包括工具数为 0 的），并回填 MCP 定义中的
		// type/description（供前端在分组标题处展示类型标签与描述）。
		mcpInfos := mgr.ListWithToolCount()
		for _, info := range mcpInfos {
			group := grouped[info.Name]
			if group.Tools == nil {
				group.Tools = []types.ToolInfo{}
			}
			group.Type = string(info.Type)
			group.Description = info.Description
			grouped[info.Name] = group
			// Log MCPs with errors
			if info.Error != "" {
				h.logger.Error("MCP has discovery error",
					zap.String("name", info.Name),
					zap.String("error", info.Error))
			}
		}
	}

	// 该 Agent 有可委派对象时，把 call_agent 作为合成 group 暴露给 /tools，
	// 与它作为顶层执行者时挂载该工具的条件一致。
	if delegates := h.registry.Delegates(entry.Name, []string{entry.Name}); len(delegates) > 0 {
		grouped["_builtin"] = types.ToolsGroup{
			Tools: []types.ToolInfo{
				{
					Name:        "call_agent",
					Description: agent.DelegationToolDescription(delegates),
				},
			},
			Total: 1,
		}
	}

	rc.JSON(200, grouped)
}
