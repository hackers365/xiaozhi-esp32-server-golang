<template>
  <el-form ref="formRef" :model="model" :rules="rules" label-width="140px">
    <el-form-item label="提供商" prop="provider">
      <el-select v-model="model.provider" placeholder="请选择提供商" style="width: 100%" @change="onProviderChange">
        <el-option label="FunASR" value="funasr" />
        <el-option label="Aliyun FunASR" value="aliyun_funasr" />
        <el-option label="豆包" value="doubao" />
        <el-option label="Aliyun Qwen3" value="aliyun_qwen3" />
        <el-option label="小米 MiMo" value="mimo" />
        <el-option label="讯飞" value="xunfei" />
        <el-option label="腾讯云实时语音识别" value="tencent" />
      </el-select>
    </el-form-item>
    <el-form-item label="配置名称" prop="name">
      <el-input v-model="model.name" placeholder="请输入配置名称" />
    </el-form-item>
    <el-form-item label="配置ID" prop="config_id">
      <el-input v-model="model.config_id" placeholder="请输入唯一的配置ID" />
    </el-form-item>
    <div v-if="model.provider === 'tencent' && model.tencent">
      <el-form-item label="AppID" :prop="`${model.provider}.appid`" :rules="[{ required: true, pattern: /^\d+$/, message: '请输入数字 AppID', trigger: 'blur' }]">
        <el-input v-model.trim="model[model.provider].appid" placeholder="请输入数字 AppID" />
      </el-form-item>
      <el-form-item label="SecretId" :prop="`${model.provider}.secret_id`" :rules="[{ required: true, message: '请输入 SecretId', trigger: 'blur' }]">
        <el-input v-model.trim="model[model.provider].secret_id" placeholder="请输入 SecretId" />
      </el-form-item>
      <el-form-item label="SecretKey" :prop="`${model.provider}.secret_key`" :rules="[{ required: true, message: '请输入 SecretKey', trigger: 'blur' }]">
        <el-input v-model.trim="model[model.provider].secret_key" type="password" show-password placeholder="请输入 SecretKey" />
      </el-form-item>
      <el-form-item label="识别引擎" prop="tencent.engine_model_type" :rules="[{ validator: validateTencentModel, trigger: 'blur' }]">
        <el-input v-model.trim="model.tencent.engine_model_type" placeholder="16k_zh" />
        <div class="form-tip">
          <el-icon><InfoFilled /></el-icon>
          默认 16k_zh，不支持 8k_ 模型，请使用支持 16 kHz 单声道 PCM 的引擎
        </div>
      </el-form-item>
      <el-form-item label="超时时间(秒)" prop="tencent.timeout">
        <el-input-number v-model="model.tencent.timeout" :min="1" :max="180" style="width: 100%" />
      </el-form-item>
    </div>
    <div v-if="model.provider === 'mimo'">
      <el-form-item label="API Key" prop="mimo.api_key">
        <el-input v-model="model.mimo.api_key" type="password" show-password placeholder="留空使用 MIMO_API_KEY" />
      </el-form-item>
      <el-form-item label="API URL" prop="mimo.api_url">
        <el-input v-model="model.mimo.api_url" />
      </el-form-item>
      <el-form-item label="识别语言" prop="mimo.language">
        <el-select v-model="model.mimo.language">
          <el-option label="自动识别" value="auto" />
          <el-option label="中文" value="zh" />
          <el-option label="英文" value="en" />
        </el-select>
      </el-form-item>
      <el-form-item label="请求超时（秒）" prop="mimo.timeout">
        <el-input-number v-model="model.mimo.timeout" :min="1" :max="180" />
      </el-form-item>
    </div>
    <div v-if="model.provider === 'funasr'">
      <el-form-item label="主机地址" prop="funasr.host">
        <el-input v-model="model.funasr.host" placeholder="请输入主机地址" />
      </el-form-item>
      <el-form-item label="端口" prop="funasr.port">
        <el-input-number v-model="model.funasr.port" :min="1" :max="65535" style="width: 100%" />
      </el-form-item>
      <el-form-item label="模式" prop="funasr.mode">
        <el-select v-model="model.funasr.mode" placeholder="请选择模式" style="width: 100%">
          <el-option label="2pass" value="2pass" />
          <el-option label="offline" value="offline" />
          <el-option label="online" value="online" />
        </el-select>
      </el-form-item>
      <el-form-item label="采样率" prop="funasr.sample_rate">
        <el-select v-model="model.funasr.sample_rate" placeholder="请选择采样率" style="width: 100%">
          <el-option label="8000" :value="8000" />
          <el-option label="16000" :value="16000" />
          <el-option label="44100" :value="44100" />
          <el-option label="48000" :value="48000" />
        </el-select>
      </el-form-item>
      <el-form-item label="块大小" prop="funasr.chunk_size">
        <div style="display: flex; gap: 8px; width: 100%">
          <el-input-number v-model="model.funasr.chunk_size[0]" :min="1" placeholder="前向" style="flex: 1" />
          <el-input-number v-model="model.funasr.chunk_size[1]" :min="1" placeholder="中间" style="flex: 1" />
          <el-input-number v-model="model.funasr.chunk_size[2]" :min="1" placeholder="后向" style="flex: 1" />
        </div>
        <div class="form-tip">
          <el-icon><InfoFilled /></el-icon>
          格式：[前向, 中间, 后向]，例如：[5, 10, 5]
        </div>
      </el-form-item>
      <el-form-item label="块间隔" prop="funasr.chunk_interval">
        <el-input-number v-model="model.funasr.chunk_interval" :min="1" style="width: 100%" />
      </el-form-item>
      <el-form-item label="最大连接数" prop="funasr.max_connections">
        <el-input-number v-model="model.funasr.max_connections" :min="1" style="width: 100%" />
      </el-form-item>
      <el-form-item label="超时时间(秒)" prop="funasr.timeout">
        <el-input-number v-model="model.funasr.timeout" :min="1" style="width: 100%" />
      </el-form-item>
      <el-form-item label="自动结束" prop="funasr.auto_end">
        <el-switch v-model="model.funasr.auto_end" />
        <div class="form-tip">
          <el-icon><InfoFilled /></el-icon>
          确保FunASR已进行相应配置
        </div>
      </el-form-item>
    </div>
    <div v-if="model.provider === 'aliyun_funasr'">
      <el-form-item label="API Key" prop="aliyun_funasr.api_key">
        <el-input v-model="model.aliyun_funasr.api_key" type="password" show-password placeholder="可以为空，读取DASHSCOPE_API_KEY" />
        <div class="form-tip">
          <el-icon><InfoFilled /></el-icon>
          可以为空，默认回退DASHSCOPE_API_KEY
        </div>
      </el-form-item>
      <el-form-item label="WS URL" prop="aliyun_funasr.ws_url">
        <el-input v-model="model.aliyun_funasr.ws_url" placeholder="wss://dashscope.aliyuncs.com/api-ws/v1/inference/" />
      </el-form-item>
      <el-form-item label="模型" prop="aliyun_funasr.model">
        <el-input v-model="model.aliyun_funasr.model" placeholder="fun-asr-realtime" />
      </el-form-item>
      <el-form-item label="音频格式" prop="aliyun_funasr.format">
        <el-select v-model="model.aliyun_funasr.format" placeholder="请选择格式" style="width: 100%">
          <el-option label="pcm" value="pcm" />
        </el-select>
      </el-form-item>
      <el-form-item label="采样率" prop="aliyun_funasr.sample_rate">
        <el-select v-model="model.aliyun_funasr.sample_rate" placeholder="请选择采样率" style="width: 100%">
          <el-option label="16000" :value="16000" />
        </el-select>
      </el-form-item>
      <el-form-item label="语言提示" prop="aliyun_funasr.language_hints">
        <el-select
          v-model="model.aliyun_funasr.language_hints"
          multiple
          filterable
          allow-create
          default-first-option
          placeholder="zh"
          style="width: 100%"
        >
          <el-option label="中文 zh" value="zh" />
          <el-option label="英文 en" value="en" />
          <el-option label="日语 ja" value="ja" />
          <el-option label="韩语 ko" value="ko" />
        </el-select>
      </el-form-item>
      <el-form-item label="词表ID" prop="aliyun_funasr.vocabulary_id">
        <el-input v-model="model.aliyun_funasr.vocabulary_id" placeholder="可以为空" />
      </el-form-item>
      <el-form-item label="去口头语" prop="aliyun_funasr.disfluency_removal_enabled">
        <el-switch v-model="model.aliyun_funasr.disfluency_removal_enabled" />
      </el-form-item>
      <el-form-item label="自动结束" prop="aliyun_funasr.auto_end">
        <el-switch v-model="model.aliyun_funasr.auto_end" />
        <div style="color: #909399; font-size: 12px; margin-top: 4px;">
          使用云端 VAD 判断一句话结束，适用于自动监听和实时打断。
        </div>
      </el-form-item>
      <el-form-item v-if="model.aliyun_funasr?.auto_end" label="断句静音时间(毫秒)" prop="aliyun_funasr.max_sentence_silence">
        <el-input-number v-model="model.aliyun_funasr.max_sentence_silence" :min="200" :max="6000" :step="100" style="width: 100%" />
      </el-form-item>
      <el-form-item label="超时时间(秒)" prop="aliyun_funasr.timeout">
        <el-input-number v-model="model.aliyun_funasr.timeout" :min="1" style="width: 100%" />
      </el-form-item>
    </div>
    <div v-if="model.provider === 'doubao'">
      <el-form-item label="应用ID" prop="doubao.appid">
        <el-input v-model="model.doubao.appid" placeholder="请输入应用ID" />
      </el-form-item>
      <el-form-item label="访问令牌" prop="doubao.access_token">
        <el-input v-model="model.doubao.access_token" type="password" placeholder="请输入访问令牌" show-password />
      </el-form-item>
      <el-form-item label="WebSocket URL" prop="doubao.ws_url">
        <el-input v-model="model.doubao.ws_url" placeholder="请输入WebSocket URL" />
      </el-form-item>
      <el-form-item label="资源规格" prop="doubao.resource_id">
        <el-select v-model="model.doubao.resource_id" placeholder="请选择资源规格" style="width: 100%">
          <el-option label="豆包流式语音识别模型1.0 小时版" value="volc.bigasr.sauc.duration" />
          <el-option label="豆包流式语音识别模型1.0 并发版" value="volc.bigasr.sauc.concurrent" />
          <el-option label="豆包流式语音识别模型2.0 小时版" value="volc.seedasr.sauc.duration" />
          <el-option label="豆包流式语音识别模型2.0 并发版" value="volc.seedasr.sauc.concurrent" />
        </el-select>
      </el-form-item>
      <el-form-item label="结束窗口大小" prop="doubao.end_window_size">
        <el-input-number v-model="model.doubao.end_window_size" :min="1" style="width: 100%" />
      </el-form-item>
      <el-form-item label="启用标点符号" prop="doubao.enable_punc">
        <el-switch v-model="model.doubao.enable_punc" />
      </el-form-item>
      <el-form-item label="启用反向文本标准化" prop="doubao.enable_itn">
        <el-switch v-model="model.doubao.enable_itn" />
      </el-form-item>
      <el-form-item label="启用数字检测修正" prop="doubao.enable_ddc">
        <el-switch v-model="model.doubao.enable_ddc" />
      </el-form-item>
      <el-form-item label="分块时长(毫秒)" prop="doubao.chunk_duration">
        <el-input-number v-model="model.doubao.chunk_duration" :min="1" style="width: 100%" />
      </el-form-item>
      <el-form-item label="超时时间(秒)" prop="doubao.timeout">
        <el-input-number v-model="model.doubao.timeout" :min="1" style="width: 100%" />
      </el-form-item>
    </div>
    <div v-if="model.provider === 'xunfei'">
      <el-form-item label="应用ID" prop="xunfei.appid">
        <el-input v-model="model.xunfei.appid" placeholder="请输入讯飞应用ID" />
      </el-form-item>
      <el-form-item label="API Key" prop="xunfei.api_key">
        <el-input v-model="model.xunfei.api_key" type="password" show-password placeholder="请输入讯飞API Key" />
      </el-form-item>
      <el-form-item label="API Secret" prop="xunfei.api_secret">
        <el-input v-model="model.xunfei.api_secret" type="password" show-password placeholder="请输入讯飞API Secret" />
      </el-form-item>
      <el-form-item label="Host" prop="xunfei.host">
        <el-input v-model="model.xunfei.host" placeholder="iat-api.xfyun.cn" />
      </el-form-item>
      <el-form-item label="Path" prop="xunfei.path">
        <el-input v-model="model.xunfei.path" placeholder="/v2/iat" />
      </el-form-item>
      <el-form-item label="业务领域" prop="xunfei.domain">
        <el-input v-model="model.xunfei.domain" placeholder="iat" />
      </el-form-item>
      <el-form-item label="语言" prop="xunfei.language">
        <el-input v-model="model.xunfei.language" placeholder="zh_cn" />
      </el-form-item>
      <el-form-item label="方言" prop="xunfei.accent">
        <el-input v-model="model.xunfei.accent" placeholder="mandarin" />
      </el-form-item>
      <el-form-item label="采样率" prop="xunfei.sample_rate">
        <el-select v-model="model.xunfei.sample_rate" placeholder="请选择采样率" style="width: 100%">
          <el-option label="16000" :value="16000" />
        </el-select>
      </el-form-item>
      <el-form-item label="超时时间(秒)" prop="xunfei.timeout">
        <el-input-number v-model="model.xunfei.timeout" :min="1" style="width: 100%" />
      </el-form-item>
    </div>
    <div v-if="model.provider === 'aliyun_qwen3'">
      <el-form-item label="API Key" prop="aliyun_qwen3.api_key">
        <el-input v-model="model.aliyun_qwen3.api_key" type="password" show-password placeholder="可以为空，读取DASHSCOPE_API_KEY" />
        <div class="form-tip">
          <el-icon><InfoFilled /></el-icon>
          可以为空，默认回退DASHSCOPE_API_KEY
        </div>
      </el-form-item>
      <el-form-item label="WS URL" prop="aliyun_qwen3.ws_url">
        <el-input v-model="model.aliyun_qwen3.ws_url" placeholder="wss://dashscope.aliyuncs.com/api-ws/v1/realtime" />
      </el-form-item>
      <el-form-item label="模型" prop="aliyun_qwen3.model">
        <el-input v-model="model.aliyun_qwen3.model" placeholder="qwen3-asr-flash-realtime" />
      </el-form-item>
      <el-form-item label="音频格式" prop="aliyun_qwen3.format">
        <el-select v-model="model.aliyun_qwen3.format" placeholder="请选择格式" style="width: 100%">
          <el-option label="pcm" value="pcm" />
          <el-option label="opus" value="opus" />
        </el-select>
      </el-form-item>
      <el-form-item label="采样率" prop="aliyun_qwen3.sample_rate">
        <el-select v-model="model.aliyun_qwen3.sample_rate" placeholder="请选择采样率" style="width: 100%">
          <el-option label="8000" :value="8000" />
          <el-option label="16000" :value="16000" />
        </el-select>
        <div class="form-tip">
          <el-icon><InfoFilled /></el-icon>
          主程序当前仅支持 16000
        </div>
      </el-form-item>
      <el-form-item label="语言" prop="aliyun_qwen3.language">
        <el-input v-model="model.aliyun_qwen3.language" placeholder="zh" />
      </el-form-item>
      <el-form-item label="自动结束" prop="aliyun_qwen3.auto_end">
        <el-switch v-model="model.aliyun_qwen3.auto_end" />
        <div class="form-tip">
          <el-icon><InfoFilled /></el-icon>
          开启时使用 server_vad，关闭时使用 Manual 模式
        </div>
      </el-form-item>
      <el-form-item label="VAD 阈值" prop="aliyun_qwen3.vad_threshold" v-if="model.aliyun_qwen3?.auto_end">
        <el-input-number v-model="model.aliyun_qwen3.vad_threshold" :min="0" :max="1" :step="0.1" :precision="2" style="width: 100%" />
      </el-form-item>
      <el-form-item label="VAD 静音时间(毫秒)" prop="aliyun_qwen3.vad_silence_ms" v-if="model.aliyun_qwen3?.auto_end">
        <el-input-number v-model="model.aliyun_qwen3.vad_silence_ms" :min="0" style="width: 100%" />
      </el-form-item>
      <el-form-item label="超时时间(秒)" prop="aliyun_qwen3.timeout">
        <el-input-number v-model="model.aliyun_qwen3.timeout" :min="1" style="width: 100%" />
      </el-form-item>
    </div>
  </el-form>
