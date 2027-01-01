#!/usr/bin/env bash
#
# A company's box pods on a real cluster: the operator from this tree runs a
# company whose engine starts each executor box as a pod in the Company's own
# namespace, through its own Kubernetes executor, with its own ServiceAccount
# token, under the guards the operator builds (docs/reference/box-pods.md)
# and, where BOX_ADMISSION names one, a platform's own admission. It checks
# that:
#
#   (a) a box inside the quota and the admission rules runs, and is given its
#       disk; and its image, the box base image (box/Dockerfile) with a harness
#       baked in, starts that harness, which opens its session;
#   (b) a box past spec.boxLimit, or past its lease, is refused with a reason;
#   (c) a box pod that asks for a privileged or host setting, mounts a
#       Secret or takes its environment is refused by admission, as the
#       engine's own identity, which may make no Secret at all;
#   (d) the engine's usage counting reports the boxes on the Company;
#   (e) the class keeps each conversation's home on a claim of kind's
#       default class (local-path, WaitForFirstConsumer, Delete): the box's
#       claim is made, Bound and owned by its pod, and goes with a box that
#       ends unkept; a claim that is not a home's shape, a change of a home's
#       spec, and a change or delete of a claim that is no home are refused
#       as the engine's own identity; and the Company's data claim, of the
#       same class, binds beside the homes' quota;
#   and that deleting the Company removes its boxes, their homes and their
#   guards. No turn here settles (below), so no home is kept or taken.
#
# `make test-e2e-box-pods` creates the kind cluster, runs this and deletes the
# cluster. Every check prints ok or FAIL; the script exits 1 if any failed.
#
# Environment (the make target sets the first five):
#   KIND, KUBECTL, KUSTOMIZE, KIND_CLUSTER  the pinned tools and the cluster
#   CREWLET_IMG          the engine image the engine pod's is built from
#                        (make e2e-engine-image)
#   BOX_ADMISSION        optional: a kustomization of a platform's admission for
#                        box pods, applied before the company is created
#   BOX_ADMISSION_CASES  optional: a JSON file of more refused box pods for (c),
#                        [{"what": "...", "patch": "<jq filter>", "refusal": "<regex>"}];
#                        a filter reads the node's name as $node
#   BOX_NODE_LABEL       the label of the nodes boxes run on, key=value
#                        (example.com/sandbox=true)
#   BOX_TOLERATION       the taint boxes tolerate there, key=value:effect
#                        (example.com/pool=boxes:NoSchedule)
#
# Needs docker, jq and make. The harness is Kimi Code, which runs on the box's
# Node.js, from the lock images/kimi-code holds. Its model is at an address of
# RFC 5737's that nothing answers, so no model is ever called: each run waits
# there until its turn's timeout ends it, and with it the box. The engine's own
# image has a stand-in for it (engine.Dockerfile).

# Checks name their conditions as functions that within runs.
# shellcheck disable=SC2329
set -uo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
# Paths the caller gives are read from where it runs this, before the cd.
admission="${BOX_ADMISSION:+$(realpath "$BOX_ADMISSION")}"
admission_cases="${BOX_ADMISSION_CASES:+$(realpath "$BOX_ADMISSION_CASES")}"
cd "$root" || exit 1

kind="${KIND:-kind}"
kubectl="${KUBECTL:-kubectl}"
kustomize="${KUSTOMIZE:-kustomize}"
cluster="${KIND_CLUSTER:?KIND_CLUSTER names the kind cluster: run make test-e2e-box-pods}"
engine_ref="${CREWLET_IMG:?CREWLET_IMG names the engine image: run make test-e2e-box-pods}"
node_label="${BOX_NODE_LABEL:-example.com/sandbox=true}"
toleration="${BOX_TOLERATION:-example.com/pool=boxes:NoSchedule}"

manager_img=example.com/crewlet-operator:v0.0.1
engine_img=example.com/crewlet:e2e
manager_ns=crewlet-operator-system
tenants="box-pods"
company=acme
engine_pod=$company-data-0
# Every request (c) judges is made as the engine's own ServiceAccount.
as_engine=(--as "system:serviceaccount:$tenants:$company-engine")

work="$(mktemp -d)"
trap 'kill $(jobs -p) 2>/dev/null; rm -rf "$work"' EXIT
# The engine's log, followed from when it is ready, with the runtime's UTC
# timestamps, so a check reads what it said since a moment.
engine_log="$work/engine.log"
touch "$engine_log"
passed=0
failed=0
ok() { passed=$((passed + 1)); echo "ok    $*"; }
bad() { failed=$((failed + 1)); echo "FAIL  $*"; }
say() { printf '\n== %s\n' "$*"; }
show() { sed 's/^/      /'; }
k() { "$kubectl" "$@"; }
# The box pods share the Company's namespace with its engine and data pods:
# every look for a box selects the labels the engine gives one.
boxes=(-l 'app.kubernetes.io/managed-by=crewlet,app.kubernetes.io/component=box')

# within seconds command...: runs command every two seconds until it succeeds,
# for at most seconds.
within() {
  local deadline=$((SECONDS + $1))
  shift
  until "$@"; do
    [ "$SECONDS" -ge "$deadline" ] && return 1
    sleep 2
  done
}

dump() {
  say "State for the failures above"
  k -n "$tenants" get company "$company" -o jsonpath='{range .status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}' 2>&1 | show
  k get pods -A -o wide 2>&1 | show
  k -n "$tenants" get events --sort-by=.lastTimestamp 2>&1 | tail -20 | show
  tail -60 "$engine_log" | show
  k -n "$manager_ns" logs deploy/crewlet-operator-controller-manager --tail=40 2>&1 | show
}

finish() {
  [ "$failed" -gt 0 ] && dump
  printf '\n%d passed, %d failed\n' "$passed" "$failed"
  [ "$failed" -eq 0 ]
  exit
}

