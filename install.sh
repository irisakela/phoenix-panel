#!/usr/bin/env bash
# Phoenix panel installer.
#
#   curl -sSL https://raw.githubusercontent.com/sylphiras/phoenix-panel/main/install.sh | sudo bash
#
# Fresh install: installs MariaDB (unless you use your own database), creates
# the database, the configuration, an admin user, a systemd service and
# optionally an nginx site with a Let's Encrypt certificate.
#
# Existing Pterodactyl panel: Phoenix reuses its .env and database. Nothing
# in Pterodactyl's database is changed or deleted, so you can switch back.
#
# When run in a terminal it asks what to do: install (or update), uninstall,
# repair, install Wings on this server and connect it to the panel, or
# install the public demo (only on the official demo server).
#
# Updates back up the binary and the database first and go back to the
# previous version on their own if Phoenix does not start afterwards;
# --rollback does the same by hand.
# --install, --uninstall, --repair, --install-wings, --remove-wings and
# --demo skip that question; without a terminal it installs.
#
# Every question has a flag, so the script also works unattended; run it with
# --help to see them.
set -euo pipefail

REPO="sylphiras/phoenix-panel"
PREFIX="/usr/local/bin"
CONF_DIR="/etc/phoenix"
ENV_FILE="$CONF_DIR/.env"
# Let's Encrypt certificates when Phoenix serves HTTPS itself (no nginx).
ACME_CACHE="/var/lib/phoenix/certs"
SERVICE="phoenix"
RUN_USER="phoenix"
PTERO_ENV="/var/www/pterodactyl/.env"

# Options (flags override questions).
VERSION="latest"
DOMAIN=""
ADMIN_EMAIL=""
ADMIN_USER=""
ADMIN_PASSWORD=""
LE_EMAIL=""
TIMEZONE=""
MODE=""          # fresh | pterodactyl
USE_NGINX=""     # yes | no
USE_SSL=""       # yes | no
INSTALL_DB=""    # yes | no
DB_HOST="127.0.0.1"
DB_PORT="3306"
DB_NAME="phoenix"
DB_USER="phoenix"
DB_PASS=""
PORT="8080"
FROM_SOURCE="no"
ASSUME_YES="no"
ACTION=""        # install | uninstall | repair
DISABLE_PTERO="" # yes | no: switch off an existing Pterodactyl panel
WIPE_DB=""       # yes | no: empty a database left over from an earlier install
RESET_ADMIN=""   # yes | no: reset an administrator left over from an earlier install
PTERO_MARKER="/var/lib/phoenix/.pterodactyl-disabled"

# Wings on this server (see setup_wings).
WINGS=""          # yes | no: also install Wings after installing Phoenix
WINGS_VERSION="latest"
WINGS_NAME=""
WINGS_LOCATION=""
WINGS_FQDN=""
WINGS_PORT=""
WINGS_SFTP_PORT="2022"
WINGS_IP=""
WINGS_ALLOCATIONS=""
WINGS_BIN="/usr/local/bin/wings"
WINGS_CONF="/etc/pterodactyl/config.yml"
WINGS_MARKER="/var/lib/phoenix/.wings-installed"

# Public demo (see setup_demo). Only the official demo server may run it:
# `phoenix demo:check` compares a hash of this server's public address.
DEMO=""           # yes: install Phoenix as the public, read-only demo
DEMO_USER="demo"
DEMO_PASSWORD="Demo1234"

# ---- Output helpers ----

if [ -t 1 ]; then
  C_RESET=$'\033[0m' C_BOLD=$'\033[1m' C_DIM=$'\033[2m' C_RED=$'\033[31m' C_GREEN=$'\033[32m' C_ORANGE=$'\033[38;5;208m'
else
  C_RESET="" C_BOLD="" C_DIM="" C_RED="" C_GREEN="" C_ORANGE=""
fi

info() { printf '%s==>%s %s\n' "$C_ORANGE" "$C_RESET" "$*"; }
ok() { printf '%s✓%s %s\n' "$C_GREEN" "$C_RESET" "$*"; }
warn() { printf '%s!%s %s\n' "$C_ORANGE" "$C_RESET" "$*" >&2; }
die() { printf '%serror:%s %s\n' "$C_RED" "$C_RESET" "$*" >&2; exit 1; }

# Questions read from the terminal even when the script is piped into bash.
TTY=""
if [ -r /dev/tty ] && (: </dev/tty) 2>/dev/null; then TTY=/dev/tty; fi

ask() { # ask VAR "Question" "default"
  local __var=$1 __q=$2 __def=${3-} __reply=""
  if [ -n "${!__var}" ]; then return; fi
  if [ "$ASSUME_YES" = yes ] || [ -z "$TTY" ]; then
    [ -n "$__def" ] || die "$__q: no value given (pass the matching flag, see --help)"
    printf -v "$__var" '%s' "$__def"
    return
  fi
  while :; do
    if [ -n "$__def" ]; then
      printf '%s %s[%s]%s: ' "$__q" "$C_DIM" "$__def" "$C_RESET" >"$TTY"
    else
      printf '%s: ' "$__q" >"$TTY"
    fi
    IFS= read -r __reply <"$TTY" || true
    __reply=${__reply:-$__def}
    [ -n "$__reply" ] && break
  done
  printf -v "$__var" '%s' "$__reply"
}

ask_secret() { # ask_secret VAR "Question"
  local __var=$1 __q=$2 __ans=""
  if [ -n "${!__var}" ]; then return; fi
  [ -n "$TTY" ] && [ "$ASSUME_YES" != yes ] || return 0
  printf '%s: ' "$__q" >"$TTY"
  IFS= read -rs __ans <"$TTY" || true
  printf '\n' >"$TTY"
  printf -v "$__var" '%s' "$__ans"
}

yes_no() { # yes_no VAR "Question" default(yes|no)
  local __var=$1 __q=$2 __def=$3 __yn=""
  if [ -n "${!__var}" ]; then return; fi
  ask __yn "$__q (yes/no)" "$__def"
  case "${__yn,,}" in y | yes) printf -v "$__var" yes ;; *) printf -v "$__var" no ;; esac
}

usage() {
  cat <<EOF
Phoenix installer

Usage: install.sh [options]

  --version TAG            release to install (default: latest)
  --from-source            build from source instead (needs Go and Node.js)
  --mode fresh|pterodactyl install on a new database, or reuse an existing
                           Pterodactyl panel's .env and database
  --pterodactyl-env PATH   Pterodactyl .env to reuse (default $PTERO_ENV)
  --disable-pterodactyl / --keep-pterodactyl-running
                           keep an existing Pterodactyl panel installed but
                           switch off its nginx site, queue worker and cron
                           job so Phoenix takes its place (default: ask)
  --wipe-db / --keep-db    empty, or keep, a database left over from an
                           earlier Phoenix install (default: ask, or keep)
  --domain NAME            the panel's domain, e.g. panel.example.com
  --port N                 local port Phoenix listens on (default $PORT)
  --timezone ZONE          e.g. Europe/Berlin (default: the system's)
  --nginx / --no-nginx     set up nginx as a reverse proxy
  --ssl / --no-ssl         serve the panel over HTTPS with a free Let's
                           Encrypt certificate (default: yes for a domain
                           name; an IP address stays on http). With nginx,
                           certbot gets it; without, Phoenix serves ports
                           80 and 443 itself
  --le-email ADDRESS       e-mail for Let's Encrypt
  --install-db / --no-install-db
                           install MariaDB locally (fresh installs)
  --db-host, --db-port, --db-name, --db-user, --db-password
                           database to use (fresh installs)
  --admin-email, --admin-username, --admin-password
                           the first administrator (fresh installs)
  --wings / --no-wings     also install Wings (Docker and the Pterodactyl
                           daemon) on this server and connect it to the
                           panel as a node (default: ask, or no with --yes)
  --wings-version TAG      Wings release (default: latest)
  --wings-name NAME        node name (default: the host name)
  --wings-location SHORT   location, created if missing (default: local)
  --wings-fqdn NAME        address browsers use to reach Wings (default: the
                           panel's domain)
  --wings-port N           Wings API port (default: 8080, or 8443 when the
                           panel uses 8080)
  --wings-sftp-port N      Wings SFTP port (default 2022)
  --wings-ip ADDRESS       IP for game server ports (default: this server's)
  --wings-ports LIST       game server ports, e.g. 25565-25575,27015
                           (default 25565-25575)
  -y, --yes                accept the defaults for every question
  --install                install Phoenix, or update it if it is installed
  --uninstall              remove the Phoenix service, binary and nginx site
                           (keeps the database)
  --repair                 reinstall the binary, rewrite the service, fix file
                           permissions, run migrations and restart Phoenix
  --rollback               go back to the version before the last update
                           (asks whether to restore its database backup too)
  --install-wings          install Wings on this server and connect it to the
                           installed panel (or repair it if it is connected)
  --remove-wings           remove Wings from this server (keeps Docker and
                           the server files)
  --demo                   install (or update) Phoenix as the public demo
                           with a read-only demo account shown on the login
                           page; only works on the official demo server
  --demo-username NAME     the demo account (default $DEMO_USER)
  --demo-password PASS     its password, shown publicly (default $DEMO_PASSWORD)
  -h, --help               show this help
EOF
}

while [ $# -gt 0 ]; do
  case "$1" in
    --version) VERSION=$2; shift ;;
    --from-source) FROM_SOURCE=yes ;;
    --mode) MODE=$2; shift ;;
    --pterodactyl-env) PTERO_ENV=$2; shift ;;
    --disable-pterodactyl) DISABLE_PTERO=yes ;;
    --keep-pterodactyl-running) DISABLE_PTERO=no ;;
    --wipe-db) WIPE_DB=yes ;;
    --keep-db) WIPE_DB=no ;;
    --domain) DOMAIN=$2; shift ;;
    --port) PORT=$2; shift ;;
    --timezone) TIMEZONE=$2; shift ;;
    --nginx) USE_NGINX=yes ;;
    --no-nginx) USE_NGINX=no ;;
    --ssl) USE_SSL=yes ;;
    --no-ssl) USE_SSL=no ;;
    --le-email) LE_EMAIL=$2; shift ;;
    --install-db) INSTALL_DB=yes ;;
    --no-install-db) INSTALL_DB=no ;;
    --db-host) DB_HOST=$2; shift ;;
    --db-port) DB_PORT=$2; shift ;;
    --db-name) DB_NAME=$2; shift ;;
    --db-user) DB_USER=$2; shift ;;
    --db-password) DB_PASS=$2; shift ;;
    --admin-email) ADMIN_EMAIL=$2; shift ;;
    --admin-username) ADMIN_USER=$2; shift ;;
    --admin-password) ADMIN_PASSWORD=$2; shift ;;
    -y | --yes) ASSUME_YES=yes ;;
    --install) ACTION=install ;;
    --uninstall) ACTION=uninstall ;;
    --repair) ACTION=repair ;;
    --rollback) ACTION=rollback ;;
    --install-wings) ACTION=wings ;;
    --remove-wings) ACTION=remove-wings ;;
    --demo) ACTION=install; DEMO=yes ;;
    --demo-username) DEMO_USER=$2; shift ;;
    --demo-password) DEMO_PASSWORD=$2; shift ;;
    --wings) WINGS=yes ;;
    --no-wings) WINGS=no ;;
    --wings-version) WINGS_VERSION=$2; shift ;;
    --wings-name) WINGS_NAME=$2; shift ;;
    --wings-location) WINGS_LOCATION=$2; shift ;;
    --wings-fqdn) WINGS_FQDN=$2; shift ;;
    --wings-port) WINGS_PORT=$2; shift ;;
    --wings-sftp-port) WINGS_SFTP_PORT=$2; shift ;;
    --wings-ip) WINGS_IP=$2; shift ;;
    --wings-ports) WINGS_ALLOCATIONS=$2; shift ;;
    -h | --help) usage; exit 0 ;;
    *) usage; die "unknown option $1" ;;
  esac
  shift
