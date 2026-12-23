#!/usr/bin/env bash
set -euo pipefail

# NetFlow one-line installer for Linux (Ubuntu / Debian / CentOS / Rocky / AlmaLinux / Fedora)
# Usage:
#   curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- node [options]
#   curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- center [options]

DEFAULT_REGISTRY="crpi-bifis2sv3509lxlt.cn-shanghai.personal.cr.aliyuncs.com/mcaxe"
DEFAULT_TAG="latest"
INSTALL_ROOT="/opt/netflow"
MIRROR="auto"
SKIP_DOCKER_INSTALL="false"
ACR_USER=""
ACR_PASS=""

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
CYAN='\033[0;36m'
BOLD='\033[1m'
NC='\033[0m'

log_info()  { printf "${CYAN}[NetFlow]${NC} %s\n" "$*"; }
log_ok()    { printf "${GREEN}[NetFlow]${NC} %s\n" "$*"; }
log_warn()  { printf "${YELLOW}[NetFlow]${NC} %s\n" "$*"; }
log_err()   { printf "${RED}[NetFlow ERROR]${NC} %s\n" "$*" >&2; }
die()       { log_err "$*"; exit 1; }

usage() {
  cat <<'EOF'
NetFlow 一键部署脚本（支持 Ubuntu / Debian / CentOS / Rocky / AlmaLinux / Fedora）

用法:
  install.sh node   [选项]       一键安装并启动 NetFlow Node（公网入口节点）
  install.sh center [选项]       一键安装并启动 NetFlow Center（控制面 + PostgreSQL + Redis）
  install.sh update <node|center>    拉取最新镜像并滚动更新
  install.sh status <node|center>    查看运行状态
  install.sh logs   <node|center>    查看实时日志
  install.sh uninstall <node|center> [--purge]  停止并卸载（--purge 同时删除配置与数据卷）

常用 Node 选项:
  --center URL              Center 地址（必填，如 https://center.example.com）
  --token TOKEN             Node 鉴权 Token（必填，与 Center admin_token 一致）
  --id ID                   节点 ID（默认: node-<hostname>）
  --addr IP:PORT            客户端可直连的公网入口（默认自动探测公网 IP:19100）
  --domain DOMAIN           展示给用户的公网域名（可选）
  --region REGION           节点区域（默认: default）
  --tenant TENANT_ID        租户 ID（留空=公共节点，填写=专属节点）
  --transport TYPE          主传输插件: tcp | https | quic（默认: tcp）
  --tunnel-listen ADDR      主传输监听地址（默认: :19100）
  --enable-https            同时开启 HTTPS 隧道监听（默认 :19443）
  --https-listen ADDR       自定义 HTTPS 监听地址（如 :19443）
  --https-addr HOST:PORT    自定义 HTTPS 通告地址
  --enable-quic             同时开启 QUIC 隧道监听（默认 :19444/udp）
  --quic-listen ADDR        自定义 QUIC 监听地址（如 :19444）
  --quic-addr HOST:PORT     自定义 QUIC 通告地址
  --tls-cert PATH           宿主机 TLS 证书文件路径（可选）
  --tls-key PATH            宿主机 TLS 私钥文件路径（可选）
  --port-start N            业务端口池起始（默认: 20000）
  --port-end N              业务端口池结束（默认: 30000）
  --metrics-listen ADDR     Prometheus 指标监听（默认: 127.0.0.1:19101）

常用 Center 选项:
  --port PORT               Web/API 监听端口（默认: 18000）
  --admin-user USER         管理员用户名（默认: admin）
  --admin-password PASS     管理员密码（不传则自动生成随机强密码）
  --node-token TOKEN        节点注册密钥（不传则自动生成随机强密钥）
  --db-password PASS        PostgreSQL 密码（不传则自动生成）
  --webhook-secret SECRET   支付回调验签密钥（不传则自动生成）
  --callback-url URL        支付回调基地址（默认: http://<公网IP>:<PORT>）
  --metrics-token TOKEN     /metrics 访问保护 Token（可选）

通用选项:
  --registry URL            镜像仓库前缀（默认: 阿里云 mcaxe 仓库）
  --tag TAG                 镜像标签（默认: latest）
  --image IMAGE             完整镜像名（覆盖 --registry/--tag）
  --dir PATH                安装目录（默认: /opt/netflow）
  --mirror auto|aliyun|official  安装 Docker 时的下载源（默认: auto）
  --acr-user USER           私有镜像仓库登录用户名（可选）
  --acr-pass PASS           私有镜像仓库登录密码（可选）
  --skip-docker-install     跳过自动安装 Docker
  -h, --help                显示帮助

一句话示例:
  # 部署 Node（自动探测公网 IP，开启 TCP + HTTPS + QUIC）
  curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- node \
    --center https://center.example.com --id node-1 --token YOUR_TOKEN --region cn-east --enable-https --enable-quic

  # 部署 Center（自动生成强密码并打印 Node 接入命令）
  curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- center --port 18000
EOF
}