fatal() {
  bad "$*"
  finish
}

condition() { # type: "status reason: message" of the Company's condition
  k -n "$tenants" get company "$company" \
    -o jsonpath="{range .status.conditions[?(@.type==\"$1\")]}{.status} {.reason}: {.message}{end}" 2>/dev/null
}
condition_is() { [[ "$(condition "$1")" == "$2"* ]]; }

engine_log_since() { # since pattern: the engine's first log line since then matching pattern
  awk -v since="${1%Z}" '$1 >= since' "$engine_log" | grep -m1 -E "$2" | cut -d' ' -f2-
}

# --- Cluster, operator and engine ----------------------------------------------------------

say "Cluster, operator and engine"
node="$("$kind" get nodes --name "$cluster" | head -1)"
[ -n "$node" ] || fatal "kind cluster $cluster has no node"
echo "kind cluster $cluster, node $node, Kubernetes $(k version -o json | jq -r .serverVersion.gitVersion)"

make --no-print-directory docker-build IMG="$manager_img" >"$work/build.log" 2>&1 ||
  { tail -20 "$work/build.log"; fatal "the manager image did not build"; }
"$kind" load docker-image --name "$cluster" "$manager_img" >"$work/load.log" 2>&1 ||
  { cat "$work/load.log"; fatal "the manager image did not load"; }

# The engine runs the image built from CREWLET_IMG, which the node is given.
make --no-print-directory e2e-engine-image CREWLET_IMG="$engine_ref" E2E_ENGINE_IMG="$engine_img" >"$work/engine-build.log" 2>&1 ||
  { tail -20 "$work/engine-build.log"; fatal "the engine image did not build"; }
grep '^Crewlet engine image: ' "$work/engine-build.log"
"$kind" load docker-image --name "$cluster" "$engine_img" >"$work/load.log" 2>&1 ||
  { cat "$work/load.log"; fatal "the engine image did not load"; }

# The box pods policy requires the boxes' image by digest, and this one is in no
# registry: it is built here, and loaded into the node, which is then told
# its digest as a name, so the kubelet finds it there and pulls nothing. The
# harness is baked in as docs/reference/box-pods.md shows, FROM the box base
# image, with npm in that image installing the lock.
box_base=example.com/crewlet-box:v0.0.1
box_img=example.com/crewlet-box-kimi-code:v0.0.1
{
  make --no-print-directory box-build BOX_IMG="$box_base" &&
    docker build -t "$box_img" --build-arg BOX_IMAGE="$box_base" -f - images/kimi-code <<'EOF'
ARG BOX_IMAGE
FROM ${BOX_IMAGE}
USER root
WORKDIR /opt/kimi-code
COPY package.json package-lock.json ./
RUN HOME=/tmp/npm npm ci --omit=optional --ignore-scripts --no-audit --no-fund \
    && rm -rf /tmp/npm \
    && ln -s /opt/kimi-code/node_modules/@moonshot-ai/kimi-code/dist/main.mjs /usr/local/bin/kimi
USER 10001:10001
WORKDIR /home/user
EOF
} >"$work/box.log" 2>&1 || { tail -40 "$work/box.log"; fatal "the box image did not build"; }
"$kind" load docker-image --name "$cluster" "$box_img" >"$work/load.log" 2>&1 ||
  { cat "$work/load.log"; fatal "the box image did not load"; }
node_images() { docker exec "$node" ctr --namespace=k8s.io images "$@"; }
box_digest="$(node_images ls "name==$box_img" | awk 'NR == 2 {print $3}')"
[[ "$box_digest" == sha256:* ]] || fatal "the node does not name the box image's digest: $(node_images ls "name==$box_img")"
box_image="${box_img%:*}@$box_digest"
node_images tag "$box_img" "$box_image" >/dev/null || fatal "the node did not take the name $box_image"
echo "box image: $box_image"

k create namespace "$manager_ns" --dry-run=client -o yaml | k apply -f - >/dev/null
k label --overwrite namespace "$manager_ns" pod-security.kubernetes.io/enforce=restricted >/dev/null
make --no-print-directory install deploy IMG="$manager_img" >"$work/deploy.log" 2>&1 ||
  { tail -20 "$work/deploy.log"; fatal "the manager did not deploy"; }
"$kustomize" build config/box-pods | k apply --server-side -f - >/dev/null ||
  fatal "the box pods rights and admission policies did not apply"
k -n "$manager_ns" rollout status deploy/crewlet-operator-controller-manager --timeout=180s >/dev/null ||
  fatal "the manager did not become ready"
ok "the manager runs, with the box pods rights and admission policies"

if [ -n "$admission" ]; then
  k apply --server-side -k "$admission" >/dev/null || fatal "the platform admission $admission did not apply"
  # A policy admits nothing it has not type-checked yet.
  settled() {
    k get validatingadmissionpolicies -o json |
      jq -e '[.items[] | select((.status.observedGeneration // 0) != .metadata.generation)] | length == 0' >/dev/null
  }
  within 60 settled || fatal "the platform admission's policies were not type-checked"
  ok "the platform admission applied: $(k get validatingadmissionpolicies -o name | grep -cv crewlet-operator) policies besides the operator's"
fi

# --- Network facts the class needs ---------------------------------------------------------

api="$(k get endpointslices -n default -l kubernetes.io/service-name=kubernetes \
  -o jsonpath='{.items[0].endpoints[0].addresses[0]} {.items[0].ports[0].port}')"
api_ip="${api% *}"
api_port="${api#* }"
networking="$(k -n kube-system get configmap kubeadm-config -o jsonpath='{.data.ClusterConfiguration}')"
pod_cidr="$(awk '/podSubnet:/ {print $2}' <<<"$networking")"
service_cidr="$(awk '/serviceSubnet:/ {print $2}' <<<"$networking")"
node_cidr="$(docker network inspect kind --format '{{range .IPAM.Config}}{{.Subnet}} {{end}}' |
  tr ' ' '\n' | grep -m1 -v ':')"
