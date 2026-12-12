# 云端 VAD 兼容性实测

本轮使用 Windows amd64 的 Lite 主程序、实际中文 WAV 输入和真实云端接口。设备配置控制面在本机提供；没有用模拟 ASR 结果替代厂商接口。

| 服务 | 实测结果 | 当前可用范围／阻塞原因 |
| --- | --- | --- |
| Qwen ASR `server_vad` | 前轮已通过 | Windows/Linux、WebSocket/MQTT-UDP，详见 ALIYUN_RESULTS.md |
| Qwen Realtime `server_vad` | 通过 | 真实转写、回复、132 帧非静音且可解码的下行 Opus，24 kHz／2640 ms |
| Qwen Realtime `smart_turn` | 通过 | 真实转写、回复、136 帧非静音且可解码的下行 Opus，24 kHz／2720 ms |
| 阿里云 FunASR 云端 VAD | 修复后通过 | 云端 `sentence_end=true` 触发 finish-task，收到 task-finished 后提交唯一最终结果；WebSocket 自动/实时多轮、24 kHz 输入、MQTT/UDP 自动多轮均通过 |
| 阿里云 FunASR 手动模式 | 通过 | 客户端 listen.stop 后完成真实识别、LLM、TTS，35 帧 Opus，16 kHz／2100 ms；该结果不计为云端 VAD 通过 |
| 豆包流式 ASR | 鉴权／资源权限阻断 | 真实 WebSocket 握手返回 HTTP 403：`[resource_id=volc.bigasr.sauc.duration] requested resource not granted`；无法继续验证 VAD |
| 讯飞 | 未完成实测 | 未在已查询的历史会话和部署配置中找到可用的 ASR 凭据 |
| 腾讯云 | 未完成实测 | 未找到 SecretId/SecretKey，当前主程序也没有腾讯 ASR 适配器 |

本轮 Qwen Realtime 使用已有部署中的 `qwen-audio-3.1-realtime-plus` 与 `longanqian_v3.1` 音色。
FunASR、豆包使用已有 ASR 配置；没有通过控制台开通或购买新资源。既有部署服务和数据库未修改。

## FunASR 修复与复测

云端最终识别：`重点呢想谈三个问题，首先呢就是这一轮全球金融动荡的表现。`

直接调用 FunASR WebSocket，持续发送音频和尾部静音，在发送 `finish-task` 前收到 `sentence_end=true`。
此前经 Lite 主程序进行自动监听会超时：适配层将 `result-generated` 统一标为中间结果，未处理句尾事件。
现已增加 `auto_end` 和 `max_sentence_silence`，在自动结束时使用云端 VAD 断句，并等待任务收尾后提交最终结果。
发送和接收协程均退出后才允许下轮使用连接，避免上一轮的取消或超时关闭下一轮连接。
重复句尾、任务收尾期间的迟到结果和心跳不会重复触发回复；空最终结果保留明确原因。

Windows amd64 Lite 的真实 FunASR → qwen-plus → Qwen Audio TTS 复测结果：

| 场景 | 轮数 | 结果 | 每轮可解码、非静音下行 Opus 帧数 |
| --- | ---: | --- | --- |
| WebSocket 自动，16 kHz | 2 | 通过，无 listen.stop | 35、35 |
| WebSocket 自动，24 kHz | 1 | 通过，无 listen.stop | 40 |
| WebSocket 实时监听，16 kHz | 2 | 通过，无 listen.stop | 35、95 |
| MQTT/UDP 自动，16 kHz | 2 | 通过，无 listen.stop | 47、40 |
| WebSocket 手动，16 kHz | 1 | 通过，由 listen.stop 收尾 | 56 |

共 5 个场景、8 轮通过，完整运行约 94.95 秒。每轮均检查 STT、回复文本、播放结束及下行音频。
这里的实时监听使用 ASR/LLM/TTS 链路；上表的 Qwen Realtime 为另一条实时语音桥接链路。
另外补测了真实播放中再次说话：在第一段非静音 TTS 正在播放时直接上传第二段语音，
未发送 `abort`、`listen.stop` 或第二次 `listen.start`。
约 476.8 ms 后，ASR 首字回调触发旧 TTS 停止（早于第二次最终 STT）；
随后完成第二次识别、新回复及播放结束，收到 298 帧可解码、非静音 Opus。
该次完整用例约 37.10 秒；476.8 ms 是单次功能观测，不代表延迟基准。
本轮没有测试并发负载或 ARM 设备。

配置文件 `asr.aliyun_funasr` 或控制台的阿里云 FunASR ASR 配置中开启：

```yaml
auto_end: true
max_sentence_silence: 1300
```

`max_sentence_silence` 以毫秒为单位，范围 200–6000；未提供时沿用云端默认值 1300。
旧配置的 `auto_end` 默认仍为 false；Lite 自动/实时监听必须开启该选项。
控制台已提供“自动结束”和“断句静音时间”设置。
参数语义见[阿里云客户端事件文档](https://docs.modelstudio.console.alibabacloud.com/zh/model-studio/fun-asr-client-events)。

## 复现入口

`TestCloudVADLive` 与 `TestCloudVADFunASRUpstream` 仅在 `e2e aliyun_live` 标签下编译，普通 CI 不发起真实云调用。
凭据通过仓库外的 `CLOUD_VAD_CONFIG_FILE` JSON 文件提供，结构为：

```json
{
  "Profiles": [
    { "Name": "服务名称", "Provider": "提供者名称", "Config": {}, "Realtime": false, "Mode": "auto", "Transport": "websocket", "SampleRate": 16000, "Turns": 2, "Interrupt": false }
  ],
  "BaselineASR": {},
  "LLM": {},
  "TTS": {}
}
```

`Config` 为相应提供者的实际配置；`Realtime=true` 走实时语音桥接，`Mode=manual` 仅用于手动链路对照。
`Transport=mqtt_udp` 测试 MQTT/UDP，其余值使用 WebSocket；`SampleRate` 和 `Turns` 默认分别为 16000、1。
`Interrupt=true` 且 `Mode=realtime`、`Realtime=false` 时运行播放中语音打断及恢复用例，替代普通多轮测试。
该用例使用固定较长回复，LLM 的 `max_tokens` 应至少设为 350；同时检查主程序 ASR 首字打断日志，避免将自然播放结束计为打断。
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
