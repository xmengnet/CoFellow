#!/bin/sh
set -e

if command -v systemctl >/dev/null 2>&1; then
    systemctl daemon-reload >/dev/null 2>&1 || true
fi

cat <<'MSG'
────────────────────────────────────────────────────────
 CoFellow Gateway 已安装。启动方式：

   sudo systemctl enable --now cofellow-gateway
   curl -s http://127.0.0.1:5745/healthz
   # → {"ok":true,"agents":0,"devices":0,"capabilities":0}

 网关不需要任何凭据：capability 串本身就是唯一凭据，
 任何桌面都可以连上来声明它持有哪些 capability。

 桌面侧：在 CoFellow 桌面设置 → 基础设置 → 远程设备 里
 开启「允许手机连接」，即可看到配对二维码。

 对外访问请用 Nginx 终止 TLS 后转发到 127.0.0.1:5745
 （网关自身不加密；直接暴露会让 capability 明文传输）。
────────────────────────────────────────────────────────
MSG

exit 0