manager_ip="$(k -n "$manager_ns" get pods -l control-plane=controller-manager -o jsonpath='{.items[0].status.podIP}')"
for fact in api_ip api_port pod_cidr service_cidr node_cidr manager_ip; do
  [ -n "${!fact}" ] || fatal "could not read $fact from the cluster"
done

# --- The class, the company and its work ---------------------------------------------------

say "A company whose engine starts its boxes as pods"
# kind has no sandboxed runtime: a RuntimeClass on runc stands in for one,
# placing boxes as a sandbox pool's RuntimeClass does.
label_key="${node_label%%=*}"
label_value="${node_label#*=}"
taint="${toleration%%:*}"
taint_key="${taint%%=*}"
taint_value="${taint#*=}"
taint_effect="${toleration##*:}"
k label nodes --all "$node_label" --overwrite >/dev/null
# Kind's standard class, the homes', allows no expansion, so the API server's
# own PersistentVolumeClaimResize would refuse a home's resize before any
# policy read it. Allowed here, nothing but the box pods policy can refuse the
# engine's resize in (a). The field is mutable; nothing else reads it.
k patch storageclass standard --type=merge -p '{"allowVolumeExpansion": true}' >/dev/null ||
  fatal "kind's standard StorageClass could not be made to allow expansion"

k apply --server-side -f - >/dev/null <<EOF || fatal "the class did not apply"
apiVersion: node.k8s.io/v1
kind: RuntimeClass
metadata: { name: sandbox }
handler: runc
scheduling:
  nodeSelector: { $label_key: "$label_value" }
  tolerations: [{ key: $taint_key, operator: Equal, value: $taint_value, effect: $taint_effect }]
---
apiVersion: crewlet.ai/v1alpha1
kind: EngineClass
metadata: { name: box-pods }
spec:
  engine: { image: "$engine_img", imagePullPolicy: Never }
  data:
    resources: { requests: { cpu: 50m, memory: 128Mi } }
    storage: { size: 14Gi }
  exposure: { webhooks: { mode: None } }
  networkPolicy:
    mode: Isolated
    egress: { exceptCIDRs: ["$pod_cidr", "$service_cidr", "$node_cidr"] }
  operate: { allowedSources: ["$manager_ip/32"] }
  boxPods:
    image: "$box_image"
    runtimeClassName: sandbox
    nodeSelector: { $label_key: "$label_value" }
    tolerations: [{ key: $taint_key, operator: Equal, value: $taint_value, effect: $taint_effect }]
    maxRunSeconds: 600
    apiServer: { cidrs: ["$api_ip/32"], port: $api_port }
    size:
      default: { cpu: 100m, memory: 512Mi }
      ceiling: { cpu: 500m, memory: 1Gi }
    quota: { pods: "2", requests.cpu: "1", requests.memory: 2Gi }
    homes: { storageClassName: standard, size: 1Gi }
EOF

# One agent seat on a placeholder key, and a Schedule that gives it a turn
# every minute: each turn's executor run is a box. The turn's timeout ends
# the run, and with it the box, before the next fire.
k apply --server-side -f - >/dev/null <<EOF || fatal "the company did not apply"
apiVersion: v1
kind: Namespace
metadata:
  name: $tenants
  labels: { pod-security.kubernetes.io/enforce: restricted }
---
apiVersion: v1
kind: Secret
metadata: { name: model-key, namespace: $tenants }
stringData: { apiKey: placeholder-never-sent, baseURL: "http://192.0.2.1/v1" }
---
apiVersion: crewlet.ai/v1alpha1
kind: Company
metadata: { name: $company, namespace: $tenants }
spec:
  engineClassName: box-pods
  companyName: Acme
  mission: Run every executor box as a pod.
---
apiVersion: crewlet.ai/v1alpha1
kind: LLMProvider
metadata: { name: model, namespace: $tenants }
spec:
  companyRef: { name: $company }
  harness: KimiCode
  model: kimi-k2
  auth: { mode: APIKey, apiKeySecretRef: { name: model-key, key: apiKey } }
  env: [{ name: KIMI_MODEL_BASE_URL, valueFrom: { secretKeyRef: { name: model-key, key: baseURL } } }]
---
apiVersion: crewlet.ai/v1alpha1
kind: Unit
metadata: { name: engineering, namespace: $tenants }
spec:
  companyRef: { name: $company }
  displayName: Engineering
  type: Department
  purpose: Build what Acme sells.
---
apiVersion: crewlet.ai/v1alpha1
kind: Seat
metadata: { name: dev, namespace: $tenants }
spec:
  companyRef: { name: $company }
  displayName: Developer
  unitRef: { name: engineering }
  goal: Write the code.
  llm: { default: [{ name: model }] }
---
apiVersion: crewlet.ai/v1alpha1
kind: Schedule
metadata: { name: every-minute, namespace: $tenants }
spec:
  companyRef: { name: $company }
  target: { seatRef: { name: dev } }
  schedule: "* * * * *"
  prompt: Print the box's hostname.
  timeoutSeconds: 45
EOF

if within 300 condition_is Ready True; then
  ok "the Company is Ready: $(condition RuntimeReady)"
  k -n "$tenants" logs -f --timestamps "$engine_pod" >"$engine_log" 2>&1 &
else
  fatal "the Company is not Ready: $(condition Ready)"
fi
if condition_is BoxesOpen True; then ok "BoxesOpen: $(condition BoxesOpen)"; else bad "BoxesOpen: $(condition BoxesOpen)"; fi

