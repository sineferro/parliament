#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
#
# test-action.sh PARLIAMENT TYTO
#
# Tests action.yml with the two programs, as GitHub's runner would run it, on releases that a git and a curl of its own have. How
# a release is checked, and all that can go wrong with a program, has its tests in libhootl, beside the action that action.yml
# uses for that. LIBHOOTL is a work tree of libhootl to take that from, in place of the release that action.yml names. It needs
# go, node, curl and jq.
set -euo pipefail
[ "$(uname)" = Linux ] || { echo 'NOT RUN: the action is for Linux alone'; exit 0; }
parliament=$(realpath "$1") tyto=$(realpath "$2")
cd "$(dirname "$0")/.."
work=$(mktemp -d)
export RUNNER_TEMP=$work/temp GITHUB_WORKSPACE=$work/workspace STATE=$work/state
mkdir "$RUNNER_TEMP" "$GITHUB_WORKSPACE" "$STATE" "$work/bin"

# start NAME INPUT=VALUE...: the step NAME
start() {
	# Through a pipe, as the runner reads it: a program that held the pipe would never let the step end.
	"$work/play" start -use sineferro/libhootl/actions/run-release="$LIBHOOTL/actions/run-release" \
		"$work/$1" . "${@:2}" 2>&1 | cat >"$work/$1.log"
}
# finish NAME: the end of the job, for the step NAME
finish() { "$work/play" end "$work/$1" >"$work/$1.end" 2>&1; }
out() { sed -n "s/^$2=//p" "$work/$1.out"; }
dir() { dirname "$(out "$1" act)"; }
bmc() { jq -r --arg name "$2" '.[] | select(.name == $name) | .bmcs[0].redfish' "$(out "$1" inventory)"; } # bmc STEP MACHINE
power() { # power STEP MACHINE
	curl -sSkf -u "$(out "$1" username):$(out "$1" password)" "https://$(bmc "$1" "$2")/redfish/v1/Systems/1" | jq -r .PowerState
}
left() {
	echo "$(find "$RUNNER_TEMP" -mindepth 1 -maxdepth 1 | wc -l) directories, $(pgrep -fc "$RUNNER_TEMP/" || true) processes"
}
fail() {
	echo "test-action.sh: $*" >&2
	tail -n 20 "$work"/*.log "$work"/*.end >&2 || true
	exit 1
}
is() { [ "$2" = "$3" ] || fail "$1: '$2', and not '$3'"; }
has() { grep -qE -- "$2" "$work/$1" || fail "$1 does not have: $2"; }
refused() { # refused WORDS INPUT=VALUE...: the step fails, says why, and leaves nothing, and its end has nothing to say
	local why=$1
	shift
	if start refused "$@"; then fail "not refused: $why"; fi
	has refused.log "^::error::.*$why"
	is "after the refusal, $why" "$(left)" '0 directories, 0 processes'
	finish refused || fail "the end failed after the refusal: $why"
	is "the end after the refusal, $why" "$(cat "$work/refused.end")" ''
}
cleanup() {
	local file
	for file in "$RUNNER_TEMP"/*/pid; do
		if [ -e "$file" ]; then kill -KILL "$(cat "$file")" 2>/dev/null || true; fi
	done
	rm -rf "$work"
}
trap cleanup EXIT

# The commit that action.yml names has to be that of the release beside it. A commit that is not released is refused here.
pin=$(sed -n 's|.*uses: sineferro/libhootl/actions/run-release@||p' action.yml | sort -u)
if [ -z "${LIBHOOTL:-}" ]; then
	libhootl=$(${GO:-go} mod download -json "github.com/sineferro/libhootl@${pin#* # }") ||
		fail "action.yml names ${pin#* # } of libhootl, which is no release"
	is 'the commit of libhootl in action.yml' "${pin% # *}" "$(jq -r .Origin.Hash <<<"$libhootl")"
	LIBHOOTL=$(jq -r .Dir <<<"$libhootl")
