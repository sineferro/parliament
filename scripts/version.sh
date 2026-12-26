#!/bin/sh
# SPDX-License-Identifier: BSD-3-Clause
# Prints the version of the source whose root it runs in, for a build to stamp into the program: seven characters of the commit,
# after the tag where the commit has one, and with -dirty where a file was changed or added since. In an archive that git made
# there is no repository, and scripts/archived.txt has what git wrote into it. It fails where neither says anything: source
# that lies inside of another repository would else have the version of that.
set -eu
if [ ! -f go.mod ] || [ ! -f scripts/archived.txt ]; then
	echo "version.sh: not at the root of the source" >&2
	exit 1
fi
dirty=
if [ "$(git rev-parse --show-toplevel 2>/dev/null)" = "$(pwd -P)" ]; then
	commit=$(git rev-parse --verify HEAD)
	tags=$(git tag --points-at HEAD --list 'v[0-9]*' --sort=-version:refname)
	# The commit of a release may have the tags of its rehearsals too, as v1.2.0-rc.1.
	tag=$(printf '%s\n' "$tags" | grep -v -e - | head -n 1)
	tag=${tag:-$(printf '%s\n' "$tags" | head -n 1)}
	status=$(git --no-optional-locks status --porcelain --untracked-files=normal)
	if [ -n "$status" ]; then dirty=-dirty; fi
else
	commit=$(sed -n 's/^commit \([0-9a-f]\{40\}\)$/\1/p' scripts/archived.txt)
	# Between two tags git describes a commit as v1.2.0-3-g0123456. That is not the tag of this commit.
	tag=$(sed -n 's/^tag \(v[0-9][0-9.]*\)$/\1/p' scripts/archived.txt)
	if [ -z "$commit" ]; then
		echo "version.sh: neither a repository nor an archive that git made" >&2
		exit 1
	fi
fi
printf '%s\n' "${tag:+$tag-}$(printf '%s' "$commit" | cut -c1-7)$dirty"
