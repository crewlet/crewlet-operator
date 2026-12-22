#!/bin/sh
# Stands in, by the name it is linked under, for a program of publish.yml's
# that asks a registry (docker, helm, cosign, gh), and for sleep, which returns
# at once. Run n of a program answers with line n of $STANDIN/<program>.answers:
# one that begins with `error` on stderr, failing after half a result, any other
# as its result. Each run's arguments are a line of $STANDIN/<program>.runs.
name="${0##*/}"
case "$name $1" in
"helm package") exit 0 ;;
"helm registry")
	cat >/dev/null
	exit 0
	;;
esac
echo "$*" >>"$STANDIN/$name.runs"
[ "$name" != sleep ] || exit 0
answer="$(sed -n "$(grep -c '' "$STANDIN/$name.runs")p" "$STANDIN/$name.answers")"
case "$answer" in
error*)
	echo "half a result"
	printf '%b\n' "$answer" >&2
	exit 1
	;;
esac
# helm says what it pushed on stderr.
[ "$name" != helm ] || exec >&2
printf '%s\n' "$answer"
