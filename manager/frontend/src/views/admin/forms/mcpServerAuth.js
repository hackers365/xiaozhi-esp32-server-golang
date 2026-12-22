const isAuthorizationHeader = (name) => name.trim().toLowerCase() === 'authorization'
const bearerPrefix = /^Bearer(?:\s+|$)/i
const isBearerAuthValue = (value) => typeof value === 'string' && bearerPrefix.test(value.trim())

export const getMcpBearerToken = (headers) => {
  for (const [name, value] of Object.entries(headers || {})) {
    if (isAuthorizationHeader(name) && isBearerAuthValue(value)) {
      return value.trim().replace(bearerPrefix, '')
    }
  }
  return ''
}

export const withMcpBearerToken = (headers, input) => {
  const token = String(input ?? '').trim().replace(bearerPrefix, '')
  const result = { ...headers }

  for (const name of Object.keys(result)) {
    if (isAuthorizationHeader(name) && (token || isBearerAuthValue(result[name]))) {
      delete result[name]
    }
  }

  if (token) {
    result.Authorization = `Bearer ${token}`
  }

  return Object.keys(result).length ? result : null
}