# The engine's identity: its pod mounts its own projected token, and the
# operator grants that account the box role in the Company's namespace alone.
token_volume="$(k -n "$tenants" get pod "$engine_pod" -o json |
  jq -r '[.spec.serviceAccountName, (.spec.automountServiceAccountToken | tostring),
    (.spec.volumes[] | select(.projected) | .projected.sources[] | select(.serviceAccountToken) |
      "\(.serviceAccountToken.path), \(.serviceAccountToken.expirationSeconds)s")] | join(" ")')"
if [ "$token_volume" = "$company-engine false token, 3600s" ]; then
  ok "the engine runs as $company-engine with its own projected token, automount off"
else
  bad "the engine's account and token: $token_volume"
fi
can() { k auth can-i "${as_engine[@]}" "$@" 2>/dev/null; }
rights="$(can create pods -n "$tenants") $(can create pods -n default) $(can get pods --subresource=exec -n "$tenants") $(can create pods --subresource=exec -n "$tenants") $(can get pods --subresource=exec -n default) $(can create pods --subresource=exec -n default) $(can patch pods -n "$tenants") $(can get secrets -n "$tenants") $(can create secrets -n "$tenants")"
if [ "$rights" = "yes no yes yes no no no no no" ]; then
  ok "the engine may create and exec into pods in $tenants alone, and may not patch them, or read or create a Secret"
else
  bad "the engine's rights (create here, create elsewhere, exec here as a get and as a create, elsewhere likewise, patch, read a Secret, create one): $rights"
fi
quota_rights="$(can list resourcequotas -n "$tenants") $(can update resourcequotas -n "$tenants") $(can list resourcequotas -n default)"
if [ "$quota_rights" = "yes no no" ]; then
  ok "the engine may list the quotas of $tenants alone, and may not change them"
else
  bad "the engine's quota rights (list here, change, list elsewhere): $quota_rights"
fi
# RBAC grants exec into every pod of the namespace; the box pods policy holds
# the engine's to the pods named as boxes, so it runs nothing in its own.
if out="$(k "${as_engine[@]}" -n "$tenants" exec "$company-data-0" -c engine -- true 2>&1)"; then
  bad "the engine ran a command in its own data pod"
elif grep -q "execs into its box pods alone" <<<"$out"; then
  ok "the engine may not exec into its own data pod"
else
  bad "the engine's exec into its data pod: $out"
fi
claim_rights="$(can create persistentvolumeclaims -n "$tenants") $(can delete persistentvolumeclaims -n "$tenants") $(can patch persistentvolumeclaims -n "$tenants") $(can watch persistentvolumeclaims -n "$tenants") $(can get storageclasses)"
if [ "$claim_rights" = "yes yes no no no" ]; then
  ok "the engine may create and delete claims, and may not patch or watch them or read a StorageClass"
else
  bad "the engine's claim rights (create, delete, patch, watch, read a StorageClass): $claim_rights"
fi
# The box pods' quota counts the pods with a deadline alone, so the engine's
# own pods are outside it.
scope="$(k -n "$tenants" get resourcequota crewlet-boxes -o jsonpath='{.spec.scopes}')"
if [ "$scope" = '["Terminating"]' ]; then
  ok "the box pods' quota counts the Terminating pods alone"
else
  bad "the box pods' quota's scopes: ${scope:-none}"
fi

if condition_is BoxHomesKept "True StorageClassFits"; then
  ok "BoxHomesKept: $(condition BoxHomesKept)"
else
  bad "BoxHomesKept: $(condition BoxHomesKept)"
fi
# The homes' quota counts the class's claims: one for each box that may run,
# and the Company's data claim, of the same class, beside them.
homes_quota() {
  k -n "$tenants" get resourcequota crewlet-box-homes -o json 2>/dev/null |
    jq -r '.spec.hard["standard.storageclass.storage.k8s.io/persistentvolumeclaims"] // empty'
}
data_claim() { k -n "$tenants" get pvc "data-$company-data-0" -o jsonpath='{.status.phase} {.spec.storageClassName}' 2>&1; }
if [ "$(homes_quota)" = 3 ] && [ "$(data_claim)" = "Bound standard" ]; then
  ok "the homes' quota admits 3 claims of standard: 2 homes and the Company's data claim, which is Bound"
else
  bad "the homes' quota: $(homes_quota) claims; the data claim: $(data_claim)"
fi
k -n "$tenants" get resourcequota crewlet-box-homes -o jsonpath='{.status}{"\n"}' 2>&1 | show

# --- (a) A box inside the quota and the admission rules runs --------------------------------

