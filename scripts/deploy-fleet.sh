#!/usr/bin/env bash
# Atomic fleet deployment script for Cloud Torrent with externalized inventory,
# canary-first rollout, .prev backup, /healthz + /readyz + security smoke checks,
# automatic rollback on failure, and optional Webhook deployment notification.
#
# Usage:
#   scripts/deploy-fleet.sh --binary /tmp/cloud-torrent [--inventory ~/.config/cloud-torrent/fleet.conf] \
#     [--servers a,b,c] [--canary a] [--timeout 40] [--notify-webhook https://...] [--dry-run]
set -euo pipefail

BINARY=""
INVENTORY="${FLEET_INVENTORY:-$HOME/.config/cloud-torrent/fleet.conf}"
SERVERS=""
CANARY=""
DRY_RUN=0
HEALTH_TIMEOUT=30
NOTIFY_WEBHOOK="${DEPLOY_NOTIFY_WEBHOOK:-}"

while [[ $# -gt 0 ]]; do
  case "$1" in
    --binary)
      BINARY="$2"
      shift 2
      ;;
    --inventory)
      INVENTORY="$2"
      shift 2
      ;;
    --servers)
      SERVERS="$2"
      shift 2
      ;;
    --canary)
      CANARY="$2"
      shift 2
      ;;
    --timeout)
      HEALTH_TIMEOUT="$2"
      shift 2
      ;;
    --notify-webhook)
      NOTIFY_WEBHOOK="$2"
      shift 2
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    -h|--help)
      sed -n '2,9p' "$0"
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

if [[ ! -f "$INVENTORY" ]]; then
  echo "Error: fleet inventory not found at $INVENTORY" >&2
  echo "Create it from deploy/fleet.conf.example (chmod 0600) or pass --inventory <file>." >&2
  exit 1
fi

VERSION="$("$BINARY" --version 2>&1 | tr -d '\r\n')"
echo "Deploying cloud-torrent v${VERSION} (${BINARY}) using inventory ${INVENTORY} (timeout=${HEALTH_TIMEOUT}s)"

notify_deploy() {
  local status="$1" message="$2"
  if [[ -z "$NOTIFY_WEBHOOK" || "$DRY_RUN" -eq 1 ]]; then
    return 0
  fi
  local payload
  payload="$(printf '{"event":"fleet_deploy","status":"%s","version":"%s","message":"%s"}' "$status" "$VERSION" "$message")"
  curl -fsS --max-time 5 -X POST -H 'Content-Type: application/json' -d "$payload" "$NOTIFY_WEBHOOK" >/dev/null 2>&1 || true
}

remote_swap_script() {
  cat <<'EOF'
set -euo pipefail
TARGET="$HOME/.local/bin/cloud-torrent"
NEW="$TARGET.new"
PREV="$TARGET.prev"
TIMEOUT="${1:-30}"
EXPECTED_VERSION="${2:-}"

chmod 755 "$NEW"
if [[ -f "$TARGET" ]]; then
  cp -p "$TARGET" "$PREV"
fi
mv -f "$NEW" "$TARGET"
sudo systemctl restart cloud-torrent

rollback() {
  local reason="$1"
  echo "ERROR: ${reason} — rolling back to $PREV" >&2
  if [[ -f "$PREV" ]]; then
    mv -f "$PREV" "$TARGET"
    sudo systemctl restart cloud-torrent || true
  fi
  exit 1
}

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
  rollback "/healthz or /readyz failed after ${TIMEOUT}s"
fi

ACTUAL_VERSION="$("$TARGET" --version 2>&1 | tr -d '\r\n')"
if [[ -n "$EXPECTED_VERSION" && "$ACTUAL_VERSION" != "$EXPECTED_VERSION" ]]; then
  rollback "version mismatch: expected ${EXPECTED_VERSION}, got ${ACTUAL_VERSION}"
fi

# Live security smoke checks: sensitive storage root & IMDS SSRF must NEVER return 200.
cfg_code="$(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:3000/api/configure -H 'Content-Type: application/json' -d '{"DownloadDirectory":"/etc"}' || echo 000)"
imds_code="$(curl -sS --max-time 3 -o /dev/null -w '%{http_code}' -X POST http://127.0.0.1:3000/api/fleet/nodes -H 'Content-Type: application/json' -d '{"name":"smoke","baseUrl":"http://169.254.169.254"}' || echo 000)"
if [[ "$cfg_code" == "200" || "$cfg_code" == "000" || "$imds_code" == "200" || "$imds_code" == "000" ]]; then
  rollback "post-deploy security smoke check failed (configure=${cfg_code}, imds=${imds_code})"
fi

echo "OK: version=${ACTUAL_VERSION} healthz=$(curl -fsS http://127.0.0.1:3000/healthz) smoke=(cfg:${cfg_code},imds:${imds_code})"
EOF
}

remote_rollback_script() {
  cat <<'EOF'
set -euo pipefail
TARGET="$HOME/.local/bin/cloud-torrent"
PREV="$TARGET.prev"
if [[ ! -f "$PREV" ]]; then
  echo "No rollback binary at $PREV" >&2
  exit 1
fi
mv -f "$PREV" "$TARGET"
sudo systemctl restart cloud-torrent
for ((i=1; i<=30; i++)); do
  if curl -fsS --max-time 2 http://127.0.0.1:3000/healthz >/dev/null 2>&1 &&
     curl -fsS --max-time 2 http://127.0.0.1:3000/readyz >/dev/null 2>&1; then
    echo "Rollback healthy"
    exit 0
  fi
  sleep 1
done
exit 1
EOF
}

