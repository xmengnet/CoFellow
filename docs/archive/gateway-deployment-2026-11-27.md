# 网关部署指南（cofellow-gateway.your-domain.example）

> 日期：2026-11-27 ｜ 目标：把 `cofellow-gateway` 跑在你的服务器上，
> 手机经它访问家里的桌面 CoFellow。
>
> 前置：已读 [实施计划](remote-control-implementation-plan-2026-11-27.md) §3 与 §8。

---

## 0. 一句话说明

网关是**零状态**的：它不存 capability、不存会话、不存任何业务数据。
桌面连上来时用 `register` 帧把能力表推给它，桌面断开它的索引就空了。
所以**重启网关不会有任何副作用**，也不需要备份任何文件。

---

## 1. 服务器准备工作

### 1.1 方式 A：用预打包的 deb / Arch 包（推荐）

```bash
# 在开发机上出包（不需要服务器环境）
./scripts/package-gateway.sh
# → dist/gateway/cofellow-gateway_<ver>_amd64.deb
# → dist/gateway/cofellow-gateway-<ver>-1-x86_64.pkg.tar.zst

# 传到服务器后安装
sudo dpkg -i cofellow-gateway_0.1.0_amd64.deb          # Debian/Ubuntu
sudo pacman -U cofellow-gateway-0.1.0-1-x86_64.pkg.tar.zst  # Arch

# 安装后按提示填写凭据（包不会自动生成，因为只有桌面能产生它）
sudo cp /etc/cofellow/agent-secret.env.example /etc/cofellow/agent-secret.env
sudo chmod 600 /etc/cofellow/agent-secret.env
```

包内已包含：二进制、systemd 单元、凭据模板、安装提示脚本。

### 1.2 方式 B：手动编译安装

网关是纯 Go、无 CGO，任何架构都能编：

```bash
cd ~/.zcode/worktrees/0a27/CoFellow
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build \
  -ldflags "-X 'liyp.cc/cofellow/internal/buildinfo.GatewayURL=wss://cofellow-gateway.your-domain.example/agent'" \
  -o cofellow-gateway ./cmd/gateway
sudo install -m 0755 cofellow-gateway /usr/local/bin/
```

或者直接在服务器上编译（需要 Go 1.22+，因为用了 `ServeMux` 的路径通配符）：

```bash
git clone <repo> && cd CoFellow
CGO_ENABLED=0 go build -o /usr/local/bin/cofellow-gateway ./cmd/gateway
```

产物约 6.7 MB（`-s -w` 后），静态可部署。

### 1.2 不需要凭据

网关**不持有任何预置凭据**，安装完直接启动即可。

这是刻意的设计：capability 串本身（256 位随机）就是唯一凭据，
网关只按它路由。任何桌面都可以连上来并声明自己的 capability。

> 早期版本曾要求「全网关一个 `agentSecret`」，那是错的——它把网关钉死成
> 只能服务一台桌面。详细论证见 `internal/gateway/auth.go` 的注释。

---

## 2. systemd 服务

安装包已自带该单元（`/usr/lib/systemd/system/cofellow-gateway.service`），无需手写。
内容要点：`DynamicUser=yes`、`ProtectSystem=strict`、`CapabilityBoundingSet=`（不需要任何特权）、
只监听 `127.0.0.1:5745`。

```bash
sudo systemctl daemon-reload
sudo systemctl enable --now cofellow-gateway
sudo systemctl status cofellow-gateway
curl -s http://127.0.0.1:5745/healthz
# → {"ok":true,"agents":0,"devices":0,"capabilities":0}
```

> `agents:0` 是正常的——桌面还没连上来。桌面连上后会变成 `1`、`2`……
> **多台桌面可以同时连**，`agents` 是当前在线的桌面数。

---

## 3. Nginx 配置

### 3.1 证书

```bash
sudo certbot --nginx -d cofellow-gateway.your-domain.example
```

### 3.2 站点配置

`/etc/nginx/sites-available/cofellow-gateway`：

