#!/bin/sh
set -eu

root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
compose_dir="$root/deploy/compose"
override="$root/test/reliability/compose.override.yaml"
export COMPOSE_PROJECT_NAME=gw-rel
export GW_RUNNER_IMAGE=ai-gateway-fakecli:local
export GOCACHE=${GOCACHE:-${TMPDIR:-/tmp}/gw-rel-go-cache}
export BUILDX_CONFIG=${BUILDX_CONFIG:-${TMPDIR:-/tmp}/gw-rel-buildx}
master_key_file="${TMPDIR:-/tmp}/gw-rel-master-key-$$"
admin_token_file="$compose_dir/secrets/admin-token"
admin_token_created=0
if [ ! -s "$admin_token_file" ]; then
	admin_token_created=1
fi
umask 077
openssl rand -base64 32 > "$master_key_file"
export GW_RELIABILITY_MASTER_KEY_FILE="$master_key_file"

cd "$compose_dir"
compose() {
	docker compose -p "$COMPOSE_PROJECT_NAME" -f compose.yaml -f "$override" "$@"
}
cleanup() {
	status=$?
	if [ "$status" -ne 0 ]; then
		compose logs --no-color || true
	fi
	compose down -v --remove-orphans || status=$?
	rm -f "$master_key_file"
	if [ "$admin_token_created" -eq 1 ]; then
		rm -f "$admin_token_file"
	fi
	return "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM

"$root/scripts/init-admin-token.sh"
compose up -d --build --wait
(cd "$root" && GW_RELIABILITY_URL=${GW_RELIABILITY_URL:-http://127.0.0.1:18280} \
	GW_RELIABILITY_ADMIN_TOKEN_FILE="$compose_dir/secrets/admin-token" \
	go test -tags reliability -count=1 ./test/reliability -v ${GW_REL_RUN:+-run "$GW_REL_RUN"})
