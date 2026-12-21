#!/bin/sh
set -eu

E2E_PASSWORD="$(openssl rand -hex 24)"
E2E_SETUP_TOKEN="$(openssl rand -hex 32)"
E2E_KEY="$(openssl rand -hex 16)"
E2E_WEBHOOK_SECRET="$(openssl rand -hex 32)"

export E2E_PASSWORD E2E_SETUP_TOKEN E2E_KEY E2E_WEBHOOK_SECRET

project="echoctl-e2e-$(openssl rand -hex 8)"

compose() {
  docker compose -p "$project" -f test/e2e/compose.yaml "$@"
}

trap 'compose down --volumes --remove-orphans' EXIT
trap 'exit 1' INT TERM HUP

compose up -d

export COMPOSE_PROJECT_NAME="$project"
address=$(compose port echo 8080)
hookglass=$(compose port hookglass 8080)

E2E_HOOKGLASS_URL="http://$hookglass" E2E_URL="http://$address" go test -tags=e2e -count=1 -timeout=5m -v ./test/e2e
