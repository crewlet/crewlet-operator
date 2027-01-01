package controller

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	appsv1ac "k8s.io/client-go/applyconfigurations/apps/v1"
	corev1ac "k8s.io/client-go/applyconfigurations/core/v1"
	metav1ac "k8s.io/client-go/applyconfigurations/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"

	crewletaiv1alpha1 "github.com/crewlet/crewlet-operator/api/v1alpha1"
	"github.com/crewlet/crewlet-operator/internal/render"
)

// What the engine container looks like from the inside, beyond what render
// shares (render.DataDir, render.APIPort).
const (
	// engineContainer is the name of the engine's container in a data pod.
	engineContainer = "engine"
	// engineCommand has the crewlet binary run the engine by itself, not
	// `run`: that one starts it below a parent process whose work is to
	// start it again, which the kubelet does here.
	engineCommand = "engine"
	// configDir is where the bootstrap Secret's crewlet.yaml is mounted,
	// from the volume configVolumeName.
	configDir = render.ConfigDir
	// configFlag names crewlet.yaml to every crewlet command the pods run.
	configFlag       = "-config"
	configVolumeName = "config"
	// configFile is the key of the bootstrap Secret that holds Tier A, and
	// the file name it is mounted under.
	configFile = "crewlet.yaml"
	// configFileMode lets the engine user read crewlet.yaml through the
	// pod's fsGroup and nobody else, since it holds credentials.
	configFileMode int32 = 0o440
	// vaultTokenVolume holds the engine's projected token for Vault
	// (withVaultToken), at render.VaultTokenFile.
	vaultTokenVolume = "vault-token"
	// vaultTokenSeconds is the token's lifetime, the least the API server
	// issues: the engine presents it once, at start.
	vaultTokenSeconds int64 = 600
	// homeDir is the engine user's home in Crewlet's image, where the harness
	// agents and the git the sandbox recipes drive keep their state.
	homeDir = "/home/crewlet"
	// tmpDir is an engine pod's /tmp, the engine's TMPDIR, which the
	// operator leaves unset.
	tmpDir = "/tmp"
	// tmpSubPath and homeSubPath are the directories of the scratch volume
	// (scratchVolume) mounted at tmpDir and at homeDir.
	tmpSubPath  = "tmp"
	homeSubPath = "home"
	// engineUID is the user Crewlet's image runs as.
	engineUID int64 = 10001
	// dataVolume is the name of the data volume claim template, and so the
	// first part of each data volume claim's name (data-<sts>-<ordinal>).
	dataVolume = "data"
	// scratchVolume is every engine pod's writable volume for the engine
	// and what it runs outside a box, under the class's scratchSizeLimit
	// (render.ScratchSizeLimitOf): its /tmp and HOME, each a subPath of it,
	// and on a seat pod its scratch store, its copy of its log and its native
	// library under render.DataDir besides. /tmp is the engine's TMPDIR on a read-only
	// root, where the processes it starts write their scratch files, where
	// it makes the directory of the sockets a harness it runs on the pod
	// reaches its seat's tools through, in every phase but the executor's,
	// and where it spools the executor sessions it keeps and saves while each
	// is uploaded, and rebuilds the session stores they keep, in rooms of
	// 1281 MiB (render.DefaultScratchSizeLimit, render.MinScratchSizeLimit);
	// HOME is where its stdio tool servers keep their packages. One volume
	// for both, so that one limit bounds what lands outside the data volume
	// and the boxes, a Direct run's writes to /tmp or HOME named outright
	// among it, rather than two whose sum nobody set. The boxes Crewlet
	// makes on the pod have a volume of their own (sandboxesVolume), so that
	// a checkout never evicts the pod at this one's limit.
	scratchVolume = "scratch"
	// sandboxesVolume is every engine pod's volume for the boxes Crewlet
	// makes on the pod itself, mounted at render.SandboxDir, which says why
	// it is a volume of its own (sandboxesVolumeOf).
	sandboxesVolume = "sandboxes"
	// portName names the API port on the pods and the Services.
	portName = "http"
	// publicPortName names the public port (render.PublicPort) on the data
	// pods and the engine Service.
	publicPortName = "public"
	// artifactsPortName names the artifact port (render.ArtifactsPort).
	artifactsPortName = "artifacts"
)

// BootstrapHashAnnotation is the pod template annotation that rolls the
// data pods when what they read at start changes: the hash of the bootstrap
// Secret's data, crewlet.yaml and the values the environment reads from it.
// Kubernetes reads a Secret into an environment variable, and the engine its
// crewlet.yaml, only when the container starts.
//
// It hashes the values rather than naming the Secrets' resourceVersions, so
// that a write that changes nothing the pods read (a label, a policy
// engine's annotation) does not restart the engine. A hash of the data says
// nothing about a value: the data holds the keyring's keys, so it cannot be
// guessed at without them.
const BootstrapHashAnnotation = "crewlet.ai/bootstrap-hash"

// LeafListenerAnnotation marks a data pod whose engine opens the leaf
// listener (render.LeafPort), with the value leafListenerOpen. It is how the
// operator knows what the pods that run open, rather than what their next
// template will: the listener admits whoever holds the company's keyring,
// and encrypts nothing, so the NetworkPolicy that guards it (<c>-broker) stays
// until no running data pod opens it, however long a rollout that closes it
// takes or is held back.
const LeafListenerAnnotation = "crewlet.ai/leaf-listener"

// leafListenerOpen is LeafListenerAnnotation's value.
const leafListenerOpen = "open"

// EngineSettingsAnnotation holds the hash of the class's engine settings
// (spec.engine.settings) that a data pod starts with, and is missing where the
// class gives none. It is how the operator knows that a Company's pods are
// about to start with others, which its engine has then to accept first
// (preflightGate).
const EngineSettingsAnnotation = "crewlet.ai/engine-settings-hash"

// The environment variables the operator sets on the engine beyond those
// render.Bootstrap lists.
const (
	envHome            = "HOME"
	envTursoCache      = "TURSO_GO_CACHE_DIR"
	envOTLPEndpoint    = "OTEL_EXPORTER_OTLP_ENDPOINT"
	envOTLPProtocol    = "OTEL_EXPORTER_OTLP_PROTOCOL"
	envOTLPHeaders     = "OTEL_EXPORTER_OTLP_HEADERS"
	envOTELResourceAtt = "OTEL_RESOURCE_ATTRIBUTES"
	// envKubernetesNode is the node a mail server's pod is on, which nothing
	// inside the pod can tell. The engine names it where that node's Linux
	// can't lock in the reader of an email.
	envKubernetesNode = "CREWLET_KUBERNETES_NODE"
)

// preStopSleepSeconds is how long a stopping data pod keeps serving before
// the engine is told to drain. Endpoint changes reach kube-proxy and the
// Gateways a few seconds after the pod is marked terminating; without the
// pause a webhook could still be routed to a pod that already turned it
// away.
const preStopSleepSeconds = 5

// livenessFailureThreshold is how many failed /health probes, ten seconds
// apart, restart an engine container: a minute, longer than the 45 seconds
// in which the engine's watchdog ends a wedged process itself.
const livenessFailureThreshold = 6

// probePeriodSeconds is how often an engine's startup and readiness probes
// ask: the period of the engine's own placement pass, so readiness follows a
// seat pod's admission within one pass.
const probePeriodSeconds = 5

// startupFailureThreshold is how many failed startup probes, one every
// probePeriodSeconds, give a container at least a startup window of seconds
// from its start, and less than two periods more.
//
// The kubelet does not count the window from the container's start. Its
// startup prober ticks from when the pod's probe worker began, and only
// readiness is ever triggered early, so a container's first probe lands
// anywhere in the period after the container runs. The engine answers each
// probe at once (connection refused, then 503 while it recovers), and the
// kubelet restarts the container on the threshold-th failure in a row: at
// that first probe plus threshold-1 periods, which can be all but a whole
// period short of threshold periods. So the threshold covers the window with
// threshold-1 periods, rounded up. A threshold of the window over the period
// truncated, as it was, cut a window that is no multiple of the period (a
// class's startupSeconds of 1648, the 1743 seconds a 16Gi volume derives) by
// up to four seconds more on top of that period.
func startupFailureThreshold(seconds int32) int32 {
	return (seconds+probePeriodSeconds-1)/probePeriodSeconds + 1
}

