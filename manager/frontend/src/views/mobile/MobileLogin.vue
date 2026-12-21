<template>
  <div class="mobile-login-container">
    <div class="mobile-login-header">
      <img class="mobile-login-logo" :src="appLogo" alt="小智管理系统" />
      <h1>小智管理系统</h1>
      <p>智能语音助手管理平台</p>
    </div>
    
    <van-tabs v-model:active="activeTab" class="mobile-login-tabs">
      <van-tab title="登录" name="login">
        <van-form @submit="handleLogin" class="mobile-login-form">
          <van-cell-group inset>
            <van-field
              v-model="loginForm.username"
              name="username"
              label="用户名"
              placeholder="请输入用户名"
              :rules="[{ required: true, message: '请输入用户名' }]"
            />
            <van-field
              v-model="loginForm.password"
              type="password"
              name="password"
              label="密码"
              placeholder="请输入密码"
              :rules="[{ required: true, message: '请输入密码' }]"
            />
            <div v-if="loginCaptchaEnabled" class="mobile-captcha-panel">
              <div class="mobile-captcha-copy">
                <span>人机验证</span>
                <strong>{{ loginCaptchaPrompt || '正在生成题目...' }}</strong>
                <p :class="{ 'captcha-error-text': Boolean(loginCaptchaError) }">
                  {{ loginCaptchaError || '简单算术题，防止脚本批量登录。' }}
                </p>
              </div>
              <van-button
                size="small"
                plain
                type="primary"
                native-type="button"
                :loading="loginCaptchaLoading"
                @click="refreshLoginCaptcha"
              >
                换一题
              </van-button>
            </div>
            <van-field
              v-if="loginCaptchaEnabled"
              v-model="loginForm.captchaAnswer"
              name="captchaAnswer"
              label="计算结果"
              placeholder="请输入计算结果"
              input-align="left"
              :rules="[{ required: true, message: '请输入计算结果' }]"
            />
          </van-cell-group>
          
          <div class="mobile-login-actions">
            <van-button
              round
              block
              type="primary"
              native-type="submit"
              :loading="loading"
              :disabled="loginCaptchaEnabled && (loginCaptchaLoading || !loginForm.captchaId)"
              loading-text="登录中..."
              class="mobile-login-button"
            >
              登录
            </van-button>
          </div>
        </van-form>
      </van-tab>
      
      <van-tab title="注册" name="register">
        <van-form @submit="handleRegister" class="mobile-login-form">
          <van-cell-group inset>
            <van-field
              v-model="registerForm.username"
              name="username"
              label="用户名"
              placeholder="请输入用户名"
              :rules="[{ required: true, message: '请输入用户名' }]"
            />
            <van-field
              v-model="registerForm.email"
              name="email"
              label="邮箱"
              placeholder="请输入邮箱"
              :rules="[
                { required: true, message: '请输入邮箱' },
                { pattern: /^[^\s@]+@[^\s@]+\.[^\s@]+$/, message: '请输入正确的邮箱格式' }
              ]"
            />
            <van-field
              v-model="registerForm.password"
              type="password"
              name="password"
              label="密码"
              placeholder="请输入密码（至少6位）"
              :rules="[
                { required: true, message: '请输入密码' },
                { pattern: /^.{6,}$/, message: '密码长度不能少于6位' }
              ]"
            />
            <van-field
              v-model="registerForm.confirmPassword"
              type="password"
              name="confirmPassword"
              label="确认密码"
              placeholder="请确认密码"
              :rules="[
                { required: true, message: '请确认密码' },
                { validator: validateConfirmPassword }
              ]"
            />
            <div class="mobile-captcha-panel">
              <div class="mobile-captcha-copy">
                <span>人机验证</span>
                <strong>{{ registerCaptchaPrompt || '正在生成题目...' }}</strong>
                <p :class="{ 'captcha-error-text': Boolean(registerCaptchaError) }">
                  {{ registerCaptchaError || '完成简单算式后再提交注册。' }}
                </p>
              </div>
              <van-button
                size="small"
                plain
                type="primary"
                native-type="button"
                :loading="registerCaptchaLoading"
                @click="refreshRegisterCaptcha"
              >
                换一题
              </van-button>
            </div>
            <van-field
              v-model="registerForm.captchaAnswer"
              name="captchaAnswer"
              label="计算结果"
              placeholder="请输入计算结果"
              input-align="left"
              :rules="[{ required: true, message: '请输入计算结果' }]"
            />
          </van-cell-group>
          
          <div class="mobile-login-actions">
            <van-button
              round
              block
              type="primary"
              native-type="submit"
              :loading="loading"
              :disabled="registerCaptchaLoading || !registerForm.captchaId"
              loading-text="注册中..."
              class="mobile-login-button"
            >
              注册
            </van-button>
          </div>
        </van-form>
      </van-tab>
    </van-tabs>
  </div>
