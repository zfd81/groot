import { agentModelText } from './agentModel.ts'
import settingsSource from './SettingsModal.vue?raw'

function equal(actual: unknown, expected: unknown, message = '') {
  if (!Object.is(actual, expected)) {
    throw new Error(`${message} expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`)
  }
}

const tests: { name: string; fn: () => void }[] = []
function test(name: string, fn: () => void) {
  tests.push({ name, fn })
}

test('configured model takes precedence over the default model', () => {
  equal(agentModelText({ model: 'agent-model' }, 'default-model', 'Not configured'), 'agent-model')
})

test('default model is used when the agent model is empty', () => {
  equal(agentModelText({ model: '' }, 'default-model', 'Not configured'), 'default-model')
})

test('localized not-configured text is used when both models are empty', () => {
  equal(agentModelText({ model: '' }, '', 'Not configured'), 'Not configured')
})

test('agent card uses the shared model text with ellipsis and no repeated name row', () => {
  equal(settingsSource.includes("import { agentModelText as agentModelDisplayText } from './agentModel'"), true, 'card must use the shared fallback helper')
  equal(/<div class="agent-card-model mono" :title="agentModelText\(a\)">\s*\{\{ agentModelText\(a\) \}\}\s*<\/div>/.test(settingsSource), true, 'model text and title must share the fallback')
  equal(settingsSource.includes('.agent-card-id'), false, 'repeated Agent name row must be removed')
  equal(/\.agent-card-model\s*\{[^}]*margin-top:\s*10px;[^}]*opacity:\s*0\.45;[^}]*overflow:\s*hidden;[^}]*text-overflow:\s*ellipsis;[^}]*white-space:\s*nowrap;[^}]*\}/.test(settingsSource), true, 'long model names must stay on one line with ellipsis')
  equal(/const \{ models, defaultModel \} = storeToRefs\(meta\)/.test(settingsSource), true, 'card must use the default chat model from the metadata store')
  equal(/function agentModelText\(a: AgentInfo\): string \{\s*return agentModelDisplayText\(a, defaultModel\.value, t\('settings\.modelNotConfigured'\)\)\s*\}/.test(settingsSource), true, 'wrapper must supply the current default model and localized fallback')
})

let failed = 0
for (const { name, fn } of tests) {
  try {
    fn()
    console.log(`PASS ${name}`)
  } catch (error) {
    failed++
    console.error(`FAIL ${name}`)
    console.error(error)
  }
}
if (failed) throw new Error(`${failed} agent model tests failed`)
console.log(`${tests.length} agent model tests passed`)
