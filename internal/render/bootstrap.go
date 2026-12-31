package render

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math"
	"net"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"

	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	"sigs.k8s.io/yaml"

	"github.com/crewlet/crewlet-operator/api/v1alpha1"
)

// What an engine pod looks like from the inside. The runtime reconciler
// mounts the volume and opens the ports the documents name, so they are
// constants the two share rather than strings each spells.
const (
	// DataDir is where a data pod's volume is mounted, and a seat pod's
	// scratch emptyDir. A data pod keeps its store, its snapshots and the
	// event stream under it; a seat pod its scratch store.
	DataDir = "/var/lib/crewlet"
	// SandboxDir is where every engine pod's sandboxes emptyDir is mounted,
	// a data pod's and a seat pod's alike: where Crewlet makes the boxes of
	// the executor runs it places on the pod itself (its direct cell,
	// providers.sandbox.local.state_dir), a directory each, holding the
	// run's home, its checkout and whatever it installs and builds. It is a
	// volume of its own, so that the boxes have a limit of their own
	// (DefaultSandboxSizeLimit) that bounds nothing else and that nothing
	// else shares, and it is under neither of the obvious places:
	//   - DataDir: on a data pod that is the company's estate, three
	//     quarters of it reserved for the event stream (store_max_bytes)
	//     and the rest the store's and its snapshots', so a run that filled
	//     it would stop the store and the broker, and the whole company with
	//     them. A box is scratch besides: its run is a process of the pod
	//     and ends with it, and Crewlet carries the run's round on in a
	//     fresh run either way. The emptyDir keeps the box through a restart
	//     of the engine's container, so the fresh run carries on in it, its
	//     working tree as the lost one left it, and goes with the pod, whose
	//     replacement has the fresh run start in a fresh box, from what the
	//     lost one pushed (engine_restarted, box_gone). A volume that
	//     outlived the pod would keep that working tree only by giving every
	//     engine pod, a seat pod too, a volume claim of its own.
	//   - HOME, under which Crewlet keeps its boxes by default
	//     (~/.crewlet/sandboxes): an engine pod's HOME is on its scratch
	//     volume, whose limit is sized for what the processes the engine
	//     runs write outside a box (DefaultScratchSizeLimit), and a box's
	//     checkout would evict the pod at it.
	//
	// The volume holds a run's box, not every write the run makes: Crewlet
	// confines a seat's Direct run to nothing, and only points its temporary
	// directories into the box, so a command that names /tmp or the
	// engine's home outright writes to the pod's scratch volume, and one
	// that names a path under DataDir writes to a data pod's data volume.
	// ADR-0008 records the decision.
	SandboxDir = "/var/lib/crewlet-sandboxes"
	// APIPort is the port of an engine's private HTTP listener, api.port. On
	// a data pod, which has the ingress role, it carries the API, the
	// dashboard and the probes, and none of the routes outside parties call,
	// which are PublicPort's; on a seat pod, which does not have the role,
	// only the probes (/health and /ready). It is 8080. Crewlet's own
	// default, and the port its image documents with EXPOSE, is 8000
	// (config.DefaultAPIPort), but nothing reads an image's EXPOSE once a pod
	// names its ports: the port is the operator's, and every Service, probe,
	// NetworkPolicy and address it publishes is built on this constant.
	APIPort = 8080
	// PublicPort is the port of a data pod's public listener, api.public:
	// the routes outside parties call without an operator credential, and
	// nothing else — the vendors' webhooks and app landings (/webhooks/),
	// and a coding run's per-run telemetry (/otlp/{token}) and tool bridge
	// (/mcp/{token}), each admitted by a provider signature or a
	// token signed for its one run. Crewlet decides which routes are public
	// from one list of its own, and answers every other route there as a
	// path nothing serves, so the address published to the internet cannot
	// reach the admin API whatever path a route or a proxy forwards.
	//
	// Every data pod opens it, whether or not its class routes anything to
	// it: which routes the engine serves where is then a fact about the pod
	// that the class's exposure cannot change, so the API port never
	// serves /webhooks/, and a pod nothing routes to serves its public
	// routes to nobody, which is what the class's NetworkPolicy and the
	// absence of a route already make of them. Crewlet requires the
	// listener's address beside it (api.public.external_url, which
	// BootstrapInput.PublicURL is), and reads it only at start, so a change
	// of where the listener is reached restarts the engine.
	//
	// It is 8081: plain HTTP like APIPort, beside it, and none of the ports
	// an engine pod binds otherwise (APIPort, LeafPort, the embedded
	// broker's cluster route port 6222, which no pod opens in v1alpha1).
	// Crewlet's validator refuses a Tier A whose listeners share a port, and
	// the contract tests run it over every document rendered here.
	PublicPort = 8081
	// ArtifactsPort is the port of a data pod's artifact listener,
	// api.artifacts, which serves artifacts and nothing else. It is opened
	// only for a Company with an artifact origin (ADR-0007).
	ArtifactsPort = 8082
	// LeafPort is the port of a data pod's leaf listener, which the seat
	// pods join the company's event stream through. It is open only when
	// the class's seatPools.policy is Allowed. Like every port of
	// Crewlet's embedded broker it admits a link only on a key derived from
	// the company's keyring, which every pod's crewlet.yaml carries, and
	// encrypts nothing; a NetworkPolicy keeps every other pod from
	// reaching it at all.
	LeafPort = 7422
)

// The API tokens of an engine. Crewlet records every write made with a token
// under its login, token:<id> (a revision's author, a pause's), and the id is
// also the key that holds the token in the company's API tokens Secret.
const (
	// TokenOperator is the operator's own token. It is never handed out, so
	// revoking a consumer's token never locks the operator out.
	TokenOperator = "operator"
	// TokenAccess is the token for the company's consumers, published in
	// the Secret the Company's status.apiAccessSecretRef names.
	TokenAccess = "access"
)

// The environment variables a Tier A refers to. Every credential of Tier A is
// written into the document itself instead, which is kept in a Secret; see
// Bootstrap for why none is an environment variable.
const (
	// EnvNodeID is the pod's name, which the Downward API gives it: the
	// node's identity, on every engine pod.
	EnvNodeID = "CREWLET_NODE_ID"
	// EnvSeat is the handle of the one seat a PerSeat pool's pod runs. Its
	// Tier A carries it in node.labels as a reference, so the pool's pods
	// share one document and each StatefulSet gives its pods their seat.
	EnvSeat = "CREWLET_SEAT"
)

// BootstrapInput is what a data pod's Tier A is rendered from.
type BootstrapInput struct {
	Company *v1alpha1.Company
	Class   *v1alpha1.EngineClass
	// Engine is the engine image the data pods run, whose tag is the
	// version the document is rendered for (engineKeys). Empty, or a tag
	// that is no version, is the newest engine.
	Engine string
	// Keyring is the company's keyring, read from its keyring Secret.
	Keyring Keyring
	// Tokens are the engine's API tokens, read from the company's API
	// tokens Secret.
	Tokens APITokens
	// Objects are the keys of the class's S3 bucket, or nil to have the
	// engine use the pod's own credentials (a workload identity). Read only
	// when the class's objects.backend is S3.
	Objects *S3Credentials
	// Backups are the keys of the bucket the class has the data pods copy their
	// backups to, or nil as for Objects. Read only when the class's
	// engineBackup.offsite is set.
	Backups *S3Credentials
	// VolumeSize is the capacity the data pod's volume claim requests: the
	// data StatefulSet's own claim template once it exists, which a later
	// change of the class does not move, and the class's data.storage.size
	// before.
	VolumeSize resource.Quantity

	// ExternalURL is where a browser reaches the engine, Crewlet's
	// api.external_url: the origin a person's write must come from, the
	// scope and Secure flag of the session cookie, and the base of every
	// link a person follows, an invitation's included. The Company's
	// status.endpoints.dashboardBaseURL.
	ExternalURL string
	// PublicURL is where the data pod's public listener (PublicPort) is
	// reached, Crewlet's api.public.external_url: the base of every webhook
	// address and app manifest the engine builds.
	PublicURL string
	// AllowedOrigins are the browser origins the engine is reached on
	// beside ExternalURL's own, Crewlet's api.auth.allowed_origins.
	AllowedOrigins []string
	// ArtifactsURL is Crewlet's api.artifacts.external_url, the Company's
	// status.endpoints.artifactsBaseURL. Empty opens no artifact listener.
	ArtifactsURL string
	// OperateCredential is the company's operate credential, read from its
	// operate Secret while the class sets spec.operate. Only its SHA-256 is
	// written.
	OperateCredential string
	// Founder is the Company's founder seed, nil for none.
	Founder *FounderInvitation
	// PlatformMail is the relay the class hands the company's platform mail
	// to and the key the engine signs it with, nil for none. Only the data
	// pods send it.
	PlatformMail *PlatformMail
}

