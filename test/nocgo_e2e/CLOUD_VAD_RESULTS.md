# 云端 VAD 兼容性实测

本轮使用 Windows amd64 的 Lite 主程序、实际中文 WAV 输入和真实云端接口。设备配置控制面在本机提供；没有用模拟 ASR 结果替代厂商接口。

| 服务 | 实测结果 | 当前可用范围／阻塞原因 |
| --- | --- | --- |
| Qwen ASR `server_vad` | 前轮已通过 | Windows/Linux、WebSocket/MQTT-UDP，详见 ALIYUN_RESULTS.md |
| Qwen Realtime `server_vad` | 通过 | 真实转写、回复、132 帧非静音且可解码的下行 Opus，24 kHz／2640 ms |
| Qwen Realtime `smart_turn` | 通过 | 真实转写、回复、136 帧非静音且可解码的下行 Opus，24 kHz／2720 ms |
| 阿里云 FunASR 云端 VAD | 上游通过；Lite 自动模式失败 | 上游在客户端发送 finish-task **之前**返回 `sentence_end=true`；当前适配层仍统一发送 `IsFinal=false`，未把云端句末转换为会话收尾，最终超时 |
| 阿里云 FunASR 手动模式 | 通过 | 客户端 listen.stop 后完成真实识别、LLM、TTS，35 帧 Opus，16 kHz／2100 ms；该结果不计为云端 VAD 通过 |
| 豆包流式 ASR | 鉴权／资源权限阻断 | 真实 WebSocket 握手返回 HTTP 403：`[resource_id=volc.bigasr.sauc.duration] requested resource not granted`；无法继续验证 VAD |
| 讯飞 | 未完成实测 | 未在已查询的历史会话和部署配置中找到可用的 ASR 凭据 |
| 腾讯云 | 未完成实测 | 未找到 SecretId/SecretKey，当前主程序也没有腾讯 ASR 适配器 |

本轮 Qwen Realtime 使用已有部署中的 `qwen-audio-3.1-realtime-plus` 与 `longanqian_v3.1` 音色。
FunASR、豆包使用已有 ASR 配置；没有通过控制台开通或购买新资源。既有部署服务和数据库未修改。

## FunASR 问题定位

云端最终识别：`重点呢想谈三个问题，首先呢就是这一轮全球金融动荡的表现。`

直接调用 FunASR WebSocket，持续发送音频和尾部静音，在发送 `finish-task` 前收到 `sentence_end=true`。
经 Lite 主程序进行相同的自动监听，适配层对 `result-generated` 返回值统一标为中间结果，直到云端请求超时才退出。
手动模式通过，说明凭据、音频传输、识别和后续回复链路可用，缺口在自动判停事件的应用侧适配。
本次记录保留失败结论，没有将其改写为支持或跳过。

## 复现入口

`TestCloudVADLive` 与 `TestCloudVADFunASRUpstream` 仅在 `e2e aliyun_live` 标签下编译，普通 CI 不发起真实云调用。
凭据通过仓库外的 `CLOUD_VAD_CONFIG_FILE` JSON 文件提供，结构为：

```json
{
  "Profiles": [
    { "Name": "服务名称", "Provider": "提供者名称", "Config": {}, "Realtime": false, "Mode": "auto" }
  ],
  "BaselineASR": {},
  "LLM": {},
  "TTS": {}
}
```

`Config` 为相应提供者的实际配置；`Realtime=true` 走实时语音桥接，`Mode=manual` 仅用于手动链路对照。
`BaselineASR`、`LLM`、`TTS` 分别使用 Qwen ASR、OpenAI 兼容 LLM、阿里云 Qwen TTS 配置。
如要测试自动判停，ASR 配置应申请 `auto_end=true`；这只是测试请求，不能让未适配的提供者自动获得云端 VAD 支持。

```powershell
$env:CGO_ENABLED = '0'
$env:CLOUD_VAD_CONFIG_FILE = 'C:/private/cloud-vad-profiles.json'
$env:NOCGO_E2E_SERVER = 'dist/windows-amd64/xiaozhi_server-windows-amd64-dev-lite/xiaozhi_server.exe'
$env:CLOUD_VAD_TAIL_SILENCE_MS = '3000'
$env:CLOUD_VAD_REPLY_TIMEOUT = '25s'
go test -mod=readonly -tags 'e2e aliyun_live' -run '^TestCloudVADLive$' -count=1 -timeout=6m -v ./test/nocgo_e2e
go test -mod=readonly -tags 'e2e aliyun_live' -run '^TestCloudVADFunASRUpstream$' -count=1 -timeout=45s -v ./test/nocgo_e2e
```

未适配、缺权限或接口失败会使探测测试失败，这是兼容性检查结果，不能解读为全部服务均支持。
测试输出中的 `upload_end_to_first_audio` 是相对上传完成时间的偏移，不是性能基准。
本轮只做功能验证，不代表噪声环境、长时间运行或误判率测试已通过。
