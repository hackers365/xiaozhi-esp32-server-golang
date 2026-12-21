import assert from 'node:assert/strict'
import test from 'node:test'
import { getMcpBearerToken, withMcpBearerToken } from '../src/views/admin/forms/mcpServerAuth.js'

test('adds a Bearer header from a raw token or a pasted authorization value', () => {
  assert.deepEqual(withMcpBearerToken(undefined, '  abc123  '), { Authorization: 'Bearer abc123' })
  assert.deepEqual(withMcpBearerToken(undefined, 'bearer abc123'), { Authorization: 'Bearer abc123' })
  assert.equal(withMcpBearerToken(undefined, ' '), null)
})

test('loads, replaces, and clears an existing Bearer token without modifying other headers', () => {
  const headers = { authorization: 'bearer old-token', 'X-API-Key': 'api-key' }
  assert.equal(getMcpBearerToken(headers), 'old-token')
  assert.deepEqual(withMcpBearerToken(headers, 'new-token'), {
    Authorization: 'Bearer new-token',
    'X-API-Key': 'api-key'
  })
  assert.deepEqual(withMcpBearerToken(headers, ''), { 'X-API-Key': 'api-key' })
  assert.equal(headers.authorization, 'bearer old-token')
  assert.equal(withMcpBearerToken({ Authorization: 'Bearer old-token' }, ''), null)
})

test('leaves a non-Bearer Authorization header alone unless a token is entered', () => {
  const headers = { authorization: 'Basic YTpi' }
  assert.equal(getMcpBearerToken(headers), '')
  assert.deepEqual(withMcpBearerToken(headers, ''), headers)
  assert.deepEqual(withMcpBearerToken(headers, 'abc123'), { Authorization: 'Bearer abc123' })
})

test('handles null/undefined token inputs and clears empty Bearer headers', () => {
  assert.equal(withMcpBearerToken(undefined, null), null)
  assert.equal(withMcpBearerToken(undefined, undefined), null)
  assert.equal(withMcpBearerToken({ Authorization: 'Bearer' }, ''), null)
  assert.equal(withMcpBearerToken({ authorization: 'Bearer   ' }, null), null)
  assert.deepEqual(
    withMcpBearerToken({ Authorization: 'Bearer   ', 'X-Trace': '1' }, undefined),
    { 'X-Trace': '1' }
  )
})