// ErrNoAddress is a data pod's Tier A asked for without an address the engine
// is reached at. Crewlet refuses to start a node that serves the API without
// api.external_url, or that opens its public listener without
// api.public.external_url, so the render refuses it first.
var ErrNoAddress = errors.New("a data pod's crewlet.yaml needs the addresses the engine is reached at")

// ErrSignInNotAcknowledged is a data pod's Tier A asked for with a class that
// lets people sign in with a password alone (spec.signIn.secondFactor
// Optional), an address the engine is reached at that is not on loopback, and
// no acknowledgement of the two together (spec.signIn.acceptInsecure).
// Crewlet refuses to start a node that serves the API so
// (config.APIAuth.validatePasswords), so the render refuses it first, and the
// caller holds the pods back on it rather than start one that crash-loops.
var ErrSignInNotAcknowledged = errors.New("password-only sign-in off loopback needs the class's acknowledgement")

// ErrIssuerSignInRefused is a data pod's Tier A asked for with a Company that
// names its client at an OpenID Connect issuer (spec.signIn.oidcClientID) its
// class does not name, or at an address that is not https: Crewlet signs
// people in through an issuer only over https, and refuses to start without.
var ErrIssuerSignInRefused = errors.New("sign-in through an issuer needs the class's issuer and an https address")

// ErrVolumeTooSmall is a data pod's Tier A asked for with a data volume whose
// share, the stream, is under what a fresh node of Crewlet reserves on it
// (freshNodeFloor). The EngineClass API admits no such size, so what reaches
// it is a volume claimed under an older, smaller floor, kept by a running
// company (its claims cannot change but by an expansion) or stamped by a
// class stored before the floor rose, which the API server's ratcheting still
// lets update. Crewlet refuses to boot on it wherever it has a state log to
// create, and an engine that keeps a log the stream does not hold yet has
// one at every boot, so the caller holds the pods back on it, naming the
// volume, rather than roll an engine that cannot boot; growing the claim is
// what clears it. A *VolumeError carries the sizes.
var ErrVolumeTooSmall = errors.New("crewlet cannot reserve its state logs on the stream a data volume this small gives it")

// VolumeError is ErrVolumeTooSmall for one volume: its size, the stream three
// quarters of it would give the engine, what a fresh node reserves on it, and
// the least volume that holds that.
type VolumeError struct {
	// Volume is the data volume's size, the claim the pods run on.
	Volume resource.Quantity
	// Stream is the stream.store_max_bytes Volume gives.
	Stream int64
	// Floor is what a fresh node of the class reserves on its stream.
	Floor int64
	// Least is the least volume, in whole gibibytes, whose stream holds
	// Floor.
	Least resource.Quantity
}

func (e *VolumeError) Error() string {
	volume, least := e.Sizes()
	return fmt.Sprintf("%v: a data volume of %s gives the engine a stream of %d bytes, under the %d a fresh node "+
		"reserves on it; a volume needs at least %s", ErrVolumeTooSmall, volume, e.Stream, e.Floor, least)
}

// Sizes formats Volume and Least from copies: Quantity.String caches into its
// receiver, so formatting the fields in place would write to a shared error.
func (e *VolumeError) Sizes() (volume, least string) {
	v, l := e.Volume, e.Least
	return v.String(), l.String()
}

// Unwrap makes a VolumeError ErrVolumeTooSmall for errors.Is.
func (e *VolumeError) Unwrap() error { return ErrVolumeTooSmall }

// ErrNoOperateCredential is a data pod's Tier A asked for with a class that
// grants the operate routes and no credential to grant them with.
var ErrNoOperateCredential = errors.New("a class that sets spec.operate needs the company's operate credential")

// ErrKeyringInvalid is a Tier A asked for with a keyring the engine could not
// use: no key, an active key it does not hold, an id that is not a valid key
// id, or material that is not base64 of 32 bytes. The keyring is a Secret's,
// which the operator never rewrites, so the caller reports it and holds the
// pods back rather than start an engine that would refuse it; it is the only
// failure of Bootstrap that is the keyring's, so it is told apart from every
// other by this error alone.
var ErrKeyringInvalid = errors.New("the keyring is not one the engine can use")

// Keyring is the keys in the engine's own file, which open the company's, and
// the active one of them, which the company's pods show each other as they
// join. The engine seals the company's keys under every one of them, so one is
// changed for another with nothing else sealed again.
type Keyring struct {
	ActiveKeyID string
	// Keys maps each key's id to its material: base64 of 32 random bytes,
	// as `crewlet secrets keygen` prints it. With Vault set, each is the
	// key's Vault transit ciphertext instead.
	Keys map[string]string
	// Vault, set, keeps the keys wrapped in Vault: the document names where
	// the engine unwraps them (Crewlet's secrets.vault), and the wrapped
	// entries reach the pod as files beside crewlet.yaml.
	Vault *VaultKeyring
}

// VaultKeyring is a class's spec.keyring.vault for one Company, its names
// expanded (VaultKeyringOf).
type VaultKeyring struct {
	Address, CABundle, AuthMount, EngineRole, OperatorRole, TransitMount, TransitKey string
}

// The paths a pod of a class keeping keyrings in Vault reads them from.
const (
	// ConfigDir is where an engine pod's bootstrap Secret is mounted.
	ConfigDir = "/etc/crewlet"
	// VaultTokenDir holds the engine's projected service account token for
	// Vault, VaultTokenFile, with audience VaultAudience.
	//nolint:gosec // G101: a directory's path, which holds no credential.
	VaultTokenDir  = "/var/run/secrets/vault"
	VaultTokenName = "token"
	VaultTokenFile = VaultTokenDir + "/" + VaultTokenName
	// VaultAudience is the audience of every token presented to Vault, the
	// engine's and the operator's: a role binds it, so no token minted for
	// the Kubernetes API logs in.
	VaultAudience = "vault"
	// vaultWrappedDir and vaultCAPath are relative to ConfigDir.
	vaultWrappedDir = "keyring"
	vaultCAPath     = "vault-ca.crt"
)

// MaxVaultNameBytes is the longest role or transit key name Crewlet takes
// (config.MaxVaultNameBytes): a name expanded past it is held back here rather
// than rendered into a crewlet.yaml the engine refuses at start.
const MaxVaultNameBytes = 255

// ErrVaultNamesRefused is a class's Vault keyring whose names, expanded for a
// Company, are longer than Crewlet takes.
var ErrVaultNamesRefused = errors.New("a Vault name expands past what Crewlet takes")

// VaultKeyringOf is the class's Vault keyring for c, nil where the class
// keeps its companies' keyrings in a Secret. It fails with
// ErrVaultNamesRefused when an expanded name is past MaxVaultNameBytes.
func VaultKeyringOf(c *v1alpha1.Company, class *v1alpha1.EngineClass) (*VaultKeyring, error) {
	if class.Spec.Keyring.Source != v1alpha1.KeyringSourceVault {
		return nil, nil
	}
	v := class.Spec.Keyring.Vault
	out := &VaultKeyring{
		Address:      v.Address,
		CABundle:     v.CABundle,
		AuthMount:    v.AuthMount,
		EngineRole:   ExpandTemplate(v.EngineRole, c),
		OperatorRole: ExpandTemplate(v.OperatorRole, c),
		TransitMount: cmp.Or(v.TransitMount, "transit"),
		TransitKey:   ExpandTemplate(v.TransitKey, c),
	}
	for _, f := range []struct{ field, value string }{
		{"engineRole", out.EngineRole}, {"operatorRole", out.OperatorRole}, {"transitKey", out.TransitKey},
	} {
		if len(f.value) > MaxVaultNameBytes {
			return nil, fmt.Errorf("%w: spec.keyring.vault.%s comes to %d characters for this Company, and Crewlet takes at "+
				"most %d", ErrVaultNamesRefused, f.field, len(f.value), MaxVaultNameBytes)
		}
	}
	return out, nil
}

