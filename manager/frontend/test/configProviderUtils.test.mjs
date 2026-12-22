import assert from 'node:assert/strict'
import test from 'node:test'
import { resolveASRProvider } from '../src/views/admin/forms/configProviderUtils.js'

test('infers tencent before xunfei when provider is omitted', () => {
  assert.equal(
    resolveASRProvider('', 'cloud_cn_asr', { appid: '123456', secret_id: 'sid', secret_key: 'skey' }),
    'tencent'
  )
  assert.equal(
    resolveASRProvider('', 'custom_asr', { appid: 123456, engine_model_type: '16k_zh' }),
    'tencent'
  )
})

test('keeps xunfei inference for appid/api_secret configs', () => {
  assert.equal(
    resolveASRProvider('', 'xf_asr', { appid: 'xf123', api_secret: 'secret' }),
    'xunfei'
  )
})
