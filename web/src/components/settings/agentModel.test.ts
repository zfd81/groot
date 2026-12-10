import { agentModelText, agentUsesDefaultModel } from './agentModel.ts'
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

test('explicit agent model does not use the default model source', () => {
  equal(agentUsesDefaultModel({ model: 'agent-model' }, 'default-model'), false)
})

test('empty agent model with a default model uses the default model source', () => {
  equal(agentUsesDefaultModel({ model: '' }, 'default-model'), true)
})

test('empty agent model without a default model does not use the default model source', () => {
  equal(agentUsesDefaultModel({ model: '' }, ''), false)
})

test('agent card uses the shared model text with ellipsis and no repeated name row', () => {
  equal(settingsSource.includes("from './agentModel'"), true, 'card must use the shared fallback helper')
  equal(/<div class="agent-card-model" :title="agentModelText\(a\)">\s*<span class="agent-card-model-text mono">\{\{ agentModelText\(a\) \}\}<\/span>\s*<el-tag v-if="agentUsesDefault\(a\)" type="info" size="small" effect="plain" round class="agent-card-model-default">\s*\{\{ t\('settings\.default'\) \}\}\s*<\/el-tag>\s*<\/div>/.test(settingsSource), true, 'model row must pair the shared model text with a conditional default tag')
  equal(settingsSource.includes('.agent-card-id'), false, 'repeated Agent name row must be removed')
  equal(/\.agent-card-model\s*\{[^}]*display:\s*flex;[^}]*margin-top:\s*10px;[^}]*opacity:\s*0\.45;[^}]*\}/.test(settingsSource), true, 'model row must be a flex line')
  equal(/\.agent-card-model-text\s*\{[^}]*min-width:\s*0;[^}]*overflow:\s*hidden;[^}]*text-overflow:\s*ellipsis;[^}]*white-space:\s*nowrap;[^}]*\}/.test(settingsSource), true, 'model text must shrink and truncate before the tag')
  equal(/\.agent-card-model-default\s*\{[^}]*flex-shrink:\s*0;[^}]*\}/.test(settingsSource), true, 'default tag must not shrink')
  equal(/const \{ models, defaultModel \} = storeToRefs\(meta\)/.test(settingsSource), true, 'card must use the default chat model from the metadata store')
  equal(/function agentModelText\(a: AgentInfo\): string \{\s*return agentModelDisplayText\(a, defaultModel\.value, t\('settings\.modelNotConfigured'\)\)\s*\}/.test(settingsSource), true, 'wrapper must supply the current default model and localized fallback')
  equal(/function agentUsesDefault\(a: AgentInfo\): boolean \{\s*return agentUsesDefaultModel\(a, defaultModel\.value\)\s*\}/.test(settingsSource), true, 'wrapper must expose the default-source predicate to the template')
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
