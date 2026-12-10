#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
compose_dir="$script_dir/../deploy/compose"
token_file="$compose_dir/admin-token"
if [ -s "$token_file" ]; then
	chmod 600 "$token_file"
	exit 0
fi
umask 077
mkdir -p "$compose_dir"
openssl rand -hex 32 > "$token_file"
chmod 600 "$token_file"
printf 'Created the compose admin token at %s\n' "$token_file"
