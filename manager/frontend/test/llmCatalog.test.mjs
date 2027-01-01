import assert from 'node:assert/strict'
import test from 'node:test'
import {
  getProviderFixedType,
  getProviderModelOptions,
  getProviderQuickUrl,
  getProviderThinkingConfig,
  isProviderBaseURLEditable,
  resolveLLMProvider
} from '../src/views/admin/forms/llmCatalog.js'

test('atlascloud is a fixed-address OpenAI-compatible provider', () => {
  assert.equal(resolveLLMProvider('atlascloud', 'openai'), 'atlascloud')
  assert.equal(getProviderFixedType('atlascloud'), 'openai')
  assert.equal(getProviderQuickUrl('atlascloud'), 'https://api.atlascloud.ai/v1')
  assert.equal(isProviderBaseURLEditable('atlascloud'), false)
  assert.ok(getProviderModelOptions('atlascloud').some(option => option.value === 'deepseek-ai/deepseek-v4-pro'))
  assert.equal(getProviderThinkingConfig('atlascloud', 'zai-org/glm-5.2').visible, false)
})