</template>

<script setup>
import { ref, reactive, onMounted } from 'vue'
import { useRouter } from 'vue-router'
import { showSuccessToast, showFailToast } from 'vant'
import { useAuthStore } from '../../stores/auth'
import api from '../../utils/api'
import { formatCaptchaError, parseCaptchaChallenge } from '../../utils/captcha'
import { getPostLoginRedirectPath } from '../../utils/authRedirect'
import { checkNeedsSetup } from '../../utils/setupStatus'
import appLogo from '@/assets/brand/app-logo.webp'

const router = useRouter()
const authStore = useAuthStore()

const activeTab = ref('login')
const loading = ref(false)
const loginCaptchaPrompt = ref('')
const registerCaptchaPrompt = ref('')
const loginCaptchaError = ref('')
const registerCaptchaError = ref('')
const loginCaptchaLoading = ref(false)
const registerCaptchaLoading = ref(false)
const loginCaptchaEnabled = ref(true)

const loginForm = reactive({
  username: '',
  password: '',
  captchaId: '',
  captchaAnswer: ''
})

const registerForm = reactive({
  username: '',
  email: '',
  password: '',
  confirmPassword: '',
  captchaId: '',
  captchaAnswer: ''
})

// 自定义验证器：确认密码
const validateConfirmPassword = (val) => {
  if (val !== registerForm.password) {
    return '两次输入密码不一致'
  }
  return true
}

const fetchCaptcha = async (form, promptRef, errorRef, loadingRef) => {
  loadingRef.value = true
  errorRef.value = ''
  try {
    const { data } = await api.get('/captcha/challenge', { silentError: true })
    const challenge = parseCaptchaChallenge(data)
    form.captchaId = challenge.captchaId
    form.captchaAnswer = ''
    promptRef.value = challenge.prompt
  } catch (error) {
    console.error('加载人机验证失败:', error)
    form.captchaId = ''
    form.captchaAnswer = ''
    promptRef.value = '题目加载失败，请换一题重试'
    errorRef.value = formatCaptchaError(error)
  } finally {
    loadingRef.value = false
  }
}

const clearLoginCaptcha = () => {
  loginForm.captchaId = ''
  loginForm.captchaAnswer = ''
  loginCaptchaPrompt.value = ''
  loginCaptchaError.value = ''
}

const loadLoginCaptchaStatus = async () => {
  try {
    const { data } = await api.get('/captcha/status', { silentError: true })
    loginCaptchaEnabled.value = data?.enabled !== false
  } catch (error) {
    loginCaptchaEnabled.value = true
  }

  if (!loginCaptchaEnabled.value) {
    clearLoginCaptcha()
  }
}

const refreshLoginCaptcha = async () => {
  if (!loginCaptchaEnabled.value) {
    clearLoginCaptcha()
    return
  }
  await fetchCaptcha(loginForm, loginCaptchaPrompt, loginCaptchaError, loginCaptchaLoading)
}

const refreshRegisterCaptcha = async () => {
  await fetchCaptcha(registerForm, registerCaptchaPrompt, registerCaptchaError, registerCaptchaLoading)
}

const handleLogin = async () => {
  if (loginCaptchaEnabled.value && !loginForm.captchaId) {
    showFailToast(loginCaptchaError.value || '人机验证加载失败，请换一题重试')
    await refreshLoginCaptcha()
    return
  }

  loading.value = true
  const credentials = {
    username: loginForm.username,
    password: loginForm.password
  }
  if (loginCaptchaEnabled.value) {
    credentials.captchaId = loginForm.captchaId
    credentials.captchaAnswer = loginForm.captchaAnswer.trim()
  }
  const result = await authStore.login(credentials)
  loading.value = false
  
  if (result.success) {
    showSuccessToast('登录成功')
    router.push(getPostLoginRedirectPath(authStore.user))
  } else {
    showFailToast(result.message || '登录失败')
    if (loginCaptchaEnabled.value) {
      await refreshLoginCaptcha()
    }
  }
}

