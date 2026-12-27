# 语音输入（语音转文字）规格

> 状态：**已落地（2026-12-05），2026-12-27 升级为边录边转的实时听写**。
> 桌面端可用；Web 与手机端未接入。
> 交互形态是「实时文字直接写进输入框正文」的听写式输入；后端只接远程
> OpenAI 兼容 `POST /audio/transcriptions`，用客户端滚动切片模拟实时。

## 1. 产品形态

配置了语音模型后，输入框底部工具栏在「模型胶囊」与「发送键」之间出现一个
圆形麦克风按钮；没配置时**整个按钮不渲染**（不是禁用态）。

| 状态 | 按钮表现 | 点击行为 |
| --- | --- | --- |
| idle | 淡色实心圆 + 麦克风图标 | 开始录音 |
| starting / transcribing | 转圈图标 | 取消（关麦 / 中断请求） |
| recording | 浅蓝胶囊：10 根随音量起伏的竖条 + 停止方块，右侧独立 X 取消按钮 | 停止方块=结束并定稿；X=取消并删除已识别文字 |
| failed | 回到 idle，图标悬停显示上次失败原因 | 重新开始 |

**实时文字直接写进输入框正文**：说话过程中识别结果不断刷新到光标处，
已定稿前缀保持正文色，还在变的临时尾部用次要色（`TextTertiary`）显示，让用户
一眼看出「这段还会被最终结果替换」。停止后把临时文字替换为最终定稿文本，
**不自动发送**：语音识别总有错字，用户需要在发送前过一眼。

交互细节：

- 首个识别结果插到**录音开始时的光标位置**（说话早于打字时不错位）；之后每次
  结果整体替换这段「语音文字」，不追加。
- 录音中用户开始打字/粘贴/输入法上屏 → 停止实时改写，进入收尾；最终结果只替换
  仍完整的语音文字段，用户已编辑的内容保留、光标不抢。
- 录音中按 **Escape**：取消并删除已写入的临时语音文字。
- 录音中按 **Enter / 发送**：先等最终定稿写回输入框，再按当时内容发送。
- 快捷键 **Mod+Shift+D**（`toggleVoiceInput`，可在设置页改绑）：空闲开始、录音中结束。
- 切换会话：保留当前临时文字，只取消未完成的转写。

## 2. 配置链路

三层，缺一不可：

1. **模型设置**（`设置 → 模型设置 → 某个供应商 → 编辑模型`）
   勾选「语音识别模型（仅用于录音转文字，不在聊天菜单显示）」，
   保存为 `ModelSpec.Kind = "transcription"`。
   与「嵌入模型」互斥——两者都会让模型从聊天菜单消失，同时勾选没有意义。
2. **语音设置**（`设置 → 语音`）
   - 麦克风：设备下拉（`inputDeviceId`，空=跟随系统默认）+「测试麦克风 /
     停止测试」。测试只测输入电平、不保存录音；测试中整宽显示提示与
     实时电平条（0..1，rms*4 截断）。关闭设置页、切换分区、再次点测试
     都会释放设备；换设备立即写盘并重开测试。
   - 供应商（复用 `ProviderConfig.BaseURL/APIKey`）
   - 语音模型（`AutoComplete`：列出该供应商里 `kind=transcription` 的模型，
     也可直接手填；网关的 `/models` 常常不返回语音模型，手填是唯一路径）
   - 「获取模型列表」：拉远端 `/models`，识别 `type/kind` 声明为
     transcription/transcribe/stt/speech-to-text 的模型并写入目录；
     一个都没识别到时提示「请手填模型名」（不是静默无变化）
   - 识别语言（默认自动；中文环境可选「中文（普通话）」）
   - 提示词（可选，喂专有名词）
   - 「测试并保存」先用 0.5 秒静音探活，成功才写盘；「关闭语音输入」清空配置。
**模型列表的类型筛选**：供应商详情页顶部有「全部 / 对话 / 嵌入 / 语音」
分段标签（各带计数）。选「语音」只看语音模型，空态给出「到设置 → 语音
手填模型名」的指引；切换供应商时复位为「全部」。

3. **配置文件** `~/.cofellow/config.json` 的 `voice` 段：
   ```json
   {
     "voice": {
       "providerId": "openai",
       "model": "whisper-1",
       "language": "zh",
       "prompt": ""
     }
   }
   ```
   `model` 为空即未启用。`baseUrl`/`apiKey` 留空时按 `providerId` 取。

**为什么模型用途与语言配置分在两处**：用途是模型自身的属性（和「支持视觉」
同一层级），放在模型弹窗；语言与提示词是语音功能的偏好，放在语音页。
Cherry Studio 把两者都放在 Voice 设置页，但它是本地模型、没有供应商概念。

## 3. 采集（internal/voice）

