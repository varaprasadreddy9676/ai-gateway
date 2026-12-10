#!/bin/sh
set -eu

script_dir=$(CDPATH= cd -- "$(dirname -- "$0")" && pwd)
compose_dir="$script_dir/../deploy/compose"
secrets_dir="$compose_dir/secrets"
token_file="$secrets_dir/admin-token"
master_key_file="$secrets_dir/master-key"
legacy_token_file="$compose_dir/admin-token"
legacy_master_key_file="$compose_dir/master-key"
umask 077
mkdir -p "$secrets_dir"
chmod 700 "$secrets_dir"
if [ ! -s "$token_file" ]; then
	if [ -s "$legacy_token_file" ]; then
		mv "$legacy_token_file" "$token_file"
	else
		openssl rand -hex 32 > "$token_file"
		printf 'Created the compose admin token at %s\n' "$token_file"
	fi
fi
if [ ! -s "$master_key_file" ]; then
	if [ -s "$legacy_master_key_file" ]; then
		mv "$legacy_master_key_file" "$master_key_file"
	else
		openssl rand -base64 32 > "$master_key_file"
		printf 'Created the compose master key at %s\n' "$master_key_file"
	fi
fi
chmod 644 "$token_file" "$master_key_file"
