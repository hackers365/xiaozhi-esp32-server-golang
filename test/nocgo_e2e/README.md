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

默认从当前源码构建主程序；也可以测试已打包的无 CGO 产物。
`NOCGO_E2E_SERVER` 支持绝对路径或相对仓库根目录的路径：

```sh
CGO_ENABLED=0 NOCGO_E2E_SERVER=dist/linux-amd64/xiaozhi-server-linux-amd64-nocgo/xiaozhi_server \
  go test -mod=readonly -tags e2e -count=1 -timeout=5m -v ./test/nocgo_e2e
```

PowerShell 示例：

```powershell
$env:CGO_ENABLED = '0'
$env:NOCGO_E2E_SERVER = 'dist/windows-amd64/xiaozhi-server-windows-amd64-nocgo/xiaozhi_server.exe'
go test -mod=readonly -tags e2e -count=1 -timeout=5m -v ./test/nocgo_e2e
```

测试会复制产物到临时目录，并为配置、数据库、日志和端口创建独立环境；测试后关闭进程。
`e2e` build tag 将进程测试与普通单元测试分开。
CI 在 Linux amd64、Windows amd64、macOS amd64/arm64 的原生 runner 上运行打包产物测试；Linux/Windows arm64 仅交叉构建。

真实云服务调用和 ESP32 实机联调仍需配置有效服务凭据及设备后另外执行，不能由上述模拟协议测试替代。
