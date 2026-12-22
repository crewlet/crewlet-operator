#!/usr/bin/env bash
#
# check-tag.sh — fail unless a tag just pushed names the digest it was pushed
# at.
#
#   scripts/check-tag.sh <image:tag> <digest>
#
# publish.yml reads back with it each tag it signs or builds on, in the same
# second the push ended. The registry can still answer "not found" then, so a
# read that ERRS is asked again: five reads, five seconds apart, which is 20
# seconds for the registry to show what it took. A read that ANSWERS is final:
# a tag naming another digest fails at once, since the push did not do what the
# build signs or tests next.
set -euo pipefail

if [ "$#" -ne 2 ]; then
	echo "usage: check-tag.sh <image:tag> <digest>" >&2
	exit 2
fi
tag="$1" want="$2"
reads=5 pause=5

said="$(mktemp)"
trap 'rm -f "$said"' EXIT

for ((n = 1; n <= reads; n++)); do
	if got="$(docker buildx imagetools inspect "$tag" --format '{{.Manifest.Digest}}' 2>"$said")"; then
		if [ "$got" != "$want" ]; then
			echo "::error::$tag names ${got:-no digest}, not $want"
			exit 1
		fi
		exit 0
	fi
	# One line: an annotation ends at the first newline.
	error="$(tr '\n' ' ' <"$said")"
	if [ "$n" -lt "$reads" ]; then
		echo "$tag: read $n of $reads failed, the next in ${pause}s: $error"
		sleep "$pause"
	fi
done
echo "::error::$tag could not be read back in $reads reads: $error"
exit 1