// The data pod's startup window when the class sets none: every bound the
// engine puts on its own boot, laid end to end, and the recovery of what the
// volume holds, which the engine waits out unbounded because it grows with
// the data. See DataPodSettings.StartupSeconds for the reasoning.
const (
	// dataPodStateLogs is how many state logs a data node runs: every domain
	// in Crewlet's register. The boot reads most of them together or under one
	// window, which do not grow with the count, but its join reads them one at
	// a time.
	// TestDataPodBootCountsTheEnginesStateLogs holds it to the replication
	// loops a data node of the engine the suites run reports in /fleet, so a
	// domain the register gains moves the window here, not on a boot that is
	// cut short.
	dataPodStateLogs = 14
	// dataPodJoinSeconds is the join's reads of where the fleet stands: a
	// listing of the nodes' positions (140 s: three passes at most, the
	// engine's PassesMost, each 45 s: 5 for its key index, one page of the
	// bucket's subjects, 30 for its consumer, asked for once on a lone member
	// (jsprovision.OwnTerm, at AskTerm), and 5 for each next word from it, of
	// which a listing of one row waits for two, the row and what shows that the
	// copy is whole, the bucket's newest message or a heartbeat; and 5 more to
	// read that row by its key, where no pass came to its end, which bound all
	// that such a read asks), every log's trim floor, each
	// the one read of its key and all of them at once (5 s, readFloors), each
	// log's stats at 30 s, and, when the node needs a donor's snapshot, what
	// its rows hold that a log may have lost, every log asked at once and all
	// of them inside 41 s (undecided, statelog.WeighBudget), however much one
	// is asked. Holding the offered snapshots against the logs, 41 s for all
	// of them, is not counted: a company has one data pod, and a node answers
	// for a snapshot only once its own join is over, so its boot has no offer
	// to weigh. Nor is a second read of the stats of each log whose
	// generation in the pod's own position row is past its database's, 30 s
	// for all of them at once (fleetGenerations): the row is in the broker's
	// store, on the one volume the database is on, so a volume restored
	// brings both back at one age.
	// Nor is what the join asks each log beside a position row it can't read,
	// the pod's own or one that a pod now gone left: the log's stats again
	// and who opened its generations, 30 s each and every log at once, and
	// whether that pod was readmitted, 5 s for every log together. Such a row
	// is damaged or a newer engine's. Beside a log's damaged trim floor it asks
	// that log the first two. Beside a row of its own database it can't read, of
	// how far its rows have a log, it asks that log for its stats again, for the
	// newest record those rows name, and who is evicted there. Before Crewlet
	// asked this, each of the three ended every start, so a window that cuts one
	// short takes nothing a pod had.
	// Nor are the first two beside a row that reads and says that its node can't
	// tell how far its rows have a log. In a company with one data pod that is a
	// pod now gone, and the log is in this pod's own broker, which has just
	// answered for it.
	dataPodJoinSeconds = 3*(5+30+2*5) + 5 + 5 + 30*dataPodStateLogs + 41
	// dataPodBootSeconds is every bound the engine puts on a data pod's
	// boot but its object store's, each step waiting after the one before
	// it on the boot's one goroutine, read from Crewlet's source (the
	// mirrors in internal/render/mirror_test.go name each declaration). A
	// data pod is a lone broker member, so every create is a local one, on
	// the solo budgets: a minute each and two for a whole bring-up. And its
	// connections are its own member's, in its own process, so a write
	// crosses no link, and one whose caller set no deadline waits the
	// request term alone, 5 s (jsapi.RequestTerm; kv's Reach is InProcess
	// on a member), where a seat pod's also waits for its bytes to cross
	// its leaf's link.
	//   - 60: the lock on the store's native library, which another process
	//     preparing it on the volume holds until it is done or gone
	//     (tursoPrepareTimeout);
	//   - 30: its broker's listeners ready (listenTimeout);
	//   - 60: its connection to its own broker, a 30 s handshake and a 30 s
	//     flush that reads the broker's max_payload (listenTimeout twice);
	//   - 120: the event stream's own streams (soloSequenceBudget);
	//   - 60: a second connection, for coordination;
	//   - 60: a third connection, for the leases, which crosses no link;
	//   - 120: the coordination buckets, and the floor of each seat's fencing
	//     epoch above its sandbox runs, a window of their own
	//     (soloSequenceBudget), which every read of a run's record ends by;
	//   - 5: the look for what the node's earlier processes left on the
	//     broker's streams (leftConsumersBound);
	//   - 120: the company's own keys, which the engine makes and keeps: read,
	//     and in a new company the first made once nothing is found that would
	//     be under another, in a window of their own (soloSequenceBudget);
	//   - 90: the record of where the company's files are, as on a seat pod
	//     (seatPodBootSeconds), but with nothing for its record's crossings,
	//     since its writes cross no link;
	//   - 15: giving back the leases of the pod's last engine, where that
	//     one ended without doing so (lastHolderWait);
	//   - 50: four registrations of what the node answers, and one of what
	//     it hears from the others (flushBudget each);
	//   - 25: the read of what the process before it owed the fleet, a third
	//     of the lease's 45 s term (takeOver), and the registration of the
	//     orders the node takes (flushBudget);
	//   - 20: the estate service's registrations, one for each of its two
	//     lanes, the shared one and the proposals', one after the other
	//     (flushBudget each); a node with the gitlet role registers its git
	//     lanes beside them, and render.Bootstrap gives no data pod that
	//     role;
	//   - 100: the custody keeper's consumer, looked up, created and read
	//     back, then looked up and read back again to attach;
	//   - 10: the fleet broker's registration;
	//   - 35: the state logs' ceilings, read together under LookupBudget,
	//     then the broker's limit at 5 s;
	//   - 120: the state logs' streams, the node's record of the fields its
	//     build reads on each, and after them its own position row, which
	//     says how far it had read each, all in one window
	//     (soloSequenceBudget);
	//   - 70: the queue for harness memory no data node could store, made
	//     once the logs have their room: its bucket looked up (LookupBudget,
	//     30 s), created (soloBudget, 30 s), read back where the create went
	//     unanswered, and its facts read (ReadBack, 5 s, each). The broker's
	//     room is read in the engine's own process, which asks nothing;
	//   - the join (dataPodJoinSeconds, 606 s);
	//   - 5: the window for a donor's offer, when the node is behind;
	//   - 191: each state log's consumer (soloSequenceBudget, 120 s) and the
	//     two reads that verify the last one's checkpoint past that window,
	//     of the log's state (30 s) and of its record (41 s). The usage log
	//     can ask for two more, the oldest record since and what the trim
	//     removed, but it is not started last;
	//   - 1: the 25 ms polls of the library lock and the listeners, and the
	//     tenth of a second a pass waits past its index for the subject of the
	//     bucket's newest message.
	// Those counts are the topology's: one data node, dataPodStateLogs logs.
	// A log's stats, and the read of its state that verifies its checkpoint,
	// are counted at 30 s: the engine asks such a read again while the broker
	// answers none, and a boot's context sets no deadline, so the read ends at
	// the ceiling of every read asked that way (jsprovision.ReadWith,
	// LookupBudget), where a join told nothing fails the boot and an unread
	// checkpoint lets it go on. The read of the record at the checkpoint ends
	// at that ceiling and the time its reply takes to arrive (jsprovision's
	// Timing.Arriving), fixed when the log is opened for the largest message
	// its stream stores: on the pod's own connection, which crosses nothing,
	// the reply's handling in the engine's own processes, a second for every
	// mebibyte of it (jsapi.HandlingPace). No log stores a message past the
	// transport's ceiling, 8 MiB (queue.MaxPayloadBytes), whose reply is
	// 11,185,836 bytes (jsapi.ReplyBytes), 10.67 s, so the record's read is
	// counted at 41 s. A leader read a step makes on a context with no
	// deadline is asked again inside the client's 5 s default instead, and a read
	// of a key asks all it does inside them (jsapi's (*Leader).Proven), as are
	// the listing's page and the broker's limit, and each is counted at that:
	// every one of them is of a bucket of small values, whose reader carries
	// no arrival. What grows with what the node holds is not counted, as its
	// recovery is not: 15 s for each batch of a seat pod's events this node
	// kept and could not settle, which the custody keeper claims before it
	// attaches: the one in hand at a crash, more only after the coordination
	// store stopped answering. Nor is what the engine does in its own files,
	// which no bound ends: the number each start takes for the usage rows it
	// writes (TakeUsageStart), one small write and a synced file beside it, and
	// a schema migration, 0.9 s on a 720 MiB file for the one that number came
	// with. Both are inside the recovery's seconds. What the company configures
	// waits for none of it: the engine takes the snapshot of the company's
	// secrets, builds the company and restores its harnesses' logins after
	// /health answers 200.
	dataPodBootSeconds = 60 + 30 + 60 + 120 + 60 + 60 + 120 + 5 + 120 + 90 + 15 + 50 + 25 + 20 + 100 +
		10 + 35 + 120 + 70 + dataPodJoinSeconds + 5 + 191 + 1
	// dataPodNATSObjectsSeconds is the object store's step where the
	// company's files are in the bucket on its event stream: the broker's
	// limit read (LookupBudget, 30 s), then the bucket looked up (30 s),
	// created (30 s, soloBudget), read back and its settings read (5 s
	// each), inside a window of soloSequenceBudget that never binds them
	// (natsobj.Open).
	dataPodNATSObjectsSeconds = 30 + 30 + 30 + 5 + 5
	// s3ObjectsSeconds is that step, a data pod's or a seat pod's, where
	// they are in an S3 bucket: the read of its two credentials from the
	// company's own secrets, which name them for a bucket that the whole
	// fleet was told of (LookupBudget, 30 s, bucketKeys.read), and the probe
	// of the bucket every boot makes (s3obj's probe): a put of a probe
	// object (60 s, callBudget and objstore.MiBPace for its body), its
	// delete, three presigned puts, the delete of a probe a provider stored
	// that it should have refused, and the delete of the probe however the
	// probe ends (30 s each, callBudget).
	s3ObjectsSeconds = 30 + 60 + 30 + 3*30 + 30 + 30
	// dataPodRecoverySecondsPerGiB is four times the 1.5 s/GiB the engine
	// measured recovering after a crash on a fast local disk: a network-
	// attached volume reads slower, and a window too short restarts a
	// recovery that would have finished, which then starts over.
	dataPodRecoverySecondsPerGiB = 6
)