say "(a) A box inside the quota and the admission rules runs"
ready_box() { # [since]: sets box to a Running and Ready box pod, created at or after since
  box="$(k -n "$tenants" get pods "${boxes[@]}" -o json | jq -r --arg since "${1:-}" '[.items[] |
    select(.metadata.creationTimestamp >= $since and .status.phase == "Running" and
      .metadata.deletionTimestamp == null and any(.status.conditions[]?; .type == "Ready" and .status == "True")) |
    .metadata.name][0] // empty')"
  [ -n "$box" ]
}
if within 240 ready_box; then
  k -n "$tenants" get pod "$box" -o json >"$work/box.json"
  # The box's home, read at once: a box whose turn fails ends in seconds.
  k -n "$tenants" get pvc "home-$box" -o json >"$work/claim.json" 2>/dev/null
  ok "box pod $box is Running and Ready"
  jq -r '"runtimeClassName \(.spec.runtimeClassName), node \(.spec.nodeName), nodeSelector \(.spec.nodeSelector | tostring)",
    "requests \(.spec.containers[0].resources.requests | tostring)",
    "limits \(.spec.containers[0].resources.limits | tostring)",
    "activeDeadlineSeconds \(.spec.activeDeadlineSeconds), runAsUser \(.spec.securityContext.runAsUser), readOnlyRootFilesystem \(.spec.containers[0].securityContext.readOnlyRootFilesystem), capabilities dropped \(.spec.containers[0].securityContext.capabilities.drop | join(","))",
    "labels \(.metadata.labels | tostring)"' "$work/box.json" | show
  # The engine logs the launch once its harness has started in the box, one
  # JSON object a line, as the operator tells every engine to.
  launched_in() {
    launched="$(engine_log_since "$(jq -r .metadata.creationTimestamp "$work/box.json")" \
      "\"msg\":\"executor_launched\".*\"sandbox_id\":\"$box\"")"
    [ -n "$launched" ] && [ "$(jq -r .placement <<<"$launched")" = kubernetes ]
  }
  if within 90 launched_in; then
    ok "the engine launched the seat's run in it"
    jq -r '"executor_launched agent=\(.agent) sandbox_id=\(.sandbox_id) placement=\(.placement) harness=\(.harness)"' <<<"$launched" | show
  else
    bad "the engine logged no executor_launched for $box"
  fi
  # A launch is logged whether or not the image holds the harness. The run's
  # report of its session is written only once Kimi Code, on the box's Node.js,
  # has started its server and opened the session there.
  in_box() { k -n "$tenants" exec "$box" -c box -- "$@" 2>&1; }
  harness_started() { in_box test -s /home/user/.crewlet/session-report >/dev/null; }
  if within 40 harness_started; then
    ok "the harness started in it and opened its session"
    # shellcheck disable=SC2016 # the box's shell expands it
    in_box sh -lc 'echo "Node.js $(node --version), npm $(npm --version), Kimi Code $(kimi --version), $(git --version), as uid $(id -u)"' | show
  else
    bad "the harness opened no session in $box: $(in_box tail -5 /home/user/.crewlet/err.log)"
  fi
  if jq -e '.spec.activeDeadlineSeconds == 600 and .spec.automountServiceAccountToken == false and
    ((.metadata.finalizers // []) | length) == 0 and .spec.containers[0].resources.requests.memory == "512Mi" and
    .spec.containers[0].resources.requests["ephemeral-storage"] == "2Gi" and
    .spec.containers[0].resources.limits == {"cpu": "500m", "memory": "1Gi", "ephemeral-storage": "10Gi"}' \
    "$work/box.json" >/dev/null; then
    ok "it asks for the default size and disk, is limited at the ceiling, has the hard time limit and no token or finalizer"
  else
    bad "its shape differs from the class's"
  fi
  # The run's environment rides the engine's exec: no Secret is made for a
  # box, and the pod got ready without one.
  if jq -e 'any(.spec.volumes[]; .secret or .projected) | not' "$work/box.json" >/dev/null &&
    made="$(k -n "$tenants" get secrets -l app.kubernetes.io/component=box -o name)" && [ -z "$made" ]; then
    ok "it got ready with no Secret, and the engine made none"
  else
    bad "a Secret of the box's: ${made:-$(jq -c '.spec.volumes' "$work/box.json")}"
  fi
  # The engine drives the box over exec: its container only sleeps out the
  # deadline, and serves nothing.
  if jq -e '.spec.containers[0] | .command == ["sleep", "600"] and .env == [{"name": "HOME", "value": "/home/user"}] and
    (.ports // []) == [] and .readinessProbe == null' "$work/box.json" >/dev/null; then
    ok "its container sleeps out the hard time limit with HOME=/home/user, and has no port or readiness probe"
  else
    bad "its container: $(jq -c '.spec.containers[0] | {command, env, ports, readinessProbe}' "$work/box.json")"
  fi
  # (e) The box's home is a claim of the class's homes, made for it and
  # owned by it, neither controlling nor blocking.
  if jq -e --arg claim "home-$box" '.metadata.annotations["crewlet.ai/box-claim"] == $claim and
    any(.spec.volumes[]; .name == "home" and .persistentVolumeClaim.claimName == $claim)' "$work/box.json" >/dev/null; then
    ok "its home is the claim home-$box"
  else
    bad "its home: $(jq -c '{claim: .metadata.annotations["crewlet.ai/box-claim"],
      volumes: [.spec.volumes[] | select(.name == "home")]}' "$work/box.json")"
  fi
  owned() {
    k -n "$tenants" get pvc "home-$box" -o json 2>/dev/null >"$work/claim.json" &&
      jq -e --arg box "$box" --arg uid "$(jq -r .metadata.uid "$work/box.json")" '.status.phase == "Bound" and
        .metadata.ownerReferences == [{"apiVersion": "v1", "kind": "Pod", "name": $box, "uid": $uid}]' \
        "$work/claim.json" >/dev/null
  }
  if [ -s "$work/claim.json" ] && within 30 owned; then
    ok "home-$box is Bound and owned by its box pod alone"
  elif [ -s "$work/claim.json" ]; then
    bad "home-$box: $(jq -c '{phase: .status.phase, owners: .metadata.ownerReferences}' "$work/claim.json")"
  else
    bad "no claim home-$box: $(engine_log_since "$(jq -r .metadata.creationTimestamp "$work/box.json")" kubernetes_box_home)"
  fi
  if jq -e '.spec.storageClassName == "standard" and .spec.accessModes == ["ReadWriteOnce"] and
    .spec.resources.requests.storage == "1Gi" and .metadata.labels["app.kubernetes.io/component"] == "home" and
    .metadata.finalizers == ["kubernetes.io/pvc-protection"] and .spec.dataSource == null' \
    "$work/claim.json" >/dev/null 2>&1; then
    ok "it is ReadWriteOnce, 1Gi of standard, labelled a home, held by Kubernetes' own protection alone"
  else
    bad "its shape: $(jq -c '{spec, labels: .metadata.labels, finalizers: .metadata.finalizers}' "$work/claim.json" 2>&1)"
  fi
  # Nor may the engine resize its home, shown on the Bound home: an unbound
  # claim's spec is immutable to the API server's own validation, and the
  # class allows expansion (above), so the cluster's administrator may.
  resize() { # who...: home-$box as it is now at 2Gi, written as a server dry run
    k -n "$tenants" get pvc "home-$box" -o json | jq '.spec.resources.requests.storage = "2Gi"' |
      k "$@" -n "$tenants" replace --dry-run=server -f - 2>&1
  }
  if out="$(resize "${as_engine[@]}")"; then
    bad "the engine's resize of home-$box: admitted"
  elif grep -q "changes neither the spec" <<<"$out"; then
    ok "the engine may not resize its home (a server dry run)"
    sed -E 's/^Error from server \([A-Za-z]+\): //' <<<"$out" | show
  else
    bad "the engine's resize of home-$box: $out"
  fi
  if out="$(resize)"; then
    ok "the cluster's administrator may resize it (a server dry run): the class allows it"
  else
    bad "the administrator's resize of home-$box: $out"
  fi
  box_gone() { ! k -n "$tenants" get pod "$box" >/dev/null 2>&1; }
  if within 180 box_gone; then
    ok "the engine ended $box when its run ended, and its pod is gone"
  else
    bad "$box is still there: $(k -n "$tenants" get pod "$box" --no-headers 2>&1)"
  fi
  # Its turn did not settle, so its home is not kept: the garbage collector
  # deletes it with its owner, or the engine does.
  home_gone() { ! k -n "$tenants" get pvc "home-$box" >/dev/null 2>&1; }
  if within 120 home_gone; then
    ok "home-$box went with its unkept box"
  else
    bad "home-$box stayed: $(k -n "$tenants" get pvc "home-$box" \
      -o jsonpath='{.metadata.labels} {.metadata.ownerReferences}' 2>&1)"
  fi
else
  bad "no box pod became ready"
  k -n "$tenants" get events --sort-by=.lastTimestamp 2>&1 | tail -10 | show
fi

# --- (c) A privileged or host setting is refused by admission -------------------------------

say "(c) A box pod with a privileged or host setting is refused, as the engine's own identity"
if [ -s "$work/box.json" ]; then
  # The engine's own box pod, without what the API server filled in, under a
  # new name; each case changes one thing and is created as a server dry run.
  jq 'del(.status, .metadata.uid, .metadata.resourceVersion, .metadata.creationTimestamp,
      .metadata.managedFields, .metadata.generation, .metadata.namespace, .metadata.deletionTimestamp,
      .metadata.deletionGracePeriodSeconds, .spec.nodeName, .spec.priority, .spec.preemptionPolicy) | .metadata.name = "box-000000000000"' \
    "$work/box.json" >"$work/base.json"
  try() { # patch: create the patched pod as the engine, as a server dry run
    jq --arg node "$node" "$1" "$work/base.json" | k "${as_engine[@]}" -n "$tenants" create --dry-run=server -f - 2>&1
  }
  if out="$(try .)"; then
    ok "the engine's own box pod, unchanged, is admitted (server dry run)"
  else
    bad "the engine's own box pod, unchanged, is refused: $out"
  fi
  cat >"$work/cases.json" <<'EOF'
[
  {"what": "a privileged container", "refusal": "privileged",
   "patch": ".spec.containers[0].securityContext += {\"privileged\": true, \"allowPrivilegeEscalation\": true}"},
  {"what": "an added capability", "refusal": "capabilities",
   "patch": ".spec.containers[0].securityContext.capabilities.add = [\"SYS_ADMIN\"]"},
  {"what": "running as root", "refusal": "runAsNonRoot|runAsUser=0",
   "patch": ".spec.securityContext += {\"runAsUser\": 0, \"runAsNonRoot\": false}"},
  {"what": "the node's network", "refusal": "hostNetwork",
   "patch": ".spec.hostNetwork = true"},
  {"what": "the node's process namespace", "refusal": "hostPID",
   "patch": ".spec.hostPID = true | .spec.shareProcessNamespace = false"},
  {"what": "a host path", "refusal": "hostPath|emptyDir volumes alone",
   "patch": ".spec.volumes += [{\"name\": \"host\", \"hostPath\": {\"path\": \"/\"}}] | .spec.containers[0].volumeMounts += [{\"name\": \"host\", \"mountPath\": \"/host\"}]"},
  {"what": "a node of its choosing", "refusal": "names no node",
   "patch": ".spec.nodeName = $node"},
  {"what": "a system priority class", "refusal": "priority class",
   "patch": ".spec.priorityClassName = \"system-node-critical\""},
  {"what": "a ServiceAccount token", "refusal": "automountServiceAccountToken false",
   "patch": ".spec.automountServiceAccountToken = true"},
  {"what": "a Secret of the namespace mounted", "refusal": "emptyDir volumes alone",
   "patch": ".spec.volumes += [{\"name\": \"mounted\", \"secret\": {\"secretName\": \"model-key\"}}]"},
  {"what": "a Secret's environment", "refusal": "no environment from a Secret",
   "patch": ".spec.containers[0].envFrom = [{\"secretRef\": {\"name\": \"model-key\"}}]"},
  {"what": "a pod without the box labels", "refusal": "is a box pod",
   "patch": "del(.metadata.labels[\"app.kubernetes.io/component\"])"}
]
EOF
  if [ -n "$admission_cases" ]; then
    jq -s 'add' "$work/cases.json" "$admission_cases" >"$work/all.json" || fatal "BOX_ADMISSION_CASES is no JSON array"
    mv "$work/all.json" "$work/cases.json"
  fi
  while IFS= read -r case; do
    what="$(jq -r .what <<<"$case")"
    if out="$(try "$(jq -r .patch <<<"$case")")"; then
      bad "$what: admitted"
    elif grep -qE "$(jq -r .refusal <<<"$case")" <<<"$out"; then
      ok "$what is refused"
      sed -E 's/^Error from server \([A-Za-z]+\): (error when creating "STDIN": )?//' <<<"$out" | show
    else
      bad "$what: $out"
    fi
  done < <(jq -c '.[]' "$work/cases.json")
else
  bad "no box pod of the engine's to vary: (a) found none"
fi

say "(e) A claim that is not a box home's is refused, as the engine's own identity"
if [ -s "$work/claim.json" ]; then
  # The engine's own home as it made it, under a new name; each case changes
  # one thing and is created as a server dry run.
  jq --arg name home-box-000000000000 'del(.status, .metadata.uid, .metadata.resourceVersion,
      .metadata.creationTimestamp, .metadata.managedFields, .metadata.namespace, .metadata.ownerReferences,
      .metadata.finalizers, .spec.volumeName) | .metadata.name = $name |
    .metadata.annotations |= with_entries(select(.key | startswith("crewlet.ai/")))' \
    "$work/claim.json" >"$work/claim-base.json"
  try_claim() { # patch: create the patched claim as the engine, as a server dry run
    jq "$1" "$work/claim-base.json" | k "${as_engine[@]}" -n "$tenants" create --dry-run=server -f - 2>&1
  }
  if out="$(try_claim .)"; then
    ok "the engine's own home, unchanged, is admitted (server dry run)"
  else
    bad "the engine's own home, unchanged, is refused: $out"
  fi
  while IFS=$'\t' read -r what patch refusal; do
    if out="$(try_claim "$patch")"; then
      bad "a claim $what: admitted"
    elif grep -qE "$refusal" <<<"$out"; then
      ok "a claim $what is refused"
      sed -E 's/^Error from server \([A-Za-z]+\): (error when creating "STDIN": )?//' <<<"$out" | show
    else
      bad "a claim $what: $out"
    fi
  done <<CASES
