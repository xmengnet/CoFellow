# CoFellow Mobile (React Native)

手机端客户端，Expo + React Native，**不依赖 mygo**，也不在手机上跑 Go。

服务端复用桌面已有的 HTTP + SSE API（见 `internal/webapi`），契约说明在
`docs/status/mobile-rn-2026-11-29.md`。

## 环境

- Node ≥ 20（本机 26）
- JDK 21（**不能用 27**：AGP 不支持；`scripts/build-android.sh` 会显式指定）
- Android SDK（`~/Android/Sdk`，platform 35/36）

## 开发

```bash
pnpm install
pnpm start            # Metro，连真机/模拟器
pnpm test             # vitest：契约解析与链接解析
pnpm typecheck
```

## 出包

```bash
./scripts/build-android.sh          # debug
./scripts/build-android.sh release  # release（未配签名时用 debug key）
```

也可以从仓库根走 Makefile（透传 VARIANT/ABI 给上面的脚本）：

```bash
make mobile-rn                        # release 双架构（arm64-v8a + x86_64）
make mobile-rn MOBILE_ABI=arm64-v8a   # 只打真机架构，APK 更小
make mobile-rn MOBILE_VARIANT=debug   # debug 包
```

产物在 `android/app/build/outputs/apk/`，同时会拷贝一份到 `mobile/dist/`
（文件名带日期与 ABI 后缀，`dist/` 在 `.gitignore` 里）。
`android/` 由 `expo prebuild` 生成，**不入库**——改原生配置请改 `app.json`，
别直接改生成物。

## 结构

```
app/                 # expo-router 路由（配对/列表/聊天/设置）
src/api/             # 契约层：types / link / client
src/store/           # zustand
src/ui/              # 主题与基础组件
src/storage/         # SecureStore（capability 走 Keystore）
```