```nginx
upstream cofellow_gw {
    server 127.0.0.1:5745;
    keepalive 32;
}

# WebSocket 升级所需的头（Nginx 不会自动处理）
map $http_upgrade $connection_upgrade {
    default upgrade;
    ''      close;
}

# ⚠️ 日志脱敏：capability 在路径里，默认 access log 会把它写进磁盘
map $request_uri $cof_loggable {
    "~^/c/"  "/c/[redacted]";
    default  $request_uri;
}

server {
    listen 443 ssl;
    listen [::]:443 ssl;
    http2 on;
    server_name cofellow-gateway.your-domain.example;

    ssl_certificate     /etc/letsencrypt/live/cofellow-gateway.your-domain.example/fullchain.pem;
    ssl_certificate_key /etc/letsencrypt/live/cofellow-gateway.your-domain.example/privkey.pem;
    include /etc/letsencrypt/options-ssl-nginx.conf;
    ssl_dhparam /etc/letsencrypt/ssl-dhparams.pem;

    # 跨域请求别把完整路径带到 Referer 里
    add_header Referrer-Policy same-origin always;

    access_log /var/log/nginx/cofellow-access.log combined;
    # 若用自定义 log_format，把 $request 换成 $cof_loggable：
    # log_format cof '$remote_addr - $remote_user [$time_local] "$cof_loggable" ...';
    # 下面这行是更彻底的做法：/c/ 完全不记日志
    location /c/ {
        access_log off;
    }

    proxy_http_version 1.1;
    proxy_set_header Host              $host;
    proxy_set_header X-Real-IP         $remote_addr;
    proxy_set_header X-Forwarded-For   $proxy_add_x_forwarded_for;
    proxy_set_header X-Forwarded-Proto $scheme;
    proxy_set_header Upgrade           $http_upgrade;
    proxy_set_header Connection        $connection_upgrade;

    # SSE 必须关缓冲，否则手机上看不到流式输出
    proxy_buffering off;
    proxy_cache off;
    # WS 与 SSE 都是长连接，超时放宽到 1 小时（网关自己做心跳）
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;

    location /healthz {
        proxy_pass http://cofellow_gw;
        access_log off;
    }

    # 桌面控制/数据连接
    location /agent {
        proxy_pass http://cofellow_gw;
    }

    # 手机侧（静态页 + REST + SSE）
    location /c/ {
        proxy_pass http://cofellow_gw;
    }

    # 其它路径一律拒绝：网关只服务以上端点
    location / {
        return 404;
    }
}
```

```bash
sudo ln -s /etc/nginx/sites-available/cofellow-gateway /etc/nginx/sites-enabled/
sudo nginx -t && sudo systemctl reload nginx
```

### 3.3 验证日志确实脱敏

**这一步不能跳过。** capability 泄露 = 桌面完全控制权。

```bash
# 故意打一次带 capability 的请求
curl -s -o /dev/null "https://cofellow-gateway.your-domain.example/c/TESTTESTTESTTESTTESTTESTTESTTESTTESTTESTTES/api/health"

# 然后查日志：不应该出现 TESTTESTTESTTEST...
sudo grep -r "TESTTESTTESTTEST" /var/log/nginx/ || echo "✅ 已脱敏"
```

如果日志里出现了串，说明 `location /c/` 的 `access_log off` 没生效
（可能被上层 server 块的 `access_log` 覆盖），改用 §3.2 的 `map` 方案。

---

## 4. 桌面侧

桌面机器上（**先启动桌面，再让网关拿到 secret**）：

```bash
# 首次：生成凭据并连网关
cofellow-remote \
  -workspace /home/you/your-repo \
  -gateway wss://cofellow-gateway.your-domain.example/agent
```

它会打印：

```
📱 设备 dev_xxxxxxxx (未命名)
   配对链接: https://cofellow-gateway.your-domain.example/c/<capability>/
```

**把这个配对链接转成二维码**，手机扫码即用（或直接把链接粘到手机上）。

