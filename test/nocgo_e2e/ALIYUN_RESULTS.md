# 真实阿里云验证记录

Windows amd64 与 168 服务器的 Linux amd64 均使用 `CGO_ENABLED=0` 构建的主程序完成测试。
每个平台 6 个场景、8 轮完整对话，共 16 轮通过。测试期间现有部署服务保持运行。

## 调用链与服务

模拟设备发送真实中文语音样本 → 纯 Go Opus 编码 → 主程序解码 → 阿里云 ASR → 阿里云 LLM → 阿里云 TTS → 主程序重采样/Opus 编码 → 客户端解码并保存 WAV。

| 项目 | 配置 |
| --- | --- |
| 地域 | 北京 |
| ASR | `qwen3-asr-flash-realtime`，真实 WebSocket |
| LLM | `qwen-plus`，真实流式文本接口 |
| TTS | `qwen-audio-3.0-tts-flash`，真实流式 HTTP |
| 音色 | `qwen-audio-3.0-tts-flash-longcanzhuyue` |
| 输入 | 仓库 `asr_server/test/asr/test_wavs/zh.wav`，16 kHz、单声道 PCM16，约 5.15 秒 |
| 下行 | hello 协商的 16 kHz Opus，客户端全部解码并保存为 PCM WAV |
| 控制面 | 本地提供设备配置、激活和 Manager 协议；ASR/LLM/TTS 均直连阿里云，未调用模拟云端接口 |

## 场景结果

| 场景 | 每个平台轮数 | Windows amd64 | Linux amd64 |
| --- | ---: | --- | --- |
| WebSocket 手动，16 kHz | 2 | 通过 | 通过 |
| WebSocket 自动，16 kHz | 2 | 通过 | 通过 |
| WebSocket 自动，24 kHz | 1 | 通过 | 通过 |
| WebSocket 实时，16 kHz | 1 | 通过 | 通过 |
| MQTT/UDP 手动，16 kHz | 1 | 通过 | 通过 |
| MQTT/UDP 自动，16 kHz | 1 | 通过 | 通过 |

每轮都检查非空 STT、回复文本、TTS 播放结束、全部下行 Opus 帧可解码以及音频非静音。
修复后 Windows 完整运行约 69.93 秒，Linux 约 67.75 秒；这些是包含音频实时上传及播放等待的功能测试耗时，不是性能基准。

手动模式转写样例：`重点呢想谈三个问题，首先呢就是这一轮全球金融动荡的表现。`
自动模式按自然停顿分句；实时模式观察到继续发言取消旧回复，随后收到后续转写和最终语音。

## 实测修复与回归

Linux 首轮测试发现 Qwen ASR 资源池复用了已经 `session.finished` 的 WebSocket，后续识别被云端以 `1007` 关闭。
现在每轮识别创建新连接，并在 `session.finished` 或服务错误后关闭旧连接，保留 ASR 提供者对象的池化。
此收尾方式符合[阿里云 WebSocket 接入指南](https://help.aliyun.com/zh/model-studio/qwen-asr-realtime-interaction-process)：收到 `session.finished` 后客户端应主动断开连接。

新增 `TestStreamingRecognizeRedialsAfterFinishedSession`：保持模拟云端旧连接打开，拒绝在已结束会话上再次识别。
通过 Go overlay 对旧实现运行该用例可复现第二轮 `1007`；修复后通过，并加入 `make test cgo_enable=0/1` 的测试范围。
`make test cgo_enable=0` 和原有模拟协议端到端测试也通过。

同时移除两处包含完整 ASR 配置的日志；真实测试失败日志会脱敏 Key。
测试凭据来自已有部署配置，未写入仓库；隔离远端测试目录和本地临时凭据在测试后清理。

本记录验证真实云服务与无 CGO 主程序的功能链路。设备仍使用测试客户端，尚未验证 ESP32 实机，也不代表语音识别准确率、主观音质或并发负载基准。

运行方法与环境变量见 [README.md](README.md)。