// dataPodBootWindow is every bound the engine puts on a data pod's boot: the
// least window a data pod is given, whatever its volume and whatever store its
// class names. An administrator of the company moves its files to a bucket, or
// back onto the event stream, while it works, and from then on a pod starts on
// the store that they are in.
const dataPodBootWindow = dataPodBootSeconds + max(dataPodNATSObjectsSeconds, s3ObjectsSeconds)

// dataPodStartupSeconds is how long a data pod's engine may take to answer
// /health 200, which it does once it has recovered what its volume holds (503
// before, from the moment it binds): the class's spec.data.startupSeconds, or,
// unset, the boot's own bounds plus the recovery of a full volume, and never
// less than those bounds (dataPodBootWindow). The volume is dataVolumeSize's,
// which moves under a running company only when its owner grows its claim,
// and the window grows with what it then holds.
func dataPodStartupSeconds(class *crewletaiv1alpha1.EngineClass, volume resource.Quantity) int32 {
	// The class's own window gives way to the boot's bounds where it falls
	// under them. The API refuses such a window when it is written, but the
	// API server's ratcheting keeps one stored under an older floor, which an
	// engine whose boot waits longer has since raised, and a window under the
	// bounds restarts a boot the engine would finish, into the same boot.
	if s := class.Spec.Data.StartupSeconds; s > 0 {
		return max(s, dataPodBootWindow)
	}
	const gibibyte = 1 << 30
	// A volume too large for the sum below to be taken in an int64 takes the
	// longest window, as every volume over about 14 TiB does. The comparison
	// is exact for a quantity of any size, where Value is not: for a size at
	// or past the largest int64, which the API admits, it saturates there,
	// wraps below zero or reads 0.
	if volume.CmpInt64(math.MaxInt64-gibibyte) > 0 {
		return maxStartupSeconds
	}
	recovery := (volume.Value() + gibibyte - 1) / gibibyte * dataPodRecoverySecondsPerGiB
	// Never under the boot's own window: a quantity below zero, which no
	// claim has, would otherwise take a recovery's seconds away from it.
	if recovery <= 0 {
		return dataPodBootWindow
	}
	// Bounded by the day before it is converted, the recovery converts
	// checked rather than assumed, and the sum cannot overflow.
	if recovery >= maxStartupSeconds {
		return maxStartupSeconds
	}
	return min(dataPodBootWindow+int32(recovery), maxStartupSeconds)
}

// maxStartupSeconds is the longest startup window the API admits, a day: past
// it a recovery is a disk to look at, not a boot to wait for.
const maxStartupSeconds = 86400

// workload is everything a data pod's template is built from.
type workload struct {
	image     string
	bootstrap *render.BootstrapDocument
	// bootstrapHash is the BootstrapHashAnnotation's value.
	bootstrapHash string
	// startupSeconds is the data pod's startup window
	// (dataPodStartupSeconds).
	startupSeconds int32
	// artifacts is render.ArtifactsOpen.
	artifacts bool
	// meshPorts is the Company's namespace's mesh port lists
	// (namespaceMeshPorts).
	meshPorts map[string]string
}

// applyBootstrap writes the Secret the data pods start from: their
// crewlet.yaml, which holds the keyring, the API tokens and the object
// store's keys, and the class's values the engine's environment reads
// (platform). It returns the hash of its data, for BootstrapHashAnnotation.
func (r *CompanyReconciler) applyBootstrap(
	ctx context.Context, c *crewletaiv1alpha1.Company, doc *render.BootstrapDocument, platform map[string][]byte,
) (string, error) {
	data := bootstrapData(platform, doc)
	secret := corev1ac.Secret(bootstrapSecretName(c), c.Namespace).
		WithLabels(labelsFor(c, componentData)).
		WithOwnerReferences(ownerReference(c)).
		WithType(corev1.SecretTypeOpaque).
		WithData(data)
	if err := r.apply(ctx, c, secretGVK, bootstrapSecretName(c), secret); err != nil {
		return "", err
	}
	return hashOf(data), nil
}

// bootstrapData is a bootstrap Secret's data: the class's values, the
// document, and the files the engine reads beside it.
func bootstrapData(platform map[string][]byte, doc *render.BootstrapDocument) map[string][]byte {
	data := maps.Clone(platform)
	if data == nil {
		data = map[string][]byte{}
	}
	data[configFile] = doc.YAML
	for _, f := range doc.Files {
		data[f.Key] = f.Data
	}
	return data
}