declare -A NODE_MODE NODE_HOST NODE_PORT NODE_KEY
ALL_NODES=()
while IFS='|' read -r name mode host port key; do
  name="$(echo "${name:-}" | xargs)"
  [[ -z "$name" || "$name" == \#* ]] && continue
  lower="${name,,}"
  NODE_MODE["$lower"]="$(echo "${mode:-}" | xargs)"
  NODE_HOST["$lower"]="$(echo "${host:-}" | xargs)"
  NODE_PORT["$lower"]="$(echo "${port:-22}" | xargs)"
  NODE_KEY["$lower"]="$(echo "${key:-}" | xargs)"
  ALL_NODES+=("$lower")
done < "$INVENTORY"

if [[ "${#ALL_NODES[@]}" -eq 0 ]]; then
  echo "Error: no nodes defined in $INVENTORY" >&2
  exit 1
fi

SELECTED=()
if [[ -n "$SERVERS" ]]; then
  IFS=',' read -r -a REQ_LIST <<<"$SERVERS"
  for item in "${REQ_LIST[@]}"; do
    key="${item,,}"
    if [[ -z "${NODE_MODE[$key]:-}" ]]; then
      echo "Unknown server target: $item (not present in $INVENTORY)" >&2
      exit 1
    fi
    SELECTED+=("$key")
  done
else
  SELECTED=("${ALL_NODES[@]}")
fi

# Reorder so --canary deploys and passes full smoke verification first.
ORDERED=()
if [[ -n "$CANARY" ]]; then
  canary_key="${CANARY,,}"
  if [[ -z "${NODE_MODE[$canary_key]:-}" ]]; then
    echo "Unknown canary target: $CANARY" >&2
    exit 1
  fi
  ORDERED+=("$canary_key")
  for n in "${SELECTED[@]}"; do
    [[ "$n" == "$canary_key" ]] && continue
    ORDERED+=("$n")
  done
else
  ORDERED=("${SELECTED[@]}")
fi

deploy_node() {
  local key="$1"
  local label="${key^^}"
  local mode="${NODE_MODE[$key]}"
  if [[ "$mode" == "local" ]]; then
    echo "==> [${label}] local deploy"
    if [[ "$DRY_RUN" -eq 1 ]]; then
      echo "    [dry-run] cp $BINARY ~/.local/bin/cloud-torrent.new && swap + verify /healthz, /readyz & security smoke"
      return
    fi
    cp "$BINARY" "$HOME/.local/bin/cloud-torrent.new" || return 1
    bash -s "$HEALTH_TIMEOUT" "$VERSION" <<<"$(remote_swap_script)" || return 1
  elif [[ "$mode" == "ssh" ]]; then
    local host="${NODE_HOST[$key]}"
    local port="${NODE_PORT[$key]:-22}"
    local id_key="${NODE_KEY[$key]}"
    id_key="${id_key/#\~/$HOME}"
    echo "==> [${label}] ssh deploy (${host}:${port})"
    if [[ "$DRY_RUN" -eq 1 ]]; then
      echo "    [dry-run] scp -P $port -i $id_key $BINARY $host:.local/bin/cloud-torrent.new && swap + verify"
      return
    fi
    scp -P "$port" -i "$id_key" -o BatchMode=yes -o StrictHostKeyChecking=yes "$BINARY" "${host}:.local/bin/cloud-torrent.new" || return 1
    ssh -p "$port" -i "$id_key" -o BatchMode=yes -o StrictHostKeyChecking=yes "$host" "bash -s ${HEALTH_TIMEOUT} ${VERSION}" <<<"$(remote_swap_script)" || return 1
  else
    echo "Invalid mode '$mode' for node '$key' (expected local or ssh)" >&2
    exit 1
  fi
}

rollback_node() {
  local key="$1" mode="${NODE_MODE[$1]}"
  if [[ "$mode" == "local" ]]; then
    bash -s <<<"$(remote_rollback_script)"
  else
    local host="${NODE_HOST[$key]}" port="${NODE_PORT[$key]:-22}" id_key="${NODE_KEY[$key]}"
    id_key="${id_key/#\~/$HOME}"
    ssh -p "$port" -i "$id_key" -o BatchMode=yes -o StrictHostKeyChecking=yes "$host" 'bash -s' <<<"$(remote_rollback_script)"
  fi
}

DEPLOYED=()
idx=0
for target in "${ORDERED[@]}"; do
  if ! deploy_node "$target"; then
    echo "Deployment failed on ${target^^}; rolling back earlier successful nodes." >&2
    rollback_failed=0
    for ((i=${#DEPLOYED[@]}-1; i>=0; i--)); do
      if ! rollback_node "${DEPLOYED[$i]}"; then
        echo "Rollback failed on ${DEPLOYED[$i]^^}" >&2
        rollback_failed=1
      fi
    done
    notify_deploy "failed" "Fleet deployment of v${VERSION} failed on ${target}; rollback failures=${rollback_failed}"
    exit 1
  fi
  DEPLOYED+=("$target")
  if [[ -n "$CANARY" && "$idx" -eq 0 && "${#ORDERED[@]}" -gt 1 ]]; then
    echo "==> Canary [${target^^}] passed health & security smoke checks; proceeding with remaining nodes."
  fi
  idx=$((idx + 1))
done

notify_deploy "ok" "Fleet deployment of v${VERSION} completed across ${#ORDERED[@]} node(s)"
echo "Fleet deployment of v${VERSION} completed successfully."