> R1.6 会把这套东西搬进桌面 GUI 的设置页（含二维码渲染与设备管理）。
> 在此之前，`cmd/remote` 是最省事的验证方式。

### 4.1 桌面侧的注意事项

| 事项 | 说明 |
|---|---|
| **不要与桌面 GUI 同时运行** | 两者都持有 `agent.Runtime`，同时写 `~/.cofellow` 会 last-write-wins。R1.6 完成后这个限制消失（GUI 内嵌会复用同一份 Runtime） |
| 关掉桌面 = 手机断线 | 网关会发 `disconnected`；桌面重开后自己重连 |
| 换网络/换 IP | 无需操作：桌面是**出站**连网关，NAT 后面也能连 |
| 轮换 capability | `remote.json` 改 `generation` 不够，必须重新 register。R1.6 的 GUI 会做；现在可删掉设备重加 |
| 桌面离线时手机访问 | 网关索引为空 → 404（不是 502），手机侧应提示「桌面未连接」 |

---

## 5. 故障排查

| 症状 | 检查 |
|---|---|
| `agents` 一直是 0 | 桌面没连上：检查 `remote.json` 的 `gateway` 地址、网络可达性、网关日志（`journalctl -u cofellow-gateway`） |
| `agents` 是 2 但你只有 1 台桌面 | 桌面进程重启过而旧连接未被网关回收（通常 1 分钟内自动清理）。也可 `systemctl restart cofellow-gateway` |
| 404 on `/c/<cap>/` | capability 不正确、桌面未连、或桌面已轮换（旧串失效） |
| 手机看不到流式输出 | Nginx `proxy_buffering` 没关；或网关侧 `WriteTimeout` 非 0 |
| SSE 几分钟后断 | Nginx `proxy_read_timeout` 太短（应 3600s） |
| 网页加载但 API 全 502 | 桌面内嵌 web 没起来。看 `cofellow-remote` 是否启动成功、`endpoint.json` 的端口 |
| `endpoint.json` 过期 | 那是本地发现文件，网关不用它；残留无害 |

调试时打开网关日志：

```bash
sudo journalctl -u cofellow-gateway -f
```

网关照例只打三类日志：`agent registered`、`agent frame` 错误、`agent sent unexpected frame`。
**不会**打印 capability 或请求路径——这是刻意的。

---

## 6. 安全边界（部署时必须理解）

| 项 | 现状 | 说明 |
|---|---|---|
| **TLS** | Nginx 终止 | 网关自己**不**加密；`127.0.0.1:5745` 只能本机访问 |
| **网关能看到明文** | 是 | 与 paseo 的零知识 relay 不同。你的服务器可信，这是换取简单性的代价 |
| **capability = 完全控制权** | 是 | 泄露等同把桌面交出去。只存手机 Keychain、不进浏览器历史 |
| **桌面可自由注册** | 是 | 网关不预置凭据。陌生桌面声明自己编的 capability 只能收到发往那个串的请求，而那串没有手机持有——自限，不需要额外鉴权 |
| **日志** | `/c/` 关闭或脱敏 | 上线前必须实际验证（§3.3） |
| **限流** | 无 | 网关不做限流。若担心滥用，在 Nginx 加 `limit_req` |
| **审计** | 无 | 网关不记录谁在何时访问了什么。需要审计时在 Nginx 层记（但会与脱敏冲突） |

> 如果将来要开放给他人用，必须补 E2EE（参考 paseo 的 Noise NK 实现）。
> 现在这版假设「网关运营商 = 用户本人」。

---

## 7. 更新与回滚

```bash
# 更新
sudo systemctl stop cofellow-gateway
CGO_ENABLED=0 go build -o /usr/local/bin/cofellow-gateway ./cmd/gateway
sudo systemctl start cofellow-gateway
# 桌面会自动重连（重连退避 1s→30s），不需要手动干预

# 回滚：把旧二进制换回去即可。网关无状态，不存在数据迁移。
```

**网关升级永远不会破坏手机连接**——桌面会重连并重新 register，
手机侧的重连由 App 自己处理（见 R3）。