// hashOf is the hex-encoded SHA-256 of what data holds, its keys in order.
func hashOf(data map[string][]byte) string {
	h := sha256.New()
	for _, key := range slices.Sorted(maps.Keys(data)) {
		// Lengths first, so that no two different maps hash alike.
		h.Write(fmt.Appendf(nil, "%d:%s%d:", len(key), key, len(data[key])))
		h.Write(data[key])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// engineSettingsHash is EngineSettingsAnnotation's value for a class, "" for
// one that gives no engine settings. The order they are listed in is no part
// of it.
func engineSettingsHash(class *crewletaiv1alpha1.EngineClass) string {
	settings := class.Spec.Engine.Settings
	if len(settings) == 0 {
		return ""
	}
	values := make(map[string][]byte, len(settings))
	for _, setting := range settings {
		values[string(setting.Name)] = setting.Value.Raw
	}
	return hashOf(values)
}

// applyServiceAccount writes the engine's ServiceAccount. The engine does not
// call the Kubernetes API, so the account exists only to carry a workload
// identity (the class's annotations) and its token is never mounted.
func (r *CompanyReconciler) applyServiceAccount(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
) error {
	sa := corev1ac.ServiceAccount(serviceAccountName(c), c.Namespace).
		WithLabels(labelsFor(c, componentData)).
		WithOwnerReferences(ownerReference(c)).
		WithAutomountServiceAccountToken(false)
	if a := class.Spec.ServiceAccount.Annotations; len(a) > 0 {
		sa.WithAnnotations(a)
	}
	return r.apply(ctx, c, serviceAccountGVK, serviceAccountName(c), sa)
}

// applyServices writes the company's two Services. <c>-engine routes to
// ready data pods and backs the routes and status.endpoints.api: its port
// http is the engine's API, which the API's route reaches, its port public
// the engine's public listener, which the webhooks' route reaches, and its
// port artifacts the artifact listener, named even while closed so that the
// artifacts' route resolves. It
// carries the class's service annotations, for a load balancer controller
// that reads a backend's health check there. <c>-data is the StatefulSet's headless governing Service: it gives each
// data pod a stable DNS name, published before the pod is ready, because an
// engine with no document yet answers /ready with 503 and the operator must
// reach it to apply the first one. The seat pods join the data pods' leaf listener by the
// same names, which is why <c>-data also names the leaf port while the class
// opens it: a seat pod that starts while a data pod is not ready yet waits
// for it rather than failing to resolve it. <c>-mail is reconcileMail's.
func (r *CompanyReconciler) applyServices(ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) error {
	port := corev1ac.ServicePort().
		WithName(portName).
		WithProtocol(corev1.ProtocolTCP).
		WithPort(render.APIPort).
		WithTargetPort(intstr.FromString(portName))
	engine := corev1ac.Service(engineServiceName(c), c.Namespace).
		WithLabels(labelsFor(c, componentData)).
		WithOwnerReferences(ownerReference(c)).
		WithSpec(corev1ac.ServiceSpec().
			WithType(corev1.ServiceTypeClusterIP).
			WithSelector(selectorFor(c, componentData)).
			WithPorts(port, corev1ac.ServicePort().
				WithName(publicPortName).
				WithProtocol(corev1.ProtocolTCP).
				WithPort(render.PublicPort).
				WithTargetPort(intstr.FromString(publicPortName)),
				corev1ac.ServicePort().
					WithName(artifactsPortName).
					WithProtocol(corev1.ProtocolTCP).
					WithPort(render.ArtifactsPort).
					WithTargetPort(intstr.FromString(artifactsPortName))))
	if annotations := class.Spec.Service.Annotations; len(annotations) > 0 {
		engine.WithAnnotations(annotations)
	}
	if err := r.apply(ctx, c, serviceGVK, engineServiceName(c), engine); err != nil {
		return err
	}
	ports := []*corev1ac.ServicePortApplyConfiguration{port}
	if render.LeafOpen(c, class) {
		ports = append(ports, corev1ac.ServicePort().
			WithName(leafPortName).
			WithProtocol(corev1.ProtocolTCP).
			WithPort(render.LeafPort).
			WithTargetPort(intstr.FromString(leafPortName)))
	}
	data := corev1ac.Service(dataServiceName(c), c.Namespace).
		WithLabels(labelsFor(c, componentData)).
		WithOwnerReferences(ownerReference(c)).
		WithSpec(corev1ac.ServiceSpec().
			WithClusterIP(corev1.ClusterIPNone).
			WithPublishNotReadyAddresses(true).
			WithSelector(selectorFor(c, componentData)).
			WithPorts(ports...))
	if err := r.apply(ctx, c, serviceGVK, dataServiceName(c), data); err != nil {
		return err
	}
	return r.reconcileMail(ctx, c, class)
}

// applyStatefulSet writes the data StatefulSet and returns it as the API
// server answered, status included.
func (r *CompanyReconciler) applyStatefulSet(
	ctx context.Context, c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass,
	existing *appsv1.StatefulSet, replicas int32, w *workload,
) (*appsv1ac.StatefulSetApplyConfiguration, error) {
	pod, err := podTemplate(c, class, w)
	if err != nil {
		return nil, err
	}
	whenDeleted := appsv1.RetainPersistentVolumeClaimRetentionPolicyType
	if c.Spec.DeletionPolicy == crewletaiv1alpha1.DeletionPolicyDelete {
		whenDeleted = appsv1.DeletePersistentVolumeClaimRetentionPolicyType
	}
	spec := appsv1ac.StatefulSetSpec().
		WithReplicas(replicas).
		WithServiceName(dataServiceName(c)).
		WithSelector(metav1ac.LabelSelector().WithMatchLabels(selectorFor(c, componentData))).
		// Parallel: the data pods hold no ordinal-ordered state between
		// them, so none waits on another to start or stop, and a pod that
		// is not ready never holds back another's replacement.
		WithPodManagementPolicy(appsv1.ParallelPodManagement).
		WithUpdateStrategy(appsv1ac.StatefulSetUpdateStrategy().
			WithType(appsv1.RollingUpdateStatefulSetStrategyType).
			WithRollingUpdate(appsv1ac.RollingUpdateStatefulSetStrategy().
				WithMaxUnavailable(intstr.FromInt32(1)))).
		WithPersistentVolumeClaimRetentionPolicy(appsv1ac.StatefulSetPersistentVolumeClaimRetentionPolicy().
			WithWhenDeleted(whenDeleted).
			// Suspending scales to zero and must never cost the data.
			WithWhenScaled(appsv1.RetainPersistentVolumeClaimRetentionPolicyType)).
		WithTemplate(pod)

	// A StatefulSet's volume claim templates cannot change once it exists,
	// and a class's storage applies to companies created after it changes
	// (see DataStorage.size), so an existing StatefulSet keeps its own.
	if existing != nil {
		for i := range existing.Spec.VolumeClaimTemplates {
			claim, err := applyConfigOf[corev1ac.PersistentVolumeClaimApplyConfiguration](&existing.Spec.VolumeClaimTemplates[i])
			if err != nil {
				return nil, err
			}
			claim.Status = nil
			spec.WithVolumeClaimTemplates(claim)
		}
	} else {
		spec.WithVolumeClaimTemplates(dataClaim(c, class))
	}

	sts := appsv1ac.StatefulSet(dataStatefulSetName(c), c.Namespace).
		WithLabels(labelsFor(c, componentData)).
		WithOwnerReferences(ownerReference(c)).
		WithSpec(spec)
	if err := r.apply(ctx, c, statefulSetGVK, dataStatefulSetName(c), sts); err != nil {
		return nil, err
	}
	return sts, nil
}

// dataReplicas is the data pods' count: none while the Company is suspended.
// Above one, a data pod's boot can be offered another's snapshot, and
// dataPodJoinSeconds has to count the 41 s the engine weighs the offers for.
func dataReplicas(c *crewletaiv1alpha1.Company) int32 {
	if suspended(c) {
		return 0
	}
	return c.Spec.Topology.Data.Replicas
}

func suspended(c *crewletaiv1alpha1.Company) bool {
	return c.Spec.Suspend != nil && *c.Spec.Suspend
}

// dataClaim is the volume claim template of a new data StatefulSet. Its
// labels select the claims of a Company when it is deleted with
// deletionPolicy Delete.
func dataClaim(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass) *corev1ac.PersistentVolumeClaimApplyConfiguration {
	storage := class.Spec.Data.Storage
	spec := corev1ac.PersistentVolumeClaimSpec().
		WithAccessModes(corev1.ReadWriteOnce).
		WithResources(corev1ac.VolumeResourceRequirements().
			WithRequests(corev1.ResourceList{corev1.ResourceStorage: *storage.Size}))
	if storage.StorageClassName != "" {
		spec.WithStorageClassName(storage.StorageClassName)
	}
	return corev1ac.PersistentVolumeClaim(dataVolume, "").
		WithLabels(labelsFor(c, componentData)).
		WithSpec(spec)
}

// podTemplate is a data pod: the engine container, its volumes, probes and
// security context, and what the class adds.
func podTemplate(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, w *workload,
) (*corev1ac.PodTemplateSpecApplyConfiguration, error) {
	container, err := engineContainerOf(c, class, w)
	if err != nil {
		return nil, err
	}
	spec, err := enginePodSpec(c, class, class.Spec.Data.TerminationGracePeriodSeconds)
	if err != nil {
		return nil, err
	}
	withBoxEngineToken(class, spec, container)
	withVaultToken(class, spec, container)
	spec.WithContainers(container).
		WithVolumes(
			configVolume(bootstrapSecretName(c), w.bootstrap.Files),
			// The root filesystem is read-only; the engine and what it
			// spawns (git, stdio MCP servers, harnesses) write their
			// scratch files under /tmp and their state under HOME, both on
			// the scratch volume, under the class's limit (scratchVolume
			// says what else goes there).
			scratchVolumeOf(render.ScratchSizeLimitOf(class.Spec.Data.ScratchSizeLimit)),
			// The boxes of the runs Crewlet places on the pod, under the
			// class's limit and off the data volume.
			sandboxesVolumeOf(render.SandboxSizeLimitOf(class.Spec.Data.SandboxSizeLimit)),
		)
	labels, annotations := enginePodMetadata(class, labelsFor(c, componentData), w.bootstrapHash)
	if hash := engineSettingsHash(class); hash != "" {
		annotations[EngineSettingsAnnotation] = hash
	}
	if render.LeafOpen(c, class) {
		annotations[LeafListenerAnnotation] = leafListenerOpen
		// The seat pods' leaf links end here, and a mesh's sidecar must
		// not terminate them (leaveUncaptured).
		leaveUncaptured(annotations, w.meshPorts, meshInbound, render.LeafPort)
	}
	if render.RunsMail(class, w.image) {
		leaveUncaptured(annotations, w.meshPorts, meshInbound, render.MailPort)
		leaveUncaptured(annotations, w.meshPorts, meshOutbound, render.SMTPPort)
	}
	return corev1ac.PodTemplateSpec().
		WithLabels(labels).
		WithAnnotations(annotations).
		WithSpec(spec), nil
}

// enginePodMetadata are the labels and annotations of an engine pod: the
// class's, then the operator's own over them, and the bootstrap hash that
// rolls the pods when what they read at start changes. The class may not use
// the operator's label prefixes, so its labels never change a selector's.
func enginePodMetadata(class *crewletaiv1alpha1.EngineClass, own map[string]string, hash string) (labels, annotations map[string]string) {
	overlay := class.Spec.PodTemplate.Metadata
	labels = maps.Clone(overlay.Labels)
	if labels == nil {
		labels = map[string]string{}
	}
	maps.Copy(labels, own)
	annotations = maps.Clone(overlay.Annotations)
	if annotations == nil {
		annotations = map[string]string{}
	}
	annotations[BootstrapHashAnnotation] = hash
	return labels, annotations
}

// scratchVolumeOf is an engine pod's scratch volume, bounded by limit: an
// emptyDir on the node's disk, as sandboxesVolumeOf says of the boxes', for
// what the engine and its processes write outside the data volume and a box,
// none of which outlives the pod.
func scratchVolumeOf(limit resource.Quantity) *corev1ac.VolumeApplyConfiguration {
	return corev1ac.Volume().WithName(scratchVolume).WithEmptyDir(corev1ac.EmptyDirVolumeSource().
		WithSizeLimit(limit))
}

// scratchMounts mounts the scratch volume (scratchVolumeOf) at /tmp and at
// HOME, each a directory of its own on it.
func scratchMounts() []*corev1ac.VolumeMountApplyConfiguration {
	return []*corev1ac.VolumeMountApplyConfiguration{
		corev1ac.VolumeMount().WithName(scratchVolume).WithMountPath(tmpDir).WithSubPath(tmpSubPath),
		corev1ac.VolumeMount().WithName(scratchVolume).WithMountPath(homeDir).WithSubPath(homeSubPath),
	}
}

// sandboxesVolumeOf is an engine pod's sandboxes volume, bounded by limit
// (ADR-0008). An emptyDir: a box is scratch whose run is a process of the
// pod, so it has nothing to keep past the pod. On the node's disk, never in memory
// (medium Memory): a tmpfs is charged to the container's memory limit, and
// a box's checkout and build tree would take the engine's memory with them.
func sandboxesVolumeOf(limit resource.Quantity) *corev1ac.VolumeApplyConfiguration {
	return corev1ac.Volume().WithName(sandboxesVolume).WithEmptyDir(corev1ac.EmptyDirVolumeSource().
		WithSizeLimit(limit))
}

// sandboxesMount mounts the sandboxes volume (sandboxesVolumeOf) where the
// boxes are made.
func sandboxesMount() *corev1ac.VolumeMountApplyConfiguration {
	return corev1ac.VolumeMount().WithName(sandboxesVolume).WithMountPath(render.SandboxDir)
}

// configVolume mounts a bootstrap Secret's crewlet.yaml and the files beside
// it, readable by the engine user alone, since it holds credentials.
func configVolume(secret string, files []render.BootstrapFile) *corev1ac.VolumeApplyConfiguration {
	items := make([]*corev1ac.KeyToPathApplyConfiguration, 0, 1+len(files))
	items = append(items, corev1ac.KeyToPath().WithKey(configFile).WithPath(configFile))
	for _, f := range files {
		items = append(items, corev1ac.KeyToPath().WithKey(f.Key).WithPath(f.Path))
	}
	return corev1ac.Volume().WithName(configVolumeName).WithSecret(corev1ac.SecretVolumeSource().
		WithSecretName(secret).
		WithItems(items...).
		WithDefaultMode(configFileMode))
}

// withVaultToken gives an engine pod of a class keeping keyrings in Vault the
// token it logs in with: projected for audience vault, bound to the pod and
// renewed by the kubelet. The automounted token stays off (enginePodSpec).
func withVaultToken(
	class *crewletaiv1alpha1.EngineClass, spec *corev1ac.PodSpecApplyConfiguration,
	container *corev1ac.ContainerApplyConfiguration,
) {
	if class.Spec.Keyring.Source != crewletaiv1alpha1.KeyringSourceVault {
		return
	}
	spec.WithVolumes(corev1ac.Volume().WithName(vaultTokenVolume).WithProjected(corev1ac.ProjectedVolumeSource().
		WithSources(corev1ac.VolumeProjection().WithServiceAccountToken(corev1ac.ServiceAccountTokenProjection().
			WithAudience(render.VaultAudience).WithPath(render.VaultTokenName).
			WithExpirationSeconds(vaultTokenSeconds))).
		WithDefaultMode(configFileMode)))
	container.WithVolumeMounts(corev1ac.VolumeMount().WithName(vaultTokenVolume).
		WithMountPath(render.VaultTokenDir).WithReadOnly(true))
}

// enginePodSpec is what every engine pod, data or seat, has in common: the
// engine's ServiceAccount, with no token mounted, its security context, and
// where the class schedules it. The caller adds the containers and volumes.
func enginePodSpec(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, gracePeriodSeconds int64,
) (*corev1ac.PodSpecApplyConfiguration, error) {
	spec := corev1ac.PodSpec().
		WithServiceAccountName(serviceAccountName(c)).
		WithAutomountServiceAccountToken(false).
		// Service links would put an environment variable for every
		// Service of the namespace into the engine's environment, which
		// is read as configuration (${VAR}) and should hold only what the
		// operator and the class put there.
		WithEnableServiceLinks(false).
		WithTerminationGracePeriodSeconds(gracePeriodSeconds).
		WithSecurityContext(corev1ac.PodSecurityContext().
			WithRunAsNonRoot(true).
			WithRunAsUser(engineUID).
			WithRunAsGroup(engineUID).
			// The data volume is written by the engine user; fsGroup makes
			// a fresh volume writable, and OnRootMismatch skips the
			// recursive walk of a large estate on every start.
			WithFSGroup(engineUID).
			WithFSGroupChangePolicy(corev1.FSGroupChangeOnRootMismatch).
			WithSeccompProfile(corev1ac.SeccompProfile().WithType(corev1.SeccompProfileTypeRuntimeDefault)))

	for _, s := range class.Spec.Engine.ImagePullSecrets {
		spec.WithImagePullSecrets(corev1ac.LocalObjectReference().WithName(s.Name))
	}
	ps := class.Spec.PodTemplate.Spec
	if len(ps.NodeSelector) > 0 {
		spec.WithNodeSelector(ps.NodeSelector)
	}
	if ps.RuntimeClassName != "" {
		spec.WithRuntimeClassName(ps.RuntimeClassName)
	}
	if ps.PriorityClassName != "" {
		spec.WithPriorityClassName(ps.PriorityClassName)
	}
	if ps.Affinity != nil {
		affinity, err := applyConfigOf[corev1ac.AffinityApplyConfiguration](ps.Affinity)
		if err != nil {
			return nil, err
		}
		spec.WithAffinity(affinity)
	}
	for i := range ps.Tolerations {
		toleration, err := applyConfigOf[corev1ac.TolerationApplyConfiguration](&ps.Tolerations[i])
		if err != nil {
			return nil, err
		}
		spec.WithTolerations(toleration)
	}
	for i := range ps.TopologySpreadConstraints {
		constraint, err := applyConfigOf[corev1ac.TopologySpreadConstraintApplyConfiguration](&ps.TopologySpreadConstraints[i])
		if err != nil {
			return nil, err
		}
		spec.WithTopologySpreadConstraints(constraint)
	}
	return spec, nil
}

// engineContainerOf is the engine container of a data pod.
func engineContainerOf(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, w *workload,
) (*corev1ac.ContainerApplyConfiguration, error) {
	env, err := engineEnv(c, class, &engineEnvironment{
		bootstrap:   w.bootstrap.Env,
		secret:      bootstrapSecretName(c),
		statefulSet: dataStatefulSetName(c),
		// On the data volume, so a restart does not extract the store's
		// 20 MB native library again.
		tursoCache: render.DataDir + "/cache",
	})
	if err != nil {
		return nil, err
	}
	// The startup probe gives the engine its whole recovery before the
	// liveness probe may restart it (dataPodStartupSeconds). /ready answers
	// 503 while the engine starts, has no document, sheds load, or drains,
	// which takes the pod out of the engine Service.
	container := withProbes(engineContainerBase(class, w.image, env), w.startupSeconds).
		WithVolumeMounts(
			corev1ac.VolumeMount().WithName(dataVolume).WithMountPath(render.DataDir),
			corev1ac.VolumeMount().WithName(configVolumeName).WithMountPath(configDir).WithReadOnly(true),
		).
		WithVolumeMounts(scratchMounts()...).
		WithVolumeMounts(sandboxesMount()).
		WithLifecycle(corev1ac.Lifecycle().
			WithPreStop(corev1ac.LifecycleHandler().
				WithSleep(corev1ac.SleepAction().WithSeconds(preStopSleepSeconds))))
	// The public listener, which every data pod's bootstrap document opens,
	// the artifact listener while the Company has an artifact origin, the
	// leaf listener the seat pods join through, which it opens when
	// render.LeafOpen says so, and the mail server's port on a pod that is one
	// (render.RunsMail), named while the company's email is off too.
	container.WithPorts(corev1ac.ContainerPort().
		WithName(publicPortName).
		WithContainerPort(render.PublicPort).
		WithProtocol(corev1.ProtocolTCP))
	if w.artifacts {
		container.WithPorts(corev1ac.ContainerPort().
			WithName(artifactsPortName).
			WithContainerPort(render.ArtifactsPort).
			WithProtocol(corev1.ProtocolTCP))
	}
	if render.LeafOpen(c, class) {
		container.WithPorts(corev1ac.ContainerPort().
			WithName(leafPortName).
			WithContainerPort(render.LeafPort).
			WithProtocol(corev1.ProtocolTCP))
	}
	if render.RunsMail(class, w.image) {
		container.WithPorts(corev1ac.ContainerPort().
			WithName(mailPortName).
			WithContainerPort(render.MailPort).
			WithProtocol(corev1.ProtocolTCP)).
			WithEnv(corev1ac.EnvVar().WithName(envKubernetesNode).WithValueFrom(corev1ac.EnvVarSource().
				WithFieldRef(corev1ac.ObjectFieldSelector().WithAPIVersion("v1").WithFieldPath("spec.nodeName"))))
	}
	if r := class.Spec.Data.Resources; r != nil {
		resources, err := applyConfigOf[corev1ac.ResourceRequirementsApplyConfiguration](r)
		if err != nil {
			return nil, err
		}
		container.WithResources(resources)
	}
	return container, nil
}

// withProbes gives an engine container its HTTP port, render.APIPort, and
// probes it there: /health for startup, for as long as startupSeconds, and
// for liveness, and /ready for readiness. Every engine pod binds the port,
// whatever its roles, and answers both probes on it; what /ready means
// follows from its roles (see seatPodTemplate).
func withProbes(container *corev1ac.ContainerApplyConfiguration, startupSeconds int32) *corev1ac.ContainerApplyConfiguration {
	get := func(path string) *corev1ac.HTTPGetActionApplyConfiguration {
		return corev1ac.HTTPGetAction().WithPath(path).WithPort(intstr.FromString(portName))
	}
	return container.
		WithPorts(corev1ac.ContainerPort().
			WithName(portName).
			WithContainerPort(render.APIPort).
			WithProtocol(corev1.ProtocolTCP)).
		// Five seconds to answer, as liveness and readiness have: /health
		// reads the coordination plane under a budget of its own (about two
		// seconds), and the Kubernetes default of one would count a slow
		// plane as a failed start.
		WithStartupProbe(corev1ac.Probe().
			WithHTTPGet(get("/health")).
			WithPeriodSeconds(probePeriodSeconds).
			WithTimeoutSeconds(5).
			WithFailureThreshold(startupFailureThreshold(startupSeconds))).
		// /health answers 200 from the end of the recovery for as long as
		// the process lives, through the company's part of the boot and a
		// drain too, so liveness never kills a pod that is starting its
		// company's tool servers or finishing its turns. A minute of
		// failures before a restart, as the engine's own deployment guide
		// sets: its watchdog ends a process whose watched duty stalls for a
		// seat lease's TTL (45 seconds) by itself, so liveness is the
		// backstop for a process too wedged to do even that, and the
		// Kubernetes default of three failures (30 seconds) would restart
		// one the watchdog was about to judge.
		WithLivenessProbe(corev1ac.Probe().
			WithHTTPGet(get("/health")).
			WithPeriodSeconds(10).
			WithTimeoutSeconds(5).
			WithFailureThreshold(livenessFailureThreshold)).
		WithReadinessProbe(corev1ac.Probe().
			WithHTTPGet(get("/ready")).
			WithPeriodSeconds(probePeriodSeconds).
			WithTimeoutSeconds(5))
}

// engineContainerBase is what every engine container has in common: the
// image, the command line, the environment and a security context that
// leaves the process nothing to escalate to.
func engineContainerBase(
	class *crewletaiv1alpha1.EngineClass, image string, env []*corev1ac.EnvVarApplyConfiguration,
) *corev1ac.ContainerApplyConfiguration {
	container := corev1ac.Container().
		WithName(engineContainer).
		WithImage(image).
		// The image's entrypoint is the crewlet binary under an init
		// process; these are its arguments.
		WithArgs(engineCommand, configFlag, configDir+"/"+configFile).
		WithEnv(env...).
		// What the binary prints last is why it ended: the pod's status says it
		// for an engine that cannot start, and a preflight's is its condition's
		// message.
		WithTerminationMessagePolicy(corev1.TerminationMessageFallbackToLogsOnError).
		WithSecurityContext(corev1ac.SecurityContext().
			WithRunAsNonRoot(true).
			WithAllowPrivilegeEscalation(false).
			WithReadOnlyRootFilesystem(true).
			WithCapabilities(corev1ac.Capabilities().WithDrop(corev1.Capability("ALL"))))
	if p := class.Spec.Engine.ImagePullPolicy; p != "" {
		container.WithImagePullPolicy(p)
	}
	return container
}

// engineEnvironment is what an engine container's environment is made of
// beyond the class and the Company.
type engineEnvironment struct {
	// bootstrap is what the pod's bootstrap document refers to.
	bootstrap []corev1.EnvVar
	// secret is the bootstrap Secret that holds the class's values for the
	// environment (platformValues).
	secret string
	// statefulSet names the pod's StatefulSet in the telemetry attributes.
	statefulSet string
	// tursoCache is where the store extracts its native library.
	tursoCache string
}

// engineEnv is an engine container's environment: what the bootstrap
// document references, then the operator's own settings, then the class's
// and the Company's variables. Kubernetes expands $(VAR) only from variables
// listed earlier, which the telemetry attributes rely on.
func engineEnv(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, e *engineEnvironment,
) ([]*corev1ac.EnvVarApplyConfiguration, error) {
	var env []*corev1ac.EnvVarApplyConfiguration
	for i := range e.bootstrap {
		v, err := applyConfigOf[corev1ac.EnvVarApplyConfiguration](&e.bootstrap[i])
		if err != nil {
			return nil, err
		}
		env = append(env, v)
	}
	literal := func(name, value string) *corev1ac.EnvVarApplyConfiguration {
		return corev1ac.EnvVar().WithName(name).WithValue(value)
	}
	fromSecret := func(name, secret, key string) *corev1ac.EnvVarApplyConfiguration {
		return corev1ac.EnvVar().WithName(name).WithValueFrom(corev1ac.EnvVarSource().
			WithSecretKeyRef(corev1ac.SecretKeySelector().WithName(secret).WithKey(key)))
	}

	env = append(env,
		// Set rather than left to the image's user database, which an
		// image built on another base may not have for the engine's uid.
		literal(envHome, homeDir),
		literal(envTursoCache, e.tursoCache),
	)

	// Under a class without box pods no variable hands the engine's boxes an
	// address of it: every box an engine pod makes is in Crewlet's direct
	// cell, on the pod's own host, and dials that pod's own listener on
	// loopback for the seat's tools and its traces, the engine deriving it
	// from the listener itself, a data pod's public one and a seat pod's
	// api.port alike (Crewlet's boxHostURL, which
	// TestMirroredEngineDeclarationsAreUnchanged holds). ADR-0008 records
	// why. A box pod is on no engine pod: it dials the engine's Service,
	// which any data pod behind it serves (ADR-0014).
	boxPods := render.UsesBoxPods(class)
	if boxPods {
		env = append(env, literal(envBridgeURL, boxEngineURL(c)))
	}

	if t := class.Spec.Telemetry; t.OTLPEndpoint != "" {
		env = append(env,
			literal(envOTLPEndpoint, t.OTLPEndpoint),
			literal(envOTLPProtocol, "http/protobuf"),
			literal(envOTELResourceAtt, fmt.Sprintf("k8s.namespace.name=%s,k8s.statefulset.name=%s,k8s.pod.name=$(%s)",
				c.Namespace, e.statefulSet, render.EnvNodeID)))
		if t.HeadersSecretRef.Name != "" {
			env = append(env, fromSecret(envOTLPHeaders, e.secret, platformKeyOTLPHeaders))
		}
		// A box exports its traces to its own pod's listener on loopback,
		// which every pod given the collector above serves its own boxes,
		// forwarding to the collector with its headers, which never enter
		// the box (Crewlet's boxHostURL and withTelemetry); a box pod to the
		// engine's Service.
		if boxPods {
			env = append(env, literal(envBoxOTLPReceiverURL, boxEngineURL(c)))
		}
	}

	for _, v := range class.Spec.PodTemplate.Spec.Env {
		switch {
		case overridden(c, v.Name):
		case v.Value != nil:
			env = append(env, literal(v.Name, *v.Value))
		default:
			env = append(env, fromSecret(v.Name, e.secret, platformKeyEnvPrefix+v.Name))
		}
	}
	for _, v := range c.Spec.Runtime.Env {
		if v.Value != nil {
			env = append(env, literal(v.Name, *v.Value))
			continue
		}
		ref := v.ValueFrom.SecretKeyRef
		env = append(env, fromSecret(v.Name, ref.Name, ref.Key))
	}
	return env, nil
}

// applyConfigOf converts a value of a Kubernetes type into its apply
// configuration. The two share their JSON form by construction (the apply
// configurations are generated from the types), so a round trip through JSON
// carries exactly the fields that are set.
func applyConfigOf[T any](v any) (*T, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, fmt.Errorf("encoding a %T: %w", v, err)
	}
	out := new(T)
	if err := json.Unmarshal(raw, out); err != nil {
		return nil, fmt.Errorf("decoding a %T as %T: %w", v, out, err)
	}
	return out, nil
}

// volumeTooSmallMessage is RuntimeReady's account of a data volume whose
// share, the engine's event stream, is under what a fresh node of Crewlet
// reserves on it (small), with what clears it, which depends on where the volume's size
// comes from (dataVolumeSize). Where the company has a claim, or a data
// StatefulSet that makes one from a template that never changes (claimed),
// the claim is what is grown. Where it has neither, the volume is the one its
// class would give a new company, which a class stored before the floor rose
// still can, since the API server's ratcheting keeps a stored value it no
// longer admits: there is no claim to grow, so the class's size is what is
// raised.
func volumeTooSmallMessage(
	c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, claimed bool, small *render.VolumeError,
) string {
	volume, least := small.Sizes()
	sizes := fmt.Sprintf("three quarters of it, the engine's event stream, is %d bytes: a fresh node of Crewlet "+
		"reserves %d bytes of it for its state logs, and refuses to boot without them, so a data volume needs at "+
		"least %s.", small.Stream, small.Floor, least)
	if !claimed {
		return fmt.Sprintf("EngineClass %s gives a new company a data volume of %s, and %s Set the class's "+
			"spec.data.storage.size to at least %s, and the operator creates the company's data volume at that size. "+
			"Nothing of the company's data pods is created until then.",
			class.Name, volume, sizes, least)
	}
	return fmt.Sprintf("The data volume is %s, and %s Grow the claim %s to at least %s (its StorageClass must allow "+
		"volume expansion; see \"Growing a company's data volume\" in the operator's docs/concepts/runtime.md), and the "+
		"operator sizes the stream from it once the expansion lands. The pods are held as they are.",
		volume, sizes, dataVolume+"-"+dataStatefulSetName(c)+"-0", least)
}

// liveClaim reports whether claims holds a data volume claim not being
// deleted: one a pod runs on, or will, whatever made it.
func liveClaim(claims []corev1.PersistentVolumeClaim) bool {
	return slices.ContainsFunc(claims, func(claim corev1.PersistentVolumeClaim) bool {
		return claim.DeletionTimestamp.IsZero()
	})
}

// existingStatefulSet returns the data StatefulSet, or nil when there is none.
// The cache holds only the StatefulSets the operator manages (CacheOptions),
// so when it has none the API server is asked: a StatefulSet of that name
// someone else created must be found, to be left alone.
func (r *CompanyReconciler) existingStatefulSet(ctx context.Context, c *crewletaiv1alpha1.Company) (*appsv1.StatefulSet, error) {
	return r.statefulSetNamed(ctx, c.Namespace, dataStatefulSetName(c))
}

// statefulSetNamed returns the StatefulSet of that name, or nil when there is
// none; see existingStatefulSet.
func (r *CompanyReconciler) statefulSetNamed(ctx context.Context, namespace, name string) (*appsv1.StatefulSet, error) {
	sts := &appsv1.StatefulSet{}
	key := types.NamespacedName{Namespace: namespace, Name: name}
	err := r.Get(ctx, key, sts)
	if apierrors.IsNotFound(err) {
		err = r.APIReader.Get(ctx, key, sts)
	}
	if apierrors.IsNotFound(err) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading StatefulSet %s/%s: %w", namespace, name, err)
	}
	return sts, nil
}

