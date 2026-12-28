package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
)

// DefaultEngineClassAnnotation marks the EngineClass a Company that names no
// class uses. Exactly one class should carry it with the value "true"; with
// none or several, a Company without spec.engineClassName is not accepted.
const DefaultEngineClassAnnotation = "crewlet.ai/is-default-class"

// EngineSettings is the engine image a class runs, and the settings it runs
// with that this API has no field for.
// +kubebuilder:validation:XValidation:rule="!has(self.allowVersionOverride) || !self.allowVersionOverride || !self.image.contains('@')",message="allowVersionOverride needs an image by tag: a Company's spec.runtime.version replaces the tag, and an image pinned by digest has none"
type EngineSettings struct {
	// image is the Crewlet engine image, by tag or by digest, for example
	// registry.example.com/crewlet:v1.2.3. There is no default: the platform
	// decides which build its tenants run. A Company's spec.runtime.version
	// replaces the tag, so an image pinned by digest cannot be combined with
	// allowVersionOverride.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	Image string `json:"image,omitempty"`

	// imagePullPolicy is the pull policy of the engine container. Unset
	// takes the Kubernetes default for the image reference.
	// +optional
	// +kubebuilder:validation:Enum=Always;IfNotPresent;Never
	ImagePullPolicy corev1.PullPolicy `json:"imagePullPolicy,omitempty"`

	// imagePullSecrets name Secrets in each Company's namespace that pull
	// the image. They are referenced, not copied: the platform puts them
	// into the tenant namespaces it creates.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=8
	ImagePullSecrets []LocalObjectReference `json:"imagePullSecrets,omitempty"`

	// allowVersionOverride lets a Company of this class choose its own engine
	// version with spec.runtime.version. Off by default: the platform
	// usually decides which version a class's tenants run.
	// +optional
	AllowVersionOverride *bool `json:"allowVersionOverride,omitempty"`

	// preflight is whether a Company's data pods move to another engine
	// image only once that image has accepted their configuration. Under
	// Required the operator first runs the new image as a Job that runs
	// crewlet validate on the pods' crewlet.yaml and the company document
	// the engine runs, reaching nothing; until it passes the pods keep the
	// image they run and RuntimeReady says why. A newer engine that would
	// refuse the configuration at boot is so stopped before any pod is
	// replaced. A Company's first start has no running image and is not
	// held. Off by default. A change of settings, below, and spec.email set or
	// unset are judged in the same way whatever this says.
	// +optional
	// +default="Disabled"
	Preflight PreflightMode `json:"preflight,omitempty"`

	// settings are settings of the engine's own file, crewlet.yaml, that this
	// API has no field for: each by the path Crewlet gives it, such as
	// logging.level, with its value. Every engine pod of the class's companies
	// runs with them, but for those under api., which are the data pods' alone.
	// docs/reference/engine-settings.md lists the names, and says where every
	// other setting of that file is given.
	//
	// The operator does not judge a value; the engine does. When a class's
	// settings change, or a Company comes to a class with others, the engine
	// image first runs as preflight describes, whatever preflight says, and
	// until it has accepted the crewlet.yaml they make, the Company's pods keep
	// what they run and RuntimeReady says why. A Company's first start is not
	// held. The engine reads the file only at start, so a change restarts the
	// pods.
	//
	// A value may not hold a ${NAME} reference, which Crewlet would expand from
	// each pod's environment at every start: the class is then not accepted,
	// and its companies' pods are held (ReferenceNotAllowed).
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=64
	Settings []EngineSetting `json:"settings,omitempty"`
}

// EngineSetting is one setting of the engine's crewlet.yaml, and its value.
type EngineSetting struct {
	// name is the setting's path in crewlet.yaml, as Crewlet spells it.
	// +required
	Name EngineSettingName `json:"name,omitempty"`

	// value is the setting's value: a string, a number or a boolean, kept as
	// written.
	// +required
	Value *EngineConfigValue `json:"value,omitempty"`
}

// EngineSettingName is the path of a setting that spec.engine.settings may
// give: one that is the platform's to choose and that every engine pod of a
// company may hold alike. A setting that the operator writes itself, that
// another field gives, that takes a procedure to change on a company that
// runs, or that a company's administrator sets for all of its pods at once is
// not among them (ADR-0020).
// +kubebuilder:validation:Enum=api.auth.audit.changes;api.auth.audit.sessions;api.auth.limits.issuer_second_factor;artifacts.limits.artifacts;artifacts.limits.company_bytes;artifacts.limits.data_bytes;artifacts.limits.data_store_bytes;artifacts.limits.pending_bytes;artifacts.render.browser_url;logging.level;store.busy_timeout_seconds;store.max_open_conns;stream.debug;stream.tracker_retention.backup_floor;stream.tracker_retention.backup_max_age;stream.tracker_retention.min_age;stream.tracker_retention.rejoin_window;stream.tracker_retention.snapshot_interval
type EngineSettingName string

// PreflightMode is whether an engine image is validated before a Company's
// data pods move to it.
// +kubebuilder:validation:Enum=Required;Disabled
type PreflightMode string

// The preflight modes.
const (
	// PreflightRequired runs the new image's crewlet validate before any
	// data pod moves to it.
	PreflightRequired PreflightMode = "Required"
	// PreflightDisabled moves the data pods to a new image at once.
	PreflightDisabled PreflightMode = "Disabled"
)

// DataStorage is the volume each data pod keeps the company's estate on.
type DataStorage struct {
	// storageClassName is the StorageClass of the data volumes. Unset uses
	// the cluster's default class.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	StorageClassName string `json:"storageClassName,omitempty"`

	// size is the capacity requested for each data volume. It holds the
	// store, the event stream and the store's cache. There is no default: how
	// much a tenant may keep is a platform decision.
	//
	// Three quarters of it is the engine's event stream, Crewlet's
	// stream.store_max_bytes: the stream reserves what a node keeps there up
	// front, and a fresh node refuses to boot on a share that cannot hold it
	// (Crewlet's engine.BrokerFloor, and its deployment guide's "minimum room
	// for a fresh node"). Its fourteen state logs' ceilings at their smallest
	// (Gitlet's code log and the agents' email log among them, which a node
	// reserves whether or not the company hosts code or has email) come to
	// 8455716864 bytes, so a volume must be
	// at least 11Gi, whose share of 8.25Gi holds them. With objects.backend
	// NATS, the default, the object store's bucket reserves a quarter of the
	// share beside them, 11274289151 bytes in all, so such a class must give
	// at least 14Gi, whose share is 10.5Gi. A seat's executor sessions, with the
	// saves they replaced, reach up to twice
	// Crewlet's max_bytes_per_seat, 128 MiB at its default, so twenty seats
	// fill that bucket alone, and every upload is refused from then on: put
	// such a company's objects on S3. That is the least that boots: the
	// mailboxes and coordination buckets grow into what is left, so give a
	// company that runs for long more. The stream's ceiling is 64Ti
	// (config.StoreMaxBytesCeiling, a guard against a unit mistake), so a
	// volume larger than about 85Ti gives the stream 64Ti and the rest to the
	// store and its snapshots.
	//
	// The floors are the volume's size, not the free space its filesystem
	// reports once it is made. The operator states the stream's share,
	// three quarters of the size the claim asks for (or, grown, was given),
	// as the broker's limit, so neither nats-server nor the engine sizes it
	// from the disk, as both do where the limit is unset; and no engine pod
	// the operator runs builds a code cache, the one other step of a boot
	// that can refuse for want of free space, which only a node with the git
	// role serving the company's code builds. So 14Gi's share of 10.5 GiB
	// holds the 11274289151 bytes a fresh node reserves with one byte to
	// spare, and 11Gi's of 8.25 GiB the 8455716864 of its logs with 384 MiB,
	// whatever filesystem the volume is made with. The disk still has to
	// hold that limit beside the node's own files, its store and the
	// store's snapshots: by mke2fs's default layout an ext4 filesystem
	// leaves about 13.7 GiB of 14Gi free made with -m0, as Kubernetes makes
	// it, and about 13.0 GiB with mke2fs's default 5% reserve for root, and
	// of 11Gi about 10.7 GiB and 10.2 GiB (computed from that layout, not
	// measured), so about 1.9 to 3.2 GiB beyond the stream's limit is
	// theirs. Backups, a donor's snapshot and the retention alarm read the
	// free space as they run, and refuse only their own work, never a boot.
	//
	// It applies to the data volumes of companies created after it is set.
	// An existing company's volumes keep the size they were created with:
	// they are claimed through the StatefulSet's volume claim templates,
	// which Kubernetes does not let change, and growing a volume is a
	// decision about one company's storage class and data, not the class's.
	// Its owner expands the company's claim instead, and once the expansion
	// lands the operator sizes the stream from what the claim then has.
	//
	// A class stored below the floor, under an older one, keeps its size,
	// and every Company created under it gets a volume no fresh node boots
	// on, so raise it. Until it is raised the API refuses any change to the
	// class's spec, or, with objects.backend S3, a change of its size that
	// leaves it below the floor.
	// +required
	// +kubebuilder:validation:XValidation:rule="!quantity(string(self)).isLessThan(quantity('11Gi'))",message="size must be at least 11Gi: three quarters of the volume is the engine's event stream, and a fresh node of Crewlet reserves at least 8455716864 bytes of it for its state logs"
	Size *resource.Quantity `json:"size,omitempty"`
}

// DataPodSettings sizes the pods that hold a company's estate. In v1alpha1 a
// company runs exactly one data pod, which also serves the API, runs the
// background workers and runs every seat placed in the pool data.
type DataPodSettings struct {
	// allowedReplicas is the set of data-pod counts a Company of this class
	// may choose in spec.topology.data.replicas. v1alpha1 runs exactly one
	// data pod, so the only value admitted is 1; 3 and 5, a highly available
	// estate, are added when the operator can run them.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=1
	// +kubebuilder:validation:items:Enum=1
	// +default=[1]
	AllowedReplicas []int32 `json:"allowedReplicas,omitempty"`

	// maxConcurrentTurns is how many turn segments a data pod runs at once in
	// the engine: Crewlet's node.max_concurrent. Unset takes the engine's
	// default, 32. What a segment is, and what an executor run is not, is as
	// seatPools.defaults.maxConcurrentTurns says of a seat pod. A change
	// restarts each company's data pod.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxConcurrentTurns int32 `json:"maxConcurrentTurns,omitempty"`

	// resources are the compute resources of the engine container. Its
	// memory holds the engine, the harness processes its providers run in its
	// process (each provider's maxConcurrent of them, 120 to 630 MiB each),
	// the Direct executor runs of the seats it holds, each one harness and the
	// tools it starts, the stopped processes
	// of each Direct run parked on a person's question, which keep their
	// memory until the run resumes or its pause TTL expires, and, one at a
	// time, the export of a Direct OpenCode run's session Crewlet saves or
	// packs, up to about ten times the session at its peak; a save waits
	// while the container lacks the room. A run that takes the container
	// past its limit can take the engine with it. Crewlet keeps a line of the
	// container's memory for its Direct runs, and one of 3,048 MiB for the
	// processes that rebuild its sessions' stores, out of its own memory
	// limit, and does not start where the container cannot hold one run
	// beside its own lines. It starts a run only where the container has the
	// memory and the CPU for it beside those already there, by what the
	// agent's last runs used, and has the others wait: so these resources, not
	// a number of runs, say how much the pod takes on (Crewlet's deployment
	// guide, "How many runs a node takes").
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// storage is the data volume each data pod gets.
	// +required
	Storage DataStorage `json:"storage,omitzero"`

	// startupSeconds is how long a data pod's engine may take, from its
	// start, to answer /health 200: the time it takes to recover what it holds
	// on its volume (the store, the event stream, the replicated estate) and
	// bring its broker up. Crewlet waits that recovery out rather than
	// bounding it, because it grows with the data, so the startup probe is
	// what bounds it: it allows at least this long from the container's
	// start, and less than ten seconds more. A boot that runs past it is
	// restarted and begins its recovery again, so err long: a window that is
	// too long costs nothing on a healthy boot, only the time to restart one
	// that hung.
	//
	// It is at least every bound Crewlet puts on a data pod's boot, laid end
	// to end, which a window may not cut short: 1843 seconds, or 1983 with
	// objects.backend S3, whose bucket every boot probes. A value an older
	// floor admitted, which the API server keeps until the field is written
	// again, gives way to those bounds. They are its waits
	// for its own broker and store (provisioning the event stream, the
	// coordination buckets, the object store and the state logs, two minutes
	// a window on the broker of one member a data pod runs, and the requests
	// around them), never for a peer or a seat pod. One of them grows with
	// what the node holds and is left to the recovery's share, as the
	// recovery is: the claim of each batch of a seat pod's events the node
	// kept and could not settle, 15 s a batch. And a read of a state log's
	// state is counted at the 30 s Crewlet asks it for while the broker
	// answers none, past which it gives the read up, and a read of a record
	// at those 30 s and the time its reply takes to be built and read, at
	// most 11 s for the largest record a log holds, so no broker that never
	// answers holds a boot past the window. Unset derives it from
	// the data volume: that floor plus six seconds per GiB of the volume.
	// That is four times the second and a half per GiB Crewlet measured
	// recovering after a crash on a fast local disk, for volumes that are
	// network-attached; set this for disks slower than that. Nothing the
	// company configures counts: the engine answers /health once it has
	// recovered, and only then reads the company's secrets, starts its tool
	// servers and restores its harnesses' logins.
	// Changing it changes the data pods' template, which restarts them.
	// +optional
	// +kubebuilder:validation:Minimum=1843
	// +kubebuilder:validation:Maximum=86400
	StartupSeconds int32 `json:"startupSeconds,omitempty"`

	// terminationGracePeriodSeconds is how long a data pod may take to stop.
	// The engine finishes the turn segments it runs in its own process
	// before it exits (a seat's launch, the collection of its run, the
	// review) and puts no bound on that itself; after
	// them, on a pod that runs seats, as a data pod does, its own stop can
	// take about 141 s more, its sandbox coordinator's records among it, so
	// Crewlet asks for a pod's longest segment plus 150 s, plus its preStop
	// sleep, which Kubernetes counts inside the grace. So the default is 455
	// seconds: a long segment of five minutes, those 150 s and the data
	// pod's 5 s preStop sleep, rather than the Kubernetes default of thirty
	// seconds, which covers none of it. Beside its wait for turns the drain
	// saves the session of each Direct run whose session moved, for at most
	// 30 s, which the segment holds wherever it is 30 s or more. A seat's
	// executor run is not waited for: a Direct one on the pod is a process
	// of it and ends with it, its box with the pod's sandboxes volume, and
	// Crewlet carries its round on in a fresh run once the pod is back,
	// continuing its newest save where one landed.
	// +optional
	// +kubebuilder:validation:Minimum=30
	// +kubebuilder:validation:Maximum=3600
	// +default=455
	TerminationGracePeriodSeconds int64 `json:"terminationGracePeriodSeconds,omitempty"`

	// scratchSizeLimit caps the emptyDir a data pod keeps its /tmp and HOME
	// on: what the processes the engine runs on the pod write off its data
	// volume, the packages and files of the stdio tool servers it starts
	// (a launcher such as npx or uvx installs a server under HOME), git's
	// and their scratch files, the sockets of its tool sessions, and what a
	// seat's Direct executor run writes outside its box. Crewlet points a
	// run's temporary directories into its box but confines it to nothing
	// else, so a command that names /tmp or the engine's home outright
	// writes here. A pod that writes more is evicted, with every run and
	// turn on it and the company's API; its data volume is untouched. Unset
	// is 10Gi.
	//
	// It holds the executor sessions Crewlet keeps, too, unless a company turns
	// them off (turn_engine.conversation_session.enabled: false in its
	// spec.engineConfig): a run's session waits here, sealed, from the run's
	// collection until its upload to the object store is done, and so does
	// each save of a run's session as it works and as the pod drains, four at
	// most at once. Each is a sealed text of 48 MiB at most, and each large
	// payload it keeps apart (a PDF or an image a run read) sealed beside it,
	// 94 MiB at most together, beside the spool its scrub keeps the session in
	// as it reads it, which it gives back as the seal writes, and Crewlet
	// holds them all to one room of 481 MiB a pod, the four
	// saves and one more session at their bound. It rebuilds the SQLite
	// stores a session keeps (Antigravity CLI's, Grok Build's) here too, in
	// a room of 800 MiB a pod, so the two rooms come to 1281 MiB. A run's last
	// session that finds no room within a minute is not kept, and the turn's
	// next launch continues its newest kept one. A launch that continues a
	// session streams it from the object store into its box and spools none
	// of it here. The 10Gi default holds those rooms beside the rest with
	// plenty to spare; the 1425Mi minimum holds them beside the files of a few
	// small processes, not a tool server's packages. Neither counts the temporary database and sort
	// spill the store writes under /tmp as it copies itself for a snapshot or a
	// backup, which grow with the store: give a class whose data pods hold a
	// large store room for them.
	//
	// It does not hold the live output of the harnesses the engine runs on
	// the pod: Crewlet captures each one's output into files on the data
	// volume, unlinked as the harness starts, 64 MiB of room as a call starts
	// and up to 128 MiB while it runs, and bounds them itself.
	//
	// It bounds and reserves as sandboxSizeLimit does, and the
	// ephemeral-storage limit in resources bounds the two together with the
	// container's own writes. Changing it changes the data pods' template,
	// which restarts them.
	// +optional
	// +kubebuilder:validation:XValidation:rule="!quantity(string(self)).isLessThan(quantity('1425Mi'))",message="scratchSizeLimit must be at least 1425Mi: the executor sessions the engine keeps and saves wait there for their upload, and the session stores they keep are rebuilt there, in rooms of 1281 MiB, beside the files of the processes it runs on the pod, its stdio tool servers among them, and the pod is evicted when they write more"
	ScratchSizeLimit *resource.Quantity `json:"scratchSizeLimit,omitempty"`

	// sandboxSizeLimit caps the emptyDir a data pod keeps its sandboxes in,
	// at /var/lib/crewlet-sandboxes: the boxes Crewlet makes on the pod
	// itself for the executor runs it places there (its direct cell, under
	// Crewlet's providers.sandbox.local.state_dir): one for each run of an
	// agent seat of the pod, up to the Seat's maxConcurrentRuns (two unless
	// set, and no fixed number for a Seat whose concurrency is Auto and that
	// sets none), and one for each run parked on a person's question, which frees
	// its place for the seat's next run and keeps its box, its processes
	// stopped, until it resumes or its pause TTL expires (the Seat's
	// pauseTTLSeconds, else the Company's spec.sandbox.defaultPauseTTLSeconds,
	// 1800 seconds unless set; 0 removes the box at once). A box holds the
	// run's checkout, its harness's home and temporary files, whatever the
	// run installs and builds, and an OpenCode save's staging, the session's
	// export and its gzip, one at a time. A pod whose boxes write more is
	// evicted, with every run and turn on it; its data volume is untouched.
	// Unset is 20Gi. It bounds the boxes alone: what a run writes outside its
	// box counts against scratchSizeLimit, or, under /var/lib/crewlet,
	// against the data volume.
	//
	// A box is removed when its run ends, or kept, stopped, for its
	// conversation's next turn (Crewlet's kept boxes), within a budget the
	// operator renders as Crewlet's
	// providers.sandbox.local.kept_boxes_max_bytes: this limit less 5 GiB, the
	// largest box Crewlet measured rounded up, for each run the pod's seats
	// may hold at once, their maxConcurrentRuns together as if every seat of
	// the data pods ran on one. Crewlet holds every node to one budget, so it
	// is the least of the company's engine pods that run a seat, this one's
	// and seatPools.defaults.sandboxSizeLimit's; at most 16 TiB, and 0,
	// keeping no box, below 5 GiB or where one of those pods runs a Seat held
	// to no number of runs, which no limit is sure to hold. With both limits
	// unset and every seat on the data pods, one seat keeps 10 GiB and two
	// keep none. The engine reads
	// the node's disk, not this limit, so the budget is what keeps its kept
	// boxes from evicting the pod; a run parked on a question shares it.
	//
	// It bounds the boxes and reserves nothing: the scheduler places the
	// pod by the ephemeral-storage request in resources, and an
	// ephemeral-storage limit there bounds the container's own writes and
	// every emptyDir of the pod together, so give it room for this one.
	// Changing it changes the data pods' template, which restarts them.
	// +optional
	// +kubebuilder:validation:XValidation:rule="!quantity(string(self)).isLessThan(quantity('1Gi'))",message="sandboxSizeLimit must be at least 1Gi: a box holds a checkout of the seat's repository and its harness's home, and the pod is evicted when its boxes write more"
	SandboxSizeLimit *resource.Quantity `json:"sandboxSizeLimit,omitempty"`
}

