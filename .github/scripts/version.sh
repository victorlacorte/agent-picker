#!/usr/bin/env bash
# Checks and compares release versions. A release tag is "v" plus the version.
#
# A version is X.Y.Z or X.Y.Z-rc.N, using integers without leading zeros. The
# grammar is a strict subset of semver, so precedence is easy to get right:
# X.Y.Z-rc.N sorts before X.Y.Z, and release candidates sort by N.
#
# Usage:
#   version.sh check V       Fail unless V is a valid version.
#   version.sh cmp A B       Print -1, 0 or 1 as A is lower than, equal to or higher than B.
#   version.sh max           Print the highest valid version read from stdin, one per
#                            line. Invalid lines are ignored. Prints nothing if none.
set -euo pipefail

readonly num='(0|[1-9][0-9]{0,8})'
readonly pattern="^${num}\.${num}\.${num}(-rc\.${num})?$"

valid() {
  [[ "$1" =~ $pattern ]]
}

# Splits a valid version into five integers: X Y Z, then 0 N for X.Y.Z-rc.N or
# 1 0 for X.Y.Z, so comparing the fields in order gives semver precedence.
fields() {
  [[ "$1" =~ $pattern ]]
  if [[ -n "${BASH_REMATCH[4]}" ]]; then
    printf '%s %s %s 0 %s\n' "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}" "${BASH_REMATCH[5]}"
  else
    printf '%s %s %s 1 0\n' "${BASH_REMATCH[1]}" "${BASH_REMATCH[2]}" "${BASH_REMATCH[3]}"
  fi
}

cmp() {
  local -a a b
  read -ra a <<< "$(fields "$1")"
  read -ra b <<< "$(fields "$2")"
  local i
  for i in 0 1 2 3 4; do
    if (( a[i] < b[i] )); then
      echo -1
      return
    fi
    if (( a[i] > b[i] )); then
      echo 1
      return
    fi
  done
  echo 0
}

require_valid() {
  if ! valid "$1"; then
    printf 'Version "%s" must have the form X.Y.Z or X.Y.Z-rc.N, using integers without leading zeros.\n' "$1" >&2
    exit 1
  fi
}

case "${1-}" in
  check)
    [[ $# -eq 2 ]] || { echo 'Usage: version.sh check V' >&2; exit 2; }
    require_valid "$2"
    ;;
  cmp)
    [[ $# -eq 3 ]] || { echo 'Usage: version.sh cmp A B' >&2; exit 2; }
    require_valid "$2"
    require_valid "$3"
    cmp "$2" "$3"
    ;;
  max)
    highest=""
    while IFS= read -r line || [[ -n "$line" ]]; do
      valid "$line" || continue
      if [[ -z "$highest" || "$(cmp "$line" "$highest")" == 1 ]]; then
        highest="$line"
      fi
    done
    [[ -z "$highest" ]] || printf '%s\n' "$highest"
    ;;
  *)
    echo 'Usage: version.sh check V | cmp A B | max' >&2
    exit 2
    ;;
esac
