# NetFlow

NetFlow 是一个用于游戏联机与服务外放的内网穿透系统，采用三端架构：

- **center**：中心调度与管理 API
- **node**：部署在公网服务器的入口节点
- **client**：用户侧隧道申请端

> 历史代码快照已保留在 `legacy_snapshot/2026-05-02/`。

## MVP 能力

- 节点注册（带 token）
- 隧道创建与列表查询（中心端内存注册表）
- 可插拔传输层接口 `pkg/transport.Transport`
- 内置 TCP 传输插件 `pkg/transport/tcp`
- node 进程填写服务端地址后会自动注册，并周期性心跳重注册
- node 会自动从 center 拉取分配给本节点的隧道并动态启动监听
- node 进程可直接将公网端口流量转发到指定目标地址

## 快速开始

### 1) 启动 center

```bash
go run ./cmd/center
```

可用环境变量：
- `CENTER_ADDR`（默认 `:18000`）
- `NETFLOW_ADMIN_TOKEN`（默认 `change-me`）

### 2) 启动 node

```bash
go run ./cmd/node \
  --center http://127.0.0.1:18000 \
  --node-id node-1 \
  --node-addr 127.0.0.1 \
  --token change-me \
  --listen :19000 \
  --target 127.0.0.1:8080
```

### 3) 由 client 发现 node（含延迟）

```bash
go run ./cmd/client --mode discover --center http://127.0.0.1:18000
```

### 4) 由 client 自动选点并申请隧道

```bash
go run ./cmd/client \
  --center http://127.0.0.1:18000 \
  --client-id c1 \
  --protocol tcp \
  --target 127.0.0.1:8080 \
  --external-port 0 \
  --mode create
```

## 下一阶段

- 增加 QUIC / HTTPS tunnel 传输插件
- 将中心注册表改为持久化存储（PostgreSQL / Redis）
- 增加客户端与节点双向鉴权、租户隔离与 ACL
- 增加 Web 控制台与观测指标