// APITokens are the engine's two bearer tokens (TokenOperator, TokenAccess).
// Access is empty where the class publishes no access token.
type APITokens struct {
	Operator, Access string
}

// TokenDigestsOf reads api.auth.tokens from a rendered crewlet.yaml: each
// token's id and the SHA-256 of its value, or the digest it holds instead.
func TokenDigestsOf(document []byte) ([]v1alpha1.TokenDigest, error) {
	var doc struct {
		API struct {
			Auth struct {
				Tokens []apiTokenDoc `json:"tokens"`
			} `json:"auth"`
		} `json:"api"`
	}
	if err := yaml.Unmarshal(document, &doc); err != nil {
		return nil, fmt.Errorf("reading api.auth.tokens: %w", err)
	}
	out := make([]v1alpha1.TokenDigest, 0, len(doc.API.Auth.Tokens))
	for _, t := range doc.API.Auth.Tokens {
		digest := t.TokenSHA256
		if digest == "" {
			sum := sha256.Sum256([]byte(t.Token))
			digest = hex.EncodeToString(sum[:])
		}
		out = append(out, v1alpha1.TokenDigest{ID: t.ID, SHA256: digest})
	}
	return out, nil
}

// PublishesAccessToken reports whether a class's companies get an access token
// for their consumers (spec.accessToken), Publish unless it says None.
func PublishesAccessToken(class *v1alpha1.EngineClass) bool {
	return class.Spec.AccessToken != v1alpha1.AccessTokenNone
}

// apiTokensOf is api.auth.tokens for the engine image given: the operator's own,
// and the access token where the class publishes one. Each is written as its
// SHA-256 alone wherever the engine reads that (KeyTokenSHA256), so the file
// opens nothing, and as the token itself only for an older engine. A class
// that publishes none never falls back: its engine is refused before then
// (the controller's digestTokensRefusal).
func apiTokensOf(class *v1alpha1.EngineClass, tokens APITokens, image string) []apiTokenDoc {
	byDigest := EngineReads(image, KeyTokenSHA256)
	token := func(id, value string) apiTokenDoc {
		if byDigest {
			return apiTokenDoc{ID: id, TokenSHA256: digest(value), Grants: []string{grantAdmin}}
		}
		return apiTokenDoc{ID: id, Token: value, Grants: []string{grantAdmin}}
	}
	if !PublishesAccessToken(class) {
		return []apiTokenDoc{{ID: TokenOperator, TokenSHA256: digest(tokens.Operator), Grants: []string{grantAdmin}}}
	}
	return []apiTokenDoc{token(TokenOperator, tokens.Operator), token(TokenAccess, tokens.Access)}
}

// S3Credentials are the keys the engine reaches an S3 bucket with.
type S3Credentials struct {
	AccessKeyID, SecretAccessKey string
}

// BootstrapDocument is a rendered Tier A.
type BootstrapDocument struct {
	// YAML is the crewlet.yaml of the data pods. It holds the keyring, the
	// API tokens and the buckets' keys, so it is kept in a Secret and
	// never anywhere else.
	YAML []byte
	// Hash is the hex-encoded SHA-256 of YAML.
	Hash string
	// Env is every environment variable YAML refers to: exactly what the
	// data pod's engine container must be given for the references to
	// resolve. It carries no credential; it is the pod's own name.
	Env []corev1.EnvVar
	// Files are what the engine reads beside YAML, from the same Secret: a
	// Vault keyring's wrapped entries and CA bundle. Hash covers them.
	Files []BootstrapFile
}

// BootstrapFile is one file of a bootstrap Secret beside crewlet.yaml.
type BootstrapFile struct {
	// Key is its key in the Secret, Path where it is mounted under
	// ConfigDir: a Secret's key holds no '/'.
	Key, Path string
	Data      []byte
}

type bootstrapDoc struct {
	Node         nodeDoc          `json:"node"`
	API          *apiDoc          `json:"api,omitempty"`
	Store        storeDoc         `json:"store"`
	Stream       streamDoc        `json:"stream"`
	Coordination coordinationDoc  `json:"coordination"`
	Secrets      keyringDoc       `json:"secrets"`
	Retention    retentionDoc     `json:"retention,omitzero"`
	Backup       backupDoc        `json:"backup,omitzero"`
	Dictation    dictationDoc     `json:"dictation,omitzero"`
	Modules      modulesDoc       `json:"modules,omitzero"`
	Operate      *operateDoc      `json:"operate,omitempty"`
	PlatformMail *platformMailDoc `json:"platform_mail,omitempty"`
	Mail         *mailDoc         `json:"mail,omitempty"`
	Logging      loggingDoc       `json:"logging"`
}

// loggingDoc is the logging block. Every engine pod logs JSON, one object a
// line, which a cluster's log collector parses as it parses the operator's,
// where the engine's default shape is columns and colour for a person.
type loggingDoc struct {
	Format string `json:"format"`
}

// jsonLogs is the logging block of every engine pod.
var jsonLogs = loggingDoc{Format: "json"}

// operateDoc is the operate block: the credential's digest, never the
// credential, so the rendered file opens nothing.
type operateDoc struct {
	CredentialSHA256 string   `json:"credential_sha256"`
	AllowedSources   []string `json:"allowed_sources"`
	BackupDir        string   `json:"backup_dir"`
}

// OperatePrefix is the path prefix of the engine's operate routes
// (Crewlet's auth.OperatePrefix), which no route of the operator forwards.
const OperatePrefix = "/operate/"

// WebhookPrefix is the path prefix of the vendors' webhooks on the public
// listener (Crewlet's auth.WebhookPrefix): the one prefix a class whose
// webhooks share the API's host routes there.
const WebhookPrefix = "/webhooks/"

// OperateBackupDir is where an operate backup is written: on the data volume,
// beside the store it copies, a new directory per backup.
const OperateBackupDir = DataDir + "/operate-backups"

// operateOf is the operate block a class grants with credential, or nil where
// it grants none.
func operateOf(class *v1alpha1.EngineClass, credential string) (*operateDoc, error) {
	sources := class.Spec.Operate.AllowedSources
	if len(sources) == 0 {
		return nil, nil
	}
	if credential == "" {
		return nil, fmt.Errorf("%w: EngineClass %s", ErrNoOperateCredential, class.Name)
	}
	return &operateDoc{CredentialSHA256: digest(credential), AllowedSources: sources, BackupDir: OperateBackupDir}, nil
}

// OperateGranted reports whether a class grants the operator its companies'
// operate routes.
func OperateGranted(class *v1alpha1.EngineClass) bool {
	return len(class.Spec.Operate.AllowedSources) > 0
}

// TakesBackups reports whether a class has the operator take its companies'
// backups: its spec.backup is set, and it grants the operate routes they are
// taken through.
func TakesBackups(class *v1alpha1.EngineClass) bool {
	return class.Spec.Backup.IntervalSeconds > 0 && OperateGranted(class)
}

