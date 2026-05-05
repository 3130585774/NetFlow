# NetFlow

NetFlow 是一个用于游戏联机与服务外放的内网穿透系统，采用三端架构：

- **center**：中心调度 API，并托管 React 客户/管理 Web 控制台
- **node**：部署在公网服务器的入口节点
- **client**：用户侧隧道申请端

> 历史代码快照已保留在 `legacy_snapshot/2026-05-02/`。

## MVP 能力

- 节点注册（带 token）
- 隧道创建与列表查询（中心端内存注册表）
- 可插拔传输层接口 `pkg/transport.Transport`
- 内置 TCP 传输插件 `pkg/transport/tcp`
- node 进程填写服务端地址后会自动注册，并周期性心跳重注册
- node 会自动从 center 拉取分配给本节点的隧道并动态启动公网监听
- node 保留一个固定 TCP 入口用于 client 测速和隧道连接，穿透流量不经过 center
- client 创建隧道后保持运行，将 node 转发来的流量接入本地目标地址
- PostgreSQL 持久化、管理员/客户账号、API token、tunnel secret
- 管理员可为 node 配置展示域名、端口池、客户配额、限速和有效期
- node 侧按隧道限速并按分钟上报流量统计
- client 默认提供 Bubble Tea TUI，也保留命令行模式
- client TUI/命令行支持中英文 i18n，默认按系统语言自动选择
- center 采用前后端分离架构，后端提供 JSON API，React 前端提供客户控制台和管理员控制台
- 支持 TCP 和 UDP 隧道，client 可在 TUI 或 `--protocol tcp|udp` 中选择
- 支持卡密制试运营：管理员批量生成卡密，用户自助注册后兑换套餐
- 套餐可绑定可用区域，client 只展示用户套餐允许区域内的 node

## 快速开始

### 1) 启动 center

```bash
go run ./cmd/center
```

center 默认读取当前目录的 `config.yaml`。需要使用其它配置文件时：

```bash
go run ./cmd/center --config /path/to/config.yaml
```

关键配置：

```yaml
center:
  addr: ":18000"
  admin_token: "change-me"
  admin_user: "admin"
  admin_password: "admin"
  port_start: 20000
  port_end: 30000

database:
  host: "172.21.0.37"
  port: "5433"
  user: "housevhub"
  password: "housevhub"
  name: "housevhub"
  sslmode: "disable"

node:
  center: "http://127.0.0.1:18000"
  node_id: "node-1"
  node_addr: "127.0.0.1:19100"
  public_domain: ""
  region: "default"
  tunnel_listen: ":19100"
  port_start: 20000
  port_end: 30000
  token: "change-me"

security:
  reject_default_secrets: false
```

Web 与 API 在同一端口，浏览器打开 `http://127.0.0.1:18000/` 会进入登录页。登录后管理员进入 `/admin/`，客户进入 `/app/`。
生产环境建议将 `security.reject_default_secrets` 改为 `true`，并修改 `admin_token`、管理员密码、node token 和数据库密码，否则进程会拒绝启动。
生产运行前先构建 React 前端：

```bash
npm --prefix web install
npm --prefix web run build
```

center 固定从项目内 `web/dist` 托管前端，发行包已包含该目录。构建产物分为 `web/dist/public`、`web/dist/customer` 和 `web/dist/admin`：未登录用户只能访问登录页和 `/public/*`，直接请求 `/app/assets/*` 或 `/admin/assets/*` 会返回 404。

前端开发时可以单独启动 Vite，API 会代理到本地 center：

```bash
npm --prefix web run dev
```

然后打开 Vite 输出的地址，例如 `http://127.0.0.1:5173/`。

### 2) 启动 node

```bash
go run ./cmd/node
```