need_root() {
  if [ "$(id -u)" -ne 0 ]; then
    if command -v sudo >/dev/null 2>&1; then
      SUDO="sudo"
    else
      die "请使用 root 用户或安装 sudo 后重试"
    fi
  else
    SUDO=""
  fi
}

rand_hex() {
  local bytes="${1:-16}"
  if command -v openssl >/dev/null 2>&1; then
    openssl rand -hex "$bytes"
  elif [ -r /dev/urandom ]; then
    od -An -N "$bytes" -tx1 /dev/urandom | tr -d ' \n'
  else
    date +%s%N | sha256sum | cut -c1-$((bytes * 2))
  fi
}

detect_public_ip() {
  local ip=""
  for url in "https://api.ipify.org" "https://ifconfig.me/ip" "https://ip.sb" "https://icanhazip.com"; do
    ip="$(curl -fsS --connect-timeout 3 --max-time 5 -4 "$url" 2>/dev/null | tr -d '[:space:]' || true)"
    if [[ "$ip" =~ ^[0-9]+\.[0-9]+\.[0-9]+\.[0-9]+$ ]]; then
      printf "%s" "$ip"
      return 0
    fi
  done
  ip="$(hostname -I 2>/dev/null | awk '{print $1}' || true)"
  if [ -n "$ip" ]; then
    printf "%s" "$ip"
  else
    printf "127.0.0.1"
  fi
}

detect_os_id() {
  if [ -r /etc/os-release ]; then
    # shellcheck disable=SC1091
    . /etc/os-release
    printf "%s" "${ID:-linux}"
  else
    printf "linux"
  fi
}

prompt_if_empty() {
  local var_name="$1"
  local prompt_text="$2"
  local default_val="${3:-}"
  local secret="${4:-false}"
  local current_val="${!var_name:-}"
  if [ -n "$current_val" ]; then
    return 0
  fi
  if [ -r /dev/tty ]; then
    local input=""
    if [ -n "$default_val" ]; then
      printf "${BOLD}%s${NC} [%s]: " "$prompt_text" "$default_val" >/dev/tty
    else
      printf "${BOLD}%s${NC}: " "$prompt_text" >/dev/tty
    fi
    if [ "$secret" = "true" ]; then
      IFS= read -r -s input </dev/tty || true
      printf "\n" >/dev/tty
    else
      IFS= read -r input </dev/tty || true
    fi
    if [ -z "$input" ]; then
      input="$default_val"
    fi
    printf -v "$var_name" "%s" "$input"
  elif [ -n "$default_val" ]; then
    printf -v "$var_name" "%s" "$default_val"
  fi
}

compose_cmd() {
  if docker compose version >/dev/null 2>&1; then
    echo "docker compose"
  elif command -v docker-compose >/dev/null 2>&1; then
    echo "docker-compose"
  else
    return 1
  fi
}

