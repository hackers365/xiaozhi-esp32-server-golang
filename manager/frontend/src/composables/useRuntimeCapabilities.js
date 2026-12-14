import { reactive } from 'vue'
import api from '../utils/api'

export const runtimeCapabilities = reactive({ local_vad: false, speaker: false })
let pending
let loadedAt = 0

export async function loadRuntimeCapabilities(force = false) {
  if (pending) return pending
  if (!force && Date.now() - loadedAt < 5000) return runtimeCapabilities
  pending = api.get('/runtime/capabilities', { silentError: true }).then(({ data }) => {
    runtimeCapabilities.local_vad = data.data?.local_vad === true
    runtimeCapabilities.speaker = data.data?.speaker === true
    loadedAt = Date.now()
    return runtimeCapabilities
  }).catch(() => {
    runtimeCapabilities.local_vad = false
    runtimeCapabilities.speaker = false
    return runtimeCapabilities
  }).finally(() => { pending = null })
  return pending
}

export function isRuntimeRouteAvailable(path) {
  if (path === '/admin/vad-config') return runtimeCapabilities.local_vad
  if (['/admin/speaker-config', '/speakers', '/user/speakers'].includes(path)) return runtimeCapabilities.speaker
  return true
}
