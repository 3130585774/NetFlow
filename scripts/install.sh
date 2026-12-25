#!/usr/bin/env bash
set -euo pipefail

# NetFlow interactive & one-line installer for Linux
# Compatible with Ubuntu / Debian / CentOS / Rocky / AlmaLinux / Fedora
#
# Interactive wizard (zero args):
#   curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash
#
# Non-interactive one-liners:
#   curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- node --center https://... --token ...
#   curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- center --port 18000

DEFAULT_REGISTRY="crpi-bifis2sv3509lxlt.cn-shanghai.personal.cr.aliyuncs.com/mcaxe"
DEFAULT_ACR_USER="我会是第一个吗"
DEFAULT_TAG="latest"
INSTALL_ROOT="/opt/netflow"
MIRROR="auto"
SKIP_DOCKER_INSTALL="false"
ACR_USER=""
ACR_PASS=""
AUTO_FIREWALL="prompt" # prompt | yes | no

RED='\033[0;31m'
GREEN='\033[0;32m'
YELLOW='\033[1;33m'
CYAN='\033[0;36m'
BOLD='\033[1m'
DIM='\033[2m'
NC='\033[0m'

log_info()  { printf "${CYAN}[NetFlow]${NC} %s\n" "$*"; }
log_ok()    { printf "${GREEN}[NetFlow]${NC} %s\n" "$*"; }
log_warn()  { printf "${YELLOW}[NetFlow]${NC} %s\n" "$*"; }
log_err()   { printf "${RED}[NetFlow ERROR]${NC} %s\n" "$*" >&2; }
die()       { log_err "$*"; exit 1; }

usage() {
  cat <<'EOF'
NetFlow 交互式 / 一键部署脚本（支持 Ubuntu / Debian / CentOS / Rocky / AlmaLinux / Fedora）

用法:
  install.sh                         启动交互式安装与运维向导（推荐）
  install.sh menu                    启动交互式安装与运维向导
  install.sh node   [选项]           安装并启动 NetFlow Node（缺省参数自动交互询问）
  install.sh center [选项]           安装并启动 NetFlow Center（控制面 + PostgreSQL + Redis）
  install.sh update <node|center>    拉取最新镜像并滚动更新
  install.sh status <node|center>    查看运行状态
  install.sh logs   <node|center>    查看实时日志
  install.sh uninstall <node|center> [--purge]  停止并卸载（--purge 同时删除配置与数据卷）

常用 Node 选项:
  --center URL              Center 地址（如 https://center.example.com）
  --token TOKEN             Node 鉴权 Token（与 Center admin_token 一致）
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
  --metrics-listen ADDR     Prometheus 指标监听（默认: 127.0.0.1:19101，传 none 关闭）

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
  --auto-firewall           自动放行本机 ufw/firewalld 端口
  --no-firewall             跳过防火墙配置提示
  --skip-docker-install     跳过自动安装 Docker
  -h, --help                显示帮助

示例:
  # 交互式向导（最简单）
  curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash

  # 非交互一句话安装 Node
  curl -fsSL https://raw.githubusercontent.com/3130585774/NetFlow/main/scripts/install.sh | bash -s -- node \
    --center https://center.example.com --id node-1 --token YOUR_TOKEN --region cn-east --enable-https --enable-quic
EOF
}

has_tty() {
  ( : </dev/tty >/dev/tty ) 2>/dev/null
}

tty_read() {
  local var_name="$1"
  local prompt_text="$2"
  local default_val="${3:-}"
  local secret="${4:-false}"
  local input=""
  if [ -n "$default_val" ]; then
    printf "${BOLD}%s${NC} ${DIM}[%s]${NC}: " "$prompt_text" "$default_val" >/dev/tty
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
}