copied from the data claim	.spec.dataSource = {"kind": "PersistentVolumeClaim", "name": "data-$company-data-0"}	names no volume, selector, dataSource
of another class	.spec.storageClassName = "premium"	made in the class's homes' StorageClass
larger than a home	.spec.resources.requests.storage = "2Gi"	asks for at most
owned as it is made	.metadata.ownerReferences = [{"apiVersion": "v1", "kind": "Pod", "name": "box-000000000000", "uid": "00000000-0000-0000-0000-000000000000"}]	made with no owner
of another name	.metadata.name = "data-extra"	is a box home's
CASES
  # A home of the engine's shape that no box mounts, so it waits Pending for
  # a first pod, for the engine to record a keep on and delete. Its spec
  # cannot change while it is unbound, so (a) shows the spec rule.
  jq '.metadata.name = "home-box-00000000000f"' "$work/claim-base.json" | k -n "$tenants" create -f - >/dev/null ||
    bad "a stand-in home was not admitted"
  change() { # name patch: the claim as it is now, patched, written by the engine as a server dry run
    k -n "$tenants" get pvc "$1" -o json | jq "$2" | k "${as_engine[@]}" -n "$tenants" replace --dry-run=server -f - 2>&1
  }
  if out="$(change home-box-00000000000f '.metadata.labels["crewlet.ai/kept"] = "waiting" |
    .metadata.annotations["crewlet.ai/kept-record"] = "{}"')"; then
    ok "the engine may record its home's keep"
  else
    bad "the engine's keep of its home is refused: $out"
  fi
  owner='[{"apiVersion": "v1", "kind": "Pod", "name": "box-000000000000", "uid": "00000000-0000-0000-0000-000000000000"}]'
  while IFS=$'\t' read -r name patch refusal; do
    if out="$(change "$name" "$patch")"; then
      bad "the engine's change of $name ($patch): admitted"
    elif grep -q "$refusal" <<<"$out"; then
      ok "the engine's change of $name ($patch) is refused"
    else
      bad "the engine's change of $name: $out"
    fi
  done <<CASES
