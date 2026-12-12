# 无 CGO 端到端测试

启动独立的 `CGO_ENABLED=0` 主程序进程，通过实际网络连接验证音频及管理接口。
不需要云服务密钥，外部 Manager 协议、ASR、LLM 和 TTS 使用本地协议模拟服务。
上行使用合成音调，ASR 返回固定文本，TTS 返回 24 kHz PCM WAV；不会验证语音识别准确率或真实云服务兼容性。

覆盖内容：

- WebSocket：16 kHz 手动/自动连续三轮，24 kHz 自动两轮，48 kHz 自动一轮，16 kHz 实时两轮。
- MQTT/UDP：实际 OTA 凭据、内置 MQTT Broker、AES-CTR UDP 音频；16 kHz 手动/自动和 24 kHz 自动各两轮。
- 完整音频路径：上行纯 Go Opus 编码、主程序解码、ASR WebSocket、OpenAI SSE、流式 WAV 解码/重采样、下行 Opus 编码和客户端解码。
- 每轮检查 STT、TTS 句子、播放结束、音频非零和至少 700 ms 的回放长度，按 hello 协商采样率解码。
- TTS 播放中 abort：检查停止消息、上游 HTTP 请求取消，以及同连接继续对话。
- 无云端断句时自动监听被拒绝，随后手动监听可恢复。
- 主程序向 Manager 上报 `X-Cgo-Enabled: false`。
- 实际内嵌 Manager、JWT 鉴权、能力查询、VAD/声纹写入限制、SQLite 迁移及云端 ASR 配置创建/读取。
- 指定打包产物时，另外检查内嵌控制台首页可访问；此处不包含浏览器交互测试。

从仓库根目录执行，Go 需在 PATH 中：

```sh
CGO_ENABLED=0 go test -mod=readonly -tags e2e -count=1 -timeout=5m -v ./test/nocgo_e2e
```

默认从当前源码构建主程序；也可以测试已打包的 Lite（无 CGO）产物。以下打包产物示例假定构建时指定 `VERSION=v1.0.0`。
`NOCGO_E2E_SERVER` 支持绝对路径或相对仓库根目录的路径：

```sh
CGO_ENABLED=0 NOCGO_E2E_SERVER=dist/linux-amd64/xiaozhi_server-linux-amd64-v1.0.0-lite/xiaozhi_server \
  go test -mod=readonly -tags e2e -count=1 -timeout=5m -v ./test/nocgo_e2e
```

PowerShell 示例：

```powershell
$env:CGO_ENABLED = '0'
$env:NOCGO_E2E_SERVER = 'dist/windows-amd64/xiaozhi_server-windows-amd64-v1.0.0-lite/xiaozhi_server.exe'
go test -mod=readonly -tags e2e -count=1 -timeout=5m -v ./test/nocgo_e2e
```

测试会复制产物到临时目录，并为配置、数据库、日志和端口创建独立环境；测试后关闭进程。
`e2e` build tag 将进程测试与普通单元测试分开。
CI 在 Linux amd64、Windows amd64、macOS amd64/arm64 的原生 runner 上运行打包产物测试；Linux/Windows arm64 仅交叉构建。

真实云服务调用和 ESP32 实机联调仍需配置有效服务凭据及设备后另外执行，不能由上述模拟协议测试替代。

## 真实阿里云测试入口

Windows amd64、Linux amd64 的真实服务验证结果见 [ALIYUN_RESULTS.md](ALIYUN_RESULTS.md)。
其他已配置服务的云端判停探测、失败原因及阻塞项见 [CLOUD_VAD_RESULTS.md](CLOUD_VAD_RESULTS.md)。

单独启用 `aliyun_live` tag 后，`TestAliyunLive` 使用真实百炼 ASR、LLM 和 TTS；设备配置与控制面仍由本地服务提供。
输入为仓库自带的约 5 秒中文语音样本，覆盖 WebSocket 手动/自动/实时、24 kHz 输入和 MQTT/UDP，共 8 轮对话。
检查真实识别文本、回复文字、播放结束以及下行 Opus 可解码且非静音；可将返回语音保存为 WAV。
该入口需要有效凭据，会产生真实 API 调用费用，普通 CI 不启用。

```powershell
$env:CGO_ENABLED = '0'
$env:DASHSCOPE_API_KEY_FILE = 'C:/path/to/bailian-key.txt' # 纯文本 Key 文件，勿放入仓库
$env:ALIYUN_REGION = 'beijing' # 或 singapore，必须与 Key 一致
$env:ALIYUN_E2E_OUTPUT_DIR = 'C:/path/to/test-audio'
go test -mod=readonly -tags 'e2e aliyun_live' -run '^TestAliyunLive$' -count=1 -timeout=10m -v ./test/nocgo_e2e
```

也可直接使用 `DASHSCOPE_API_KEY`。控制台提供工作空间专属地址时，设置 `DASHSCOPE_BASE_URL` 为官方 HTTPS OpenAI 兼容 API 基础地址（含 `/compatible-mode/v1`）。
模型可通过 `ALIYUN_ASR_MODEL`、`ALIYUN_LLM_MODEL`、`ALIYUN_TTS_MODEL`、`ALIYUN_TTS_VOICE` 覆盖；默认分别为 `qwen3-asr-flash-realtime`、`qwen-plus`、`qwen3-tts-flash`、`Cherry`。
指定 `NOCGO_E2E_SERVER` 可测试已有无 CGO 产物；否则从当前源码构建。自定义输入 WAV 使用绝对路径 `ALIYUN_E2E_WAV`，要求单声道 PCM16、长度不超过 15 秒。

输出中的 `upload_end_to_first_audio` 以所有上行音频（含尾部静音）发送完毕为零点。
自动/实时模式可在上传结束前收到回复音频，因此该值可能为负，不能直接当作云服务响应延迟或性能基准。
实时模式会等待继续发言取消旧回复后的最终播放结束，不把中间的 `tts.stop` 当作测试结束。