tty_confirm() {
  local prompt_text="$1"
  local default_ans="${2:-y}" # y | n
  local hint="[Y/n]"
  if [ "$default_ans" = "n" ]; then
    hint="[y/N]"
  fi
  if ! has_tty; then
    [ "$default_ans" = "y" ]
    return
  fi
  local ans=""
  printf "${BOLD}%s${NC} ${DIM}%s${NC}: " "$prompt_text" "$hint" >/dev/tty
  IFS= read -r ans </dev/tty || true
  ans="$(printf "%s" "$ans" | tr '[:upper:]' '[:lower:]' | tr -d '[:space:]')"
  if [ -z "$ans" ]; then
    ans="$default_ans"
  fi
  [ "$ans" = "y" ] || [ "$ans" = "yes" ]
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
  if has_tty; then
    tty_read "$var_name" "$prompt_text" "$default_val" "$secret"
  elif [ -n "$default_val" ]; then
    printf -v "$var_name" "%s" "$default_val"
  fi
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

interactive_acr_login() {
  local registry="${1:-${DEFAULT_REGISTRY%%/*}}"
  need_root
  ensure_docker
  local user="$ACR_USER"
  local pass="$ACR_PASS"
  tty_read user "镜像仓库登录用户名 (${registry})" "$DEFAULT_ACR_USER"
  tty_read pass "镜像仓库登录密码" "" "true"
  [ -n "$user" ] && [ -n "$pass" ] || die "用户名和密码不能为空"
  printf "%s" "$pass" | $SUDO docker login --username "$user" --password-stdin "$registry"
  log_ok "镜像仓库 ${registry} 登录成功"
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
  if $SUDO docker pull "$image"; then
    return 0
  fi
  if has_tty; then
    log_warn "镜像拉取失败，可能是私有镜像仓库尚未登录 (${image%%/*})。"
    if tty_confirm "是否现在登录该镜像仓库并重试拉取?" "y"; then
      interactive_acr_login "${image%%/*}"
      $SUDO docker pull "$image" && return 0
    fi
  fi
  die "无法拉取镜像 ${image}（若仓库为私有，请先执行: docker login ${image%%/*}）"
}

apply_firewall_ports() {
  # Args: list of port specs such as "18000/tcp" "19444/udp" "20000-30000/tcp"
  local specs=("$@")
  [ ${#specs[@]} -gt 0 ] || return 0

  local should_apply="false"
  if [ "$AUTO_FIREWALL" = "yes" ]; then
    should_apply="true"
  elif [ "$AUTO_FIREWALL" = "prompt" ] && has_tty; then
    if tty_confirm "是否自动尝试通过本机防火墙 (ufw/firewalld) 放行端口 (${specs[*]})?" "n"; then
      should_apply="true"
    fi
  fi

  if [ "$should_apply" = "true" ]; then
    if command -v firewall-cmd >/dev/null 2>&1 && $SUDO firewall-cmd --state >/dev/null 2>&1; then
      for spec in "${specs[@]}"; do
        $SUDO firewall-cmd --permanent --add-port="$spec" >/dev/null || true
      done
      $SUDO firewall-cmd --reload >/dev/null || true
      log_ok "已通过 firewalld 放行端口: ${specs[*]}"
      return 0
    elif command -v ufw >/dev/null 2>&1 && $SUDO ufw status 2>/dev/null | grep -qi "active"; then
      for spec in "${specs[@]}"; do
        local ufw_spec="${spec//-/:}"
        $SUDO ufw allow "$ufw_spec" >/dev/null || true
      done
      log_ok "已通过 ufw 放行端口: ${specs[*]}"
      return 0
    else
      log_warn "未检测到启用的 ufw 或 firewalld，请手动在云服务器安全组放行端口: ${specs[*]}"
      return 0
    fi
  fi

  local os_id
  os_id="$(detect_os_id)"
  case "$os_id" in
    centos|rhel|rocky|almalinux|fedora)
      log_warn "请确认 firewalld 与云服务器安全组已放行端口："
      printf "  firewall-cmd --permanent"
      for spec in "${specs[@]}"; do printf " --add-port=%s" "$spec"; done
      printf " && firewall-cmd --reload\n"
      ;;
    *)
      log_warn "请确认本机防火墙（ufw/iptables）与云服务器安全组已放行端口："
      for spec in "${specs[@]}"; do
        printf "  ufw allow %s\n" "${spec//-/:}"
      done
      ;;
  esac
}

service_badge() {
  local role="$1"
  local cname="netflow-${role}"
  if command -v docker >/dev/null 2>&1; then
    local st=""
    st="$(docker inspect -f '{{.State.Status}}' "$cname" 2>/dev/null || true)"
    if [ -z "$st" ] && command -v sudo >/dev/null 2>&1; then
      st="$(sudo -n docker inspect -f '{{.State.Status}}' "$cname" 2>/dev/null || true)"
    fi
    if [ "$st" = "running" ]; then
      printf "${GREEN}运行中${NC}"
      return
    elif [ -n "$st" ]; then
      printf "${YELLOW}%s${NC}" "$st"
      return
    fi
  fi
  if [ -f "${INSTALL_ROOT}/${role}/docker-compose.yml" ]; then
    printf "${YELLOW}已配置(未运行)${NC}"
  else
    printf "${DIM}未安装${NC}"
  fi
}

read_env_val() {
  local file="$1"
  local key="$2"
  local line=""
  if [ -r "$file" ]; then
    line="$(grep -E "^${key}=" "$file" 2>/dev/null | head -n 1 || true)"
  elif command -v sudo >/dev/null 2>&1; then
    line="$(sudo -n grep -E "^${key}=" "$file" 2>/dev/null | head -n 1 || true)"
  fi
  printf "%s" "${line#*=}"
}

tty_pause() {
  if has_tty; then
    printf "\n${DIM}按回车键返回主菜单...${NC}" >/dev/tty
    IFS= read -r _ </dev/tty || true
  fi
}

install_node() {
  local interactive="${1:-false}"
  if [ "$interactive" = "__interactive__" ]; then
    shift
  else
    interactive="false"
  fi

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
      --auto-firewall) AUTO_FIREWALL="yes"; shift ;;
      --no-firewall) AUTO_FIREWALL="no"; shift ;;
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

  if [ "$interactive" = "__interactive__" ]; then
    local existing_env="${INSTALL_ROOT}/node/.env"
    if [ -f "$existing_env" ]; then
      log_info "检测到已有配置 ${existing_env}，将加载为默认选项（直接回车沿用）"
      local ev
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_CENTER)"; [ -n "$ev" ] && center="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_TOKEN)"; [ -n "$ev" ] && token="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_ID)"; [ -n "$ev" ] && node_id="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_ADDR)"; [ -n "$ev" ] && node_addr="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_PUBLIC_DOMAIN)"; [ -n "$ev" ] && public_domain="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_REGION)"; [ -n "$ev" ] && region="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_TENANT_ID)"; [ -n "$ev" ] && tenant_id="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_TRANSPORT)"; [ -n "$ev" ] && transport="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_TUNNEL_LISTEN)"; [ -n "$ev" ] && tunnel_listen="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_HTTPS_LISTEN)"; [ -n "$ev" ] && https_listen="$ev" && enable_https="true"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_QUIC_LISTEN)"; [ -n "$ev" ] && quic_listen="$ev" && enable_quic="true"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_PORT_START)"; [ -n "$ev" ] && port_start="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_PORT_END)"; [ -n "$ev" ] && port_end="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_NODE_METRICS_LISTEN)"; [ -n "$ev" ] && metrics_listen="$ev"
    fi

    printf "\n${CYAN}${BOLD}--- NetFlow Node 交互式配置向导 ---${NC}\n" >/dev/tty
    printf "${DIM}已探测本机公网 IP: %s（直接回车可采用中括号内默认值）${NC}\n\n" "$pub_ip" >/dev/tty

    while true; do
      tty_read center "1) Center 控制面地址 (如 https://center.example.com)" "$center"
      [ -n "$center" ] && break
      log_warn "Center 地址不能为空，请重新输入"
    done
    while true; do
      if [ -n "$token" ]; then
        local new_tok=""
        tty_read new_tok "2) Node 鉴权 Token (直接回车沿用当前密钥)" "" "true"
        [ -n "$new_tok" ] && token="$new_tok"
      else
        tty_read token "2) Node 鉴权 Token (与 Center 的 admin_token 一致)" "" "true"
      fi
      [ -n "$token" ] && break
      log_warn "Node 鉴权 Token 不能为空，请重新输入"
    done
    tty_read node_id "3) 节点唯一 ID" "${node_id:-$default_id}"

    local tr_default="1"
    case "$transport" in
      https) tr_default="2" ;;
      quic)  tr_default="3" ;;
      *)     tr_default="1" ;;
    esac
    printf "${BOLD}4) 选择主传输插件:${NC}  1) tcp (默认)  2) https  3) quic\n" >/dev/tty
    local tr_choice="$tr_default"
    tty_read tr_choice "   请输入序号" "$tr_default"
    local prev_transport="$transport"
    case "$tr_choice" in
      2|https) transport="https" ;;
      3|quic)  transport="quic" ;;
      *)       transport="tcp" ;;
    esac
    if [ "$transport" != "$prev_transport" ] && [ "$tunnel_listen" = ":19100" -o "$tunnel_listen" = ":19443" -o "$tunnel_listen" = ":19444" ]; then
      case "$transport" in
        https) tunnel_listen=":19443" ;;
        quic)  tunnel_listen=":19444" ;;
        *)     tunnel_listen=":19100" ;;
      esac
    fi

    tty_read tunnel_listen "5) 主传输入口监听地址" "$tunnel_listen"
    local listen_port="${tunnel_listen##*:}"
    tty_read node_addr "6) 客户端可直连的节点公网入口 (IP:端口)" "${node_addr:-${pub_ip}:${listen_port}}"
    tty_read public_domain "7) 展示给用户的访问域名 (可选，留空跳过)" "$public_domain"
    tty_read region "8) 节点所属区域 Region" "$region"
    tty_read tenant_id "9) 专属租户 ID (留空表示公共共享节点)" "$tenant_id"

    local def_https="y"
    [ "$enable_https" = "false" ] && [ -f "$existing_env" ] && def_https="n"
    if [ "$transport" != "https" ] && tty_confirm "10) 是否同时开启 HTTPS 隧道监听?" "$def_https"; then
      enable_https="true"
      tty_read https_listen "    HTTPS 监听地址" "${https_listen:-:19443}"
    else
      enable_https="false"
      https_listen=""
      https_addr=""
    fi

    local def_quic="y"
    [ "$enable_quic" = "false" ] && [ -f "$existing_env" ] && def_quic="n"
    if [ "$transport" != "quic" ] && tty_confirm "11) 是否同时开启 QUIC 隧道监听 (推荐游戏 UDP 联机)?" "$def_quic"; then
      enable_quic="true"
      tty_read quic_listen "    QUIC 监听地址 (UDP)" "${quic_listen:-:19444}"
    else
      enable_quic="false"
      quic_listen=""
      quic_addr=""
    fi

    if [ "$transport" = "https" ] || [ "$transport" = "quic" ] || [ "$enable_https" = "true" ] || [ "$enable_quic" = "true" ]; then
      if tty_confirm "12) 是否挂载宿主机已有 TLS 证书? (选 N 自动生成开发自签名证书)" "n"; then
        while true; do
          tty_read tls_cert "    TLS 证书文件绝对路径 (如 /etc/letsencrypt/live/.../fullchain.pem)" "$tls_cert"
          [ -z "$tls_cert" ] || [ -r "$tls_cert" ] && break
          log_warn "无法读取文件 ${tls_cert}，请检查路径或留空跳过"
        done
        if [ -n "$tls_cert" ]; then
          while true; do
            tty_read tls_key "    TLS 私钥文件绝对路径 (如 /etc/letsencrypt/live/.../privkey.pem)" "$tls_key"
            [ -r "$tls_key" ] && break
            log_warn "无法读取文件 ${tls_key}，请重新输入"
          done
        fi
      fi
    fi

    tty_read port_start "13) 公网业务端口池起始端口" "$port_start"
    tty_read port_end "14) 公网业务端口池结束端口" "$port_end"
    tty_read metrics_listen "15) Node Prometheus 指标监听 (输入 none 关闭)" "${metrics_listen:-127.0.0.1:19101}"
    tty_read tag "16) 镜像标签 Tag" "$tag"
  else
    local listen_port="${tunnel_listen##*:}"
    prompt_if_empty center "请输入 Center 地址（如 https://center.example.com）" ""
    prompt_if_empty token "请输入节点鉴权 Token（与 Center admin_token 一致）" "" "true"
    prompt_if_empty node_id "请输入节点 ID" "$default_id"
    prompt_if_empty node_addr "请输入客户端可直连的节点公网地址 (IP:端口)" "${pub_ip}:${listen_port}"
  fi

  [ -n "$center" ] || die "缺少 --center 参数"
  [ -n "$token" ]  || die "缺少 --token 参数"
  if [ "$metrics_listen" = "none" ]; then
    metrics_listen=""
  fi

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

  if [ "$interactive" = "__interactive__" ]; then
    printf "\n${BOLD}------------ Node 部署配置确认 ------------${NC}\n" >/dev/tty
    printf "  镜像:       %s\n" "$image" >/dev/tty
    printf "  Center:     %s\n" "$center" >/dev/tty
    printf "  节点 ID:    %s (区域: %s, 租户: %s)\n" "$node_id" "$region" "${tenant_id:-公共}" >/dev/tty
    printf "  主传输:     %s (%s -> 监听 %s)\n" "$transport" "$node_addr" "$tunnel_listen" >/dev/tty
    [ -n "$https_listen" ] && printf "  HTTPS 入口: %s (监听 %s)\n" "$https_addr" "$https_listen" >/dev/tty
    [ -n "$quic_listen" ]  && printf "  QUIC 入口:  %s (监听 %s/udp)\n" "$quic_addr" "$quic_listen" >/dev/tty
    printf "  业务端口池: %s - %s\n" "$port_start" "$port_end" >/dev/tty
    printf "  安装目录:   %s/node\n" "$INSTALL_ROOT" >/dev/tty
    printf "${BOLD}-------------------------------------------${NC}\n" >/dev/tty
    tty_confirm "确认以上配置并开始部署?" "y" || { log_warn "已取消部署"; return 0; }
  fi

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

  local fw_ports=()
  local main_port="${tunnel_listen##*:}"
  if [ "$transport" = "quic" ]; then
    fw_ports+=("${main_port}/udp")
  else
    fw_ports+=("${main_port}/tcp")
  fi
  [ -n "$https_listen" ] && fw_ports+=("${https_listen##*:}/tcp")
  [ -n "$quic_listen" ]  && fw_ports+=("${quic_listen##*:}/udp")
  fw_ports+=("${port_start}-${port_end}/tcp" "${port_start}-${port_end}/udp")
  apply_firewall_ports "${fw_ports[@]}"
}