// digest is the lowercase hex SHA-256 of a value, the one form Crewlet's Tier A
// takes a digest in.
func digest(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// fileWriter is what every crewlet.yaml rendered here names as its writer. An
// engine asked to change its own file then says to ask the operator, whose
// next render would write over the change.
const fileWriter = "crewlet-operator"

type nodeDoc struct {
	ID            string            `json:"id"`
	Roles         []string          `json:"roles"`
	Labels        map[string]string `json:"labels"`
	MaxConcurrent int32             `json:"max_concurrent,omitempty"`
	ManagedBy     string            `json:"managed_by"`
}

type apiDoc struct {
	Host           string           `json:"host"`
	Port           int              `json:"port"`
	ExternalURL    string           `json:"external_url,omitempty"`
	TrustedProxies []string         `json:"trusted_proxies,omitempty"`
	Public         *apiPublicDoc    `json:"public,omitempty"`
	Artifacts      *apiArtifactsDoc `json:"artifacts,omitempty"`
	Auth           *apiAuthDoc      `json:"auth,omitempty"`
}

// apiPublicDoc is api.public. Its host is left to the engine's default,
// every interface, which a pod needs to be reached at its own address.
type apiPublicDoc struct {
	Port        int    `json:"port"`
	ExternalURL string `json:"external_url"`
}

// apiArtifactsDoc is api.artifacts; its host is the engine's default.
type apiArtifactsDoc struct {
	Port        int    `json:"port"`
	ExternalURL string `json:"external_url"`
}

// artifactsOf is api.artifacts for an artifact origin at address, or nil.
func artifactsOf(address string) *apiArtifactsDoc {
	if address == "" {
		return nil
	}
	return &apiArtifactsDoc{Port: ArtifactsPort, ExternalURL: address}
}

// ArtifactsOpen reports whether a data pod opens the artifact listener.
func ArtifactsOpen(address string) bool { return artifactsOf(address) != nil }

// apiAuthDoc is api.auth. Limits and AcceptInsecure are left out unless set, so
// a class that says nothing about sign-in restarts no data pod.
type apiAuthDoc struct {
	Admin          string        `json:"admin"`
	Tokens         []apiTokenDoc `json:"tokens"`
	CompanyWriters []string      `json:"company_writers,omitempty"`
	AllowedOrigins []string      `json:"allowed_origins,omitempty"`
	Limits         *apiLimitsDoc `json:"limits,omitempty"`
	AcceptInsecure bool          `json:"accept_insecure,omitempty"`
	Founder        *founderDoc   `json:"founder,omitempty"`
	OIDC           *apiOIDCDoc   `json:"oidc,omitempty"`
}

// apiOIDCDoc is api.auth.oidc: the OpenID Connect issuer the class names, what
// it is asked for, and the company's own client at it.
type apiOIDCDoc struct {
	Issuer        string `json:"issuer"`
	ClientID      string `json:"client_id"`
	OfflineAccess bool   `json:"offline_access,omitempty"`
}

// apiLimitsDoc is api.auth.limits, the class's bounds on its companies'
// sign-in policy; each zero is left out, so the engine's default stands.
type apiLimitsDoc struct {
	SecondFactor       string `json:"second_factor,omitempty"`
	MinPasswordLength  int32  `json:"min_password_length,omitempty"`
	MaxSessionLifetime string `json:"max_session_lifetime,omitempty"`
	MaxIdleTimeout     string `json:"max_idle_timeout,omitempty"`
	MaxStepUp          string `json:"max_step_up,omitempty"`
	MaxIssuerGrace     string `json:"max_issuer_grace,omitempty"`
}

type apiTokenDoc struct {
	ID          string   `json:"id"`
	Token       string   `json:"token,omitempty"`
	TokenSHA256 string   `json:"token_sha256,omitempty"`
	Grants      []string `json:"grants"`
}

// adminServe is api.auth.admin on a data pod: the node grants admin to those
// who hold it. Crewlet requires the posture on every node that serves the
// API and refuses a token granted admin on a node that refuses it. The one
// data pod of a v1alpha1 company is its only API node, and the node the
// operator administers the company through, so it serves admin.
const adminServe = "serve"

// grantAdmin is Crewlet's admin grant. Both tokens hold it, and it is the
// least the operator's own can: every route the operator calls is admin's in
// Crewlet's authority table (the company document, the secret store, the
// fleet, the integrations, and the pause tools for a token bound to no
// seat), and admin cannot be split. The token the Company publishes, where its
// class publishes one, holds it so that a platform can do with it what the
// operator does, and put a company's first person on their seat, which a
// person's own machine token never can.
const grantAdmin = "admin"

type storeDoc struct {
	Path    string     `json:"path"`
	Scratch bool       `json:"scratch,omitempty"`
	Objects objectsDoc `json:"objects"`
}

type objectsDoc struct {
	Backend string `json:"backend"`
	S3      *s3Doc `json:"s3,omitempty"`
}

type s3Doc struct {
	Endpoint        string `json:"endpoint,omitempty"`
	Region          string `json:"region"`
	Bucket          string `json:"bucket"`
	Prefix          string `json:"prefix"`
	PathStyle       bool   `json:"path_style,omitempty"`
	AccessKeyID     string `json:"access_key_id,omitempty"`
	SecretAccessKey string `json:"secret_access_key,omitempty"`
}

type streamDoc struct {
	Type          string   `json:"type"`
	StoreDir      string   `json:"store_dir,omitempty"`
	StoreMaxBytes int64    `json:"store_max_bytes,omitempty"`
	Replicas      int      `json:"replicas"`
	Leaf          *leafDoc `json:"leaf,omitempty"`
}

// leafDoc is stream.leaf: a member's listener (port) or a leaf's members
// (urls), never both.
type leafDoc struct {
	Port int      `json:"port,omitempty"`
	URLs []string `json:"urls,omitempty"`
}

// streamReplicas is how many copies of each stream the broker keeps: one, on
// the one data pod v1alpha1 runs. A seat pod names the same count, because a
// leaf that uses a stream first creates it with its own count on the
// members, and a node configured for more replicas than an existing stream
// has refuses to start.
const streamReplicas = 1

// The engine's event stream is given streamShareNumerator /
// streamShareDenominator of the data volume: three quarters, the share
// Crewlet's embedded broker takes of the free space it finds when nothing
// sets one. The rest is the store and its snapshots.
const (
	streamShareNumerator   = 3
	streamShareDenominator = 4
)

// What a fresh node of Crewlet reserves on its event stream before it boots
// (its engine.BrokerFloorFor): its fourteen state logs' ceilings at their
// floors, Gitlet's code log and the agents' email log among them, which every
// node reserves whether or not the company hosts code or has email, and, with
// the objects in the stream's own bucket, that bucket beside them at a quarter
// of the stream. Crewlet refuses to boot a node on a stream that cannot hold
// them where it has a log to create: one starting on an empty stream
// directory, or one whose engine keeps a log its stream does not hold yet.
// TestContractStreamFloor holds both to the figure `crewlet validate` names,
// and TestStreamFloorFiguresAreTheEngines holds every hand-written comment and
// page that quotes one to these.
const (
	freshNodeLogsFloor   int64 = 8455716864
	freshNodeBucketFloor int64 = 11274289151
)

// freshNodeFloor is what a fresh node of class reserves on its stream: its
// state logs at their floors where the class keeps its files in S3, and the
// object store's bucket beside them where it keeps them in the stream's own
// bucket, the default.
func freshNodeFloor(class *v1alpha1.EngineClass) int64 {
	if class.Spec.Objects.Backend == v1alpha1.ObjectBackendS3 {
		return freshNodeLogsFloor
	}
	return freshNodeBucketFloor
}

// leastDataVolume is the least data volume, in whole gibibytes, whose share
// (streamShare) holds floor: four quarters of the floor's three, a quarter
// rounded up since the share is taken in whole quarters, then the gibibyte
// rounded up. For freshNodeLogsFloor it is 11Gi and for freshNodeBucketFloor
// 14Gi, the EngineClass's floors on data.storage.size, which
// TestContractStreamFloor holds to it.
func leastDataVolume(floor int64) resource.Quantity {
	volume := (floor + streamShareNumerator - 1) / streamShareNumerator * streamShareDenominator
	return *resource.NewQuantity((volume+1<<30-1)>>30<<30, resource.BinarySI)
}

// storeMaxBytesCeiling is the largest stream.store_max_bytes Crewlet starts
// on (config.StoreMaxBytesCeiling, 64 TiB), a guard against a unit mistake
// rather than a policy: it is more than an order of magnitude above what the
// engine's own logs can be configured to hold. TestContractStreamCeiling
// holds it to the engine's.
const storeMaxBytesCeiling int64 = 64 << 40

// streamShare is the stream's share of a data volume of the given size,
// stream.store_max_bytes: three quarters of it, and no more than
// storeMaxBytesCeiling. A volume over about 85 TiB is not wrong, and the
// engine refuses to start on a larger share, so what the share would take
// past the ceiling is left to the store and its snapshots.
//
// The size is compared before its Value is read: a quantity at or past the
// largest int64 has no exact one (Value saturates at it, wraps below zero or
// reads 0, by how the quantity is written), and the API admits such a size.
func streamShare(volume resource.Quantity) int64 {
	if volume.CmpInt64(math.MaxInt64) >= 0 {
		return storeMaxBytesCeiling
	}
	return min(volume.Value()/streamShareDenominator*streamShareNumerator, storeMaxBytesCeiling)
}

type coordinationDoc struct {
	Type string `json:"type"`
}

type keyringDoc struct {
	ActiveKeyID string         `json:"active_key_id"`
	Keys        []secretKeyDoc `json:"keys,omitempty"`
	Vault       *vaultDoc      `json:"vault,omitempty"`
}

// vaultDoc is Crewlet's secrets.vault.
type vaultDoc struct {
	Address      string `json:"address"`
	CAFile       string `json:"ca_file,omitempty"`
	AuthMount    string `json:"auth_mount"`
	Role         string `json:"role"`
	TokenFile    string `json:"token_file"`
	TransitMount string `json:"transit_mount"`
	TransitKey   string `json:"transit_key"`
	WrappedDir   string `json:"wrapped_dir"`
}

type secretKeyDoc struct {
	ID       string `json:"id"`
	Material string `json:"material"`
}

type retentionDoc struct {
	BackupOwner string `json:"backup_owner,omitempty"`
}

// backupDoc is the schedule the data pod backs itself up on, from the class's
// spec.engineBackup, each field left out as dictationDoc leaves its own.
type backupDoc struct {
	Enabled   *bool       `json:"enabled,omitempty"`
	Interval  string      `json:"interval,omitempty"`
	KeepLast  int32       `json:"keep_last,omitempty"`
	KeepDaily *int32      `json:"keep_daily,omitempty"`
	Offsite   *offsiteDoc `json:"offsite,omitempty"`
}

// offsiteDoc is the bucket the data pod copies its backups to.
type offsiteDoc struct {
	S3        *s3Doc `json:"s3"`
	KeepLast  int32  `json:"keep_last,omitempty"`
	KeepDaily *int32 `json:"keep_daily,omitempty"`
}

// backupOf is the data pods' backup block. A class that has the operator take
// the backups (TakesBackups), and says nothing of the engine's own, switches
// those off: they stay on the data volume, where the operator's next one needs
// the room. enabled is written only when false, as dictationOf writes it.
func backupOf(c *v1alpha1.Company, class *v1alpha1.EngineClass, creds *S3Credentials) backupDoc {
	own := class.Spec.EngineBackup
	if own == (v1alpha1.EngineBackupSettings{}) {
		if TakesBackups(class) {
			return backupDoc{Enabled: new(false)}
		}
		return backupDoc{}
	}
	doc := backupDoc{Interval: seconds(own.IntervalSeconds), KeepLast: own.KeepLast, KeepDaily: own.KeepDaily}
	if own.Enabled != nil && !*own.Enabled {
		doc.Enabled = new(false)
	}
	if to := own.Offsite; to != (v1alpha1.EngineBackupOffsite{}) {
		doc.Offsite = &offsiteDoc{S3: s3Of(c, &to.S3, creds), KeepLast: to.KeepLast, KeepDaily: to.KeepDaily}
	}
	return doc
}

// seconds is a number of seconds as Crewlet reads a duration, and "" for one
// left unset.
func seconds(v int32) string {
	if v == 0 {
		return ""
	}
	return strconv.Itoa(int(v)) + "s"
}

// dictationDoc is dictation, from the class's spec.dictation. Each field the
// class leaves unset is left out, so the engine's default stands and a class
// that says nothing restarts no data pod.
type dictationDoc struct {
	Enabled        *bool  `json:"enabled,omitempty"`
	RecognizerDir  string `json:"recognizer_dir,omitempty"`
	MaxConcurrent  int32  `json:"max_concurrent,omitempty"`
	SessionSeconds int32  `json:"session_seconds,omitempty"`
	IdleSeconds    int32  `json:"idle_seconds,omitempty"`
}

// modulesDoc is modules, from the class's spec.modules, left out as
// dictationDoc is where the class says nothing.
type modulesDoc struct {
	Store string `json:"store,omitempty"`
}

// dictationOf is the data pods' dictation block. enabled is written only when
// false: true is Crewlet's default, and writing it would restart every data
// pod whose class turns nothing off.
func dictationOf(d v1alpha1.DictationSettings) dictationDoc {
	doc := dictationDoc{
		RecognizerDir:  d.RecognizerDir,
		MaxConcurrent:  d.MaxConcurrent,
		SessionSeconds: d.SessionSeconds,
		IdleSeconds:    d.IdleSeconds,
	}
	if d.Enabled != nil && !*d.Enabled {
		doc.Enabled = new(false)
	}
	return doc
}

// keyIDPattern is Crewlet's rule for a keyring key's id, which is stamped
// into every envelope the key seals; it is also the rule for a Secret's key.
// Crewlet also refuses an id longer than 255 characters, the most a sealed
// stream's header can name (secrets.MaxStreamKeyIDBytes), and no check is
// needed for that here: every id is a key of the keyring Secret, which the
// API server holds to 253 characters.
var keyIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// defaultS3Prefix is the API's default for the prefix of a class's bucket.
const defaultS3Prefix = "{{namespace}}/{{name}}/"

// keyringKeyBytes is the size of an AES-256 key, the only size Crewlet's
// keyring accepts.
const keyringKeyBytes = 32

// Bootstrap renders the Tier A of a company's data pods in the v1alpha1
// topology: one data pod that holds the estate, serves the API, runs the
// workers and runs the seats placed in the pool data. It serves the API on
// APIPort, the routes outside parties call on PublicPort alone, and artifacts
// on ArtifactsPort where the Company has an artifact origin. It serves
// admin, and its API tokens hold admin (see grantAdmin): the operator's, and
// the access token where the class publishes one (PublishesAccessToken); every
// other credential is a person's, which Crewlet's own identity directory holds.
//
// The document is shaped for a fleet from the first start, so that seat pods
// can join without migrating anything: coordination is the replicated
// embedded-kv (Crewlet refuses `local` once a second node exists), the stream
// is persisted on the data volume, and the pod carries the data pool's
// placement label. It also opens the leaf listener the seat pods join through
// (LeafPort) when LeafOpen says so: the class, not the Company, decides it, so
// a company that adds its first pool restarts nothing.
//
// The credentials are written into the document as literals, never as
// ${VAR} references to the pod's environment. Crewlet resolves a ${NAME} in
// the company document (Tier B) from its secret store and then from its
// process environment, in fields that are not credentials too (an MCP
// server's URL, a provider's base URL), so a credential in the environment
// is one anyone who can write such a field, or hold the API's access token,
// can have the engine send anywhere. A file is read once, at start.
//
// The limits of the companies' sign-in policy are the class's (spec.signIn):
// api.auth.limits and api.auth.accept_insecure, and so is the issuer of
// api.auth.oidc, whose client is each Company's own. So is dictation
// (spec.dictation), which only a node serving the API serves, and modules
// (spec.modules), which only it offers. The Company's
// founder seed is api.auth.founder, its link's digest alone. Where the class
// sets spec.operate, the data pods serve the operate routes to its
// allowedSources with OperateCredential, whose digest alone is written. What
// the class sets of the file itself (spec.engine.settings) is in it at its own
// places.
//
// It fails when an address is missing (ErrNoAddress); when the class grants
// the operate routes and no credential is given (ErrNoOperateCredential), the
// operator's own fault; when the founder seed is one the engine refuses or
// would never admit (a *FounderSeedError, ErrFounderSeedInvalid); when an
// address is one
// Crewlet refuses to start on (an *AddressError, ErrAddressRefused); when the
// data volume gives a stream under what a fresh node reserves on it (a
// *VolumeError, ErrVolumeTooSmall); when the
// class lets people sign in with a password alone at an ExternalURL that is
// not on loopback without acknowledging it (ErrSignInNotAcknowledged); when
// the Company names a client at an issuer its class does not name, or at an
// address that is not https (ErrIssuerSignInRefused); when an engine setting
// of the class holds a ${NAME} reference (a *SettingReferenceError); and
// when the keyring cannot be used (ErrKeyringInvalid): no keys, an active key
// it does not hold, an id that is not a valid key id, or material that is not
// base64 of 32 bytes.
func Bootstrap(in *BootstrapInput) (*BootstrapDocument, error) {
	if in.ExternalURL == "" || in.PublicURL == "" {
		return nil, fmt.Errorf("%w: api.external_url is %q and api.public.external_url %q", ErrNoAddress, in.ExternalURL, in.PublicURL)
	}
	if err := refusedAddress(in.ExternalURL, in.PublicURL, in.ArtifactsURL, in.AllowedOrigins); err != nil {
		return nil, err
	}
	if stream, floor := streamShare(in.VolumeSize), freshNodeFloor(in.Class); stream < floor {
		return nil, &VolumeError{Volume: in.VolumeSize, Stream: stream, Floor: floor, Least: leastDataVolume(floor)}
	}
	signIn := in.Class.Spec.SignIn
	acknowledged := signIn.AcceptInsecure != nil && *signIn.AcceptInsecure
	if signIn.SecondFactor == v1alpha1.SecondFactorOptional && !acknowledged && !loopback(in.ExternalURL) {
		return nil, fmt.Errorf("%w: EngineClass %s sets spec.signIn.secondFactor Optional, and api.external_url is %s",
			ErrSignInNotAcknowledged, in.Class.Name, in.ExternalURL)
	}
	oidc, err := issuerOf(in)
	if err != nil {
		return nil, err
	}
	keyring, files, err := keyringOf(in.Keyring)
	if err != nil {
		return nil, err
	}
	operate, err := operateOf(in.Class, in.OperateCredential)
	if err != nil {
		return nil, err
	}
	founder, err := founderOf(in.Founder, in.OperateCredential)
	if err != nil {
		return nil, err
	}
	mail, err := platformMailOf(in.PlatformMail, in.ExternalURL)
	if err != nil {
		return nil, err
	}

	doc := bootstrapDoc{
		Node: nodeDoc{
			// The pod's name, stable across restarts in a StatefulSet, is
			// the node's identity: everything the node registers under
			// its id would be orphaned by an id that changed.
			ID:            "${" + EnvNodeID + "}",
			Roles:         dataRoles(in.Class, in.Engine),
			Labels:        map[string]string{PoolLabel: v1alpha1.DataPool},
			MaxConcurrent: in.Class.Spec.Data.MaxConcurrentTurns,
			ManagedBy:     fileWriter,
		},
		API: &apiDoc{
			Host:           "0.0.0.0",
			Port:           APIPort,
			ExternalURL:    in.ExternalURL,
			TrustedProxies: in.Class.Spec.Exposure.TrustedProxies,
			Public:         &apiPublicDoc{Port: PublicPort, ExternalURL: in.PublicURL},
			Artifacts:      artifactsOf(in.ArtifactsURL),
			Auth: &apiAuthDoc{
				Admin:          adminServe,
				Tokens:         apiTokensOf(in.Class, in.Tokens, in.Engine),
				CompanyWriters: companyWriters(ManagementPolicyOf(in.Company)),
				AllowedOrigins: in.AllowedOrigins,
				Limits:         signInLimits(signIn),
				AcceptInsecure: acknowledged,
				Founder:        founder,
				OIDC:           oidc,
			},
		},
		Store: storeDoc{
			Path:    DataDir + "/store/crewlet.db",
			Objects: objectsOf(in.Company, in.Class, in.Objects),
		},
		Stream: streamDoc{
			Type: "embedded",
			// A member that will serve leaves must persist its stream;
			// setting it from the first boot means adding seat pods later
			// changes nothing on the data pod's disk.
			StoreDir: DataDir + "/stream",
			// Declared rather than left to the engine, which takes three
			// quarters of the free space it finds on the filesystem at
			// boot. That is the volume on a host with one engine, but not
			// under a provisioner that carves claims out of one node
			// filesystem (local-path, hostPath, kind's default): there
			// every engine on the node sees the node's whole free space,
			// they over-commit it between them, and the engine whose
			// stream is created last is refused with "insufficient
			// storage resources available". The claim's size is the space
			// this engine was promised, so the share is taken of that.
			StoreMaxBytes: streamShare(in.VolumeSize),
			Replicas:      streamReplicas,
		},
		Coordination: coordinationDoc{Type: "embedded-kv"},
		Secrets:      keyring,
		Retention:    retentionDoc{BackupOwner: in.Class.Spec.Retention.BackupOwner},
		Backup:       backupOf(in.Company, in.Class, in.Backups),
		Dictation:    dictationOf(in.Class.Spec.Dictation),
		Modules:      modulesDoc{Store: in.Class.Spec.Modules.Store},
		Operate:      operate,
		PlatformMail: mail,
		Mail:         mailOf(in.Class, in.Engine),
		Logging:      jsonLogs,
	}
	if LeafOpen(in.Company, in.Class) {
		doc.Stream.Leaf = &leafDoc{Port: LeafPort}
	}
	return encodeBootstrap(&doc, in.Class.Spec.Engine.Settings, []corev1.EnvVar{nodeIDEnv()}, files)
}

// LeafOpen reports whether a company's data pods open the leaf listener its
// seat pods join through: while its class allows seat pools, whether or not
// the company has one yet, so that a company's first pool restarts nothing;
// and, once the class stops allowing them, for as long as the revision the
// engine runs pins a seat to a seat pod (the Company's
// status.config.placement). The engine keeps running that revision while the
// Company's next one is refused for its pools, and closing the listener under
// it would leave every seat it pins held by nobody until each tenant edited
// its Seats.
func LeafOpen(c *v1alpha1.Company, class *v1alpha1.EngineClass) bool {
	return SeatPoolsAllowed(class) || PinsSeatPods(c)
}

// SeatPoolsAllowed reports whether a class lets its companies run seat pods
// at all.
func SeatPoolsAllowed(class *v1alpha1.EngineClass) bool {
	return class.Spec.SeatPools.Policy == v1alpha1.SeatPoolsAllowed
}

// PinsSeatPods reports whether the revision the Company's engine runs, as its
// status.config.placement records it, pins a seat to a pod other than a data
// pod: to a Shared pool's, or to a seat's own.
func PinsSeatPods(c *v1alpha1.Company) bool {
	pins := c.Status.Config.Placement
	return len(pins.Seats) > 0 || slices.ContainsFunc(pins.Pools, func(pool string) bool { return pool != v1alpha1.DataPool })
}

// SeatPodInput is what the Tier A of a seat pool's pods is rendered from.
type SeatPodInput struct {
	Company *v1alpha1.Company
	Class   *v1alpha1.EngineClass
	// Pool is the pool, as PlanTopology planned it.
	Pool *PoolPlan
	// Seat is the handle of the seat the pods run, for a PerSeat pool, and
	// empty for a Shared pool. It is not in the document, which a PerSeat
	// pool's pods share, but in the environment it gives them (EnvSeat).
	Seat string
	// Keyring is the company's keyring, as for the data pods.
	Keyring Keyring
	// Objects are the keys of the class's S3 bucket, as for the data pods.
	Objects *S3Credentials
	// DataMembers are the DNS names of every data pod, such as
	// nimbus-data-0.nimbus-data.tenant-nimbus.svc: the pods' names in the
	// data StatefulSet's headless Service, which resolve while the pod
	// runs, ready or not.
	DataMembers []string
}

// SeatPodBootstrap renders the Tier A of a seat pool's pods: a node with the
// seats role alone, which holds no data. Its store is scratch, deleted at
// every start; it joins the company's event stream as a NATS leaf of the data
// pods, with JetStream off, holding nothing and voting in nothing; and it
// takes the company document from coordination, so it is given none.
//
// What it shares with the company it must share exactly: the keyring, since it
// opens the company document and the secret store itself; the object store,
// which every node checks against the one the company recorded and refuses
// to start on another; the stream's replica count; and the backup owner the
// data pods name. Those blocks are rendered by the same code as the data
// pods'.
//
// Its API block binds APIPort on every interface and holds no token: a node
// without the ingress role serves its probes there, /health and /ready,
// which the kubelet reaches at the pod's own address and which are exempt
// from authentication, and, to loopback alone, the tool bridge and the
// telemetry receiver the boxes of its seats' executor runs dial (Crewlet's
// boxHostURL, which derives their address only from a listener loopback
// reaches, as every interface is), and refuses every other route, and every
// caller of those two off the pod, as it would an unknown one. Leaving
// api.port unset would bind nothing at all, and leave the pod with no probe
// to tell a seat pod that has joined the fleet and claims seats from one that
// is still starting, or has lost the data pods, and its boxes with no bridge
// to dial. It is given no public listener (api.public), which a node without
// the ingress role never binds: no box dials a seat pod from off the pod.
//
// A Shared pool's pods carry the pool's own placement label. A PerSeat pool's
// carry the seat label with the seat's handle, which the document refers to
// as ${CREWLET_SEAT}, so one document serves the whole pool and each seat's
// StatefulSet gives its pods their seat through Env. Like the data pods',
// the document holds the keyring and the object store's keys as values, and
// is kept in a Secret.
//
// The class's engine settings are in it as in the data pods', but for the API's
// (seatPodSettings).
//
// It fails when the keyring or an engine setting cannot be used, as Bootstrap
// does, when no data member is given, and when Seat does not match the pool's
// mode.
func SeatPodBootstrap(in *SeatPodInput) (*BootstrapDocument, error) {
	keyring, files, err := keyringOf(in.Keyring)
	if err != nil {
		return nil, err
	}
	if len(in.DataMembers) == 0 {
		return nil, errors.New("a seat pod joins the company's event stream through a data pod, and no data pod was given")
	}
	env := []corev1.EnvVar{nodeIDEnv()}
	labels := map[string]string{PoolLabel: in.Pool.Name}
	switch {
	case in.Pool.Mode == v1alpha1.SeatPoolPerSeat && in.Seat == "":
		return nil, fmt.Errorf("the pods of PerSeat pool %s run one seat each, and no seat was given", in.Pool.Name)
	case in.Pool.Mode == v1alpha1.SeatPoolPerSeat:
		labels = map[string]string{SeatLabel: "${" + EnvSeat + "}"}
		env = append(env, corev1.EnvVar{Name: EnvSeat, Value: in.Seat})
	case in.Seat != "":
		return nil, fmt.Errorf("the pods of Shared pool %s share its seats, and were given seat %s of their own", in.Pool.Name, in.Seat)
	}

	urls := make([]string, len(in.DataMembers))
	for i, host := range in.DataMembers {
		// Any one that answers will do; listing every member lets the
		// leaf rejoin through another when one is down.
		urls[i] = fmt.Sprintf("nats-leaf://%s:%d", host, LeafPort)
	}
	doc := bootstrapDoc{
		Node: nodeDoc{
			ID:            "${" + EnvNodeID + "}",
			Roles:         []string{roleSeats},
			Labels:        labels,
			MaxConcurrent: in.Pool.MaxConcurrentTurns,
			ManagedBy:     fileWriter,
		},
		API: &apiDoc{Host: "0.0.0.0", Port: APIPort},
		Store: storeDoc{
			Path: DataDir + "/store/crewlet.db",
			// Required on a node without the data role: what it keeps is
			// a cache of its seats' memory and its working rows, rebuilt
			// from the stream when it claims a seat.
			Scratch: true,
			Objects: objectsOf(in.Company, in.Class, in.Objects),
		},
		Stream: streamDoc{
			Type:     "embedded",
			Replicas: streamReplicas,
			Leaf:     &leafDoc{URLs: urls},
		},
		Coordination: coordinationDoc{Type: "embedded-kv"},
		Secrets:      keyring,
		Retention:    retentionDoc{BackupOwner: in.Class.Spec.Retention.BackupOwner},
		Logging:      jsonLogs,
	}
	return encodeBootstrap(&doc, seatPodSettings(in.Class), env, files)
}

// nodeIDEnv gives an engine container its pod's name, its node id.
func nodeIDEnv() corev1.EnvVar {
	return corev1.EnvVar{Name: EnvNodeID, ValueFrom: &corev1.EnvVarSource{
		FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "metadata.name"},
	}}
}

