export const DOUBAO_AUTH_MODE_API_KEY = 'api_key'
export const DOUBAO_AUTH_MODE_LEGACY = 'legacy'
export const DEFAULT_DOUBAO_WS_URL = 'wss://openspeech.bytedance.com/api/v3/tts/unidirectional/stream'
export const DEFAULT_DOUBAO_TTS3_WS_URL = 'wss://voice.cn-beijing.volces.com/api/v3/text-to-speech/{voice_id}/streaming-input'
export const DEFAULT_DOUBAO_MODEL = 'seed-tts-2.0-standard'
export const DOUBAO_MODEL_TTS_3_0 = 'doubao-seed-tts-3.0'

export const DOUBAO_MODEL_OPTIONS = [
  { label: '豆包语音合成 3.0（最新，仅支持 API Key）', value: DOUBAO_MODEL_TTS_3_0 },
  { label: '豆包语音合成 2.0 Standard（推荐）', value: 'seed-tts-2.0-standard' },
  { label: '豆包语音合成 2.0 Expressive', value: 'seed-tts-2.0-expressive' },
  { label: '豆包语音合成 1.1（1.0 音色）', value: 'seed-tts-1.1' },
  { label: '豆包声音复刻 2.0 Standard', value: 'seed-icl-2.0-standard' },
  { label: '豆包声音复刻 2.0 Expressive', value: 'seed-icl-2.0-expressive' },
  { label: '豆包声音复刻 1.0', value: 'seed-icl-1.0' }
]

export function isDoubaoTTS3Model(model) {
  const normalized = String(model || '').trim().toLowerCase()
  return normalized === DOUBAO_MODEL_TTS_3_0 || normalized === 'seed-tts-3.0' || normalized === 'seed-tts-3.0-standard'
}

export function getDefaultDoubaoWSURL(model) {
  return isDoubaoTTS3Model(model) ? DEFAULT_DOUBAO_TTS3_WS_URL : DEFAULT_DOUBAO_WS_URL
}

export function detectDoubaoAuthMode(data = {}) {
  if (isDoubaoTTS3Model(data?.model)) {
    return DOUBAO_AUTH_MODE_API_KEY
  }
  if (String(data?.api_key || '').trim()) {
    return DOUBAO_AUTH_MODE_API_KEY
  }
  if (String(data?.appid || '').trim() || String(data?.access_token || '').trim()) {
    return DOUBAO_AUTH_MODE_LEGACY
  }
  return DOUBAO_AUTH_MODE_API_KEY
}

export function createDefaultDoubaoWSConfig() {
  return {
    auth_mode: DOUBAO_AUTH_MODE_API_KEY,
    api_key: '',
    appid: '',
    access_token: '',
    model: DEFAULT_DOUBAO_MODEL,
    resource_id: '',
    voice: '',
    ws_url: DEFAULT_DOUBAO_WS_URL
  }
}

export function syncDoubaoWSConfigForModel(config, nextModel) {
  if (!config || typeof config !== 'object') return config
  const currentUrl = String(config.ws_url || '').trim()
  if (isDoubaoTTS3Model(nextModel)) {
    config.auth_mode = DOUBAO_AUTH_MODE_API_KEY
    if (!currentUrl || currentUrl === DEFAULT_DOUBAO_WS_URL) {
      config.ws_url = DEFAULT_DOUBAO_TTS3_WS_URL
    }
  } else if (!currentUrl || currentUrl === DEFAULT_DOUBAO_TTS3_WS_URL) {
    config.ws_url = DEFAULT_DOUBAO_WS_URL
  }
  return config
}

export function normalizeDoubaoWSConfig(data = {}) {
  const model = String(data?.model || '').trim() || DEFAULT_DOUBAO_MODEL
  const isV3 = isDoubaoTTS3Model(model)
  const fallbackWsUrl = getDefaultDoubaoWSURL(model)
  let wsUrl = String(data?.ws_url || '').trim()
  if (!wsUrl) {
    if (String(data?.ws_host || '').trim()) {
      const host = String(data.ws_host).trim()
      wsUrl = isV3
        ? `wss://${host}/api/v3/text-to-speech/{voice_id}/streaming-input`
        : `wss://${host}/api/v3/tts/unidirectional/stream`
    } else {
      wsUrl = fallbackWsUrl
    }
  } else if (isV3 && wsUrl === DEFAULT_DOUBAO_WS_URL) {
    wsUrl = DEFAULT_DOUBAO_TTS3_WS_URL
  }
  return {
    auth_mode: detectDoubaoAuthMode(data),
    api_key: String(data?.api_key || ''),
    appid: String(data?.appid || ''),
    access_token: String(data?.access_token || ''),
    model,
    resource_id: String(data?.resource_id || ''),
    voice: String(data?.voice || ''),
    ws_url: wsUrl
  }
}

export function serializeDoubaoWSConfig(data = {}) {
  const model = String(data?.model || '').trim() || DEFAULT_DOUBAO_MODEL
  const isV3 = isDoubaoTTS3Model(model)
  const authMode = isV3 ? DOUBAO_AUTH_MODE_API_KEY : (data?.auth_mode || detectDoubaoAuthMode(data))
  let wsUrl = String(data?.ws_url || '').trim() || getDefaultDoubaoWSURL(model)
  if (isV3 && wsUrl === DEFAULT_DOUBAO_WS_URL) {
    wsUrl = DEFAULT_DOUBAO_TTS3_WS_URL
  }
  const config = {
    model,
    resource_id: isV3 ? '' : String(data?.resource_id || '').trim(),
    voice: String(data?.voice || '').trim(),
    ws_url: wsUrl
  }
  if (authMode === DOUBAO_AUTH_MODE_LEGACY) {
    config.appid = String(data?.appid || '').trim()
    config.access_token = String(data?.access_token || '').trim()
  } else {
    config.api_key = String(data?.api_key || '').trim()
  }
  return config
}

export function reconcileDoubaoVoice(previousOptions, nextOptions, currentVoice) {
  const current = String(currentVoice || '').trim()
  if (!current) return ''
  const previousValues = new Set((Array.isArray(previousOptions) ? previousOptions : []).map((item) => String(item?.value || '').trim()))
  const next = Array.isArray(nextOptions) ? nextOptions : []
  const nextValues = new Set(next.map((item) => String(item?.value || '').trim()))
  if (nextValues.has(current) || !previousValues.has(current)) return current
  return String(next[0]?.value || '')
}