// dataVolumeSize is the capacity of the smallest data volume the company's
// pods have. The engine's event stream is sized from it (three quarters of
// it), and the startup window too, so it has to be a volume the pods
// actually get: every data pod shares one bootstrap, so the stream fits the
// smallest.
//
// A volume is first the size of the claim template it was made from: the
// existing StatefulSet's own, which a change of the class's storage does not
// move, or the class's for a StatefulSet not created yet. A claim its owner
// has since expanded counts at the size it now has, the smaller of what it
// asks for and what it was given, so an expansion counts once it has landed.
// A claim is never counted below its template: a provisioner that rounded a
// claim up when it made it moves nothing (the claim still asks for the
// template's size), and one that gave less than asked leaves the stream
// where it was sized. Without this, a company whose volume was too small for
// what its engine reserves (made under an older floor, or before an engine
// that keeps more on its stream) had no way out: the template cannot change,
// and an expanded claim left the stream as small as it was.
//
// A claim that asks for less than the template is the exception, since the
// template did not make it: a StatefulSet makes each claim at its template's
// size, and a claim's request only ever grows. It is one a Company deleted
// under spec.deletionPolicy Retain kept, which a Company created again under
// its name runs on as it is, whatever its class gives a new volume now, so
// it counts at what it asks for, or at what it was given if less. Counted at
// the template, the stream was sized for a volume the pod does not have.
func dataVolumeSize(
	existing *appsv1.StatefulSet, class *crewletaiv1alpha1.EngineClass, claims []corev1.PersistentVolumeClaim,
) resource.Quantity {
	template := *class.Spec.Data.Storage.Size
	if existing != nil {
		for i := range existing.Spec.VolumeClaimTemplates {
			if claim := &existing.Spec.VolumeClaimTemplates[i]; claim.Name == dataVolume {
				template = *claim.Spec.Resources.Requests.Storage()
			}
		}
	}
	var smallest *resource.Quantity
	for i := range claims {
		claim := &claims[i]
		if !claim.DeletionTimestamp.IsZero() {
			// Its data goes with it, and its pod gets a new claim from
			// the template.
			continue
		}
		size := template
		requested, asked := claim.Spec.Resources.Requests[corev1.ResourceStorage]
		granted, bound := claim.Status.Capacity[corev1.ResourceStorage]
		switch {
		case asked && requested.Cmp(template) < 0:
			// A kept claim, which the template did not make.
			size = requested
			if bound && granted.Cmp(size) < 0 {
				size = granted
			}
		case asked && bound:
			grown := requested
			if granted.Cmp(grown) < 0 {
				grown = granted
			}
			if grown.Cmp(size) > 0 {
				size = grown
			}
		}
		if smallest == nil || size.Cmp(*smallest) < 0 {
			smallest = &size
		}
	}
	if smallest == nil {
		return template
	}
	return *smallest
}