done

# ---- Checks ----

[ "$(id -u)" -eq 0 ] || die "run this script as root (for example with sudo)"
[ -r /etc/os-release ] || die "cannot detect the operating system (/etc/os-release is missing)"
# Read os-release in a subshell: it defines VERSION (e.g. "24.04.3 LTS (Noble
# Numbat)"), which would otherwise overwrite the release to download.
os_field() { (. /etc/os-release && eval "printf '%s' \"\${$1:-}\""); }
OS_ID=$(os_field ID)
OS_ID_LIKE=$(os_field ID_LIKE)
OS_NAME=$(os_field PRETTY_NAME)
case "$OS_ID:$OS_ID_LIKE" in
  ubuntu:* | debian:* | *:*debian*) PKG=apt ;;
  rhel:* | rocky:* | almalinux:* | centos:* | fedora:* | *:*rhel* | *:*fedora*) PKG=dnf ;;
  *) die "unsupported system ${OS_NAME:-unknown}; Phoenix supports Debian, Ubuntu and RHEL-compatible systems" ;;
esac
case "$(uname -m)" in
  x86_64 | amd64) ARCH=amd64 ;;
  aarch64 | arm64) ARCH=arm64 ;;
  *) die "unsupported CPU architecture $(uname -m) (amd64 and arm64 are supported)" ;;
esac
command -v systemctl >/dev/null || die "systemd is required"

pkg_install() {
  if [ "$PKG" = apt ]; then
    DEBIAN_FRONTEND=noninteractive apt-get install -y -qq "$@" >/dev/null
  else
    dnf install -y -q "$@" >/dev/null
  fi
}

pkg_update_once() {
  if [ "$PKG" = apt ] && [ -z "${APT_UPDATED:-}" ]; then
    apt-get update -qq >/dev/null
    APT_UPDATED=1
  fi
}

need() { # need command package
  command -v "$1" >/dev/null && return
  pkg_update_once
  pkg_install "$2"
}

random_password() { tr -dc 'A-Za-z0-9' </dev/urandom | head -c "${1:-32}" || true; }

printf '\n%s  Phoenix%s — a modern panel for Pterodactyl Wings\n\n' "$C_BOLD$C_ORANGE" "$C_RESET"

phx() { "$PREFIX/phoenix" -env "$ENV_FILE" "$@"; }

env_value() { grep -E "^$1=" "$2" 2>/dev/null | tail -n1 | cut -d= -f2- | sed -e 's/^"//' -e 's/"$//' || true; }

# ---- Wings (the Pterodactyl daemon) on this server ----

wings_present() { [ -x "$WINGS_BIN" ] || [ -f "$WINGS_CONF" ] || [ -f /etc/systemd/system/wings.service ]; }

port_in_use() { # port_in_use port
  command -v ss >/dev/null || return 1
  [ -n "$(ss -Hltn "sport = :$1" 2>/dev/null)" ]
}

primary_ip() {
  local ip
  ip=$(ip -4 route get 1.1.1.1 2>/dev/null | awk '{for (i = 1; i < NF; i++) if ($i == "src") {print $(i + 1); exit}}')
  [ -n "$ip" ] || ip=$(hostname -I 2>/dev/null | awk '{print $1}')
  printf '%s' "$ip"
}

panel_port() { local l; l=$(env_value PHOENIX_LISTEN "$ENV_FILE"); l=${l##*:}; printf '%s' "${l:-8080}"; }
# set_env KEY VALUE: sets KEY in the panel's .env, keeping its owner and mode.
set_env() {
  local tmp
  tmp=$(mktemp)
  { grep -v -E "^$1=" "$ENV_FILE" 2>/dev/null || true; printf '%s=%s\n' "$1" "$2"; } >"$tmp"
  cat "$tmp" >"$ENV_FILE"
  rm -f "$tmp"
}
# builtin_tls: Phoenix serves HTTPS itself (no nginx in front).
builtin_tls() { [ "$(env_value PHOENIX_TLS_ACME "$ENV_FILE")" = true ] || [ -n "$(env_value PHOENIX_TLS_CERT "$ENV_FILE")" ]; }

# The node commands arrived after release 1.1.1.
phx_has_node_commands() { phx help 2>&1 | grep -q 'node:make'; }

install_docker() {
  if command -v docker >/dev/null; then
    systemctl enable --now docker >/dev/null 2>&1 || true
    ok "Docker is installed ($(docker --version 2>/dev/null | sed 's/^Docker version //; s/,.*//'))"
    return
  fi
  info "Installing Docker"
  need curl curl
  if [ "$PKG" = apt ]; then
    curl -fsSL https://get.docker.com/ | CHANNEL=stable sh >/dev/null 2>&1 || die "Docker could not be installed; see https://docs.docker.com/engine/install/"
  else
    local repo=centos
    case "$OS_ID" in fedora) repo=fedora ;; rhel) repo=rhel ;; esac
    dnf install -y -q dnf-plugins-core >/dev/null 2>&1 || true
    dnf config-manager --add-repo "https://download.docker.com/linux/$repo/docker-ce.repo" >/dev/null 2>&1 ||
      dnf config-manager addrepo --from-repofile="https://download.docker.com/linux/$repo/docker-ce.repo" >/dev/null 2>&1 || true
    pkg_install docker-ce docker-ce-cli containerd.io || die "Docker could not be installed; see https://docs.docker.com/engine/install/"
  fi
  systemctl enable --now docker >/dev/null 2>&1 || die "Docker was installed but does not start; see 'journalctl -u docker -n 50'"
  ok "Installed Docker"
}

install_wings_binary() {
  local tmp
  tmp=$(mktemp -d)
  need curl curl
  info "Downloading Wings ($WINGS_VERSION, linux-$ARCH)"
  local base="https://github.com/pterodactyl/wings/releases/latest/download"
  [ "$WINGS_VERSION" != latest ] && base="https://github.com/pterodactyl/wings/releases/download/$WINGS_VERSION"
  if ! curl -fsSL "$base/wings_linux_$ARCH" -o "$tmp/wings"; then rm -rf "$tmp"; die "could not download Wings from $base"; fi
  # Replacing a running binary in place fails with "text file busy".
  install -m 0755 "$tmp/wings" "$WINGS_BIN.new" && mv -f "$WINGS_BIN.new" "$WINGS_BIN"
  rm -rf "$tmp"
  ok "Installed $("$WINGS_BIN" --version 2>/dev/null | head -n1 || echo Wings)"
}

write_wings_service() {
  # The unit from Pterodactyl's documentation.
  cat >/etc/systemd/system/wings.service <<EOF
[Unit]
Description=Pterodactyl Wings Daemon
After=docker.service
Requires=docker.service
PartOf=docker.service

[Service]
User=root
WorkingDirectory=/etc/pterodactyl
LimitNOFILE=4096
PIDFile=/var/run/wings/daemon.pid
ExecStart=$WINGS_BIN
Restart=on-failure
StartLimitInterval=180
StartLimitBurst=30
RestartSec=5s

[Install]
WantedBy=multi-user.target
EOF
  systemctl daemon-reload
}

# Wings reads its certificate once at start, so restart it when certbot renews.
write_wings_renew_hook() {
  [ -d /etc/letsencrypt ] || return 0
  install -d -m 0755 /etc/letsencrypt/renewal-hooks/deploy
  cat >/etc/letsencrypt/renewal-hooks/deploy/phoenix-wings.sh <<'EOF'
#!/bin/sh
# Added by the Phoenix installer: Wings loads its certificate only at start.
systemctl try-restart wings
EOF
  chmod 0755 /etc/letsencrypt/renewal-hooks/deploy/phoenix-wings.sh
}