设备访问交给 [`github.com/ciranda-dev/kolo-audio`](https://pkg.go.dev/github.com/ciranda-dev/kolo-audio)
（v0.1.0，纯 Go、无 CGO、无需安装任何音频库）。`internal/voice/recorder.go`
在它外面包一层，保持与 mygo `audio.Recorder` 相同的形状：

```go
rec := voice.NewRecorder(16000, 1)
err := rec.Start()               // 打开默认输入
pcm, rate, ch, err := rec.Stop() // 交错 float32 帧
```

- 平台：Linux 走 PulseAudio 协议（PipeWire 同样服务），失败回退 ALSA 内核接口；
  Windows 走 WASAPI；macOS 走 CoreAudio。amd64/arm64 全覆盖，**`CGO_ENABLED=0`**。
- macOS 首次使用先 `RequestAccess` 弹系统授权（60 秒兜底）；应用包需要
  `NSMicrophoneUsageDescription`，否则系统会直接杀掉进程。
- 手机等其余平台：`Start` 返回 `voice.ErrUnsupported`，界面不显示麦克风按钮
  （避免给出按了必失败的入口）。无设备/权限被拒分别返回 `ErrNoDevice` /
  `ErrPermission`，界面给出不同提示。
- 每次读 20 ms；`Stop` 先取消 ctx 叫醒阻塞中的读，后端挂死时 2 秒后关闭设备
  并返回 `errStopTimeout`（已读到的帧仍返回）。
- kolo-audio 目前是 v0.1.0 实验版（API 可能变化），所以只在 `recorder.go` 一处
  引用它；换库或换回上游 mygo 只需改这一个文件。


## 4. 传输与实时切片

`internal/voice`：

- `EncodeWAV`：交错 float32 → 16-bit PCM WAV（对称量化，±1 削波）。
  选 16 位而不是 float WAV，是因为部分中转只认 16 位。
- `Client.Transcribe`：`POST {baseURL}/audio/transcriptions`，multipart
  `model` / `language` / `prompt` / `response_format=json` / `file`。
- `Client.TranscribeStream`：同上但带 `stream=true`，解析 SSE 的
  `transcription.text.delta`（逐词回调）与 `transcription.done`（全量快照）。
  端点忽略 `stream` 直接返回 JSON 时自动退回一次性结果，调用方无需探测。
- `Client.Probe`：用静音探活；端点返回空文本（`ErrorEmpty`）即视为连通。
- `Error` 分型 `ErrorNetwork` / `ErrorHTTP` / `ErrorDecode` / `ErrorEmpty`，
  401/404/429 各自给可执行的提示，而不是回显原始 JSON。

**实时听写引擎 `LiveSession`（`internal/voice/live.go`）**：把连续 PCM 变成
「已定稿前缀 + 临时尾部」的文本快照，不依赖 WebSocket：

- 每次请求的起点都是当前 `pos`（上次定稿位置），返回的是这段未提交语音的
  **全量快照**，整体替换 `tail` 即可，天然无需重叠文本去重。
- 同时最多一个请求在飞（单 worker），旧结果永远不会覆盖新结果。
- 尾部窗口请求带 `stream=true`：支持 SSE 的模型逐词回调，不支持的退回 JSON。
- 连续静音超过 `CommitSilence`（默认 650ms）或尾部超过 `MaxTail`（默认 12s）
  时把该段定稿为 `committed`；`committed` 末尾（最多 200 rune）作为下一段的
  `prompt` 传给端点，保持专有名词与标点风格连贯。
- 尾部重转写间隔 `Interval`（默认 1.6s）。实测本机 Magpie + voxtral 的
  3~5s 切片往返约 0.8~1.8s，够跟手。

> 为什么不用 OpenAI Realtime / Mistral `/realtime` WebSocket：多数 OpenAI 兼容
> 网关只在 multipart `POST /audio/transcriptions` 上提供转写，WebSocket 路径
> 常返回 404（2026-12-27 实测 Magpie 的 `/v1/realtime` 对转写模型 404）。
> 滚动切片是当前网关下唯一能落地的实时方案。

## 5. 边界与已知限制

- **设备是全局的**：切换会话或新建任务会调用 `abortVoiceLocked` 收掉麦克风与
  进行中的请求（保留已写入的临时文字）。用户看不到录音指示时麦克风绝不能继续开着。
- **一次只录一条**：没有按住说话；实时稿由客户端滚动切片模拟，不是服务端流式。
- **Web / 手机端未接入**：`webapi` 还没有转写接口，手机端也因此没有入口。
- **TTS 未做**：只做识别，见 `config.VoiceConfig` 注释。
  2026-12-05 实测 Magpie 网关 `/v1/audio/speech` 不挂载任何 TTS 模型
  （`openai/tts-1` / `gpt-4o-mini-tts` / `elevenlabs/...` 全部 404），
  `/v1/models` 也不列 TTS 模型；要做 TTS 需先有一个真正可用的端点。
- macOS/Windows 采集未实现，需要时在 `audio/capture_other.go` 旁按平台补文件。