</template>

<script setup>
import { ref, watch } from 'vue'
import { InfoFilled } from '@element-plus/icons-vue'

const props = defineProps({
  model: { type: Object, required: true },
  rules: { type: Object, default: () => ({}) }
})

const validateTencentModel = (rule, value, callback) => {
  const model = String(value ?? '').trim()
  if (model.startsWith('8k_')) {
    callback(new Error('不支持 8k_ 模型，请使用支持 16 kHz 单声道 PCM 的引擎'))
    return
  }
  callback()
}

const formRef = ref()

const ASR_PROVIDER_DEFAULTS = {
  funasr: {
    name: 'FunASR ASR',
    config_id: 'funasr_default',
    data: {
      host: '127.0.0.1',
      port: 10095,
      mode: 'offline',
      sample_rate: 16000,
      chunk_size: [5, 10, 5],
      chunk_interval: 10,
      max_connections: 100,
      timeout: 30,
      auto_end: false
    }
  },
  aliyun_funasr: {
    name: '阿里云 FunASR ASR',
    config_id: 'aliyun_funasr_default',
    data: {
      api_key: '',
      ws_url: 'wss://dashscope.aliyuncs.com/api-ws/v1/inference/',
      model: 'fun-asr-realtime',
      format: 'pcm',
      sample_rate: 16000,
      language_hints: ['zh'],
      vocabulary_id: '',
      disfluency_removal_enabled: false,
      auto_end: false,
      max_sentence_silence: 1300,
      timeout: 30
    }
  },
  doubao: {
    name: '豆包 ASR',
    config_id: 'doubao_default',
    data: {
      appid: '',
      access_token: '',
      ws_url: 'wss://openspeech.bytedance.com/api/v3/sauc/bigmodel_async',
      resource_id: 'volc.bigasr.sauc.duration',
      model_name: 'bigmodel',
      end_window_size: 800,
      enable_punc: true,
      enable_itn: true,
      enable_ddc: false,
      chunk_duration: 200,
      timeout: 30
    }
  },
  aliyun_qwen3: {
    name: '阿里云 Qwen3 ASR',
    config_id: 'aliyun_qwen3_default',
    data: {
      api_key: '',
      ws_url: 'wss://dashscope.aliyuncs.com/api-ws/v1/realtime',
      model: 'qwen3-asr-flash-realtime',
      format: 'pcm',
      sample_rate: 16000,
      language: 'zh',
      auto_end: false,
      vad_threshold: 0.0,
      vad_silence_ms: 400,
      timeout: 30
    }
  },
  mimo: {
    name: '小米 MiMo ASR',
    config_id: 'mimo_asr_default',
    data: {
      api_key: '',
      api_url: 'https://api.xiaomimimo.com/v1/chat/completions',
      model: 'mimo-v2.5-asr',
      sample_rate: 16000,
      language: 'auto',
      timeout: 60
    }
  },
  xunfei: {
    name: '讯飞 ASR',
    config_id: 'xunfei_default',
    data: {
      appid: '',
      api_key: '',
      api_secret: '',
      host: 'iat-api.xfyun.cn',
      path: '/v2/iat',
      domain: 'iat',
      language: 'zh_cn',
      accent: 'mandarin',
      sample_rate: 16000,
      timeout: 30
    }
  },
  tencent: {
    name: '腾讯云实时语音识别',
    config_id: 'tencent_default',
    data: {
      appid: '',
      secret_id: '',
      secret_key: '',
      engine_model_type: '16k_zh',
      timeout: 30
    }
  }
}