// SeatPoolPolicy is whether a class's companies may run seats on pods of
// their own, outside the data pods.
// +kubebuilder:validation:Enum=Forbidden;Allowed
type SeatPoolPolicy string

// The seat pool policies.
const (
	// SeatPoolsForbidden runs every seat on the data pods. A Company of the
	// class may declare no spec.topology.seatPools.
	SeatPoolsForbidden SeatPoolPolicy = "Forbidden"
	// SeatPoolsAllowed lets a Company declare seat pools, and opens the
	// leaf listener its seat pods join the company's event stream through
	// on every data pod of the class, from the data pod's first start, so
	// that a company adding its first pool restarts nothing.
	SeatPoolsAllowed SeatPoolPolicy = "Allowed"
)

// SeatPoolDefaults sizes the pods of a seat pool that does not size its own,
// and the compute of every seat pod, which the class alone sets: a
// Company's pools choose how many pods they run, within maxPods, and the
// class what each of them may take, as it does for the data pods.
// +kubebuilder:validation:MinProperties=1
type SeatPoolDefaults struct {
	// maxConcurrentTurns is how many turn segments one seat pod runs at once
	// in the engine (the launch of a seat's executor, the collection of its
	// run and the review): Crewlet's
	// node.max_concurrent. Unset takes the engine's default, 32. A seat runs
	// one turn at a time, so a pod never runs more at once than it holds
	// seats; and an executor run is not a segment, as its turn gives the
	// place back while the run works. How many Direct ones a pod runs is
	// what its resources have room for.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxConcurrentTurns int32 `json:"maxConcurrentTurns,omitempty"`

	// resources are the compute resources of every seat pod's engine
	// container, sized as data.resources says of a data pod's: the engine,
	// its providers' harness processes, the Direct executor runs of the seats
	// it holds, as many as fit, the stopped processes of each Direct run
	// parked on a person's question, and, one at a time, the export of a
	// Direct OpenCode run's session Crewlet saves or packs, up to about ten
	// times the session at its peak; a save waits while the container lacks
	// the room. Unset sets none, and each pod then takes on as many Direct
	// runs as its whole machine has room for, whatever else runs there.
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// terminationGracePeriodSeconds is how long a seat pod may take to stop.
	// A seat pod finishes the turn segments it runs in its own process
	// before it exits, with no bound of its own, and its own stop can take
	// about 145 s after them, so unset is 450 seconds: a long segment of five
	// minutes and the 150 s Crewlet asks for beside it on a pod that runs
	// seats, as for a data pod less its 5 s preStop sleep, which a seat pod
	// has none of, rather than the Kubernetes default of thirty seconds.
	// Beside its wait for turns the drain saves the session of each Direct
	// run whose session moved, for at most 30 s, which the segment holds
	// wherever it is 30 s or more. A seat's executor run is not waited for:
	// a Direct one on the pod ends with it, its box with the pod's sandboxes
	// volume, and Crewlet carries its round on in a fresh run, continuing its
	// newest save where one landed.
	// +optional
	// +kubebuilder:validation:Minimum=30
	// +kubebuilder:validation:Maximum=3600
	TerminationGracePeriodSeconds int64 `json:"terminationGracePeriodSeconds,omitempty"`

	// scratchSizeLimit caps the emptyDir a seat pod keeps its scratch store in,
	// and its /tmp and HOME: a store the engine deletes at every start, its
	// native library (about 20 MB, extracted at every start), and what the
	// processes it runs write outside a box, as data.scratchSizeLimit says of a
	// data pod, the stdio tool servers' packages and files and what a seat's
	// Direct executor run writes to /tmp or the engine's home outright among
	// them; and the executor sessions Crewlet keeps and saves of the pod's
	// runs while each is uploaded, and the session stores it rebuilds, held to
	// rooms of 1281 MiB a pod, as data.scratchSizeLimit says; and the copy the
	// engine keeps of its own log to answer from, 64 MiB at most. The 1425Mi
	// minimum holds the library, those rooms and the log beside a small scratch
	// store and the files of a few small processes, not a tool server's packages.
	// A pod that writes more is evicted, with every run and turn on it. Unset
	// is 10Gi.
	//
	// It does not count the live output of the harnesses the engine runs on
	// the pod, which the volume holds beside what it counts: Crewlet captures
	// each one's output into files there and unlinks them as the harness
	// starts, 64 MiB of room as a call starts and up to 128 MiB while it runs,
	// for each of a provider's maxConcurrent processes, and the kubelet,
	// which measures the volume by the files it finds, counts none of it.
	// Crewlet bounds them itself; give the node's disk room for them above
	// the limit.
	// +optional
	// +kubebuilder:validation:XValidation:rule="!quantity(string(self)).isLessThan(quantity('1425Mi'))",message="scratchSizeLimit must be at least 1425Mi: the engine extracts its native library of about 20 MB there at every start, and the executor sessions it keeps and saves wait there for their upload, and the session stores they keep are rebuilt there, in rooms of 1281 MiB, beside its scratch store, 64 MiB of its log and the files of the processes it runs"
	ScratchSizeLimit *resource.Quantity `json:"scratchSizeLimit,omitempty"`

	// sandboxSizeLimit caps the emptyDir every seat pod keeps its sandboxes
	// in, at /var/lib/crewlet-sandboxes, apart from its scratch volume: the
	// boxes Crewlet makes on the pod itself for the executor runs it places
	// there, as data.sandboxSizeLimit says of a data pod: one for each run of
	// a seat the pod holds, up to its maxConcurrentRuns, and one for each run
	// parked on a person's question. A box holds an OpenCode save's staging
	// too, the session's export and its gzip, one at a time. A pod whose
	// boxes write more is evicted, with every run and turn on it. Unset is
	// 20Gi. It bounds the boxes alone: what a run writes outside its box
	// counts against scratchSizeLimit. The boxes Crewlet keeps for their
	// conversations' next turns are held to it as data.sandboxSizeLimit says:
	// this limit less 5 GiB for each run a seat pod's seats may hold at once,
	// all of a Shared pool's seats counted on each of its pods and a PerSeat
	// pod's own seat on it, is a candidate for the company's one budget.
	// +optional
	// +kubebuilder:validation:XValidation:rule="!quantity(string(self)).isLessThan(quantity('1Gi'))",message="sandboxSizeLimit must be at least 1Gi: a box holds a checkout of the seat's repository and its harness's home, and the pod is evicted when its boxes write more"
	SandboxSizeLimit *resource.Quantity `json:"sandboxSizeLimit,omitempty"`
}

// SeatPoolSettings is whether, and how far, a class's companies may run seats
// on stateless pods of their own (a Company's spec.topology.seatPools). A seat
// pod holds no data: it joins the company's event stream as a NATS leaf of the
// data pods, keeps a scratch store it deletes at every start, and runs the
// seats placed in its pool.
// +kubebuilder:validation:XValidation:rule="(has(self.policy) && self.policy == 'Allowed') || (!has(self.allowPerSeat) && !has(self.maxPods) && !has(self.defaults))",message="allowPerSeat, maxPods and defaults apply to policy Allowed only"
// +kubebuilder:validation:XValidation:rule="!has(self.policy) || self.policy != 'Allowed' || has(self.maxPods)",message="a class that allows seat pools caps them: set maxPods, the most seat pods one company may run"
// +kubebuilder:validation:XValidation:rule="!has(self.runtimeClassName) || (has(self.policy) && self.policy == 'Allowed')",message="runtimeClassName applies to policy Allowed only: a class that runs no seat pods has none to run under it"
// +kubebuilder:validation:MinProperties=1
type SeatPoolSettings struct {
	// policy is whether the class's companies may declare seat pools.
	// Changing it restarts every data pod of the class, which opens or
	// closes the leaf listener.
	// +optional
	// +default="Forbidden"
	Policy SeatPoolPolicy `json:"policy,omitempty"`

	// allowPerSeat lets a Company declare a PerSeat pool, which runs one
	// pod (or two, a warm standby) for each seat placed in it. Each costs a
	// pod, and every pod's work grows with the number of seats of the
	// company, so it is off by default and meant for the few seats that
	// need a pod to themselves. It isolates a seat's compute and its
	// failures, not its credentials: every pod of a company can read the
	// company's whole secret store.
	// +optional
	AllowPerSeat *bool `json:"allowPerSeat,omitempty"`

	// maxPods is the most seat pods a Company of the class may run, all of
	// its pools together: each Shared pool's replicas, and each PerSeat
	// pool's replicas for every seat placed in it. The data pods are not
	// counted. Required with policy Allowed: a class's companies size their
	// own pools, and only this bounds how many seat pods a company of the
	// class runs.
	// +optional
	// +kubebuilder:validation:Minimum=1
	MaxPods int32 `json:"maxPods,omitempty"`

	// defaults size the pods of a pool that does not size its own.
	// +optional
	Defaults SeatPoolDefaults `json:"defaults,omitzero"`

	// runtimeClassName is the RuntimeClass the seat pods run with, in place
	// of podTemplate.spec.runtimeClassName, which the data pods keep: a
	// sandboxed runtime such as gVisor for the pods that run the seats'
	// executor boxes, the tenant's code, while the data pods, which hold
	// the company's stream and serve its API, run on the node's own. The
	// operator only names it: the RuntimeClass, and its runtime on the
	// nodes the class schedules onto, are the platform's. Seats not placed
	// in a pool run on the data pods, under their runtime.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="self.matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?([.][a-z0-9]([-a-z0-9]*[a-z0-9])?)*$')",message="runtimeClassName must be a RuntimeClass's name: lowercase letters, digits, '-' and '.'"
	RuntimeClassName string `json:"runtimeClassName,omitempty"`
}

// StreamMode is where a company's event stream runs.
// +kubebuilder:validation:Enum=Embedded
type StreamMode string

// The stream modes.
const (
	// StreamModeEmbedded runs NATS JetStream inside the engine process, with
	// its data on the data volume. An external NATS cluster is not offered in
	// v1alpha1.
	StreamModeEmbedded StreamMode = "Embedded"
)

// StreamSettings is how a company's event stream runs.
// +kubebuilder:validation:MinProperties=1
type StreamSettings struct {
	// mode is where the stream runs. Embedded is the only mode in v1alpha1.
	// +optional
	// +default="Embedded"
	Mode StreamMode `json:"mode,omitempty"`
}

// ObjectBackend is where a company's files are kept. It maps onto Crewlet's
// store.objects.backend (NATS is `nats`, S3 is `s3`).
// +kubebuilder:validation:Enum=NATS;S3
type ObjectBackend string

// The object backends.
const (
	// ObjectBackendNATS keeps files in a bucket on the company's own event
	// stream, on the data volume.
	ObjectBackendNATS ObjectBackend = "NATS"
	// ObjectBackendS3 keeps files in an S3-compatible bucket.
	ObjectBackendS3 ObjectBackend = "S3"
)

