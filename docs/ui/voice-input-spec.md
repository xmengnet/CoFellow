# 语音输入（语音转文字）规格

> 状态：**已落地（2026-12-05）**。桌面端可用；Web 与手机端未接入。
> 交互形态参考 Cherry Studio 的 Composer Dictation，后端选择与它不同：
> Cherry Studio 只接本地 ASR 模型，CoFellow 只接远程 OpenAI 兼容端点。

## 1. 产品形态

配置了语音模型后，输入框底部工具栏在「模型胶囊」与「发送键」之间出现一个
圆形麦克风按钮；没配置时**整个按钮不渲染**（不是禁用态）。

| 状态 | 按钮表现 | 点击行为 |
| --- | --- | --- |
| idle | 幽灵麦克风图标 | 开始录音 |
| starting / transcribing | 转圈图标 | 取消（关麦 / 中断请求） |
| recording | 红色胶囊：脉冲方块 + `m:ss` 计时 | 结束录音并转写 |
| failed | 回到 idle，图标悬停显示上次失败原因 | 重新开始 |

转写结果**插入输入框光标末尾**并把焦点交还输入框，不自动发送：
语音识别总有错字，用户需要在发送前过一眼。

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


## 4. 传输

`internal/voice`：

- `EncodeWAV`：交错 float32 → 16-bit PCM WAV（对称量化，±1 削波）。
  选 16 位而不是 float WAV，是因为部分中转只认 16 位。
- `Client.Transcribe`：`POST {baseURL}/audio/transcriptions`，multipart
  `model` / `language` / `prompt` / `response_format=json` / `file`。
- `Client.Probe`：用静音探活；端点返回空文本（`ErrorEmpty`）即视为连通。
- `Error` 分型 `ErrorNetwork` / `ErrorHTTP` / `ErrorDecode` / `ErrorEmpty`，
  401/404/429 各自给可执行的提示，而不是回显原始 JSON。

## 5. 边界与已知限制

- **设备是全局的**：切换会话或新建任务会调用 `abortVoiceLocked` 收掉麦克风与
  进行中的请求。用户看不到录音指示时麦克风绝不能继续开着。
- **一次只录一条**：没有按住说话、没有流式增量稿（端点一次返回整段）。
- **Web / 手机端未接入**：`webapi` 还没有转写接口，手机端也因此没有入口。
- **TTS 未做**：只做识别，见 `config.VoiceConfig` 注释。
  2026-12-05 实测 Magpie 网关 `/v1/audio/speech` 不挂载任何 TTS 模型
  （`openai/tts-1` / `gpt-4o-mini-tts` / `elevenlabs/...` 全部 404），
  `/v1/models` 也不列 TTS 模型；要做 TTS 需先有一个真正可用的端点。
- macOS/Windows 采集未实现，需要时在 `audio/capture_other.go` 旁按平台补文件。
