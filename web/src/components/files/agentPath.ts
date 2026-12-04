// Agent 目录布局下的路径判定，文件树、编辑器与创建流程共用。

// 路径按段拆开并转小写：各段比较都不区分大小写（与后端 webfiles.isProtectedPath 一致，
// 大小写不敏感的文件系统上不同写法指向同一条目）。
export function lowerSegs(path: string): string[] {
  return path.split('/').map((s) => s.toLowerCase())
}

// 路径是某个 Agent 的定义文件 agents/<name>/agent.md（含默认 Agent）。
export function isAgentDefinitionPath(path: string): boolean {
  const segs = lowerSegs(path)
  return segs.length === 3 && segs[0] === 'agents' && segs[2] === 'agent.md'
}

// 路径是某个 Agent 的 MCP 配置文件 agents/<name>/mcp/<文件>.json（含默认 Agent）。
// 只认 mcp/ 下的直接 .json 文件，与后端加载 MCP 配置的范围一致。
export function isAgentMCPConfigPath(path: string): boolean {
  const segs = lowerSegs(path)
  return (
    segs.length === 4 && segs[0] === 'agents' && segs[2] === 'mcp' && path.endsWith('.json')
  )
}

// 保存后需重启服务才生效的文件：Agent 的定义文件与 MCP 配置文件。
export function savedNeedsRestart(path: string): boolean {
  return isAgentDefinitionPath(path) || isAgentMCPConfigPath(path)
}

// 路径恰为某个 Agent 的目录 agents/<name>（含默认 Agent）。
export function isAgentDirPath(path: string): boolean {
  const segs = path.split('/')
  return segs.length === 2 && segs[0] === 'agents'
}

// 目录的行菜单是否提供「上传文件」入口（设计文档 §1.3.3）；决定的是菜单入口，不是服务端的上传许可。
// agents、agents/<name>/skills 两层不提供，其余目录都提供。
// agents/<name> 提供：定义文件 agent.md 被删除后，除配置同步外，界面上只能靠它补回。
export function offersFileUpload(path: string): boolean {
  const segs = lowerSegs(path)
  if (segs[0] !== 'agents') return true
  if (segs.length === 1) return false
  return !(segs.length === 3 && segs[2] === 'skills')
}

// 目录的行菜单是否提供「上传目录」入口（设计文档 §1.3.3）；决定的是菜单入口，不是服务端的上传许可。
// agents/<name>、agents/<name>/mcp 两层不提供，其余目录都提供。
export function offersDirUpload(path: string): boolean {
  const segs = lowerSegs(path)
  if (segs[0] !== 'agents') return true
  if (segs.length === 2) return false
  return !(segs.length === 3 && segs[2] === 'mcp')
}

// 上传成功提示是否说明「重启服务后生效」（设计文档 §1.4.4、§2.4）。
// 只对 agents 下的上传判断：把每个相对路径拼成落盘后的完整路径，复用 savedNeedsRestart。
export function uploadNeedsRestart(dir: string, relpaths: string[]): boolean {
  if (lowerSegs(dir)[0] !== 'agents') return false
  return relpaths.some((relpath) => savedNeedsRestart(dir ? `${dir}/${relpath}` : relpath))
}