open_firewall() { # open_firewall port... (tcp; ranges as 25565-25575 are tcp and udp)
  local p
  if command -v ufw >/dev/null && ufw status 2>/dev/null | grep -q '^Status: active'; then
    for p in "$@"; do
      case "$p" in
        *-*) ufw allow "${p/-/:}/tcp" >/dev/null; ufw allow "${p/-/:}/udp" >/dev/null ;;
        *) ufw allow "$p/tcp" >/dev/null ;;
      esac
    done
    ok "Opened ports $* in ufw"
  elif command -v firewall-cmd >/dev/null && firewall-cmd --state >/dev/null 2>&1; then
    for p in "$@"; do
      firewall-cmd --permanent --add-port="$p/tcp" >/dev/null
      case "$p" in *-*) firewall-cmd --permanent --add-port="$p/udp" >/dev/null ;; esac
    done
    firewall-cmd --reload >/dev/null
    ok "Opened ports $* in firewalld"
  fi
}

# yaml_get a.b.c: a value from Wings' config.yml (two-space indents, as
# Wings and the panel write it).
yaml_get() {
  awk -v want="$1" '
    /^[[:space:]]*(#|$)/ {next}
    {
      match($0, /^ */); lvl = int(RLENGTH / 2); line = substr($0, RLENGTH + 1)
      if (line ~ /^- /) next
      key = line; sub(/:.*/, "", key)
      val = ""; if (index(line, ":")) val = substr(line, index(line, ":") + 1)
      sub(/^[[:space:]]+/, "", val); sub(/[[:space:]]+$/, "", val)
      path[lvl] = key; p = path[0]; for (i = 1; i <= lvl; i++) p = p "." path[i]
      if (p == want) { gsub(/^["\047]|["\047]$/, "", val); print val; exit }
    }' "$WINGS_CONF" 2>/dev/null
}

# start_wings: (re)start Wings and wait until it answers with this node's
# token, which is what the panel does to show the node as online.
start_wings() {
  systemctl enable wings >/dev/null 2>&1
  systemctl restart wings
  local host port scheme=http code="" shown
  host=$(yaml_get api.host)
  port=$(yaml_get api.port)
  port=${port:-8080}
  [ "$(yaml_get api.ssl.enabled)" = true ] && scheme=https
  case "$host" in "" | 0.0.0.0 | "::" | "[::]") host=127.0.0.1 ;; esac
  shown=${WINGS_FQDN:-$host}
  for _ in $(seq 1 30); do
    code=$(curl -sk -o /dev/null -w '%{http_code}' --max-time 3 -H "Authorization: Bearer $(yaml_get token_id).$(yaml_get token)" \
      -H 'Accept: application/json' "$scheme://$host:$port/api/system" 2>/dev/null || true)
    if [ "$code" = 200 ]; then
      ok "Wings is running and answers on $scheme://$shown:$port"
      return 0
    fi
    sleep 1
  done
  warn "Wings did not answer on $scheme://$shown:$port within 30 seconds (last status ${code:-none}); see 'journalctl -u wings -n 50'"
  return 1
}

# Point Wings at this panel when its config.yml still names another address.
fix_wings_remote() {
  local url remote
  url=$(env_value APP_URL "$ENV_FILE")
  url=${url%/}
  remote=$(yaml_get remote)
  remote=${remote%/}
  [ -n "$url" ] && [ -n "$remote" ] && [ "$url" != "$remote" ] || return 0
  warn "Wings sends its updates to $remote, but the panel's address is $url"
  local fix=""
  yes_no fix "Point Wings at $url" yes
  if [ "$fix" = yes ]; then
    cp -p "$WINGS_CONF" "$WINGS_CONF.bak-phoenix"
    sed -i "s#^remote:.*#remote: $url#" "$WINGS_CONF"
    ok "Wings now uses $url (the old config is in $WINGS_CONF.bak-phoenix)"
  fi
}

# Repair: Docker running, Wings binary and service in place, pointed at this
# panel, restarted. Only replaces a binary and unit this installer created.
repair_wings() {
  info "Repairing Wings"
  install_docker
  if [ -f "$WINGS_MARKER" ] || [ ! -x "$WINGS_BIN" ]; then
    install_wings_binary
  fi
  if [ -f "$WINGS_MARKER" ] || ! systemctl cat wings >/dev/null 2>&1; then
    write_wings_service
    ok "Rewrote the wings service"
  fi
  [ -f "$WINGS_CONF" ] || { warn "$WINGS_CONF is missing; choose Wings in this installer to connect it again"; return 1; }
  chmod 0600 "$WINGS_CONF"
  fix_wings_remote
  start_wings
}