// cachedDataClaims lists a Company's data volume claims from the cache
// (CacheOptions keeps the operator's): the engine version recorded on each
// (versionFloor) and the size each has (dataVolumeSize), whose change queues
// the Company (claimResized).
func (r *CompanyReconciler) cachedDataClaims(
	ctx context.Context, c *crewletaiv1alpha1.Company,
) ([]corev1.PersistentVolumeClaim, error) {
	claims := &corev1.PersistentVolumeClaimList{}
	if err := r.List(ctx, claims, client.InNamespace(c.Namespace), client.MatchingLabels(selectorFor(c, componentData))); err != nil {
		return nil, fmt.Errorf("listing the data volume claims of Company %s/%s: %w", c.Namespace, c.Name, err)
	}
	return claims.Items, nil
}

// runningImage is the engine image in a StatefulSet's pod template.
func runningImage(sts *appsv1.StatefulSet) string {
	for i := range sts.Spec.Template.Spec.Containers {
		if c := &sts.Spec.Template.Spec.Containers[i]; c.Name == engineContainer {
			return c.Image
		}
	}
	return ""
}

// runsMail reports whether a StatefulSet's pods are mail servers
// (render.RunsMail), which the port of their engine that mail comes in at shows.
func runsMail(sts *appsv1.StatefulSet) bool {
	for i := range sts.Spec.Template.Spec.Containers {
		if c := &sts.Spec.Template.Spec.Containers[i]; c.Name == engineContainer {
			return slices.ContainsFunc(c.Ports, func(p corev1.ContainerPort) bool { return p.Name == mailPortName })
		}
	}
	return false
}