const defaultNames = new Set(['默认ASR', ...Object.values(ASR_PROVIDER_DEFAULTS).map(item => item.name)])
const defaultConfigIds = new Set(Object.values(ASR_PROVIDER_DEFAULTS).flatMap(item => [item.config_id, item.config_id.replace(/_default$/, '')]))

function cloneDefaultData(provider) {
  const data = ASR_PROVIDER_DEFAULTS[provider]?.data || {}
  return JSON.parse(JSON.stringify(data))
}

function normalizeLanguageHints(value) {
  if (Array.isArray(value)) {
    return value.map(item => String(item).trim()).filter(Boolean)
  }
  if (typeof value === 'string') {
    return value.split(/[，,;；]/).map(item => item.trim()).filter(Boolean)
  }
  return []
}

function ensureProviderData(provider) {
  if (!provider || !props.model || !ASR_PROVIDER_DEFAULTS[provider]) return
  const current = props.model[provider]
  props.model[provider] = { ...cloneDefaultData(provider), ...(current || {}) }
  if (provider === 'funasr' && !props.model.funasr.mode) {
    props.model.funasr.mode = 'offline'
  }
  if (provider === 'tencent' && props.model.tencent.appid !== undefined && props.model.tencent.appid !== null) {
    props.model.tencent.appid = String(props.model.tencent.appid)
  }
  if (provider === 'aliyun_funasr') {
    const hasLanguageHints = current && Object.prototype.hasOwnProperty.call(current, 'language_hints')
    const source = hasLanguageHints
      ? props.model.aliyun_funasr.language_hints
      : (props.model.aliyun_funasr.language || props.model.aliyun_funasr.language_hints)
    props.model.aliyun_funasr.language_hints = normalizeLanguageHints(source)
  }
}

