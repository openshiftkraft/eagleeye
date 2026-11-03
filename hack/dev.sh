#!/usr/bin/env bash
# Local dev loop against the cluster you are logged in to (oc login), no containers:
#   - eagleeye-api on :$API_PORT, default 9002 (go run, reading as your oc login user; restart for Go changes);
#   - the console plugin, served by the rspack dev server on :9001 (rebuilds on save; reload the page);
#   - an OpenShift console on :9000: bridge built from openshift/console $CONSOLE_BRANCH and the
#     frontend extracted from $CONSOLE_IMAGE (first run only, into console/.console/), loading the
#     plugin from :9001 and proxying its API calls to the API.
# Open http://localhost:9000/eagleeye/release-dashboard. Ctrl-C stops everything.
set -euo pipefail
cd "$(git rev-parse --show-toplevel)"

CONSOLE_BRANCH=${CONSOLE_BRANCH:-release-5.0}
CONSOLE_IMAGE=${CONSOLE_IMAGE:-quay.io/openshift/origin-console:5.0}
WORK=$PWD/console/.console
plugin=eagleeye-console
API_PORT=${API_PORT:-9002}

if [ ! -x "$WORK/bridge" ]; then
  echo "== building bridge from openshift/console $CONSOLE_BRANCH (first run, a few minutes)"
  rm -rf "$WORK/src"
  git clone -q --depth 1 --branch "$CONSOLE_BRANCH" --filter=blob:none --sparse \
    https://github.com/openshift/console.git "$WORK/src"
  git -C "$WORK/src" sparse-checkout set --no-cone '/*' '!/frontend/' '!/dynamic-demo-plugin/'
  (cd "$WORK/src" && ./build-backend.sh)
  mv "$WORK/src/bin/bridge" "$WORK/bridge"
  rm -rf "$WORK/src"
fi
if [ ! -f "$WORK/static/index.html" ]; then
  echo "== extracting the console frontend from $CONSOLE_IMAGE"
  mkdir -p "$WORK/static"
  oc image extract "$CONSOLE_IMAGE" --filter-by-os=linux/amd64 --path "/opt/bridge/static/:$WORK/static" --confirm
fi

server=$(oc whoami --show-server)
token=$(oc whoami --show-token)
kubeconfig=${KUBECONFIG:-$HOME/.kube/config}

pids=()
trap 'kill "${pids[@]}" 2>/dev/null' EXIT INT TERM

echo "== eagleeye-api on :$API_PORT (as $(oc whoami))"
go run ./cmd/eagleeye-api --addr 127.0.0.1:$API_PORT --kubeconfig "$kubeconfig" &
pids+=($!)

echo "== plugin dev server on :9001"
(
  set +u # nvm.sh reads unset variables
  export NVM_DIR=$HOME/.nvm
  # shellcheck disable=SC1091
  source "$NVM_DIR/nvm.sh" >/dev/null || true # returns non-zero under set -e on some setups
  nvm use 22 >/dev/null
  cd console
  [ -d node_modules ] || yarn install --frozen-lockfile
  exec yarn start
) &
pids+=($!)

# Loopback only: user auth is off and every request runs with your token.
echo "== console on http://localhost:9000/eagleeye/release-dashboard ($server)"
BRIDGE_LISTEN=http://127.0.0.1:9000 \
BRIDGE_PUBLIC_DIR="$WORK/static" \
BRIDGE_USER_AUTH=disabled \
BRIDGE_K8S_MODE=off-cluster \
BRIDGE_K8S_MODE_OFF_CLUSTER_ENDPOINT="$server" \
BRIDGE_K8S_MODE_OFF_CLUSTER_SKIP_VERIFY_TLS=true \
BRIDGE_K8S_AUTH=bearer-token \
BRIDGE_K8S_AUTH_BEARER_TOKEN="$token" \
BRIDGE_USER_SETTINGS_LOCATION=localstorage \
BRIDGE_I18N_NAMESPACES="plugin__$plugin" \
BRIDGE_PLUGINS="$plugin=http://localhost:9001" \
BRIDGE_PLUGIN_PROXY='{"services":[{"consoleAPIPath":"/api/proxy/plugin/'$plugin'/api/","endpoint":"http://127.0.0.1:'$API_PORT'","authorize":true}]}' \
  "$WORK/bridge" &
pids+=($!)

wait
