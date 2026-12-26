#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# In a container of a lab: fails unless each program runs there, by its name as the kernel has it, and each process of it is of
# user 1000, without any capability or a way to one. scripts/check-images.sh runs it.
# Usage: check-rights.sh PROGRAM...
set -euo pipefail
wrong=0
for program in "$@"; do
  mapfile -t of < <(grep -lsxF "Name:"$'\t'"$program" /proc/[0-9]*/status)
  if [[ ${#of[@]} = 0 ]]; then
    echo "check-rights.sh: $program does not run" >&2
    wrong=1
  fi
  for status in "${of[@]}"; do
    has=$(awk '
      ($1 == "Uid:" || $1 == "Gid:") && ($2 != 1000 || $3 != 1000 || $4 != 1000 || $5 != 1000) ||
      $1 ~ /^Cap/ && $2 !~ /^0+$/ || $1 == "NoNewPrivs:" && $2 != 1 { $1 = $1; printf "%s; ", $0 }' "$status")
    [[ -z $has ]] || { echo "check-rights.sh: $program has $has" >&2; wrong=1; }
  done
done
exit "$wrong"
