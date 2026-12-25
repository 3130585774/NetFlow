# NetFlow 使用指南

NetFlow 是一个面向游戏联机与本地服务外放的高性能三端内网穿透系统：

```text
                    ┌──────────────────────────────────────────┐
                    │         center (控制面 + Web 控制台)       │
                    │  PostgreSQL(持久化) · Redis(心跳/实时指标)  │
                    └───────▲──────────────────────────▲───────┘
             注册/心跳/拉隧道 │                          │ 登录/选点/建隧道
                    ┌───────┴────────┐         ┌───────┴───────┐
  公网用户 ──TCP/UDP─▶│  node (公网入口) │◀─TCP/──▶│ client (内网) │──▶ 本地服务
                    │  ACL · 令牌桶   │ HTTPS/  │ TUI / CLI /   │  (如 127.0.0.1:25565)
                    │  UDP 会话复用   │  QUIC   │  client.yaml  │
                    └────────────────┘ (双向鉴权) └───────────────┘
```

- **控制面与数据面分离**：穿透业务流量不经 `center`，直连 `公网用户 <-> node <-> client <-> 本地服务`；`node ↔ center` 通过 SSE + Redis Pub/Sub 实时推送同步，隧道与 ACL 变更毫秒级生效。
- **多传输插件与流多路复用**：`client <-> node` 支持 `tcp`（`yamux` 多路复用）、`https`（TLS + HTTP `CONNECT` + `yamux` 多路复用）、`quic`（原生多路复用低延迟）。
- **企业级安全与运营**：HMAC-SHA256 双向鉴权、同源 `HttpOnly` Cookie + CSRF 防护、Redis 分布式认证限流、多租户隔离、CIDR/目标 ACL、卡密与订单系统（签名 Webhook）、`slog` 结构化 JSON 日志与 Prometheus 观测指标。

---

## 目录