// S3BucketSettings is an S3-compatible bucket: the one a class's companies keep
// their files in (spec.objects.s3, Crewlet's store.objects.s3), or the one their
// data pods copy their backups to (spec.engineBackup.offsite.s3, Crewlet's
// backup.offsite.s3). Each field maps onto the same-named field of either.
//
// The bucket's credentials are each Company's own (its
// spec.objects.credentialsSecretRef or spec.engineBackup.credentialsSecretRef),
// not the class's: whatever reaches a company's engine pod is readable by code
// the tenant runs there (a stdio MCP server, a harness), so a key the class
// shared would let every tenant read and write every other tenant's files.
//
// Crewlet reaches the files' bucket when it starts (a HeadBucket request, on the
// data pods and the seat pods alike), and refuses to start when it cannot. The
// backups' it reaches once there is one to copy, and starts without. Some
// settings fail either request before it is sent, through the S3 client Crewlet
// is built with (the AWS SDK for Go), however the bucket is set up, so the API
// refuses them where they are written rather than every pod crash-looping on
// them, or no backup leaving any: each rule below names one.
// +kubebuilder:validation:XValidation:rule="!has(self.region) || (has(self.pathStyle) && self.pathStyle) || !self.region.contains('.')",message="region may not hold a '.' unless pathStyle is true: Crewlet's S3 client names the bucket's host after the region, and refuses at start a region holding a '.' wherever it addresses the bucket by host name; name the region without one, such as eu-central-1, or set pathStyle to true"
// +kubebuilder:validation:XValidation:rule="!has(self.region) || !has(self.endpoint) || !(self.region.contains('fips-') || self.region.contains('-fips'))",message="region names a FIPS endpoint (fips- or -fips in it), which Crewlet's S3 client refuses at start beside a custom endpoint: leave the endpoint out to reach Amazon S3's FIPS endpoint for the region, or name the region without fips"
// +kubebuilder:validation:XValidation:rule="!has(self.region) || has(self.endpoint) || !(self.region.contains('fips-') || self.region.contains('-fips')) || !self.region.trim().replace('-fips-', '-').replace('fips-', \"\").replace('-fips', \"\").matches('^cn-[0-9A-Za-z_]+-[0-9]+$')",message="region names a FIPS endpoint in Amazon's China regions, which have none, and Crewlet's S3 client refuses it at start: name the region without fips, such as cn-north-1"
type S3BucketSettings struct {
	// endpoint is the S3 API's base URL. Unset is Amazon S3's own endpoint
	// for the region. Crewlet refuses at start an endpoint that names no
	// host, one with a query, and one whose host is not a name, an IPv4
	// address or an IPv6 address in brackets (with no percent-encoding in its
	// zone) followed by at most one port, and no connection is made on a
	// port outside 1 to 65535, so the API refuses each. Nor may it hold a
	// ${NAME} reference, which Crewlet would expand from each pod's
	// environment.
	//
	// It also refuses a host that is the pod's own, which Crewlet takes and
	// dials: localhost, an address of 127.0.0.0/8 or ::1 in any spelling
	// (::ffff:127.0.0.1 among them), the unspecified 0.0.0.0 or ::, and none
	// before a port (http://:9000, which Crewlet reads as this host). No pod
	// the operator runs carries a second container, so nothing listens on
	// its loopback, and no request would reach a bucket there.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && url(self).getScheme() in ['http', 'https']",message="endpoint must be an absolute http or https URL"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://([/?#]|$)')",message="endpoint names no host, so no request reaches a bucket: write the S3 API's host, such as https://minio.storage.example:9000"
	// +kubebuilder:validation:XValidation:rule="!self.lowerAscii().matches('^[^:/?#]+://([^/?#]*@)?((localhost[.]?|127[.](25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])[.](25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])[.](25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])|0[.]0[.]0[.]0|[[](((0{1,4}:){7}0{0,3}1|(0{1,4}(:0{1,4}){0,5})?::(0{1,4}:){0,5}0{0,3}1)|((0{1,4}:){7}0{1,4}|(0{1,4}(:0{1,4}){0,6})?::(0{1,4}(:0{1,4}){0,6})?)|((0{1,4}:){5}|(0{1,4}(:0{1,4}){0,4})?::(0{1,4}:){0,4})ffff:(127([.][0-9]{1,3}){3}|7f[0-9a-f]{2}:[0-9a-f]{1,4}|0[.]0[.]0[.]0|0{1,4}:0{1,4}))(%25[^]/?#]*)?[]])(:[0-9]*)?|:[0-9]*)([/?#]|$)')",message="endpoint's host may not be the pod's own: localhost, an address of 127.0.0.0/8 or ::1, the unspecified 0.0.0.0 or ::, or none before a port (http://:9000), each of which the pod dials itself at; no pod the operator runs carries a second container, so nothing listens on its loopback"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="endpoint may not hold a user name or password: a credential is named through a Secret, never written into an address"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^#]*[?][^#]')",message="endpoint may not have a query: Crewlet's S3 client refuses at start a custom endpoint with one, before it sends a request"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://') || self.matches('^[^:/?#]+://([^/?#]*@)?([[](([0-9A-Fa-f]{1,4}:){7}[0-9A-Fa-f]{1,4}|([0-9A-Fa-f]{1,4}:){1,7}:|:(:[0-9A-Fa-f]{1,4}){1,7}|::|([0-9A-Fa-f]{1,4}:)(:[0-9A-Fa-f]{1,4}){1,6}|([0-9A-Fa-f]{1,4}:){2}(:[0-9A-Fa-f]{1,4}){1,5}|([0-9A-Fa-f]{1,4}:){3}(:[0-9A-Fa-f]{1,4}){1,4}|([0-9A-Fa-f]{1,4}:){4}(:[0-9A-Fa-f]{1,4}){1,3}|([0-9A-Fa-f]{1,4}:){5}(:[0-9A-Fa-f]{1,4}){1,2}|([0-9A-Fa-f]{1,4}:){6}(:[0-9A-Fa-f]{1,4})|(([0-9A-Fa-f]{1,4}:){6}|:(:[0-9A-Fa-f]{1,4}){0,5}:|([0-9A-Fa-f]{1,4}:){5}:|([0-9A-Fa-f]{1,4}:)(:[0-9A-Fa-f]{1,4}){0,4}:|([0-9A-Fa-f]{1,4}:){2}(:[0-9A-Fa-f]{1,4}){0,3}:|([0-9A-Fa-f]{1,4}:){3}(:[0-9A-Fa-f]{1,4}){0,2}:|([0-9A-Fa-f]{1,4}:){4}(:[0-9A-Fa-f]{1,4}){0,1}:)(25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])([.](25[0-5]|2[0-4][0-9]|1[0-9][0-9]|[1-9]?[0-9])){3})(%25[^]%/?#]+)?[]]|[^/?#:[]*)(:[0-9]*)?([/?#]|$)')",message="endpoint's host must be a name, an IPv4 address or an IPv6 address in brackets, with no percent-encoding in its zone, and at most one ':' and a port may follow it: Crewlet's S3 client refuses any other at start (write http://[::1]:9000, not http://::1:9000)"
	// +kubebuilder:validation:XValidation:rule="!isURL(self) || !self.matches('^[^:/?#]+://[^/?#]*:(0+|0*([1-9][0-9]{5,}|[7-9][0-9]{4}|6[6-9][0-9]{3}|65[6-9][0-9]{2}|655[4-9][0-9]|6553[6-9]))([/?#]|$)')",message="endpoint's port must be 1 to 65535: no connection is made on another, so no request reaches a bucket; leave the port out for the scheme's own"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="endpoint may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	Endpoint string `json:"endpoint,omitempty"`

	// region is the bucket's region. Every request is signed for one, even
	// where the provider ignores it (Cloudflare R2: auto, MinIO: us-east-1).
	// Crewlet's S3 client puts it into a host name, and refuses at start a
	// region that is not one: letters, digits and '-' in labels of at most 63
	// joined by '.', none starting or ending with '-'. Crewlet trims the white
	// space around it first, and refuses one of white space alone.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	// +kubebuilder:validation:XValidation:rule="self.trim().size() > 0",message="region may not be white space alone: Crewlet signs every request for a region, and refuses to start without one"
	// +kubebuilder:validation:XValidation:rule="self.trim().size() == 0 || self.trim().matches('^[A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?([.][A-Za-z0-9]([A-Za-z0-9-]{0,61}[A-Za-z0-9])?)*$')",message="region must be letters, digits and '-', in labels of at most 63 joined by '.' and neither starting nor ending with '-', such as eu-central-1: Crewlet's S3 client puts it into a host name, and refuses any other at start, before it sends a request"
	Region string `json:"region,omitempty"`

	// bucket is the bucket's name: a general purpose bucket's. Crewlet's S3
	// client reads a name that begins with arn: as an access point's ARN, and
	// one that ends with --x-s3, --xa-s3 or --op-s3 as an S3 Express One Zone
	// directory bucket or an Outposts access point alias, each of which it
	// addresses in a way of its own and refuses at start where it cannot, so
	// the API refuses those names. Crewlet trims the white space around it,
	// and refuses one of white space alone. It may not hold a ${NAME}
	// reference, which Crewlet would expand from each pod's environment.
	// +required
	// +kubebuilder:validation:MinLength=3
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:XValidation:rule="self.trim().size() > 0",message="bucket may not be white space alone: Crewlet refuses to start without its name"
	// +kubebuilder:validation:XValidation:rule="!(self.trim().startsWith('arn:') || self.trim().endsWith('--x-s3') || self.trim().endsWith('--xa-s3') || self.trim().endsWith('--op-s3'))",message="bucket must name a general purpose bucket: Crewlet's S3 client reads a name that begins with arn: as an access point's ARN, and one that ends with --x-s3, --xa-s3 or --op-s3 as an S3 Express One Zone directory bucket or an Outposts access point alias, and refuses at start each it cannot resolve as one; name the bucket itself"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="bucket may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	Bucket string `json:"bucket,omitempty"`

	// prefix is prepended to every key as it is, so that one bucket holds many
	// companies: Crewlet's prefix of the same bucket. It is a template:
	// {{namespace}}, {{name}} and {{uid}} are replaced by the Company's
	// namespace, name and UID, and the result must differ between
	// companies, so it must contain {{uid}}, or {{namespace}} and {{name}}
	// joined by a '/' or '.', which neither can hold (with a '-' between
	// them, team-a/b-web and team-a-b/web would share keys); and it ends
	// with '/', so that no company's prefix starts another's. The default
	// keys files by namespace and name, which is also what the data volumes
	// are named by: a Company re-created under its old name after a Retain
	// deletion finds both its estate and its files again.
	//
	// Crewlet refuses to start on a prefix past 1024 characters, so the
	// template may come to at most 1024 once expanded for any Company:
	// counting each {{namespace}} as 63 characters, each {{name}} as 47 (a
	// Company's name is at most 47) and each {{uid}} as 36. The default
	// comes to at most 112. It may not hold a ${NAME} reference, which
	// Crewlet would expand from each pod's environment before it counts:
	// to another length, and to a prefix that differs between the pods of
	// one company. Nor may it make one once expanded, as ${{{name}}} does
	// for a Company named acme, whose own spec.runtime.env could then set
	// it: the rule reads {{name}} and {{namespace}} as a name that could
	// complete a reference, and {{uid}} as the '-' every UID holds, which
	// none can. Nor may it start with white space, which Crewlet trims,
	// so that every key starts with the prefix as it is written.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	// +default="{{namespace}}/{{name}}/"
	// +kubebuilder:validation:XValidation:rule="!self.replace('{{namespace}}', '').replace('{{name}}', '').replace('{{uid}}', '').contains('{' + '{')",message="prefix may use only the variables {{namespace}}, {{name}} and {{uid}}"
	// +kubebuilder:validation:XValidation:rule="self.contains('{{uid}}') || ['/', '.'].exists(sep, self.contains('{{name}}' + sep + '{{namespace}}') || self.contains('{{namespace}}' + sep + '{{name}}'))",message="prefix must contain {{uid}}, or {{namespace}} and {{name}} joined by a '/' or '.', so that companies sharing the bucket do not share keys: names and namespaces hold '-', so {{namespace}}-{{name}} is team-a-b-web for both team-a/b-web and team-a-b/web"
	// +kubebuilder:validation:XValidation:rule="self == self.trim()",message="prefix may not start with white space: Crewlet trims it, so no key would start with the prefix as written"
	// +kubebuilder:validation:XValidation:rule="self.endsWith('/')",message="prefix must end with '/', so that no company's prefix is the start of another's and a listing of one company's keys never returns another's"
	// +kubebuilder:validation:XValidation:rule="self.size() + 50 * ((self.size() - self.replace('{{namespace}}', '').size()) / 13) + 39 * ((self.size() - self.replace('{{name}}', '').size()) / 8) + 29 * ((self.size() - self.replace('{{uid}}', '').size()) / 7) <= 1024",message="prefix may come to at most 1024 characters once expanded, counting each {{namespace}} as 63, each {{name}} as 47 and each {{uid}} as 36: Crewlet refuses to start on a longer one; use fewer variables or fewer characters"
	// +kubebuilder:validation:XValidation:rule="!self.replace('{{namespace}}', 'a').replace('{{name}}', 'a').replace('{{uid}}', '-').matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="prefix may not hold a ${NAME} reference, nor make one once {{name}} or {{namespace}} is expanded: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	Prefix string `json:"prefix,omitempty"`

	// pathStyle addresses the bucket in the URL path rather than in the host
	// name; MinIO and most self-hosted gateways need it.
	// +optional
	PathStyle *bool `json:"pathStyle,omitempty"`
}

// ObjectSettings is where a class's companies keep their files.
// +kubebuilder:validation:XValidation:rule="self.backend == 'S3' ? has(self.s3) : !has(self.s3)",message="s3 is required with backend S3 and not allowed otherwise"
// +kubebuilder:validation:MinProperties=1
type ObjectSettings struct {
	// backend is where files are kept. Changing it does not move existing
	// files.
	// +optional
	// +default="NATS"
	Backend ObjectBackend `json:"backend,omitempty"`

	// s3 is the bucket, for backend S3.
	// +optional
	S3 S3BucketSettings `json:"s3,omitzero"`
}

// GatewayParentReference names a Gateway API Gateway (or one listener of it)
// that the operator attaches a company's HTTPRoute to.
type GatewayParentReference struct {
	// namespace is the Gateway's namespace. Unset is the Company's own
	// namespace.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Namespace string `json:"namespace,omitempty"`

	// name is the Gateway's name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	Name string `json:"name,omitempty"`

	// sectionName is the name of one listener of the Gateway. Unset attaches
	// to every listener that accepts the route.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	SectionName string `json:"sectionName,omitempty"`
}

// GatewayExposure attaches a company's routes to Gateways.
type GatewayExposure struct {
	// parentRefs are the Gateways the HTTPRoute attaches to.
	// +required
	// +listType=atomic
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	ParentRefs []GatewayParentReference `json:"parentRefs,omitempty"`

	// proxyNamespaces are the namespaces the pods that carry the Gateways'
	// traffic run in. Under networkPolicy Isolated they are admitted to the
	// one port of the engine the route reaches: the public listener for the
	// webhooks' route, the API port for the API's, the artifact listener for
	// the artifacts'. Unset is the namespaces
	// of parentRefs, which is right for
	// implementations that run a proxy beside each Gateway (Istio, for
	// example); implementations with a shared data plane run it elsewhere
	// (Envoy Gateway in envoy-gateway-system, for example) and need it named
	// here.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=63
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	ProxyNamespaces []string `json:"proxyNamespaces,omitempty"`
}

// IngressTLS terminates TLS on a company's Ingress.
type IngressTLS struct {
	// secretName is the TLS Secret, in the Company's namespace, the Ingress
	// presents. It is a template like the hostname: {{namespace}}, {{name}}
	// and {{uid}} are replaced. A certificate controller that issues
	// certificates from Ingress annotations creates it; set those annotations
	// under ingress.annotations.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="!self.replace('{{namespace}}', '').replace('{{name}}', '').replace('{{uid}}', '').contains('{' + '{')",message="secretName may use only the variables {{namespace}}, {{name}} and {{uid}}"
	SecretName string `json:"secretName,omitempty"`
}

// IngressExposure puts a company's routes on an Ingress.
type IngressExposure struct {
	// className is the IngressClass. Unset uses the cluster's default class.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	ClassName string `json:"className,omitempty"`

	// annotations are added to the Ingress, for the controller that serves it
	// or a certificate controller.
	// +optional
	// +kubebuilder:validation:MaxProperties=32
	Annotations map[string]string `json:"annotations,omitempty"`

	// tls terminates TLS on the Ingress. Unset serves plain HTTP, which is
	// right only behind something else that terminates TLS: vendors deliver
	// webhooks over HTTPS only.
	// +optional
	TLS IngressTLS `json:"tls,omitzero"`

	// controllerNamespaces are the namespaces the Ingress controller's pods
	// run in. Under networkPolicy Isolated they are admitted to the one port
	// of the engine the Ingress reaches (the public listener for the
	// webhooks' Ingress, the API port for the API's, the artifact listener
	// for the artifacts'), and they are required
	// there: an Ingress does not say which pods
	// serve it, and without them the policy would refuse every request the
	// Ingress forwards.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=8
	// +kubebuilder:validation:items:MinLength=1
	// +kubebuilder:validation:items:MaxLength=63
	// +kubebuilder:validation:items:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	ControllerNamespaces []string `json:"controllerNamespaces,omitempty"`
}

// WebhookExposureMode is how vendors' webhooks reach a company's engine.
// +kubebuilder:validation:Enum=Gateway;Ingress;APIHost;External;None
type WebhookExposureMode string

// The webhook exposure modes.
const (
	// WebhookExposureGateway routes the public hostname to the engine's
	// public listener with an HTTPRoute.
	WebhookExposureGateway WebhookExposureMode = "Gateway"
	// WebhookExposureIngress does the same with an Ingress.
	WebhookExposureIngress WebhookExposureMode = "Ingress"
	// WebhookExposureAPIHost routes the one path prefix /webhooks/ on the
	// host of the class's API route to the public listener, through the
	// API's Gateways or Ingress, and leaves every other path of that host
	// to the API, which vendors must then be able to reach. The API's host
	// when the operator first reconciles a company under this mode keeps
	// its webhooks for as long as the Company exists, should the API's host
	// move, unless an administrator clears the Company's
	// status.endpoints.webhooksHost (ADR-0015).
	WebhookExposureAPIHost WebhookExposureMode = "APIHost"
	// WebhookExposureExternal creates nothing public: something outside the
	// operator (a relay, an API gateway) forwards to the public port of the
	// engine's Service, and each Company states the address it is reached
	// on in spec.exposure.publicBaseURL.
	WebhookExposureExternal WebhookExposureMode = "External"
	// WebhookExposureNone exposes nothing; integrations that need inbound
	// delivery report that they are not exposed.
	WebhookExposureNone WebhookExposureMode = "None"
)

// WebhookExposure is how vendors' webhooks reach a company's engine. Whatever
// the mode, they reach the engine's public listener (Crewlet's api.public), a
// port of its own that serves only the routes outside parties call without an
// operator credential (/webhooks/ and the sandbox routes) and answers every
// other path as one nothing serves; the admin API, the dashboard and the
// probes are on the API port, which this never reaches. A seat's executor run
// never comes this way: its box calls the seat's tools and sends its traces
// to its own engine pod's listener, on loopback. So under mode APIHost, where
// the webhooks share the API route's host, only /webhooks/ of it reaches the
// public listener, and the box's routes are not routed at all.
// +kubebuilder:validation:XValidation:rule="self.mode == 'Gateway' ? has(self.gateway) : !has(self.gateway)",message="gateway is required with mode Gateway and not allowed otherwise"
// +kubebuilder:validation:XValidation:rule="self.mode == 'Ingress' ? has(self.ingress) : !has(self.ingress)",message="ingress is required with mode Ingress and not allowed otherwise"
// +kubebuilder:validation:XValidation:rule="self.mode == 'External' || !has(self.external)",message="external is allowed with mode External only"
// +kubebuilder:validation:XValidation:rule="self.mode in ['Gateway', 'Ingress'] ? has(self.hostname) : !has(self.hostname)",message="hostname is required with modes Gateway and Ingress and not allowed otherwise"
// +kubebuilder:validation:MinProperties=1
type WebhookExposure struct {
	// mode is how webhooks reach the engine.
	// +optional
	// +default="None"
	Mode WebhookExposureMode `json:"mode,omitempty"`

	// gateway is the Gateways to attach to, for mode Gateway.
	// +optional
	Gateway GatewayExposure `json:"gateway,omitzero"`

	// ingress is the Ingress settings, for mode Ingress.
	// +optional
	Ingress *IngressExposure `json:"ingress,omitempty"`

	// external is where the forwarder runs, for mode External.
	// +optional
	External ExternalExposure `json:"external,omitzero"`

	// hostname is the public host name of each company, as a template:
	// {{namespace}}, {{name}} and {{uid}} are replaced by the Company's
	// namespace, name and UID. The result is the company's public base URL,
	// https://<hostname>, which every vendor is told to deliver to. Prefer
	// {{uid}}: the host name is public, and a UID says nothing about the
	// tenant where a name can; and a UID is never reused, so a vendor still
	// configured for a deleted company can never reach a company created
	// later under the same name. The template must contain {{uid}}, or
	// {{name}} and {{namespace}} joined by a '.', which neither can hold, so
	// that no two companies share a host name: with a '-' between them,
	// team-a/b-web and team-a-b/web would.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="!self.replace('{{namespace}}', '').replace('{{name}}', '').replace('{{uid}}', '').contains('{' + '{')",message="hostname may use only the variables {{namespace}}, {{name}} and {{uid}}"
	// +kubebuilder:validation:XValidation:rule="self.contains('{{uid}}') || self.contains('{{name}}.{{namespace}}') || self.contains('{{namespace}}.{{name}}')",message="hostname must contain {{uid}}, or {{name}} and {{namespace}} joined by a '.', so that no two companies share a host name: names and namespaces hold '-', so {{namespace}}-{{name}} is team-a-b-web for both team-a/b-web and team-a-b/web"
	// +kubebuilder:validation:XValidation:rule="self.replace('{{namespace}}', 'n').replace('{{name}}', 'n').replace('{{uid}}', 'u').matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$')",message="hostname must be a lowercase DNS name once its variables are replaced"
	Hostname string `json:"hostname,omitempty"`
}