install_center() {
  local interactive="${1:-false}"
  if [ "$interactive" = "__interactive__" ]; then
    shift
  else
    interactive="false"
  fi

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
      --auto-firewall) AUTO_FIREWALL="yes"; shift ;;
      --no-firewall) AUTO_FIREWALL="no"; shift ;;
      --skip-docker-install) SKIP_DOCKER_INSTALL="true"; shift ;;
      -h|--help) usage; exit 0 ;;
      *) die "未知参数: $1（使用 --help 查看帮助）" ;;
    esac
  done

  need_root
  ensure_docker

  local pub_ip
  pub_ip="$(detect_public_ip)"

  if [ "$interactive" = "__interactive__" ]; then
    local existing_env="${INSTALL_ROOT}/center/.env"
    if [ -f "$existing_env" ]; then
      log_info "检测到已有配置 ${existing_env}，将加载为默认选项（直接回车沿用原密钥与配置）"
      local ev
      ev="$(read_env_val "$existing_env" NETFLOW_CENTER_PORT)"; [ -n "$ev" ] && port="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_ADMIN_USER)"; [ -n "$ev" ] && admin_user="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_ADMIN_PASSWORD)"; [ -n "$ev" ] && admin_password="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_ADMIN_TOKEN)"; [ -n "$ev" ] && node_token="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_DB_PASSWORD)"; [ -n "$ev" ] && db_password="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_PAYMENT_WEBHOOK_SECRET)"; [ -n "$ev" ] && webhook_secret="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_PAYMENT_CALLBACK_BASE_URL)"; [ -n "$ev" ] && callback_url="$ev"
      ev="$(read_env_val "$existing_env" NETFLOW_METRICS_TOKEN)"; [ -n "$ev" ] && metrics_token="$ev"
    fi

    printf "\n${CYAN}${BOLD}--- NetFlow Center 交互式配置向导 ---${NC}\n" >/dev/tty
    printf "${DIM}将一键部署 Center + PostgreSQL 17 + Redis 8（直接回车采用默认值/沿用或生成强密钥）${NC}\n\n" >/dev/tty

    tty_read port "1) Center Web/API 对外端口" "$port"
    tty_read admin_user "2) 初始管理员账号" "$admin_user"
    if [ -n "$admin_password" ]; then
      local new_ap=""
      tty_read new_ap "3) 管理员密码 (直接回车沿用原密码)" "" "true"
      [ -n "$new_ap" ] && admin_password="$new_ap"
    else
      tty_read admin_password "3) 初始管理员密码 (留空自动生成强随机密码)" "" "true"
    fi
    if [ -n "$node_token" ]; then
      local new_nt=""
      tty_read new_nt "4) Node 注册鉴权 Token (直接回车沿用原密钥)" "" "true"
      [ -n "$new_nt" ] && node_token="$new_nt"
    else
      tty_read node_token "4) Node 注册鉴权 Token (留空自动生成)" "" "true"
    fi
    tty_read callback_url "5) 对外访问/回调基地址" "${callback_url:-http://${pub_ip}:${port}}"
    tty_read metrics_token "6) /metrics 保护 Token (可选，留空公开)" "$metrics_token"
    tty_read tag "7) 镜像标签 Tag" "$tag"
  fi

  admin_password="${admin_password:-$(rand_hex 12)}"
  node_token="${node_token:-$(rand_hex 20)}"
  db_password="${db_password:-$(rand_hex 16)}"
  webhook_secret="${webhook_secret:-$(rand_hex 20)}"
  callback_url="${callback_url:-http://${pub_ip}:${port}}"
  image="${image:-${registry}/netflow-center:${tag}}"

  if [ "$interactive" = "__interactive__" ]; then
    printf "\n${BOLD}----------- Center 部署配置确认 -----------${NC}\n" >/dev/tty
    printf "  镜像:         %s\n" "$image" >/dev/tty
    printf "  对外端口:     %s\n" "$port" >/dev/tty
    printf "  管理员账号:   %s\n" "$admin_user" >/dev/tty
    printf "  对外地址:     %s\n" "$callback_url" >/dev/tty
    printf "  数据库/缓存:  PostgreSQL 17 + Redis 8 (持久化卷)\n" >/dev/tty
    printf "  安装目录:     %s/center\n" "$INSTALL_ROOT" >/dev/tty
    printf "${BOLD}-------------------------------------------${NC}\n" >/dev/tty
    tty_confirm "确认以上配置并开始部署?" "y" || { log_warn "已取消部署"; return 0; }
  fi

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
  for _ in $(seq 1 25); do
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

  apply_firewall_ports "${port}/tcp"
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

