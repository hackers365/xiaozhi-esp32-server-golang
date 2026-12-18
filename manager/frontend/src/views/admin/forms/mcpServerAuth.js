const isAuthorizationHeader = (name) => name.trim().toLowerCase() === 'authorization'
const bearerPrefix = /^Bearer(?:\s+|$)/i

export const getMcpBearerToken = (headers) => {
  for (const [name, value] of Object.entries(headers || {})) {
    if (isAuthorizationHeader(name) && typeof value === 'string' && bearerPrefix.test(value.trim())) {
      return value.trim().replace(bearerPrefix, '')
    }
  }
  return ''
}

export const withMcpBearerToken = (headers, input) => {
  const token = input.trim().replace(bearerPrefix, '')
  const result = { ...headers }

  for (const name of Object.keys(result)) {
    if (isAuthorizationHeader(name) && (token || getMcpBearerToken({ [name]: result[name] }))) {
      delete result[name]
    }
  }

  if (token) {
    result.Authorization = `Bearer ${token}`
  }

  return Object.keys(result).length ? result : null
}