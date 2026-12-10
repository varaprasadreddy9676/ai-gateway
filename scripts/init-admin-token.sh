#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
compose_dir="$script_dir/../deploy/compose"
token_file="$compose_dir/admin-token"
master_key_file="$compose_dir/master-key"
umask 077
mkdir -p "$compose_dir"
if [ ! -s "$token_file" ]; then
	openssl rand -hex 32 > "$token_file"
	printf 'Created the compose admin token at %s\n' "$token_file"
fi
if [ ! -s "$master_key_file" ]; then
	openssl rand -base64 32 > "$master_key_file"
	printf 'Created the compose master key at %s\n' "$master_key_file"
fi
chmod 600 "$token_file" "$master_key_file"
