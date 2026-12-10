import type { AgentInfo } from '../../api/types'

export function agentModelText(
  a: Pick<AgentInfo, 'model'>,
  defaultModel: string,
  notConfigured: string,
): string {
  return a.model || defaultModel || notConfigured
}
