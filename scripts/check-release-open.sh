#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Fails if the release of a tag is published, or if the tag is at another commit by now. The release workflow asks before it gives
# anything the tag's name, as a job of it can be run again long after.
# Usage: scripts/check-release-open.sh TAG COMMIT. It needs gh with a token, and the repository in GITHUB_REPOSITORY.
set -euo pipefail
tag=$1 commit=$2
published=$(gh api --paginate "repos/$GITHUB_REPOSITORY/releases" --jq '.[] | select(.draft | not) | .tag_name')
if grep -qxF -- "$tag" <<< "$published"; then echo "$tag is published already" >&2; exit 1; fi
now=$(gh api "repos/$GITHUB_REPOSITORY/commits/refs/tags/$tag" --jq .sha)
[[ $now == "$commit" ]] || { echo "$tag is at $now, and no longer at $commit" >&2; exit 1; }