// objectsOf is store.objects, which every node of a company renders alike: the
// store that a new company's files go into. Crewlet records it and refuses to
// start a node that doesn't name the bucket recorded, until an administrator of
// the company has told the whole fleet where the files are to be: from then on
// it goes by that.
func objectsOf(c *v1alpha1.Company, class *v1alpha1.EngineClass, creds *S3Credentials) objectsDoc {
	doc := objectsDoc{Backend: objectBackend(class.Spec.Objects.Backend)}
	if class.Spec.Objects.Backend != v1alpha1.ObjectBackendS3 {
		return doc
	}
	doc.S3 = s3Of(c, &class.Spec.Objects.S3, creds)
	return doc
}

// s3Of is the part of a class's bucket that is the company's, and the keys it is
// reached with.
func s3Of(c *v1alpha1.Company, s3 *v1alpha1.S3BucketSettings, creds *S3Credentials) *s3Doc {
	doc := &s3Doc{
		Endpoint:  s3.Endpoint,
		Region:    s3.Region,
		Bucket:    s3.Bucket,
		Prefix:    ExpandTemplate(cmp.Or(s3.Prefix, defaultS3Prefix), c),
		PathStyle: s3.PathStyle != nil && *s3.PathStyle,
	}
	// Without credentials the engine uses the SDK's default chain: the
	// pod's workload identity or the node's role.
	if creds != nil {
		doc.AccessKeyID = creds.AccessKeyID
		doc.SecretAccessKey = creds.SecretAccessKey
	}
	return doc
}