// imageRefusal is why the engine image a Company asks for is not run.
type imageRefusal struct {
	reason, message string
}

// engineImage is the image a Company's data pods should run: the class's,
// with the tag replaced by spec.runtime.version when the class allows it.
// It refuses an override the class does not allow, and a version older than
// floor, the newest the company's data was run ready on (versionFloor), since
// the engine migrates its data forward only.
func engineImage(c *crewletaiv1alpha1.Company, class *crewletaiv1alpha1.EngineClass, floor string) (string, *imageRefusal) {
	image := class.Spec.Engine.Image
	if version := c.Spec.Runtime.Version; version != "" {
		if a := class.Spec.Engine.AllowVersionOverride; a == nil || !*a {
			return "", &imageRefusal{
				reason: crewletaiv1alpha1.ReasonVersionOverrideNotAllowed,
				message: fmt.Sprintf("spec.runtime.version is %s, and EngineClass %s does not set engine.allowVersionOverride: "+
					"remove spec.runtime.version, or allow the override on the class.", version, class.Name),
			}
		}
		image = withTag(image, version)
	}

	if floor == "" {
		return image, nil
	}
	want, ran := render.ParseVersion(render.ImageTag(image)), render.ParseVersion(floor)
	if want == nil || ran == nil {
		// A tag that is no version (latest, a branch) cannot be ordered;
		// whoever names one has taken the ordering on themselves.
		return image, nil
	}
	if want.LessThan(ran) {
		return "", &imageRefusal{
			reason: crewletaiv1alpha1.ReasonDowngradeRefused,
			message: fmt.Sprintf("The engine image %s is older than %s, which the company's data was last run on: the engine migrates its "+
				"data forward only. Run %s or later; to go back, restore the data volume from a backup taken before %s first ran on it.",
				image, floor, floor, floor),
		}
	}
	return image, nil
}