ensure_docker() {
  if command -v docker >/dev/null 2>&1 && compose_cmd >/dev/null 2>&1; then
    log_info "检测到 Docker 已安装: $(docker --version)"
    if command -v systemctl >/dev/null 2>&1; then
      $SUDO systemctl enable --now docker >/dev/null 2>&1 || true
    fi
    return 0
  fi

  if [ "$SKIP_DOCKER_INSTALL" = "true" ]; then
    die "未检测到 Docker 或 docker compose，且指定了 --skip-docker-install"
  fi

  local os_id
  os_id="$(detect_os_id)"
  log_info "未检测到 Docker，正在为 ${os_id} 自动安装 Docker Engine + Compose 插件..."

  local use_aliyun="false"
  if [ "$MIRROR" = "aliyun" ]; then
    use_aliyun="true"
  elif [ "$MIRROR" = "auto" ]; then
    if ! curl -fsS --connect-timeout 3 https://download.docker.com >/dev/null 2>&1; then
      use_aliyun="true"
    fi
  fi

  if [ "$use_aliyun" = "true" ]; then
    log_info "使用阿里云 Docker 镜像源安装..."
    curl -fsSL https://get.docker.com | $SUDO sh -s -- --mirror Aliyun
  else
    curl -fsSL https://get.docker.com | $SUDO sh
  fi

  if command -v systemctl >/dev/null 2>&1; then
    $SUDO systemctl enable --now docker
  fi
  compose_cmd >/dev/null 2>&1 || die "Docker 安装完成但缺少 docker compose 插件，请安装 docker-compose-plugin"
  log_ok "Docker 与 Compose 插件已就绪"
}

maybe_acr_login() {
  local image="$1"
  local registry="${image%%/*}"
  if [ -n "$ACR_USER" ] && [ -n "$ACR_PASS" ]; then
    log_info "正在登录镜像仓库 ${registry} ..."
    printf "%s" "$ACR_PASS" | $SUDO docker login --username "$ACR_USER" --password-stdin "$registry"
  fi
}

pull_image() {
  local image="$1"
  maybe_acr_login "$image"
  log_info "正在拉取镜像: ${image}"
  if ! $SUDO docker pull "$image"; then
    log_warn "镜像拉取失败，若仓库为私有，请先执行: docker login ${image%%/*}"
    die "无法拉取镜像 ${image}"
  fi
}

print_firewall_hint() {
  local os_id
  os_id="$(detect_os_id)"
  case "$os_id" in
    centos|rhel|rocky|almalinux|fedora)
      log_warn "CentOS/Rocky/RHEL 请确认 firewalld 与云服务器安全组已放行所需端口，例如："
      echo "  $1"
      ;;
    *)
      log_warn "请确认本机防火墙（ufw/iptables）与云服务器安全组已放行所需端口，例如："
      echo "  $2"
      ;;
  esac
}