pick_role_interactive() {
  local prompt="$1"
  local choice=""
  printf "\n${BOLD}%s${NC}\n" "$prompt" >/dev/tty
  printf "  1) center (状态: " >/dev/tty; service_badge center >/dev/tty; printf ")\n" >/dev/tty
  printf "  2) node   (状态: " >/dev/tty; service_badge node >/dev/tty; printf ")\n" >/dev/tty
  tty_read choice "请选择" "2"
  case "$choice" in
    1|center) printf "center" ;;
    2|node)   printf "node" ;;
    *)        printf "" ;;
  esac
}

interactive_menu() {
  has_tty || die "当前终端不支持交互式输入（无 /dev/tty），请改用非交互参数，运行 --help 查看用法"

  while true; do
    printf "\n${CYAN}${BOLD}========================================================${NC}\n" >/dev/tty
    printf "${CYAN}${BOLD}           NetFlow 交互式安装与运维向导${NC}\n" >/dev/tty
    printf "${CYAN}${BOLD}========================================================${NC}\n" >/dev/tty
    printf "  本机系统: %s | 安装根目录: %s\n" "$(detect_os_id)" "$INSTALL_ROOT" >/dev/tty
    printf "  当前状态: Center [" >/dev/tty; service_badge center >/dev/tty
    printf "]  |  Node [" >/dev/tty; service_badge node >/dev/tty; printf "]\n" >/dev/tty
    printf "${DIM}--------------------------------------------------------${NC}\n" >/dev/tty
    printf "  ${BOLD}1)${NC} 安装 / 重配 NetFlow Center (控制面 + Postgres + Redis)\n" >/dev/tty
    printf "  ${BOLD}2)${NC} 安装 / 重配 NetFlow Node   (公网入口节点)\n" >/dev/tty
    printf "  ${BOLD}3)${NC} 升级已有服务 (拉取最新镜像滚动重启)\n" >/dev/tty
    printf "  ${BOLD}4)${NC} 查看服务状态\n" >/dev/tty
    printf "  ${BOLD}5)${NC} 查看服务实时日志 (Ctrl+C 退出日志)\n" >/dev/tty
    printf "  ${BOLD}6)${NC} 卸载服务\n" >/dev/tty
    printf "  ${BOLD}7)${NC} 登录私有镜像仓库 (docker login)\n" >/dev/tty
    printf "  ${BOLD}0)${NC} 退出\n" >/dev/tty
    printf "${CYAN}${BOLD}========================================================${NC}\n" >/dev/tty

    local sel=""
    tty_read sel "请选择操作编号" "2"
    case "$sel" in
      1)
        ( install_center "__interactive__" ) || log_warn "Center 部署未完成或已取消"
        tty_pause
        ;;
      2)
        ( install_node "__interactive__" ) || log_warn "Node 部署未完成或已取消"
        tty_pause
        ;;
      3)
        local r
        r="$(pick_role_interactive "选择要升级的服务:")"
        if [ -n "$r" ]; then
          ( manage_service update "$r" ) || log_warn "升级未完成，请检查是否已安装 ${r}"
        else
          log_warn "无效选择"
        fi
        tty_pause
        ;;
      4)
        local r
        r="$(pick_role_interactive "选择要查看状态的服务:")"
        if [ -n "$r" ]; then
          ( manage_service status "$r" ) || log_warn "未找到已安装的 ${r} 服务"
        else
          log_warn "无效选择"
        fi
        tty_pause
        ;;
      5)
        local r
        r="$(pick_role_interactive "选择要查看日志的服务:")"
        if [ -n "$r" ]; then
          trap ':' INT
          ( manage_service logs "$r" ) || true
          trap - INT
        else
          log_warn "无效选择"
        fi
        ;;
      6)
        local r
        r="$(pick_role_interactive "选择要卸载的服务:")"
        if [ -n "$r" ]; then
          if tty_confirm "是否同时彻底删除配置文件与数据库/缓存数据卷?" "n"; then
            ( manage_service uninstall "$r" --purge ) || log_warn "卸载未完成"
          else
            ( manage_service uninstall "$r" ) || log_warn "卸载未完成"
          fi
        else
          log_warn "无效选择"
        fi
        tty_pause
        ;;
      7)
        ( interactive_acr_login "${DEFAULT_REGISTRY%%/*}" ) || log_warn "镜像仓库登录未完成"
        tty_pause
        ;;
      0|q|exit)
        log_info "已退出向导"
        exit 0
        ;;
      *)
        log_warn "无效输入: ${sel}"
        ;;
    esac
  done
}