// ExternalExposure is where the forwarder of a class's webhooks or artifacts
// runs, when something outside the operator forwards them (mode External).
// +kubebuilder:validation:MinProperties=1
type ExternalExposure struct {
	// forwarders are the pods that forward to the engine's port: the public
	// port for webhooks, the artifact port for artifacts. They are a
	// tunnel's, a relay's or a router's pods in the cluster. They are
	// required under networkPolicy Isolated, which admits them to that port
	// and to nothing else of the engine, and refused under any other mode,
	// which has no policy to admit them to. A forwarder outside the pod network (a
	// load balancer of your own that sends traffic from the nodes or from
	// outside the cluster) cannot be admitted by namespace: isolate those
	// engines with your CNI's own policy and networkPolicy.mode None.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	Forwarders []NetworkPolicyPeer `json:"forwarders,omitempty"`
}

// APIExposureMode is how a company's engine API is reached from outside its
// namespace.
// +kubebuilder:validation:Enum=ClusterInternal;Gateway;Ingress
type APIExposureMode string

// The API exposure modes.
const (
	// APIExposureClusterInternal reaches the API only through the company's
	// Service, from inside the cluster.
	APIExposureClusterInternal APIExposureMode = "ClusterInternal"
	// APIExposureGateway also routes a host name to the API with an
	// HTTPRoute. Attach it to an internal Gateway: the API includes the
	// company's configuration and secret store.
	APIExposureGateway APIExposureMode = "Gateway"
	// APIExposureIngress does the same with an Ingress.
	APIExposureIngress APIExposureMode = "Ingress"
)

// APIExposure is how a company's engine API is reached. Every request needs
// a credential, but for the probes, the vendors' webhooks and a box's
// per-run endpoints: a person's session, signed in at the dashboard, or a
// bearer token, such as the one the operator generates per company and
// publishes in a Secret named by the Company's status.apiAccessSecretRef.
// +kubebuilder:validation:XValidation:rule="self.mode == 'Gateway' ? has(self.gateway) : !has(self.gateway)",message="gateway is required with mode Gateway and not allowed otherwise"
// +kubebuilder:validation:XValidation:rule="self.mode == 'Ingress' ? has(self.ingress) : !has(self.ingress)",message="ingress is required with mode Ingress and not allowed otherwise"
// +kubebuilder:validation:XValidation:rule="self.mode in ['Gateway', 'Ingress'] ? has(self.hostname) : !has(self.hostname)",message="hostname is required with modes Gateway and Ingress and not allowed otherwise"
// +kubebuilder:validation:MinProperties=1
type APIExposure struct {
	// mode is how the API is reached.
	// +optional
	// +default="ClusterInternal"
	Mode APIExposureMode `json:"mode,omitempty"`

	// gateway is the Gateways to attach to, for mode Gateway.
	// +optional
	Gateway GatewayExposure `json:"gateway,omitzero"`

	// ingress is the Ingress settings, for mode Ingress.
	// +optional
	Ingress *IngressExposure `json:"ingress,omitempty"`

	// hostname is the API's host name, as a template with the variables and
	// rules of webhooks.hostname, and one rule more.
	//
	// It is also where a browser reaches the engine (the Company's
	// status.endpoints.dashboardBaseURL, unless the Company states its own),
	// and an origin the engine accepts a person's write from, and Crewlet
	// refuses to start on a browser's address whose host ends in a label
	// that is a number: a browser reads such a host as an IPv4 address and
	// rewrites it before it sends it. So its last label may not be one
	// ({{uid}}.123, {{uid}}.0x1f). A last
	// label a variable fills is a number only for some Companies: one whose
	// namespace is a number (4711, 0x1f) under {{name}}.{{namespace}}, or
	// whose namespace or name makes one with the template's own characters
	// beside it ({{uid}}.0x{{name}} for a Company named cafe; a Company's
	// name begins with a letter, so it is never a number alone). That
	// Company's engine is held back, with RuntimeReady=False AddressRefused,
	// rather than started to refuse. Ending the template in a domain of your
	// own, as in {{name}}.{{namespace}}.crewlet.example.com, leaves it to no
	// Company.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	// +kubebuilder:validation:XValidation:rule="!self.replace('{{namespace}}', '').replace('{{name}}', '').replace('{{uid}}', '').contains('{' + '{')",message="hostname may use only the variables {{namespace}}, {{name}} and {{uid}}"
	// +kubebuilder:validation:XValidation:rule="self.contains('{{uid}}') || self.contains('{{name}}.{{namespace}}') || self.contains('{{namespace}}.{{name}}')",message="hostname must contain {{uid}}, or {{name}} and {{namespace}} joined by a '.', so that no two companies share a host name: names and namespaces hold '-', so {{namespace}}-{{name}} is team-a-b-web for both team-a/b-web and team-a-b/web"
	// +kubebuilder:validation:XValidation:rule="self.replace('{{namespace}}', 'n').replace('{{name}}', 'n').replace('{{uid}}', 'u').matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$')",message="hostname must be a lowercase DNS name once its variables are replaced"
	// +kubebuilder:validation:XValidation:rule="!self.matches('(^|[.])([0-9]+|0x[0-9a-f]*)$')",message="hostname may not end in a label that is a number, such as {{uid}}.123 or {{uid}}.0x1f: a browser reads the host as an IPv4 address and rewrites it before it sends it, and Crewlet refuses to start on such an address; end it in a label that is not one, such as a domain of your own"
	Hostname string `json:"hostname,omitempty"`
}

// ArtifactExposureMode is how browsers reach a company's artifact origin.
// +kubebuilder:validation:Enum=None;Gateway;Ingress;External
type ArtifactExposureMode string

// The artifact exposure modes.
const (
	// ArtifactExposureNone routes nothing; the Company may state an address
	// (spec.exposure.artifactsBaseURL).
	ArtifactExposureNone ArtifactExposureMode = "None"
	// ArtifactExposureGateway routes the artifact hosts with an HTTPRoute.
	ArtifactExposureGateway ArtifactExposureMode = "Gateway"
	// ArtifactExposureIngress does the same with an Ingress.
	ArtifactExposureIngress ArtifactExposureMode = "Ingress"
	// ArtifactExposureExternal creates no route: something outside the
	// operator (a tunnel, a router of your own) forwards browsers to the
	// artifacts port of the engine's Service, and each Company states the
	// address it is reached on in spec.exposure.artifactsBaseURL.
	ArtifactExposureExternal ArtifactExposureMode = "External"
)

// ArtifactOrigins is how artifacts are kept apart in a browser.
// +kubebuilder:validation:Enum=PerArtifact;Shared
type ArtifactOrigins string

// The artifact origin shapes.
const (
	// ArtifactOriginsPerArtifact gives each artifact a host under the route's
	// host name: its own origin, which needs a wildcard DNS name and certificate.
	ArtifactOriginsPerArtifact ArtifactOrigins = "PerArtifact"
	// ArtifactOriginsShared serves every artifact from one host, each with an
	// opaque origin and no browser storage.
	ArtifactOriginsShared ArtifactOrigins = "Shared"
)

// ArtifactExposure is how browsers reach the engine's artifact listener
// (Crewlet's api.artifacts), which serves artifacts and nothing else. Crewlet
// refuses it over plain http on a routable host, so a route serves https only.
// +kubebuilder:validation:XValidation:rule="self.mode == 'Gateway' ? has(self.gateway) : !has(self.gateway)",message="gateway is required with mode Gateway and not allowed otherwise"
// +kubebuilder:validation:XValidation:rule="self.mode == 'Ingress' ? has(self.ingress) : !has(self.ingress)",message="ingress is required with mode Ingress and not allowed otherwise"
// +kubebuilder:validation:XValidation:rule="self.mode == 'External' || !has(self.external)",message="external is allowed with mode External only"
// +kubebuilder:validation:XValidation:rule="self.mode in ['Gateway', 'Ingress'] ? has(self.hostname) : !has(self.hostname)",message="hostname is required with modes Gateway and Ingress and not allowed otherwise"
// +kubebuilder:validation:XValidation:rule="self.mode in ['Gateway', 'Ingress'] || !has(self.origins)",message="origins is allowed with modes Gateway and Ingress only"
// +kubebuilder:validation:XValidation:rule="self.mode != 'Ingress' || (has(self.ingress) && has(self.ingress.tls))",message="an Ingress for artifacts needs ingress.tls: Crewlet refuses to start on an artifact origin reached over plain http on a routable host, since every byte a page loads would travel in the clear"
// +kubebuilder:validation:MinProperties=1
type ArtifactExposure struct {
	// mode is how the artifact origin is reached.
	// +optional
	// +default="None"
	Mode ArtifactExposureMode `json:"mode,omitempty"`

	// gateway is the Gateways to attach to, for mode Gateway; a listener the
	// route attaches to must be HTTPS.
	// +optional
	Gateway GatewayExposure `json:"gateway,omitzero"`

	// ingress is the Ingress settings, for mode Ingress; tls is required.
	// +optional
	Ingress *IngressExposure `json:"ingress,omitempty"`

	// external is where the forwarder runs, for mode External.
	// +optional
	External ExternalExposure `json:"external,omitzero"`

	// hostname is the artifact origin's host name, a template with the
	// variables and rules of api.hostname. Use a registrable domain of its
	// own: on the dashboard's site Crewlet serves every artifact opaque.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=200
	// +kubebuilder:validation:XValidation:rule="!self.replace('{{namespace}}', '').replace('{{name}}', '').replace('{{uid}}', '').contains('{' + '{')",message="hostname may use only the variables {{namespace}}, {{name}} and {{uid}}"
	// +kubebuilder:validation:XValidation:rule="self.contains('{{uid}}') || self.contains('{{name}}.{{namespace}}') || self.contains('{{namespace}}.{{name}}')",message="hostname must contain {{uid}}, or {{name}} and {{namespace}} joined by a '.', so that no two companies share a host name: names and namespaces hold '-', so {{namespace}}-{{name}} is team-a-b-web for both team-a/b-web and team-a-b/web"
	// +kubebuilder:validation:XValidation:rule="self.replace('{{namespace}}', 'n').replace('{{name}}', 'n').replace('{{uid}}', 'u').matches('^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\\\\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$')",message="hostname must be a lowercase DNS name once its variables are replaced"
	// +kubebuilder:validation:XValidation:rule="!self.matches('(^|[.])([0-9]+|0x[0-9a-f]*)$')",message="hostname may not end in a label that is a number, such as {{uid}}.123 or {{uid}}.0x1f: a browser reads the host as an IPv4 address and rewrites it before it sends it, and Crewlet refuses to start on such an address; end it in a label that is not one, such as a domain of your own"
	Hostname string `json:"hostname,omitempty"`

	// origins is PerArtifact (unset), where the route takes *.<hostname>, or
	// Shared, where it takes <hostname>.
	// +optional
	Origins ArtifactOrigins `json:"origins,omitempty"`
}

// ExposureSettings is how a class's companies are reached.
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:XValidation:rule="!has(self.webhooks) || !has(self.api) || !has(self.webhooks.hostname) || !has(self.api.hostname) || self.webhooks.hostname != self.api.hostname",message="webhooks.hostname and api.hostname must differ: both routes take every path of their host, and the public host must reach the public listener alone"
// +kubebuilder:validation:XValidation:rule="!has(self.webhooks) || !has(self.webhooks.mode) || self.webhooks.mode != 'APIHost' || (has(self.api) && has(self.api.mode) && self.api.mode in ['Gateway', 'Ingress'])",message="webhooks.mode APIHost needs api.mode Gateway or Ingress: the webhooks arrive on the API route's host"
// +kubebuilder:validation:XValidation:rule="!has(self.artifacts) || !has(self.artifacts.hostname) || ((!has(self.api) || !has(self.api.hostname) || (self.api.hostname != self.artifacts.hostname && !self.api.hostname.endsWith('.' + self.artifacts.hostname))) && (!has(self.webhooks) || !has(self.webhooks.hostname) || (self.webhooks.hostname != self.artifacts.hostname && !self.webhooks.hostname.endsWith('.' + self.artifacts.hostname))))",message="artifacts.hostname must differ from api.hostname and webhooks.hostname, and neither may be under it: an artifact must never be served where the API's session runs, and Crewlet refuses an artifact origin whose host is the API's or a parent of it"
type ExposureSettings struct {
	// webhooks is how vendors' webhooks reach the engine.
	// +optional
	// +default={"mode": "None"}
	Webhooks WebhookExposure `json:"webhooks,omitzero"`

	// api is how the engine's API is reached.
	// +optional
	// +default={"mode": "ClusterInternal"}
	API APIExposure `json:"api,omitzero"`

	// artifacts is how browsers reach the artifact origin.
	// +optional
	// +default={"mode": "None"}
	Artifacts ArtifactExposure `json:"artifacts,omitzero"`

	// trustedProxies are the address blocks of what forwards requests to
	// the engine: the Gateway's proxies or the Ingress controller of the
	// class's routes, and whatever balances in front of them. Crewlet takes
	// a request's client address from its X-Forwarded-For header only when
	// the request arrives from one of these, and otherwise uses the address
	// it arrives from, which behind a proxy is the proxy's for every
	// caller: the sign-in throttle then counts everyone's attempts at one
	// login together, so a stranger guessing at a person's login holds up
	// that person's own sign-in, and the audit trail names the proxy. Each
	// is a canonical IPv4 or IPv6 CIDR narrower than the whole address
	// space; a single host is a /32 or /128. Unset, no forwarded header is
	// believed. Crewlet's api.trusted_proxies.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=43
	// +kubebuilder:validation:XValidation:rule="self.all(c, isCIDR(c) && cidr(c).prefixLength() > 0 && string(cidr(c).masked()) == c)",message="trustedProxies must be canonical CIDRs such as 10.0.0.0/8 or fd00::/8, narrower than /0: a /0 believes the forwarded address any caller sends"
	TrustedProxies []string `json:"trustedProxies,omitempty"`
}

// NetworkPolicySettings is the NetworkPolicy the operator puts around each
// company's engine pods.
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:XValidation:rule="self.mode == 'Isolated' || (!has(self.apiConsumers) && !has(self.egress))",message="apiConsumers and egress apply to mode Isolated only"
type NetworkPolicySettings struct {
	// mode is whether the operator restricts the engine's traffic.
	// +optional
	// +default="Isolated"
	Mode NetworkPolicyMode `json:"mode,omitempty"`

	// apiConsumers are the pods admitted to the engine's API port besides
	// the operator and the Gateway proxies or Ingress controller of the
	// class's API route, and to nothing else of the engine (the public
	// port, which the webhooks reach, admits only where they arrive from):
	// the platform's own components (a control plane, a dashboard) that
	// call the engines of this class's companies. Each holds an access
	// token, which the engine still requires.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	APIConsumers []NetworkPolicyPeer `json:"apiConsumers,omitempty"`

	// egress narrows where the engine may connect to. The engine runs code
	// the tenant supplies in its pod (stdio MCP servers, harnesses, and
	// what its agents have them do), so under Isolated its pods may reach
	// DNS, the pods of their own namespace, and every address outside the
	// cluster except the cloud metadata endpoints (169.254.169.254,
	// fd00:ec2::254), which hand out the node's credentials. What else is in
	// the cluster is unreachable only if listed in exceptCIDRs. A seat's
	// Direct executor run is a process of the engine pod, so it egresses
	// under this policy, its box's setup commands included: its vendor, its
	// code host and the package registries it installs from are reached
	// from the pod; it calls its tools and sends its traces to its own pod's
	// listener on loopback, which no policy polices.
	// +optional
	Egress NetworkPolicyEgress `json:"egress,omitzero"`
}

