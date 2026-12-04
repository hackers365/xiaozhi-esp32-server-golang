import test from 'node:test'
import assert from 'node:assert/strict'

import {
  DOUBAO_AUTH_MODE_API_KEY,
  DOUBAO_AUTH_MODE_LEGACY,
  DOUBAO_MODEL_TTS_3_0,
  DEFAULT_DOUBAO_MODEL,
  DEFAULT_DOUBAO_WS_URL,
  DEFAULT_DOUBAO_TTS3_WS_URL,
  createDefaultDoubaoWSConfig,
  detectDoubaoAuthMode,
  getDefaultDoubaoWSURL,
  isDoubaoTTS3Model,
  normalizeDoubaoWSConfig,
  reconcileDoubaoVoice,
  serializeDoubaoWSConfig,
  syncDoubaoWSConfigForModel
} from '../src/views/admin/forms/doubaoTtsOptions.js'

test('detectDoubaoAuthMode prefers api_key when present and falls back to legacy for existing configs', () => {
  assert.equal(detectDoubaoAuthMode({}), DOUBAO_AUTH_MODE_API_KEY)
  assert.equal(detectDoubaoAuthMode({ api_key: 'new-key' }), DOUBAO_AUTH_MODE_API_KEY)
  assert.equal(detectDoubaoAuthMode({ api_key: 'new-key', appid: 'old-app' }), DOUBAO_AUTH_MODE_API_KEY)
  assert.equal(detectDoubaoAuthMode({ appid: 'old-app', access_token: 'old-token' }), DOUBAO_AUTH_MODE_LEGACY)
  assert.equal(detectDoubaoAuthMode({ access_token: 'old-token' }), DOUBAO_AUTH_MODE_LEGACY)
})

test('createDefaultDoubaoWSConfig defaults to new api_key auth mode and 2.0 model without placeholder credentials', () => {
  const cfg = createDefaultDoubaoWSConfig()
  assert.equal(cfg.auth_mode, DOUBAO_AUTH_MODE_API_KEY)
  assert.equal(cfg.api_key, '')
  assert.equal(cfg.appid, '')
  assert.equal(cfg.access_token, '')
  assert.equal(cfg.model, DEFAULT_DOUBAO_MODEL)
  assert.equal(cfg.ws_url, DEFAULT_DOUBAO_WS_URL)
})

test('normalizeDoubaoWSConfig preserves legacy config and ws_host fallback', () => {
  const normalized = normalizeDoubaoWSConfig({
    appid: '123456',
    access_token: 'legacy-token',
    model: 'seed-tts-1.1',
    voice: 'zh_female_cancan_mars_bigtts',
    ws_host: 'openspeech.bytedance.com'
  })
  assert.equal(normalized.auth_mode, DOUBAO_AUTH_MODE_LEGACY)
  assert.equal(normalized.appid, '123456')
  assert.equal(normalized.access_token, 'legacy-token')
  assert.equal(normalized.model, 'seed-tts-1.1')
  assert.equal(normalized.ws_url, DEFAULT_DOUBAO_WS_URL)
})

test('serializeDoubaoWSConfig emits only active auth mode credentials', () => {
  const apiKeyCfg = serializeDoubaoWSConfig({
    auth_mode: DOUBAO_AUTH_MODE_API_KEY,
    api_key: '  key-123  ',
    appid: 'stale-app',
    access_token: 'stale-token',
    model: 'seed-tts-2.0-standard',
    voice: 'zh_female_vv_uranus_bigtts'
  })
  assert.equal(apiKeyCfg.api_key, 'key-123')
  assert.equal('appid' in apiKeyCfg, false)
  assert.equal('access_token' in apiKeyCfg, false)
  assert.equal(apiKeyCfg.ws_url, DEFAULT_DOUBAO_WS_URL)

  const legacyCfg = serializeDoubaoWSConfig({
    auth_mode: DOUBAO_AUTH_MODE_LEGACY,
    api_key: 'stale-key',
    appid: ' 1001 ',
    access_token: ' tok-1 ',
    model: 'seed-tts-1.1',
    voice: 'zh_female_cancan_mars_bigtts'
  })
  assert.equal(legacyCfg.appid, '1001')
  assert.equal(legacyCfg.access_token, 'tok-1')
  assert.equal('api_key' in legacyCfg, false)
})

test('reconcileDoubaoVoice keeps custom voice and switches mismatched system voice on model change', () => {
  const v2 = [{ value: 'zh_female_vv_uranus_bigtts' }, { value: 'ICL_uranus_zh_female_xingganyujie_tob' }]
  const v1 = [{ value: 'zh_female_cancan_mars_bigtts' }]

  assert.equal(reconcileDoubaoVoice(v2, v1, 'zh_female_vv_uranus_bigtts'), 'zh_female_cancan_mars_bigtts')
  assert.equal(reconcileDoubaoVoice(v2, v1, 'custom_speaker_id'), 'custom_speaker_id')
  assert.equal(reconcileDoubaoVoice(v2, v2, 'ICL_uranus_zh_female_xingganyujie_tob'), 'ICL_uranus_zh_female_xingganyujie_tob')
})

test('doubao-seed-tts-3.0 helpers enforce api_key auth and auto-switch default ws_url without clobbering custom URLs', () => {
  assert.equal(isDoubaoTTS3Model(DOUBAO_MODEL_TTS_3_0), true)
  assert.equal(isDoubaoTTS3Model('seed-tts-3.0'), true)
  assert.equal(isDoubaoTTS3Model('seed-tts-2.0-standard'), false)
  assert.equal(getDefaultDoubaoWSURL(DOUBAO_MODEL_TTS_3_0), DEFAULT_DOUBAO_TTS3_WS_URL)
  assert.equal(getDefaultDoubaoWSURL('seed-tts-2.0-standard'), DEFAULT_DOUBAO_WS_URL)

  const form = createDefaultDoubaoWSConfig()
  form.auth_mode = DOUBAO_AUTH_MODE_LEGACY
  syncDoubaoWSConfigForModel(form, DOUBAO_MODEL_TTS_3_0)
  assert.equal(form.auth_mode, DOUBAO_AUTH_MODE_API_KEY)
  assert.equal(form.ws_url, DEFAULT_DOUBAO_TTS3_WS_URL)

  syncDoubaoWSConfigForModel(form, 'seed-tts-2.0-standard')
  assert.equal(form.ws_url, DEFAULT_DOUBAO_WS_URL)

  const customForm = { ...createDefaultDoubaoWSConfig(), ws_url: 'wss://proxy.example.com/tts' }
  syncDoubaoWSConfigForModel(customForm, DOUBAO_MODEL_TTS_3_0)
  assert.equal(customForm.ws_url, 'wss://proxy.example.com/tts')

  const serializedV3 = serializeDoubaoWSConfig({
    auth_mode: DOUBAO_AUTH_MODE_LEGACY,
    api_key: ' key-v3 ',
    appid: 'legacy-app',
    access_token: 'legacy-tok',
    model: DOUBAO_MODEL_TTS_3_0,
    resource_id: 'seed-tts-2.0',
    voice: 'multi_female_tuanzi_v3_uranus_bigtts',
    ws_url: DEFAULT_DOUBAO_WS_URL
  })
  assert.equal(serializedV3.api_key, 'key-v3')
  assert.equal('appid' in serializedV3, false)
  assert.equal('access_token' in serializedV3, false)
  assert.equal(serializedV3.resource_id, '')
  assert.equal(serializedV3.ws_url, DEFAULT_DOUBAO_TTS3_WS_URL)
})