// encodeBootstrap encodes a Tier A, the class's engine settings in it, with the
// environment and files it refers to. The hash covers the files too, so a new
// wrapped entry rolls the pods.
func encodeBootstrap(
	doc *bootstrapDoc, settings []v1alpha1.EngineSetting, env []corev1.EnvVar, files []BootstrapFile,
) (*BootstrapDocument, error) {
	encoded, err := json.Marshal(doc)
	if err == nil {
		encoded, err = withSettings(encoded, settings)
	}
	if err != nil {
		return nil, fmt.Errorf("encoding the bootstrap document: %w", err)
	}
	out, err := yamlOf(encoded)
	if err != nil {
		return nil, fmt.Errorf("converting the bootstrap document to YAML: %w", err)
	}
	h := sha256.New()
	h.Write(out)
	for _, f := range files {
		// Lengths first, so that no two different sets hash alike.
		_, _ = fmt.Fprintf(h, "\n%d:%s%d:%s%d:", len(f.Key), f.Key, len(f.Path), f.Path, len(f.Data))
		h.Write(f.Data)
	}
	return &BootstrapDocument{YAML: out, Hash: hex.EncodeToString(h.Sum(nil)), Env: env, Files: files}, nil
}

// companyWriters is api.auth.company_writers for a management policy: the
// token ids the engine lets change the company document, nil for every
// token.
//
// Under Enforce the operator is the document's only writer and overwrites any
// other revision, so an edit made with the access token, or in the dashboard
// it is signed into, would last until the next reconcile and nothing would
// say so. Naming the operator's own token as the only writer has the engine
// refuse that edit when it is made (403 config_managed), and its dashboard
// draws the document read-only. The engine's own writes (a provisioning pass
// recording what it found at a vendor) are not judged by the list, and drift
// correction still overwrites them.
//
// Observe names no writer: the operator never writes there, and the people
// running the engine are the document's owners, so a list would lock out the
// only writers it has. Seed names none either: it hands the document to the
// engine's own users after the first write, which is the whole point of it.
//
// The engine reads Tier A only at start, so a change of policy is a change
// of the bootstrap Secret, whose hash rolls the data pod: the new list holds
// from the restart on.
func companyWriters(policy v1alpha1.ManagementPolicy) []string {
	if policy == v1alpha1.ManagementPolicyEnforce {
		return []string{TokenOperator}
	}
	return nil
}

