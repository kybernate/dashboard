#!/usr/bin/env bash
# Acceptance tests of phase 8 for the dashboard: the model view and its
# actions through the dashboard's HTTP API, with the identity of a viewer
# and of an editor.
#
#   hack/acceptance/phase8.sh <namespace>/<model>
#
# The model must exist and have an image on at least one node, for example
# a model of kybernate's hack/acceptance/phase8.sh. The script creates the
# ServiceAccounts kybernate-acc-viewer and kybernate-acc-editor in the
# model's namespace with the roles kybernate-viewer and kybernate-editor,
# and deletes them at the end. It reaches the dashboard through kubectl
# port-forward.
#
# Environment:
#   KUBECTL    kubectl command (default kubectl)
#   DASHBOARD  namespace/service of the dashboard (default kybernate-system/dashboard)
#   PORT       local port of the forward (default 18090)
set -uo pipefail

MODEL=${1:?usage: $0 <namespace>/<model>}
NS=${MODEL%%/*} NAME=${MODEL##*/}
KUBECTL=${KUBECTL:-kubectl}
DASHBOARD=${DASHBOARD:-kybernate-system/dashboard}
PORT=${PORT:-18090}
URL=http://127.0.0.1:$PORT

k() { $KUBECTL "$@"; }
pass=0 fail=0
ok()  { printf 'PASS  %s\n' "$1"; pass=$((pass + 1)); }
bad() { printf 'FAIL  %s\n' "$1"; fail=$((fail + 1)); }
expect() { # expect <description> <timeout seconds> <command...>
	local desc=$1 timeout=$2; shift 2
	local start=$SECONDS
	until "$@" >/dev/null 2>&1; do
		if (( SECONDS - start >= timeout )); then bad "$desc (not within ${timeout}s)"; return 1; fi
		sleep 2
	done
	ok "$desc ($((SECONDS - start))s)"
}
check() { local desc=$1; shift; if "$@" >/dev/null 2>&1; then ok "$desc"; else bad "$desc"; fi; }

k -n "$NS" get model "$NAME" >/dev/null || { echo "model $MODEL not found" >&2; exit 2; }
JAR=$(mktemp -d)
cleanup() {
	[[ -n ${PF:-} ]] && kill "$PF" 2>/dev/null
	k -n "$NS" label model "$NAME" argocd.argoproj.io/instance- >/dev/null 2>&1
	for r in viewer editor; do
		k -n "$NS" delete serviceaccount "kybernate-acc-$r" >/dev/null 2>&1
		k delete clusterrolebinding "kybernate-acc-$r-$NS" >/dev/null 2>&1
	done
	rm -rf "$JAR"
}
trap cleanup EXIT
trap 'exit 130' INT TERM

for r in viewer editor; do
	k -n "$NS" create serviceaccount "kybernate-acc-$r" >/dev/null 2>&1
	k create clusterrolebinding "kybernate-acc-$r-$NS" --clusterrole="kybernate-$r" --serviceaccount="$NS:kybernate-acc-$r" >/dev/null 2>&1
done
( while true; do k -n "${DASHBOARD%%/*}" port-forward "svc/${DASHBOARD##*/}" "$PORT:80" >/dev/null 2>&1; sleep 1; done ) &
PF=$!
expect "the dashboard answers" 60 curl -sf -m 5 "$URL/healthz"

# login <role>: signs in with a fresh token of the role's ServiceAccount.
login() {
	local token
	token=$(k -n "$NS" create token "kybernate-acc-$1" --duration=1h)
	curl -s -m 10 -c "$JAR/$1" -o /dev/null -w '%{http_code}' "$URL/api/login" \
		-H 'Content-Type: application/json' -H 'X-Kybernate-Request: 1' --data-binary @- <<<"{\"token\":\"$token\"}"
}
# call <role> <method> <path> [body]: prints the HTTP status, the body to $JAR/out.
call() {
	local args=(-s -m 20 -b "$JAR/$1" -o "$JAR/out" -w '%{http_code}' -X "$2" "$URL$3")
	[[ $2 != GET ]] && args+=(-H 'X-Kybernate-Request: 1' -H 'Content-Type: application/json' --data-binary "${4:-{\}}")
	curl "${args[@]}"
}
last_action() { k -n "$NS" get model "$NAME" -o jsonpath="{.status.lastAction.$1}"; }

