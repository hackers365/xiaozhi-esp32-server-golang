export class InvalidCaptchaResponseError extends Error {
  constructor(message = '验证码接口返回格式异常，请检查 /api 反向代理配置') {
    super(message)
    this.name = 'InvalidCaptchaResponseError'
  }
}

export function parseCaptchaChallenge(data) {
  if (!data || typeof data !== 'object' || Array.isArray(data)) {
    throw new InvalidCaptchaResponseError()
  }

  const captchaId = typeof data.captchaId === 'string' ? data.captchaId.trim() : ''
  const prompt = typeof data.prompt === 'string' ? data.prompt.trim() : ''

  if (!captchaId || !prompt) {
    throw new InvalidCaptchaResponseError()
  }

  return { captchaId, prompt }
}

export function formatCaptchaError(error) {
  if (error instanceof InvalidCaptchaResponseError) {
    return error.message
  }

  const status = error?.response?.status
  const serverMessage =
    error?.response?.data && typeof error.response.data === 'object'
      ? String(error.response.data.error || '').trim()
      : ''

  if (status === 502 || status === 503 || status === 504) {
    return '无法连接管理后端服务，请检查后端是否正常启动'
  }

  if (status === 404) {
    return '后端验证码接口不可用，请检查后端版本或 /api 代理配置'
  }

  if (serverMessage) {
    return serverMessage
  }

  if (!error?.response) {
    if (error?.code === 'ECONNABORTED') {
      return '请求验证码超时，请检查后端服务状态'
    }
    return '无法连接管理后端服务，请检查网络或后端状态'
  }

  return '题目加载失败，请换一题重试'
}