main() {
  local cmd="${1:-}"
  if [ "$cmd" = "--dir" ] && [ $# -ge 2 ]; then
    INSTALL_ROOT="$2"
    shift 2
    cmd="${1:-}"
  fi
  if [ -z "$cmd" ] || [ "$cmd" = "menu" ]; then
    shift || true
    while [ $# -gt 0 ]; do
      case "$1" in
        --dir) INSTALL_ROOT="$2"; shift 2 ;;
        -h|--help) usage; exit 0 ;;
        *) shift ;;
      esac
    done
    interactive_menu
    exit 0
  fi
  if [ "$cmd" = "-h" ] || [ "$cmd" = "--help" ]; then
    usage
    exit 0
  fi
  shift
  case "$cmd" in
    node)
      if [ $# -eq 0 ] && has_tty; then
        install_node "__interactive__"
      else
        install_node "$@"
      fi
      ;;
    center)
      if [ $# -eq 0 ] && has_tty; then
        install_center "__interactive__"
      else
        install_center "$@"
      fi
      ;;
    update|status|logs|uninstall) manage_service "$cmd" "$@" ;;
    *) die "未知命令: ${cmd}（直接运行进入交互菜单，或使用 node | center | update | status | logs | uninstall）" ;;
  esac
}

main "$@"