function isDefaultish(value, knownValues) {
  const normalized = String(value || '').trim()
  return !normalized || knownValues.has(normalized)
}

function applyProviderIdentity(provider) {
  if (!provider || !props.model || !ASR_PROVIDER_DEFAULTS[provider]) return
  const defaults = ASR_PROVIDER_DEFAULTS[provider]
  if (isDefaultish(props.model.name, defaultNames)) {
    props.model.name = defaults.name
  }
  if (isDefaultish(props.model.config_id, defaultConfigIds)) {
    props.model.config_id = defaults.config_id
  }
}

function onProviderChange(provider) {
  ensureProviderData(provider)
  applyProviderIdentity(provider)
}

watch(() => props.model?.provider, (provider) => {
  ensureProviderData(provider)
}, { immediate: true })

function getJsonData() {
  const m = props.model
  if (m.provider === 'funasr') return JSON.stringify(m.funasr || {})
  if (m.provider === 'aliyun_funasr') return JSON.stringify(m.aliyun_funasr || {})
  if (m.provider === 'doubao') return JSON.stringify(m.doubao || {})
  if (m.provider === 'aliyun_qwen3') return JSON.stringify(m.aliyun_qwen3 || {})
  if (m.provider === 'mimo') return JSON.stringify(m.mimo || {})
  if (m.provider === 'xunfei') return JSON.stringify(m.xunfei || {})
  if (m.provider === 'tencent') return JSON.stringify(m.tencent || {})
  return '{}'
}

function validate(callback) {
  return formRef.value?.validate(callback)
}

function resetFields() {
  formRef.value?.resetFields()
}

defineExpose({ validate, getJsonData, resetFields })
</script>

<style scoped>
.form-tip {
  margin-top: 8px;
  font-size: 12px;
  color: var(--apple-text-secondary);
  display: flex;
  align-items: center;
  gap: 4px;
}
.form-tip .el-icon {
  font-size: 14px;
  color: var(--apple-primary);
}
</style>
