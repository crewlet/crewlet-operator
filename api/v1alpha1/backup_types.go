package v1alpha1

import (
	corev1 "k8s.io/api/core/v1"
	networkingv1 "k8s.io/api/networking/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// BackupSettings has the operator take each company's backups on a schedule
// and hand every one to a shipper of the platform's choosing. Through the
// operate grant (spec.operate) the operator asks the company's first data pod
// for a backup, POST /operate/v1/backup, which the engine writes on its own
// data volume under Crewlet's operate.backup_dir; it then runs the shipper as
// a Job on that pod's node, with that volume's backup directory mounted, to
// move the backup off the node. The shipper's exit says whether it did. Before
// asking, the operator checks that the engine announces the operate.backup
// feature; BackupCurrent says Unsupported where it does not.
// +kubebuilder:validation:XValidation:rule="self.maxAgeSeconds > self.intervalSeconds",message="maxAgeSeconds must be longer than intervalSeconds: a backup taken on time would otherwise already be too old"
type BackupSettings struct {
	// intervalSeconds is how long after the operator last asked for a backup
	// it asks again: at least 15 minutes, at most a week. A backup that could
	// not be taken or shipped is tried again after a quarter of the
	// interval, and never sooner than 15 minutes: one taken but not shipped
	// is shipped again by a new Job, and a new one is asked for only once it
	// is shipped (or its shipper finds it gone). A Company's first backup is
	// due at an instant of the interval its UID decides (status.backup's
	// firstDueTime), so the Companies a class turns backups on for at once
	// are spread over the interval.
	// +required
	// +kubebuilder:validation:Minimum=900
	// +kubebuilder:validation:Maximum=604800
	IntervalSeconds int32 `json:"intervalSeconds,omitempty"`

	// maxAgeSeconds is how old the newest backup the shipper shipped may be,
	// counted from when the engine took it, before the Company's
	// BackupCurrent condition turns False (Stale, or NeverShipped while none
	// was): longer than intervalSeconds, at most 30 days.
	// +required
	// +kubebuilder:validation:Minimum=1800
	// +kubebuilder:validation:Maximum=2592000
	MaxAgeSeconds int32 `json:"maxAgeSeconds,omitempty"`

	// shipper is what each backup's Job runs.
	// +required
	Shipper BackupShipper `json:"shipper,omitzero"`
}

// BackupShipper is the container that moves one company's backups off its
// node. The operator runs it in the namespace the engine runs in, on the
// node of the engine's first data pod, as the engine's user and group, with
// the data volume's backup directory, and nothing else of the volume,
// mounted at the path CREWLET_BACKUP_DIR names. Every backup the engine
// finished there is a directory holding manifest.json, which the engine
// writes last. The shipper ships each one and removes it once shipped. A
// Job started for a backup, which CREWLET_BACKUP_TAKEN_AT names by its
// manifest's taken_at verbatim as the engine answered it (RFC 3339), exits 0
// once that one is shipped; a Job that only drains a full directory, with no
// CREWLET_BACKUP_TAKEN_AT, exits 0 once every one is. Any other exit is a
// failed backup, and 3 says no backup taken then is on the volume, so the
// operator asks the engine for a new one instead of shipping that one again. A
// shipper Job is stopped where the data pod is pending or placed on another
// node, which could not attach the volume the shipper holds. It
// runs as the ServiceAccount <company>-backup, which the operator creates
// with serviceAccountAnnotations and no token mounted: a platform grants it
// the shipper's destination through its cloud's workload identity, never
// a credential in env. Besides env it gets CREWLET_COMPANY, the Company's
// name, and CREWLET_NAMESPACE, the namespace it runs in.
type BackupShipper struct {
	// image is the shipper's image, by tag or, better, by digest.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=512
	Image string `json:"image,omitempty"`

	// env is the shipper's own configuration, such as where it ships to:
	// values only, never a credential, and no name starting CREWLET_, which
	// are the operator's.
	// +optional
	// +listType=map
	// +listMapKey=name
	// +kubebuilder:validation:MaxItems=32
	Env []BackupShipperEnvVar `json:"env,omitempty"`

	// serviceAccountAnnotations are the annotations of the <company>-backup
	// ServiceAccount the shipper runs as, such as the one that binds it to a
	// cloud identity. Where a cloud binds an identity to a namespace and
	// ServiceAccount by its own record instead, the platform makes that
	// record for each Company's account.
	// +optional
	// +kubebuilder:validation:MaxProperties=16
	ServiceAccountAnnotations map[string]string `json:"serviceAccountAnnotations,omitempty"`

	// resources are the shipper container's requests and limits, which count
	// towards the namespace's quota beside the engine's. Unset, the
	// namespace's defaults apply.
	// +optional
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// egress is where the shipper's pod may connect to: the NetworkPolicy
	// the operator writes for it admits nothing in and these rules out.
	// List the cluster's DNS, the destination (an object store's addresses
	// on 443, say) and the cloud's workload identity endpoint. Unset, the
	// pod may connect nowhere.
	// +optional
	// +listType=atomic
	// +kubebuilder:validation:MaxItems=16
	Egress []networkingv1.NetworkPolicyEgressRule `json:"egress,omitempty"`

	// activeDeadlineSeconds bounds one Job: a shipper still running after it
	// is stopped, and its backup is tried again later. Unset, one hour.
	// +optional
	// +kubebuilder:validation:Minimum=300
	// +kubebuilder:validation:Maximum=86400
	ActiveDeadlineSeconds int32 `json:"activeDeadlineSeconds,omitempty"`
}

// BackupShipperEnvVar is one environment variable of the shipper, by value.
type BackupShipperEnvVar struct {
	// name is the variable's name.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=128
	// +kubebuilder:validation:Pattern=`^[A-Za-z_][A-Za-z0-9_]*$`
	// +kubebuilder:validation:XValidation:rule="!self.startsWith('CREWLET_')",message="a shipper's env may not name a variable starting CREWLET_: the operator sets those"
	Name string `json:"name,omitempty"`

	// value is the variable's value.
	// +required
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=1024
	Value string `json:"value,omitempty"`
}

// EngineBackupSettings is the schedule each company's data pod backs itself up
// on: Crewlet's Tier A `backup`. The engine writes each copy, verified, on the
// data volume, under /var/lib/crewlet/store/backups. That keeps its logs trimmed
// and gives the company something to go back to, and is lost with the volume
// unless offsite copies it to a bucket, or spec.backup has the operator move
// backups off. The oldest copies go before the volume runs short, and one it has
// no room for is skipped. Each field left unset takes Crewlet's default.
// +kubebuilder:validation:MinProperties=1
type EngineBackupSettings struct {
	// enabled switches the schedule; unset is on. Crewlet's backup.enabled.
	// +optional
	Enabled *bool `json:"enabled,omitempty"`

	// intervalSeconds is how old the newest copy may be before the data pod
	// takes another, from half an hour to twelve hours: half of the 24 hours
	// past which the engine stops trimming its logs (Crewlet's
	// stream.tracker_retention.backup_max_age, which the operator leaves at its
	// default), so one missed run is no late backup. Unset is six hours.
	// Crewlet's backup.interval.
	// +optional
	// +kubebuilder:validation:Minimum=1800
	// +kubebuilder:validation:Maximum=43200
	IntervalSeconds int32 `json:"intervalSeconds,omitempty"`

	// keepLast is how many of the newest copies are kept, from 1 to 100. Unset
	// is 2. Crewlet's backup.keep_last.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	KeepLast int32 `json:"keepLast,omitempty"`

	// keepDaily is of how many days (UTC), the newest that have a copy, the
	// last one is kept beside keepLast, from 0 to 366. Unset is 3. Crewlet's
	// backup.keep_daily.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=366
	KeepDaily *int32 `json:"keepDaily,omitempty"`

	// offsite is the bucket each finished backup is copied to as well, so that
	// a company outlives its data volume. Unset copies them nowhere, and with
	// enabled false there is none to copy. Crewlet's backup.offsite.
	// +optional
	Offsite EngineBackupOffsite `json:"offsite,omitzero"`
}

// EngineBackupOffsite is the bucket a class's data pods copy their backups to.
// Each pod keeps to its own part of it, <prefix><company>-data-0/, and removes
// there what it put there. A bucket that cannot be reached stops no pod: the
// engine tries it again and says why (its log's backup_copy_failed).
// +kubebuilder:validation:XValidation:rule="bytes(self.s3.prefix).size() + 50 * ((self.s3.prefix.size() - self.s3.prefix.replace('{{namespace}}', \"\").size()) / 13) + 39 * ((self.s3.prefix.size() - self.s3.prefix.replace('{{name}}', \"\").size()) / 8) + 29 * ((self.s3.prefix.size() - self.s3.prefix.replace('{{uid}}', \"\").size()) / 7) <= 512",message="s3.prefix may come to at most 512 bytes once expanded, counting each {{namespace}} as 63, each {{name}} as 47 and each {{uid}} as 36: Crewlet refuses to start on a longer backup.offsite.s3.prefix, which leaves a backup's own names too little of a key; use fewer variables or fewer characters"
type EngineBackupOffsite struct {
	// s3 is the bucket, best one of its own in an account of its own: what is
	// there holds every sealed credential of each company. Each Company names its
	// keys (spec.engineBackup.credentialsSecretRef). Crewlet's backup.offsite.s3.
	// +required
	S3 S3BucketSettings `json:"s3,omitzero"`

	// keepLast is how many of a data pod's newest copies are kept there, from 1
	// to 100. Unset is 4. Crewlet's backup.offsite.keep_last.
	// +optional
	// +kubebuilder:validation:Minimum=1
	// +kubebuilder:validation:Maximum=100
	KeepLast int32 `json:"keepLast,omitempty"`

	// keepDaily is of how many days (UTC), the newest that have a copy, the
	// last one is kept there beside keepLast, from 0 to 366. Unset is 14.
	// Crewlet's backup.offsite.keep_daily.
	// +optional
	// +kubebuilder:validation:Minimum=0
	// +kubebuilder:validation:Maximum=366
	KeepDaily *int32 `json:"keepDaily,omitempty"`
}

// CompanyEngineBackup is a company's own access to the bucket its class has its
// backups copied to.
// +kubebuilder:validation:MinProperties=1
type CompanyEngineBackup struct {
	// credentialsSecretRef is a Secret, in the Company's namespace, holding the
	// keys accessKeyID and secretAccessKey (S3AccessKeyIDKey,
	// S3SecretAccessKeyKey) the engine reaches the bucket with: Crewlet's
	// backup.offsite.s3.access_key_id and secret_access_key. Used only while the
	// class sets engineBackup.offsite.
	//
	// All spec.objects.credentialsSecretRef says of its keys holds for these: issue
	// them per company, for the company's own prefix alone (the class's
	// engineBackup.offsite.s3.prefix, expanded); unset uses the pod's own
	// identity; and neither may hold a ${NAME} reference (RuntimeReady=False
	// BackupCredentialsInvalid).
	// +optional
	CredentialsSecretRef SecretReference `json:"credentialsSecretRef,omitzero"`
}

// BackupStatus is what became of a company's scheduled backups.
// +kubebuilder:validation:MinProperties=1
type BackupStatus struct {
	// firstDueTime is when the Company's first backup is due: the instant of
	// the interval its UID decides, recorded once its class takes backups
	// for it and cleared once the class takes none.
	// +optional
	FirstDueTime *metav1.Time `json:"firstDueTime,omitempty"`

	// lastAttemptTime is when the operator last asked the engine for a
	// backup, or ran a shipper again for one taken but not shipped,
	// whatever came of it. Cleared with firstDueTime once the class takes
	// no backups, so a class that takes them again spreads its Companies
	// over the interval rather than finding each due at once.
	// +optional
	LastAttemptTime *metav1.Time `json:"lastAttemptTime,omitempty"`

	// lastTakenAt is when the engine took the newest backup the operator
	// asked for: its manifest's taken_at, verbatim as the engine answered
	// it (RFC 3339, to the engine's fraction of a second), which a Job that
	// ships that backup again is given to find it by.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=64
	LastTakenAt string `json:"lastTakenAt,omitempty"`

	// lastSuccessfulTime is when the engine took the newest backup the
	// shipper shipped: the age BackupCurrent measures.
	// +optional
	LastSuccessfulTime *metav1.Time `json:"lastSuccessfulTime,omitempty"`

	// lastFailureTime is when the last backup that could not be taken or
	// shipped failed; lastFailure says why.
	// +optional
	LastFailureTime *metav1.Time `json:"lastFailureTime,omitempty"`

	// lastFailure says why the last backup that failed did.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=2048
	LastFailure string `json:"lastFailure,omitempty"`

	// job is the shipper Job of the newest backup.
	// +optional
	// +kubebuilder:validation:MinLength=1
	// +kubebuilder:validation:MaxLength=63
	Job string `json:"job,omitempty"`
}

// ConditionBackupCurrent reports whether the newest backup the shipper
// shipped is younger than the class's backup.maxAgeSeconds. A Company reports
// it only while its class sets spec.backup. It does not count towards Ready:
// a company without a recent backup still runs, and the condition is what an
// alert reads.
const ConditionBackupCurrent = "BackupCurrent"

// The reasons of BackupCurrent.
const (
	// ReasonBackupCurrent is BackupCurrent=True: the newest shipped backup
	// is younger than backup.maxAgeSeconds.
	ReasonBackupCurrent = "Current"

	// ReasonBackupStale is BackupCurrent=False: the newest shipped backup
	// is older than backup.maxAgeSeconds.
	ReasonBackupStale = "Stale"

	// ReasonBackupNeverShipped is BackupCurrent=False: no backup was shipped
	// yet, and the Company is older than backup.maxAgeSeconds.
	ReasonBackupNeverShipped = "NeverShipped"

	// ReasonBackupNotYetShipped is BackupCurrent=Unknown: no backup was
	// shipped yet, and the Company is younger than backup.maxAgeSeconds.
	ReasonBackupNotYetShipped = "NotYetShipped"

	// ReasonBackupUnsupported is BackupCurrent=False: the engine announces no
	// operate.backup feature, so it cannot take a backup, and no backup it
	// shipped is younger than backup.maxAgeSeconds.
	ReasonBackupUnsupported = "Unsupported"
)
