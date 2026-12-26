#!/usr/bin/env bash
# SPDX-License-Identifier: BSD-3-Clause
# Has a machine of a lab send to each target, and fails unless the lab's rules let through just what they are to. It runs as root
# in the container that has lab0, and scripts/check-images.sh gives the machine the program that sends what it is told to.
# What counts is what gets past the rules, by a mark that a packet gets as it comes in. An answer would say less: nothing may
# listen there, a network of compose without a way out stops what the rules let through, and nobody answers to UDP.
# Usage: try-machine.sh MACHINE GATEWAY TARGET..., the machine's address, the lab's own beside it, and targets as
# yes:tcp:pod:7443 or no:udp:192.0.2.1:53. pod is the container's own address, and beside is another on its network.
set -euo pipefail
machine=$1 gateway=$2
shift 2
read -r out pod < <(ip -4 -o address show scope global | awk '$2 != "lab0" {sub("/.*", "", $4); print $2, $4; exit}')
sends=() rules='' passes=''
for target in "$@"; do
  IFS=: read -r _ protocol address port <<< "$target"
  case $address in
  gateway) address=$gateway ;;
  pod) address=$pod ;;
  beside) address=${pod%.*}.250 ;;
  # a way there, or the kernel would refuse for want of one what the rules let through
  *) ip route replace "$address" dev "$out" ;;
  esac
  sends+=("$protocol $address $port $gateway")
  rules+="iifname lab0 ip daddr $address $protocol dport $port meta mark set ${#sends[@]} counter;"
  passes+="meta mark ${#sends[@]} counter;"
done
# The rules are at 0, and a packet that they drop does not get to 100
nft -f - <<< "table inet try {
  chain sent { type filter hook prerouting priority -250; $rules }
  chain passes { $passes }
  chain in { type filter hook input priority 100; jump passes; }
  chain through { type filter hook forward priority 100; jump passes; }
}"
trap 'nft delete table inet try' EXIT
counts() { nft list chain inet try "$1" | sed -n 's/.* counter packets \([0-9]*\) .*/\1/p'; }

# until each came twice, so that what became of the first is known
for ((left = 150; ; left--)); do
  mapfile -t sent < <(counts sent)
  waits=0
  for n in "${sent[@]}"; do ((n >= 2)) || waits=1; done
  if [[ $waits = 0 && ${#sent[@]} = "$#" ]]; then break; fi
  ((left > 0)) || { echo "try-machine.sh: the machine did not send to each of $*: ${sent[*]}" >&2; exit 1; }
  for one in "${sends[@]}"; do echo "$one" > "/dev/udp/$machine/7000"; done
  sleep 2
done
mapfile -t passed < <(counts passes)
[[ ${#passed[@]} = "$#" ]]
wrong=0
for target in "$@"; do
  got=no
  if ((passed[0] > 0)); then got=yes; fi
  passed=("${passed[@]:1}")
  if [[ $got != "${target%%:*}" ]]; then
    echo "try-machine.sh: ${target#*:}: a machine gets there: $got" >&2
    wrong=1
  fi
done
exit "$wrong"