data-$company-data-0	.metadata.ownerReferences = $owner	changes box homes' claims alone
CASES
  if out="$(k "${as_engine[@]}" -n "$tenants" delete pvc "data-$company-data-0" --dry-run=server 2>&1)"; then
    bad "the engine's delete of the data claim: admitted"
  elif grep -q "deletes box homes' claims alone" <<<"$out"; then
    ok "the engine may not delete the Company's data claim"
  else
    bad "the engine's delete of the data claim: $out"
  fi
  if out="$(k "${as_engine[@]}" -n "$tenants" delete pvc home-box-00000000000f --wait=false 2>&1)"; then
    ok "the engine may delete its home"
  else
    bad "the engine's delete of its home is refused: $out"
  fi
else
  bad "no home of the engine's to vary: (a) found none"
fi

# --- (b) A box past the box limit, or past its lease, is refused ----------------------------

say "(b) A box past spec.boxLimit is refused, and so is one past the limit's lease"
in_seconds() { jq -nr --argjson s "$1" 'now + $s | floor | todate'; }
set_limit() { # json: replaces the Company's spec.boxLimit whole
  k -n "$tenants" patch company "$company" --type=json \
    -p "[{\"op\":\"add\",\"path\":\"/spec/boxLimit\",\"value\":$1}]" >/dev/null
}
new_box_since() { # since: whether a box pod was created at or after since
  k -n "$tenants" get pods "${boxes[@]}" -o json | jq -e --arg since "$1" \
    '[.items[] | select(.metadata.creationTimestamp >= $since)] | length > 0' >/dev/null
}
quota_pods() { k -n "$tenants" get resourcequota crewlet-boxes -o jsonpath='{.spec.hard.pods}'; }

