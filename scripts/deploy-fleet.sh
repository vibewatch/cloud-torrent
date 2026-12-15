#!/usr/bin/env bash
# Atomic fleet deployment script for Cloud Torrent with .prev backup,
# /readyz + /healthz verification, and automatic rollback on failed healthcheck.
#
# Usage:
#   scripts/deploy-fleet.sh --binary /tmp/cloud-torrent [--servers mcpxy,hkpxy,mcmedia] [--dry-run]
set -euo pipefail

BINARY=""
SERVERS="mcpxy,hkpxy,mcmedia"
DRY_RUN=0
HEALTH_TIMEOUT=30

while [[ $# -gt 0 ]]; do
  case "$1" in
    --binary)
      BINARY="$2"
      shift 2
      ;;
    --servers)
      SERVERS="$2"
      shift 2
      ;;
    --timeout)
      HEALTH_TIMEOUT="$2"
      shift 2
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    -h|--help)
      sed -n '2,8p' "$0"
      exit 0
      ;;
    *)
      echo "Unknown option: $1" >&2
      exit 1
      ;;
  esac
done

if [[ -z "$BINARY" || ! -x "$BINARY" ]]; then
  echo "Error: --binary must point to an executable cloud-torrent binary" >&2
  exit 1
fi

VERSION="$("$BINARY" --version 2>&1 | tr -d '\r\n')"
echo "Deploying cloud-torrent v${VERSION} (${BINARY}) to [${SERVERS}] (timeout=${HEALTH_TIMEOUT}s)"

remote_swap_script() {
  cat <<'EOF'
set -euo pipefail
TARGET="$HOME/.local/bin/cloud-torrent"
NEW="$TARGET.new"
PREV="$TARGET.prev"
TIMEOUT="${1:-30}"

chmod 755 "$NEW"
if [[ -f "$TARGET" ]]; then
  cp -p "$TARGET" "$PREV"
fi
mv -f "$NEW" "$TARGET"
sudo systemctl restart cloud-torrent

healthy=0
for ((i=1; i<=TIMEOUT; i++)); do
  if curl -fsS --max-time 2 http://127.0.0.1:3000/healthz >/dev/null 2>&1 && \
     curl -fsS --max-time 2 http://127.0.0.1:3000/readyz >/dev/null 2>&1; then
    healthy=1
    break
  fi
  sleep 1
done

if [[ "$healthy" -ne 1 ]]; then
  echo "ERROR: /healthz or /readyz failed after ${TIMEOUT}s — rolling back to $PREV" >&2
  if [[ -f "$PREV" ]]; then
    mv -f "$PREV" "$TARGET"
    sudo systemctl restart cloud-torrent || true
  fi
  exit 1
fi

echo "OK: version=$("$TARGET" --version 2>&1 | tr -d '\r\n') healthz=$(curl -fsS http://127.0.0.1:3000/healthz)"
EOF
}

deploy_local() {
  echo "==> [MCPXY] local deploy"
  if [[ "$DRY_RUN" -eq 1 ]]; then
    echo "    [dry-run] cp $BINARY ~/.local/bin/cloud-torrent.new && swap + verify /healthz & /readyz"
    return
  fi
  cp "$BINARY" "$HOME/.local/bin/cloud-torrent.new"
  bash -s "$HEALTH_TIMEOUT" <<<"$(remote_swap_script)"
}

deploy_ssh() {
  local label="$1" host="$2" port="$3" key="$4"
  echo "==> [${label}] ssh deploy (${host}:${port})"
  if [[ "$DRY_RUN" -eq 1 ]]; then
    echo "    [dry-run] scp -P $port -i $key $BINARY $host:~/.local/bin/cloud-torrent.new && swap + verify"
    return
  fi
  scp -P "$port" -i "$key" -o BatchMode=yes -o StrictHostKeyChecking=yes "$BINARY" "${host}:.local/bin/cloud-torrent.new"
  ssh -p "$port" -i "$key" -o BatchMode=yes -o StrictHostKeyChecking=yes "$host" "bash -s ${HEALTH_TIMEOUT}" <<<"$(remote_swap_script)"
}

IFS=',' read -r -a TARGET_LIST <<<"$SERVERS"
for target in "${TARGET_LIST[@]}"; do
  case "${target,,}" in
    mcpxy)
      deploy_local
      ;;
    hkpxy)
      deploy_ssh "HKPXY" "ythuang@hkpxy.ixus.org" "22" "$HOME/MCPXY.pem"
      ;;
    mcmedia)
      deploy_ssh "MCMEDIA" "ythuang@139.217.221.124" "22222" "$HOME/MCMEDIA.pem"
      ;;
    *)
      echo "Unknown server target: $target (expected mcpxy, hkpxy, mcmedia)" >&2
      exit 1
      ;;
  esac
done

echo "Fleet deployment of v${VERSION} completed successfully."