node 默认读取 `config.yaml` 的 `node` 段。`node_addr` 是 client 可连接的 node 隧道入口地址，用于延迟探测和 client 到 node 的数据通道。公网用户访问的业务端口由 center 在 node 端口池内分配。`public_domain` 只用于展示和访问地址替换，例如 `node.example.com:20000`。
`region` 用于套餐区域限制；用户只能看到自己套餐允许区域的节点。

### 3) 管理员生成卡密

默认会创建 `default` 区域和 `trial` 套餐。先登录获取 token：

```bash
TOKEN=$(curl -s http://127.0.0.1:18000/api/auth/login \
  -H 'Content-Type: application/json' \
  -d '{"username":"admin","password":"admin"}' | sed -n 's/.*"token":"\([^"]*\)".*/\1/p')
```

批量生成卡密：

```bash
curl http://127.0.0.1:18000/api/admin/cards/batch \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"plan_id":"trial","count":10}'
```

也可以创建套餐和区域：

```bash
curl http://127.0.0.1:18000/api/admin/regions \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"region_id":"cn-east","name":"华东"}'

curl http://127.0.0.1:18000/api/admin/plans \
  -H "Authorization: Bearer $TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"plan_id":"basic-cn","name":"基础套餐","days":30,"tunnel_limit":3,"monthly_traffic_max":10737418240,"default_rate_limit":0,"regions":["cn-east"]}'
```

### 4) 用户注册并兑换卡密

```bash
go run ./cmd/client --mode register \
  --center http://127.0.0.1:18000 \
  --username alice \
  --password secret
```

```bash
go run ./cmd/client --mode redeem \
  --center http://127.0.0.1:18000 \
  --username alice \
  --password secret \
  --card YOUR-CARD-CODE
```

### 5) 由 client 发现 node（含延迟）

```bash
go run ./cmd/client --mode discover --center http://127.0.0.1:18000 --username alice --password secret --lang auto
```

### 6) 使用 client TUI

```bash
go run ./cmd/client --center http://127.0.0.1:18000
```

TUI 会引导登录、测速、选择节点、创建隧道并保持 relay 运行。`--lang auto` 会按系统语言选择中文或英文，也可以显式传 `--lang zh` 或 `--lang en`。
登录后 TUI 会进入主菜单，创建隧道、兑换卡密、刷新数据可以连续操作。创建成功的隧道会在后台保持本地 relay，界面会回到主菜单继续使用；按 `x` 可停止当前客户端启动的本地 relay。创建隧道时协议不需要手填，在协议行用左右键或空格切换 `TCP/UDP`。

### 7) 由 client 命令行自动选点并申请隧道

```bash
go run ./cmd/client \
  --center http://127.0.0.1:18000 \
  --username alice \
  --password secret \
  --client-id c1 \
  --protocol tcp \
  --target 127.0.0.1:8080 \
  --external-port 0 \
  --mode create \
  --pool 4
```

创建成功后 client 不会退出。外部用户访问 `node_addr:allocated_port` 时，node 会把连接转给 client，再由 client 连接本机 `--target`。
如果要转发 UDP 服务，将 `--protocol udp` 并把 `--target` 指向本地 UDP 服务地址即可。

## 下一阶段

- 增加 QUIC / HTTPS tunnel 传输插件
- 引入 Redis 做 node 心跳、在线状态和短周期指标缓存
- 增加客户端与节点双向鉴权、租户隔离与 ACL
- 增加支付回调、订单系统和更完整的观测指标

## 生产化安全能力

- 密码使用 bcrypt 存储；旧 SHA-256 密码会在用户下次成功登录时自动升级。
- 用户 API 通过 bearer token 或 `nf_token` cookie 鉴权，支持 `/api/auth/logout` 撤销当前会话。
- node 拉取隧道和上报流量必须携带 node token，避免绕过 center 调度。
- 管理员可以禁用用户、禁用节点、关闭隧道，并在 Web 后台查看审计日志。
- `GET /healthz` 用于进程存活检查，`GET /readyz` 会检查数据库连接。