install_node() {
  local registry="$DEFAULT_REGISTRY"
  local tag="$DEFAULT_TAG"
  local image=""
  local center="${NETFLOW_NODE_CENTER:-}"
  local token="${NETFLOW_NODE_TOKEN:-}"
  local node_id="${NETFLOW_NODE_ID:-}"
  local node_addr="${NETFLOW_NODE_ADDR:-}"
  local public_domain="${NETFLOW_NODE_PUBLIC_DOMAIN:-}"
  local region="${NETFLOW_NODE_REGION:-default}"
  local tenant_id="${NETFLOW_NODE_TENANT_ID:-}"
  local transport="${NETFLOW_NODE_TRANSPORT:-tcp}"
  local tunnel_listen="${NETFLOW_NODE_TUNNEL_LISTEN:-:19100}"
  local enable_https="false"
  local https_listen="${NETFLOW_NODE_HTTPS_LISTEN:-}"
  local https_addr="${NETFLOW_NODE_HTTPS_ADDR:-}"
  local enable_quic="false"
  local quic_listen="${NETFLOW_NODE_QUIC_LISTEN:-}"
  local quic_addr="${NETFLOW_NODE_QUIC_ADDR:-}"
  local tls_cert="${NETFLOW_NODE_TLS_CERT:-}"
  local tls_key="${NETFLOW_NODE_TLS_KEY:-}"
  local port_start="${NETFLOW_NODE_PORT_START:-20000}"
  local port_end="${NETFLOW_NODE_PORT_END:-30000}"
  local metrics_listen="${NETFLOW_NODE_METRICS_LISTEN:-127.0.0.1:19101}"

  while [ $# -gt 0 ]; do
    case "$1" in
      --center) center="$2"; shift 2 ;;
      --token) token="$2"; shift 2 ;;
      --id) node_id="$2"; shift 2 ;;
      --addr) node_addr="$2"; shift 2 ;;
      --domain) public_domain="$2"; shift 2 ;;
      --region) region="$2"; shift 2 ;;
      --tenant) tenant_id="$2"; shift 2 ;;
      --transport) transport="$2"; shift 2 ;;
      --tunnel-listen) tunnel_listen="$2"; shift 2 ;;
      --enable-https) enable_https="true"; shift ;;
      --https-listen) enable_https="true"; https_listen="$2"; shift 2 ;;
      --https-addr) https_addr="$2"; shift 2 ;;
      --enable-quic) enable_quic="true"; shift ;;
      --quic-listen) enable_quic="true"; quic_listen="$2"; shift 2 ;;
      --quic-addr) quic_addr="$2"; shift 2 ;;
      --tls-cert) tls_cert="$2"; shift 2 ;;
      --tls-key) tls_key="$2"; shift 2 ;;
      --port-start) port_start="$2"; shift 2 ;;
      --port-end) port_end="$2"; shift 2 ;;
      --metrics-listen) metrics_listen="$2"; shift 2 ;;
      --registry) registry="$2"; shift 2 ;;
      --tag) tag="$2"; shift 2 ;;
      --image) image="$2"; shift 2 ;;
      --dir) INSTALL_ROOT="$2"; shift 2 ;;
      --mirror) MIRROR="$2"; shift 2 ;;
      --acr-user) ACR_USER="$2"; shift 2 ;;
      --acr-pass) ACR_PASS="$2"; shift 2 ;;
      --skip-docker-install) SKIP_DOCKER_INSTALL="true"; shift ;;
      -h|--help) usage; exit 0 ;;
      *) die "未知参数: $1（使用 --help 查看帮助）" ;;
    esac
  done

  need_root
  ensure_docker

  local pub_ip
  pub_ip="$(detect_public_ip)"
  local default_id
  default_id="node-$(hostname -s 2>/dev/null | tr '[:upper:]' '[:lower:]' | tr -cd 'a-z0-9-' || echo 1)"
  local listen_port="${tunnel_listen##*:}"

  prompt_if_empty center "请输入 Center 地址（如 https://center.example.com）" ""
  prompt_if_empty token "请输入节点鉴权 Token（与 Center admin_token 一致）" "" "true"
  prompt_if_empty node_id "请输入节点 ID" "$default_id"
  prompt_if_empty node_addr "请输入客户端可直连的节点公网地址 (IP:端口)" "${pub_ip}:${listen_port}"

  [ -n "$center" ] || die "缺少 --center 参数"
  [ -n "$token" ]  || die "缺少 --token 参数"

  if [ "$enable_https" = "true" ]; then
    https_listen="${https_listen:-:19443}"
    local hport="${https_listen##*:}"
    local adv_host="${public_domain:-${node_addr%%:*}}"
    https_addr="${https_addr:-${adv_host}:${hport}}"
  fi
  if [ "$enable_quic" = "true" ]; then
    quic_listen="${quic_listen:-:19444}"
    local qport="${quic_listen##*:}"
    local adv_host="${public_domain:-${node_addr%%:*}}"
    quic_addr="${quic_addr:-${adv_host}:${qport}}"
  fi

  image="${image:-${registry}/netflow-node:${tag}}"
  pull_image "$image"

  local dir="${INSTALL_ROOT}/node"
  $SUDO mkdir -p "$dir"

  local container_cert=""
  local container_key=""
  local volumes_yaml=""
  if [ -n "$tls_cert" ] && [ -n "$tls_key" ]; then
    [ -r "$tls_cert" ] || die "无法读取 TLS 证书文件: $tls_cert"
    [ -r "$tls_key" ]  || die "无法读取 TLS 私钥文件: $tls_key"
    container_cert="/certs/tls.crt"
    container_key="/certs/tls.key"
    volumes_yaml=$(cat <<EOF
    volumes:
      - ${tls_cert}:${container_cert}:ro
      - ${tls_key}:${container_key}:ro
EOF
)
  fi

  $SUDO tee "${dir}/.env" >/dev/null <<EOF