// NetworkPolicyEgress is where the engine may connect to, beyond DNS and
// its own namespace.
// +kubebuilder:validation:MinProperties=1
type NetworkPolicyEgress struct {
	// exceptCIDRs are address blocks the engine may not reach, besides the
	// cloud metadata endpoints. List the cluster's pod, Service and node
	// networks here: a NetworkPolicy has no other way to tell an address in
	// the cluster from one outside it, and without them an engine reaches
	// other tenants' pods, the Kubernetes API server and the nodes. Each is
	// a canonical IPv4 or IPv6 CIDR, narrower than the whole address space.
	// +optional
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:items:MaxLength=43
	// +kubebuilder:validation:XValidation:rule="self.all(c, isCIDR(c) && cidr(c).prefixLength() > 0 && string(cidr(c).masked()) == c)",message="exceptCIDRs must be canonical CIDRs such as 10.0.0.0/8 or fd00::/8, narrower than /0"
	ExceptCIDRs []string `json:"exceptCIDRs,omitempty"`

	// to are pods in the cluster the engine may reach although
	// exceptCIDRs covers them: an in-cluster model gateway, the telemetry
	// collector, an object store.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	To []NetworkPolicyPeer `json:"to,omitempty"`
}

// NetworkPolicyPeer is the pods its podSelector selects in the namespaces
// its namespaceSelector selects, as a NetworkPolicy peer that sets both.
type NetworkPolicyPeer struct {
	// namespaceSelector selects namespaces by their labels; an empty one
	// selects every namespace. Select a namespace by name with the label
	// kubernetes.io/metadata.name, which the API server sets on every
	// namespace.
	// +required
	NamespaceSelector *metav1.LabelSelector `json:"namespaceSelector,omitempty"`

	// podSelector selects pods in those namespaces by their labels. Unset
	// selects every pod in them.
	// +optional
	PodSelector *metav1.LabelSelector `json:"podSelector,omitempty"`
}

// NetworkPolicyMode is whether the operator restricts traffic to the engine.
// +kubebuilder:validation:Enum=Isolated;None
type NetworkPolicyMode string

// The network policy modes.
const (
	// NetworkPolicyIsolated admits traffic to the engine's API port only
	// from the operator's pods, from the namespaces the Gateway proxies or
	// Ingress controller of the class's API route run in
	// (gateway.proxyNamespaces, ingress.controllerNamespaces), and from the
	// class's apiConsumers; to its public port only from where the webhooks'
	// route arrives from (the same fields of exposure.webhooks, or
	// webhooks.external.forwarders); and
	// lets the engine connect only as networkPolicy.egress says. It needs a
	// CNI that enforces NetworkPolicy, egress included.
	NetworkPolicyIsolated NetworkPolicyMode = "Isolated"
	// NetworkPolicyNone creates no NetworkPolicy.
	NetworkPolicyNone NetworkPolicyMode = "None"
)

// EnginePodMetadata is metadata added to every engine pod.
// +kubebuilder:validation:XValidation:rule="!has(self.labels) || self.labels.all(k, !k.startsWith('crewlet.ai/') && !k.startsWith('app.kubernetes.io/'))",message="labels under crewlet.ai/ and app.kubernetes.io/ are the operator's own"
// +kubebuilder:validation:XValidation:rule="!has(self.annotations) || self.annotations.all(k, !k.startsWith('crewlet.ai/'))",message="annotations under crewlet.ai/ are the operator's own"
// +kubebuilder:validation:MinProperties=1
type EnginePodMetadata struct {
	// labels are added to every engine pod.
	// +optional
	// +kubebuilder:validation:MaxProperties=32
	Labels map[string]string `json:"labels,omitempty"`

	// annotations are added to every engine pod. Those under crewlet.ai/
	// are the operator's own, which it reads back off the pods (whether a
	// data pod opens the leaf listener among them), so a class may not set
	// one. Four are merged rather than copied: a service mesh's port
	// exclusions, Istio's traffic.sidecar.istio.io/excludeInboundPorts and
	// excludeOutboundPorts and Linkerd's config.linkerd.io/skip-inbound-ports
	// and skip-outbound-ports. The operator adds the leaf port, 7422, to the
	// inbound ones on a data pod whose leaf listener is open and to the
	// outbound ones on a seat pod, after the ports given here (for Linkerd's,
	// where none is given here, after those the Company's namespace gives),
	// because Crewlet reads a seat pod's leaf link off its own socket and a
	// sidecar that ends the connection hides what the far end has taken.
	// +optional
	// +kubebuilder:validation:MaxProperties=32
	Annotations map[string]string `json:"annotations,omitempty"`
}

