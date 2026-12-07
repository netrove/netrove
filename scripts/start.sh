#!/usr/bin/env bash
# Builds Netrove from this checkout and starts it with Docker Compose
# (deploy/docker-compose.dev.yml): the controller on https://localhost:8443
# and a simulated switch reachable from it as "sim".
#
#   scripts/start.sh            build and start (or restart with the new build)
#   scripts/start.sh --no-build start the last built image
#   scripts/start.sh --fresh    delete the dev data volumes first (users, devices, history)
#
# Works in bash on Linux and macOS, and in Git Bash on Windows.
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
compose=(docker compose -f "$root/deploy/docker-compose.dev.yml")
port="${NETROVE_PORT:-8443}"

build=1
fresh=0
for arg in "$@"; do
  case "$arg" in
    --no-build) build=0 ;;
    --fresh) fresh=1 ;;
    -h|--help) sed -n '2,10p' "$0" | sed 's/^# \{0,1\}//'; exit 0 ;;
    *) echo "unknown option: $arg (see --help)" >&2; exit 2 ;;
  esac
done

if ! docker info >/dev/null 2>&1; then
  echo "Docker is not running or not reachable: start Docker Desktop (or the Docker daemon) and try again." >&2
  exit 1
fi

export VERSION="${VERSION:-$(git -C "$root" describe --tags --always --dirty 2>/dev/null || echo 0.0.0-dev)}"
export COMMIT="${COMMIT:-$(git -C "$root" rev-parse --short HEAD 2>/dev/null || echo unknown)}"
export BUILD_DATE="${BUILD_DATE:-$(date -u +%Y-%m-%dT%H:%M:%SZ)}"
export NETROVE_PORT="$port"

if [ "$fresh" = 1 ]; then
  echo "Removing the dev containers and their data volumes..."
  "${compose[@]}" down --volumes --remove-orphans
fi

if [ "$build" = 0 ] && ! docker image inspect netrove/netrove:dev >/dev/null 2>&1; then
  echo "No netrove/netrove:dev image yet: building it."
  build=1
fi
if [ "$build" = 1 ]; then
  echo "Building Netrove $VERSION..."
  "${compose[@]}" build netrove
fi
"${compose[@]}" up -d

echo -n "Waiting for the controller to become healthy"
container="$("${compose[@]}" ps -q netrove)"
status=""
for _ in $(seq 1 60); do
  status="$(docker inspect --format '{{.State.Health.Status}}' "$container" 2>/dev/null || true)"
  [ "$status" = "healthy" ] && break
  if [ "$(docker inspect --format '{{.State.Running}}' "$container" 2>/dev/null)" != "true" ]; then
    break
  fi
  echo -n "."
  sleep 2
done
echo

if [ "$status" != "healthy" ]; then
  echo "The controller did not become healthy (status: ${status:-unknown}). Its last log lines:" >&2
  "${compose[@]}" logs --tail 30 netrove >&2
  exit 1
fi

code="$("${compose[@]}" logs netrove 2>/dev/null | grep -o 'setup_code=[A-Z0-9-]*' | tail -n 1 | cut -d= -f2 || true)"

cat <<EOF

Netrove $VERSION is running.
  UI:   https://localhost:$port  (self-signed certificate)
  Logs: docker compose -f deploy/docker-compose.dev.yml logs -f netrove
  Stop: docker compose -f deploy/docker-compose.dev.yml down
EOF

if [ -n "$code" ]; then
  cat <<EOF

First-time setup code: $code
  Enter it in the UI, or create the admin from the CLI:
  docker compose -f deploy/docker-compose.dev.yml exec netrove netrove setup \\
    --server https://localhost:8443 --insecure-skip-tls-verify --code $code
EOF
fi

cat <<EOF

Simulated switch: address "sim", port 2222 (SSH) or 2323 (Telnet), user lab, password lab-password
  Change its config: docker compose -f deploy/docker-compose.dev.yml exec sim netrove simulate-device --change
EOF
