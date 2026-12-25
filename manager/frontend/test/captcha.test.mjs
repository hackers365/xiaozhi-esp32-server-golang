import test from 'node:test'
import assert from 'node:assert/strict'

import {
  InvalidCaptchaResponseError,
  formatCaptchaError,
  parseCaptchaChallenge
} from '../src/utils/captcha.js'

test('parseCaptchaChallenge returns trimmed captchaId and prompt for valid payload', () => {
  const result = parseCaptchaChallenge({
    captchaId: '  abc123  ',
    prompt: '  3 + 5 = ?  '
  })
  assert.deepEqual(result, {
    captchaId: 'abc123',
    prompt: '3 + 5 = ?'
  })
})

test('parseCaptchaChallenge rejects HTML SPA fallback and malformed payloads', () => {
  for (const invalid of [
    '<!DOCTYPE html><html><body>index</body></html>',
    null,
    undefined,
    [],
    {},
    { captchaId: 'only-id' },
    { prompt: '1 + 1 = ?' },
    { captchaId: '   ', prompt: '1 + 1 = ?' }
  ]) {
    assert.throws(
      () => parseCaptchaChallenge(invalid),
      InvalidCaptchaResponseError
    )
  }
})

test('formatCaptchaError explains gateway, network, 404, and invalid payload errors clearly', () => {
  assert.equal(
    formatCaptchaError({ response: { status: 502 } }),
    '无法连接管理后端服务，请检查后端是否正常启动'
  )
  assert.equal(
    formatCaptchaError({ response: { status: 504 } }),
    '无法连接管理后端服务，请检查后端是否正常启动'
  )
  assert.equal(
    formatCaptchaError({ response: { status: 404 } }),
    '后端验证码接口不可用，请检查后端版本或 /api 代理配置'
  )
  assert.equal(
    formatCaptchaError({ code: 'ECONNABORTED' }),
    '请求验证码超时，请检查后端服务状态'
  )
  assert.equal(
    formatCaptchaError({ message: 'Network Error' }),
    '无法连接管理后端服务，请检查网络或后端状态'
  )
  assert.equal(
    formatCaptchaError(new InvalidCaptchaResponseError()),
    '验证码接口返回格式异常，请检查 /api 反向代理配置'
  )
  assert.equal(
    formatCaptchaError({ response: { status: 500, data: { error: '生成人机验证失败' } } }),
    '生成人机验证失败'
  )
})