// EngineVersionAnnotation is set on each data volume claim to the newest
// engine version its data pod ran ready on. It is the downgrade floor that
// survives with the data: status.engine.version holds the same, but a status
// is lost when a Company is created again over Retained volumes, or restored
// from a backup that drops it (Velero does not restore a custom resource's
// status by default), and a version older than the one that migrated the data
// would then be run against it.
const EngineVersionAnnotation = "crewlet.ai/engine-version"

// versionFloor is the newest of status.engine.version and the claims'
// EngineVersionAnnotation, by semantic version; values that are not one are
// ignored, as engineImage ignores them.
func versionFloor(c *crewletaiv1alpha1.Company, claims []corev1.PersistentVolumeClaim) string {
	floor := c.Status.Engine.Version
	newest := render.ParseVersion(floor)
	for i := range claims {
		v := claims[i].Annotations[EngineVersionAnnotation]
		if parsed := render.ParseVersion(v); parsed != nil && (newest == nil || newest.LessThan(parsed)) {
			floor, newest = v, parsed
		}
	}
	return floor
}

// recordVersionOnClaims sets EngineVersionAnnotation on every data volume
// claim to status.engine.version, once that is newer than what the claim
// says: only a version the pods ran ready on is recorded, as in the status.
func (r *CompanyReconciler) recordVersionOnClaims(
	ctx context.Context, c *crewletaiv1alpha1.Company, claims []corev1.PersistentVolumeClaim,
) error {
	// A tag that is no version cannot be ordered (see engineImage), so it
	// sets no floor.
	recorded := render.ParseVersion(c.Status.Engine.Version)
	if recorded == nil {
		return nil
	}
	for i := range claims {
		claim := &claims[i]
		if on := render.ParseVersion(claim.Annotations[EngineVersionAnnotation]); on != nil && !on.LessThan(recorded) {
			continue
		}
		base := claim.DeepCopy()
		if claim.Annotations == nil {
			claim.Annotations = map[string]string{}
		}
		claim.Annotations[EngineVersionAnnotation] = c.Status.Engine.Version
		if err := r.Patch(ctx, claim, client.MergeFrom(base), client.FieldOwner(FieldOwner)); err != nil {
			return fmt.Errorf("recording the engine version on PersistentVolumeClaim %s/%s: %w", claim.Namespace, claim.Name, err)
		}
	}
	return nil
}

// withTag replaces the tag of an image reference by tag. The API server has
// refused allowVersionOverride on an image pinned by digest.
func withTag(image, tag string) string {
	slash := strings.LastIndex(image, "/")
	if colon := strings.LastIndex(image, ":"); colon > slash {
		image = image[:colon]
	}
	return image + ":" + tag
}

// rollout is what a data StatefulSet's status says about its pods.
type rollout struct {
	ready   bool
	message string
}

// rolloutOf reads a StatefulSet's status: ready when the controller has seen
// the current spec, every replica runs the current template and is ready,
// and no pod of an older template is left.
func rolloutOf(sts *appsv1ac.StatefulSetApplyConfiguration) rollout {
	want := *sts.Spec.Replicas
	status := sts.Status
	if status == nil {
		status = appsv1ac.StatefulSetStatus()
	}
	replicas, ready, updated := value(status.Replicas), value(status.ReadyReplicas), value(status.UpdatedReplicas)
	switch {
	case value(status.ObservedGeneration) < value(sts.Generation):
		return rollout{message: "The StatefulSet controller has not yet seen the current data StatefulSet."}
	case replicas != want || ready < want || updated < want || value(status.CurrentRevision) != value(status.UpdateRevision):
		return rollout{message: fmt.Sprintf("%d of %d data pods are ready and run the current template.", min(ready, updated), want)}
	default:
		return rollout{ready: true, message: fmt.Sprintf("%d of %d data pods are ready.", ready, want)}
	}
}

// value is what an optional field of a status holds; unset is the zero
// value, which the API server omits.
func value[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// recordRollout sets the Company's status.topology.data and, once every data
// pod runs the template and is ready, status.engine.
func recordRollout(c *crewletaiv1alpha1.Company, sts *appsv1ac.StatefulSetApplyConfiguration, done bool) {
	if s := sts.Status; s != nil {
		c.Status.Topology.Data = crewletaiv1alpha1.DataTopologyStatus{
			Replicas:        new(value(s.Replicas)),
			ReadyReplicas:   new(value(s.ReadyReplicas)),
			UpdatedReplicas: new(value(s.UpdatedReplicas)),
		}
	}
	if !done || *sts.Spec.Replicas == 0 {
		return
	}
	image := *sts.Spec.Template.Spec.Containers[0].Image
	c.Status.Engine = crewletaiv1alpha1.EngineStatus{Image: image, Version: render.ImageTag(image)}
}

// recordDataStatus records the data StatefulSet's pods in
// status.topology.data as they are, for a reconcile that holds them back and
// so writes nothing that would answer with them: the seat pools' report reads
// whether a data pod is ready from there. No StatefulSet is no pod.
func recordDataStatus(c *crewletaiv1alpha1.Company, sts *appsv1.StatefulSet) {
	var s appsv1.StatefulSetStatus
	if sts != nil {
		s = sts.Status
	}
	c.Status.Topology.Data = crewletaiv1alpha1.DataTopologyStatus{
		Replicas: new(s.Replicas), ReadyReplicas: new(s.ReadyReplicas), UpdatedReplicas: new(s.UpdatedReplicas),
	}
}

// runtimeCondition is a RuntimeReady condition.
func runtimeCondition(status metav1.ConditionStatus, reason, message string) metav1.Condition {
	return metav1.Condition{Type: crewletaiv1alpha1.ConditionRuntimeReady, Status: status, Reason: reason, Message: message}
}