fi
GOWORK=off ${GO:-go} build -C "$LIBHOOTL" -o "$work/play" ./internal/playaction
built=(program="$parliament" tyto="$tyto")

# Two in one job, the second with a login, a site and ports of its own.
mkdir "$GITHUB_WORKSPACE/my"
cp -r examples/rack/roost "$GITHUB_WORKSPACE/my/roost"
cat >"$GITHUB_WORKSPACE/my/site.yaml" <<'END'
apiVersion: parliament/v0
kind: Site
places: {r1: {kind: rack}}
kinds: {server: {platform: server}}
feeds: {main: {at: r1}}
enclosures: {"server-{1..2}": {kind: server, at: "r1/{1..2}", feeds: {from: [main]}}}
END
# Below the ports that Linux gives out as free ones, so that no other node gets one of them meanwhile.
taken() { (exec 3<>"/dev/tcp/127.0.0.1/$1") 2>/dev/null; }
port=20001
while taken "$port" || taken "$((port + 1))"; do port=$((port + 2)); done
start one "${built[@]}" || fail 'the first does not start'
start two "${built[@]}" site=my/site.yaml roost=my/roost username=root password=$'example-password-2\n' \
	port="$port" args=$'--name=two\n\n  --graphql=false' || fail 'the second does not start'
is 'a tray of the first' "$(power one tray-1)" On
is 'a server of the second' "$(power two server-2)" On
is 'the login that was given' "$(out two username) $(out two password)" 'root example-password-2'
is 'the ports of the second' "$(bmc two server-1) $(bmc two server-2)" "127.0.0.1:$port 127.0.0.1:$((port + 1))"
is 'where the BMCs of the first are' "$(jq '[.[].bmcs[].redfish | select(startswith("127.0.0.1:"))] | length' \
	"$(out one inventory)")" 6
tr '\0' '\n' <"/proc/$(cat "$(dir two)/pid")/cmdline" >"$work/two.args"
is 'the flags of args' "$(grep -cxE -- '--name=two|--graphql=false' "$work/two.args")" 2
is 'the session of the site, which a signal to the step does not reach' \
	"$(ps -o sid= -p "$(cat "$(dir one)/pid")" | tr -d ' ')" "$(cat "$(dir one)/pid")"

# Its program acts on the one site alone, and says by its status that a call was refused.
up() { "$(out "$1" act)" status | jq -c '.facts.enclosures | map(.ac) | all'; }
is 'the first' "$(up one)" true
for feed in whip-1 whip-2; do "$(out one act)" facts/feed '{"feed":"'"$feed"'","on":false}' >"$work/fed"; done
for _ in {1..100}; do
	if ! curl -sk -o "$work/dark" "https://$(bmc one tray-1)/redfish/v1"; then break; fi
	sleep 0.1
done
if curl -sk -o "$work/dark" "https://$(bmc one tray-1)/redfish/v1"; then fail 'a BMC without power answers'; fi
is 'the second, without the feeds of the first' "$(up two)" true
if "$(out one act)" facts/feed '{"feed":"none","on":false}' >"$work/none" 2>&1; then fail 'act passed over a refusal'; fi
is 'the operator API by the other outputs' "$(curl -sS -o "$work/status" -w '%{http_code}' \
	-H "Authorization: Bearer $(out one token)" "$(out one operator)/status")" 200

# What is secret is masked before anything else is said, and stands nowhere else.
for step in one two; do
	for secret in password token; do
		is "the lines of $step with its $secret" "$(grep -nF "$(out "$step" "$secret")" "$work/$step.log" | cut -d: -f2-)" \
			"::add-mask::$(out "$step" "$secret")"
	done
	is "the first lines of $step" "$(head -n 2 "$work/$step.log" | grep -c '^::add-mask::')" 2
	if grep -qF "$(out "$step" token)" "/proc/$(cat "$(dir "$step")/pid")/cmdline"; then fail "a token is in an argument"; fi
done

