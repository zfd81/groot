package agent

import "github.com/zfd81/groot/internal/agentdir"

// MainAgentName 是默认执行者的名字，其目录为 agents/groot/。
// 请求未指定执行者时由它执行。
const MainAgentName = agentdir.MainAgentName