NETFLOW_NODE_IMAGE=${image}
NETFLOW_NODE_CENTER=${center}
NETFLOW_NODE_ID=${node_id}
NETFLOW_NODE_ADDR=${node_addr}
NETFLOW_NODE_PUBLIC_DOMAIN=${public_domain}
NETFLOW_NODE_REGION=${region}
NETFLOW_NODE_TENANT_ID=${tenant_id}
NETFLOW_NODE_TRANSPORT=${transport}
NETFLOW_NODE_TUNNEL_LISTEN=${tunnel_listen}
NETFLOW_NODE_HTTPS_LISTEN=${https_listen}
NETFLOW_NODE_HTTPS_ADDR=${https_addr}
NETFLOW_NODE_QUIC_LISTEN=${quic_listen}
NETFLOW_NODE_QUIC_ADDR=${quic_addr}
NETFLOW_NODE_TLS_CERT=${container_cert}
NETFLOW_NODE_TLS_KEY=${container_key}
NETFLOW_NODE_PORT_START=${port_start}
NETFLOW_NODE_PORT_END=${port_end}
NETFLOW_NODE_METRICS_LISTEN=${metrics_listen}
NETFLOW_NODE_TOKEN=${token}
NETFLOW_REJECT_DEFAULT_SECRETS=true
EOF
  $SUDO chmod 600 "${dir}/.env"

  $SUDO tee "${dir}/docker-compose.yml" >/dev/null <<EOF
services:
  node:
    image: \${NETFLOW_NODE_IMAGE}
    container_name: netflow-node
    restart: unless-stopped
    network_mode: host
    env_file:
      - .env
${volumes_yaml}
    logging:
      driver: json-file
      options:
        max-size: "20m"
        max-file: "3"
EOF

  local dc
  dc="$(compose_cmd)"
  (cd "$dir" && $SUDO $dc up -d --force-recreate)

  printf "\n${GREEN}${BOLD}================ NetFlow Node 部署完成 ================${NC}\n"
  printf "  安装目录:   %s\n" "$dir"
  printf "  镜像地址:   %s\n" "$image"
  printf "  节点 ID:    %s (区域: %s)\n" "$node_id" "$region"
  printf "  Center:     %s\n" "$center"
  printf "  主传输入口: %s (%s)\n" "$node_addr" "$transport"
  [ -n "$https_listen" ] && printf "  HTTPS 入口: %s (监听 %s)\n" "$https_addr" "$https_listen"
  [ -n "$quic_listen" ]  && printf "  QUIC 入口:  %s (监听 %s/udp)\n" "$quic_addr" "$quic_listen"
  printf "  业务端口池: %s - %s (TCP/UDP)\n" "$port_start" "$port_end"
  [ -n "$metrics_listen" ] && printf "  指标地址:   http://%s/metrics\n" "$metrics_listen"
  printf "  查看日志:   docker logs -f netflow-node\n"
  printf "${GREEN}${BOLD}=======================================================${NC}\n\n"

  print_firewall_hint \
    "firewall-cmd --permanent --add-port=${listen_port}/tcp --add-port=${port_start}-${port_end}/tcp --add-port=${port_start}-${port_end}/udp && firewall-cmd --reload" \
    "ufw allow ${listen_port}/tcp && ufw allow ${port_start}:${port_end}/tcp && ufw allow ${port_start}:${port_end}/udp"
}

install_center() {
  local registry="$DEFAULT_REGISTRY"
  local tag="$DEFAULT_TAG"
  local image=""
  local port="${NETFLOW_CENTER_PORT:-18000}"
  local admin_user="${NETFLOW_ADMIN_USER:-admin}"
  local admin_password="${NETFLOW_ADMIN_PASSWORD:-}"
  local node_token="${NETFLOW_ADMIN_TOKEN:-}"
  local db_password="${NETFLOW_DB_PASSWORD:-}"
  local webhook_secret="${NETFLOW_PAYMENT_WEBHOOK_SECRET:-}"
  local callback_url="${NETFLOW_PAYMENT_CALLBACK_BASE_URL:-}"
  local metrics_token="${NETFLOW_METRICS_TOKEN:-}"

  while [ $# -gt 0 ]; do
    case "$1" in
      --port) port="$2"; shift 2 ;;
      --admin-user) admin_user="$2"; shift 2 ;;
      --admin-password) admin_password="$2"; shift 2 ;;
      --node-token) node_token="$2"; shift 2 ;;
      --db-password) db_password="$2"; shift 2 ;;
      --webhook-secret) webhook_secret="$2"; shift 2 ;;
      --callback-url) callback_url="$2"; shift 2 ;;
      --metrics-token) metrics_token="$2"; shift 2 ;;
      --registry) registry="$2"; shift 2 ;;
      --tag) tag="$2"; shift 2 ;;
      --image) image="$2"; shift 2 ;;
      --dir) INSTALL_ROOT="$2"; shift 2 ;;
      --mirror) MIRROR="$2"; shift 2 ;;
      --acr-user) ACR_USER="$2"; shift 2 ;;
      --acr-pass) ACR_PASS="$2"; shift 2 ;;
      --skip-docker-install) SKIP_DOCKER_INSTALL="true"; shift ;;
      -h|--help) usage; exit 0 ;;
      *) die "未知参数: $1（使用 --help 查看帮助）" ;;
    esac
  done

  need_root
  ensure_docker

  local pub_ip
  pub_ip="$(detect_public_ip)"
  admin_password="${admin_password:-$(rand_hex 12)}"
  node_token="${node_token:-$(rand_hex 20)}"
  db_password="${db_password:-$(rand_hex 16)}"
  webhook_secret="${webhook_secret:-$(rand_hex 20)}"
  callback_url="${callback_url:-http://${pub_ip}:${port}}"

  image="${image:-${registry}/netflow-center:${tag}}"
  pull_image "$image"

  local dir="${INSTALL_ROOT}/center"
  $SUDO mkdir -p "$dir"

  $SUDO tee "${dir}/.env" >/dev/null <<EOF