closed_at="$(date -u +%FT%TZ)"
set_limit "{\"pods\":0,\"expiresAt\":\"$(in_seconds 1200)\",\"ceilings\":[{\"name\":\"compute\",\"limit\":\"1000\",\"spent\":\"1000\",\"committed\":\"0\",\"reached\":true}]}"
if within 60 condition_is BoxesOpen "False LimitReached"; then
  ok "boxLimit.pods 0 closes the boxes: BoxesOpen $(condition BoxesOpen)"
else
  bad "BoxesOpen under boxLimit.pods 0: $(condition BoxesOpen)"
fi
if [ "$(quota_pods)" = 0 ]; then ok "the box pods' quota admits 0 pods"; else bad "the box pods' quota admits $(quota_pods) pods"; fi
told() { [[ "$(condition BoxesOpen)" == *"The company's members are shown why on the dashboard (notice crewlet-operator-boxes)."* ]]; }
if within 60 told; then
  ok "the operator tells the company's members why on the engine's limits record"
else
  bad "the members are not told why the boxes are closed: BoxesOpen $(condition BoxesOpen)"
fi
if out="$(jq --arg node "$node" . "$work/base.json" 2>/dev/null |
  k "${as_engine[@]}" -n "$tenants" create --dry-run=server -f - 2>&1)"; then
  bad "the API server admits a box pod past the limit"
elif grep -q "exceeded quota" <<<"$out"; then
  ok "the API server refuses a box pod past the limit"
  sed -E 's/^Error from server \([A-Za-z]+\): (error when creating "STDIN": )?//' <<<"$out" | show
else
  bad "the API server's refusal past the limit: $out"
fi
# The engine reads the quota before a message starts a run, and logs the seat
# whose message waits there with what the quota is short of.
held_since() { # since: sets said to the engine's first line since then of a message the quota holds
  said="$(engine_log_since "$1" '"msg":"sandbox_turn_waits_for_quota"')"
  [ -n "$said" ]
}
show_held() { jq -r '"\(.msg) agent=\(.agent) short=\(.short)"' <<<"$said" | show; }
if within 150 held_since "$closed_at"; then
  ok "the engine holds the seat's next run"
  show_held
else
  bad "the engine held no run since $closed_at"
fi
if new_box_since "$closed_at"; then bad "a box pod started past the limit"; else ok "no box pod started past the limit"; fi

set_limit "{\"pods\":2,\"expiresAt\":\"$(in_seconds 40)\"}"
if within 60 condition_is BoxesOpen True; then
  ok "a renewed limit opens the boxes: BoxesOpen $(condition BoxesOpen)"
else
  bad "BoxesOpen under a renewed limit: $(condition BoxesOpen)"
fi
if within 150 condition_is BoxesOpen "False LimitExpired"; then
  ok "a limit nobody renews closes the boxes: BoxesOpen $(condition BoxesOpen)"
  expired_at="$(date -u +%FT%TZ)"
  if within 200 held_since "$expired_at"; then
    ok "the engine holds the run past the expired limit"
    show_held
  else
    bad "the engine held no run since $expired_at"
  fi
  if new_box_since "$expired_at"; then
    bad "a box pod started past the expired limit"
  else
    ok "no box pod started past the expired limit"
  fi
else
  bad "BoxesOpen after the limit's expiry: $(condition BoxesOpen)"
fi

reopened_at="$(date -u +%FT%TZ)"
k -n "$tenants" patch company "$company" --type=json -p '[{"op":"remove","path":"/spec/boxLimit"}]' >/dev/null
if within 60 condition_is BoxesOpen True; then
  ok "removing the limit opens the boxes again: BoxesOpen $(condition BoxesOpen)"
else
  bad "BoxesOpen without a limit: $(condition BoxesOpen)"
fi
if within 150 ready_box "$reopened_at"; then
  ok "the held run starts in a new box pod, $box"
else
  bad "no box pod started once the limit was removed"
fi

# --- (d) Usage counting reports the boxes ---------------------------------------------------

say "(d) The engine counts the boxes onto the Company's usage totals"
# The operator copies the engine's totals every five minutes at most.
counted() {
  totals="$(k -n "$tenants" get company "$company" -o json | jq -c '.status.usageTotals // empty')"
  [ -n "$totals" ] && jq -e '[.meters[] | select(.name == "box_seconds" and .total > 0)] | length == 1' <<<"$totals" >/dev/null
}
if within 420 counted; then
  ok "status.usageTotals counts the box pods' time"
  jq -r '"observedAt \(.observedAt)", (.meters[] | select(.name | test("^box_|^agent_runs$")) | "\(.name) \(.total)")' <<<"$totals" | show
  echo "UsageTotalsReported: $(condition UsageTotalsReported)" | show
else
  bad "status.usageTotals has no box_seconds: ${totals:-unset}"
fi

# --- Withdrawal ------------------------------------------------------------------------------

say "Deleting the Company removes its boxes and their guards, and leaves its namespace"
k -n "$tenants" delete schedule every-minute --wait=false >/dev/null
k -n "$tenants" delete company "$company" --wait=false >/dev/null
left() { # what is left of the Company, its boxes and their guards
  {
    k -n "$tenants" get pods -l app.kubernetes.io/component=box -o name
    k -n "$tenants" get pvc -l app.kubernetes.io/component=home -o name
    k -n "$tenants" get rolebinding,configmap,resourcequota,networkpolicy -o name |
      grep -E '/crewlet-(box-engine|box-shape|boxes|question-boxes|box-homes)$'
    k -n "$tenants" get company "$company" -o name
  } 2>/dev/null
}
withdrawn() { [ -z "$(left)" ]; }
if within 300 withdrawn; then
  ok "the Company, its box pods, their homes and their guards are gone"
else
  bad "still there: $(left | paste -sd' ')"
fi
if k get namespace "$tenants" >/dev/null 2>&1; then
  ok "$tenants stays: the operator deletes no namespace"
else
  bad "$tenants is gone"
fi

finish