// loopback reports whether address, a data pod's api.external_url, names a
// host on the loopback interface: localhost in any case, which a browser
// reads as its own localhost, or a loopback IP (127.0.0.0/8, ::1). An address
// that does not parse is not on loopback.
//
// It is Crewlet's own judgement, copied (config.API.externalLoopback, over
// config.API.ExternalBase, which TestMirroredEngineDeclarationsAreUnchanged
// holds): the engine refuses to start with a second factor optional on any
// other address unless the acknowledgement is given, and the operator has to
// know the verdict before the engine does, to hold the pods back rather than
// start one that crash-loops. It is made on where the engine is told a browser
// reaches it, never on where the engine binds, which is every interface of
// the pod: the bind says who can open a socket, and the address where a
// person types their password.
func loopback(address string) bool {
	parsed, err := url.Parse(strings.TrimRight(strings.TrimSpace(address), "/"))
	if err != nil {
		return false
	}
	host := parsed.Hostname()
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// ManagementPolicyOf is a Company's spec.config.managementPolicy, with the
// API's default for a Company read before the API server defaulted it.
func ManagementPolicyOf(c *v1alpha1.Company) v1alpha1.ManagementPolicy {
	if p := c.Spec.Config.ManagementPolicy; p != "" {
		return p
	}
	return v1alpha1.ManagementPolicyEnforce
}

// keyringOf renders the keyring block, and the files a Vault keyring reaches
// the pod as. The keys come from a Secret, which anyone allowed to edit it
// can change, or a platform supplies, so they are checked here rather than
// trusted: a key the engine could not use would be found only when the engine
// refuses to start, or, for a short key, never.
func keyringOf(k Keyring) (keyringDoc, []BootstrapFile, error) {
	if len(k.Keys) == 0 {
		return keyringDoc{}, nil, fmt.Errorf("%w: it holds no key, and the engine needs one to seal its secret store", ErrKeyringInvalid)
	}
	if _, ok := k.Keys[k.ActiveKeyID]; !ok {
		return keyringDoc{}, nil, fmt.Errorf("%w: it holds no key %q, which is the active one", ErrKeyringInvalid, k.ActiveKeyID)
	}
	ids := slices.Sorted(maps.Keys(k.Keys))
	for _, id := range ids {
		// A wrapped entry is also a file named by its id, and a mounted
		// Secret's bookkeeping starts with a dot.
		if !keyIDPattern.MatchString(id) {
			return keyringDoc{}, nil, fmt.Errorf("%w: it holds a key %q, and a key id holds only letters, digits, '.', '_' and '-'",
				ErrKeyringInvalid, id)
		}
		if k.Vault != nil && strings.HasPrefix(id, ".") {
			return keyringDoc{}, nil, fmt.Errorf("%w: it holds a key %q, and the id of a key kept in Vault does not start with '.'",
				ErrKeyringInvalid, id)
		}
	}
	if k.Vault != nil {
		return vaultKeyringOf(k, ids)
	}
	doc := keyringDoc{ActiveKeyID: k.ActiveKeyID}
	for _, id := range ids {
		material := strings.TrimSpace(k.Keys[id])
		if key, err := base64.StdEncoding.DecodeString(material); err != nil || len(key) != keyringKeyBytes {
			return keyringDoc{}, nil, fmt.Errorf("%w: its key %q is not base64 of %d bytes, the form `crewlet secrets keygen` prints",
				ErrKeyringInvalid, id, keyringKeyBytes)
		}
		doc.Keys = append(doc.Keys, secretKeyDoc{ID: id, Material: material})
	}
	return doc, nil, nil
}

// vaultKeyringOf renders a keyring kept in Vault: secrets.vault in the
// document, and each wrapped entry and the CA bundle as files beside it. A key
// that is not a transit ciphertext is plaintext the class does not keep.
func vaultKeyringOf(k Keyring, ids []string) (keyringDoc, []BootstrapFile, error) {
	v := k.Vault
	doc := keyringDoc{ActiveKeyID: k.ActiveKeyID, Vault: &vaultDoc{
		Address:      v.Address,
		AuthMount:    v.AuthMount,
		Role:         v.EngineRole,
		TokenFile:    VaultTokenFile,
		TransitMount: v.TransitMount,
		TransitKey:   v.TransitKey,
		WrappedDir:   ConfigDir + "/" + vaultWrappedDir,
	}}
	files := make([]BootstrapFile, 0, len(ids)+1)
	for _, id := range ids {
		wrapped := strings.TrimSpace(k.Keys[id])
		if !strings.HasPrefix(wrapped, "vault:") {
			return keyringDoc{}, nil, fmt.Errorf("%w: its key %q is not a Vault transit ciphertext (vault:v<n>:...), and the "+
				"class keeps keyrings in Vault: a key held in the clear is never moved there by the operator", ErrKeyringInvalid, id)
		}
		files = append(files, BootstrapFile{Key: vaultWrappedDir + "." + id, Path: vaultWrappedDir + "/" + id, Data: []byte(wrapped)})
	}
	if v.CABundle != "" {
		doc.Vault.CAFile = ConfigDir + "/" + vaultCAPath
		files = append(files, BootstrapFile{Key: vaultCAPath, Path: vaultCAPath, Data: []byte(v.CABundle)})
	}
	return doc, files, nil
}

// ExpandTemplate replaces the variables of an EngineClass template (an S3
// prefix, a host name, a TLS Secret's name, an annotation of the mail server's
// Service) with a Company's namespace, name and UID. The API server has already
// refused a template with any other variable, so nothing else needs replacing.
func ExpandTemplate(template string, c *v1alpha1.Company) string {
	return strings.NewReplacer(
		"{{namespace}}", c.Namespace,
		"{{name}}", c.Name,
		"{{uid}}", string(c.UID),
	).Replace(template)
}

// issuerOf is api.auth.oidc for a Company whose spec.signIn.oidcClientID names
// its client at the issuer its class names, or nil for one that signs nobody
// in through an issuer. A client named with no issuer on the class, or at an
// address that is not https, is ErrIssuerSignInRefused.
func issuerOf(in *BootstrapInput) (*apiOIDCDoc, error) {
	issuer, client := in.Class.Spec.SignIn.OIDCIssuer, in.Company.Spec.SignIn.OIDCClientID
	switch {
	case client == "":
		return nil, nil
	case issuer == "":
		return nil, fmt.Errorf("%w: Company %s sets spec.signIn.oidcClientID, and EngineClass %s names no spec.signIn.oidcIssuer",
			ErrIssuerSignInRefused, in.Company.Name, in.Class.Name)
	}
	if u, err := url.Parse(strings.TrimSpace(in.ExternalURL)); err != nil || u.Scheme != "https" {
		return nil, fmt.Errorf("%w: Company %s sets spec.signIn.oidcClientID, and api.external_url is %s",
			ErrIssuerSignInRefused, in.Company.Name, in.ExternalURL)
	}
	offline := in.Class.Spec.SignIn.OIDCOfflineAccess
	return &apiOIDCDoc{Issuer: issuer, ClientID: client,
		OfflineAccess: offline != nil && *offline}, nil
}

// signInLimits is api.auth.limits from the class's spec.signIn, nil where it
// sets no limit Crewlet would not apply anyway. Each duration is written in
// the seconds the API states it in, which Crewlet's duration reader takes.
func signInLimits(s v1alpha1.SignInSettings) *apiLimitsDoc {
	l := apiLimitsDoc{
		SecondFactor:       secondFactor(s.SecondFactor),
		MinPasswordLength:  s.MinPasswordLength,
		MaxSessionLifetime: seconds(s.MaxSessionLifetimeSeconds),
		MaxIdleTimeout:     seconds(s.MaxIdleTimeoutSeconds),
		MaxStepUp:          seconds(s.MaxStepUpSeconds),
	}
	// Its zero is a limit, no grace at all, so only unset is left out.
	if s.MaxIssuerGraceSeconds != nil {
		l.MaxIssuerGrace = strconv.Itoa(int(*s.MaxIssuerGraceSeconds)) + "s"
	}
	if l == (apiLimitsDoc{}) {
		return nil
	}
	return &l
}
