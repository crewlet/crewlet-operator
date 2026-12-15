#!/usr/bin/env bash
#
# The node-local floor of a box home kept on a PersistentVolumeClaim
# (docs/reference/box-pods.md, Kept homes): on the kind cluster's default
# class (local-path, WaitForFirstConsumer, Delete), ROUNDS rounds (5) of
#   - a new claim and its first pod, from create to Bound and to Ready;
#   - seeding a synthetic home at the engine's kept-box bound into it (46,900
#     files, about 3,480 MiB of random bytes, so nothing compresses or
#     dedups);
#   - that pod's delete, to gone;
#   - a new pod mounting the claim again, from create to Ready, and a check
#     that it holds every file;
#   - the claim's delete, to its volume gone.
# It is a floor: one node, no attach, no network. Every figure is printed;
# the script exits 1 if a round's check failed.
#
# `make test-e2e-box-pods` runs it after box-pods.sh, on the same cluster.
# Environment: KUBECTL, the pinned kubectl; ROUNDS.

# Conditions are functions until_true runs by name.
# shellcheck disable=SC2329
set -uo pipefail

kubectl="${KUBECTL:-kubectl}"
k() { "$kubectl" "$@"; }
ns=home-floor
img=docker.io/library/busybox:1.37.0
rounds="${ROUNDS:-5}"
want_files=46900
failed=0

now() { date +%s.%N; }
since() { awk -v a="$1" -v b="$(now)" 'BEGIN { printf "%.1f", b - a }'; }
# until_true command...: runs command every 0.2 s until it succeeds, for at
# most 15 minutes.
until_true() {
  local end=$((SECONDS + 900))
  until "$@"; do
    [ "$SECONDS" -lt "$end" ] || return 1
    sleep 0.2
  done
}
bound() { [ "$(k -n "$ns" get pvc home -o jsonpath='{.status.phase}' 2>/dev/null)" = Bound ]; }
ready() {
  [ "$(k -n "$ns" get pod "$1" -o jsonpath='{.status.conditions[?(@.type=="Ready")].status}' 2>/dev/null)" = True ]
}
phase_is() { [ "$(k -n "$ns" get pod "$1" -o jsonpath='{.status.phase}' 2>/dev/null)" = "$2" ]; }
gone() { ! k -n "$ns" get "$@" >/dev/null 2>&1; }
volume_gone() { [ -z "$1" ] || ! k get pv "$1" >/dev/null 2>&1; }
# The namespace's default ServiceAccount, which the API server refuses a pod
# without, is made by a controller a moment after the namespace.
has_account() { k -n "$ns" get serviceaccount default >/dev/null 2>&1; }

pod() {
  k -n "$ns" apply -f - >/dev/null <<EOF
apiVersion: v1
kind: Pod
metadata: {name: $1}
spec:
  terminationGracePeriodSeconds: 0
  containers:
  - name: box
    image: $img
    command: [sleep, "3600"]
    volumeMounts: [{name: home, mountPath: /home/user}]
  volumes:
  - name: home
    persistentVolumeClaim: {claimName: home}
EOF
}

echo "== cluster"
k version 2>/dev/null | sed 's/^/   /'
k get storageclass -o wide | sed 's/^/   /'
df -h / | sed 's/^/   /'
nproc | sed 's/^/   cores: /'

k create namespace "$ns" >/dev/null
until_true has_account || { echo "the namespace's default ServiceAccount was never made"; exit 1; }
# The image pulled once before any round, so no round times a pull.
k -n "$ns" run pull --image="$img" --restart=Never --command -- true >/dev/null ||
  { echo "the image pull's pod was refused"; exit 1; }
until_true phase_is pull Succeeded || { echo "the image pull did not finish"; exit 1; }
k -n "$ns" delete pod pull --wait >/dev/null

printf '\n%-6s %8s %8s %8s %8s %8s %8s %7s %7s\n' round bound_s ready_s seed_s gone_s remount_s pv_gone files MiB
for round in $(seq 1 "$rounds"); do
  k -n "$ns" apply -f - >/dev/null <<EOF
apiVersion: v1
kind: PersistentVolumeClaim
metadata: {name: home}
spec:
  accessModes: [ReadWriteOnce]
  resources: {requests: {storage: 10Gi}}
EOF
  t0=$(now)
  pod first
  until_true bound || { echo "round $round: the claim never bound"; failed=1; break; }
  bound_s=$(since "$t0")
  until_true ready first || { echo "round $round: the first pod never ran"; failed=1; break; }
  ready_s=$(since "$t0")

  t=$(now)
  # shellcheck disable=SC2016 # the box's shell expands it
  k -n "$ns" exec first -- sh -c '
    set -e; cd /home/user
    mkdir big small
    for i in $(seq 1 100); do head -c 34603008 /dev/urandom > big/$i; done
    head -c 191692800 /dev/urandom > blob
    cd small && split -a 5 -b 4096 ../blob && cd .. && rm blob
    sync' || { echo "round $round: seeding failed"; failed=1; break; }
  seed_s=$(since "$t")

  t=$(now)
  k -n "$ns" delete pod first --wait=false >/dev/null
  until_true gone pod first
  gone_s=$(since "$t")

  t=$(now)
  pod again
  until_true ready again || { echo "round $round: the claim was not mounted again"; failed=1; break; }
  remount_s=$(since "$t")
  files=$(k -n "$ns" exec again -- sh -c 'find /home/user -type f | wc -l')
  mib=$(k -n "$ns" exec again -- sh -c 'du -sm /home/user | cut -f1')
  if [ "$files" != "$want_files" ]; then
    echo "round $round: the claim held $files files, not $want_files"
    failed=1
  fi

  volume=$(k -n "$ns" get pvc home -o jsonpath='{.spec.volumeName}')
  k -n "$ns" delete pod again --wait >/dev/null
  t=$(now)
  k -n "$ns" delete pvc home --wait=false >/dev/null
  until_true volume_gone "$volume" || { echo "round $round: the claim's volume $volume stayed"; failed=1; }
  pv_s=$(since "$t")

  printf '%-6s %8s %8s %8s %8s %8s %8s %7s %7s\n' "$round" "$bound_s" "$ready_s" "$seed_s" "$gone_s" \
    "$remount_s" "$pv_s" "$files" "$mib"
done

k delete namespace "$ns" --wait=false >/dev/null
exit "$failed"