setup_wings() {
  [ -x "$PREFIX/phoenix" ] && [ -f "$ENV_FILE" ] || die "install Phoenix first: Wings is connected to the panel on this server"
  if ! phx_has_node_commands; then
    warn "This Phoenix release cannot create nodes yet. Update Phoenix (or run this installer with --from-source), then choose Wings again"
    return 1
  fi
  case "$(systemd-detect-virt 2>/dev/null || true)" in
    openvz | lxc | lxc-libvirt) warn "This server is an $(systemd-detect-virt) container; Docker, and so Wings, often does not work in one. Pterodactyl recommends a KVM or dedicated server." ;;
  esac

  # Wings already set up here (for example by Pterodactyl).
  if [ -f "$WINGS_CONF" ]; then
    local uuid
    uuid=$(yaml_get uuid)
    if [ -n "$uuid" ] && phx node:list 2>/dev/null | awk -v u="$uuid" '$2 == u {f = 1} END {exit !f}'; then
      info "Wings on this server is already a node of this panel ($(phx node:list | awk -v u="$uuid" '$2 == u {$1 = $2 = ""; sub(/^ +/, ""); print}'))"
      repair_wings
      return
    fi
    warn "Wings on this server ($WINGS_CONF) belongs to a node this panel does not know, probably from another panel."
    warn "A new node takes its place: game servers it runs keep their files in /var/lib/pterodactyl but will not show in Phoenix."
    local replace=""
    yes_no replace "Replace its configuration with a new node in Phoenix (the old one is backed up)" no
    [ "$replace" = yes ] || { warn "Left Wings as it is"; return 1; }
  fi

  local url panel_scheme panel_host
  url=$(env_value APP_URL "$ENV_FILE")
  panel_scheme=${url%%://*}
  panel_host=${url#*://}
  panel_host=${panel_host%%/*}
  panel_host=${panel_host%%:*}

  info "Setting up Wings on this server"
  ask WINGS_NAME "Node name" "$(hostname -s 2>/dev/null || echo local)"
  ask WINGS_LOCATION "Location short code (created if missing)" "local"
  ask WINGS_FQDN "Address browsers use to reach Wings (domain or IP)" "$panel_host"
  local scheme=http
  if [ "$panel_scheme" = https ]; then
    # An https panel can only talk to Wings over https (browsers block ws://
    # from https pages), so Wings needs a certificate for its address.
    if [[ "$WINGS_FQDN" =~ ^[0-9.]+$ ]]; then
      warn "The panel uses https but Wings would be reached by IP address, which no certificate covers; the server console will not connect from the panel. Use a domain name for Wings."
    else
      local live="/etc/letsencrypt/live/$WINGS_FQDN"
      if [ ! -f "$live/fullchain.pem" ] && ! command -v certbot >/dev/null && builtin_tls; then
        pkg_update_once
        pkg_install certbot || true
      fi
      if [ ! -f "$live/fullchain.pem" ] && command -v certbot >/dev/null; then
        info "Requesting a Let's Encrypt certificate for $WINGS_FQDN"
        if command -v nginx >/dev/null && systemctl is-active nginx >/dev/null 2>&1; then
          certbot certonly --nginx --non-interactive --agree-tos --register-unsafely-without-email -d "$WINGS_FQDN" >/dev/null 2>&1 || true
        elif builtin_tls && systemctl is-active "$SERVICE" >/dev/null 2>&1; then
          # Phoenix holds port 80; certbot keeps these hooks for renewals.
          certbot certonly --standalone --non-interactive --agree-tos --register-unsafely-without-email -d "$WINGS_FQDN" \
            --pre-hook "systemctl stop $SERVICE" --post-hook "systemctl start $SERVICE" >/dev/null 2>&1 || true
        elif ! port_in_use 80; then
          certbot certonly --standalone --non-interactive --agree-tos --register-unsafely-without-email -d "$WINGS_FQDN" >/dev/null 2>&1 || true
        fi
      fi
      if [ -f "$live/fullchain.pem" ]; then
        scheme=https
        ok "Wings uses the certificate in $live"
      else
        warn "No certificate for $WINGS_FQDN in $live, so Wings uses http and the server console will not connect from the https panel. Get one with 'certbot certonly --nginx -d $WINGS_FQDN', then choose Wings in this installer again."
      fi
    fi
  fi

  # Phoenix itself listens on 8080 by default, Wings' usual port.
  local def_port="" p
  for p in 8080 8443 8444 8445 8081; do
    [ "$p" = "$(panel_port)" ] && continue
    port_in_use "$p" && continue
    def_port=$p
    break
  done
  ask WINGS_PORT "Wings port" "${def_port:-8443}"
  [ "$WINGS_PORT" != "$(panel_port)" ] || die "port $WINGS_PORT is the panel's own port; choose another with --wings-port"
  if port_in_use "$WINGS_PORT" && ! systemctl is-active wings >/dev/null 2>&1; then
    die "port $WINGS_PORT is in use; choose another with --wings-port"
  fi
  if port_in_use "$WINGS_SFTP_PORT" && ! systemctl is-active wings >/dev/null 2>&1; then
    die "port $WINGS_SFTP_PORT (Wings' SFTP) is in use; choose another with --wings-sftp-port"
  fi
  ask WINGS_IP "IP address for game server ports" "$(primary_ip)"
  ask WINGS_ALLOCATIONS "Game server ports (e.g. 25565-25575,27015)" "25565-25575"

  install_docker
  install_wings_binary
  install -d -m 0755 /etc/pterodactyl /var/lib/pterodactyl/volumes

  local mem disk
  mem=$(awk '/^MemTotal:/ {printf "%d", $2 / 1024}' /proc/meminfo)
  disk=$(df -Pm /var/lib/pterodactyl | awk 'NR == 2 {print $4}')

  # Create the location (it may exist already), the node and its allocations.
  local out
  out=$(phx location:make --no-interaction --short "$WINGS_LOCATION" --long "This server" 2>&1) ||
    case "$out" in *"already exists"*) ;; *) printf '%s\n' "$out" >&2; die "could not create the location $WINGS_LOCATION" ;; esac
  local node_id
  node_id=$(phx node:make --no-interaction --print-id --name "$WINGS_NAME" --location "$WINGS_LOCATION" \
    --fqdn "$WINGS_FQDN" --scheme "$scheme" --memory "${mem:-1024}" --disk "${disk:-10240}" \
    --daemon-listen "$WINGS_PORT" --daemon-sftp "$WINGS_SFTP_PORT") || die "could not create the node"
  ok "Created node $WINGS_NAME (ID $node_id) in location $WINGS_LOCATION"
  local alias_flag=()
  [[ "$WINGS_FQDN" =~ ^[0-9.]+$ ]] || alias_flag=(--alias "$WINGS_FQDN")
  if phx allocation:make --no-interaction --node "$node_id" --ip "$WINGS_IP" --ports "$WINGS_ALLOCATIONS" "${alias_flag[@]}" >/dev/null; then
    ok "Added ports $WINGS_ALLOCATIONS on $WINGS_IP"
  else
    warn "could not add the ports $WINGS_ALLOCATIONS; add them under Admin > Nodes > $WINGS_NAME > Allocation"
  fi

  # Write config.yml straight from the panel.
  if [ -f "$WINGS_CONF" ]; then
    cp -p "$WINGS_CONF" "$WINGS_CONF.bak-phoenix-$(date +%Y%m%d%H%M%S)"
    ok "Backed up the old Wings configuration next to $WINGS_CONF"
  fi
  local tmpconf
  tmpconf=$(mktemp /etc/pterodactyl/.config.XXXXXX)
  phx node:configuration --format yaml "$node_id" >"$tmpconf" || { rm -f "$tmpconf"; die "could not write the Wings configuration"; }
  chmod 0600 "$tmpconf"
  mv -f "$tmpconf" "$WINGS_CONF"
  ok "Wrote $WINGS_CONF"
  [ "$scheme" = https ] && write_wings_renew_hook

  local alloc_list=()
  IFS=, read -ra alloc_list <<<"$WINGS_ALLOCATIONS"
  open_firewall "$WINGS_PORT" "$WINGS_SFTP_PORT" "${alloc_list[@]}"
  write_wings_service
  install -d -m 0755 "$(dirname "$WINGS_MARKER")"
  printf '%s\n' "$(yaml_get uuid)" >"$WINGS_MARKER"
  if start_wings; then
    WINGS_DONE="$scheme://$WINGS_FQDN:$WINGS_PORT (node $WINGS_NAME, SFTP port $WINGS_SFTP_PORT)"
  else
    WINGS_DONE="installed, but not answering yet: see 'journalctl -u wings -n 50'"
  fi
}

# remove_wings [panel]: stop and remove Wings; with "panel", also offer to
# delete its node from Phoenix. Docker and server files stay.
remove_wings() {
  if [ ! -f "$WINGS_MARKER" ] && wings_present; then
    warn "This Wings was not installed by the Phoenix installer (it may be Pterodactyl's)"
  fi
  info "Removing Wings"
  local uuid
  uuid=$(yaml_get uuid)
  systemctl disable --now wings >/dev/null 2>&1 || true
  rm -f /etc/systemd/system/wings.service "$WINGS_BIN" /etc/letsencrypt/renewal-hooks/deploy/phoenix-wings.sh
  systemctl daemon-reload
  if [ -f "$WINGS_CONF" ]; then
    mv -f "$WINGS_CONF" "$WINGS_CONF.removed-by-phoenix"
    ok "Moved the Wings configuration to $WINGS_CONF.removed-by-phoenix"
  fi
  if [ "${1:-}" = panel ] && [ -n "$uuid" ] && [ -x "$PREFIX/phoenix" ] && [ -f "$ENV_FILE" ] && phx_has_node_commands &&
    phx node:list 2>/dev/null | awk -v u="$uuid" '$2 == u {f = 1} END {exit !f}'; then
    local del=""
    yes_no del "Also delete this node from the panel (only works when it has no servers)" yes
    if [ "$del" = yes ]; then
      if out=$(phx node:delete --no-interaction "$uuid" 2>&1); then ok "Deleted the node from the panel"; else warn "${out#phoenix: }"; fi
    fi
  fi
  rm -f "$WINGS_MARKER"
  ok "Wings removed. Docker, its containers and the server files in /var/lib/pterodactyl were kept."
}

# ---- What to do ----

if [ -z "$ACTION" ]; then
  if [ -n "$TTY" ] && [ "$ASSUME_YES" != yes ]; then
    installed=""
    [ -x "$PREFIX/phoenix" ] && [ -f "$ENV_FILE" ] && installed=yes
    if [ -n "$installed" ]; then
      printf '  1) Update      %sdownload the latest release and restart%s\n' "$C_DIM" "$C_RESET" >"$TTY"
    else
      printf '  1) Install\n' >"$TTY"
    fi
    printf '  2) Uninstall   %sremove the service, binary and nginx site; keeps the database%s\n' "$C_DIM" "$C_RESET" >"$TTY"
    printf '  3) Repair      %sreinstall the binary and service, fix permissions, restart%s\n' "$C_DIM" "$C_RESET" >"$TTY"
    if wings_present; then
      printf '  4) Wings       %scheck Wings on this server is connected to the panel, and repair it%s\n' "$C_DIM" "$C_RESET" >"$TTY"
      printf '  5) Remove Wings %sstop and remove Wings; keeps Docker and server files%s\n' "$C_DIM" "$C_RESET" >"$TTY"
      demo_choice=6
    else
      printf '  4) Wings       %sinstall Docker and Wings here and connect them to the panel as a node%s\n' "$C_DIM" "$C_RESET" >"$TTY"
      demo_choice=5
    fi
    printf '  %s) Public demo %sinstall a read-only demo for the public; official demo server only%s\n\n' "$demo_choice" "$C_DIM" "$C_RESET" >"$TTY"
    choice=""
    while :; do
      ask choice "Choose an option" 1
      case "${choice,,}" in
        1 | install | update) ACTION=install ;;
        2 | uninstall) ACTION=uninstall ;;
        3 | repair) ACTION=repair ;;
        4 | wings) ACTION=wings ;;
        "$demo_choice" | demo) ACTION=install; DEMO=yes ;;
        5 | remove-wings) if wings_present; then ACTION=remove-wings; else warn "Wings is not installed here"; choice=""; continue; fi ;;
        *) warn "enter a number from the list"; choice=""; continue ;;
      esac
      break
    done
    printf '\n' >"$TTY"
  else
    ACTION=install
  fi
fi

# ---- Wings only ----

if [ "$ACTION" = wings ]; then
  WINGS_DONE=""
  setup_wings || exit 1
  if [ -n "$WINGS_DONE" ]; then
    printf '\n%sWings is connected.%s\n\n  Node:    %s\n' "$C_BOLD$C_GREEN" "$C_RESET" "$WINGS_DONE"
    printf '  Ports:   %s on %s for game servers\n' "$WINGS_ALLOCATIONS" "$WINGS_IP"
    printf '  Config:  %s\n  Logs:    journalctl -u wings -f\n' "$WINGS_CONF"
    printf '  Open the Wings, SFTP and game ports in any firewall outside this server (cloud security groups).\n\n'
  fi
  exit 0
fi

if [ "$ACTION" = remove-wings ]; then
  wings_present || { ok "Wings is not installed here"; exit 0; }
  if [ -n "$TTY" ] && [ "$ASSUME_YES" != yes ]; then
    confirm=""
    yes_no confirm "Remove Wings from this server (game servers stop being managed)" no
    [ "$confirm" = yes ] || die "cancelled; nothing was changed"
  fi
  remove_wings panel
  exit 0
fi

# ---- Uninstall ----

if [ "$ACTION" = uninstall ]; then
  if [ ! -e "$PREFIX/phoenix" ] && [ ! -e "/etc/systemd/system/$SERVICE.service" ]; then
    warn "Phoenix does not look installed here; removing whatever is left"
  fi
  if [ -n "$TTY" ] && [ "$ASSUME_YES" != yes ]; then
    confirm=""
    yes_no confirm "Remove Phoenix from this server" no
    [ "$confirm" = yes ] || die "cancelled; nothing was changed"
  fi
  if [ -f "$WINGS_MARKER" ] && wings_present; then
    rm_wings=""
    yes_no rm_wings "Also remove Wings, which this installer set up (keeps Docker and the server files)" no
    [ "$rm_wings" = yes ] && remove_wings
  fi
  info "Removing Phoenix"
  systemctl disable --now "$SERVICE" >/dev/null 2>&1 || true
  rm -f "/etc/systemd/system/$SERVICE.service" "$PREFIX/phoenix"
  systemctl disable --now phoenix-update.path >/dev/null 2>&1 || true
  rm -f /etc/systemd/system/phoenix-update.path /etc/systemd/system/phoenix-update.service /usr/local/lib/phoenix/run-update
  rm -f /etc/nginx/sites-enabled/phoenix.conf /etc/nginx/sites-available/phoenix.conf /etc/nginx/conf.d/phoenix.conf
  systemctl daemon-reload
  # Undo what an install on top of Pterodactyl switched off.
  for f in /etc/nginx/sites-enabled/pterodactyl.conf.disabled-by-phoenix /etc/nginx/conf.d/pterodactyl.conf.disabled-by-phoenix; do
    if [ -e "$f" ]; then mv "$f" "${f%.disabled-by-phoenix}"; ok "Re-enabled Pterodactyl's nginx site ${f%.disabled-by-phoenix}"; fi
  done
  restore_pteroq=""
  [ -f "$PTERO_MARKER" ] && restore_pteroq=yes
  if crontab -l 2>/dev/null | grep -q '^# disabled by phoenix: '; then
    crontab -l 2>/dev/null | sed 's/^# disabled by phoenix: //' | crontab -
    ok "Re-enabled Pterodactyl's cron job"
    restore_pteroq=yes # older installers left no marker but always stopped pteroq too
  fi
  if [ -n "$restore_pteroq" ] && systemctl cat pteroq >/dev/null 2>&1; then
    systemctl enable --now pteroq >/dev/null 2>&1 && ok "Re-enabled Pterodactyl's queue worker (pteroq)"
  fi
  rm -f "$PTERO_MARKER"
  if command -v nginx >/dev/null && nginx -t >/dev/null 2>&1; then systemctl reload nginx || true; fi
  if [ -d "$CONF_DIR" ] && [ -n "$TTY" ] && [ "$ASSUME_YES" != yes ]; then
    remove_conf=""
    yes_no remove_conf "Also delete the configuration in $CONF_DIR (APP_KEY and database settings)" no
    if [ "$remove_conf" = yes ]; then
      # Without APP_KEY, encrypted data in the database cannot be read again,
      # so offer to drop a database that this installer created.
      db_name=$(grep -E '^DB_DATABASE=' "$ENV_FILE" 2>/dev/null | tail -n1 | cut -d= -f2- | tr -d '"' || true)
      ptero_db=$(grep -E '^DB_DATABASE=' "$PTERO_ENV" 2>/dev/null | tail -n1 | cut -d= -f2- | tr -d '"' || true)
      if [ -n "$db_name" ] && [ "$db_name" != "$ptero_db" ] && mysql -u root -e "USE \`$db_name\`" >/dev/null 2>&1; then
        drop_db=""
        yes_no drop_db "Also delete the database $db_name (all Phoenix users, servers and nodes)" no
        if [ "$drop_db" = yes ]; then
          mysql -u root -e "DROP DATABASE \`$db_name\`"
          ok "Deleted the database $db_name"
        fi
      fi
      rm -rf "$CONF_DIR"
      ok "Deleted $CONF_DIR"
    fi
  fi
  if [ "${drop_db:-}" = yes ]; then
    ok "Phoenix removed."
  else
    ok "Phoenix removed. The database was kept; drop it yourself if you no longer need it."
  fi
  exit 0
fi

# collab_location prints the nginx location for the file editor's live
# co-editing websocket, which must be passed on as an upgrade.
collab_location() {
  printf '%s\n' \
    '    # Live co-editing in the file editor uses a websocket.' \
    '    location ~ ^/api/client/servers/[^/]+/files/collab$ {' \
    "        proxy_pass http://127.0.0.1:$1;" \
    '        proxy_http_version 1.1;' \
    '        proxy_set_header Upgrade $http_upgrade;' \
    '        proxy_set_header Connection "upgrade";' \
    '        proxy_set_header Host $host;' \
    '        proxy_set_header X-Real-IP $remote_addr;' \
    '        proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;' \
    '        proxy_set_header X-Forwarded-Proto $scheme;' \
    '        proxy_read_timeout 1h;' \
    '    }'
}

# nginx_add_collab adds that location to a Phoenix nginx site written by an
# older installer (in every server block that proxies to Phoenix, including
# the one certbot turned into https), so updates get live co-editing too.
nginx_add_collab() {
  command -v nginx >/dev/null || return 0
  local site port
  for site in /etc/nginx/sites-available/phoenix.conf /etc/nginx/conf.d/phoenix.conf; do
    [ -f "$site" ] || continue
    grep -q 'files/collab' "$site" && continue
    port=$(grep -o 'proxy_pass http://127\.0\.0\.1:[0-9]*' "$site" | head -n 1 | grep -o '[0-9]*$')
    [ -n "$port" ] || continue
    cp -p "$site" "$site.phoenix-backup"
    BLOCK="$(collab_location "$port")" awk '/^[[:space:]]*location \/ \{/ { print ENVIRON["BLOCK"]; print "" } { print }' \
      "$site.phoenix-backup" >"$site"
    if nginx -t >/dev/null 2>&1; then
      rm -f "$site.phoenix-backup"
      systemctl reload nginx >/dev/null 2>&1 || true
      ok "Let live co-editing through nginx ($site)"
    else
      mv -f "$site.phoenix-backup" "$site"
      warn "Could not add the live co-editing websocket to $site; see the README's Live co-editing section"
    fi
  done
}

# ---- Get the binary ----

install_binary() {
  [ -n "${BINARY_DONE:-}" ] && return 0
  local tmp
  tmp=$(mktemp -d)
  trap 'rm -rf "$tmp"' RETURN
  if [ "$FROM_SOURCE" = yes ]; then
    command -v go >/dev/null || die "--from-source needs Go (https://go.dev/dl/)"
    command -v npm >/dev/null || die "--from-source needs Node.js 22 or newer"
    need git git
    need make make
    info "Building Phoenix from source"
    local ref=main
    [ "$VERSION" != latest ] && ref=$VERSION
    git clone -q --depth 1 --branch "$ref" "https://github.com/$REPO.git" "$tmp/src"
    make -C "$tmp/src" build >/dev/null
    install -m 0755 "$tmp/src/bin/phoenix" "$PREFIX/phoenix"
  else
    need curl curl
    local base="https://github.com/$REPO/releases/latest/download"
    [ "$VERSION" != latest ] && base="https://github.com/$REPO/releases/download/$VERSION"
    info "Downloading Phoenix ($VERSION, linux-$ARCH)"
    curl -fsSL "$base/phoenix-linux-$ARCH" -o "$tmp/phoenix" ||
      die "download failed. If no release exists yet, run the installer with --from-source"
    if curl -fsSL "$base/checksums.txt" -o "$tmp/checksums.txt" 2>/dev/null; then
      local want got
      want=$(awk -v f="phoenix-linux-$ARCH" '$2 == f {print $1}' "$tmp/checksums.txt")
      got=$(sha256sum "$tmp/phoenix" | awk '{print $1}')
      [ -z "$want" ] || [ "$want" = "$got" ] || die "checksum mismatch for the downloaded binary"
    fi
    install -m 0755 "$tmp/phoenix" "$PREFIX/phoenix"
  fi
  ok "Installed $("$PREFIX/phoenix" version)"
  BINARY_DONE=1
}

# With built-in HTTPS the service binds ports 80 and 443 and keeps its
# Let's Encrypt certificates in $ACME_CACHE.
service_tls_lines() {
  builtin_tls || return 0
  printf '%s\n' '# Built-in HTTPS: ports 80 and 443, and the Let'"'"'s Encrypt certificates.' \
    'AmbientCapabilities=CAP_NET_BIND_SERVICE' \
    'CapabilityBoundingSet=CAP_NET_BIND_SERVICE' \
    "ReadWritePaths=$ACME_CACHE"
}

write_service() {
  if builtin_tls; then install -d -m 0700 -o "$RUN_USER" -g "$RUN_USER" "$ACME_CACHE"; fi
cat >"/etc/systemd/system/$SERVICE.service" <<EOF
[Unit]
Description=Phoenix panel
After=network-online.target mariadb.service mysql.service
Wants=network-online.target

[Service]
User=$RUN_USER
Group=$RUN_USER
ExecStart=$PREFIX/phoenix -env $ENV_FILE serve
Restart=on-failure
RestartSec=5
NoNewPrivileges=true
ProtectSystem=strict
ProtectHome=true
PrivateTmp=true
ReadOnlyPaths=$CONF_DIR
# Uploaded extensions, and update requests from the admin Updates page.
ReadWritePaths=$CONF_DIR/extensions $UPDATE_REQUEST_DIR
$(service_tls_lines)

[Install]
WantedBy=multi-user.target
EOF
  install -d -m 0750 -o "$RUN_USER" -g "$RUN_USER" "$CONF_DIR/extensions"
  setup_updater
}

# ---- Updates from the admin area ----
#
# The panel runs without root, so it cannot update itself. It drops the
# version to install into $UPDATE_REQUEST_DIR; a systemd path unit notices
# and starts phoenix-update.service, which runs this installer as root and
# writes its progress to $UPDATE_STATUS_DIR for the Updates page to show.

UPDATE_REQUEST_DIR="/var/lib/phoenix/update-request"
UPDATE_STATUS_DIR="/var/lib/phoenix/update-status"
UPDATER="/usr/local/lib/phoenix/run-update"

setup_updater() {
  install -d -m 0755 /var/lib/phoenix
  install -d -m 0770 -o root -g "$RUN_USER" "$UPDATE_REQUEST_DIR"
  install -d -m 0750 -o root -g "$RUN_USER" "$UPDATE_STATUS_DIR"
  install -d -m 0755 "$(dirname "$UPDATER")"
  cat >"$UPDATER" <<EOF
#!/usr/bin/env bash
# Runs an update the admin Updates page asked for. Written by install.sh.
set -uo pipefail
req="$UPDATE_REQUEST_DIR/request"
out="$UPDATE_STATUS_DIR"
if [ ! -f "\$req" ] || [ -L "\$req" ]; then
  unlink "\$req" 2>/dev/null
  exit 0
fi
ver=\$(head -c 64 "\$req" | tr -d '[:space:]')
unlink "\$req"
# The request comes from the panel's user: accept a version and nothing else.
if ! printf '%s' "\$ver" | grep -Eq '^(latest|v?[0-9]+\.[0-9]+\.[0-9]+([.-][0-9A-Za-z.]+)?)\$'; then
  echo "refusing update request for version '\$ver'" >&2
  exit 1
fi
status() { # status state [exit_code]
  printf '{"state":"%s","version":"%s","started_at":"%s","finished_at":"%s","exit_code":%s}\n' \
    "\$1" "\$ver" "\$started" "\${finished:-}" "\${2:-null}" >"\$out/status.json.tmp"
  chmod 0640 "\$out/status.json.tmp"
  chgrp $RUN_USER "\$out/status.json.tmp"
  mv -f "\$out/status.json.tmp" "\$out/status.json"
}
started=\$(date -u +%Y-%m-%dT%H:%M:%SZ)
: >"\$out/log"
chmod 0640 "\$out/log"
chgrp $RUN_USER "\$out/log"
status running
ref=main
[ "\$ver" != latest ] && ref="\$ver"
code=0
if curl -fsSL "https://raw.githubusercontent.com/$REPO/\$ref/install.sh" -o "\$out/install.sh" >>"\$out/log" 2>&1; then
  bash "\$out/install.sh" --install --yes --version "\$ver" </dev/null >>"\$out/log" 2>&1 || code=\$?
else
  echo "could not download the installer for \$ver" >>"\$out/log"
  code=1
fi
finished=\$(date -u +%Y-%m-%dT%H:%M:%SZ)
if [ "\$code" -eq 0 ]; then status succeeded 0; else status failed "\$code"; fi
EOF
  chmod 0755 "$UPDATER"
  cat >/etc/systemd/system/phoenix-update.service <<EOF
[Unit]
Description=Phoenix update requested from the admin area

[Service]
Type=oneshot
ExecStart=$UPDATER
TimeoutStartSec=30min
EOF
  cat >/etc/systemd/system/phoenix-update.path <<EOF
[Unit]
Description=Watch for Phoenix update requests

[Path]
PathExists=$UPDATE_REQUEST_DIR/request

[Install]
WantedBy=multi-user.target
EOF
  : >"$UPDATE_STATUS_DIR/enabled"
  systemctl daemon-reload
  systemctl enable --now phoenix-update.path >/dev/null 2>&1 || warn "could not start phoenix-update.path: updates from the admin area are off"
}

ensure_user() {
  if ! id "$RUN_USER" >/dev/null 2>&1; then
    useradd --system --home-dir /var/lib/phoenix --create-home --shell /usr/sbin/nologin "$RUN_USER"
  fi
}

wait_healthy() { # wait_healthy port
  local url host
  if [ -f "$ENV_FILE" ] && builtin_tls; then
    # Ask by the panel's name, so the right certificate is used (the first
    # request may wait for Let's Encrypt to issue it).
    url=$(env_value APP_URL "$ENV_FILE")
    host=${url#*://}
    host=${host%%/*}
    host=${host%%:*}
    for _ in $(seq 1 60); do
      curl -fsSk --max-time 10 --resolve "$host:$1:127.0.0.1" "https://$host:$1/api/phoenix/health" >/dev/null 2>&1 && return 0
      sleep 1
    done
    return 1
  fi
  for _ in $(seq 1 20); do
    curl -fsS "http://127.0.0.1:$1/api/phoenix/health" >/dev/null 2>&1 && return 0
    sleep 0.5
  done
  return 1
}

# ---- Updates with a way back ----
#
# An update keeps the previous binary and a database dump. When Phoenix does
# not answer after the update, both are put back and the old version is
# started again, so a bad release never leaves the panel down.

BACKUP_DIR="/var/backups/phoenix"
KEEP_BACKUPS=3

db_dump_tool() { command -v mariadb-dump || command -v mysqldump || true; }
db_client_tool() { command -v mariadb || command -v mysql || true; }

# backup_database file: dumps the panel's database. Fails quietly (returns 1)
# when there is no dump tool or the dump fails.
backup_database() {
  local tool out=$1
  tool=$(db_dump_tool)
  [ -n "$tool" ] || { warn "mysqldump is not installed: the database is not backed up before the update"; return 1; }
  install -d -m 0700 "$BACKUP_DIR"
  if MYSQL_PWD=$(env_value DB_PASSWORD "$ENV_FILE") "$tool" --single-transaction --quick --routines --no-tablespaces \
      -h "$(env_value DB_HOST "$ENV_FILE")" -P "$(env_value DB_PORT "$ENV_FILE" | sed 's/^$/3306/')" \
      -u "$(env_value DB_USERNAME "$ENV_FILE")" "$(env_value DB_DATABASE "$ENV_FILE")" 2>/dev/null | gzip >"$out.tmp" &&
      [ -s "$out.tmp" ]; then
    mv -f "$out.tmp" "$out"
    chmod 0600 "$out"
    # Keep the newest few.
    find "$BACKUP_DIR" -maxdepth 1 -name 'phoenix-*.sql.gz' -printf '%T@ %p\n' | sort -rn | tail -n +$((KEEP_BACKUPS + 1)) | cut -d' ' -f2- | xargs -r rm -f
    return 0
  fi
  rm -f "$out.tmp"
  warn "the database backup failed: the update goes ahead without one"
  return 1
}

restore_database() { # restore_database file
  local tool
  tool=$(db_client_tool)
  [ -n "$tool" ] && [ -f "$1" ] || return 1
  gunzip -c "$1" | MYSQL_PWD=$(env_value DB_PASSWORD "$ENV_FILE") "$tool" \
    -h "$(env_value DB_HOST "$ENV_FILE")" -P "$(env_value DB_PORT "$ENV_FILE" | sed 's/^$/3306/')" \
    -u "$(env_value DB_USERNAME "$ENV_FILE")" "$(env_value DB_DATABASE "$ENV_FILE")"
}

panel_port() {
  local listen
  listen=$(env_value PHOENIX_LISTEN "$ENV_FILE")
  listen=${listen##*:}
  echo "${listen:-8080}"
}

# rollback_update dump: puts the previous binary (and database, when there is
# a dump) back and restarts.
rollback_update() {
  local dump=$1
  [ -x "$PREFIX/phoenix.previous" ] || { warn "there is no previous version to go back to"; return 1; }
  warn "Going back to the previous version"
  systemctl stop "$SERVICE" 2>/dev/null || true
  cp -fp "$PREFIX/phoenix.previous" "$PREFIX/phoenix"
  if [ -n "$dump" ]; then
    if restore_database "$dump"; then
      info "Restored the database from $dump"
    else
      warn "could not restore the database from $dump"
    fi
  fi
  systemctl restart "$SERVICE"
  wait_healthy "$(panel_port)"
}

update_install() {
  local stamp dump=""
  stamp=$(date +%Y%m%d-%H%M%S)
  cp -fp "$PREFIX/phoenix" "$PREFIX/phoenix.previous"
  info "Backing up the database"
  if backup_database "$BACKUP_DIR/phoenix-$stamp.sql.gz"; then
    dump="$BACKUP_DIR/phoenix-$stamp.sql.gz"
    ok "Database saved to $dump"
  fi
  install_binary
  chown root:"$RUN_USER" "$ENV_FILE" 2>/dev/null || true
  # Older installs lack the Updates page's helper and writable folders.
  write_service
  systemctl daemon-reload
  if ! phx migrate; then
    warn "The database migrations failed"
    if rollback_update "$dump"; then
      die "the update was undone and the previous version is running again; see the error above"
    fi
    die "the update failed and the previous version did not start; see 'journalctl -u $SERVICE -n 50'"
  fi
  nginx_add_collab
  systemctl restart "$SERVICE"
  if ! wait_healthy "$(panel_port)"; then
    warn "Phoenix did not answer on port $(panel_port) after the update"
    journalctl -u "$SERVICE" -n 20 --no-pager 2>/dev/null || true
    if rollback_update "$dump"; then
      die "the update was undone and the previous version is running again"
    fi
    die "the update failed and the previous version did not start; see 'journalctl -u $SERVICE -n 50'"
  fi
  ok "Phoenix updated and restarted"
}

disable_pterodactyl() {
  install -d -m 0755 "$(dirname "$PTERO_MARKER")"
  if systemctl is-enabled pteroq >/dev/null 2>&1 || systemctl is-active pteroq >/dev/null 2>&1; then
    systemctl disable --now pteroq >/dev/null 2>&1 || true
    touch "$PTERO_MARKER"
  fi
  if crontab -l 2>/dev/null | grep -q '^[^#].*artisan schedule:run'; then
    crontab -l 2>/dev/null | sed '/^[^#].*artisan schedule:run/ s/^/# disabled by phoenix: /' | crontab -
  fi
  # On a Pterodactyl-database install without nginx, Wings may still reach
  # the panel through Pterodactyl's site, so only switch it off when Phoenix
  # takes over nginx or the panels do not share a database.
  if [ "$USE_NGINX" = yes ] || [ "$MODE" = fresh ]; then
    for f in /etc/nginx/sites-enabled/pterodactyl.conf /etc/nginx/conf.d/pterodactyl.conf; do
      if [ -e "$f" ]; then mv "$f" "$f.disabled-by-phoenix"; fi
    done
    if [ "$USE_NGINX" != yes ] && command -v nginx >/dev/null && nginx -t >/dev/null 2>&1; then systemctl reload nginx || true; fi
  fi
  ok "Switched off Pterodactyl (its files and database are untouched; choose Uninstall in this installer to switch it back on)"
}

# ---- Public demo ----

# setup_demo creates the read-only demo account, switches demo mode on and
# restarts Phoenix. demo:enable checks again that this is the demo server.
setup_demo() {
  info "Setting up the public demo"
  phx demo:enable --username "$DEMO_USER" --password "$DEMO_PASSWORD" || die "could not set up the public demo"
  chown root:"$RUN_USER" "$ENV_FILE"
  chmod 0640 "$ENV_FILE"
  systemctl restart "$SERVICE"
  ok "Public demo is on: the login page shows the account $DEMO_USER"
}

# Check before changing anything that this server may run the demo. The
# check needs the Phoenix binary, so install it first and take it away again
# if it was not here before.
HAD_BINARY=""
[ -x "$PREFIX/phoenix" ] && HAD_BINARY=yes
if [ "$DEMO" = yes ]; then
  install_binary
  "$PREFIX/phoenix" help 2>&1 | grep -q 'demo:check' || die "this Phoenix release has no public demo mode; run the installer with a newer --version"
  info "Checking this is the official demo server"
  if ! "$PREFIX/phoenix" demo:check; then
    [ -z "$HAD_BINARY" ] && rm -f "$PREFIX/phoenix"
    die "the public demo can only be installed on the official Phoenix demo server. Choose Install for a normal panel."
  fi
fi

# A configuration left by an uninstall (which keeps it by default) holds the
# APP_KEY the database was encrypted with: reinstall on top of it.
if [ "$ACTION" = install ] && [ -z "$MODE" ] && [ -z "$HAD_BINARY" ] && grep -q '^APP_KEY=.\+' "$ENV_FILE" 2>/dev/null; then
  info "Found the configuration of an earlier install in $CONF_DIR: reinstalling with it"
  ACTION=repair
  if [ -f "$PTERO_ENV" ]; then
    yes_no DISABLE_PTERO "Keep Pterodactyl installed but switch it off (nginx site, queue worker, cron job) so Phoenix takes its place" yes
    if [ "$DISABLE_PTERO" = yes ]; then
      [ "$(env_value DB_DATABASE "$ENV_FILE")" = "$(env_value DB_DATABASE "$PTERO_ENV")" ] && MODE=pterodactyl || MODE=fresh
      ls /etc/nginx/sites-enabled/phoenix.conf /etc/nginx/conf.d/phoenix.conf >/dev/null 2>&1 && USE_NGINX=yes || USE_NGINX=no
      REINSTALL_DISABLE_PTERO=yes
    fi
  fi
fi

# ---- Repair ----

if [ "$ACTION" = rollback ]; then
  [ -x "$PREFIX/phoenix.previous" ] || die "there is no previous version to go back to"
  latest=$(find "$BACKUP_DIR" -maxdepth 1 -name 'phoenix-*.sql.gz' -printf '%T@ %p\n' 2>/dev/null | sort -rn | head -n1 | cut -d' ' -f2-)
  restore=""
  if [ -n "$latest" ]; then
    ans=""
    yes_no ans "Also restore the database from $latest? Changes made since then are lost" no
    [ "$ans" = yes ] && restore=$latest
  fi
  if rollback_update "$restore"; then
    ok "The previous version of Phoenix is running again"
    exit 0
  fi
  die "the previous version did not start; see 'journalctl -u $SERVICE -n 50'"
fi

if [ "$ACTION" = repair ]; then
  [ -f "$ENV_FILE" ] || die "Phoenix is not installed here ($ENV_FILE is missing); choose Install instead"
  info "Repairing Phoenix"
  ensure_user
  install_binary
  install -d -m 0750 -o root -g "$RUN_USER" "$CONF_DIR"
  chown root:"$RUN_USER" "$ENV_FILE"
  chmod 0640 "$ENV_FILE"
  ok "Fixed permissions on $CONF_DIR"
  write_service
  systemctl daemon-reload
  systemctl enable "$SERVICE" >/dev/null 2>&1
  ok "Rewrote the phoenix service"
  info "Running database migrations"
  phx migrate
  nginx_add_collab
  if command -v nginx >/dev/null && ls /etc/nginx/sites-enabled/phoenix.conf /etc/nginx/conf.d/phoenix.conf >/dev/null 2>&1; then
    if nginx -t >/dev/null 2>&1; then
      systemctl enable --now nginx >/dev/null 2>&1 || true
      systemctl reload nginx || true
      ok "nginx configuration is valid"
    else
      warn "nginx rejects its configuration; run 'nginx -t' to see why"
    fi
  fi
  systemctl restart "$SERVICE"
  [ -n "${REINSTALL_DISABLE_PTERO:-}" ] && disable_pterodactyl
  listen=$(env_value PHOENIX_LISTEN "$ENV_FILE")
  port=${listen##*:}
  if wait_healthy "${port:-8080}"; then
    ok "Phoenix is repaired and running"
  else
    warn "Phoenix did not answer on port ${port:-8080}; see 'journalctl -u $SERVICE -n 50'"
    exit 1
  fi
  if [ -f "$WINGS_MARKER" ] || systemctl cat wings >/dev/null 2>&1; then
    repair_wings || exit 1
  fi
  [ "$DEMO" = yes ] && setup_demo
  exit 0
fi

# ---- Update an existing install ----

if [ -n "$HAD_BINARY" ] && [ -f "$ENV_FILE" ] && [ -z "$MODE" ]; then
  info "Phoenix is already installed: updating it"
  update_install
  [ "$DEMO" = yes ] && setup_demo
  exit 0
fi

# ---- Questions ----

if [ -z "$MODE" ]; then
  if [ -f "$PTERO_ENV" ]; then
    info "Found a Pterodactyl panel at $(dirname "$PTERO_ENV")"
    ans=""
    yes_no ans "Use its database and settings? Servers, users and nodes keep working" yes
    if [ "$ans" = yes ]; then MODE=pterodactyl; else MODE=fresh; fi
  else
    MODE=fresh
  fi
fi
case "$MODE" in fresh | pterodactyl) ;; *) die "--mode must be fresh or pterodactyl" ;; esac

# Pterodactyl stays installed; its queue worker and cron would otherwise run
# schedules a second time, and its nginx site would keep answering.
if [ -f "$PTERO_ENV" ]; then
  if [ "$MODE" = pterodactyl ]; then
    yes_no DISABLE_PTERO "Switch off Pterodactyl's queue worker, cron job and (with nginx) its site so Phoenix takes its place" yes
  else
    yes_no DISABLE_PTERO "Keep Pterodactyl installed but switch it off (nginx site, queue worker, cron job) so Phoenix takes its place" yes
  fi
else
  DISABLE_PTERO=no
fi

default_tz=$(timedatectl show -p Timezone --value 2>/dev/null || true)
default_domain=$(hostname -f 2>/dev/null || hostname)
if [ "$MODE" = pterodactyl ]; then
  old_url=$(env_value APP_URL "$PTERO_ENV")
  old_tz=$(env_value APP_TIMEZONE "$PTERO_ENV")
  [ -n "$old_tz" ] && default_tz=$old_tz
  if [ -n "$old_url" ]; then
    default_domain=${old_url#*://}
    default_domain=${default_domain%%/*}
    default_domain=${default_domain%%:*}
  fi
fi
# Turn what people commonly type into an IANA zone, and re-ask for anything
# unknown. "EST" alone is a fixed UTC-5 zone with no daylight saving time.
normalize_tz() {
  case "${1^^}" in
    EST | EDT | ET | EST5EDT) echo America/New_York ;;
    CST | CDT | CT | CST6CDT) echo America/Chicago ;;
    MST | MDT | MT | MST7MDT) echo America/Denver ;;
    PST | PDT | PT | PST8PDT) echo America/Los_Angeles ;;
    AKST | AKDT) echo America/Anchorage ;;
    HST) echo Pacific/Honolulu ;;
    BST) echo Europe/London ;;
    CET | CEST) echo Europe/Berlin ;;
    GMT | UTC | Z | ETC/UTC) echo UTC ;;
    *) echo "$1" ;;
  esac
}
valid_tz() { [ -f "/usr/share/zoneinfo/$1" ] || [ ! -d /usr/share/zoneinfo ]; }
while :; do
  ask TIMEZONE "Timezone" "${default_tz:-UTC}"
  tz=$(normalize_tz "$TIMEZONE")
  [ "$tz" != "$TIMEZONE" ] && info "Using timezone $tz for $TIMEZONE"
  TIMEZONE=$tz
  valid_tz "$TIMEZONE" && break
  if [ "$ASSUME_YES" = yes ] || [ -z "$TTY" ]; then die "unknown timezone $TIMEZONE (use a name like America/New_York or Europe/Berlin)"; fi
  warn "unknown timezone $TIMEZONE; use a name like America/New_York or Europe/Berlin"
  TIMEZONE=""
done
ask DOMAIN "Domain or IP address of the panel" "$default_domain"
yes_no USE_NGINX "Set up nginx as a reverse proxy" yes
# Let's Encrypt cannot certify an IP address, so only those stay on http.
if [[ "$DOMAIN" =~ ^[0-9.]+$ ]]; then
  [ "${USE_SSL:-}" = yes ] && warn "Let's Encrypt needs a domain name, not an IP address; the panel uses http"
  USE_SSL=no
fi
if [ "$USE_NGINX" = yes ]; then
  yes_no USE_SSL "Get a free HTTPS certificate from Let's Encrypt (the domain must point at this server)" yes
else
  # Without nginx, Phoenix serves HTTPS itself on ports 80 and 443.
  yes_no USE_SSL "Serve HTTPS on ports 80 and 443 with a free Let's Encrypt certificate (the domain must point at this server)" yes
fi
if [ "$USE_SSL" = yes ]; then ask LE_EMAIL "E-mail address for Let's Encrypt" "${ADMIN_EMAIL:-}"; fi
SCHEME=http
[ "$USE_SSL" = yes ] && SCHEME=https
BUILTIN_TLS=no
if [ "$USE_NGINX" = yes ]; then
  URL="$SCHEME://$DOMAIN"
  LISTEN="127.0.0.1:$PORT"
elif [ "$USE_SSL" = yes ]; then
  BUILTIN_TLS=yes
  for p in 80 443; do
    port_in_use "$p" && die "port $p is in use, and Phoenix needs it to serve HTTPS itself; stop what uses it, or run this installer with --nginx"
  done
  PORT=443
  URL="https://$DOMAIN"
  LISTEN=":443"
else
  URL="http://$DOMAIN:$PORT"
  LISTEN=":$PORT"
fi

if [ "$MODE" = fresh ]; then
  yes_no INSTALL_DB "Install MariaDB on this server" yes
  ask ADMIN_EMAIL "Administrator e-mail" ""
  ask ADMIN_USER "Administrator username" "admin"
  ask_secret ADMIN_PASSWORD "Administrator password (8+ characters, upper and lower case, a number; empty to generate one)"
fi

if wings_present; then
  yes_no WINGS "Wings is on this server: check it is connected to Phoenix, and repair it" yes
elif [ "$ASSUME_YES" = yes ] || [ -z "$TTY" ]; then
  WINGS=${WINGS:-no}
else
  yes_no WINGS "Also install Wings (with Docker) on this server and connect it to the panel" yes
fi

# ---- System user and binary ----

ensure_user
install_binary
install -d -m 0750 -o root -g "$RUN_USER" "$CONF_DIR"

# ---- Configuration ----

if [ "$MODE" = pterodactyl ]; then
  [ -f "$PTERO_ENV" ] || die "$PTERO_ENV does not exist"
  info "Copying $PTERO_ENV to $ENV_FILE"
  install -m 0640 -o root -g "$RUN_USER" "$PTERO_ENV" "$ENV_FILE"
  grep -q '^APP_KEY=.\+' "$ENV_FILE" || die "$PTERO_ENV has no APP_KEY"
else
  touch "$ENV_FILE"
  chmod 0640 "$ENV_FILE"
  chown root:"$RUN_USER" "$ENV_FILE"
  if [ "$INSTALL_DB" = yes ]; then
    info "Installing MariaDB"
    pkg_update_once
    if [ "$PKG" = apt ]; then pkg_install mariadb-server; else pkg_install mariadb-server; fi
    systemctl enable --now mariadb >/dev/null 2>&1 || systemctl enable --now mysql >/dev/null 2>&1
    DB_HOST=127.0.0.1
    DB_PORT=3306
    [ -n "$DB_PASS" ] || DB_PASS=$(random_password 32)
    mysql -u root <<SQL
CREATE DATABASE IF NOT EXISTS \`$DB_NAME\` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci;
CREATE USER IF NOT EXISTS '$DB_USER'@'127.0.0.1' IDENTIFIED BY '$DB_PASS';
ALTER USER '$DB_USER'@'127.0.0.1' IDENTIFIED BY '$DB_PASS';
GRANT ALL PRIVILEGES ON \`$DB_NAME\`.* TO '$DB_USER'@'127.0.0.1';
FLUSH PRIVILEGES;
SQL
    ok "Created database $DB_NAME and user $DB_USER"
    leftover=$(mysql -u root -N -e "SELECT COUNT(*) FROM information_schema.tables WHERE table_schema = '$DB_NAME'" 2>/dev/null || echo 0)
    if [ "${leftover:-0}" -gt 0 ]; then
      warn "The database $DB_NAME still holds data from an earlier Phoenix install. Its key was deleted with that install's configuration, so node tokens, 2FA secrets and database host passwords in it can no longer be read."
      yes_no WIPE_DB "Delete that data and start with an empty database (no keeps its users and servers; nodes then need to be configured again)" no
      if [ "$WIPE_DB" = yes ]; then
        mysql -u root -e "DROP DATABASE \`$DB_NAME\`; CREATE DATABASE \`$DB_NAME\` CHARACTER SET utf8mb4 COLLATE utf8mb4_unicode_ci; GRANT ALL PRIVILEGES ON \`$DB_NAME\`.* TO '$DB_USER'@'127.0.0.1'; FLUSH PRIVILEGES;"
        ok "Emptied the database $DB_NAME"
      fi
    fi
  else
    ask DB_HOST "Database host" "$DB_HOST"
    ask DB_PORT "Database port" "$DB_PORT"
    ask DB_NAME "Database name" "$DB_NAME"
    ask DB_USER "Database user" "$DB_USER"
    ask_secret DB_PASS "Database password"
  fi
  phx key:generate
  phx environment:database --no-interaction --host "$DB_HOST" --port "$DB_PORT" --database "$DB_NAME" --username "$DB_USER" --password "$DB_PASS"
fi

author_flag=()
[ -n "$ADMIN_EMAIL" ] && author_flag=(--author "$ADMIN_EMAIL")
phx environment:setup --no-interaction --url "$URL" --timezone "$TIMEZONE" --listen "$LISTEN" "${author_flag[@]}"
if [ "$BUILTIN_TLS" = yes ]; then
  set_env PHOENIX_TLS_ACME true
  set_env PHOENIX_ACME_EMAIL "$LE_EMAIL"
  set_env PHOENIX_ACME_CACHE "$ACME_CACHE"
  set_env PHOENIX_HTTP_LISTEN ":80"
  open_firewall 80 443
fi
chown root:"$RUN_USER" "$ENV_FILE"
chmod 0640 "$ENV_FILE"

info "Preparing the database"
phx migrate

if [ "$MODE" = fresh ]; then
  GENERATED=""
  if [ -z "$ADMIN_PASSWORD" ]; then
    ADMIN_PASSWORD="$(random_password 14)Aa1"
    GENERATED=yes
  fi
  make_admin() {
    phx user:make --no-interaction --admin yes --email "$ADMIN_EMAIL" --username "$ADMIN_USER" \
      --name-first Admin --name-last User --password "$ADMIN_PASSWORD" 2>&1 >/dev/null
  }
  if out=$(make_admin); then
    ok "Created administrator $ADMIN_USER"
  else
    case "$out" in *"already exists"*) ;; *) printf '%s\n' "$out" >&2; die "could not create the administrator" ;; esac
    warn "A user with the e-mail $ADMIN_EMAIL or username $ADMIN_USER is already in the database"
    yes_no RESET_ADMIN "Give that user the password from this install and make it an administrator" yes
    if [ "$RESET_ADMIN" = yes ]; then
      if phx help 2>&1 | grep -q 'user:password'; then
        for ref in "$ADMIN_EMAIL" "$ADMIN_USER"; do
          phx user:password --no-interaction --user "$ref" --password "$ADMIN_PASSWORD" --admin yes >/dev/null 2>&1 && break
        done || die "could not reset the password of $ADMIN_USER"
      else
        # Releases before user:password: replace the user instead.
        for ref in "$ADMIN_EMAIL" "$ADMIN_USER"; do phx user:delete --no-interaction --user "$ref" >/dev/null 2>&1 || true; done
        out=$(make_admin) || { printf '%s\n' "$out" >&2; die "could not replace the existing user (it may own servers); sign in with it, or run '$PREFIX/phoenix -env $ENV_FILE user:password'"; }
      fi
      ok "Reset administrator $ADMIN_USER"
    else
      GENERATED=""
      ADMIN_KEPT=yes
      ok "Kept the existing user; sign in with its old password"
    fi
  fi
fi

# ---- Service ----

write_service
systemctl daemon-reload
systemctl enable --now "$SERVICE" >/dev/null 2>&1
systemctl restart "$SERVICE"
ok "Started the phoenix service"

# ---- Switch off Pterodactyl ----

[ "$DISABLE_PTERO" = yes ] && disable_pterodactyl

# ---- nginx ----

if [ "$USE_NGINX" = yes ]; then
  info "Configuring nginx"
  need nginx nginx
  if [ -d /etc/nginx/sites-available ]; then
    SITE=/etc/nginx/sites-available/phoenix.conf
    ln -sf "$SITE" /etc/nginx/sites-enabled/phoenix.conf
  else
    SITE=/etc/nginx/conf.d/phoenix.conf
  fi
  cat >"$SITE" <<EOF
server {
    listen 80;
    server_name $DOMAIN;
    client_max_body_size 100m;

$(collab_location "$PORT")

    location / {
        proxy_pass http://127.0.0.1:$PORT;
        proxy_set_header Host \$host;
        proxy_set_header X-Real-IP \$remote_addr;
        proxy_set_header X-Forwarded-For \$proxy_add_x_forwarded_for;
        proxy_set_header X-Forwarded-Proto \$scheme;
        proxy_read_timeout 300s;
    }
}
EOF
  nginx -t >/dev/null 2>&1 || die "nginx rejected the configuration; check $SITE"
  systemctl enable --now nginx >/dev/null 2>&1
  systemctl reload nginx
  if [ "$USE_SSL" = yes ]; then
    info "Requesting a Let's Encrypt certificate"
    pkg_update_once
    if [ "$PKG" = apt ]; then pkg_install certbot python3-certbot-nginx; else pkg_install certbot python3-certbot-nginx; fi
    if certbot --nginx --non-interactive --agree-tos --redirect -m "$LE_EMAIL" -d "$DOMAIN" >/dev/null 2>&1; then
      ok "HTTPS enabled for $DOMAIN"
    else
      warn "certbot failed, so the panel works over http for now. Wings and the server consoles need https: run 'certbot --nginx -d $DOMAIN' once the domain points here, then set APP_URL=https://$DOMAIN in $ENV_FILE and run 'systemctl restart $SERVICE'."
      phx environment:setup --no-interaction --url "http://$DOMAIN" --timezone "$TIMEZONE" --listen "$LISTEN" >/dev/null
      sed -i 's/^SESSION_SECURE_COOKIE=.*/SESSION_SECURE_COOKIE=false/' "$ENV_FILE"
      systemctl restart "$SERVICE"
      URL="http://$DOMAIN"
    fi
  fi
fi

# ---- Public demo ----

[ "$DEMO" = yes ] && setup_demo

# ---- Wings ----

wait_healthy "$PORT" || true
WINGS_DONE=""
if [ "$WINGS" = yes ]; then
  setup_wings || warn "Wings is not connected; run this installer again and choose Wings once the problem above is fixed"
fi

# ---- Done ----

printf '\n%sPhoenix is ready.%s\n\n' "$C_BOLD$C_GREEN" "$C_RESET"
printf '  Panel:   %s\n' "$URL"
if [ "$MODE" = fresh ]; then
  printf '  Login:   %s\n' "$ADMIN_USER"
  [ -n "$GENERATED" ] && printf '  Password: %s  %s(shown once, change it after you sign in)%s\n' "$ADMIN_PASSWORD" "$C_DIM" "$C_RESET"
  [ -n "${ADMIN_KEPT:-}" ] && printf '  Password: the one you used before\n'
else
  printf '  Sign in with your Pterodactyl account. Wings needs no changes'
  [ "$USE_NGINX" = yes ] && printf ' as long as the panel keeps its address'
  printf '.\n'
fi
if [ -n "$WINGS_DONE" ]; then
  printf '  Wings:   %s\n' "$WINGS_DONE"
  printf '           ports %s on %s; open them, the Wings and SFTP ports in any outside firewall\n' "$WINGS_ALLOCATIONS" "$WINGS_IP"
fi
if [ "$DEMO" = yes ]; then
  printf '  Demo:    %s / %s is shown on the login page and can only look, not change anything.\n' "$DEMO_USER" "$DEMO_PASSWORD"
  printf '           Add it to a server (as owner or subuser) in the admin area to show that server.\n'
fi
printf '  Config:  %s\n' "$ENV_FILE"
printf '  Logs:    journalctl -u %s -f\n' "$SERVICE"
printf '  Update, repair or uninstall: run this installer again\n\n'