# Ports that are in use end the start of a third, and the two go on.
if start three "${built[@]}" port="$port"; then fail 'a port was given twice'; fi
has three.log '^::error::parliament ended with 10: .*did not start'
is 'after a third that did not start' "$(left)" '2 directories, 10 processes'

# The end of the job: the second's leaves the first, and the logs of the nodes are shown too.
echo 'the last line' >>"$(out two dir)/server-1.log"
finish two || fail 'the end of the second failed'
is 'after the end of the second' "$(left)" '1 directories, 7 processes'
has two.end '^::group::What server-1 logged'
has two.end '^the last line$'
# One that ended by itself, whose nodes end with it.
kill -KILL "$(cat "$(dir one)/pid")"
while kill -0 "$(cat "$(dir one)/pid")" 2>/dev/null; do sleep 0.1; done
finish one || fail 'the end of the first failed'
has one.end '^::warning::parliament ended before the job did'
is 'after all' "$(left)" '0 directories, 0 processes'

refused 'parliament ended with 2: .*none.yaml' "${built[@]}" site=none.yaml
refused "port: 'x' is no port" "${built[@]}" port=x
refused "args: '--name two' is not one flag" "${built[@]}" args='--name two'
refused 'args: --listen is for the action' "${built[@]}" args=--listen=0.0.0.0:0
refused 'ended with ENOENT' program=none tyto="$tyto"

# A release of each, that of parliament with an annotated tag.
cat >"$work/bin/git" <<'STUB'
#!/usr/bin/env bash
[ "$1 $2 ${3%/*}" = 'ls-remote --tags https://github.com/sineferro' ] || { echo "git stub: $*" >&2; exit 99; }
cat "$STATE/${3##*/}/tags"
STUB
cat >"$work/bin/curl" <<'STUB'
#!/usr/bin/env bash
set -euo pipefail
[ "$1 $2 $3 $4" = '-fsSL --retry 3 -o' ] || { echo "curl stub: $*" >&2; exit 99; }
from=${6#https://github.com/sineferro/}
cp "$STATE/${from/releases\/download\//}" "$5"
STUB
chmod +x "$work/bin"/*
tested=$(sed -n 's/^ARG TYTO=//p' images/Dockerfile)
version=$(sed -n 's/^ *version: \(v[0-9][^ ]*\) #.*/\1/p' action.yml)
commit=$(printf 'a%.0s' {1..40}) object=$(printf 'c%.0s' {1..40}) other=$(printf 'b%.0s' {1..40})
arch=$(case $(uname -m) in x86_64) echo amd64 ;; *) echo arm64 ;; esac)
release() { # release PROJECT TAG STAMP PROGRAM: what is published at TAG says that it is STAMP
	mkdir -p "$STATE/$1/$2"
	# shellcheck disable=SC2016 # it is the program that expands $@
	printf '#!/bin/sh\n[ "$1" != --version ] || { echo %s; exit; }\nexec "%s" "$@"\n' "$3" "$4" >"$STATE/$1/$2/$1-linux-$arch"
	(cd "$STATE/$1/$2" && sha256sum "$1-linux-$arch" >SHA256SUMS)
}
release parliament "$version" "$version-aaaaaaa" "$parliament"
release tyto "$tested" "$tested-bbbbbbb" "$tyto"
printf '%s\trefs/tags/%s\n' "$object" "$version" "$commit" "$version^{}" >"$STATE/parliament/tags"
printf '%s\trefs/tags/%s\n' "$commit" v9.9.9 "$other" "$tested" >"$STATE/tyto/tags"
with_stubs=$work/bin:$PATH
PATH=$with_stubs start release || fail 'the release does not start'
has release.log "^This is parliament $version-aaaaaaa\$"
has release.log "^This is tyto $tested-bbbbbbb\$"
is 'the release' "$(power release tray-1)" On
finish release || fail 'the end of the release failed'
echo >>"$STATE/tyto/$tested/tyto-linux-$arch"
PATH=$with_stubs refused "of tyto $tested is not what the release.s SHA256SUMS says"
echo 'test-action.sh: passed'