NETFLOW_CENTER_IMAGE=${image}
NETFLOW_CENTER_PORT=${port}
NETFLOW_ADMIN_USER=${admin_user}
NETFLOW_ADMIN_PASSWORD=${admin_password}
NETFLOW_ADMIN_TOKEN=${node_token}
NETFLOW_DB_USER=netflow
NETFLOW_DB_PASSWORD=${db_password}
NETFLOW_DB_NAME=netflow
NETFLOW_PAYMENT_WEBHOOK_SECRET=${webhook_secret}
NETFLOW_PAYMENT_CALLBACK_BASE_URL=${callback_url}
NETFLOW_METRICS_TOKEN=${metrics_token}
NETFLOW_REJECT_DEFAULT_SECRETS=true
EOF
  $SUDO chmod 600 "${dir}/.env"

  $SUDO tee "${dir}/docker-compose.yml" >/dev/null <<'EOF'
services:
  postgres:
    image: postgres:17-alpine
    restart: unless-stopped
    environment:
      POSTGRES_USER: ${NETFLOW_DB_USER}
      POSTGRES_PASSWORD: ${NETFLOW_DB_PASSWORD}
      POSTGRES_DB: ${NETFLOW_DB_NAME}
    volumes:
      - netflow_pgdata:/var/lib/postgresql/data
    healthcheck:
      test: ["CMD-SHELL", "pg_isready -U ${NETFLOW_DB_USER} -d ${NETFLOW_DB_NAME}"]
      interval: 5s
      timeout: 3s
      retries: 15

  redis:
    image: redis:8-alpine
    restart: unless-stopped
    command: ["redis-server", "--appendonly", "yes"]
    volumes:
      - netflow_redis:/data
    healthcheck:
      test: ["CMD", "redis-cli", "ping"]
      interval: 5s
      timeout: 3s
      retries: 15

  center:
    image: ${NETFLOW_CENTER_IMAGE}
    container_name: netflow-center
    restart: unless-stopped
    ports:
      - "${NETFLOW_CENTER_PORT}:18000"
    environment:
      NETFLOW_CENTER_ADDR: ":18000"
      NETFLOW_ADMIN_USER: ${NETFLOW_ADMIN_USER}
      NETFLOW_ADMIN_PASSWORD: ${NETFLOW_ADMIN_PASSWORD}
      NETFLOW_ADMIN_TOKEN: ${NETFLOW_ADMIN_TOKEN}
      NETFLOW_METRICS_TOKEN: ${NETFLOW_METRICS_TOKEN}
      NETFLOW_DB_HOST: postgres
      NETFLOW_DB_PORT: "5432"
      NETFLOW_DB_USER: ${NETFLOW_DB_USER}
      NETFLOW_DB_PASSWORD: ${NETFLOW_DB_PASSWORD}
      NETFLOW_DB_NAME: ${NETFLOW_DB_NAME}
      NETFLOW_DB_SSLMODE: disable
      NETFLOW_REDIS_ENABLED: "true"
      NETFLOW_REDIS_ADDR: "redis:6379"
      NETFLOW_PAYMENT_WEBHOOK_SECRET: ${NETFLOW_PAYMENT_WEBHOOK_SECRET}
      NETFLOW_PAYMENT_CALLBACK_BASE_URL: ${NETFLOW_PAYMENT_CALLBACK_BASE_URL}
      NETFLOW_REJECT_DEFAULT_SECRETS: ${NETFLOW_REJECT_DEFAULT_SECRETS}
    depends_on:
      postgres:
        condition: service_healthy
      redis:
        condition: service_healthy
    logging:
      driver: json-file
      options:
        max-size: "20m"
        max-file: "3"