1. [环境要求](#1-环境要求)
2. [5 分钟快速体验（Docker 集群）](#2-5-分钟快速体验docker-集群)
3. [Docker 一键部署 Node 与 Center（推荐生产）](#3-docker-一键部署-node-与-center推荐生产)
4. [手动部署指南（Center + Node）](#4-手动部署指南center--node)
5. [Web 控制台使用](#5-web-控制台使用)
6. [客户端使用指南（TUI / CLI / 多隧道守护）](#6-客户端使用指南tui--cli--多隧道守护)
7. [管理员常用运营操作（套餐 / 卡密 / 租户 / ACL / 订单）](#7-管理员常用运营操作套餐--卡密--租户--acl--订单)
8. [支付回调 Webhook 接入](#8-支付回调-webhook-接入)
9. [监控与观测指标](#9-监控与观测指标)
10. [开发、测试与打包](#10-开发测试与打包)
11. [常见问题排查](#11-常见问题排查)

---

## 1. 环境要求

- **Go**：1.26+
- **Node.js / npm**：Node 20+（仅构建前端时需要）
- **PostgreSQL**：14+（Center 必选）
- **Redis**：7+（Center 可选，生产强烈推荐；关闭或故障时自动降级到进程内缓存 + PostgreSQL）
- **Docker & Docker Compose**：仅运行一键测试集群时需要

---

## 2. 5 分钟快速体验（Docker 集群）

仓库已内置完整的 Docker Compose 集群（`PostgreSQL 17` + `Redis 8` + `center` + `node-1`[TCP/HTTPS/QUIC] + `node-2`[VIP 租户专属]）：

```bash
# 1. 构建前端（首次运行需要）
npm --prefix web install && npm --prefix web run build

# 2. 编译 Linux 二进制并启动 5 容器集群
make cluster-up

# 3. 跑一遍全链路集成测试（含真实 Postgres/Redis、TCP/HTTPS/QUIC、UDP 会话、ACL、支付回调）
make cluster-test
```

集群启动后可直接访问：

| 服务 | 地址 | 说明 |
|---|---|---|
| Web 控制台 / API | `http://127.0.0.1:18080/` | 默认管理员：`admin` / `cluster-admin-password` |
| Center Prometheus | `http://127.0.0.1:18080/metrics` | 控制面监控指标 |
| Node-1 Prometheus | `http://127.0.0.1:19101/metrics` | 节点数据面监控指标 |
| Node-1 入口 | TCP `19100` / HTTPS `19443` / QUIC `19444/udp` | 业务端口池 `20000-20010` |

用完清理容器与数据卷：

```bash
make cluster-down
```

---

## 3. Docker 一键部署 Node 与 Center（推荐生产）

所有组件均提供极简 `scratch` 静态镜像（`netflow-node` ~12 MB、`netflow-center` ~17 MB、`netflow-client` ~9 MB），**全部配置支持 `NETFLOW_*` 环境变量，无需在节点机器手写 `config.yaml`**。

### 3.0 一句话交互式脚本安装（兼容 Ubuntu / Debian / CentOS / Rocky / AlmaLinux）

脚本 [scripts/install.sh](scripts/install.sh) 会自动检测并按需安装 Docker（海外/国内阿里云源自适应）、探测公网 IP、按引导生成 `0600` 权限环境配置、可选自动放行本机防火墙并拉起服务：

```bash
# 推荐：零参数启动交互式菜单与分步配置向导（支持安装/重配 Center & Node、升级、状态、日志、卸载、登录私有仓库）
curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash
```

也完全保留非交互自动化参数（适合批量发机 / Ansible / Cloud-Init）：

```bash
# 非交互一句话安装 Center（自动拉起 Center + PostgreSQL 17 + Redis 8，并随机生成强密码及打印节点接入命令）
curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- center \
  --port 18000 --auto-firewall

# 非交互一句话安装 Node（支持 TCP + HTTPS + QUIC 同时监听，使用 host 网络零 NAT 损耗）
curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- node \
  --center https://center.example.com \
  --id node-sh-1 \
  --token YOUR_NODE_TOKEN \
  --region cn-east \
  --enable-https --enable-quic --auto-firewall

# 日常运维（更新 / 查看状态 / 查看日志 / 卸载）
curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- update node
curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- status center
curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- uninstall node --purge
```

> 若镜像仓库设为私有，交互模式下在拉取失败时会自动引导 `docker login` 并重试；非交互模式可先 `docker login` 或追加 `--acr-user <用户名> --acr-pass <密码>`。

### 3.1 构建与推送多架构镜像（linux/amd64 + linux/arm64）

```bash
# 构建当前架构本地镜像
make docker-images

# 一键交叉构建并推送 linux/amd64 + linux/arm64 双架构镜像到镜像仓库
make docker-push
# 或指定版本标签：
make docker-push DOCKER_TAG=v2

# 导出离线压缩包（无镜像仓库时 scp 到 VPS 执行 `docker load`）
make docker-save DOCKER_ARCH=amd64 DOCKER_TAG=v2
```

也可直接用根目录独立多阶段 `Dockerfile` 构建（适合 CI / Docker Hub）：

```bash
docker build --target node   -t netflow/node:latest .
docker build --target center -t netflow/center:latest .
docker build --target client -t netflow/client:latest .
```

### 3.2 一条命令在公网 Linux VPS 上部署 Node

> Linux VPS 强烈推荐使用 `--network host`，避免映射大段端口池（如 `20000-30000`）带来的 Docker NAT 性能损耗，并完整保留公网访客真实源 IP 供 ACL 过滤。

```bash
docker run -d --name netflow-node --restart unless-stopped --network host \
  -e NETFLOW_NODE_CENTER="https://center.example.com" \
  -e NETFLOW_NODE_ID="node-hk-1" \
  -e NETFLOW_NODE_ADDR="1.2.3.4:19100" \
  -e NETFLOW_NODE_PUBLIC_DOMAIN="hk1.example.com" \
  -e NETFLOW_NODE_REGION="hk" \
  -e NETFLOW_NODE_HTTPS_LISTEN=":19443" \
  -e NETFLOW_NODE_HTTPS_ADDR="hk1.example.com:19443" \
  -e NETFLOW_NODE_QUIC_LISTEN=":19444" \
  -e NETFLOW_NODE_QUIC_ADDR="hk1.example.com:19444" \
  -e NETFLOW_NODE_PORT_START="20000" \
  -e NETFLOW_NODE_PORT_END="30000" \
  -e NETFLOW_NODE_METRICS_LISTEN="127.0.0.1:19101" \
  -e NETFLOW_NODE_TOKEN="your-prod-node-token" \
  -e NETFLOW_REJECT_DEFAULT_SECRETS="true" \
  crpi-bifis2sv3509lxlt.cn-shanghai.personal.cr.aliyuncs.com/mcaxe/netflow-node:latest
```

或使用 Docker Compose 模板管理节点：

```bash
cp docker/node.env.example docker/node.env
# 编辑 docker/node.env 填入节点 IP、区域、端口池和 Token
docker compose -f docker/docker-compose.node.yml --env-file docker/node.env up -d
```

如需为 HTTPS/QUIC 挂载正式 TLS 证书，追加 `-v /etc/letsencrypt/live/hk1.example.com:/certs:ro -e NETFLOW_NODE_TLS_CERT=/certs/fullchain.pem -e NETFLOW_NODE_TLS_KEY=/certs/privkey.pem`。

### 3.3 一键部署 Center（Center + PostgreSQL + Redis）

```bash
NETFLOW_ADMIN_PASSWORD="your-admin-password" \
NETFLOW_ADMIN_TOKEN="your-prod-node-token" \
NETFLOW_DB_PASSWORD="your-db-password" \
NETFLOW_PAYMENT_WEBHOOK_SECRET="your-webhook-secret" \
NETFLOW_PAYMENT_CALLBACK_BASE_URL="https://center.example.com" \
docker compose -f docker/docker-compose.center.yml up -d
```

### 3.4 Node 常用环境变量速查

| 环境变量 | 默认值 | 说明 |
|---|---|---|
| `NETFLOW_NODE_CENTER` | `http://127.0.0.1:18000` | Center 控制面地址 |
| `NETFLOW_NODE_ID` | `node-1` | 节点唯一 ID |
| `NETFLOW_NODE_ADDR` | `127.0.0.1:19100` | Client 可直连的节点公网入口 `IP:端口` |
| `NETFLOW_NODE_PUBLIC_DOMAIN` | 空 | 展示给用户的访问域名（可选） |
| `NETFLOW_NODE_REGION` | `default` | 节点所属区域 |
| `NETFLOW_NODE_TENANT_ID` | 空 | 留空为公共共享节点；填写则为指定租户专属节点 |
| `NETFLOW_NODE_TRANSPORT` | `tcp` | 主传输插件：`tcp` / `https` / `quic` |
| `NETFLOW_NODE_TUNNEL_LISTEN` | `:19100` | 主传输监听地址 |
| `NETFLOW_NODE_HTTPS_LISTEN` / `_ADDR` | 空 | 额外同时开启 HTTPS 隧道监听与通告地址 |
| `NETFLOW_NODE_QUIC_LISTEN` / `_ADDR` | 空 | 额外同时开启 QUIC 隧道监听（UDP）与通告地址 |
| `NETFLOW_NODE_TLS_CERT` / `_KEY` | 空 | TLS 证书与私钥路径（留空自动生成开发自签名证书） |
| `NETFLOW_NODE_PORT_START` / `_END` | `20000` / `30000` | 公网业务端口池范围 |
| `NETFLOW_NODE_METRICS_LISTEN` | 空 | Node Prometheus 指标监听地址（如 `127.0.0.1:19101`） |
| `NETFLOW_NODE_TOKEN` | `change-me` | 节点鉴权密钥（须与 Center `admin_token` 一致） |
| `NETFLOW_REJECT_DEFAULT_SECRETS` | `false` | 设为 `true` 时禁止使用默认弱密钥启动 |

---

## 4. 手动部署指南（Center + Node）

### 4.1 构建前端与二进制

```bash
# 构建 React 前端到 web/dist（包含 public / customer / admin 三个隔离产物）
npm --prefix web install
npm --prefix web run build

# 编译三端可执行文件（或直接 make package 生成多平台发行包）
go build -o netflow-center ./cmd/center
go build -o netflow-node ./cmd/node
go build -o netflow-client ./cmd/client
```

### 4.2 编写 `config.yaml`

Center 启动时自动建表并初始化默认租户 `default`、默认区域 `default`、默认套餐 `trial` 与管理员账号。

```yaml
center:
  addr: ":18000"                  # HTTP API 与 Web 控制台监听地址
  admin_token: "replace-node-tok" # Node 注册鉴权密钥（与 node.token 一致）
  admin_user: "admin"             # 初始管理员用户名
  admin_password: "replace-pwd"   # 初始管理员密码
  port_start: 20000               # 默认公网业务端口池起点
  port_end: 30000                 # 默认公网业务端口池终点
  metrics_token: ""               # 可选：为 /metrics 开启 Bearer Token 校验

database:
  # 也可直接填写完整 dsn: "postgres://user:pass@host:5432/netflow?sslmode=disable"
  host: "127.0.0.1"
  port: "5432"
  user: "netflow"
  password: "replace-db-pwd"
  name: "netflow"
  sslmode: "disable"
  connect_timeout: "5"

redis:
  enabled: true                   # 推荐开启；false 时自动降级为内存缓存
  addr: "127.0.0.1:6379"
  password: ""
  db: 0
  key_prefix: "netflow:"
  node_ttl_seconds: 35            # 节点心跳在线 TTL
  metrics_ttl_seconds: 300        # 短周期实时指标保留时间

payment:
  webhook_secret: "replace-whsec" # 支付回调 HMAC-SHA256 验签密钥
  callback_base_url: "https://console.example.com"
  order_ttl_minutes: 30

node:
  center: "https://console.example.com"
  node_id: "node-cn-1"
  node_addr: "1.2.3.4:19100"      # Client 可直连的公网 IP/域名 + 主入口端口
  public_domain: "cn1.example.com"# 可选：给最终用户展示的公网连接域名
  region: "cn-east"               # 所属区域（与套餐可用区域匹配）
  tenant_id: ""                   # 留空=公共共享节点；填租户ID=该租户专属节点
  transport: "tcp"                # 主传输插件：tcp | https | quic
  tunnel_listen: ":19100"         # 主传输监听端口
  https_listen: ":19443"          # 可选：额外同时监听 HTTPS 隧道入口
  https_addr: "cn1.example.com:19443"
  quic_listen: ":19444"           # 可选：额外同时监听 QUIC 隧道入口（UDP）
  quic_addr: "cn1.example.com:19444"
  tls_cert: "/etc/netflow/fullchain.pem" # HTTPS/QUIC 证书（留空自动生成开发自签名证书）
  tls_key: "/etc/netflow/privkey.pem"
  metrics_listen: "127.0.0.1:19101"      # 可选：Node Prometheus 指标地址
  port_start: 20000
  port_end: 30000
  token: "replace-node-tok"       # 必须与 center.admin_token 一致

security:
  reject_default_secrets: true    # 生产环境设为 true，防止使用默认弱口令启动
```

### 4.3 启动 Center 与 Node

```bash
# 在中心服务器启动 center（确保同目录下存在 web/dist）
./netflow-center --config /etc/netflow/config.yaml

# 在公网入口服务器启动 node
./netflow-node --config /etc/netflow/node.yaml
```

**公网 Node 防火墙放行清单：**
- `tunnel_listen`（如 `19100/tcp`）
- 如开启 HTTPS：`https_listen`（如 `19443/tcp`）
- 如开启 QUIC：`quic_listen`（如 `19444/udp`）
- 业务端口池：`port_start`–`port_end`（同时放行 TCP 与 UDP）
- `metrics_listen` 建议仅监听 `127.0.0.1` 或内网 IP

---

## 5. Web 控制台使用

浏览器访问 Center 地址（默认 `http://127.0.0.1:18000/`）：

- **登录 / 自助注册**：`/` 或 `/login`
  - 管理员登录后自动跳转到 `/admin/`
  - 客户登录后自动跳转到 `/app/`
  - 未登录访问 `/app/assets/*` 或 `/admin/assets/*` 会直接返回 `404`
- **客户控制台（`/app/`）**：
  - **我的服务**：查看当前套餐、可用区域、到期时间，快速兑换卡密和创建隧道
  - **套餐与订单**：浏览可选套餐与价格、下单、取消待付订单、查看账单流水
  - **可用节点**：查看套餐允许区域内的在线节点、支持的传输协议（TCP/HTTPS/QUIC）、实时连接数，支持**一键复制 CLI 接入命令**
  - **我的隧道**：一键复制公网访问地址、查看 Rx/Tx 流量、直接关闭运行中的隧道
  - **访问控制（ACL）**：配置来源 CIDR 白/黑名单和目标地址限制
- **管理控制台（`/admin/`）**：
  - **观测总览**：Redis 健康状态、在线节点、活跃隧道、已付营收、实时节点短周期指标（右上角支持 **10s 自动刷新开关**）
  - **租户隔离 / 客户 / 套餐 / 订单账单 / 卡密 / 节点 / 隧道 / ACL / 审计**：全量表格均支持关键词实时筛选；批量生成卡密支持**一键复制整批或全部未使用卡密**

---

## 6. 客户端使用指南（TUI / CLI / 多隧道守护）

### 6.1 交互式 TUI（推荐日常个人使用）

```bash
./netflow-client --center http://127.0.0.1:18000 --lang auto
```

- 首次登录成功后会自动将凭证以 `0600` 权限保存到 `~/.netflow/session.json`，下次打开自动恢复会话（菜单中选“切换账号”可清除）。
- 常用按键：
  - `↑` / `↓` 或 `j` / `k`：移动菜单或节点选择
  - `Tab` / `Shift+Tab`：切换表单输入项
  - `←` / `→` 或 `空格`：切换协议（`TCP`/`UDP`）与传输插件（`AUTO`/`TCP`/`HTTPS`/`QUIC`）
  - `c`：快速创建隧道，`r`：刷新节点并并发测速，`x`：停止所有本地转发，`Esc`：返回/退出
- 主界面右侧每秒刷新展示每条活动隧道的实时连接数、待命池数量和收发字节数。

### 6.2 多隧道声明式守护模式（推荐常驻 / 开机自启）

一次拉起并维护多条 TCP / UDP 隧道（例如同时映射 Minecraft Java + Bedrock + Web），按 `Ctrl+C` 或收到 `SIGTERM` 时自动关闭远端隧道释放端口。

编写 `client.yaml`：

```yaml
center: "http://127.0.0.1:18000"
client_id: "home-server"
transport: "auto"          # auto | tcp | https | quic
tls_ca: ""                 # 自建 CA 时填写 CA 证书路径
tls_insecure: false        # 节点使用自签名证书时设为 true
pool: 4                    # 每条隧道最小预热待命连接数
max_pool: 32               # 每条隧道最大并发连接数
tunnels:
  - name: "minecraft-java"
    protocol: "tcp"
    target: "127.0.0.1:25565"
    external_port: 0       # 0 表示由节点自动分配端口
  - name: "minecraft-bedrock"
    protocol: "udp"
    transport: "quic"      # 可按隧道单独指定传输方式
    target: "127.0.0.1:19132"
  - name: "local-web"
    protocol: "tcp"
    target: "127.0.0.1:8080"
```

通过环境变量注入账号（避免密码出现在 `ps` 进程列表中）并启动：

```bash
export NETFLOW_USERNAME="alice"
export NETFLOW_PASSWORD="secret"
./netflow-client --mode run --config client.yaml
```

支持的环境变量：`NETFLOW_CENTER`、`NETFLOW_TOKEN`、`NETFLOW_USERNAME`、`NETFLOW_PASSWORD`、`NETFLOW_TRANSPORT`。

### 6.3 常用 CLI 子命令

```bash
# 1) 注册客户账号
./netflow-client --mode register --center http://127.0.0.1:18000 --username alice --password secret

# 2) 兑换卡密激活套餐
./netflow-client --mode redeem --center http://127.0.0.1:18000 --username alice --password secret --card CARD-CODE

# 3) 发现可用节点并并发测速
./netflow-client --mode discover --center http://127.0.0.1:18000 --transport auto

# 4) 单条隧道快速创建（自动选择延迟最低节点，保持前台运行）
./netflow-client --mode create --center http://127.0.0.1:18000 \
  --protocol tcp --transport quic --tls-insecure \
  --target 127.0.0.1:8080 --external-port 0 --pool 4

# 5) 查看当前账号配额与隧道列表（复用已保存会话免填密码）
./netflow-client --mode status --center http://127.0.0.1:18000

# 6) 手动关闭指定隧道
./netflow-client --mode close --center http://127.0.0.1:18000 --tunnel-id tun_xxxxxxxx
```

---

## 7. 管理员常用运营操作（套餐 / 卡密 / 租户 / ACL / 订单）

除直接在管理后台 `/admin/` 点击操作外，也可通过 JSON API 自动化调用。先获取管理员 Token：

```bash
ADMIN_TOKEN=$(curl -s http://127.0.0.1:18000/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"admin"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
```

### 创建区域与定价套餐

```bash
curl -X POST http://127.0.0.1:18000/api/admin/regions \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"region_id":"cn-east","name":"华东"}'

curl -X POST http://127.0.0.1:18000/api/admin/plans \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{
    "plan_id": "pro-cn",
    "name": "华东专业版",
    "days": 30,
    "tunnel_limit": 5,
    "monthly_traffic_max": 53687091200,
    "default_rate_limit": 10485760,
    "price_cents": 2990,
    "currency": "CNY",
    "regions": ["cn-east"]
  }'
```

### 批量生成卡密

```bash
curl -X POST http://127.0.0.1:18000/api/admin/cards/batch \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"plan_id":"pro-cn","count":10}'
```

### 创建专属租户（配合 `node.tenant_id` 实现物理节点隔离）

```bash
curl -X POST http://127.0.0.1:18000/api/admin/tenants \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"tenant_id":"team-a","name":"Team A","status":"active"}'
```

### 配置 ACL 访问控制规则

- **仅允许公司出口 IP 访问某条隧道**（配置 `allow` 规则后自动进入白名单模式）：

```bash
curl -X POST http://127.0.0.1:18000/api/acl/rules \
  -H "Authorization: Bearer $USER_TOKEN" -H 'Content-Type: application/json' \
  -d '{"tunnel_id":"tun_xxx","action":"allow","cidr":"203.0.113.10/32","protocol":"tcp","priority":10,"note":"office-ip"}'
```

- **禁止某租户穿透本地 22/3389 高危端口**（Center 创建隧道时直接拦截）：

```bash
curl -X POST http://127.0.0.1:18000/api/admin/acl/rules \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H 'Content-Type: application/json' \
  -d '{"tenant_id":"default","action":"deny","target_pattern":"*:22","protocol":"tcp","priority":1,"note":"block-ssh"}'
```

---

## 8. 支付回调 Webhook 接入

1. 客户创建订单：`POST /api/orders`，传入 `{"plan_id":"pro-cn","provider":"stripe"}`（支持 `mock` / `stripe` / `alipay` / `wechat`）。
2. 支付网关回调 Center：`POST /api/payments/webhook/{provider}`
   - 请求头 `X-NetFlow-Timestamp`：当前 Unix 秒级时间戳（允许 ±5 分钟时钟偏移）
   - 请求头 `X-NetFlow-Signature`：`HMAC-SHA256(payment.webhook_secret, "<timestamp>.<raw_body>")` 的小写十六进制（也兼容 `sha256=` 前缀）
   - 请求体 JSON：
     ```json
     {
       "event_id": "evt_20261223_001",
       "event_type": "payment.succeeded",
       "order_id": "ord_xxxxxxxx",
       "provider_trade_no": "ch_123456",
       "amount_cents": 2990,
       "currency": "CNY"
     }
     ```
   - `event_type` 支持 `payment.succeeded`、`payment.failed`、`payment.refunded`；同一 `event_id` 重复推送会严格幂等返回 `duplicate: true`，不会重复累加套餐天数。
3. 管理员也可在管理台“订单账单”页面或调用 `POST /api/admin/orders/{order_id}/mark-paid` 进行人工入账。

---

## 9. 监控与观测指标

- **探针端点**：
  - `GET /healthz`：进程存活检查
  - `GET /readyz`：PostgreSQL 连通性就绪检查
- **Center Prometheus 指标**（`GET /metrics`）：
  - `netflow_center_http_requests_total` / `netflow_center_http_request_duration_seconds`
  - `netflow_center_nodes_total{status}` / `netflow_center_tunnels_total{status}`
  - `netflow_center_reported_traffic_bytes_total{direction}`
  - `netflow_center_orders_total{status}` / `netflow_center_revenue_cents_total`
  - `netflow_center_payment_webhooks_total{provider,result}` / `netflow_center_redis_ops_total{op,result}`
- **结构化日志**（`pkg/logx`，基于 `log/slog`）：
  - 默认输出 JSON 格式（含 `component`、`request_id`、`node_id`、`duration_ms` 等字段），便于接入 Loki / ELK。
  - 可通过环境变量 `NETFLOW_LOG_FORMAT=text` 切换为可读文本模式，`NETFLOW_LOG_LEVEL=debug|info|warn|error` 调整日志级别。
- **Node Prometheus 指标**（配置 `node.metrics_listen` 后访问 `http://<addr>/metrics`）：
  - `netflow_node_active_tunnels` / `netflow_node_active_connections{tunnel_id,protocol}`
  - `netflow_node_standby_pool_size{tunnel_id}` / `netflow_node_traffic_bytes_total{tunnel_id,direction}`
  - `netflow_node_acl_denied_total{tunnel_id,protocol}` / `netflow_node_auth_failures_total{reason}`

---

## 10. 开发、测试与打包

```bash
# 全量单元测试 + 竞态检测
go test -race ./...

# 核心热路径性能基准测试（预编译 ACL / 令牌桶限速 / 缓冲池转发）
go test -bench=. -benchmem -run=^$ ./pkg/acl ./pkg/ratelimit ./pkg/relay

# 前端类型检查与开发热重载（自动代理 /api、/v1、/metrics 到 127.0.0.1:18000）
npm --prefix web run typecheck
npm --prefix web run dev

# 一键 Docker 集群全链路测试
make cluster-up && make cluster-test && make cluster-down

# 构建前端并交叉打包 Linux / Windows / macOS 发行压缩包（输出到 dist/packages/）
make package
```

---

## 11. 常见问题排查

- **QUIC / HTTPS 连接报证书错误**：
  - Node 未配置 `tls_cert`/`tls_key` 时会自动生成自签名证书；测试环境客户端可加 `--tls-insecure`，生产环境建议为 Node 配置正式证书或通过 `--tls-ca` 指定自建 CA。
- **客户看不到任何节点**：
  - 客户必须先兑换卡密或支付订单开通套餐；
  - 节点必须在线（30s 内有心跳且未禁用）、所属 `region` 在套餐允许区域内，且 `node.tenant_id` 为空或与客户 `tenant_id` 一致。
- **Redis 宕机或未部署会影响运行吗？**
  - 不会。Center 在 `redis.enabled: false` 或 Redis 临时不可达时自动降级到进程内 TTL 缓存与 PostgreSQL，管理台顶部会提示当前缓存状态。
- **游戏联机 UDP 卡顿或掉线**：
  - 建议在 Node 开启 `quic_listen`，客户端使用 `--protocol udp --transport quic`，系统会自动启用持久化 UDP 会话复用（60s 空闲回收），避免每次发包重新建连。
- **配置 `reject_default_secrets: true` 后启动失败**：
  - 检查并修改默认密钥：`center.admin_token`、`center.admin_password`、`node.token`、`database.password`、`payment.webhook_secret`。