const handleRegister = async () => {
  if (!registerForm.captchaId) {
    showFailToast(registerCaptchaError.value || '人机验证加载失败，请换一题重试')
    await refreshRegisterCaptcha()
    return
  }

  loading.value = true
  const result = await authStore.register({
    username: registerForm.username,
    email: registerForm.email,
    password: registerForm.password,
    captchaId: registerForm.captchaId,
    captchaAnswer: registerForm.captchaAnswer.trim()
  })
  loading.value = false
  
  if (result.success) {
    showSuccessToast('注册成功，请登录')
    activeTab.value = 'login'
    // 清空注册表单
    Object.assign(registerForm, {
      username: '',
      email: '',
      password: '',
      confirmPassword: '',
      captchaId: '',
      captchaAnswer: ''
    })
    await Promise.all([
      loginCaptchaEnabled.value ? refreshLoginCaptcha() : Promise.resolve(),
      refreshRegisterCaptcha()
    ])
  } else {
    showFailToast(result.message || '注册失败')
    await refreshRegisterCaptcha()
  }
}

// 检查系统状态，如果未初始化则跳转到引导页面
const checkSystemStatus = async () => {
  try {
    if (await checkNeedsSetup()) {
      router.push('/setup')
    }
  } catch (error) {
    console.error('检查系统状态失败:', error)
  }
}

onMounted(async () => {
  checkSystemStatus()
  await loadLoginCaptchaStatus()
  Promise.allSettled([
    loginCaptchaEnabled.value ? refreshLoginCaptcha() : Promise.resolve(),
    refreshRegisterCaptcha()
  ])
})
</script>

<style scoped>
.mobile-login-container {
  min-height: 100vh;
  padding: 32px 16px 96px;
  display: flex;
  flex-direction: column;
}

.mobile-login-header {
  text-align: left;
  color: var(--apple-text);
  margin-bottom: 24px;
}

.mobile-login-logo {
  width: 72px;
  height: 72px;
  border-radius: 24px;
  object-fit: cover;
  display: block;
  margin-bottom: 18px;
  box-shadow: 0 16px 32px rgba(0, 122, 255, 0.18);
}

.mobile-login-header h1 {
  font-size: 32px;
  line-height: 1.08;
  letter-spacing: -0.04em;
  font-weight: 700;
  margin-bottom: 8px;
}

.mobile-login-header p {
  font-size: 14px;
  color: var(--apple-text-secondary);
  line-height: 1.7;
}

.mobile-login-tabs {
  flex: 1;
  background: rgba(255, 255, 255, 0.88);
  border-radius: 24px;
  border: 1px solid rgba(255, 255, 255, 0.9);
  box-shadow: var(--apple-shadow-lg);
  overflow: hidden;
}

.mobile-login-form {
  padding: 20px 0 10px;
}

.mobile-login-actions {
  padding: 20px 16px;
}

.mobile-login-button {
  height: 44px;
  font-size: 16px;
  font-weight: 500;
}

.mobile-captcha-panel {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 12px;
  margin: 12px 16px 6px;
  padding: 14px 16px;
  border-radius: 18px;
  border: 1px solid var(--apple-border);
  background: rgba(247, 248, 250, 0.92);
}

.mobile-captcha-copy {
  min-width: 0;
}

.mobile-captcha-copy span {
  display: inline-block;
  margin-bottom: 6px;
  color: var(--apple-text-secondary);
  font-size: 12px;
  font-weight: 600;
}

.mobile-captcha-copy strong {
  display: block;
  color: var(--apple-text);
  font-size: 18px;
  letter-spacing: -0.02em;
}

.mobile-captcha-copy p {
  margin: 6px 0 0;
  color: var(--apple-text-secondary);
  font-size: 13px;
  line-height: 1.6;
}

.mobile-captcha-copy p.captcha-error-text {
  color: #dc2626;
}

:deep(.van-tabs__nav) {
  background: transparent;
}

:deep(.van-tabs__line) {
  background: var(--apple-primary);
}
</style>