// EnginePodSpec is the part of a pod's spec a class may set on engine pods.
// It is a closed list rather than a whole PodSpec: the operator owns the
// containers, volumes, probes and security context, because the engine's data
// safety depends on them.
// +kubebuilder:validation:MinProperties=1
type EnginePodSpec struct {
	// nodeSelector constrains engine pods to nodes with these labels.
	// +optional
	// +kubebuilder:validation:MaxProperties=32
	NodeSelector map[string]string `json:"nodeSelector,omitempty"`

	// tolerations let engine pods run on tainted nodes.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=32
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`

	// affinity is the engine pods' scheduling affinity.
	// +optional
	Affinity *corev1.Affinity `json:"affinity,omitempty"`

	// topologySpreadConstraints spread engine pods across topology domains.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=8
	TopologySpreadConstraints []corev1.TopologySpreadConstraint `json:"topologySpreadConstraints,omitempty"`

	// runtimeClassName is the RuntimeClass engine pods run with, for example
	// a sandboxed runtime such as gVisor.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	RuntimeClassName string `json:"runtimeClassName,omitempty"`

	// priorityClassName is the PriorityClass of engine pods.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=253
	PriorityClassName string `json:"priorityClassName,omitempty"`

	// env adds environment variables to the engine container of every
	// Company of the class: platform wiring that is the same for all of
	// them, such as the address of the platform's own API. Every value,
	// one from a Secret included, reaches every tenant of the class: code
	// the tenant runs in the engine's pod can read its environment. They are
	// the engine's environment, not that of the processes it starts: a Stdio
	// tool server is handed only the part Crewlet's allowlist names, such as
	// PATH and the TLS and proxy variables, a harness that part and the
	// variables its Crewlet profile passes through, such as
	// AntigravityCLI's GOOGLE_CLOUD_PROJECT, and a seat's executor
	// run that part alone (the allowlist: PATH, the locale, TERM, TZ, the
	// TLS trust and proxy variables), its TZ set to the zone Crewlet reads
	// a limit's reset in (UTC where TZ names no zone it knows). So a
	// variable a tool server reads goes in its MCPServer's env
	// (docs/guides/tool-servers.md), one a harness reads in the engine's
	// pod in its LLMProvider's spec.env, and one a seat's executor run reads
	// in the Seat's spec.sandbox.env. A Company's spec.runtime.env is merged over
	// this env by name. The same names are refused as there: those
	// starting with CREWLET_ or OTEL_, and ANTHROPIC_API_KEY and
	// OPENAI_API_KEY.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=32
	// +kubebuilder:validation:XValidation:rule="self.all(e, !e.name.startsWith('CREWLET_') && !e.name.startsWith('OTEL_'))",message="variables starting with CREWLET_ or OTEL_ are set by the operator"
	// +kubebuilder:validation:XValidation:rule="self.all(e, !(e.name in ['ANTHROPIC_API_KEY', 'OPENAI_API_KEY']))",message="ANTHROPIC_API_KEY and OPENAI_API_KEY are model provider keys: give a provider its key with a Secret reference instead"
	Env []ClassEnvVar `json:"env,omitempty"`
}

// EnginePodTemplate is what a class adds to every engine pod.
// +kubebuilder:validation:MinProperties=1
type EnginePodTemplate struct {
	// metadata is added to every engine pod's metadata.
	// +optional
	Metadata EnginePodMetadata `json:"metadata,omitzero"`

	// spec is merged into every engine pod's spec.
	// +optional
	Spec EnginePodSpec `json:"spec,omitzero"`
}

// PlatformLLMProvider is a model the platform offers to every Company of a
// class that sets spec.llm.usePlatformProviders: a harness, as a tenant's
// own LLMProvider is, signed in with a key whose Secret lives in a namespace
// the platform controls and is pushed into the secret store of each opted-in
// company's engine.
//
// That store is the tenant's to read: the engine's API reveals any value in
// it to whoever holds the company's access token (status.apiAccessSecretRef
// of the Company), and code the tenant runs in the engine's pod can open it
// with the keyring the pod holds. So every opted-in tenant can read these
// keys. Offer keys you would give each of them: one per tenant, or the
// per-tenant virtual keys of an LLM gateway, never the platform's own.
//
// It signs its harness in with a key and nothing else: auth mode APIKey for a harness
// Crewlet hands a key to; auth mode Env, whose env signs the harness in alone,
// such as a ClaudeCode provider on the platform's gateway with the token it
// issued the tenant in ANTHROPIC_AUTH_TOKEN, or a Copilot provider on a GitHub
// token in GH_TOKEN or GITHUB_TOKEN; or, for Hermes, Pi and OpenCode,
// which read their model provider's key from that provider's own variable,
// the key in env. A
// subscription's headless token or login is one account's, which every tenant
// of the class would share: it belongs on a tenant's own LLMProvider. The
// phases it serves in the engine's pod keep their per-seat homes on the data
// volume under /var/lib/crewlet/llm-harness-platform/<name>, apart from every
// tenant's loginName.
//
// A ClaudeCode, Codex, QwenCode, OpenCode, Copilot,
// Grok, MuseCode, KimiCode, Hermes, Pi or AntigravityCLI platform provider may also be the member a seat's
// executor launches on, its harness's own run, on the tenant's engine pod
// that holds the seat: its key is then in that pod, where the tenant reads it already.
// That run gets its whole env, as of an LLMProvider's, so a
// ClaudeCode platform provider whose env points it at the platform's gateway
// (ANTHROPIC_BASE_URL) runs its seats'
// executors through the gateway too, with the key it issued. Its rules are an
// LLMProvider's that apply to such a provider, each with the same message's
// start, and hold to the same engine.
// +kubebuilder:validation:XValidation:rule="!has(self.auth) || (has(self.auth.mode) && self.auth.mode in ['APIKey', 'Env']) || (self.harness in ['Hermes', 'Pi', 'OpenCode'] && has(self.env) && self.env.exists(e, e.name.matches('(?i)(^|[^A-Za-z0-9])(KEY|KEYS|APIKEY|ACCESSKEY|SECRETKEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL|CREDENTIALS|AUTH|OAUTH|PAT)([^A-Za-z0-9]|$)')))",message="a platform provider signs its harness in with a key the class gives each tenant: auth mode APIKey with auth.apiKeySecretRef, for a harness Crewlet hands a key to, auth mode Env with what signs the harness in from env, such as a gateway's token, or for Hermes, Pi and OpenCode their model provider's key in env, under a name Crewlet reads as a credential, one of whose parts between underscores is, in any case, KEY, KEYS, APIKEY, ACCESSKEY, SECRETKEY, TOKEN, SECRET, PASSWORD, PASSWD, CREDENTIAL, CREDENTIALS, AUTH, OAUTH or PAT (such as OPENROUTER_API_KEY). A subscription's token or login is one account's, which every tenant of the class would share: it belongs on a tenant's own LLMProvider",fieldPath=".auth"
// +kubebuilder:validation:XValidation:rule="!has(self.auth) || !has(self.auth.mode) || self.auth.mode != 'Env' || self.harness in ['ClaudeCode', 'Copilot', 'Hermes', 'Pi', 'OpenCode']",message="auth mode Env takes a harness Crewlet signs in from its env: ClaudeCode, by a gateway's token or a cloud provider's switch, Copilot, by a GitHub token, and Hermes, Pi or OpenCode, by their model provider's key. Crewlet's profiles for every other harness name no variable that signs it in from env (sign_in_env) and read no model provider's key from it (env_sign_in), so the provider would sign in to nothing, and Crewlet refuses the document: sign it in with auth mode APIKey",fieldPath=".auth"
// +kubebuilder:validation:XValidation:rule="!has(self.auth) || !has(self.auth.mode) || self.auth.mode != 'Env' || !(self.harness in ['ClaudeCode', 'Copilot', 'Hermes', 'Pi', 'OpenCode']) || (has(self.env) && self.env.exists(e, (self.harness == 'ClaudeCode' && e.name in ['ANTHROPIC_AUTH_TOKEN', 'CLAUDE_CODE_USE_BEDROCK', 'CLAUDE_CODE_USE_VERTEX', 'CLAUDE_CODE_USE_FOUNDRY', 'CLAUDE_CODE_USE_ANTHROPIC_AWS', 'CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD', 'CLAUDE_CODE_USE_MANTLE', 'CLAUDE_CODE_USE_GATEWAY']) || (self.harness == 'Copilot' && e.name in ['GH_TOKEN', 'GITHUB_TOKEN']) || (self.harness in ['Hermes', 'Pi', 'OpenCode'] && e.name.matches('(?i)(^|[^A-Za-z0-9])(KEY|KEYS|APIKEY|ACCESSKEY|SECRETKEY|TOKEN|SECRET|PASSWORD|PASSWD|CREDENTIAL|CREDENTIALS|AUTH|OAUTH|PAT)([^A-Za-z0-9]|$)'))))",message="auth mode Env signs the harness in with env alone, and env sets nothing that signs it in, so the provider would sign in to nothing and Crewlet refuses the document: give ClaudeCode ANTHROPIC_AUTH_TOKEN, CLAUDE_CODE_USE_BEDROCK, CLAUDE_CODE_USE_VERTEX, CLAUDE_CODE_USE_FOUNDRY, CLAUDE_CODE_USE_ANTHROPIC_AWS, CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD, CLAUDE_CODE_USE_MANTLE or CLAUDE_CODE_USE_GATEWAY, with the gateway's address or the cloud provider's credentials beside it, Copilot a GitHub token in GH_TOKEN or GITHUB_TOKEN, and Hermes, Pi or OpenCode their model provider's key under a name Crewlet reads as a credential, one of whose parts between underscores is, in any case, KEY, KEYS, APIKEY, ACCESSKEY, SECRETKEY, TOKEN, SECRET, PASSWORD, PASSWD, CREDENTIAL, CREDENTIALS, AUTH, OAUTH or PAT (such as OPENROUTER_API_KEY)",fieldPath=".env"
// +kubebuilder:validation:XValidation:rule="(has(self.auth) && has(self.auth.mode) && self.auth.mode == 'Env') || !has(self.env) || !self.env.exists(e, (self.harness == 'ClaudeCode' && e.name in ['ANTHROPIC_AUTH_TOKEN', 'CLAUDE_CODE_USE_BEDROCK', 'CLAUDE_CODE_USE_VERTEX', 'CLAUDE_CODE_USE_FOUNDRY', 'CLAUDE_CODE_USE_ANTHROPIC_AWS', 'CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD', 'CLAUDE_CODE_USE_MANTLE', 'CLAUDE_CODE_USE_GATEWAY']) || (self.harness == 'Copilot' && e.name in ['GH_TOKEN', 'GITHUB_TOKEN']))",message="env may set a variable that signs the harness in from env (ClaudeCode's ANTHROPIC_AUTH_TOKEN, CLAUDE_CODE_USE_BEDROCK, CLAUDE_CODE_USE_VERTEX, CLAUDE_CODE_USE_FOUNDRY, CLAUDE_CODE_USE_ANTHROPIC_AWS, CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD, CLAUDE_CODE_USE_MANTLE and CLAUDE_CODE_USE_GATEWAY, and Copilot's GH_TOKEN and GITHUB_TOKEN) only under auth mode Env: Subscription and APIKey hand the harness a credential of their own beside it, which the harness then ranks by rules of its own, so Crewlet refuses the document. Set auth mode Env, so that env is the provider's one sign-in",fieldPath=".env"
// +kubebuilder:validation:XValidation:rule="!has(self.auth) || !has(self.auth.mode) || self.auth.mode != 'APIKey' || self.harness in ['ClaudeCode', 'Codex', 'QwenCode', 'Copilot', 'Grok', 'MuseCode', 'KimiCode', 'AntigravityCLI']",message="auth mode APIKey takes a harness Crewlet hands a key to: ClaudeCode, Codex, QwenCode, Copilot, Grok, MuseCode, KimiCode or AntigravityCLI. Crewlet's profiles for OpenCode, Hermes and Pi name no key variable: give them their model provider's key in env under mode Subscription"
// +kubebuilder:validation:XValidation:rule="!has(self.env) || !self.env.exists(e, (self.harness == 'ClaudeCode' && e.name in ['CLAUDE_CODE_OAUTH_TOKEN', 'ANTHROPIC_API_KEY']) || (self.harness == 'Codex' && e.name == 'CODEX_API_KEY') || (self.harness == 'QwenCode' && e.name == 'OPENAI_API_KEY') || (self.harness == 'Copilot' && e.name == 'COPILOT_GITHUB_TOKEN') || (self.harness == 'Grok' && e.name == 'XAI_API_KEY') || (self.harness == 'MuseCode' && e.name == 'META_API_KEY') || (self.harness == 'KimiCode' && e.name == 'KIMI_MODEL_API_KEY') || (self.harness == 'AntigravityCLI' && e.name == 'GEMINI_API_KEY'))",message="env may not set the harness's own token or key variable (ClaudeCode's CLAUDE_CODE_OAUTH_TOKEN and ANTHROPIC_API_KEY, Codex's CODEX_API_KEY, QwenCode's OPENAI_API_KEY, Copilot's COPILOT_GITHUB_TOKEN, Grok's XAI_API_KEY, MuseCode's META_API_KEY, KimiCode's KIMI_MODEL_API_KEY, AntigravityCLI's GEMINI_API_KEY): Crewlet's auth owns it, and whether a value in env reaches the harness would turn on the auth mode. Give the key as auth.apiKeySecretRef with auth mode APIKey",fieldPath=".env"
// +kubebuilder:validation:XValidation:rule="!has(self.env) || !self.env.exists(e, self.harness == 'KimiCode' && e.name == 'KIMI_MODEL_NAME')",message="env may not set the variable the harness reads its model from beside its key (KimiCode's KIMI_MODEL_NAME): Crewlet sets it from model under auth mode APIKey, and a value in env would swap the provider's model and its model provider and sign the harness in uncounted, so Crewlet refuses the document. Give the model as model, and the key as auth.apiKeySecretRef with auth mode APIKey",fieldPath=".env"
// +kubebuilder:validation:XValidation:rule="!has(self.env) || !self.env.exists(e, e.name in ['HOME', 'XDG_CONFIG_HOME', 'XDG_DATA_HOME', 'XDG_STATE_HOME', 'XDG_CACHE_HOME', 'TMPDIR'] || (self.harness == 'ClaudeCode' && e.name in ['CLAUDE_CONFIG_DIR', 'CLAUDE_CODE_DISABLE_CLAUDE_MDS', 'CLAUDE_CODE_DISABLE_AUTO_MEMORY']) || (self.harness == 'Codex' && e.name in ['CODEX_HOME', 'CODEX_SQLITE_HOME']) || (self.harness == 'OpenCode' && e.name in ['OPENCODE_CONFIG_DIR', 'OPENCODE_CONFIG_PROJECT_DISABLE']) || (self.harness == 'KimiCode' && e.name == 'KIMI_CODE_HOME') || (self.harness == 'Hermes' && e.name == 'HERMES_HOME') || (self.harness == 'Pi' && e.name == 'PI_CODING_AGENT_DIR'))",message="env may not set a variable Crewlet sets on every call of the harness to keep it inside its seat's own home and its call's working directory: HOME, XDG_CONFIG_HOME, XDG_DATA_HOME, XDG_STATE_HOME, XDG_CACHE_HOME or TMPDIR for any harness, and ClaudeCode's CLAUDE_CONFIG_DIR, CLAUDE_CODE_DISABLE_CLAUDE_MDS and CLAUDE_CODE_DISABLE_AUTO_MEMORY, Codex's CODEX_HOME and CODEX_SQLITE_HOME, OpenCode's OPENCODE_CONFIG_DIR and OPENCODE_CONFIG_PROJECT_DISABLE, KimiCode's KIMI_CODE_HOME, Hermes's HERMES_HOME or Pi's PI_CODING_AGENT_DIR. A value there would replace that isolation for every seat on the provider, so Crewlet refuses the document: drop it",fieldPath=".env"
// +kubebuilder:validation:XValidation:rule="!has(self.env) || !self.env.exists(e, e.name == 'TZ')",message="env may not set TZ: Crewlet hands every harness it starts the engine's own zone, its TZ, else UTC, and reads the harness's limit resets in it, so a zone of the provider's own would be replaced or would have the resets read in the wrong zone, and Crewlet refuses the document. Drop it, and set TZ on the engine to move every harness's zone: the class's podTemplate.spec.env or the Company's spec.runtime.env",fieldPath=".env"
// +kubebuilder:validation:XValidation:rule="self.harness != 'OpenCode' || !has(self.model) || (self.model.indexOf('/') >= 0 && self.model.substring(0, self.model.indexOf('/')).trim().size() > 0 && self.model.substring(self.model.indexOf('/') + 1).trim().size() > 0)",message="an OpenCode model is <provider>/<model>, which OpenCode splits at its first slash: a model with no slash, or with nothing but white space before or after it, names no provider or no model, and every call the provider makes would fail inside OpenCode, which OpenCode 2 refuses as Invalid model reference. Name the provider as OpenCode spells it (opencode models --standalone lists them), such as anthropic/claude-sonnet-5 or openrouter/anthropic/claude-sonnet-5, with that provider's key in env",fieldPath=".model"
// +kubebuilder:validation:XValidation:rule="!has(self.effort) || (self.harness == 'ClaudeCode' && self.effort in ['low', 'medium', 'high', 'xhigh', 'max']) || (self.harness == 'Codex' && self.effort in ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra', 'persistent']) || (self.harness in ['OpenCode', 'Copilot', 'Grok'] && self.effort in ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']) || (self.harness == 'Hermes' && self.effort in ['none', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max', 'ultra']) || (self.harness == 'MuseCode' && self.effort in ['minimal', 'low', 'medium', 'high', 'xhigh', 'max']) || (self.harness == 'KimiCode' && self.effort in ['low', 'medium', 'high', 'xhigh', 'max']) || (self.harness == 'Pi' && self.effort in ['off', 'minimal', 'low', 'medium', 'high', 'xhigh', 'max']) || (self.harness == 'AntigravityCLI' && self.effort in ['none', 'low', 'medium', 'high', 'xhigh', 'max'])",message="effort takes the harness's own levels: low, medium, high, xhigh or max on ClaudeCode; none, minimal, low, medium, high, xhigh, max, ultra or persistent on Codex; none, minimal, low, medium, high, xhigh or max on OpenCode, Copilot and Grok; none, minimal, low, medium, high, xhigh, max or ultra on Hermes; minimal, low, medium, high, xhigh or max on MuseCode; low, medium, high, xhigh or max on KimiCode; off, minimal, low, medium, high, xhigh or max on Pi; none, low, medium, high, xhigh or max on AntigravityCLI. QwenCode has no setting Crewlet passes, and Crewlet refuses it",fieldPath=".effort"
// +kubebuilder:validation:XValidation:rule="!has(self.workflows) || !self.workflows || self.harness in ['ClaudeCode', 'Copilot']",message="workflows takes a harness whose workflows Crewlet turns on: ClaudeCode or Copilot. Crewlet refuses the setting on every other harness",fieldPath=".workflows"
// +kubebuilder:validation:XValidation:rule="!has(self.autoMode) || !self.autoMode || self.harness in ['ClaudeCode']",message="autoMode takes a harness whose auto mode Crewlet turns on: ClaudeCode. Crewlet refuses the setting on every other harness",fieldPath=".autoMode"
// +kubebuilder:validation:XValidation:rule="!has(self.webTools) || self.webTools != 'Denied' || self.harness in ['ClaudeCode', 'Codex', 'OpenCode', 'Copilot', 'KimiCode', 'Pi', 'AntigravityCLI']",message="webTools Denied takes a harness Crewlet can run with the web off: ClaudeCode, Codex, OpenCode, Copilot, KimiCode, Pi or AntigravityCLI. Crewlet's profile for every other harness carries no measured web denial, and refuses the setting",fieldPath=".webTools"
type PlatformLLMProvider struct {
	// name is the provider's name. Seats and the Company's model order refer
	// to it with kind PlatformLLMProvider. It may not be default, which
	// Crewlet would run every chainless seat of every opted-in company on,
	// whatever the company's own order says.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:XValidation:rule="self != 'default'",message="a platform provider may not be named default: Crewlet runs every seat that names no chain on the provider keyed default, ahead of spec.llm.order"
	Name string `json:"name,omitempty"`

	LLMProviderSettings `json:",inline"`

	// auth is how the harness signs in. Crewlet's `auth`.
	// +required
	Auth PlatformLLMProviderAuth `json:"auth,omitzero"`

	// env is extra environment of the harness, as an LLMProvider's spec.env is,
	// each value read from a Secret in a namespace the platform controls:
	// the model provider's key Hermes, Pi or OpenCode signs in with, the
	// address of the platform's gateway a harness reads from its environment
	// (ClaudeCode's ANTHROPIC_BASE_URL), or, under auth mode Env, the token
	// that gateway issued the tenant (ANTHROPIC_AUTH_TOKEN), for every phase
	// the provider serves. ClaudeCode's sign-in names (ANTHROPIC_AUTH_TOKEN
	// and the CLAUDE_CODE_USE_* switches) and Copilot's (GH_TOKEN and
	// GITHUB_TOKEN) are refused under every other mode. A seat's executor
	// run on the provider gets all of it, beneath the Seat's own
	// spec.sandbox.env, on the tenant's engine pod, the gateway's address
	// included.
	// Crewlet's `env`, a credential position.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=16
	Env []NamespacedSecretEnvVar `json:"env,omitempty"`
}

// PlatformLLMProviderAuth is how a platform provider signs its harness in. It maps
// onto the `auth` of a Crewlet providers.llm entry, as an LLMProvider's
// HarnessAuth does, without the subscription's headless token and credential
// bundle, which are one account's.
// +kubebuilder:validation:XValidation:rule="has(self.apiKeySecretRef) == (has(self.mode) && self.mode == 'APIKey')",message="apiKeySecretRef is the key auth mode APIKey hands the harness: it is required with mode APIKey and not allowed otherwise, as Crewlet reads a key under no other mode"
// +kubebuilder:validation:MinProperties=1
type PlatformLLMProviderAuth struct {
	// mode is how the harness signs in: APIKey, with apiKeySecretRef; Env, which
	// signs the harness in with env alone, as an LLMProvider's auth mode Env
	// does; or Subscription, which signs Hermes, Pi or OpenCode in with its
	// model provider's key in env. Unset is Subscription. Crewlet's `mode`.
	// +optional
	Mode HarnessAuthMode `json:"mode,omitempty"`

	// apiKeySecretRef is the Secret key holding the API key auth mode
	// APIKey hands the harness, in the key variable Crewlet's profile for it
	// names. Crewlet's `api_key`, a credential position.
	// +optional
	APIKeySecretRef NamespacedSecretKeyReference `json:"apiKeySecretRef,omitzero"`
}

// EngineLimits caps what a Company of a class may declare. The operator
// refuses to apply a company that exceeds a limit and reports it on the
// Company. A control plane should refuse such a request before it writes the
// Company; this is the cluster's defence in depth.
// +kubebuilder:validation:MinProperties=1
type EngineLimits struct {
	// maxSeats is the most Seats a Company may have. Unset is unlimited.
	// +optional
	// +kubebuilder:validation:Minimum=0
	MaxSeats *int32 `json:"maxSeats,omitempty"`

	// maxMCPServers is the most MCPServers a Company may have. Unset is
	// unlimited.
	// +optional
	// +kubebuilder:validation:Minimum=0
	MaxMCPServers *int32 `json:"maxMCPServers,omitempty"`
}

// TelemetrySettings sends the engine's traces and metrics to an OpenTelemetry
// collector. The engine reads its exporter configuration from the standard
// OTEL_* environment variables, which the operator sets from these fields;
// with an endpoint set, Crewlet exports metrics as well as traces, and the
// two cannot be turned off separately (OTEL_ names are the operator's, so
// OTEL_METRICS_EXPORTER cannot be set in env). A seat's executor run exports
// its traces to its own engine pod's listener, on loopback, with a token
// signed for its one run, and the engine forwards them to this collector with
// the headers below, which never enter the box.
type TelemetrySettings struct {
	// otlpEndpoint is the collector's OTLP/HTTP endpoint
	// (OTEL_EXPORTER_OTLP_ENDPOINT).
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && url(self).getScheme() in ['http', 'https']",message="otlpEndpoint must be an absolute http or https URL"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="otlpEndpoint may not hold a user name or password: a credential is named through a Secret, never written into an address"
	OTLPEndpoint string `json:"otlpEndpoint,omitempty"`

	// headersSecretRef is a Secret key holding the headers sent to the
	// collector, in the OTEL_EXPORTER_OTLP_HEADERS format
	// (key1=value1,key2=value2), usually to authenticate. The operator copies
	// the value into a Secret it owns in each Company's namespace and
	// references it from the pod; the value never appears in the pod
	// template. It is in the engine's environment, which code the tenant
	// runs in the pod can read, so it reaches every tenant of the class: use
	// a credential that may only write telemetry, scoped per tenant where
	// the collector allows it.
	// +optional
	HeadersSecretRef NamespacedSecretKeyReference `json:"headersSecretRef,omitzero"`
}

// PlatformMailSettings has each company's engine hand the mail it sends on
// the platform's behalf (an invitation, say) to a relay the platform runs,
// rather than send it itself. The operator mints a key for each company,
// gives it to the engine (Crewlet's platform_mail) and publishes it to the
// relay in a Secret of the relay's namespace, so the relay can tell which
// company each mail is from.
type PlatformMailSettings struct {
	// url is where each company's engine posts its platform mail, signed
	// with its company's key: Crewlet's platform_mail.url. The data pods
	// must reach it: under networkPolicy mode Isolated, name the relay's
	// pods in networkPolicy.egress.to. Every link a mail carries is built on
	// where people reach the company, so each company must be reached over
	// https on the default port, or its pods are held back.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && url(self).getScheme() in ['http', 'https'] && url(self).getHostname() != ''",message="url must be an absolute http or https URL"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@')",message="url may not hold a user name or password: the engine signs each mail with its company's key instead"
	// +kubebuilder:validation:XValidation:rule="!self.contains('?') && !self.contains('#')",message="url may not carry a query or a fragment: Crewlet refuses to start on one"
	URL string `json:"url,omitempty"`

	// allowedLinkDomains are the domains each company of the class may be
	// reached under: the host of its status.endpoints.dashboardBaseURL, which
	// every link a mail carries is built on and the relay accepts links to,
	// must be one of them or end in a dot and one of them. Whoever writes a
	// Company chooses that address, so the class bounds it: a company outside
	// them gets no key, and its pods are held back as they are. Each is a
	// domain of at least two labels whose last is not a number.
	// +required
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=253
	// +kubebuilder:validation:items:Pattern=`^([a-z0-9]([-a-z0-9]*[a-z0-9])?\.)+[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	// +kubebuilder:validation:XValidation:rule="self.all(d, !d.matches('[.][0-9]+$'))",message="allowedLinkDomains may not end in a numeric label: such a name is an address, which names no company's host"
	AllowedLinkDomains []string `json:"allowedLinkDomains,omitempty"`

	// keysNamespace is the relay's namespace. The operator keeps a Secret
	// there for each company, named <company namespace>.<company name> and
	// labelled crewlet.ai/notification-keys=true, that holds the keys the
	// relay accepts from the company, and deletes it with the Company.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?$`
	KeysNamespace string `json:"keysNamespace,omitempty"`

	// keyRotationSeconds is how long a company's engine signs with one key
	// before the operator rotates it. A rotation adds the new key to the
	// relay's Secret, gives it to the engine five minutes later, which
	// restarts the company's data pods, and removes the old key an hour
	// after every data pod runs with the new one. Unset, a key is replaced
	// only when its entry leaves the relay's Secret.
	// +optional
	// +kubebuilder:validation:Minimum=86400
	KeyRotationSeconds int32 `json:"keyRotationSeconds,omitempty"`
}

// EngineServiceAccount is what a class adds to the ServiceAccount the operator
// creates for each Company's engine pods.
// +kubebuilder:validation:MinProperties=1
type EngineServiceAccount struct {
	// annotations are added to the ServiceAccount, for a workload identity
	// that is bound through one: eks.amazonaws.com/role-arn for IRSA,
	// iam.gke.io/gcp-service-account for GKE Workload Identity. That is how
	// the engine reaches an S3 bucket when its Company names no
	// spec.objects.credentialsSecretRef. The same annotations go on every
	// company's ServiceAccount, so the identity is every tenant's: scope it
	// per tenant (a role per company, or a session policy limited to the
	// company's prefix), or give each Company keys of its own instead.
	// +optional
	// +kubebuilder:validation:MaxProperties=16
	Annotations map[string]string `json:"annotations,omitempty"`
}

// EngineService is what a class adds to the Service <company>-engine the
// operator creates in front of each Company's data pods, which the class's
// routes send to. It has no Crewlet field: the engine never sees its
// Service.
// +kubebuilder:validation:MinProperties=1
type EngineService struct {
	// annotations are added to the Service, for a load balancer controller
	// that reads a backend's settings from it. On GKE an Ingress takes its
	// health check from cloud.google.com/backend-config, naming a
	// BackendConfig in each company's namespace: point its check at port
	// 8080, path /ready, since the public port the webhooks' route sends to
	// answers 404 on every path it does not serve, / included.
	// +optional
	// +kubebuilder:validation:MaxProperties=16
	Annotations map[string]string `json:"annotations,omitempty"`
}

// RetentionSettings is who answers for a class's companies' backups.
type RetentionSettings struct {
	// backupOwner names whoever is responsible for backing up the companies'
	// data volumes; the engine warns while none is named. Crewlet's
	// retention.backup_owner. It may not hold a ${NAME} reference, which
	// Crewlet would expand from the pod's environment.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=256
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="backupOwner may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	BackupOwner string `json:"backupOwner,omitempty"`
}

// OperateSettings grants the operator a company engine's operate routes, which
// read how the company runs and write its backups, drain and limits, and never
// read its work: Crewlet's operate block
// (https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md). The
// operator mints one credential per company, in the Secret <company>-operate
// beside the engine, or, where the class's accessToken is None, in the Secret
// <company namespace>.<company>-operate in the operator's own namespace, under
// the key credential (OperateCredentialKey), and writes only its SHA-256 into
// the data pods' crewlet.yaml, so that file opens nothing. A seat pod serves no
// operate route.
type OperateSettings struct {
	// allowedSources are the address blocks the operator's pods call the
	// engine from, as the engine sees the caller. List the narrowest blocks
	// that hold only the operator's pods (their node pool's pod range, say),
	// never the whole pod network, which holds the data pod itself, whose tool
	// servers and sandbox runs reach its API at its own address, and under
	// networkPolicy mode None every workload of the cluster. The engine
	// answers every other caller as if the routes were not served. Crewlet's
	// operate.allowed_sources.
	// +required
	// +listType=set
	// +kubebuilder:validation:MinItems=1
	// +kubebuilder:validation:MaxItems=16
	// +kubebuilder:validation:items:MaxLength=43
	// +kubebuilder:validation:XValidation:rule="self.all(c, isCIDR(c) && cidr(c).prefixLength() > 0 && string(cidr(c).masked()) == c)",message="allowedSources must be canonical CIDRs such as 10.244.0.0/16 or fd00::/8, narrower than /0: a /0 lets every address call the operate routes"
	AllowedSources []string `json:"allowedSources,omitempty"`
}

// AccessTokenPolicy is whether a class's companies get an access token for
// their consumers.
// +kubebuilder:validation:Enum=Publish;None
type AccessTokenPolicy string

// The access token policies.
const (
	// AccessTokenPublish mints an access token per company, which holds
	// Crewlet's admin grant, and publishes it in the Secret the Company's
	// status.apiAccessSecretRef names.
	AccessTokenPublish AccessTokenPolicy = "Publish"
	// AccessTokenNone mints no access token and publishes none: the engine
	// knows the operator's own token alone.
	AccessTokenNone AccessTokenPolicy = "None"
)

// SecondFactor is whether the companies of a class must require a second factor
// of a person signing in with a password, or may let them sign in with the
// password alone. It maps onto Crewlet's api.auth.limits.second_factor
// (Required is `required`, Optional is `optional`).
// +kubebuilder:validation:Enum=Required;Optional
type SecondFactor string

// The second-factor postures.
const (
	// SecondFactorRequired holds every company of the class to a second
	// factor: everyone who signs in with a password also gives a code from an
	// authenticator app, and a person without one sets it up at their first
	// sign-in. A company's spec.signIn.requireSecondFactor false is refused.
	// It is Crewlet's default.
	SecondFactorRequired SecondFactor = "Required"
	// SecondFactorOptional lets a company of the class choose, with its
	// spec.signIn.requireSecondFactor, to let people sign in with a password
	// alone. A company that says nothing still requires one.
	SecondFactorOptional SecondFactor = "Optional"
)

// SignInSettings are the limits a class holds its companies' own sign-in policy
// (Company spec.signIn) within, Crewlet's api.auth.limits, and the issuer its
// companies may sign people in through. They are the platform's, since they
// bound how far a tenant may weaken how people sign in.
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:XValidation:rule="!has(self.acceptInsecure) || !self.acceptInsecure || (has(self.secondFactor) && self.secondFactor == 'Optional')",message="acceptInsecure applies to secondFactor Optional only: it acknowledges password-only sign-in and lifts nothing else, and set alone it has the engine warn of an insecure posture at every start about nothing"
// +kubebuilder:validation:XValidation:rule="!has(self.oidcIssuer) || !has(self.maxSessionLifetimeSeconds) || self.maxSessionLifetimeSeconds <= 604800",message="with oidcIssuer, maxSessionLifetimeSeconds may be at most 604800 (7 days): no sign-in through an issuer outlives a week without the person returning to it"
type SignInSettings struct {
	// secondFactor is whether every company of the class must require a
	// code from an authenticator app at a password sign-in (Required), or
	// may let people sign in with the password alone (Optional). Crewlet's
	// api.auth.limits.second_factor.
	//
	// Optional is refused by Crewlet on an address a browser reaches over
	// the network unless acceptInsecure acknowledges it, and the engine
	// judges that by where it is told people reach it, the Company's
	// status.endpoints.dashboardBaseURL: a host of localhost (in any case)
	// or a loopback IP, such as the http://localhost:8080 of a company
	// reached through kubectl port-forward, needs no acknowledgement, and
	// any other host does. A company of the class whose address needs one
	// it does not have keeps its engine's pods as they are, with
	// RuntimeReady=False InsecureSignInNotAcknowledged, rather than start
	// an engine that refuses to boot. The engine reads its limits only at
	// start, so a change to any of them restarts each company's data pod.
	// +optional
	// +default="Required"
	SecondFactor SecondFactor `json:"secondFactor,omitempty"`

	// acceptInsecure acknowledges that a company of the class lets people
	// sign in with a password alone on an address a browser reaches over
	// the network: it is what lets secondFactor Optional run there, and
	// applies to secondFactor Optional only. It lifts nothing else, plain
	// http on such an address included, which the engine warns of either
	// way. While it is set the engine logs a config_advisory line at WARN
	// at every start, saying the insecure sign-in settings are allowed at
	// its address, for as long as the class sets it. Crewlet's
	// api.auth.accept_insecure.
	// +optional
	AcceptInsecure *bool `json:"acceptInsecure,omitempty"`

	// minPasswordLength is the shortest password floor a company of the
	// class may set, from 12 to 256 characters. Unset is Crewlet's own 12.
	// Crewlet's api.auth.limits.min_password_length.
	// +optional
	// +kubebuilder:validation:Minimum=12
	// +kubebuilder:validation:Maximum=256
	MinPasswordLength int32 `json:"minPasswordLength,omitempty"`

	// maxSessionLifetimeSeconds is the longest a company of the class may
	// let a session live from sign-in, from an hour (3600) to 30 days
	// (2592000). Unset is 30 days. Crewlet's
	// api.auth.limits.max_session_lifetime.
	// +optional
	// +kubebuilder:validation:Minimum=3600
	// +kubebuilder:validation:Maximum=2592000
	MaxSessionLifetimeSeconds int32 `json:"maxSessionLifetimeSeconds,omitempty"`

	// maxIdleTimeoutSeconds is the longest a company of the class may let a
	// session sit unused, from 15 minutes (900) to 30 days (2592000). Unset
	// is 30 days. Crewlet's api.auth.limits.max_idle_timeout.
	// +optional
	// +kubebuilder:validation:Minimum=900
	// +kubebuilder:validation:Maximum=2592000
	MaxIdleTimeoutSeconds int32 `json:"maxIdleTimeoutSeconds,omitempty"`

	// maxStepUpSeconds is the longest a company of the class may let one
	// proof of identity authorise sensitive changes, from 5 minutes (300) to
	// a day (86400). Unset is a day. Crewlet's api.auth.limits.max_step_up.
	// +optional
	// +kubebuilder:validation:Minimum=300
	// +kubebuilder:validation:Maximum=86400
	MaxStepUpSeconds int32 `json:"maxStepUpSeconds,omitempty"`

	// maxIssuerGraceSeconds is the longest a company of the class may let a
	// session opened through its OpenID Connect issuer go on while the issuer
	// does not confirm it, from none (0) to a day (86400). Unset is a day. At
	// less than 4 hours (14400), a company that sets no issuerGraceSeconds of
	// its own is held to it. Crewlet's api.auth.limits.max_issuer_grace.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=86400
	MaxIssuerGraceSeconds *int32 `json:"maxIssuerGraceSeconds,omitempty"`

	// oidcIssuer is the OpenID Connect issuer a company of the class may sign
	// people in through, exactly as its ID tokens name it: an https URL with
	// no query, fragment or user information, in printable ASCII (an
	// internationalized host in its ASCII form). A company signs in through it
	// once its own spec.signIn.oidcClientID names its client there, and is
	// trusted for which person is at the keyboard and nothing else: the
	// company's people, seats and permissions stay its own. With it, a session
	// lives at most 7 days (maxSessionLifetimeSeconds 604800 at most, and the
	// engine's default). Crewlet's api.auth.oidc.issuer.
	// +optional
	// +kubebuilder:validation:MinLength=9
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:Pattern=`^[!-~]+$`
	// +kubebuilder:validation:XValidation:rule="isURL(self) && url(self).getScheme() == 'https' && url(self).getHostname() != '' && !self.contains('?') && !self.contains('#') && !self.contains('@')",message="oidcIssuer must be an https URL with a host and no query, fragment or user information, as OpenID Connect requires of an issuer"
	OIDCIssuer string `json:"oidcIssuer,omitempty"`

	// oidcOfflineAccess asks the issuer for the offline_access scope at every
	// sign-in, for an issuer that gives a refresh token only then: Crewlet asks
	// the issuer about each session every hour, and needs one to ask with. With
	// it, a session still ends once the person's account at the issuer is
	// closed, but not at a sign-out there that Crewlet never heard of. Unset is
	// false. Crewlet's api.auth.oidc.offline_access.
	// +optional
	OIDCOfflineAccess *bool `json:"oidcOfflineAccess,omitempty"`
}

// DictationSettings is how each company's data pod serves voice dictation from
// the engine's own recognizer: Crewlet's Tier A `dictation`. Each field left
// unset takes Crewlet's default, and a class that says nothing serves it.
// Allow the data pod about 400 MB more memory, and a fifth of a core per live
// dictation, where people dictate. A seat pod serves no dictation.
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:XValidation:rule="(has(self.idleSeconds) ? self.idleSeconds : 15) <= (has(self.sessionSeconds) ? self.sessionSeconds : 300)",message="idleSeconds (15 unset) may be no longer than sessionSeconds (300 unset): a dictation would end at its length before it could ever be idle that long"
type DictationSettings struct {
	// enabled switches dictation on the data pods; unset is on. Crewlet's
	// dictation.enabled.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// recognizerDir is a directory holding a recognizer prepared with
	// `crewlet speech prepare -dir`, which the engine reads and never writes.
	// A relative path is resolved against the store's directory,
	// /var/lib/crewlet/store on the data volume. Unset uses the recognizer
	// the published engine image carries, or downloads it on the first
	// dictation onto the data volume. At most 4096 bytes once the space
	// around it is trimmed, as Crewlet counts it. Crewlet's
	// dictation.recognizer_dir.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=4096
	// +kubebuilder:validation:XValidation:rule="size(bytes(self.trim())) <= 4096",message="recognizerDir may be at most 4096 bytes once trimmed: Crewlet counts dictation.recognizer_dir in bytes, so a character past ASCII counts as two to four"
	// +kubebuilder:validation:XValidation:rule="!self.matches('[$][{][A-Za-z_][A-Za-z0-9_]*[}]')",message="recognizerDir may not hold a ${NAME} reference: the operator refuses every one it did not write, since in many fields the engine resolves one from its own secret store and environment, which hold credentials that are not this object's to name"
	RecognizerDir string `json:"recognizerDir,omitempty"`

	// maxConcurrent is the most dictations a data pod transcribes at once,
	// from 1 to 1024; past it a person is told the engine is busy. Unset is
	// 4 per available core. Crewlet's dictation.max_concurrent.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=1024
	MaxConcurrent int32 `json:"maxConcurrent,omitempty"`

	// sessionSeconds is the longest single dictation, in seconds of time and
	// of audio, from 1 to 3600. Unset is 300. Crewlet's
	// dictation.session_seconds.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=3600
	SessionSeconds int32 `json:"sessionSeconds,omitempty"`

	// idleSeconds ends a dictation that sent no audio for this long, from 1
	// to 300, and no longer than sessionSeconds. Unset is 15, so a
	// sessionSeconds under 15 needs an idleSeconds too. Crewlet's
	// dictation.idle_seconds.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=300
	IdleSeconds int32 `json:"idleSeconds,omitempty"`
}

// ModuleSettings is where each company's data pod looks for the integrations
// its Integrations page offers to install: Crewlet's Tier A `modules`. What a
// company installed is in its own document and needs none of this. A seat pod
// offers none.
// +kubebuilder:validation:MinProperties=1
type ModuleSettings struct {
	// store is the container registry address of the signed list of modules
	// on offer, or none to offer no list: a module is then installed by its
	// address or as a file. Unset is Crewlet's own list,
	// ghcr.io/crewlet/integrations/store. Name a copy of it where the pods
	// cannot reach that; the copy keeps its signature, which the engine
	// checks. Crewlet's modules.store.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	// +kubebuilder:validation:Pattern=`^(none|[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]{1,5})?/[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*(/[a-z0-9]+((\.|_|__|-+)[a-z0-9]+)*)*(:[A-Za-z0-9_][A-Za-z0-9._-]{0,127})?)$`
	// +kubebuilder:validation:XValidation:rule="size(self.substring(self.indexOf('/') + 1).split(':')[0]) <= 255",message="store may name a repository of at most 255 characters after the registry's host, the most a registry takes"
	Store string `json:"store,omitempty"`
}

// EngineClassSpec is the defaults and guard rails a platform sets once for
// every Company that names the class, the way a StorageClass does for volumes.
// The data volume's floor and the data pods' startup window follow where the
// class keeps files (see DataStorage.size and DataPodSettings.startupSeconds):
// a company's object store cannot move under them, since Crewlet refuses to
// start a node that names another store than the one it recorded, so the
// backend a volume and a window were sized for is the one it runs with. Both
// floors on data.storage.size are of the volume's size, three quarters of
// which the operator states as the broker's limit, and no pod it runs builds
// a code cache, so what a filesystem keeps for itself moves neither
// (DataStorage.size gives the figures).
// +kubebuilder:validation:XValidation:rule="(has(self.objects) && has(self.objects.backend) && self.objects.backend == 'S3') || !has(self.data.storage.size) || !quantity(string(self.data.storage.size)).isLessThan(quantity('14Gi'))",message="data.storage.size must be at least 14Gi with objects.backend NATS: three quarters of the volume is the engine's event stream, and a fresh node of Crewlet reserves at least 11274289151 bytes of it for its state logs and the object store's bucket"
// +kubebuilder:validation:XValidation:rule="!has(self.data.startupSeconds) || !has(self.objects) || !has(self.objects.backend) || self.objects.backend != 'S3' || self.data.startupSeconds >= 1983",message="data.startupSeconds must be at least 1983 with objects.backend S3: every boot of a data pod probes the bucket, and Crewlet's bounds on the boot then add up to 1983 seconds, which a shorter window can cut short"
// +kubebuilder:validation:XValidation:rule="self.networkPolicy.mode != 'Isolated' || ((!has(self.exposure.webhooks.ingress) || has(self.exposure.webhooks.ingress.controllerNamespaces)) && (!has(self.exposure.api.ingress) || has(self.exposure.api.ingress.controllerNamespaces)) && (!has(self.exposure.artifacts) || !has(self.exposure.artifacts.ingress) || has(self.exposure.artifacts.ingress.controllerNamespaces)))",message="networkPolicy Isolated with an Ingress needs ingress.controllerNamespaces: without them the policy refuses everything the Ingress forwards"
// +kubebuilder:validation:XValidation:rule="!has(self.networkPolicy) || !has(self.networkPolicy.mode) || self.networkPolicy.mode != 'Isolated' || !has(self.exposure) || !has(self.exposure.webhooks) || !has(self.exposure.webhooks.mode) || self.exposure.webhooks.mode != 'External' || has(self.exposure.webhooks.external)",message="networkPolicy Isolated with External webhooks needs webhooks.external.forwarders: without them the policy refuses everything forwarded to the public port"
// +kubebuilder:validation:XValidation:rule="!has(self.exposure) || !has(self.exposure.webhooks) || !has(self.exposure.webhooks.external) || (has(self.networkPolicy) && has(self.networkPolicy.mode) && self.networkPolicy.mode == 'Isolated')",message="webhooks.external.forwarders apply to networkPolicy mode Isolated only: no other mode has a policy to admit them to"
// +kubebuilder:validation:XValidation:rule="!has(self.networkPolicy) || !has(self.networkPolicy.mode) || self.networkPolicy.mode != 'Isolated' || !has(self.exposure) || !has(self.exposure.artifacts) || !has(self.exposure.artifacts.mode) || self.exposure.artifacts.mode != 'External' || has(self.exposure.artifacts.external)",message="networkPolicy Isolated with External artifacts needs artifacts.external.forwarders: without them the policy refuses everything forwarded to the artifact port"
// +kubebuilder:validation:XValidation:rule="!has(self.exposure) || !has(self.exposure.artifacts) || !has(self.exposure.artifacts.external) || (has(self.networkPolicy) && has(self.networkPolicy.mode) && self.networkPolicy.mode == 'Isolated')",message="artifacts.external.forwarders apply to networkPolicy mode Isolated only: no other mode has a policy to admit them to"
// +kubebuilder:validation:XValidation:rule="!has(self.boxPods) || self.networkPolicy.mode == 'Isolated'",message="boxPods needs networkPolicy mode Isolated: the box pods' policy admits only the engine's own pods to a box, and only Isolated gives the engine pods a policy that lets them reach their boxes and the boxes reach them"
// +kubebuilder:validation:XValidation:rule="!has(self.boxPods) || (has(self.networkPolicy.egress) && has(self.networkPolicy.egress.exceptCIDRs))",message="boxPods needs networkPolicy.egress.exceptCIDRs: the cluster's pod, Service and node networks, which a box may never reach"
// +kubebuilder:validation:XValidation:rule="!has(self.email) || has(self.boxPods)",message="email needs boxPods: without pods of their own, agents run their commands in the engine's pod, where port 25 stays open for the mail itself, so a command could send an email that nothing has checked"
// +kubebuilder:validation:XValidation:rule="!has(self.email) || !has(self.data.resources) || !has(self.data.resources.limits) || !('memory' in self.data.resources.limits) || !quantity(string(self.data.resources.limits['memory'])).isLessThan(quantity('10Gi'))",message="email needs data.resources.limits.memory of at least 10Gi, and 12Gi leaves room for more than two checks at once of each model: a data pod opens each email in a process of its own and has two models check it beside everything else it does, and Crewlet takes no email on a node without the memory for that"
// +kubebuilder:validation:XValidation:rule="!has(self.accessToken) || self.accessToken != 'None' || has(self.operate)",message="accessToken None needs operate: with no access token published, the operator reads each engine's health, fleet and integrations through the operate routes alone"
// +kubebuilder:validation:XValidation:rule="!has(self.operate) || !has(self.exposure) || !has(self.exposure.api) || !has(self.exposure.api.mode) || self.exposure.api.mode == 'ClusterInternal' || has(self.exposure.trustedProxies)",message="operate with an API route (exposure.api mode Gateway or Ingress) needs exposure.trustedProxies: without them the engine reads the route's proxy as the caller of every routed request, which allowedSources may hold, and an Ingress cannot keep the operate routes off the route"
// +kubebuilder:validation:XValidation:rule="!has(self.backup) || has(self.operate)",message="backup needs operate: the operator asks each engine for a backup through its operate routes"
// +kubebuilder:validation:XValidation:rule="!has(self.engineBackup) || !has(self.engineBackup.offsite) || !has(self.objects) || !has(self.objects.s3) || self.objects.s3.bucket.trim() != self.engineBackup.offsite.s3.bucket.trim() || !(self.objects.s3.prefix + 'files/').startsWith(self.engineBackup.offsite.s3.prefix) || ((has(self.objects.s3.endpoint) ? self.objects.s3.endpoint.trim() : \"\") + '\\n').replace('/\\n', '\\n') != ((has(self.engineBackup.offsite.s3.endpoint) ? self.engineBackup.offsite.s3.endpoint.trim() : \"\") + '\\n').replace('/\\n', '\\n')",message="engineBackup.offsite.s3's prefix may not start the names objects.s3 gives the companies' files in the same bucket: Crewlet refuses to start on it, since a data pod could take live files for copies of its own and remove them; give the backups a bucket of their own, or a prefix such as backups/{{namespace}}/{{name}}/"
type EngineClassSpec struct {
	// allowedNamespaces selects, by their labels, the namespaces whose
	// Companies may run with this class, as a Gateway's
	// allowedRoutes.namespaces.selector does; a Company in any other
	// namespace is not accepted (Accepted=False, ClassNotAllowed). Unset, or
	// an empty selector, admits every namespace.
	//
	// Running with a class is a privilege, and any subject that may write a
	// Company may name any class: the class carries the platform's Secrets
	// it references (platform model keys, telemetry headers, env values)
	// into each of its companies' namespaces and engines, its workload
	// identity onto the engine ServiceAccount, and its scheduling onto the
	// platform's nodes. A class with any of those should name the
	// namespaces it is for. To select namespaces by name, match the label
	// kubernetes.io/metadata.name, which the API server sets on every
	// namespace.
	// +optional
	AllowedNamespaces *metav1.LabelSelector `json:"allowedNamespaces,omitempty"`

	// engine is the engine image, and the settings it runs with that have no
	// field of their own.
	// +required
	Engine EngineSettings `json:"engine,omitzero"`

	// data sizes the pods that hold each company's estate.
	// +required
	Data DataPodSettings `json:"data,omitzero"`

	// seatPools is whether each company may run seats on stateless pods of
	// its own, and how many.
	// +optional
	// +default={"policy": "Forbidden"}
	SeatPools SeatPoolSettings `json:"seatPools,omitzero"`

	// stream is how each company's event stream runs.
	// +optional
	// +default={"mode": "Embedded"}
	Stream StreamSettings `json:"stream,omitzero"`

	// objects is where each company's files are kept.
	// +optional
	// +default={"backend": "NATS"}
	Objects ObjectSettings `json:"objects,omitzero"`

	// exposure is how each company is reached from outside its namespace.
	// +optional
	// +default={"webhooks": {"mode": "None"}, "api": {"mode": "ClusterInternal"}, "artifacts": {"mode": "None"}}
	Exposure ExposureSettings `json:"exposure,omitzero"`

	// networkPolicy is the NetworkPolicy the operator puts around each
	// company's engine pods.
	// +optional
	// +default={"mode": "Isolated"}
	NetworkPolicy NetworkPolicySettings `json:"networkPolicy,omitzero"`

	// boxPods has each company's engine start its executor boxes as pods in
	// the Company's own namespace, instead of on the engine pods: the
	// operator grants the engine the box pods there, and an admission
	// policy holds every box pod to the class's shape (ADR-0016, docs/reference/box-pods.md). One Company of a
	// namespace may run box pods. Unset, boxes run in the engine pod.
	// +optional
	BoxPods BoxPodsSettings `json:"boxPods,omitzero"`

	// email offers each company email for its agents: an address for every
	// agent, at a mail server inside the company's own engine, which other mail
	// servers reach at a load balancer of its own. `email: {}` offers it.
	// Unset, the operator makes nothing for it and refuses a Company's
	// spec.email. It needs boxPods. Setting or removing it restarts each
	// company's data pod, which no company's own switch ever does.
	// +optional
	Email *EmailSettings `json:"email,omitempty"`

	// podTemplate is what is added to every engine pod.
	// +optional
	PodTemplate EnginePodTemplate `json:"podTemplate,omitzero"`

	// serviceAccount is what is added to each company's engine
	// ServiceAccount.
	// +optional
	ServiceAccount EngineServiceAccount `json:"serviceAccount,omitzero"`

	// service is what is added to each company's engine Service, which the
	// class's routes send to.
	// +optional
	Service EngineService `json:"service,omitzero"`

	// platformLLMProviders are model providers the platform offers to
	// companies that opt in.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=16
	PlatformLLMProviders []PlatformLLMProvider `json:"platformLLMProviders,omitempty"`

	// limits caps what a company may declare.
	// +optional
	Limits EngineLimits `json:"limits,omitzero"`

	// telemetry sends the engine's traces to a collector. Unset exports
	// nothing.
	// +optional
	Telemetry TelemetrySettings `json:"telemetry,omitzero"`

	// platformMail hands each company's platform mail to a relay the
	// platform runs. Unset, the engine is given no relay and the operator
	// mints no key.
	// +optional
	PlatformMail PlatformMailSettings `json:"platformMail,omitzero"`

	// retention is who answers for backups.
	// +optional
	Retention RetentionSettings `json:"retention,omitzero"`

	// signIn are the limits each company's own sign-in policy is held
	// within. Unset, every company requires a second factor, as Crewlet does
	// by default, and may set its other values anywhere in Crewlet's ranges.
	// +optional
	SignIn SignInSettings `json:"signIn,omitzero"`

	// dictation is how each company's data pod serves voice dictation.
	// Unset, it serves it on Crewlet's defaults. The engine reads it only at
	// start, so a change restarts each company's data pod.
	// +optional
	Dictation DictationSettings `json:"dictation,omitzero"`

	// modules is where each company's data pod looks for the integrations on
	// offer. Unset, it reads Crewlet's own list. The engine reads it only at
	// start, so a change restarts each company's data pod.
	// +optional
	Modules ModuleSettings `json:"modules,omitzero"`

	// operate grants the operator each company engine's operate routes:
	// Crewlet's Tier A operate block. Unset, the engine serves no operate
	// route. The engine reads it only at start, so a change restarts each
	// company's data pod.
	// +optional
	Operate OperateSettings `json:"operate,omitzero"`

	// accessToken is whether each company's engine gets a token for its
	// consumers beside the operator's own: Publish, the default, mints one
	// and publishes it with the API's address in the Secret the Company's
	// status.apiAccessSecretRef names; None mints and publishes none, so no
	// bearer token but the operator's opens the engine's API, and the
	// company's first person comes from its founder seed (spec.founder).
	// The operator then reads each engine's health, fleet and integrations
	// through the operate routes, so None needs spec.operate. Crewlet's
	// api.auth.tokens. A change restarts each company's data pod.
	// +optional
	// +default="Publish"
	AccessToken AccessTokenPolicy `json:"accessToken,omitempty"`

	// keyring is where each company's engine keyring is kept. Unset, or
	// source Secret, it is the Secret <company>-keyring holding the keys,
	// which the operator renders into the engine's crewlet.yaml (Crewlet's
	// secrets.keys). Source Vault keeps each key only as Vault transit
	// ciphertext, which the engine unwraps at start (Crewlet's
	// secrets.vault). The engine reads it only at start, so a change
	// restarts each company's pods.
	// +optional
	Keyring KeyringSettings `json:"keyring,omitzero"`

	// backup has the operator take each company's backups on a schedule
	// through the operate routes, so it needs spec.operate, and hand each one
	// to the shipper it names, which moves it off the engine's node. Each
	// Company reports how old its newest shipped backup is (status.backup,
	// BackupCurrent). Unset, the operator takes none. Setting or removing it
	// restarts each company's data pod in a class with no engineBackup.
	// +optional
	Backup BackupSettings `json:"backup,omitzero"`

	// engineBackup is the schedule each company's data pod backs itself up on,
	// onto its own data volume, and the bucket it copies each backup to. Unset,
	// it does so on Crewlet's defaults and copies them nowhere, except in a
	// class whose spec.backup has the operator take the backups: there it takes
	// none of its own, whose copies could leave the operator's next one no room.
	// The engine reads it only at start, so a change restarts each company's
	// data pod.
	// +optional
	EngineBackup EngineBackupSettings `json:"engineBackup,omitzero"`
}

// KeyringSource is where a company's engine keyring is kept.
// +kubebuilder:validation:Enum=Secret;Vault
type KeyringSource string

const (
	// KeyringSourceSecret keeps the keys in the Secret <company>-keyring,
	// which the operator generates once and renders into the engine's
	// crewlet.yaml.
	KeyringSourceSecret KeyringSource = "Secret"
	// KeyringSourceVault keeps each key only as Vault transit ciphertext in
	// the Secret <company>-keyring: the operator asks Vault for wrapped data
	// keys and never sees a key, and the engine unwraps them at start.
	KeyringSourceVault KeyringSource = "Vault"
)

// KeyringSettings is where a class's companies keep their engine keyring.
// +kubebuilder:validation:MinProperties=1
// +kubebuilder:validation:XValidation:rule="(has(self.source) && self.source == 'Vault') == has(self.vault)",message="vault is set exactly when source is Vault"
type KeyringSettings struct {
	// source is Secret, the default, or Vault.
	// +optional
	// +default="Secret"
	Source KeyringSource `json:"source,omitempty"`

	// vault is the Vault each company's keyring is wrapped in, with source
	// Vault.
	// +optional
	Vault VaultKeyring `json:"vault,omitzero"`
}

// VaultKeyring is how the operator and each company's engine reach Vault,
// and the names of each company's roles and transit key there. Each name may
// use {{namespace}}, {{name}} and {{uid}}, replaced by the Company's; once
// replaced, each is at most 255 characters, Crewlet's bound, or the Company's
// pods are held with KeyringNamesRefused.
//
// {{uid}} changes when a Company is deleted with deletionPolicy Retain and
// created again under its name: a transit key or engine role named by it is
// then another one, and the retained keyring Secret, wrapped under the old
// key, no longer opens. {{namespace}}.{{name}} names the same company again.
//
// The operator logs in as operatorRole with its own projected service
// account token (audience vault) and asks transit/datakey/wrapped/<key>
// (bits 256) for each keyring entry: Vault returns ciphertext only. The
// engine logs in as engineRole with a projected token of its pod's service
// account, <company>-engine, also audience vault, and decrypts each entry at
// start. Under networkPolicy mode Isolated, name Vault (or the relay in front
// of it) in networkPolicy.egress.to.
type VaultKeyring struct {
	// address is Vault's base URL, which the operator and the engine both
	// reach: Crewlet's secrets.vault.address. Vault's answers carry key
	// material only to the engine, but every call carries a token, so it is
	// https.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	// +kubebuilder:validation:XValidation:rule="isURL(self) && url(self).getScheme() == 'https' && url(self).getHostname() != ''",message="address must be an absolute https URL"
	// +kubebuilder:validation:XValidation:rule="!self.matches('^[^:/?#]+://[^/?#]*@') && !self.contains('?') && !self.contains('#')",message="address may not hold a user name, a password, a query or a fragment"
	Address string `json:"address,omitempty"`

	// caBundle is the PEM bundle Vault's certificate is verified against,
	// for the operator and the engine. Unset, both trust the system's roots.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=65536
	// +kubebuilder:validation:XValidation:rule="self.contains('-----BEGIN CERTIFICATE-----')",message="caBundle must hold PEM certificates"
	CABundle string `json:"caBundle,omitempty"`

	// authMount is the JWT or Kubernetes auth mount both log in at, without
	// auth/: Crewlet's secrets.vault.auth_mount.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`
	AuthMount string `json:"authMount,omitempty"`

	// engineRole is the role each company's engine logs in as: Crewlet's
	// secrets.vault.role. It binds the service account
	// system:serviceaccount:<engine namespace>:<company>-engine, audience
	// vault, and its policy needs update on <transitMount>/decrypt/<transitKey>
	// and nothing else. One role per company, so it names the company.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^([A-Za-z0-9._-]|\{\{(namespace|name|uid)\}\})+$`
	// +kubebuilder:validation:XValidation:rule="self.contains('{{uid}}') || self.contains('{{name}}.{{namespace}}') || self.contains('{{namespace}}.{{name}}')",message="engineRole must contain {{uid}}, or {{name}} and {{namespace}} joined by a '.', so that no two companies share it: names and namespaces hold '-', so {{namespace}}-{{name}} is team-a-b-web for both team-a/b-web and team-a-b/web"
	EngineRole string `json:"engineRole,omitempty"`

	// operatorRole is the role the operator logs in as for each company. Its
	// policy needs update on <transitMount>/datakey/wrapped/<transitKey>,
	// and never decrypt.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^([A-Za-z0-9._-]|\{\{(namespace|name|uid)\}\})+$`
	OperatorRole string `json:"operatorRole,omitempty"`

	// transitMount is the transit secrets engine's mount path: Crewlet's
	// secrets.vault.transit_mount. Unset, it is transit.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=255
	// +kubebuilder:validation:Pattern=`^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$`
	TransitMount string `json:"transitMount,omitempty"`

	// transitKey is the transit key each company's entries are wrapped
	// under: Crewlet's secrets.vault.transit_key. One key per company, so it
	// names the company.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^([A-Za-z0-9._-]|\{\{(namespace|name|uid)\}\})+$`
	// +kubebuilder:validation:XValidation:rule="self.contains('{{uid}}') || self.contains('{{name}}.{{namespace}}') || self.contains('{{namespace}}.{{name}}')",message="transitKey must contain {{uid}}, or {{name}} and {{namespace}} joined by a '.', so that no two companies share it: names and namespaces hold '-', so {{namespace}}-{{name}} is team-a-b-web for both team-a/b-web and team-a-b/web"
	TransitKey string `json:"transitKey,omitempty"`
}

// EngineClassStatus is what the operator observed about an EngineClass.
// +kubebuilder:validation:MinProperties=1
type EngineClassStatus struct {
	// conditions has Accepted: whether the objects the class names in other
	// namespaces exist, and its engine settings hold no reference, which its
	// schema cannot check. It is False with
	// SecretNotFound when a Secret or key the class references does not
	// exist, GatewayAPINotInstalled when it routes through Gateways on a
	// cluster without the Gateway API, GatewayNotFound when a Gateway a
	// route names with its namespace does not exist, and ReferenceNotAllowed
	// when an engine setting holds a ${NAME} reference. Companies of a class
	// that is not accepted still run,
	// and report what the problem does to them on their own conditions.
	// +optional
	// +listType=map
	// +listMapKey=type
	// +kubebuilder:validation:MaxItems=8
	Conditions []metav1.Condition `json:"conditions,omitempty"`

	// observedGeneration is the metadata.generation this status describes.
	// +optional
	// +kubebuilder:validation:Minimum=1
	ObservedGeneration int64 `json:"observedGeneration,omitempty"`
}

// EngineClass is a platform's defaults and guard rails for running Crewlet
// engines: the image, the size of the data pods, how companies are exposed,
// and limits. A Company names one in spec.engineClassName; a platform that
// hosts many tenants usually writes one class for each service tier it
// offers them.
//
// Anyone who may write a Company may name any class; a class admits the
// namespaces its spec.allowedNamespaces selects, and no others.
//
// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=ec,categories=crewlet
// +kubebuilder:printcolumn:name="Image",type=string,JSONPath=`.spec.engine.image`
// +kubebuilder:printcolumn:name="Webhooks",type=string,JSONPath=`.spec.exposure.webhooks.mode`
// +kubebuilder:printcolumn:name="Accepted",type=string,JSONPath=`.status.conditions[?(@.type=="Accepted")].status`
// +kubebuilder:printcolumn:name="Age",type=date,JSONPath=`.metadata.creationTimestamp`
type EngineClass struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is the standard object metadata.
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec is the class's desired state.
	// +required
	Spec EngineClassSpec `json:"spec,omitzero"`

	// status is the class's observed state.
	// +optional
	Status EngineClassStatus `json:"status,omitzero"`
}

// +kubebuilder:object:root=true

// EngineClassList contains a list of EngineClass.
type EngineClassList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []EngineClass `json:"items"`
}

func init() {
	SchemeBuilder.Register(func(s *runtime.Scheme) error {
		s.AddKnownTypes(SchemeGroupVersion, &EngineClass{}, &EngineClassList{})
		return nil
	})
}