volumes:
  netflow_pgdata:
  netflow_redis:
EOF

  local dc
  dc="$(compose_cmd)"
  (cd "$dir" && $SUDO $dc up -d --force-recreate)

  log_info "等待 Center 就绪..."
  for _ in $(seq 1 20); do
    if curl -fsS "http://127.0.0.1:${port}/readyz" >/dev/null 2>&1; then
      break
    fi
    sleep 1
  done

  printf "\n${GREEN}${BOLD}=============== NetFlow Center 部署完成 ===============${NC}\n"
  printf "  安装目录:        %s\n" "$dir"
  printf "  控制台地址:      http://%s:%s/\n" "$pub_ip" "$port"
  printf "  管理员账号:      %s\n" "$admin_user"
  printf "  管理员密码:      %s\n" "$admin_password"
  printf "  Node 注册 Token: %s\n" "$node_token"
  printf "  支付回调密钥:    %s\n" "$webhook_secret"
  printf "  配置文件权限:    %s/.env (0600，请妥善保存)\n" "$dir"
  printf "\n  ${BOLD}在公网节点服务器上一句话接入本 Center：${NC}\n"
  printf "  curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- node \\\\\n"
  printf "    --center %s --token %s --enable-https --enable-quic\n" "$callback_url" "$node_token"
  printf "${GREEN}${BOLD}=======================================================${NC}\n\n"

  print_firewall_hint \
    "firewall-cmd --permanent --add-port=${port}/tcp && firewall-cmd --reload" \
    "ufw allow ${port}/tcp"
}

manage_service() {
  local action="$1"
  local role="${2:-}"
  local purge="false"
  shift 2 || true
  while [ $# -gt 0 ]; do
    case "$1" in
      --dir) INSTALL_ROOT="$2"; shift 2 ;;
      --purge) purge="true"; shift ;;
      *) shift ;;
    esac
  done
  case "$role" in
    node|center) ;;
    *) die "请指定服务类型: node 或 center（例如: install.sh ${action} node）" ;;
  esac
  need_root
  local dir="${INSTALL_ROOT}/${role}"
  [ -f "${dir}/docker-compose.yml" ] || die "未找到 ${dir}/docker-compose.yml"
  local dc
  dc="$(compose_cmd)"

  case "$action" in
    update)
      (cd "$dir" && $SUDO $dc pull && $SUDO $dc up -d --force-recreate)
      log_ok "NetFlow ${role} 已更新至最新镜像"
      ;;
    status)
      (cd "$dir" && $SUDO $dc ps)
      ;;
    logs)
      (cd "$dir" && $SUDO $dc logs -f --tail=100)
      ;;
    uninstall)
      if [ "$purge" = "true" ]; then
        (cd "$dir" && $SUDO $dc down -v)
        $SUDO rm -rf "$dir"
        log_ok "NetFlow ${role} 已彻底卸载并清理配置与数据卷"
      else
        (cd "$dir" && $SUDO $dc down)
        log_ok "NetFlow ${role} 已停止移除（配置与数据保留在 ${dir}，加 --purge 可彻底清理）"
      fi
      ;;
  esac
}

main() {
  local cmd="${1:-}"
  if [ -z "$cmd" ] || [ "$cmd" = "-h" ] || [ "$cmd" = "--help" ]; then
    usage
    exit 0
  fi
  shift
  case "$cmd" in
    node)   install_node "$@" ;;
    center) install_center "$@" ;;
    update|status|logs|uninstall) manage_service "$cmd" "$@" ;;
    *) die "未知命令: ${cmd}（支持 node | center | update | status | logs | uninstall）" ;;
  esac
}

main "$@"
