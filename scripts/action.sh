#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
#
# action.sh files|outputs
#
# What action.yml does itself: it makes the files that parliament starts with, and the outputs once the site is up.
set -euo pipefail
umask 077

fail() { # fail TEXT
	echo "::error::${1//%/%25}"
	exit 1
}
put() { printf '%s=%s\n' "$1" "$2" >>"$GITHUB_OUTPUT"; }
random() { od -An -v -tx1 -N "$1" /dev/urandom | tr -d ' \n'; }

files() {
	local flag secret token dir
	# A secret often ends with a newline, which read leaves out.
	read -r secret <<<"$PASSWORD"
	secret=${secret:-$(random 8)}
	token=$(random 24)
	echo "::add-mask::${secret//%/%25}"
	echo "::add-mask::$token"

	[[ $PORT =~ ^([0-9]{1,5})?$ ]] || fail "port: '$PORT' is no port"
	while read -r flag; do
		[[ -z $flag || $flag =~ ^--([a-z0-9-]+)(=.*)?$ ]] || fail "args: '$flag' is not one flag, as --name=value"
		case ${BASH_REMATCH[1]:-} in
		accounts | address | cert | client-ca | dir | key | listen | port | prefix | roost | token-file | tyto)
			fail "args: --${BASH_REMATCH[1]} is for the action itself to give"
			;;
		esac
	done <<<"$ARGS"

	dir=$(mktemp -d "$RUNNER_TEMP/parliament-XXXXXX")
	printf '%s:%s:Administrator\n' "$LOGIN" "$secret" >"$dir/accounts"
	printf %s "$token" >"$dir/token"
	# The tyto that this commit of parliament is tested with.
	put tyto "$(sed -n 's/^ARG TYTO=//p' "$GITHUB_ACTION_PATH/images/Dockerfile")"
	put dir "$dir"
	put site "${SITE:-$GITHUB_ACTION_PATH/examples/small-rack/rack.yaml}"
	put roost "${ROOST:-$GITHUB_ACTION_PATH/examples/rack/roost}"
	put address "${PORT:+--address=127.0.0.1}"
	put port "${PORT:+--port=$PORT}"
	put username "$LOGIN"
	put password "$secret"
	put token "$token"
}

outputs() {
	local operator
	at() { sed -n "s/.*\"$1\":\"\([^\"]*\)\".*/\1/p" <<<"$READY"; }
	operator=$(at api)/v0
	printf 'Authorization: Bearer %s' "$(<"$DIR/token")" >"$DIR/header"
	cat >"$DIR/act" <<END
#!/bin/sh
exec curl -sS --fail-with-body --noproxy '*' -H '@$DIR/header' \${2+--data-binary "\$2"} "$operator/\$1"
END
	chmod u+x "$DIR/act"
	put inventory "$(at inventory)"
	put act "$DIR/act"
	put operator "$operator"
	put dir "$DIR/run"
	echo "Every BMC of the site answers. The inventory is $(at inventory)"
}

"$1"