# --- T01 Sessions -------------------------------------------------------------
echo "--- T01 viewer and editor sign in"
check "the viewer signs in" test "$(login viewer)" == 200
check "the editor signs in" test "$(login editor)" == 200
call viewer GET /api/session >/dev/null
check "the viewer may not change models" grep -q '"models":false' "$JAR/out"
call editor GET /api/session >/dev/null
check "the editor may change models" grep -q '"models":true' "$JAR/out"

# --- T02 The model view ----------------------------------------------------------
echo "--- T02 the model list shows the readiness of the nodes"
check "GET /api/models answers" test "$(call viewer GET /api/models)" == 200
check "the model is listed" grep -q "\"name\":\"$NAME\"" "$JAR/out"
check "its nodes report how a replica would start" grep -q '"readiness":{"source"' "$JAR/out"

# --- T03 Actions -------------------------------------------------------------------
echo "--- T03 actions need the editor"
check "the viewer cannot wake the model (403)" test "$(call viewer POST "/api/models/$NS/$NAME/actions" '{"action":"wake","value":"acc-viewer"}')" == 403
check "the editor wakes the model (202)" test "$(call editor POST "/api/models/$NS/$NAME/actions" '{"action":"wake","value":"acc-editor"}')" == 202
woke() { [[ $(last_action value) == acc-editor ]]; }
expect "the gateway carried the wake out" 60 woke
check "an unknown action is refused (400)" test "$(call editor POST "/api/models/$NS/$NAME/actions" '{"action":"explode"}')" == 400
check "an action without the request header is refused (403)" test "$(curl -s -o /dev/null -w '%{http_code}' -b "$JAR/editor" -X POST "$URL/api/models/$NS/$NAME/actions" -d '{"action":"wake"}')" == 403

# --- T04 Settings ------------------------------------------------------------------
echo "--- T04 changing the settings"
MAXSB=$(k -n "$NS" get model "$NAME" -o jsonpath='{.spec.maxStandby}')
check "the viewer cannot change the model (403)" test "$(call viewer PATCH "/api/models/$NS/$NAME" "{\"maxStandby\":${MAXSB:-2}}")" == 403
check "the editor changes maxStandby (200)" test "$(call editor PATCH "/api/models/$NS/$NAME" "{\"maxStandby\":${MAXSB:-2}}")" == 200
check "the template cannot be changed (400)" test "$(call editor PATCH "/api/models/$NS/$NAME" '{"template":{}}')" == 400

# --- T05 GitOps -------------------------------------------------------------------
echo "--- T05 a model managed by Argo CD is read-only"
k -n "$NS" label model "$NAME" argocd.argoproj.io/instance=acceptance --overwrite >/dev/null
call editor GET /api/models >/dev/null
check "the model shows as managed by Argo CD" grep -q '"managedBy":"Argo CD"' "$JAR/out"
check "changing it is refused (409)" test "$(call editor PATCH "/api/models/$NS/$NAME" "{\"maxStandby\":${MAXSB:-2}}")" == 409
check "actions stay possible (202)" test "$(call editor POST "/api/models/$NS/$NAME/actions" '{"action":"end-idle","value":"acc-gitops"}')" == 202
k -n "$NS" label model "$NAME" argocd.argoproj.io/instance- >/dev/null

# --- T06 Live updates --------------------------------------------------------------
echo "--- T06 the event stream carries the models"
timeout 15 curl -s -N -b "$JAR/viewer" "$URL/api/gpunodes/events" >"$JAR/events" 2>/dev/null
check "the first event lists the model" grep -q "\"name\":\"$NAME\"" "$JAR/events"

echo
echo "$pass passed, $fail failed"
(( fail == 0 ))
