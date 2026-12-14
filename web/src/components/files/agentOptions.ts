// 文件面板共享的 Agent 选项：agents/ 下的一级目录即候选 Agent。
import { filesApi } from '../../api/files'

// 默认 Agent 的名字，固定作为首项单独渲染。
export const MAIN_AGENT = 'groot'

// 读取 agents/ 下的目录名，排除 groot（比较不区分大小写）。
// 列表读取失败时返回空数组，调用方只需渲染 groot 一项。
export async function loadAgentNames(): Promise<string[]> {
  try {
    const resp = await filesApi.list('agents')
    return resp.entries
      .filter((e) => e.type === 'dir' && e.name.toLowerCase() !== MAIN_AGENT)
      .map((e) => e.name)
  } catch {
    return []
  }
}

// 从路径中取所属 Agent：agents/<name>/... 返回 name，否则返回空串。
export function agentOfPath(p: string): string {
  const m = /^agents\/([^/]+)\//.exec(p)
  return m ? m[1] : ''
}
