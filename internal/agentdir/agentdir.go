// Package agentdir 定义 Agent 在 home 目录下的固定布局名称：
// {home}/agents/<name>/ 之下的 agent.md、mcp/ 与 skills/，以及默认 Agent 的名字。
// 它不依赖任何其它包，供需要按固定名称定位 Agent 资源的包共用。
package agentdir

const (
	// AgentsDir 是 home 下存放全部 Agent 的一级目录名。
	AgentsDir = "agents"
	// DefinitionFile 是每个 Agent 目录下定义文件的名字。
	DefinitionFile = "agent.md"
	// MCPDir 是 Agent 目录下存放 MCP 配置的子目录名。
	MCPDir = "mcp"
	// SkillsDir 是 Agent 目录下存放 skill 的子目录名。
	SkillsDir = "skills"
	// MainAgentName 是默认 Agent 的名字。
	MainAgentName = "groot"
)
