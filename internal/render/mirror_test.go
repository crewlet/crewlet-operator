package render

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/crewlet/crewlet-operator/internal/engine/enginetest"
)

// mirror is a declaration of the engine whose decision the operator copies
// where no engine test can show the engine making it: the statement of a
// seat's executor (ExecutorOf), the member a launch runs on, the cell it places
// the run in, how the box reaches the seat's tools from there, and what of its
// provider and of the pod a box is
// given, which Crewlet reaches only when a seat launches a run, never on a
// write or in an answer of its API; and how a name says it holds a credential, which the
// tool-server API's refusal of a literal value copies and the engine never
// applies to a tool server's values, taking any literal there; and whether
// the address a data pod's engine is told is on loopback, and whether it is
// one the engine refuses to start on at all, which the render holds a data pod
// back on (and the API refuses where a Company or its class states it) and
// the engine shows only for the addresses a test tries; and which engine
// pod's boxes dial its tool bridge on loopback, which Crewlet decides from the
// listeners a node binds when it starts, and whether an executor run exports
// its traces and where, which it decides at each launch. A contract test
// cannot hold those to the engine, so the operator
// holds the code it read: the digest of each declaration as it was when it
// was read against the operator files that copy it.
type mirror struct {
	// file and name are the declaration's file in the crewlet module and
	// its name, as enginetest.Fingerprint takes it: a function's, a
	// method's or a constant's.
	file, name string
	// against is every operator file that copies the decision, each of
	// which a change to the declaration sends its reader to.
	against []string
	// decides is what the operator copies from it, for the reader the
	// test sends to it.
	decides string
	// digest is the declaration's enginetest.Fingerprint as it was read, at
	// the crewlet version read.
	digest, read string
}

// The operator files that copy a decision of the engine's, this table's own
// file, the engine files most of it is read from, and the crewlet version
// every mirror below was first read at.
const (
	executorGo     = "internal/render/executor.go"
	headsGo        = "internal/render/seatpod_providers.go"
	mirrorTable    = "internal/render/mirror_test.go"
	sandboxGo      = "internal/engine/sandbox.go"
	agentRunGo     = "internal/engine/agentrun.go"
	launchValuesGo = "internal/engine/launchvalues.go"
	launchSignInGo = "internal/engine/launchsignin.go"
	signInRouteGo  = "internal/providers/llm/harness/harnessprofile/signinroute.go"
	doctorGo       = "internal/providers/llm/harness/doctor.go"
	companyGo      = "internal/config/company.go"
	limitsGo       = "internal/executorkeep/limits.go"

	integrationsMd = "docs/guides/integrations.md"
	integrationsGo = "internal/config/integrations.go"

	gitSettingNameRead = "v0.1.1-0.20270102013151-6cf998820536"

	// optionalKeysRead is crewlet#293's engine, which every mirror it changed
	// was read again at, as crewlet#291's had been before it. A value that
	// resolves to nothing is left out where the layer that wins lists its key
	// in optional_keys, and holds a tool server back otherwise; a value a
	// provisioning pass mints for the seat is waited for whatever the
	// declaration says (refGap.hold), and no document the operator renders
	// asks for one.
	optionalKeysRead = "v0.1.1-0.20261021054645-37bd6f2e0c50"
	// toolCredentialsGo is where the engine decides what a value that
	// resolves to nothing does to a tool server or an executor run.
	toolCredentialsGo = "internal/engine/toolcredentials.go"
	// renderCompanyGo is the render of the company's own blocks.
	renderCompanyGo = "internal/render/company.go"
	// renderOptionalGo is the render's start values and its check of an
	// MCPServer's optionalKeys against the company.
	renderOptionalGo = "internal/render/optional.go"
	// configOptionalGo is the config reconciler's report of a start value
	// whose Secret holds nothing: left out under an optional key, and
	// otherwise an empty value that keeps a server from starting and that a
	// run starts without.
	configOptionalGo = "internal/controller/config_optional.go"
	// seatTypesGo is the Seat API.
	seatTypesGo = "api/v1alpha1/seat_types.go"
	// mcpServerTypesGo is the MCPServer API, and unitTypesGo the Unit API,
	// whose MCPCredentialValue a Seat's spec.mcp shares.
	mcpServerTypesGo = "api/v1alpha1/mcpserver_types.go"
	unitTypesGo      = "api/v1alpha1/unit_types.go"
	// toolServersMd and harnessesMd are the guides that state what a tool
	// server and an executor run are started with, and boxPodsMd the
	// contract of a box pod.
	toolServersMd = "docs/guides/tool-servers.md"
	harnessesMd   = "docs/guides/harnesses.md"
	boxPodsMd     = "docs/reference/box-pods.md"
	// renderBoxPodsGo writes the box shape and disk the admission policies
	// read, and boxShapeTestGo holds the policies to the engine's box pod.
	renderBoxPodsGo = "internal/render/boxpods.go"
	boxShapeTestGo  = "test/chart/boxshape_test.go"
	// The box pods policy, in the config and the chart, and the decision
	// that places the box pods beside the engine.
	boxPodsPolicyYAML      = "config/box-pods/box_pods_policy.yaml"
	chartBoxPodsPolicyYAML = "dist/chart/templates/box-pods/box-pods-policy.yaml"
	adr0016Md              = "adr/0016-run-box-pods-in-the-companys-own-namespace.md"
	// boxHomesGo is where the operator counts the box homes' claims, and
	// boxHomesTestGo the policy's test of the claims the engine makes.
	boxHomesGo     = "internal/controller/company_boxhomes.go"
	boxHomesTestGo = "test/chart/boxhomes_test.go"
	adr0019Md      = "adr/0019-keep-a-box-home-on-a-claim-of-a-checked-class-counted-by-claims.md"
	// runtimeMd is the page that states what an engine pod is made of and
	// where its boxes live, and multiTenancyMd the guide to hosting many
	// companies' engines on one cluster.
	runtimeMd      = "docs/concepts/runtime.md"
	multiTenancyMd = "docs/guides/multi-tenancy.md"
	// meshGo is where the controller leaves both ends of a seat pod's leaf
	// link out of a service mesh's capture, because the engine meters that
	// link off its own socket.
	meshGo = "internal/controller/company_mesh.go"
	// engineMCPGo, mcpConfigGo, orgGo and fileRulesGo are where the engine
	// decides which instances of a tool server it starts and with which
	// values, and which spellings of a header it refuses.
	engineMCPGo = "internal/engine/mcp.go"
	mcpConfigGo = "internal/config/mcp.go"
	orgGo       = "internal/org/organization.go"
	fileRulesGo = "internal/config/filerules.go"
	// mcpNamesGo is where the engine holds a tool server's name, tool
	// prefix, value keys and address to what every client can use.
	mcpNamesGo = "internal/config/mcpnames.go"
	// privateHostGo is where the engine says which hosts are on no public
	// network.
	privateHostGo = "internal/httpx/privatehost.go"
	// mcpToolsGo is where the engine sets each tool of a server at a level,
	// and refuses a sandbox listing of a server that holds a tool back.
	mcpToolsGo = "internal/config/mcptools.go"
	// renderOrgGo is the render of the org chart, a Seat's sandbox included.
	renderOrgGo = "internal/render/org.go"

	// bootstrapGo is the render of both Tier A documents, mcpbridgeGo where the
	// engine decides whether a node has a tool bridge, and bootGo which node
	// binds a public listener.
	bootstrapGo = "internal/render/bootstrap.go"
	mcpbridgeGo = "internal/api/mcpbridge/build.go"
	bootGo      = "internal/api/boot.go"

	// loopbackHostRead is the engine whose shared loopback rule
	// (httpx.LoopbackHost) an artifact origin's plain http was first read at.
	loopbackHostRead = "v0.1.1-0.20261202154517-2e30e3153585"
	httpxPublicGo    = "internal/httpx/public.go"

	// issuerRead is the engine its rules for an OpenID Connect issuer were
	// read at once merged, and the files they are read from.
	issuerRead   = "v0.1.1-0.20261202154454-4d64d34ee903"
	oidcGo       = "internal/oidc/oidc.go"
	oidcConfigGo = "internal/config/oidc.go"

	// signInRead is the engine the loopback judgement was first read at.
	signInRead  = "v0.1.1-0.20261018171039-c28489c9c9ca"
	apiConfigGo = "internal/config/api.go"

	// addressShapeRead is the engine the judgement of an address's shape was
	// first read at.
	addressShapeRead = "v0.1.1-0.20261019003935-7cf6955f22ea"
	addressGo        = "internal/render/address.go"
	// engineClassGo is the EngineClass API, which several decisions copied
	// from the engine are written into.
	engineClassGo = "api/v1alpha1/engineclass_types.go"
	normalizeGo   = "internal/config/normalize.go"

	// fleetBridgeRead is the engine whose tool bridge is the fleet's: the
	// node a box's call reaches relays it over the broker to the node holding
	// the run's seat, and a node without the ingress role binds no public
	// listener.
	fleetBridgeRead = "v0.1.1-0.20261026090300-7a96723be5ad"
	seatPoolsGo     = "internal/controller/company_pools.go"

	// executorRead is crewlet#388's engine, read at the head of its branch
	// before that change merged, where every agent seat's executor is its
	// harness's own run in a box. A launch picks the first member of the
	// seat's executor chain with an in-box runner that is not sitting out its
	// plan, and places the run by that member's run_in, else the catalogue's
	// default_run_in: the one run is the seat's turn, and every second agent
	// a seat once ran its code in is gone. A box on its node's own host, the direct
	// cell, dials the bridge on that node's own listener, on loopback, where
	// the node serves the route: one with the ingress and seats roles that
	// binds a listener, the public one where it binds one, which is a data
	// pod. A direct box lives under providers.sandbox.local.state_dir, is
	// seeded with its member's login, and is given of the pod's environment
	// the allowlisted part alone; a run starts without a value of its
	// environment that resolves to nothing.
	executorRead = "v0.1.1-0.20261026201916-b7ebd490a7d1"
	// uncappedRead is crewlet#546's engine: an executor run is uncapped unless
	// the Company or the Seat sets a round cap. providers.sandbox's
	// default_max_turns left out or 0 caps nothing, and the constant that
	// held the shipped 96 is gone; (*SandboxProvider).MaxTurns is where the
	// engine says it now, which the Company's spec.sandbox.defaultMaxTurns
	// and the Seat's spec.sandbox.maxTurns render.
	uncappedRead = "v0.1.1-0.20261101204309-4f58b2b8380e"
	// executorFinalRead is crewlet#388's engine again, read at the head of
	// its branch once crewlet's main to 7cd6b68b80 was merged into it,
	// before that change merged. A node without the ingress role that runs
	// seats now serves its own direct boxes the tool bridge and the
	// telemetry receiver on api.port, to loopback alone, where loopback
	// reaches the listener (boxHostURL, reachedOnLoopback), so a seat pod's
	// Direct boxes need no address of the operator's and nothing on a seat
	// pod dials the public route; a direct box exports its traces to its
	// own node's listener where the node forwards them (BuildOtelReceiver,
	// withTelemetry). A box is handed its entry's whole env (entryEnv,
	// SandboxEnv); a direct job lost with its engine is carried on, never
	// collected (jobEnd, carryOnLost); a box on the host lives under the
	// company's box root (BoxRoot); a boot floors
	// each seat's fencing epoch within the coordination window
	// (attachCoordination); and runEnvironment and sandboxMCP renamed a
	// parameter. Each mirror that moved was read again at it.
	executorFinalRead = "v0.1.1-0.20261028203606-c6ba342a52ad"
	// envSignInRead is crewlet#452's engine, read on crewlet's main where it
	// merged (e0328e5d9d), which adds auth.mode env: a providers.llm entry
	// whose env alone signs its harness in. The names
	// that sign a harness in beyond its token and key variables moved from a list
	// of the Claude Code runner's (executor.ClaudeCodeCredentialEnv, now
	// gone) into the harness's profile (sign_in_env, which only claude-code's
	// names), so entryEnv and entrySignInName ask CredentialEnvNames, which
	// reads it, where they asked the runner's list.
	// For every profile the engine ships the names are the ones they were, in
	// their order, so what a run is handed and whether it signs in are as at
	// executorFinalRead, and the render's copy follows the profile instead.
	// A box of an entry that signs in with no login (api-key, env) is seeded
	// with none (SandboxCredentials), which the render's verdict never
	// counted on: such an entry signs a box in by a variable. And SandboxEnv
	// carries the engine's zone into every executor run's box, whatever its cell:
	// the zone it reads a reset the harness names without one in, the engine's
	// own TZ where it names a zone the system knows, and UTC otherwise
	// (childZone), its name harnessprofile.ZoneVariable, which an entry's env
	// may not set.
	envSignInRead = "v0.1.1-0.20261029083537-e0328e5d9daf"
	otelGo        = "internal/sandbox/otel.go"
	// topologyGo is the render's pod sizes, which several rows name.
	topologyGo        = "internal/render/topology.go"
	localGo           = "internal/sandbox/local.go"
	kubeGo            = "internal/sandbox/kube.go"
	kubeClosedGo      = "internal/sandbox/kube_closed.go"
	browserGo         = "internal/config/browser.go"
	configSandboxGo   = "internal/config/sandbox.go"
	localBoxGo        = "internal/sandbox/local_box.go"
	llmProviderTypes  = "api/v1alpha1/llmprovider_types.go"
	listenersGo       = "cmd/crewlet/listeners.go"
	bridgeGo          = "internal/api/mcpbridge/mcpbridge.go"
	boxReachGo        = "internal/engine/boxreach.go"
	companyWorkloadGo = "internal/controller/company_workload.go"

	// bootRevisionRead is crewlet#391's engine, read at the head of its branch
	// before that change merged. A node starts on the revision its own store
	// names, which the engine moves only once an apply has succeeded, and a
	// node whose store is scratch starts on nothing: decideFile reads no
	// store for it, and OpenNode deletes the file before it opens it. A seat
	// pod's Tier A sets that store (SeatPodBootstrap), so the secret sync
	// keeps nothing for a seat pod the fleet does not list whose engine is not
	// running (judgeUnlisted). No engine test can show it: a node starts on a
	// scratch store only without the data role, and such a node needs a data
	// node's broker to start, where enginetest starts one data node alone.
	bootRevisionRead = "v0.1.1-0.20261026181807-528aee549682"
	seedGo           = "cmd/crewlet/seed.go"
	storeGo          = "internal/store/store.go"
	configServingGo  = "internal/controller/config_serving.go"

	// bootBoundsRead is the engine every bound on a data pod's and a seat
	// pod's boot the controller adds up was read at.
	bootBoundsRead = "v0.1.1-0.20261019181514-fb36f0c31127"

	// gitletRead is crewlet/crewlet#298's engine, Gitlet's, read at
	// the head of its branch, where every bound the windows were read from
	// that it moved was read again. Gitlet's code log is an eighth state
	// log, so a data pod's admission reads eight maintenance windows (admit
	// reads one per registered domain, and the register grew). The join
	// reads every log's trim floor once, each by its key and all at once
	// (readFloors, readFloorsOf, (*FleetStore).Floor), where it listed the
	// fleet's floors once for the join and once more for each log
	// ((*FleetStore).Floors, gone, and trimFloor, which only a write's fence
	// reads now, so no boot waits on it). The object store's fleet record is
	// agreed in casRetry's attempts, bounded by their number, not by time,
	// where retryRaces (gone) asked again within the client's 5 s default. A
	// log's stats and its record at a sequence are read through ReadWith on
	// their caller's context, asked again while the broker answers none,
	// where each was one request at the client's default. What else moved
	// in the declarations read here moved no bound: the queue's
	// registrations name how many answers they run at once, the
	// provisioning reads hand their value back rather than set it from a
	// closure, the nats bucket's uploads share a window sized for the link
	// they cross, the S3 client counts into the node's metrics, and a log's
	// start words one refusal anew. A bound moved outside them: the change
	// that gave the registrations their answer counts also gave the estate
	// service a second lane, for a push's proposals, which a data node
	// registers beside the shared one, one more flush on its boot. That
	// registration is made below serveEstate, whose own code did not change,
	// so no declaration read here showed it, and the windows missed it until
	// gitLaneRead.
	gitletRead = "v0.1.1-0.20261025200628-15c2f1a96275"

	// gitLaneRead is crewlet/crewlet#298's engine with the estate service's
	// git lane, on which a node with the gitlet role answers the git reads of
	// its repositories, read where serveEstate was read again against the
	// windows. The estate service registers its lanes one after another,
	// each one flush, and every data node registers two, the shared lane and
	// the proposals', which the windows counted as one: the proposals' lane
	// came in on the branch below serveEstate, whose own code did not change,
	// so the service's Serve and its lanes are read now too, and the queue's
	// Serve and flush, which make each registration one flush. The git lanes
	// are registered only beside a git half, which serveEstate hands the
	// service only on a node with the gitlet role, and no pod the operator
	// runs has that role. Every other registration the windows count was read
	// down to the queue there too: the steer answerer and the fleet broker
	// register in their step's own code (armSteer, serveFleetBroker), and
	// the history answerer, the inbox relay and the presence answerer each
	// register one subject, in a function one call below their step
	// (eventfan's Serve, (*inboxRelay).serve, presence's (*Hub).Start),
	// which are read now as well, so a registration added in any of them
	// moves a digest, as one added to the estate's lanes does.
	gitLaneRead = "v0.1.1-0.20261026025520-adba06740326"

	// hedgeCeilingRead is crewlet/crewlet#298's engine where a leader read is
	// asked again while nobody answers it and every read asked that way has
	// a ceiling, read where the bounds it moved were read again against the
	// windows. A leader read is asked as a log's reads were, each request
	// presumed lost after its term and the next sent beside it, and one on a
	// context with no deadline is held to the client's DefaultTimeout before
	// it is asked ((*Leader).get, ask, askTimed, NewLeader, ReadBoundedWith),
	// where get applied that bound itself: the windows' leader reads keep
	// their 5 s, as does the broker's limit read, which is asked the same
	// way now ((*Queue).budget). A read asked that way from the start, a
	// state log's state and its record at a sequence among them, ends at its
	// timing's Lookup where its caller set no deadline (ReadWith, with the
	// queue's timing: (*Queue).provisioning, Clustered.Timing), where it was
	// asked for as long as its caller's context lived: the windows count a
	// boot's reads of a state log at that ceiling now, where they counted
	// each at the term of one request for want of a bound. A certified
	// listing's key index is a listing of the bucket's subjects from its
	// leader, one page for a list as short as the nodes' positions
	// (keysUnder, (*Leader).Subjects, page, sorted), where it was two
	// requests, which takes 5 s off the join's listing of them. The nats
	// bucket's lookup is held to Lookup by ReadWith rather than by a context
	// of its own, its open hands the piece reads of a bucket across a link a
	// longer term, and a log's read of a record across a link is given its
	// crossing beside the read term, none of which moves a bound.
	hedgeCeilingRead = "v0.1.1-0.20261026010533-a5bf068300dd"

	// clockSkewRead is crewlet/crewlet#298's engine that measures each node's
	// clock against its broker's (clock_skew), read where the fleet's
	// positions listing was read again against the windows. Each row the
	// listing answers now carries the instant the broker stored it, which the
	// walk of the register's node class hands on from the entry it holds
	// already ((*FleetStore).eachPositionKey) and Positions sets on the row:
	// the listing asks nothing it did not, so the join's listing of the
	// positions keeps its 20 s. That walk was read by no row, though, and nor
	// was the way from it to the certified listing it is, a fleet bucket's
	// filtered walk with the leader reader it addresses
	// ((*FleetStore).eachUnder, eachEntryUnder, newLeaderReader), or the
	// steps of the pass between listUnder and the functions that bound them
	// ((*pass).walk, stop, certify and close), or the read back of a key the
	// pass did not deliver live ((*leaderReader).last, (*Leader).Last). A
	// request added in any of them would have moved no digest, so they are
	// read here too, and each makes no more requests than the windows count
	// for a listing. No row read the way the other reads of one key the
	// windows count reach that same leader read either (a log's trim floor
	// and its maintenance window, the object store's fleet record and the
	// rounds of its create): the store's read of a key's live value
	// ((*FleetStore).get, getLatest, (*leaderReader).live) and its create
	// ((*FleetStore).create). Nor did any row read what bounds the write each
	// of those rounds makes before its read: a settled update, which waits
	// out the leader's answer that another write to the key is still in
	// flight, no longer than the client's DefaultTimeout where its caller set
	// no deadline (settled, settledBucket.Update, settledBucket.settle and
	// jsinflight's Decide). Each read is one leader read of the key, and each
	// round's write one settled update, at the client's 5 s there, and they
	// are read here as well. At writeCrossingRead a write across a link is
	// given its bytes' crossings beside those 5 s, and those four rows are
	// read again there.
	clockSkewRead = "v0.1.1-0.20261026011712-cbc031701107"

	// tenLogsRead is crewlet/crewlet#298's engine at the pushed head of its
	// branch once the branch had taken crewlet's main in
	// (crewlet/crewlet@ec453fd43), where each of the 116 rows read against
	// bootWindows was compared again: 104 hold there, and the twelve that
	// had moved, two of them gone, are read again and recorded at this
	// version. The registered domains are ten there:
	// main brought the chat log and Ask Crewlet's to the branch's eight. No
	// digest sees that, but two loops of the boot that the windows count read
	// once for each domain, the admission's read of each log's maintenance
	// window (admit, over maintenanceStreams) and the join's read of each
	// log's stats ((*stateLog).replayable), so a data pod's window counts
	// ten of each. None of the twelve asks the broker for more than its
	// decision text now says:
	//   - (*Engine).join and (*Engine).startStateLog are crewlet#311's, which
	//     the branch now carries: the join words the domains it failed on in a
	//     list (words.And), and the state log
	//     hands its logs a nudge of the seat-claim gate (e.nudgeAdmission),
	//     a signal on a channel. And (*stateLog).start hands each log's runner
	//     a hook for its first drain and one for when its loop comes level,
	//     both run by the loop, never by the boot (crewlet/crewlet@420a7b0fa,
	//     @9da72601f), and the reading of the log's end it took paired with
	//     where the runner stands, a value in memory (@19aa26ea1).
	//   - estate's Serve gives the engine writes a Gitlet node answers for its
	//     peers a bound of their own, a channel made with the one server that
	//     every lane answers through (@7468263a7): the lanes are registered as
	//     they were.
	//   - attachCoordination floors each seat's fencing epoch above the
	//     epochs its sandbox runs carry, one listing of the runs and a floor
	//     for each seat (floorSeatEpochs, crewlet/crewlet@e30315557), under
	//     the same sequence ceiling as the buckets, so the step keeps its
	//     window and its row says what the window holds.
	//   - The inbox relay is the live relay (crewlet/crewlet@da95cd841):
	//     armLiveRelay hands one relay every domain whose applier announces
	//     (liveDomains) and the check of which of them this node's copy holds
	//     out of service, and the relay hands each batch to its domain's
	//     listener (deliverLive). Neither is a request on the boot: it serves
	//     every domain on its node's one subject, registered once through
	//     (*liveRelay).serve, so a data pod's boot counts it as the one flush
	//     the inbox relay was, and a node without data registers none. The
	//     two rows name the relay's declarations in liverelay.go, and
	//     inboxLiftRead, at which armInboxRelay was read last, goes.
	//   - (*FleetStore).eachPositionKey hands its one class to
	//     eachPositionPrefix, which walks the positions register under a
	//     prefix of key segments, since an operator's acknowledgement is
	//     filed under its log as well (crewlet/crewlet@9aed87eaa). The walk
	//     moved there whole, still one filtered walk, so eachPositionPrefix is
	//     read now too, and the join's listing of the positions keeps its
	//     20 s.
	//   - startCore opens Ask Crewlet's reader and writer (openAssistant),
	//     which ask the broker nothing, and starts its erasure of a removed
	//     person past the boot (crewlet/crewlet@f2431f16c); armHistory builds
	//     no reader on a node without data, and a data node registers its
	//     answerer as before (crewlet/crewlet@d6b1ec595); armPresence hands
	//     the presence hub the node's objective meter
	//     (crewlet/crewlet@16fb72df3), and the hub registers its one subject
	//     under the name a chat room's presence shares
	//     (crewlet/crewlet@c434ea10e); and createKey tells a create the broker
	//     did not answer from one it refused (crewlet/crewlet@387ed35c9).
	tenLogsRead = "v0.1.1-0.20261102031859-ec453fd43cc8"

	// The engine files most of the bounds on a boot are read from, and the
	// guide that quotes the windows they add up to.
	jsprovisionGo     = "internal/jsprovision/jsprovision.go"
	hedgeGo           = "internal/jsprovision/hedge.go"
	jsapiGo           = "internal/jsapi/jsapi.go"
	jsapiLeaderGo     = "internal/jsapi/leader.go"
	jsapiListingGo    = "internal/jsapi/listing.go"
	jsapiNewestGo     = "internal/jsapi/newest.go"
	jsapiEveryGo      = "internal/jsapi/every.go"
	jsapiProvenGo     = "internal/jsapi/proven.go"
	jsapiCopyGo       = "internal/jsapi/passes.go"
	jsapiSettingsGo   = "internal/jsapi/settings.go"
	jsapiWriteGo      = "internal/jsapi/write.go"
	embeddedGo        = "internal/queue/jetstream/embedded.go"
	queueContractGo   = "internal/queue/queue.go"
	queueGo           = "internal/queue/jetstream/queue.go"
	queueWriteGo      = "internal/queue/jetstream/write.go"
	copyReadGo        = "internal/queue/jetstream/copyread.go"
	domainLogGo       = "internal/queue/jetstream/domainlog.go"
	scatterGo         = "internal/queue/jetstream/scatter.go"
	stateLogGo        = "internal/engine/statelog.go"
	ceilingsGo        = "internal/engine/statelogceilings.go"
	backendsGo        = "internal/engine/backends.go"
	filesRecordGo     = "internal/engine/objectbackends.go"
	filesFollowedGo   = "internal/objstore/whereabouts/whereabouts.go"
	filesRecordKVGo   = "internal/coord/kv/objectbackends.go"
	recordClassGo     = "internal/coord/kv/modelrecords.go"
	leftConsumersGo   = "internal/engine/leftconsumers.go"
	lastHolderGo      = "internal/engine/lastholder.go"
	walkGo            = "internal/coord/kv/walk.go"
	positionsGo       = "internal/coord/kv/positions.go"
	fleetGo           = "internal/coord/kv/fleet.go"
	settleGo          = "internal/coord/kv/settle.go"
	leaderCopyGo      = "internal/coord/kv/leaderpass.go"
	harnessPendingGo  = "internal/coord/kv/harnesspending.go"
	coordValuesGo     = "internal/coord/values.go"
	natsObjGo         = "internal/objstore/natsobj/natsobj.go"
	troubleshootingMd = "docs/guides/troubleshooting.md"

	// artifactOriginRead is the engine the artifact origin was first read at.
	artifactOriginRead = "v0.1.1-0.20261020171236-91f9788515e6"
	artifactsConfigGo  = "internal/config/artifacts.go"
	exposureMd         = "docs/guides/exposure.md"
	companyTypesGo     = "api/v1alpha1/company_types.go"
	companyExposureGo  = "internal/controller/company_exposure.go"

	// kindSummariesRead is crewlet/crewlet#3418's engine, which says each
	// artifact kind to an agent in fewer words and changes nothing else in the
	// table: the kinds framed from the artifact origin are still HTML pages and
	// designs alone.
	kindSummariesRead = "v0.1.1-0.20261224175518-c34d7b063d0e"

	// entryRulesRead is crewlet#534's engine, read on crewlet's main where it
	// merged (1ecc48d5ca), which holds an MCP server's name, tool prefix, url
	// and value keys to what every client can use. sandboxMCP gives no box a
	// server whose url, once resolved, Crewlet would not dial: plain http to
	// a host on a public network, or a user name or password in it. The
	// render's copy holds as it was: the API refuses such a url, and any
	// ${NAME} in one, so a rendered server's url is the literal Crewlet
	// dials, and every box that scopes the server is given it.
	entryRulesRead = "v0.1.1-0.20261101172218-1ecc48d5ca08"
	// privateHostRead is crewlet/crewlet#3844's engine, read on crewlet's main
	// where it merged (93b23e10c6). The rule for a host on no public network
	// moved, as it was, from MCPPrivateHost to httpx.PrivateHost, which the
	// atlas reads too, and MCPAddressProblem calls it by that name. Neither
	// rule changed, so the render's copies hold.
	privateHostRead = "v0.1.1-0.20261227074530-93b23e10c635"
	// mcpAccessRead is crewlet/crewlet#586's engine, read on crewlet's main
	// where it merged (60028e53a8), where an MCP server reaches an agent
	// seat through one grant on its entry (ADR-0076). mcp_servers[].access
	// absent reaches every agent seat, and written reaches the seats it names,
	// a unit standing for every agent seat beneath it at any depth
	// (placeSeats). Grants is Reach on a server that is on,
	// so a per-seat server starts a child for every agent seat it reaches,
	// whether or not the seat holds an mcp_env block for it (seatSpecs, which
	// asks Grants, is unchanged), and sandboxMCP gives a box only a server its
	// seat is granted. The render follows it: markStarted starts a seat's
	// instance and box by reaches, and the API's access renders the grant.
	mcpAccessRead = "v0.1.1-0.20261102112847-60028e53a804"
	// mcpAccessGo is where the engine decides whom a tool server reaches.
	mcpAccessGo = "internal/config/mcpaccess.go"
	// toolApprovalRead is crewlet/crewlet#591's engine, read on crewlet's main
	// where it merged (7b43d84822), which adds the approve level (a call to such a tool waits for a
	// person's answer) and starts a tool nothing sets at the level its hints
	// give it (allow for a tool its server marks read-only, approve for
	// every other). A server whose entry sets no default of allow may then
	// hold any tool back, so the engine refuses a sandbox listing of it and
	// sandboxMCP gives no box one. The render follows it: it writes Approve,
	// refuses such a listing on the Seat, and starts no value a box would
	// be given such a server.
	toolApprovalRead = "v0.1.1-0.20261102170345-7b43d84822ae"
	// mcpLimitsRead is crewlet/crewlet#594's engine, read on crewlet's main
	// where it merged (bb2df11096), which lets a unit's lead narrow an MCP
	// server for their own teams (mcp_limits on a seat or a unit, a server
	// turned off with enabled: false): each agent seat is held to the
	// strictest of its own limits and every enclosing unit's
	// (resolveMCPLimits). Grants reads a limit that turns a server
	// off, so a per-seat server starts no child for such a seat, and
	// sandboxMCP gives a box no server a seat's limits hold a tool of back, a
	// listing the engine refuses (validateMCPLimits); MCPToolPolicy.validate's
	// tool key rule moved into toolKey, unchanged, which the limits share.
	// The render follows it: markStarted starts nothing of a server a limit
	// turns off for the seat and gives its box no server a limit holds back,
	// the API renders spec.mcpLimits, and the Seat's sandbox listing of such
	// a server is refused.
	mcpLimitsRead = "v0.1.1-0.20261102203033-bb2df1109698"
	// sessionContinueRead is crewlet/crewlet#581's engine, read on crewlet's
	// main where it merged (d8bf4ed905): a relaunch within a turn continues the
	// turn's kept session in whichever box it gets. (*agentLauncher).launch
	// moved for that alone. It picks its member first, before the seat's
	// headroom is checked, because the floor it is checked against is the
	// continued session's context and the brief that continues it, which only
	// a member of the harness that wrote the session takes up; it announces the
	// pick's hand-offs once that check passes; it hands the launch's request
	// the session it continues with its briefs; and it reads the box's word on
	// the session the box started off the run's first request to its bridge.
	// It takes the run's cell from memberCell — the member's own run_in, else
	// the catalogue's default_run_in — which the cell a relaunch target names
	// reads too, so memberCell is mirrored beside it. The member it picks, the
	// cell it places the run in, the bridge it refuses and the environment it
	// starts the run with are as at crewlet/crewlet#568 (bf46fbdfdd).
	sessionContinueRead = "v0.1.1-0.20261103062224-d8bf4ed90508"
	// digitaloceanRead is crewlet/crewlet#632's engine, read on crewlet's main
	// where it merged (ca806e577e) and again at e49a3efa1c, where
	// crewlet/crewlet#641 is in main too: a person creates each agent's personal
	// access token and the engine proves its scopes against the level, and
	// DigitalOcean joins the lanes and the seat credential kinds. Beside #627's
	// box defaults, laid lowest and never judged as a sign-in, a seat's own
	// credential at an integration handed to a tool in its box
	// (credentialVariables, such as doctl's DIGITALOCEAN_ACCESS_TOKEN set to
	// the seat's token) stays in the box and out of the run's sign-in, which
	// newExecutorRun, main's name for a box run, judges without
	// runEnvironment's tools. The names that sign a harness in moved into its
	// profile (harnessprofile's CredentialEnvNames), which the provider's
	// CredentialEnvNames now reads. The launch and newExecutorRun, which
	// #298's landing recorded, are read again here, where #298, #632 and #641
	// are all in main. #641 writes an integration's box files in a setup step
	// of their own and hands the variables naming them beneath everything in
	// the box (homePaths), none of them in the run's sign-in, so no verdict
	// the operator copies moves.
	digitaloceanRead = "v0.1.1-0.20261103231155-e49a3efa1c55"
	// writeCrossingRead is crewlet/crewlet#1092's engine, read at the head of
	// its branch (c4d05adf36) before that change merged, where every boot row
	// it moved, and every row that counts a write, was read again against the
	// windows. A write whose caller set no deadline waits the request term,
	// 5 s, which the engine now states rather than inherits from its client
	// library (jsapi.RequestTerm, set on every client API.Client builds),
	// and, where its connection crosses a link, the time its bytes take to
	// cross it at the object store's floor, 30 s a MiB (objstore.MiBPace),
	// for each of up to three sends (jsapi.WriteSends): its message and the
	// request's protocol line, 1 KiB (jsapi.Sending, requestOverhead), the
	// first send's crossing beside the term (WriteBound) and each later
	// send's added to it, the whole fixed when the write starts (Budget). A
	// coordination store is told where it is opened how its connection
	// reaches its buckets (coord/kv's Reach): across a link on every node
	// that is not a broker member, a leaf among them, and in its own process
	// on a member (the engine's coordinationStoresOf and coordinationReach,
	// from acrossLink, which openObjects hands the nats bucket too). A
	// settled bucket's Put, its own now (settledBucket.Put), and each of its
	// conditional writes are given their budget's whole bound at once
	// (settledBucket.budget, Sends.Whole): the request term and three
	// crossings of the key, the value and the header block kv counts beside
	// them (kvHeaderBytes, 146 bytes), at the bucket's pace (Reach.pace); and
	// Decide waits out a write in flight within that budget (Sends.Pause),
	// where it waited within the client's DefaultTimeout. Seven rows moved,
	// and are read again and recorded at this version:
	//   - settled keeps its bucket's pace, from the reach the bucket was
	//     opened with, where it kept the client's timeout;
	//   - settledBucket.Update hands settle the value it writes, which the
	//     write's budget counts;
	//   - settledBucket.settle decides a write within one budget, every
	//     attempt in its whole bound, where it handed Decide the timeout;
	//   - Decide waits within the budget it is handed, where it waited within
	//     the fallback it was handed;
	//   - attachCoordination takes the stores' configuration, their reach
	//     among it, from coordinationStoresOf, and opens the same buckets and
	//     floors the same epochs under the same ceiling;
	//   - openObjects reads whether the node crosses a link through
	//     acrossLink, the expression it held before, and still agrees the
	//     record on the boot's own context;
	//   - newQueueOn records its connection's pace (linkPaceOf), asking
	//     nothing.
	// A data pod is a lone member, whose connections are its own process's:
	// its writes cross nothing and keep the request term, so no window of a
	// data pod moves. A seat pod is a leaf, which reaches the buckets across
	// its link. Its coordination bring-up stays under its ceiling, which
	// every write in it ends by, but the agreement of the object store's
	// record runs on the boot's own context, and each of createKey's eight
	// writes of the record is given three crossings of it: 0.81 s in all on
	// the event stream, and at most 7.64 s on S3, which a seat pod's startup
	// window must count (seatPodStartupSeconds). Three rows whose code did
	// not move counted a write at the client's 5 s (AgreeObjectBackend,
	// PutAdmission and createKey); each says what bounds the write now, and
	// is recorded here too. MiBPace, which paced a body alone, paces a
	// write's request across a link as well, and is recorded here too. And
	// the declarations every write the windows count is bounded by now, the
	// request term, the budget, the reach and the record, are read here for
	// the first time.
	writeCrossingRead = "v0.1.1-0.20261112182003-c4d05adf3677"
	// engineClientGo is the operator's client of the engine's API.
	engineClientGo = "internal/engine/client.go"
	// rowCrossingRead is crewlet/crewlet#1154's engine, read at the head of its
	// branch (4a303b5367) before that change merged, where the one row it moved
	// was read again against the windows. A run's record in the coordination
	// store weighs up to coord.MaxValueBytes, and the engine held several of
	// its writes to a flat reason of its own, five seconds, ten or thirty,
	// which cut a large record while its bytes were still crossing a slow link
	// (crewlet/crewlet#1076). Each such write is now given its caller's reason
	// and the time a record at its bound takes to cross the node's connection
	// to the store, for every send the store may make of it, a figure kv
	// derives from the rule its own writes are given rather than counting it a
	// second time (Reach.valueCrossing, which the store's ValueCrossing
	// answers): the crossing of one send, its key, its value and the header
	// block kv counts beside them at the connection's pace, which
	// settledBucket.budget counted itself and now takes from that rule
	// (sendCrossing). One row moved, and is read again and recorded at this
	// version:
	//   - settledBucket.budget gives a write the budget it gave, one
	//     jsapi.Budget of the same crossing, now sendCrossing's.
	// No window moves. Every write the windows count is given the bound it
	// was: the request term and, where the node's connection crosses a link,
	// three crossings of its key, its value and kvHeaderBytes at the object
	// store's floor, so the agreement of the object store's record on a seat
	// pod's boot is still given 0.81 s of crossings on the event stream and at
	// most 7.64 s on S3 (seatPodRecordSeconds),
	// and a data pod's writes still cross nothing. sendCrossing, which that
	// budget now rests on, is read for the first time. The figure derived from
	// it for a run's record (Reach.valueCrossing, coord.MaxValueCrossing) and
	// the waits it is added to, a write of a run's record and the sandbox's
	// capture, standby and end waits, bound no step of a boot and nothing the
	// operator renders, so they get no row.
	rowCrossingRead = "v0.1.1-0.20261114051159-4a303b5367a7"
	// arrivalRead is crewlet/crewlet#1154's engine again, read at the head of
	// its branch (22813731ac) after two more rounds of its review, before that
	// change merged. Every change of a run's record begins with a leader's
	// read of it, and that read was presumed lost at the read term and held to
	// the 30 s lookup ceiling whatever its reply's size, so a record of
	// megabytes could not be read across a slow link at all, and one on a
	// member's own connection was asked again while the leader still built its
	// first reply (crewlet/crewlet#1149, #1153). A leader's read of a message
	// that may be that large is now given the time its reply takes to ARRIVE
	// beyond the read term and beyond the ceiling (Timing.Arriving), since the
	// ceiling is the broker's longest silence and a reply on its way is none:
	// its handling in the engine's own processes, a second for every mebibyte
	// of the reply (HandlingPace), on every connection, and its crossing at
	// the link's pace where there is a link (Arrival). Nine rows moved, and
	// are read again and recorded at this version:
	//   - NewLeader keeps no term of its own: a reader's term is the read term
	//     and the arrival it carries, none for a reader of small messages;
	//   - (*Leader).get asks with its reader's arrival, and its bound and that
	//     arrival where its caller set no deadline;
	//   - ask asks on the read timing grown by the arrival it is handed,
	//     through askWith, which now holds the ReadBoundedWith askTimed held,
	//     and askTimed asks through askWith too, deciding what it decided;
	//   - newLeaderReader gives the reads of a bucket whose values are
	//     budgeted to what one key holds, the sandbox runs' alone
	//     (holdingLarge), the crossing of a reply that large at the bucket's
	//     pace (Leader.Deciding), none in process;
	//   - (*Queue).leaderCarries routes a leaf's read by the transport alone;
	//   - (*DomainLog).At reads a record on the queue's timing grown by the
	//     arrival of the log's largest record, which (*Queue).DomainLog fixes
	//     when the log is opened (recordArrival);
	//   - (*Coordinator).keepLater makes the stamp of a spool a stopping
	//     coordinator drops under its caller's context, and decides what it
	//     decided: the upload runs off the read, on the coordinator's lifetime.
	// One window moves. A data pod verifies its last log's checkpoint, past
	// the consumers' window, with a read of the log's state, 30 s, and a read
	// of its record, which is now held to the ceiling and that record's
	// arrival: on the pod's own connection, which crosses nothing, the
	// handling of the largest record the log may hold, never more than a
	// message at the transport's ceiling (largestMessage, MaxPayloadBytes,
	// 8 MiB), whose reply is 11,185,836 bytes (ReplyBytes): 10.67 s, counted
	// as 11. So dataPodBootSeconds goes from 1536 to 1547, 1647 with the event
	// stream's bucket and 1787 on S3, and the EngineClass's startup floors
	// follow. What bounds that read now is read for the first time: askWith,
	// Timing.Arriving, recordArrival and largestMessage, and Arrival,
	// Handling, HandlingPace, Crossing, ReplyBytes and replyOverhead in jsapi,
	// with queue.MaxPayloadBytes, the max_payload an embedded member's server
	// holds its connections to. embeddedOptions, which hands the server that
	// figure, is not read, since it changes with every setting of the broker:
	// Crewlet's TestTheEmbeddedServerCarriesWhatTheContractPromises and
	// TestTheClientIsToldTheCeiling require the server and its client to hold
	// exactly MaxPayloadBytes. No other window moves: every other leader read
	// the windows count is of a bucket of small values, given no arrival, and
	// a boot reads the sandbox runs, the one bucket declared large, only in
	// the coordination buckets' window (attachCoordination), which bounds
	// that step whatever each of its reads is given, so Leader.Deciding and
	// holdingLarge get no row. A seat pod opens no state log, so its window
	// holds.
	arrivalRead = "v0.1.1-0.20261114091808-22813731ac54"
	// oneWindowRead is crewlet/crewlet#1525's engine (#1035's piece 3c), read
	// at the head of its branch (1fbb35148c) before it merged: a link's queue
	// owns one window that its uploads, downloads, walks and replay pulls
	// share both ways. No boot window moves: the window is no larger than
	// either direction's was.
	oneWindowRead = "v0.1.1-0.20261118095834-1fbb35148cb3"
	// leaseAccountRead is crewlet/crewlet#1786's engine (#1035's piece 6),
	// read at the head of its branch before it merged: a leaf dials a second
	// remote in a lease account of its own, idle until piece 7, and waits for
	// each link by account (awaitLinked). No boot window moves.
	leaseAccountRead = "v0.1.1-0.20261121092834-f8a73de99c79"
	// leaseConnectionRead is crewlet/crewlet#1790's engine (#1035's piece 7),
	// read at the head of its branch before it merged: a node's holds ride a
	// third connection (DialLeases), each gated on its data path, and a leaf
	// waits for its lease link as for its data link (awaitLeaseLink). Every
	// boot dials it after the coordination connection: 60 s more on a data
	// pod (dataPodBootSeconds 1642), 121 s on a seat pod (seatPodBootSeconds
	// 1068), and the EngineClass's startup floors follow.
	leaseConnectionRead = "v0.1.1-0.20261121145450-87a3796642a6"
	// keyClassRead is crewlet/crewlet#1899's engine, read at the head of its
	// branch (ef747e6f47) before it merged: each bucket declares the class of
	// each key's value where it is opened, which bounds the key's writes and
	// times its reads, passes and watches, and a settled bucket watches
	// through an ordered push consumer of its own whose heartbeat is that
	// class's quiet. A data pod's buckets cross nothing and every class the
	// windows count is read at the term, so each wait is 5 s as before, but a
	// listing now reads its key index before it creates its watch rather than
	// beside it: the join's listing of the positions takes 5 s more
	// (dataPodJoinSeconds 450), dataPodBootSeconds goes to 1647, and the
	// EngineClass's startup floors follow. A seat pod's window holds.
	keyClassRead = "v0.1.1-0.20261122141201-ef747e6f4731"
	// runStandingRead is crewlet/crewlet#1911's engine, read at the head of
	// its branch (0d989887c4) before it merged: a sandbox run's record
	// carries its standing (its seat, its handle's digest and its owner
	// epoch) as three headers in the message of its value, written by one
	// conditional publish of the bucket's own, and the boot's epoch floor
	// reads it through one pass of the runs' headers alone, reading a record
	// whole only where the pass missed it or it states none. kvHeaderBytes
	// counts the widest standing, 342 bytes where it was 146, and
	// coord.MaxValueBytes falls to 6,290,346. The floor stays under its own
	// ceiling, and each of createKey's crossings on a seat pod's boot grows by
	// 196 bytes: 0.95 s on the event stream and 7.78 s on S3, still counted
	// as 1 and 8, so no window moves.
	runStandingRead = "v0.1.1-0.20261122175450-0d989887c463"
	// everyKeyClassedRead is crewlet/crewlet#2074's engine, read at the head
	// of its branch (9a7d58ce1c) before it merged: every bucket declares a
	// class for every key the store writes, and undeclared, a key held to
	// coord.MaxValueBytes and read at the term, is gone. The objects bucket,
	// which the agreement of the object store's fleet record writes, holds
	// every key as its rest, a small value (16 KiB) read at the term, and
	// the engine refuses an S3 endpoint past 2,048 characters, a bucket past
	// 255 and a prefix past 1,024, so that the record fits one; the API
	// holds the expanded prefix to 1,024 characters too
	// (spec.objects.s3.prefix), so the record it admits is at most 9,759
	// bytes. Every key a boot reads before /health answers 200, outside the
	// coordination buckets' window, is still read at the term, so no window
	// moves.
	everyKeyClassedRead = "v0.1.1-0.20261124190629-9a7d58ce1cd0"
	// bodyClassKeyedRead is crewlet/crewlet#2074's engine as it merged
	// (2c0d5a546e): the config bucket files an activation's bodies under
	// coord.BodyClass, its holding declaring "body.>" for them where it
	// declared "body.*". Every body key is body.<sha256>, one segment after
	// the class, which both match, and no class or bound moved, so no window
	// moves.
	bodyClassKeyedRead = "v0.1.1-0.20261125112519-2c0d5a546e8d"
	// referenceGrammarRead is crewlet/crewlet#2074's engine (9a7d58ce1c),
	// where the engine's grammar of a ${NAME} reference and its expansion of
	// every Tier A string were first read: what the operator refuses in
	// every object, holds a Company's object store keys back on, and keeps
	// out of crewlet.yaml copies them.
	referenceGrammarRead = "v0.1.1-0.20261124190629-9a7d58ce1cd0"
	// runnerSeamRead is crewlet/crewlet#1823's engine, read at the head of its
	// branch (crewlet/crewlet@c4dc02aec7) before it merged: each executor
	// runner registers itself, and the list of them is the built-in profiles'
	// executor blocks, which TestExecutorHarnessesFollowTheEngineSource reads.
	// Three rows move and keep their decides. launch hands the run's harness
	// to its note inbox. TempRootEnv is the standard three and each runner's
	// profile's temp_env, read at first use: TMPDIR, TMP, TEMP and
	// CLAUDE_CODE_TMPDIR, as before, and childEnv calls it. Every other row
	// holds here as recorded.
	runnerSeamRead = "v0.1.1-0.20261122035319-c4dc02aec75f"
	// saveRunningRead is crewlet/crewlet#1522's engine, read at the head of its
	// branch (06ae286eba, with crewlet's main at c5be2f33a3 in it, and so
	// crewlet/crewlet#1538) before it merged: a node saves the session of a
	// running Claude Code job as it works, on its waiter's poll, and as it
	// drains. One row moved, and is read again and recorded at this version:
	//   - (*Coordinator).keepLater joins the coordinator's keeps through
	//     joinKeeps, deciding what it decided; its decides now says what bounds
	//     the saves beside it.
	// Two are read for the first time, in internal/sandbox/save.go:
	//   - maxConcurrentSaves: a node takes four saves at once, each spooled in
	//     its temporary directory from its take until its upload ends, about
	//     132 MiB at the sealed bound, which the scratch volume's 256Mi floor
	//     holds beside a few final sessions, so no limit moves;
	//   - drainSaveWait: a drain saves each moved Direct job's session for at
	//     most 30 s, beside its wait for turns, which a pod's grace of its
	//     longest segment plus 150 s holds wherever that segment is 30 s or
	//     more, so no grace moves.
	// (*Coordinator).carryOnLost did not move; its decides names the save a
	// fresh box now continues. The saves' interval,
	// turn_engine.conversation_session.save_interval_seconds, rides
	// spec.engineConfig unmodelled. Every other row holds here.
	saveRunningRead = "v0.1.1-0.20261118180337-06ae286eba53"
	// spoolRoomRead is crewlet's engine at cac24771bb, read on the branch that
	// raises a kept session's bound and holds a node's session spools to one
	// room, before it merged. The scratch volume's floor follows it, from 256Mi
	// to 320Mi (MinScratchSizeLimit): the library, the room and what is left
	// for the rest. Six rows move or are read again:
	//   - SessionMaxBytes is 48 MiB, and SealedMaxBytes, whose expression did
	//     not move, 50,344,229 B with it; maxConcurrentSaves did not move, and
	//     its decides follows;
	//   - (*Coordinator).spoolDirectory is in spooldir.go, unchanged: each
	//     process makes its own directory under it;
	//   - (*Coordinator).fetchSession reads the session it continues whole
	//     from the object store and spools none of it;
	//   - (*Coordinator).keepLater did not move, but the room now bounds the
	//     final captures its decides said nothing bounds.
	// Two go: (*Coordinator).ContinuedCapture and relaunchCaptureWait. How long
	// a relaunch waits for an upload set how many final sessions a seat could
	// spool at once; the room bounds them now, whoever waits, so no operator
	// file copies either.
	// Five are read for the first time: spoolRoomBytes, the room, which
	// engineSpoolRoomBytes copies; (*Coordinator).spool, which writes every
	// spool within the room it holds, so a spool that stopped taking room
	// moves it; (*Coordinator).awaitSpoolRoom and spoolRoomWait, a final take's
	// minute; and (*Coordinator).sweepSpools, which removes a dead process's
	// spools at the next start, so a restarted container's /tmp holds one room.
	// Every other row holds here as recorded.
	spoolRoomRead = "v0.1.1-0.20261121000327-cac24771bba8"
	// sessionKeptRead is crewlet/crewlet#2020's kept bound at f0fa78051e14: a
	// capture keeps up to 94 MiB in all, its text within 48 MiB, and a take's
	// scrub spool and sealed spools share the take's one room, the scrub's in
	// 1 MiB files its second reading gives back as the seal writes.
	// takeRoomBytes keeps its value, and every figure derived from it here: a
	// take at the kept bound peaks at 95.18 MiB of its 96.23. Read again: the
	// spool, awaitSpoolRoom, SessionMaxBytes, SealedMaxBytes, takeRoomBytes,
	// maxConcurrentSaves. Read first: SessionKeptMaxBytes, KeptSealedMaxBytes,
	// SpoolSegmentBytes, and where the room is now enforced, the take's hold
	// (spoolroom.go) and its scrub spool's files (executor's scrubspool.go).
	sessionKeptRead = "v0.1.1-0.20261126200747-f0fa78051e14"
	// scrubSpoolRead is crewlet's main at 48ad86bde4, where crewlet/crewlet#1841
	// merged: a take's scrub spools what it keeps beside the sealed archive,
	// so a take holds a room of its own (takeRoomBytes), and the process's room
	// is a take's for each save and one more. The scratch volume's floor
	// follows it, from 320Mi to 561Mi. spoolRoomBytes moves; takeRoomBytes,
	// GzipMostBytes, GzipMemberBytes and SpoolMembersMostBytes, the room's new
	// parts, are read for the first time. Every other row holds here as
	// recorded.
	scrubSpoolRead = "v0.1.1-0.20261122140338-48ad86bde4b0"
	// rebuildRoomRead is crewlet's fix/session-store-rebuild at 84835531a3: a
	// take rebuilds each SQLite store it keeps through the driver, in a room
	// every rebuild of the process shares (rebuildRoomBytes, 192 MiB), each
	// reserving twice its store and log plus the copy's log. The scratch
	// volume's floor follows it, from 561Mi to 753Mi. (*spoolHold).scrubbing
	// moves, handing the take that room; the room and its parts are read for
	// the first time. Every other row holds here as recorded.
	rebuildRoomRead = "v0.1.1-0.20261219131230-84835531a32b"
	// rebuildPeakRead is crewlet's fix/session-store-rebuild at 7a3644559d: a
	// take's stores are bounded by the plaintext it reads (StoreMaxBytes is
	// SessionPlainMaxBytes, 256 MiB), and a rebuild reserves its store and
	// twice what its copy and the copy's log may each hold (StoreCopyBytes),
	// so the room is 800 MiB. The scratch volume's floor follows it, from
	// 753Mi to 1361Mi. StoreRebuildBytes and StoreMaxBytes move, and
	// StoreCopyBytes and SessionPlainMaxBytes are read for the first time;
	// rebuildRoomBytes and StoreRoomBytes, which name them, read as recorded.
	rebuildPeakRead = "v0.1.1-0.20261220002541-7a3644559d34"
	// rebuildMemoryRead is crewlet's fix/session-store-rebuild at 6e1baf7f5b:
	// the rebuild room reserves memory, each rebuild's data (RLIMIT_DATA) and
	// main stack (RLIMIT_STACK), beside disk, by the byte, so the process's
	// rebuilds never hold more than one at the bound, and (*rebuildRoom).reserve
	// takes a store's size and works out both needs itself. The disk part,
	// which the operator copies, is unchanged, so the scratch floor holds. The
	// memory room (StoreRoomMemoryBytes, rebuildRoomMemoryBytes) and its parts,
	// the 3,048 MiB the EngineClass's resources and the runtime page state, are
	// read there.
	rebuildMemoryRead = "v0.1.1-0.20261220200252-6e1baf7f5b20"
	// rebuildRoomFieldsRead is crewlet's fix/session-store-rebuild at
	// cd72c2ba72: the rebuild room's fields, and what (*rebuildRoom).reserve
	// and give take and give back, are named by what they hold (memory, not
	// data or space). What either does is unchanged, so no operator copy moves.
	rebuildRoomFieldsRead = "v0.1.1-0.20261220212530-cd72c2ba7224"
	// growthCapsRead is the engine at 839759fe42 (crewlet/crewlet#1894), where the
	// rules over a block's spending caps and the shapes of an amount and a
	// currency were read.
	growthCapsRead = "v0.1.1-0.20261122154439-839759fe422c"
	// orgLimitsGo is where the engine resolves what the limits on the way
	// down to a seat hold each server to, and mcpLimitsGo where it refuses
	// a limit, and a sandbox listing a limit holds back.
	orgLimitsGo = "internal/org/limits.go"
	mcpLimitsGo = "internal/config/mcplimits.go"
	// mcpRiskGo is where the engine reads a tool's hints as a risk, and the
	// level a tool nothing sets starts at.
	mcpRiskGo = "internal/mcp/risk.go"
	// roleAccessGo is where the engine states each vendor's fixed set of
	// what a seat may hold.
	roleAccessGo = "internal/config/roleaccess.go"
	// renderEnumsGo is the render's mapping of the API's values onto
	// Crewlet's.
	renderEnumsGo = "internal/render/enums.go"
	// commonTypesGo is the API's shared types and condition reasons.
	commonTypesGo = "api/v1alpha1/common_types.go"
	// integrationTypesGo is the Integration API.
	integrationTypesGo = "api/v1alpha1/integration_types.go"
	// growthGo is where the engine holds a connection's spending caps to their
	// rules, and growthMoneyGo where it states the shapes of an amount and a
	// currency.
	growthGo      = "internal/config/growth.go"
	growthMoneyGo = "internal/growth/money.go"
	// answerBudgetRead is crewlet's main at 293cfc9978, after crewlet/crewlet#1845
	// held every payload answer to one node-wide byte budget: each answerer
	// acquires inside the answer it registers, and every registration below
	// still subscribes its subjects and flushes them as it did.
	answerBudgetRead = "v0.1.1-0.20261122034607-293cfc997858"
	// metadataTermRead is crewlet's main at aed65f968c, after
	// crewlet/crewlet#2485, #2490, #2491 and #2493 gave metadata requests a
	// write's or a read's term. A settled bucket's watch creates its consumer
	// at the bucket's ask term (30 s on a lone member, 15 s on a leaf), unless
	// its caller's deadline is sooner, and its stop deletes the consumer at
	// that term, which no deadline ends. So a listing of the positions
	// register costs 75 s, and the boot's floor of the seat epochs, and a
	// listing in a donor's offer window, can each outlast their window by a
	// delete. The queue's re-termed consumer creates, natsobj's update and
	// the backup's requests sit inside windows already counted, or off the
	// boot. The data pod's floors go to 1852 and 1992 s, a seat pod's to 1274
	// and 1331 s.
	metadataTermRead = "v0.1.1-0.20261210053455-aed65f968c5b"
	// keptGuardRead is crewlet's main at aed65f968c, where crewlet/crewlet#2232
	// (first read at its branch's head, 4278057b57) and #2484 have merged: a
	// signed write's id is kept in the node's own file, so the estate service
	// and the fleet broker's answerer each clear their channel's expired ids
	// at start and refuse to serve where the file refuses, and the live
	// relay's guard counts the ids it holds. One node-file transaction each
	// and no broker request: every registration still subscribes its
	// subjects as it did, and no window moves.
	keptGuardRead = "v0.1.1-0.20261210053455-aed65f968c5b"
	// memoryGuardRead is crewlet's 1bf0e48088, the head of
	// crewlet/crewlet#2523: every signed write names the process it is for,
	// so the node's file keeps no taken id. The estate service and the fleet
	// broker's answerer each build their channel's guard in memory, with no
	// node-file transaction at start and nothing to refuse them, then
	// register as before; no window moves.
	memoryGuardRead = "v0.1.1-0.20261210235541-1bf0e4808881"
	// noE2BMergedRead is crewlet's main at 36b0f20b08, where
	// crewlet/crewlet#1999 merged: the e2b cell is gone, so every run is
	// direct or in a container on the node that launched it, the catalogue's
	// host grace is a setting of its own, and the telemetry receiver's token
	// lives a fixed four hours. With it came what main took meanwhile: every
	// external address is refused past 2,048 characters as written, before
	// any other rule (crewlet/crewlet#2027), which the render copies and the
	// API's maxLength holds every address a Company states to; and a launch
	// records the providers.llm entry its run runs under, which a carried
	// session is held to (crewlet/crewlet#1964), and gives its bridge session
	// no deadline (crewlet/crewlet#2010), neither of which the operator
	// renders.
	noE2BMergedRead = "v0.1.1-0.20261124091053-36b0f20b0812"
	// sessionLoadsRead is crewlet's 7aadfc337f (crewlet/crewlet#2031), where a
	// run loads what a person's session of its harness loads: the launch
	// passes no names of the environment that signs the harness in, since the
	// model's shell keeps the sign-in, and only a runner whose harness exports
	// by it is handed the run's OTel environment. It holds crewlet's main
	// through crewlet/crewlet#2028. The operator renders nothing that changes.
	sessionLoadsRead = "v0.1.1-0.20261124113757-7aadfc337f84"
	// llmFleetsRead is crewlet's main at 82280814d7 (crewlet/crewlet#2034):
	// a seat's executor walks an LLM fleet's members, which the render reads
	// as its chain.
	llmFleetsRead = "v0.1.1-0.20261124164746-82280814d7ae"
	// notContinuedRead is crewlet's main at c23dca0d6c, where
	// crewlet/crewlet#2028 merged: a run that does not continue the newest
	// session its turn or conversation left says so, and why, in one
	// vocabulary of losses. Two rows move, each by the verdict alone:
	// (*agentLauncher).launch hands its request the verdict the probe and the
	// budget decided, and (*Coordinator).keepLater names keep_failed as the
	// loss of a spool a stopping coordinator drops. Neither moves what the
	// operator renders; the troubleshooting guide says where the verdict
	// shows and what each loss asks of the operator.
	notContinuedRead = "v0.1.1-0.20261124105503-c23dca0d6c84"
	// orgKeyRead is crewlet's main at a3092c9f35, where crewlet/crewlet#2091
	// merged: startSharedServers keeps when a shared server went down across a
	// restart. Which servers start, and with which values the operator
	// renders, is as it was, so the render's copies hold; a server signed in
	// to with OAuth, for which the operator renders no oauth block, is held
	// back on its client secret and until it can get a token, as before. The
	// same change refuses a recognised remote server whose required header
	// nothing sends, which the engine's dry run reports on the MCPServer
	// (TestContractAccessRefusalsReachTheirObject).
	orgKeyRead = "v0.1.1-0.20261124222823-a3092c9f35da"
	// nativeLibRead is crewlet/crewlet#2970's engine, read at the head of its
	// branch (e587563ecc), where the lock on the store's native library is the
	// kernel's: freed however its holder ends, where a container killed while
	// it extracted the library left the lock behind. It is still polled until
	// its caller's bound, tursoPrepareTimeout's minute as before, so each boot
	// window counts that minute.
	nativeLibRead = "v0.1.1-0.20261222004444-e587563eccea"
	// founderRead is the engine the founder seed's render was written
	// against: the link secret's shape, which the engine checks only when the
	// link is redeemed, so no contract test can show it at start.
	founderRead = "v0.1.1-0.20261202003443-3f5565effab5"
	// founderFleetTimeRead is crewlet/crewlet#2545's engine, read at the head
	// of its branch (8c833923bd): a seed's invitation is minted and judged on
	// the fleet's time, its clock's measure held to iam.WindowClockErr, and
	// founder_seed_issued logs the same expires_at. A write the state log
	// refuses for now still leaves the step pending (follow_step_pending, run
	// again on the reconciler's tick). What a seed decides is unchanged.
	founderFleetTimeRead = "v0.1.1-0.20261211132811-8c833923bd7c"
	// founderClockHomeRead is crewlet/crewlet#2585's engine, read at the head
	// of its branch (b8f56bc960): a seed's invitation holds its clock's
	// measure to fleettime.WindowClockErr, the same 10 s bound that was
	// iam.WindowClockErr, moved with its value unchanged. What a seed decides
	// is unchanged.
	founderClockHomeRead = "v0.1.1-0.20261212171354-b8f56bc960dd"
	// lostDeliveryRead is crewlet/crewlet#3602's engine, read at its merge
	// (6d1ea4a57e), where a seat's node finds a message that was lost on its way to
	// it. attach still looks up, creates and reads back the consumer, then looks it up
	// and reads it back again, and its lane's too. It keeps what that last read
	// answered and notes it in memory, asking the broker nothing more, so every
	// request and bound the boot window counts holds.
	lostDeliveryRead = "v0.1.1-0.20261225184842-6d1ea4a57e33"
	// kubernetesBrowserRead is crewlet's 2a79ddab40 (crewlet/crewlet#2364),
	// where a seat's browser may run in a kubernetes box: a launch hands
	// browserLaunch its cell, whose chromium_sandbox it reads, and the fleet
	// store gains a bucket for the webhook deliveries it has taken, opened
	// with the reach every other is. The member, cell, bridge and environment
	// a launch decides do not move, the coordination buckets stay under one
	// window of their own, which a bucket more does not widen, and
	// (*KubeBoxes).pod builds the same box pod.
	kubernetesBrowserRead = "v1.1.1-0.20261206103356-2a79ddab4007"
	// keptBoxesRead is crewlet#2524's engine, where a direct or container box
	// is kept after its turn for its conversation's next turn, on state_dir's
	// disk, within providers.sandbox.local.kept_boxes_max_bytes, and the node
	// keeps keptFreeFloor of that disk free of kept boxes, read from statfs:
	// on an engine pod the node's disk, not the sandboxes emptyDir's limit.
	// buildSandbox hands the backend the budget; keptBoxesBudget renders it
	// from the limit.
	keptBoxesRead = "v0.1.1-0.20261211031803-25d7e2806a73"
	// kubernetesExecRead is crewlet's 3c69d0d00a, crewlet/crewlet#2397's
	// second piece, where the engine drives a kubernetes box over pods/exec
	// with client-go: (*KubeBoxes).pod runs the box image's sleep for
	// max_run_seconds, with HOME set and no port or readiness probe, and
	// kubeQuantities builds the same CPU and memory with apimachinery's
	// quantities.
	kubernetesExecRead = "v0.1.1-0.20261209013132-3c69d0d00a9b"
	// boxExecRead is the same crewlet, read for where the engine execs:
	// kubeBoxName names every box pod box- and 12 lowercase hexadecimal
	// digits, and the engine execs into a pod it reached by such a name alone.
	boxExecRead = "v0.1.1-0.20261209064243-10adb8555a05"
	// noAWSRead is where seatSpecs and boxHolds lose the server whose requests
	// the engine signed with a seat's session, AWS being an installed module
	// since.
	noAWSRead = "v0.1.1-0.20261228092245-a1fb5e4b70f2"
	// noGitHubRead is where no key of a tool server's values is one that GitHub's
	// app fills, GitHub being an installed module since.
	noGitHubRead = "v0.1.1-0.20261228100811-da81003f9646"
	// noMetaAdsRead is where Lanes loses Meta Ads, an installed module since as
	// Google Play, AdMob and AdSense are, and SeatScopeRequired asks
	// scopeRequiredLanes alone.
	noMetaAdsRead = "v0.1.1-0.20261228220520-7f6a1a1d4e2f"
	// noGoogleCloudRead is where Lanes and scopeRequiredLanes lose Google Cloud,
	// an installed module since.
	noGoogleCloudRead = "v0.1.1-0.20261229024346-fdb4e3ffd1b6"
	// noAtlassianRead is where Lanes loses Jira and Confluence, products of an
	// installed module since, and with them goes a tool server's value that is a
	// seat's credential at a vendor: Reach grants every server by its access,
	// and resolveServer lays a seat's block over the server's own values alone.
	noAtlassianRead = "v0.1.1-0.20261229110121-614c885fd385"
	// fleetSettingsRead is crewlet/crewlet#3988's engine, where an administrator of
	// a company sets the streams' copies and the event age for all its nodes. A boot
	// reads both before it makes its streams, under the ceiling that those are made
	// under and that the windows count whole, so no boot window moves. What is there
	// already keeps its copies, which readBucket and the nats bucket's open no longer
	// compare, and the positions register holds two more small classes.
	fleetSettingsRead = "v0.1.1-0.20261228114058-c466aabdf6e8"
	// fleetSizesRead is crewlet/crewlet#4060's engine, where an administrator of a
	// company sets the sizes of its logs and of its files' bucket for all its nodes
	// too, so nothing takes a window for them any more, and a start raises no bucket:
	//   - Maintenance goes, with the read of each log's window that admit made in
	//     normal mode, so a data pod's admission is one write, and its boot window
	//     70 s shorter, the 5 s it counted for each of fourteen logs;
	//   - eachPositionPrefix goes, since no class is walked under a prefix of
	//     segments any more: eachPositionKey is the one filtered walk itself;
	//   - budget is asked for a number of copies where it took the configured one,
	//     in the one read it was;
	//   - positionsHolding declares one small class fewer;
	//   - New ends with startRoutedDirectory: raising the bucket went on beside the
	//     boot and was counted by no window.
	fleetSizesRead = "v0.1.1-0.20261228125213-6903c87a2ef2"
	// nodeRemovalRead is crewlet/crewlet#4137's engine, where one request removes a
	// node from the fleet, which stays down from then on. No boot window moves:
	//   - whether the node was removed is asked before it makes its streams, under
	//     the ceiling that those are made under and that the windows count whole;
	//   - its broker is started by Join, which asks nothing more and starts no server
	//     over unless that is a member of a cluster, as no pod's is;
	//   - what it says of itself names its roles, which it reads nowhere, and
	//     positionsHolding declares removals where it declared retirements, both
	//     small values.
	nodeRemovalRead = "v0.1.1-0.20261229000507-d1938806af6e"
	// filesRecordRead is crewlet/crewlet#4164's engine, where the fleet's record
	// of its object store says where the company's files are: the store that new
	// ones go into, and any other that still holds some, each by the settings
	// that say which one it is.
	//   - AgreeObjectBackend created the record or read it back. agreeObjects
	//     reads it first, creates it only where nobody has, and reads it again
	//     where another node came first: 5 s more, so a data pod's floors go to
	//     1848 and 1988 s, and a seat pod's to 1304 and 1358 s;
	//   - its tries are recordTries now, no longer casRetry's attempts, and still
	//     a boot meets one;
	//   - it lies in the positions register and no longer in the objects bucket,
	//     both of which hold a small value (positionsHolding);
	//   - the engine holds the settings to 5 KiB (MaxObjectBackendBytes), so the
	//     record's crossings on S3 are at most 4.49 s where they were 7.78;
	//   - settledBucket.update hands its publish to settledBucket.write, which
	//     another write is conditioned with too, one that no boot makes.
	filesRecordRead = "v0.1.1-0.20261229032505-f550adc4faf0"
	// filesFollowedRead is crewlet/crewlet#4188's engine, where a node goes by the
	// fleet's record of where the company's files are for as long as it runs. No
	// boot window moves:
	//   - openObjects hands the record to whereabouts.Open. That opens the store
	//     that new files go into by what openObjects did itself (openObjectStore
	//     now), and beside it any other that the record names, for ten seconds at
	//     most (startWait), less than the windows count for either kind of store;
	//   - startObjects takes the start's context for what follows the record from
	//     then on, and the start waits for none of that.
	filesFollowedRead = "v0.1.1-0.20261229090521-d4c980e09846"
	// filesToldRead is crewlet/crewlet#4221's engine, with #4219 before it, where the
	// fleet's record can say that every node is told of the store it names, which a
	// node then opens whatever its own file says. No boot window moves:
	//   - openObjectStore only says which of three it is: the broker's bucket
	//     (openBrokerBucket, under the ceiling openObjectStore set itself), the S3
	//     bucket of the node's own file, or one that every node is told of
	//     (openToldBucket). For that one a start reads two credentials from the
	//     coordination store first, both under one LookupBudget of 30 s
	//     (bucketKeys.read). No window counts it: nothing in this engine tells a fleet
	//     of a store yet;
	//   - openBucketOn and openBucket are the one call that opens either kind, which
	//     openObjectStore made itself;
	//   - a restore asks for the broker's limit too, so what bounds that read is
	//     storageAsked.budget, which (*Queue).budget hands the queue's own client.
	filesToldRead = "v0.1.1-0.20261229132647-357298961282"
	// objectBuffersRead is crewlet/crewlet#2637's head, where the object
	// store's buffers are bounded: the S3 probe's requests run under
	// objstore.WithBudget at the same callBudget, on the engine's own capped
	// transport, and the nats bucket's open gives its puts one budget of
	// buffers. Neither changes what the probe asks or how open looks up,
	// creates, reads back and binds the bucket, so no boot window moves.
	objectBuffersRead = "v0.1.1-0.20261214143110-74fc8acd422c"
	// noSeatMemoryRead is crewlet/crewlet#2644's engine, read at the head of
	// its branch (78f220d39f), where a seat keeps no memory of its own: the
	// learning passes, the memory sync and the round-cap judge are gone.
	// LaunchExecutor records what its seat was told without the turn's
	// handle, which moved it alone: what it decides is unchanged. With the
	// memory sync gone, no read the engine makes follows a metered link
	// (Timing.Following), as LookupBudget's row now says.
	noSeatMemoryRead = "v0.1.1-0.20261215004236-78f220d39fb3"
	// supervisedJobRead is crewlet/crewlet#2750's engine, read at the head of
	// its branch (d084831ccf), where a Direct run's job is started under a
	// supervisor that ends every process it detached. Two declarations moved:
	//   - (*directBox).Pause stops what left the job's process group too, so
	//     a parked box's processes are all stopped, as its row already says.
	//   - (*directBox).childEnv names the box to every process it starts
	//     (CREWLET_BOX_ID), set over the run's own environment. Nothing more
	//     of the pod's environment reaches a Direct run.
	// The supervisor is the engine's own binary and holds about 10 MiB of the
	// pod's memory a running job, which the node weighs; no field the render
	// writes is read otherwise.
	supervisedJobRead = "v0.1.1-0.20261217201313-d084831ccf02"
	// writeComparesRead is crewlet/crewlet#4339's engine, read at the head of
	// its branch (6140507b32), where a write that has just read a log's ends hands
	// them to the checkpoint's verification: (*Runner).VerifyCheckpoint moved
	// into a method that both share. What it reads at boot is unchanged.
	writeComparesRead = "v0.1.1-0.20261230045136-6140507b32df"
	// holdCheckRead is the engine of crewlet/crewlet#2742's first piece, read
	// on its branch: an agent decides whether its run stays open for work
	// still running, and is asked again every hold check. The Company's
	// spec.sandbox.defaultHoldCheckSeconds and the Seat's
	// spec.sandbox.holdCheckSeconds render the interval.
	holdCheckRead = "v0.1.1-0.20261217173628-dcc7373b06b8"
	// holdCheckMaxRead is the same branch where it bounds the interval at a day.
	holdCheckMaxRead = "v0.1.1-0.20261217190546-2dd0b45de388"
	// declaredEnvRead is crewlet/crewlet#2809's engine, read at the head of its
	// branch merged with main (f826b0021a), where a launch's own layers merge in
	// one declaration, declaredEnv, which runEnvironment resolves and a judgment
	// of what a run gets reads unresolved. runEnvironment moved by calling it in
	// place of its own merge, and declaredEnv holds that merge as it was:
	// identity, then the catalogue's and the seat's setup steps, then
	// role.sandbox.env, each later layer winning a name, the integrations'
	// credentials taking theirs from every layer. No layer, merge order or
	// optional_keys rule moved, so no copy of a run's environment the render
	// makes moves.
	declaredEnvRead = "v0.1.1-0.20261219074959-f826b0021a13"
	// everyNodeHistoryRead is crewlet/crewlet#2915's engine, read at the head
	// of its branch (5b1f87053e), where every node reads the fleet's history:
	// armHistory builds a reader on a node without data too, one that asks the
	// data nodes and serves nothing. Only a data node registers its answerer,
	// one flush, as before: no boot window the operator counts moves.
	everyNodeHistoryRead = "v0.1.1-0.20261221082945-5b1f87053e1e"
	// engineIDRead is crewlet/crewlet#3557's engine, read at its merge
	// (aa9fceea45), where each box records which engine made it, by an id
	// beside the node's store, and which container runtime holds its container.
	// buildSandbox and localOptions hand that id on, and (*Local).reattach
	// refuses a container box this node's runtime does not say it holds. Every
	// operator run is direct, which any engine on its host reads back, and the
	// id lies beside the store on the pod's own volume: no copy moves.
	engineIDRead = "v0.1.1-0.20261225143103-aa9fceea45a9"
	// keptThroughOutageRead is crewlet/crewlet#3537's engine, read at its merge
	// (e2c37a1108), where a conversation's box is kept while what restoring or
	// sealing it needs does not answer. buildSandbox hands on a second budget,
	// the one that holds in an outage too: kept_boxes_max_bytes where it is
	// written, as the render writes it for every company with a seat to run,
	// and none where it is not. (*agentLauncher).launch hands on whether its
	// turn can wait for that box. Nothing else the operator renders follows.
	keptThroughOutageRead = "v0.1.1-0.20261225203141-e2c37a11085d"
	// joinAnswerRead is crewlet/crewlet#4292's engine, read at the head of its branch
	// (95576e83fe), where a donor withholds a snapshot that a log no longer goes on from,
	// and its answer names that log. collectOffers hands back the answers of those that
	// declined, where it handed back their names. The window, and the listing it ends, are
	// as they were, and nothing more is asked of the broker, so no window moves.
	joinAnswerRead = "v0.1.1-0.20261229204705-95576e83fe21"
	// harnessQueueRead is crewlet/crewlet#3041's engine, read on main
	// (c4f46124e7), where harness memory no data node could store waits in a
	// bucket of its own. startCore makes it once the logs have their room: a
	// lookup, a create, its read back and a read of its facts, 70 s on a data pod
	// that no window covered, so its floors go to 1963 and 2103 s. A seat pod
	// holds no log and makes no queue. The conditional writes carry a header, a
	// run's standing or a waiting capture's head, and count what is long in it
	// beside the value; a boot's writes hand them none.
	harnessQueueRead = "v0.1.1-0.20261222150501-c4f46124e766"
	// launchValuesRead is crewlet/crewlet#3129's engine, where a launch reads
	// what its box is given once its waits are over, and no longer as its
	// request is built: (*agentLauncher).launch hands the coordinator that read
	// (launchGiven), and runEnvironment and sandboxMCP resolve over the values
	// it found (launchValues). Which names a run has is still its turn's
	// revision's, and what each holds is its value then; a name the seat's
	// running configuration dropped meanwhile resolves to nothing. newExecutorRun
	// split into what the entry alone decides and newExecutorEnv, the
	// environment, and boxHolds holds what sandboxMCP asked of each server
	// before it resolved it. The run signs in under its providers.llm entry as
	// the running company has it (entryNow). Whether a seat signs its harness
	// in itself is what it declares, on every harness, no longer what resolved
	// (agentSignInOf, which entryEnv is handed), so a seat whose own sign-in
	// resolves to nothing runs signed in to no model; and its address and
	// sign-in, and a tool server's, are held to the running company's
	// (agentSignInNow, launchValues). What signs a harness in, and where, is
	// one table of its profile's (sign_in_routes), and nothing the entry signs
	// in by, its login's files among it, reaches a run whose seat signs in
	// itself. A cloud's keys a seat sets for its tools are no such sign-in
	// beside its member's own cloud (SignIns.Own). The launch also hands over the
	// memory and the cores its run needs of the node, by what its agent's last
	// runs used (crewlet/crewlet#3163). No layer, precedence,
	// optional key or server the operator renders for moves.
	launchValuesRead = "v0.1.1-0.20261223074936-aa84c421a808"
	// boxLimitsRead is crewlet/crewlet#4469's engine, read on main (acfc21b857), where
	// sandboxMCP hands a run's harness both limits of a server in its box: the one on its
	// start, startup_timeout_seconds, else 120 seconds, and the one on a call,
	// request_timeout_seconds, else 300, which is what startupTimeoutSeconds and
	// requestTimeoutSeconds say already. Which servers a box is given, and with what
	// values, stays as it was.
	boxLimitsRead = "v0.1.1-0.20261231075833-acfc21b8572e"
	// lateRowsRead is crewlet/crewlet#3154's engine, where a node that a peer's
	// reanchor passed asks the donors whether they hold its newest records, in
	// the ask and the answer a join had already. Before it asks, it reads off
	// each log whether an operator gave its rows up: this node's eviction, and
	// one record for each generation above its rows. Those reads follow each
	// other, and all logs' share the 41 s the join already waited there for one
	// (askEveryLog, statelog.WeighBudget), and once one log has settled it
	// the others are waited for no longer than five of those. A join also holds
	// every offered snapshot against the logs before it fetches one, 41 s for all
	// of them. The boot window does not count that: a company runs one data pod,
	// and a node answers for a snapshot only once its own join is over, so no boot
	// here has an offer to weigh. So no window moves.
	lateRowsRead = "v0.1.1-0.20261223074113-ae8a2471ae7b"
	// renewedLaunchRead is crewlet/crewlet#3631's engine, read at its merge
	// (c0af0499b5), where a credential an integration issues is read again once
	// the box runs, right before the job starts:
	//   - (*Engine).launchGiven hands that second read on (launchRenewal), with
	//     which of its values an integration issued and which files hold them. A
	//     credential nobody answers for then stays while it is good, and one its
	//     vendor or the company withdrew goes from the run. What the first read
	//     gives is what it gave.
	//   - (*Engine).launchValues issues in launchMint, which both reads run, and
	//     which a row of its own holds now: what the running configuration no
	//     longer names is decided there.
	//   - (*Engine).runEnvironment closes git's counted entries
	//     (GIT_CONFIG_COUNT) up over one left out, for git refuses every command
	//     over a hole in them. Which values are left out stays as it was.
	// No key, layer or right the operator renders moves.
	renewedLaunchRead = "v0.1.1-0.20261225214045-c0af0499b5f9"
	// moduleBoxRead is crewlet/crewlet#3801's engine, where a connection to an
	// installed app puts variables and files in its agents' boxes as an
	// integration does:
	//   - (*Engine).runEnvironment has each such value fill itself. One whose
	//     agent still needs something there is left out and logged, never the
	//     run's gap, and one may name the box's home, its credential's too.
	//   - newExecutorEnv lays a credential that names the box's home over every
	//     layer, or withholds it under a sign-in's name, as it does any other.
	//   - (*Engine).launchGiven names the folder of the box that is the launch's
	//     own, and logs what was left out.
	// What an integration of the engine's own puts there is what it was, and no
	// key, layer or right the operator renders moves.
	moduleBoxRead = "v0.1.1-0.20261227052101-7acf88529e94"
	// plannedIDsRead is crewlet/crewlet#4056's engine, read at its merge
	// (c6cfb32945), where a request of a module's plan may use an id that an
	// earlier one brought. The form of an account's name, which a spend cap's
	// account copies since crewlet/crewlet#3960, holds that id too, so the check
	// is exported there, as IsRef. The form itself is what it was.
	plannedIDsRead = "v0.1.1-0.20261228130832-c6cfb329452b"
	modulePlanGo   = "internal/module/ask/plan.go"
	// questionPodRead is crewlet/crewlet#3956's engine, read at its merge
	// (6099af9e95), which also makes the box pods that Ask Crewlet answers in:
	//   - (*KubeBoxes).podOf is what every box pod carries, the labels that
	//     (*KubeBoxes).labels gave it among it.
	//   - (*KubeBoxes).pod is an agent's box and a connection test's, whose pod is
	//     what it was.
	questionPodRead = "v0.1.1-0.20261227235320-6099af9e95c4"
	// ownReanchorRead is crewlet/crewlet#3247's engine, where rows remember the
	// record that opened their generation until they have read it. Asked what a
	// node's rows hold, the logs' answers now also say which of them gave none
	// (askEveryLog), the join hands that on and leaves out the trim floor an
	// evicted node left (replayable), and a log's start gives the applier the
	// opening record out of the row it read anyway: no read and no wait more.
	// Whose generation counts turns on the stream it is of, so the join reads
	// a log's stats once more, 30 s, where a position row or a floor stands
	// past the database's own generation of it (fleetGenerations). A lone
	// data pod's own row can: where its database alone was replaced by an
	// older one, for each log re-anchored since. dataPodJoinSeconds says why it
	// is not counted. So no window moves.
	ownReanchorRead = "v0.1.1-0.20261223141025-8d3bed416954"
	// peopleToldRead is crewlet/crewlet#3320's engine, read at its merge
	// (63a1988b16), where a person is told on their own devices what comes to
	// wait on them. armPresence also starts every node's listener for who is
	// using the dashboard, one registration more, through the queue's Listen,
	// which flushes as Serve does. So both windows grow by flushBudget, 10 s:
	// the data pod's floors go to 1973 and 2113 s, a seat pod's to 1284 and
	// 1341 s. The positions register gains the class of what each person has
	// been told, a small value no boot reads.
	peopleToldRead = "v0.1.1-0.20261223194702-63a1988b168e"
	// ownConsumerRead is crewlet/crewlet#3420's engine, read at the head of its
	// branch (9a8dc96ef3), where a consumer its maker alone reads is asked for as a
	// read is (jsprovision.MakeOwn), once on a lone member and again beside the
	// first on a clustered broker, and nothing waits for its removal. A watch's
	// create keeps its bound, the bucket's ask term. So a listing of the positions
	// register costs 45 s, and neither the boot's floor of the seat epochs nor a
	// listing in a donor's offer window outlasts its window by a delete: the data
	// pod's floors go to 1848 and 1988 s, a seat pod's to 1269 and 1326 s. Where a
	// connection crosses a link, such a consumer is given longer before another is
	// asked for beside it (jsapi.Across), inside the same bounds.
	ownConsumerRead = "v0.1.1-0.20261224170906-9a8dc96ef3c6"
	// answersForNodeRead is crewlet/crewlet#3395's engine, read at its merge
	// (9fe268e274), where a node keeps itself on the fleet's record of the nodes
	// that take no work. Before it has recovered it reads what the process before
	// it owed, bounded at a third of the lease's term, and registers for the
	// orders it takes, one flush: 25 s more in every window. The record is a class
	// of its own in the positions register, a small value read by its key, which
	// no boot lists.
	answersForNodeRead = "v0.1.1-0.20261224195949-9fe268e27499"
	// nodeJudgedRead is crewlet/crewlet#3582's engine, read at its merge
	// (865f1c8b7e), where every data node raises an alarm about a node that should
	// run and doesn't:
	//   - takeOver still makes one read, inside a third of the lease's term, and
	//     counts from it how many starts before this one failed.
	//   - answerForNode first asks the files beside the store whether the node has
	//     run before. What it can't read there is logged.
	// So no boot window moves.
	nodeJudgedRead = "v0.1.1-0.20261225161521-865f1c8b7e4b"
	// silentNodeRead is crewlet/crewlet#3759's engine, read at its merge
	// (d0eb478357), where a node is given up once no engine has run on it for the
	// host grace, counted from the rows every node writes in the coordination
	// store. goneAfter asks for that count and keeps none of its own, so the grace
	// is the one hostGraceSeconds sets, and a node whose starts keep failing counts
	// as gone too. startStateLog hands the state log whether the start it is part
	// of is over, a value in memory its heartbeat writes on the node's row, so
	// no boot window moves.
	silentNodeRead = "v0.1.1-0.20261227020810-d0eb478357af"
	// ownCopyRead is crewlet/crewlet#3635's engine, read at its merge (bc1917f965),
	// where a read of a stream's info no longer ends on an answer a member gave from
	// its own copy, its group having no leader, but asks again as after a member's
	// refusal. What a reply says is read inside the loop that asks (askWith), an
	// info's by answerTo, which every page of a stream's subjects asks through and
	// which holds it to the bound the page had. The windows count such a read at that
	// bound, the client's DefaultTimeout, which a silent broker cost already. So no
	// window moves.
	ownCopyRead = "v0.1.1-0.20261225233921-bc1917f9654a"
	// failedEngineRead is crewlet/crewlet#3487's engine, where the process that
	// stands in for an engine that can't run tells the rest of the fleet, over the
	// broker's links as a leaf reaches it. So the poll awaitLinked ran is
	// awaitAnswer's, which both call, its bounds the same. The record of the nodes
	// away can be longer than a small value, and its reads are given its reply's
	// crossing. A boot reads it inside a bound of its own (takeOver), so no boot
	// window moves.
	failedEngineRead = "v0.1.1-0.20261225015635-320bea9082ed"
	// failedOrdersRead is crewlet/crewlet#3522's engine, where what stands in for
	// an engine that can't run takes the orders to its node as a running engine
	// does. So the orders' one registration is nodeOrderDesk.serve's, and what
	// (*Queue).Serve did to register is answerClient.serve's, which a queue and a
	// stand-in's broker client both call: a gate built in memory, refused only
	// below one answer at a time, then one subscription and one flush. No pod has
	// a stand-in, since its kubelet starts the engine again. No boot window moves.
	failedOrdersRead = "v0.1.1-0.20261225040139-bddeab3c1d50"
	// leftConsumersRead is crewlet/crewlet#3656's engine, read at the head of its
	// branch (46f1242d53), where a consumer that a node makes for itself alone says
	// whose it is, and each start has the broker remove what the node's earlier
	// processes left. That look is a step of its own, once the coordination buckets
	// are open and before the object store is, and all of it ends within five seconds:
	// so the data pod's floors go to 1878 and 2018 s, a seat pod's to 1299 and 1356 s.
	// MakeOwn also hands on every ask that nobody answered, whose consumer is given
	// up without waiting, and every client the engine builds says for whom. So what a
	// listing, a watch and a request may take is as it was.
	leftConsumersRead = "v0.1.1-0.20261226023955-46f1242d531c"
	// lostAnswerRead is crewlet/crewlet#3682's engine, read at the head of its branch
	// (2c4d84cb95), where a read asks again for an answer lost with its connection or in
	// an election:
	//   - once its connection was made anew, hedge asks again immediately, then after
	//     pauses of 2 s, doubling. Its span for asking begins afresh, and its context's
	//     end stays the end. (*Queue).provisioning and askWith name that connection.
	//   - ask takes the timing (*Leader).get builds, and a reader's arrival is kept as
	//     its two parts. (*Leader).answerTo reads its answer through a function of its
	//     own.
	//   - (*DomainLog).At takes its timing from (*Leader).Timed, by the size
	//     (*Queue).DomainLog keeps in place of an arrival, so recordArrival is gone.
	//     Across a link alone, a small question asked behind the record tells that its
	//     answer was lost.
	//   - connect dials its server through reached, on a member the server itself.
	// A member's answer that its group has no leader (503, err_code 10008) is still
	// asked again as a request nobody answered is, inside the same bound and span, a
	// path a fast no-responders takes too, so it adds no length and no request.
	// A data pod's own connection crosses no link, so a read of its record is given the
	// same term and the same ceiling, 30 s and 10.67 s. No boot window moves.
	lostAnswerRead = "v0.1.1-0.20261226094149-2c4d84cb95a2"
	// nodeSettingsRead is crewlet/crewlet#3701's engine, read at its merge (6185052a93),
	// which works out a change of a node's settings and reads the file it would leave.
	// ParseBootstrap's reading is readBootstrap's now, which that shares; ParseBootstrap
	// adds the log's word on each reference nothing answered for, as it had it before.
	// What is expanded, from where and before what is the same.
	nodeSettingsRead = "v0.1.1-0.20261226145457-6185052a936f"
	// nodeLogRead is crewlet/crewlet#3876's engine, read at its merge (893f2014ef),
	// where every node keeps a copy of its own log beside its store.
	nodeLogRead = "v0.1.1-0.20261227131922-893f2014ef2b"
	// nodeLooksRead is crewlet/crewlet#3886's engine, read at its merge (2bc841baaf),
	// where the desk that takes a node's orders says what goes on inside the node, its
	// log (crewlet/crewlet#3876) and what runs on its machine, as it says what its
	// settings file holds, changes that, and has a change stay that would otherwise be
	// taken back (crewlet/crewlet#3733). All of it comes on the subject the orders come
	// on, so a start registers no more than it did. No boot window moves.
	nodeLooksRead = "v0.1.1-0.20261227151145-2bc841baafb6"
	// issuedBoxRead is the engine of crewlet/crewlet#3898, read on its branch (0676377039),
	// where an installed app puts in its agents' boxes what its vendor issues for a while,
	// as an integration of the engine's own does:
	//   - (*Engine).launchMint issues through issueAll, which the refresh of a running
	//     box's files shares: the same names, side by side, within the same deadline.
	//   - (*Engine).launchGiven hands on each part of a credential that is several values
	//     as issued, beside all of it, and a file may hold more than one.
	// What an integration of the engine's own puts there is what it was, and no key, layer
	// or right the operator renders moves.
	issuedBoxRead = "v0.1.1-0.20261227142114-0676377039f0"
	// boxGitRead is the engine of crewlet/crewlet#3934, read on its branch (db134d80ba),
	// where an installed app may sign git in at its host in its agents' boxes:
	//   - (*Engine).runEnvironment says which hosts git signs in to, each by a file of an
	//     integration's that is there or that the poll writes, and puts whom the commits
	//     there are by, and what the run is told of it, in the step of those files.
	//   - (*Engine).launchGiven hands those hosts on.
	// What an integration of the engine's own puts in a box is what it was, and no key,
	// layer or right the operator renders moves.
	boxGitRead = "v0.1.1-0.20261227184500-db134d80ba41"
	// autoModeRead is crewlet/crewlet#4048's engine, read at its merge (40b53897ab), where an
	// entry's auto_mode has its harness review each step of a run. newExecutorRun reads the
	// setting, and (*agentLauncher).launch hands the run whose words count in that review and
	// has it told of it. A run's member, cell, login and environment are the same, and so is
	// the lease a turn's park is written under. So nothing the operator renders moves but the
	// setting itself.
	autoModeRead = "v0.1.1-0.20261228131836-40b53897ab0f"
	// decodedOnceRead is crewlet/crewlet#4102's engine, read on its branch (279d07a6ff),
	// where a state log decodes a record once the asking for it is over:
	//   - (*DomainLog).At asks through (*Leader).Read, where it asked through ReadWith and
	//     the client library: the same timing and the same Lookup as its bound.
	//   - (*Leader).get shares (*Leader).read with it, and hands on the bound it had.
	//   - NewLeader's requests go on the client's own connection, as they did; only a
	//     client that answers requests itself, a test's, is asked instead of it.
	// So no boot window moves.
	decodedOnceRead = "v0.1.1-0.20261228180428-279d07a6ff7b"
	// leadersCopyRead is the engine of crewlet/crewlet#4035 as merged (6dc3b8d37d),
	// where a listing of a bucket's keys reads the stream leader's own copy:
	//   - A listing is a pass over that copy ((*Leader).Newest) and no watch. Its consumer
	//     is asked for once, within the term of one its maker alone reads, and each word
	//     from it is waited for within the quiet of its keys.
	//   - A pass always shows that its copy is whole, so one over a single row waits for two
	//     words: the row, and the bucket's newest message or a heartbeat.
	//   - A pass that does not come to its end is thrown away, where it was ended at its
	//     quiet and what it had not delivered read by key. Another is made, on a key index
	//     of its own. A bucket of a company has one copy, on its one data pod, so three
	//     are made at most, and after them each key is read by itself.
	// So a listing of the positions register costs 140 s where it cost 45 (three passes of
	// 45 s, and its one row read by its key), and the data pod's floors go to 1943 and
	// 2083 s. A seat pod's stay at 1304 and 1358 s: its boot lists the standing of the
	// sandbox runs alone, inside the coordination buckets' window. No step a window counts
	// waits for a watch now, so how a watch is made is read here no more.
	leadersCopyRead = "v0.1.1-0.20261229131254-6dc3b8d37de1"
	// everyLogAtOnceRead is the engine of crewlet/crewlet#4052, read on its branch
	// (56a44269bd), where a member that wrongly knows no leader of a stream no longer
	// answers for it, and one log's silence no longer holds the others up:
	//   - A leader request refused for want of a leader is put once more, where every
	//     member's answer comes back (heard), inside the bounds it had.
	//   - What a stream is set to is asked of its leader, and a member's word taken where
	//     the stream has none (SettingsOf, SettledSettings). The object store's step and a
	//     coordination bucket's facts read that now, at the lookup ceiling and the
	//     read-back window they had: a member's word can only end a question sooner.
	//   - Settings are changed by what the leader said right before (ChangeSettings), a
	//     lookup and then the topology's budget. boundBucket's row has the sum.
	//   - A log's state is asked of its leader, at the ceiling it had ((*Leader).Info).
	//   - The join asks every log at once which generation it is on (fleetGenerations).
	// So no window moves.
	everyLogAtOnceRead = "v0.1.1-0.20261229205455-56a44269bd28"
	// keysRenewedRead is crewlet/crewlet#4474's engine, read on main (04da75bdfa), which
	// renews the fleet's own keys by itself. answerForNode hands over which of them
	// the node has, read from memory at each write of its entry. The renewal starts once
	// the engine has recovered, and the start waits for none of it. So no boot window moves.
	keysRenewedRead = "v0.1.1-0.20261231075841-04da75bdfa5e"

	// readableRowsRead is the engine of crewlet/crewlet#4366, read on main (4e9d7bf922),
	// where a row of the positions register that can't be read ends no read of the
	// others: (*FleetStore).ReadablePositions answers the rows that read, and names
	// the nodes of those that don't, in place of (*FleetStore).Positions. It is the
	// same one listing. So no boot window moves.
	readableRowsRead = "v0.1.1-0.20261230055257-4e9d7bf92244"
	// besideQuestionRead is crewlet/crewlet#4387's engine, read on main (7da6eb21f7),
	// where a run that waits for a person's answer goes on in a meet, its question still
	// put. (*Coordinator).carryOnLost carries nothing on for a job lost there: the run
	// waits for that person again. Any other lost job's round is carried on as it was, in
	// the box and from the session it was. So no key, grace or right moves.
	besideQuestionRead = "v0.1.1-0.20261230093839-7da6eb21f795"
	// filesLeftRead is crewlet/crewlet#4410's engine, read on main (6457e4a56b), where what
	// a company's files left in the broker's bucket is deleted a day after they moved
	// away, and the bucket keeps a mebibyte from then on:
	//   - openBrokerBucket logs the reservation that objectsReservation derives, which
	//     logged it itself and answers the broker's limit beside it now;
	//   - openBucketOn has bucketReached say how the bucket is reached, which asks nobody,
	//     and natsobj's open hands over the bucket by bound, which only addresses it;
	//   - what looks at the files that were left, and deletes them, is the duty that moves
	//     them, which no start waits for.
	// So no boot window moves.
	filesLeftRead = "v0.1.1-0.20261230113711-6457e4a56bf5"
	// oneModeRead is crewlet/crewlet#4416's engine, read on main (3ac28d4f57), where the
	// maintenance mode is gone with the move of files that needed it, so a node writes
	// down nowhere that it may publish:
	//   - handshake, admit and goOnSuperseding are gone, and so is PutAdmission, the one
	//     write of a data pod's admission, 5 s. A data pod's floor goes to 2108 s;
	//   - positionsHolding declares no class for the admissions, and no boot read one;
	//   - keepHarnessPending and startStateLog ask for no mode first.
	// A seat pod wrote no admission in the normal mode, so its window stands.
	// It holds crewlet/crewlet#4422 too, where BuildOtelReceiver and the bridge's Build
	// take a source of the fleet's keys and read it at each use, in memory: no bound moves.
	oneModeRead = "v0.1.1-0.20261230132129-3ac28d4f570b"
	// triedBoxRead is crewlet/crewlet#4341's engine, read on main (b3d4d0fef5), where
	// the engine of a company with email tries from inside a box's pod what it reaches,
	// before the run is in it, and now and then from a pod of its own, labelled try,
	// which every rule that holds an agent's box holds. closedPod has its volumes from
	// a function that this pod shares, and start asks once more whether the box may be
	// used, by an exec like any other.
	triedBoxRead = "v0.1.1-0.20261230225925-b3d4d0fef5a4"
	// keysInUseRead is crewlet/crewlet#4456's engine, read on main (308d502e51), which
	// seals and signs under keys that a company makes for itself, and opens those with
	// the keys in its file:
	//   - a start opens the node's database before its files' store, and between the two
	//     openKeys reads the company's keys, and in a new company makes the first once
	//     nothing is found that would be under another. All that it asks is under one
	//     SequenceBudget: 120 s in a data pod, whose floor goes to 2228 s, and 300 s in
	//     a seat pod, whose window goes to 1688 s;
	//   - followKeys hears of each key from then on, beside the start, which waits for
	//     none of it;
	//   - openObjectStore, openToldBucket and toldBucket are handed those keys for the
	//     credentials of a bucket, and startStateLog signs under them: no bound moves;
	//   - bootSecrets fails on a value under a key that the company lost, and no more on
	//     one that the node's own keyring doesn't open: such a node is refused before.
	keysInUseRead = "v0.1.1-0.20261231032216-308d502e5141"
	// wholeCopiesRead is crewlet/crewlet#4305's engine, read on main (7b4911e631), where a member
	// of a broker cluster keeps the blocks of each stream's copy as it was when all copies
	// were last whole, and removes them as its volume fills:
	//   - ceilingsFor, and openBrokerBucket where the broker states no limit, size what they
	//     make from the volume's free space, and count those blocks as free there, as they
	//     do the node's own backups (crewlet/crewlet#3128). That reads directories and asks
	//     the network nothing;
	//   - New hands the broker what those blocks have to leave free (limitLastWholeCopies),
	//     which is no step of the start;
	//   - a company's one data pod is a broker of its own, in no cluster, and keeps none.
	// So no boot window moves.
	wholeCopiesRead = "v0.1.1-0.20261231052038-7b4911e631a9"
	// provenKeyRead is crewlet/crewlet#4462's engine, read on main (64cfb05948),
	// where a key of the coordination store is never read from a leader that was replaced:
	//   - A read of a key ((*Leader).Proven) asks the leader for the message and, beside it,
	//     where the stream ends, then up to four members for a newer one, one after the other
	//     or beside a pass over the leader's copy, and begins again after a pause where none
	//     of that tells. ONE BOUND HOLDS ALL OF IT, the one that a leader read had: the
	//     client's 5 s where its caller set no deadline, to which a boot's small values add no
	//     arrival. A caller's deadline ends it as before, and 30 s do now too, so
	//     what openKeys asks stays inside its one budget.
	//   - So a create's round is a read and a write as it was, each at the request term, its
	//     first read among them (anew), and the takeover's, the floors' and the files'
	//     record's reads cost what they did.
	//   - A listing makes passesMost passes whatever the leader says of its group, and reads
	//     each key by itself after them, or what a pass missed, side by side and inside one
	//     read's bound. It asks nothing after that, where it asked the index once more, and
	//     makes no pass past the third. A lone data pod's made none before either, so its
	//     listing of the positions is 140 s still.
	//   - Every write of a bucket runs through settle, a Put too, on the budget it had.
	// So no boot window moves: a data pod's floors stand, and so do a seat pod's.
	provenKeyRead = "v0.1.1-0.20261231062922-64cfb059480b"
	// onePassRead is crewlet/crewlet#4476's engine, read on main (cfa1e06566), where a
	// listing of keys and the read of a subject's dead letters make their passes in one
	// place, jsapi's (*Leader).Passes:
	//   - A listing of keys makes three at most, as it did, and reads each key by itself after
	//     them. Only a reading with no other way goes on, and no boot step the windows count is one.
	//   - A listing of the positions waits five seconds for each word, as it did, and asks nothing.
	//     One over larger values waits longer than it did in process, and has the leader asked
	//     beside the wait (word): a boot makes one, over the sandbox runs, inside the coordination
	//     buckets' own ceiling, which the windows count whole.
	// So no boot window moves.
	onePassRead = "v0.1.1-0.20261231113621-cfa1e0656662"
	// heardLeaderRead is crewlet/crewlet#4506's engine, read on main (299440b033), where nothing is taken
	// for the present that a leader says which was replaced and hasn't heard:
	//   - A stream's info of such a leader is asked past ((*Leader).Info, answerTo,
	//     LookupStreamWith), inside the bound that each read had.
	//   - A start and the join's reads of a log's stats take a member's word while the log
	//     has no leader (AnyStats, (*Leader).AnyInfo), which can only end them sooner. What
	//     such a start could not hold against the log it leaves to the heartbeat, and the
	//     applier waits for that. So it makes fewer reads than one that heard a leader,
	//     whom the windows count, and no start waits for the applier.
	//   - Settings are changed by what the leader said right before, as they were (change).
	// So no boot window moves.
	heardLeaderRead = "v0.1.1-0.20261231213221-299440b0330d"
	// damagedRowRead is crewlet/crewlet#4561's engine, read on main (2aedd37377), where a node
	// starts beside a row it can't read of how far its rows have a log, which ended the start before:
	//   - startStateLog reads what the node had read of each log before the join, no more after it.
	//     That is one more read, of the node's own position row, under the ceiling its logs are made
	//     in, and one fewer under its consumers'. Each ends at 120 s, whatever is asked inside, and
	//     dataPodBootSeconds counts 120 s for each, so its figure holds the read where it is now.
	//     After a snapshot it looks at its own rows again under the second, and asks the broker nothing.
	//   - It also makes the look for a company's keys that a log asks for on a record under one
	//     the node hasn't heard of (crewlet/crewlet#4461). Only the running loop asks, never a start.
	//   - join and lacking, which was part of replayable before, ask more only beside such a row.
	//     dataPodJoinSeconds says why that is not counted.
	//     lacking reads a log's rows before its stats, and asks no more for that.
	//   - Beside a trim floor that is damaged the join asks who opened that log's generations, as it
	//     does where a node's row can't be read (crewlet/crewlet#4509). Before, a node ended there.
	//   - fleetGenerationOf takes a peer with such a row for where it last stood, which that row says.
	//   - start holds the rows of such a log against nothing, and leaves that to the heartbeat, which
	//     the applier waits for and no start does.
	// So no boot window moves.
	damagedRowRead = "v0.1.1-0.20270101194137-2aedd37377d7"
	// lostMajorityRead is crewlet/crewlet#4715's engine, read at the head of its branch (860a4adb32),
	// where a node starts beside a log whose reader has no leader, as where two of the three members
	// that keep the log are down, which ended the start before:
	//   - start waits three seconds for a log's consumer, or up to six where it deletes one first,
	//     and then leaves it to the applier's loop (UnplacedDomainConsumer). Where nobody leads the
	//     log it doesn't wait. Both are inside the consumers' ceiling.
	//   - Beside each question to a log's leader it asks any member whether the log still has one
	//     (whileLed), which can only end the question sooner.
	//   - startStateLog names the logs whose consumer comes later, in memory.
	// So no boot window moves.
	lostMajorityRead = "v0.1.1-0.20270102003651-860a4adb329d"
	// secondBeatRead is crewlet/crewlet#4710's engine, read at the head of its branch (074769bbb5),
	// where a pass that was told no last revision (UpTo) ends by heartbeats only at the second one
	// from the same place, and no more at the first:
	//   - A listing's own passes state one, so they end as they did.
	//   - The look for the stream's newest message beside a listing (newestSubject) states none. The
	//     listing waits for it one heartbeat at most once its keys are there, as before (IndexAndNewest).
	// So no boot window moves.
	secondBeatRead = "v0.1.1-0.20270101233637-074769bbb52e"
	// damagedOpenerRead is crewlet/crewlet#4655's engine, read on main (09a169b05f), where
	// fleetGenerationOf also asks a log who opened its generations beside a peer whose database can't say
	// where its rows are, as it does beside one whose row can't be read: the log's stats and that one
	// read, for every log at once. A lone data pod has such a peer only in the row of a pod now gone,
	// and dataPodJoinSeconds says why that is not counted. So no boot window moves.
	damagedOpenerRead = "v0.1.1-0.20270101204608-09a169b05f36"
	// evictionPriceRead is crewlet/crewlet#4453's engine, read on main (9b7dab15af), where startCore
	// hands the node gate one function more: what the logs lost and goes with a node that is evicted.
	// Only an eviction calls it, and no start does. So no boot window moves.
	evictionPriceRead = "v0.1.1-0.20270102143032-9b7dab15afaf"
	// lateTrimRowRead is crewlet/crewlet#4537's engine, read on main (4939f134c0), where the
	// trim writes a domain's floor only over the row it read:
	//   - A floor is read by the one leader read of its key that it was ((*FleetStore).Floor),
	//     which hands on the store's version of the row too, and that alone beside a row that
	//     can't be read.
	//   - The write asks for that version. Only the trim writes a floor, and no boot does.
	// So no boot window moves.
	lateTrimRowRead = "v0.1.1-0.20261231203650-4939f134c0d0"
	// olderBrokerRead is crewlet/crewlet#4547's engine, read on main (76beead849), where a node hears of
	// changes again after the broker came back from an older copy of its store:
	//   - A watch has a consumer that only the stream's leader makes, as a pass has, and API.makeConsumer asks
	//     for both: for a pass's once, inside the wait it had. A start waits for a watch's first answer no
	//     longer than the engine's own budget for that, as before.
	//   - How long a watch may be silent is no longer counted from its keys, so settledBucket.quiet is gone.
	//     settledBucket.passOf asks of a key's class itself what it took from that, and answers as it did.
	//   - word leaves what follows the leader's word to unlessSpoken, and LookupStreamWith its read to
	//     (*Leader).lookup, each inside the bound it had.
	// So no boot window moves.
	olderBrokerRead = "v0.1.1-0.20270101004317-76beead84927"
	// serverJoinRead is crewlet/crewlet#4754's engine, read on main (4a4826ed11), where a new
	// server asks to join with a code: positionsHolding declares one small class more, the joins
	// that wait for a person or for the server. No boot reads it, so no boot window moves.
	serverJoinRead = "v0.1.1-0.20270102112741-4a4826ed1111"
	// oneStoreRead is crewlet/crewlet#4608's engine, read on main (fbafb1946d), where a node by
	// itself keeps its leases as a fleet does, and a file says nothing of it:
	//   - A start gives back what the node's last process still holds, where that one ended
	//     without doing so: a step of its own in New, once the backends are open, which ends
	//     within fifteen seconds (lastHolderWait). So a data pod's floor goes to 2243 s, and a
	//     seat pod's window to 1703 s.
	//   - attachCoordination opens the lease store on every node, which every pod had it do.
	//     A data pod, whose broker is its own, also has the lease bucket go by the time that
	//     its file says, inside the buckets' own ceiling.
	//   - normalize has one default less to set.
	oneStoreRead = "v0.1.1-0.20270101140829-fbafb1946dc3"
	// linkOverAPIRead is crewlet/crewlet#4623's engine, read on main (49ac689834), where a leaf
	// can also reach the fleet at the address that the dashboard is opened at. awaitLinked polls
	// as it did, and its error now says what each of those addresses last answered. No boot
	// window moves.
	linkOverAPIRead = "v0.1.1-0.20270101174105-49ac68983444"
	// machineLacksRead is crewlet/crewlet#4657's engine, read on main (a349db152f), where each node
	// says what it is without of what the company's agents run on:
	//   - SandboxEnvOf works out what an entry brings into a box, of its values or of a company
	//     document's texts, and SandboxEnv is that of the values. A run gets what it got.
	//   - NewLocal makes a container cell on a machine without a runtime too, and refuses its
	//     boxes there. A direct box is made where it was.
	//   - A direct box is handed the engine's PATH a second time (CREWLET_HOST_PATH), which its login
	//     shells put behind the one that the image's profile sets. So a Direct run has the pod's
	//     PATH, as runtime.md says.
	// No boot window moves.
	machineLacksRead = "v0.1.1-0.20270101231808-a349db152f86"
	// fleetAddressRead is crewlet/crewlet#4716's engine, read on main (d7be9e6b3f), where a box goes to
	// the fleet's own address for its agent's tools, where its node has no nearer one and no
	// variable names another:
	//   - launch refuses a run that would reach no tools by one rule (toolsOutOfReach), by which the
	//     node's status also says that the cell isn't ready. A Direct run has its pod's own
	//     listener and a box pod CREWLET_MCP_BRIDGE_URL, so neither is refused.
	//   - Build also takes the fleet's own address, and Reaches answers it last. A node asks for it
	//     only where one of its boxes would go by it, as none does here: nor does any for git, since
	//     the operator offers no Gitlet.
	// No boot window moves.
	fleetAddressRead = "v0.1.1-0.20270102101512-d7be9e6b3faf"
	// ledgerAtOnceRead is crewlet/crewlet#4640's engine, read on main (f168ab3616), where
	// the completion ledger reads its keys side by side as a listing does (atOnce). For that only
	// the words of a listing's error move: atOnce names the key, and (*leaderReader).each says that
	// the pass did not deliver it. As many reads are out at a time as before, each in the bound it
	// had, and the first that fails still ends them. So no boot window moves.
	ledgerAtOnceRead = "v0.1.1-0.20270101195238-f168ab36164b"
	// lineBreakRead is crewlet/crewlet#4628's engine, read on main (01f00bb207), where one rule says
	// what breaks a line (unseen.BreaksLine). It takes the place of the one for a tool server's
	// description and an email system's name, and of another for a seat's title, each of which
	// refused the same characters. So the API's patterns for the three hold as they were.
	lineBreakRead = "v0.1.1-0.20270101202257-01f00bb20701"
	// founderGo is the render's founder seed, and blindGo where the engine
	// decides an invitation secret's shape.
	founderGo = "internal/render/founder.go"
	blindGo   = "internal/iamdomain/blind.go"
	// The engine's invitation link, its lifetime, and the operator files
	// that tell a person how to build and deliver a founder's link.
	inviteGo        = "internal/api/iamapi/invite.go"
	authGo          = "internal/api/auth/auth.go"
	resetGo         = "internal/iam/credential/reset.go"
	configRunGo     = "internal/controller/config_run.go"
	peopleMd        = "docs/guides/people.md"
	renderBootstrap = "internal/render/bootstrap.go"
	// engineFounderGo is where the engine issues, refuses and withdraws a
	// founder seed, whose log lines troubleshootingMd names.
	engineFounderGo = "internal/engine/founder.go"
)

// keptBoxesCopies are the operator files that render the kept boxes' budget
// from an engine pod's sandboxes limit, or say how.
var keptBoxesCopies = []string{"internal/render/keptboxes.go", engineClassGo, runtimeMd}

// adr0008Md is the record of where a seat's executor runs, and
// credentialsConceptMd the page that says what reaches an engine pod and a
// box of the platform's and the tenant's credentials: each copies several of
// the engine's decisions below.
const (
	adr0008Md            = "adr/0008-run-a-seats-executor-in-the-engine-pod-that-holds-it.md"
	credentialsConceptMd = "docs/concepts/credentials.md" //nolint:gosec // G101: a page's path, which holds no credential.
)

// artifactOriginCopies is every operator file that copies which artifact
// origins Crewlet refuses to start on.
var artifactOriginCopies = []string{addressGo, companyTypesGo, engineClassGo, companyExposureGo, exposureMd}

// framedKinds is every operator file that states which artifacts are framed.
var framedKinds = []string{companyTypesGo, engineClassGo, companyExposureGo, exposureMd}

// addressCopies is every operator file that copies which addresses Crewlet
// refuses to start on: the render, which holds a data pod back on one the
// operator derives, the API's rules on the addresses a Company states
// (dashboardBaseURL, publicBaseURL) and on the API route's host name template
// of a class, the message the controller holds the pods back with, which says
// which namespaces and names make a number of a template's last label, and
// the guides that tell people what to write and what that message means.
// The engine's files that decide what a ${NAME} reference is and where it is
// expanded.
const (
	envrefGo  = "internal/envref/envref.go"
	resolveGo = "internal/config/resolve.go"
)

// referenceCopies is every operator file that copies what the engine reads
// as a ${NAME} reference: the render's refusal of one in the company
// document (checkReferences) and the store names it writes, the controller's
// reading of a store name and its hold on an object store key holding one,
// and the API's rules refusing one in every field the engine reads, with
// test/crd's cases of them.
var referenceCopies = []string{
	renderCompanyGo, "internal/render/diff.go", "internal/controller/config_run.go",
	"internal/controller/company_secrets.go", companyTypesGo, engineClassGo, integrationTypesGo, llmProviderTypes,
	mcpServerTypesGo, unitTypesGo, "test/crd/references_test.go",
}

// referenceNameCopies is referenceCopies and every other operator file that
// copies the name a reference carries: a variable a tool server's or an
// executor run's environment may hold, a name in the engine's secret store,
// and the API's patterns on such names.
var referenceNameCopies = append(slices.Clone(referenceCopies),
	"internal/render/optional.go", "internal/engine/client.go", commonTypesGo, seatTypesGo)

// tierAExpansion is every operator file that relies on the engine expanding
// each string of a crewlet.yaml before it judges it: the render, which
// writes credentials into it as literals; the EngineClass and Company fields
// it writes there, whose rules refuse a reference; the controller's hold on
// an object store key holding one, and the seat pod's count of the object
// store's record, which assumes the prefix holds none; and test/crd's engine
// cases and the guides that state it.
var tierAExpansion = []string{
	bootstrapGo, engineClassGo, companyTypesGo, "internal/controller/company_secrets.go", seatPoolsGo,
	"test/crd/objects_engine_test.go", "docs/guides/credentials.md", troubleshootingMd,
}

var addressCopies = []string{addressGo, companyTypesGo, engineClassGo, companyExposureGo, exposureMd, troubleshootingMd}

// signInPosture is every operator file that copies where Crewlet lets a
// second factor be optional without the acknowledgement: the render, which
// holds a data pod back on it, the EngineClass API's spec.signIn, which says
// so, and the guide that tells a platform when to acknowledge it.
var signInPosture = []string{bootstrapGo, engineClassGo, "docs/guides/people.md"}

// credentialNames is every operator file that copies how the engine reads a
// credential's name: the API's rules that read one (the LLMProvider and
// platform provider APIs' over a harness's sign-in, and the tool-server API's
// refusal of a literal value), the test's copy of their pattern, and the
// guide and the page that state the rule of a literal value.
var credentialNames = []string{
	"api/v1alpha1/llmprovider_types.go", engineClassGo, mcpServerTypesGo, unitTypesGo,
	"internal/render/signin_test.go", "docs/guides/tool-servers.md", credentialsConceptMd,
}

// executorLogin is every operator file that copies how an executor run's
// harness signs in in its box: the render's statement of the executor, the
// LLMProvider API's docs and the guide that state it, and the CRD suite's
// reading of the engine's sign-in verdicts (its holdVerdicts).
var executorLogin = []string{
	executorGo, "api/v1alpha1/llmprovider_types.go", "docs/guides/harnesses.md",
	"test/crd/harness_engine_test.go",
}

// executorBox is every operator page that states what an executor's box
// carries of the provider its run is on: its token, key or credential-named
// variables of its env, and its login, which seeds the box: the credentials
// guide's "What a coding box carries" and the credentials concept page.
var executorBox = []string{"docs/guides/credentials.md", credentialsConceptMd}

// bridgeVerdict is every operator file that copies which engine pod's direct
// boxes reach the tool bridge on loopback, every one's: the render, which
// binds the pods' listeners and states every seat's executor as running in a
// box on the pod that holds it, in any pool (ExecutorOf), the API's Ready
// condition, and the pages and the record that state it.
var bridgeVerdict = []string{
	bootstrapGo, executorGo, commonTypesGo, harnessesMd, troubleshootingMd,
	"docs/guides/topology.md", "docs/concepts/applying.md", runtimeMd, exposureMd,
	adr0008Md,
}

// directBox is every operator file that copies where a Direct box lives and
// what of the pod it is given: the render's local.state_dir and SandboxDir,
// the volume the controller mounts there on every engine pod, and the API
// docs and pages that say what a Direct run gets of the pod's environment.
var directBox = []string{
	renderCompanyGo, bootstrapGo, companyWorkloadGo, seatPoolsGo, companyTypesGo, engineClassGo,
	runtimeMd, harnessesMd,
}

// boxShape is every operator file that copies what a box pod the engine makes
// in the kubernetes cell carries: the shape the box pods policy admits, which
// the operator writes from the class (BoxShape), the policy in the config and
// the chart, and the tests' copies of the engine's pod, one with a kept home.
var boxShape = []string{
	renderBoxPodsGo, boxPodsPolicyYAML, chartBoxPodsPolicyYAML, boxShapeTestGo,
	boxHomesTestGo, boxPodsMd,
}

// questionBox is every operator file that copies what sets the box pod of a
// question to Ask Crewlet apart: the NetworkPolicy that closes it by its label
// and the boxes' own, which leaves it out, the admission of the two, and the
// tests' copy of its pod.
var questionBox = []string{
	"internal/controller/company_boxpods.go", "config/admission/manager_policy.yaml",
	"dist/chart/templates/extras/manager-writes.yaml", boxShapeTestGo, boxPodsMd,
}

// boxStart is every operator file that copies what the engine makes for a box
// beside its pod: the box engine role's rights over Secrets and claims, the
// box pods policy's rules for the Secrets and home claims the engine makes,
// the tests' copies of them, the homes' quota the operator counts, and the
// pages and decisions that say the engine creates Secrets and reads none and
// keeps a box's home on a claim.
var boxStart = []string{
	"config/box-pods/box_engine_role.yaml", boxPodsPolicyYAML,
	"dist/chart/templates/box-pods/rbac.yaml", chartBoxPodsPolicyYAML,
	boxShapeTestGo, boxHomesTestGo, boxHomesGo, adr0016Md, adr0019Md, boxPodsMd,
}

// boxExec is every operator file that copies the name the engine gives a box
// pod: the box pods policy, which lets the engine exec into a pod by that name
// alone and holds every pod that takes one to a box, its test, and the pages
// and decision that say so.
var boxExec = []string{
	boxPodsPolicyYAML, chartBoxPodsPolicyYAML,
	"test/chart/boxexec_test.go", adr0016Md, boxPodsMd,
}

// boxDisk is every operator file that copies how a box pod gets its disk:
// the engine requests and limits its CPU and memory alone, so the box disk
// policy gives it an ephemeral-storage request and limit from the shape the
// operator writes, and the box pods policy checks the limit.
var boxDisk = []string{
	renderBoxPodsGo, "config/box-pods/box_disk_policy.yaml",
	"dist/chart/templates/box-pods/box-disk-policy.yaml", boxShapeTestGo, boxPodsMd,
}

// browserSeat is every operator file that copies where a seat's browser runs
// and when a cell's chromium_sandbox is read: the Seat's browser, the class's
// waiver, the render that writes the waiver only beside a browser seat, and
// the guides.
var browserSeat = []string{
	"api/v1alpha1/seat_types.go", "api/v1alpha1/boxpods_types.go", renderBoxPodsGo,
	"internal/render/boxpods_test.go", boxPodsMd, harnessesMd,
}

// runTelemetry is every operator file that states where a seat's executor run
// exports its traces: to its own pod's listener, on loopback, which every pod
// given the class's collector serves. The controller gives every engine pod
// the collector and no address of its own for a box, the API docs of the
// public address, of the route that carries it and of the class's telemetry
// say who calls it, and the pages and the security policy say so.
var runTelemetry = []string{
	companyWorkloadGo, companyExposureGo, companyTypesGo, engineClassGo, exposureMd, runtimeMd,
	"docs/concepts/overview.md", credentialsConceptMd, "SECURITY.md", "README.md",
	adr0008Md,
}

// boxWrites is every operator file that copies where a Direct run's writes
// land outside its box: the scratch volume the controller bounds on every
// engine pod, the defaults and the API docs of its limit and of the boxes',
// and the pages and the record that say what each limit bounds.
var boxWrites = []string{
	topologyGo, bootstrapGo, companyWorkloadGo, engineClassGo,
	runtimeMd, harnessesMd, multiTenancyMd, troubleshootingMd,
	adr0008Md,
}

// restoreGo is where the sandbox coordinator continues a kept session: the
// fetch of the session a launch continues.
const restoreGo = "internal/sandbox/restore.go"

// spoolRoomGo is where the sandbox coordinator holds every session spool of
// its process to one room, and how long a final take waits for it.
const spoolRoomGo = "internal/sandbox/spoolroom.go"

// rebuildRoomGo is where the sandbox coordinator holds every session store
// rebuild of its process to one room.
const rebuildRoomGo = "internal/sandbox/rebuildroom.go"

// nodeLogGo is where an engine keeps the copy of its log that it answers from.
const nodeLogGo = "internal/nodelog/nodelog.go"

// nodeLogRoom is every operator file that copies how much of a seat pod's
// scratch volume that log takes, 64 MiB, which the volume's floor
// (MinScratchSizeLimit) holds.
var nodeLogRoom = []string{engineClassGo, topologyGo, companyWorkloadGo, runtimeMd}

// scrubSpoolGo is where a take's scrub spool is written and drained.
const scrubSpoolGo = "internal/sandbox/executor/scrubspool.go"

// sessionSpools is every operator file that copies what the executor
// sessions Crewlet keeps take of an engine pod's scratch volume: where its
// sandbox coordinator spools them as it keeps and saves them, how large each
// is at most, and the one room they all share, which the volume's floor
// (MinScratchSizeLimit) holds.
var sessionSpools = []string{
	engineClassGo, topologyGo, companyWorkloadGo, runtimeMd, troubleshootingMd,
	multiTenancyMd,
}

// The EngineClass resources field's reference, generated from its doc in
// engineClassGo.
const (
	engineClassCRD      = "config/crd/bases/crewlet.ai_engineclasses.yaml"
	chartEngineClassCRD = "dist/chart/templates/crd/engineclasses.crewlet.ai.yaml"
	apiReferenceMd      = "docs/reference/api.md"
)

// rebuildMemoryLine is every operator file that copies the memory an engine's
// session store rebuilds share, 3,048 MiB, which a pod hosting boxes keeps
// of its container's memory beside its runs.
var rebuildMemoryLine = []string{engineClassGo, engineClassCRD, chartEngineClassCRD, apiReferenceMd, runtimeMd}

// directRunEnds is every operator file that copies what becomes of a seat's
// Direct run whose pod stops, or cannot read the coordination store: the run
// is lost with its host, never collected as its result, and Crewlet carries
// its round on in a fresh run, at most twice a round. A restart of the
// engine's container keeps its box on the sandboxes emptyDir, and the fresh
// run carries on in it (engine_restarted); a pod that is replaced comes back
// without the box, and the fresh run starts in a fresh one (box_gone); a pod
// gone for the host grace has its runs carried on by the seat's next holder
// (launch_node_gone); and a pod that stays up but, for the host grace, cannot
// read a run's record off the coordination store, where the seat's holder
// can, leaves a box nothing can read back, so that holder records the run
// lost and carries it on in a fresh box (launch_node_store_silent). The
// render's rationale for the emptyDir, the API docs of the pods' grace
// periods, and the pages and the record that say so.
var directRunEnds = []string{
	bootstrapGo, companyTypesGo, engineClassGo, runtimeMd, harnessesMd, "docs/guides/topology.md",
	troubleshootingMd, adr0008Md,
}

// parkedBoxes is every operator file that copies how many boxes, and how many
// runs' processes, an engine pod holds: one running run for each agent seat,
// and beside it each run parked on a person's question, which frees its seat
// and keeps its box with its processes stopped until it resumes or its pause
// TTL expires. The render's rationale for the sandboxes volume's default
// limit, the API docs of that limit, of the pods' resources and of the turns
// a seat pod runs at once, and the pages that size a pod by them.
var parkedBoxes = []string{
	topologyGo, engineClassGo, companyTypesGo, runtimeMd, harnessesMd,
}

// bootWindows is every operator file that copies the bounds the engine puts
// on its own boot: the controller's data pod and seat pod startup windows,
// which add them up, the tests that pin their sums (the seat pool's pins a
// seat pod's probe to it), the EngineClass API's floor on
// data.startupSeconds, and the pages that quote them.
var bootWindows = []string{
	"internal/controller/company_workload.go", "internal/controller/company_pools.go",
	"internal/controller/company_workload_test.go", "internal/controller/company_pools_test.go", engineClassGo,
	runtimeMd, troubleshootingMd,
}

// mirrored is every engine declaration the operator's run-time verdicts copy
// a decision of, and no other: a declaration changed here sends somebody to
// read it, so one that copies nothing would only cost a read. What the engine
// shows without a run is held by a contract test instead, never here: the
// head of a seat's chain (TestContractChainlessSeatRunsOnTheFirstProviderAlone),
// what it refuses on a write of a seat's executor, its chain, its catalogue
// and its cells (TestContractEngineRefusesWhatItHolds), what it applies and
// the catalogue every document writes (TestContractDirectCell), the sign-in a
// provider's settings give it (test/crd's TestHarnessSignInFollowsTheEngine),
// and the lists TestExecutorHarnessesFollowTheEngineSource and
// TestCredentialNameFollowsTheEngineSource read.
//
// Two decide what a value that resolves to nothing costs a seat:
// runEnvironment, which lays a run's environment and leaves out a key the
// layer that wins declares optional, and refGap.hold, which waits for a value
// the engine issues the seat whatever the declaration says. The render's start
// values copy them; what a tool server is started with is shown by a running
// engine instead (TestContractAnOptionalKeyIsLeftOut). Which values each instance of a tool
// server is started with, which the render's StartValue.Started copies and the
// config reconciler reports an empty value by, is decided by seven more:
// startSharedServers, seatSpecs and Grants (which instances run, the company's
// and the seats'), Reach and placeSeats (the units a seat sits in), which
// decide whom a server reaches, inheritMCPEnv (a unit's block under its
// members') and sandboxMCP (an executor's box), which gives no box a server
// not every tool of which runs at allow (MCPToolPolicy.AllowsEveryTool), a
// listing of which the engine refuses (validateBoxToolLevels) and the render
// refuses on the Seat; the levels themselves are a closed set (MCPToolLevels)
// keyed by a tool's own name (MCPToolPolicy.validate), which the API holds
// to, and a tool nothing sets starts at the level its hints give it
// (StartingLevel, reading them with RiskOf), which the API and the guide
// state. Whom a
// server reaches is held at the shapes it tries by
// TestContractAToolServerReachesWhomTheEngineGrants too. And
// validateHeaderSpellings, with
// spelledUnlike, refuses a header a seat spells unlike its unit, which the
// render refuses too (headerSpellings).
//
// Most of them are the launch's own code: the member it runs on (member,
// executorRunners), the cell it places the run in (memberCell, buildSandbox
// and its round cap), the address the box dials (launch, with the bridge's
// own Build, Reaches and the node's boxHostURL, reachedOnLoopback and
// loopbackURL), and the login and environment it hands the box
// (newExecutorRun, newExecutorEnv, entryEnv, entrySignInName), which it reads
// once its waits are over (launchGiven, launchValues). The rest are the direct cell's: where a direct box lives
// (NewLocal, BoxRoot, DefaultBoxRoot, localOptions) and what of the pod's
// environment it is given (childEnv, PassthroughEnv).
//
// externalLoopback and the ExternalBase it reads are a decision the engine
// shows without a run: `crewlet validate` refuses an optional second factor limit off loopback,
// and TestContractSignInPosture holds the render's verdict to the engine's at
// every address it tries. The operator makes that
// verdict on whatever address a Company or its class's route gives the
// engine, before the engine sees it, and holds the data pod back on it, so a
// change to the judgement that moves an address no case tries would have the
// operator hold back a company the engine runs, or start one that refuses to
// boot, with every contract test green. The rule that asks it
// (validatePasswords) is held by the contract test alone, whose cases take
// each of its branches: Optional with and without the acknowledgement, on
// loopback and off it.
//
// The address shapes after them are the same kind of decision: `crewlet
// validate` refuses each, and TestContractAddressShapes holds the render's
// verdict to the engine's, and test/crd's TestAddressShapesFollowTheEngine
// the API's, at every address they try. The operator makes the verdict
// before the engine sees the address, at admission for one a Company or its
// class states and in the render for one it derives (the API route's host,
// from the Company's namespace and name), so a change that refuses an
// address no case tries would crash-loop a data pod the API admitted, with
// every test green.
// Which addresses each is asked of is the wiring that calls them
// (API.validate, APIAuth.validate), which the contract tests hold, since
// their every shape reaches the engine through it.
//
// The boot's bounds after them are what the controller's startup windows
// add up (dataPodBootSeconds, seatPodBootSeconds and the object stores'
// steps): every constant a wait is bounded by, and every function that
// arranges such waits on the boot of a data pod or a seat pod. The engine
// shows none of them without a boot that stalls at each, so a bound that grew,
// or a step that waits twice where it waited once, would have the kubelet
// restart a boot the engine would finish, with every test green. Which steps
// a boot runs, and in what order, is engine.New's, which is not read here: it
// changes with most of the engine's work, and a read of it at each change
// would be a read of everything else it does. One of them is a step the
// windows leave out, past the recovery boundary: (*Engine).bootSecrets, the
// boot's read of the company's secrets, which waits out a store that does not
// answer for as long as the boot lives, as the pages that say what a boot
// does after /health answers 200 state. One more is a wait the engine bounds
// by no time, which the windows count as a boot meets it: the writing of the
// fleet's record of where the company's files are (agreeObjects), bounded by
// a number of tries (recordTries), counted at the one try a boot meets
// unless someone removes the record meanwhile. How long a read a step makes
// may wait is read down to the function that bounds it, for every read the
// engine asks again while nobody answers it (hedge): ReadBoundedWith holds
// one whose caller set no deadline to the bound it is handed, and every one
// to its timing's Lookup. A leader read is handed its client's
// DefaultTimeout ((*Leader).get, ask, askTimed and the askWith both ask
// through, NewLeader), the request term every client the engine builds is
// given (RequestTerm, API.Client), as are the pages of a pass's key index
// (keysUnder, (*Leader).Index, sorted, (*Leader).subjectsPage,
// (*Leader).answerTo) and the broker's limit read (storageAsked.budget); a
// leader read of a key of a small class, which every leader read the windows
// count is, carries no arrival (NewLeader, newLeaderReader,
// (*leaderReader).leaderFor), and of the classes a boot
// reads before /health answers 200, the one declared large, a sandbox run's
// value, it reads only inside the coordination buckets' window. A read of a
// log's state is held to Lookup itself ((*DomainLog).stateInfo and
// (*Leader).Info, with the queue's timing, (*Queue).provisioning and
// Clustered.Timing), as is one that a start makes of a log ((*DomainLog).AnyStats,
// (*Leader).AnyInfo), and one of what a stream is set to (SettingsOf and
// ReadWith), and a read of a log's record Lookup and the time its reply takes
// to arrive (Timing.Crossing), both of
// which a boot's read waits out, its context having no deadline. That
// arrival is counted for the largest message its stream stores, whose size is
// fixed when the log is opened ((*Leader).Timed, (*Queue).largestMessage): its
// handling in the engine's own processes at a second a mebibyte of its reply
// (Arrival, Handling, HandlingPace, ReplyBytes, replyOverhead), and a
// crossing at the connection's pace that a member's own connection, which
// linkOf gives none, does not add (Crossing). Counted at the transport's
// ceiling (MaxPayloadBytes), past which no log stores a message, that is
// 10.67 s, so a data pod's read of a record is counted at 41 s. A record is
// read so wherever its log reads nothing through its copies, which a log is
// opened to do only where a leader's read of its largest record does not
// reach the queue's connection ((*Queue).DomainLog, (*Queue).leaderCarries):
// a leaf's own connection, and never a member's (linkOf), so a data pod's
// read of a record is its stream leader's. Each read of one key the windows
// count, of the key's live value ((*FleetStore).get, entryClass.read,
// getLatest, (*leaderReader).live), in a round of a create
// ((*FleetStore).create, createKey) or as a certified listing's read back,
// is one read of the key's newest message ((*leaderReader).last, or anew in a
// create's first round, both (*leaderReader).proven), which ends by one leader
// read's bound whatever it asks inside it ((*Leader).Proven). Every write the
// windows count is read down to its bound as well: the admission's and each
// round of that create's, before its read. Each is a
// write of a settled bucket, its value held first to what one key holds
// without a request (settledBucket.carriedBack), which only ever ends a write
// sooner, and given its budget's whole bound at once where its caller set no
// deadline: the request term and, where the node's
// connection crosses a link, a crossing of its key, its value and the
// header block kv counts beside them for each send the client may make of
// it, at its bucket's pace, the whole fixed when the write starts
// (settledBucket.Put, settledBucket.budget, the sendCrossing it counts a
// send's crossing by, kvHeaderBytes, Reach.pace, and jsapi's WriteBound,
// WriteSends, Budget, (*Sends).Whole, Sending and requestOverhead). A
// conditional one, a settled update, waits out the leader's answer that
// another write to the key is still in flight within that bound (settled,
// settledBucket.Update, settledBucket.settle, and Decide with the
// (*Sends).Pause it waits in). Whether a node's connection
// crosses a link is read where the engine decides it for the coordination
// store (coordinationStoresOf, coordinationReach, acrossLink), and what the
// writes of that record carry where it is made (StoreObjects.Recorded, with
// the bound of MaxObjectBackendBytes). The positions register, which it lies
// in, holds it as a small value (positionsHolding, smallValue,
// SmallValueBytes), so it is read at the term. That bucket is settled where
// the fleet store opens it (OpenFleet), with that holding and the reach the
// store was opened with, which is not read here: it changes with every bucket
// the fleet store gains. Crewlet's
// TestAConditionalWriteIsAnsweredByWhatTheLeaderDecided requires that bucket
// to be settled, and its
// TestAListingAcrossALeafsLinkIsWaitedForAsLongAsItsBytesTakeToCross requires
// a store opened across a link to give its writes their crossings. No test
// of Crewlet's holds a store opened in its own process to the request term
// alone, so a data pod's writes are counted at it on the reading of
// coordinationReach and Reach.pace. So a bound moved below a step's read or
// write, whose own code need not change for it, sends somebody to the
// windows. And
// how many registrations a step makes is read down to the queue, for every
// step that registers what a node answers: the steer answerer and the fleet
// broker register in their step's own code (armSteer, serveFleetBroker);
// the history answerer, the live relay, the presence answerer and the orders
// a node takes each register one subject in the function their step calls
// (eventfan's Serve, (*liveRelay).serve, presence's (*Hub).Start,
// nodeOrderDesk.serve); the estate service registers each of its lanes in
// turn (estate's Serve and lanes); what a node hears from the others, who is
// using the dashboard, is one more beside its presence answerer (presence's
// (*People).Start); and every registration is one flush ((*Queue).Serve and
// the answerClient.serve it runs, (*Queue).Listen, and flush). So a
// registration added below a step, whose own code need not change for it,
// sends somebody to the windows too. And the listing the windows count, the
// join's of the fleet's positions, is read down to the certified listing it
// is, and that listing to the functions that bound its waits: a class of the
// positions register is one walk of the register ((*FleetStore).eachPositionKey),
// a filtered walk of a fleet bucket one certified listing, its leader reader
// addressed without a request ((*FleetStore).eachUnder, eachEntryUnder,
// eachEntryUnderAny, newLeaderReader), and a certified listing a number of
// passes, each after a key index of its own, and a read by key of what the
// last did not deliver (listUnder, answerUnder, (*Leader).Passes,
// PassesMost, indexUnder, certify, (*leaderReader).each, atOnce). How long a
// pass takes rests on its consumer's create and on each wait for its next
// word (settledBucket.passUnder, settledBucket.passOf, OwnTerm, AskTerm,
// PassIdle, settledBucket.passQuiet and the key classes both read,
// holding.of, holding.most and each bucket's holding, and jsapi's
// (*Leader).Newest, openInbox, (*Leader).pass, API.makeConsumer, deliveries,
// word, unlessSpoken, beat, waited and PassQuiet). Its read of a key is one
// (*leaderReader).proven, timed by leaderFor. So a request added below that
// listing, whose own code need not change for it, sends somebody to the
// windows as well.
//
// One bound is read against the operator's client of the engine's API: the
// most one value of the coordination store holds (MaxValueBytes), which bounds
// the largest company document the engine stores, since the activation's
// body carries the document to every node sealed in one value. The client
// reads that document whole in an answer it holds to a size of its own
// (maxResponseBytes), which no engine test reaches: none stores a document
// near it.
var mirrored = []mirror{
	{
		file: bootGo, name: "ArtifactsListener",
		against: []string{bootstrapGo},
		decides: "only an ingress node with an api.port binds api.artifacts, so a seat pod is given none",
		digest:  "383ced277b7ee737b539b49fd1ae9c0336235275cbda2d7733f49140f13719ea",
		read:    artifactOriginRead,
	},
	{
		file: artifactsConfigGo, name: "(*APIArtifacts).validate",
		against: artifactOriginCopies,
		decides: "which api.artifacts.external_url Crewlet refuses to start on, its length judged first, as " +
			"written with its {artifact} and a trailing '/'",
		digest: "5708400e36a4475f4c3b63f69195da5c3ef83c0332ffd9944665b3fcaaf39e43",
		read:   loopbackHostRead,
	},
	{
		file: artifactsConfigGo, name: "checkArtifactTemplate",
		against: artifactOriginCopies,
		decides: "where {artifact} may stand in an artifact origin",
		digest:  "a915329e877dd0f1bceef5997a1e7be769ddaad24de0b4f1c43d4d7090558015",
		read:    artifactOriginRead,
	},
	{
		file: artifactsConfigGo, name: "(*APIArtifacts).checkCollisions",
		against: artifactOriginCopies,
		decides: "which artifact origins meet the dashboard's or the public listener's",
		digest:  "faca0faed45645d25dafb3b9072f0e9cf7f51ec04cbe7a890b0d2226549e4d01",
		read:    artifactOriginRead,
	},
	{
		file: artifactsConfigGo, name: "artifactHostShape",
		against: artifactOriginCopies,
		decides: "which hosts a template gives an artifact",
		digest:  "c309e00278dfcd12fbb92d3774db0c96cffcb9da5634a2d0b9d278d72e5e5803",
		read:    artifactOriginRead,
	},
	{
		file: httpxPublicGo, name: "LoopbackHost",
		against: artifactOriginCopies,
		decides: "where an artifact origin may be plain http: localhost or a name under it with a label before " +
			"\".localhost\", in any case, or a loopback IP",
		digest: "ebb0e29497146dba699b66eae8f549a54b7aae3c7f5f89ef160d6badd8a550e0",
		read:   loopbackHostRead,
	},
	{
		file: artifactsConfigGo, name: "APIArtifacts.ExternalBase",
		against: artifactOriginCopies,
		decides: "an artifact origin is judged trimmed of space and a trailing '/'",
		digest:  "9158e653553093b67e644a4b58e8621ed0ad6ab7b289b7b60cb9a75ec894a367",
		read:    artifactOriginRead,
	},
	{
		file: artifactsConfigGo, name: "APIArtifacts.rendered",
		against: artifactOriginCopies,
		decides: "a template is judged with {artifact} filled by a label",
		digest:  "918a47aa3972d93aae0f1c976c84c31a927904dc9d40dac42bde10d2233d977e",
		read:    artifactOriginRead,
	},
	{
		file: artifactsConfigGo, name: "APIArtifacts.apex",
		against: artifactOriginCopies,
		decides: "the host every artifact host shares",
		digest:  "a1d1cc61930dfe853e620efe7846f81da270d6daa9ea355cf79b0546640ccae5",
		read:    artifactOriginRead,
	},
	{
		file: artifactsConfigGo, name: "ArtifactPlaceholder",
		against: artifactOriginCopies,
		decides: "the placeholder an artifact origin names a label with",
		digest:  "207300ebf3e0ac1da5df8ad140c03178e321a2bafa82938fd8aa680efd931fac",
		read:    artifactOriginRead,
	},
	{
		file: "internal/artifacts/types.go", name: "LabelLen",
		against: artifactOriginCopies,
		decides: "an artifact's host label is 26 characters",
		digest:  "fc2d5f83b48b92a4a9864d4da1b087a5cd1cdb58fbfc609f83c9c480207bd8e0",
		read:    artifactOriginRead,
	},
	{
		file: "internal/artifacts/kind.go", name: "kindSpecs",
		against: framedKinds,
		decides: "HTML pages and designs are the kinds framed from the artifact origin",
		digest:  "7a6796bdacade151aea1b69a1a03628888bc10434b3aa3d2e9bcf418f6b3c347",
		read:    kindSummariesRead,
	},
	{
		file: sandboxGo, name: "buildSandbox",
		against: []string{renderCompanyGo, companyTypesGo, seatTypesGo},
		decides: "the catalogue every launch reads is built from providers.sandbox, over the cells the company reaches " +
			"alone, with its default_run_in as the cell of a run whose entry names none, its host_grace_seconds " +
			"as how long a launching node may be gone before its runs are carried on, the default where it names " +
			"none, its default_max_turns as every run's round cap, uncapped where it names none, its " +
			"commit_attribution, on unless false, as whether every run's own commits credit Crewlet, its " +
			"setup steps as the setup every box is given, and its local block's kept_boxes_max_bytes as the " +
			"node's kept boxes' budget, held in an outage too, 32 GiB where it names none, their record kept under " +
			"its state_dir beside the boxes; a company with no sandbox has none, and runs no executor",
		digest: "f7c6cc1d08f6ef88c91abd1079ac43898be4f6c833092c41f06205f665d9b47e",
		read:   keptThroughOutageRead,
	},
	{
		file: "internal/sandbox/keptbox.go", name: "keptFreeFloor",
		against: keptBoxesCopies,
		decides: "a node keeps 5 GiB of its box disk, the largest box measured rounded up, free of kept boxes, read " +
			"from the disk's free space, which on an emptyDir is the node's, so the render keeps it for each box " +
			"a pod's seats may run at once",
		digest: "737d5d19684b8b77485ff18a9a0620549e9995002847c9fb083042382d58f736",
		read:   keptBoxesRead,
	},
	{
		file: configSandboxGo, name: "MinKeptBoxesMaxBytes",
		against: keptBoxesCopies,
		decides: "kept_boxes_max_bytes takes 0 or at least 5 GiB, so a budget under it renders 0",
		digest:  "b15129bd553904081f96a7a7e0cbdfeb8c0b25c9fa143cab3179491c8798cba8",
		read:    keptBoxesRead,
	},
	{
		file: configSandboxGo, name: "maxKeptBoxesMaxBytes",
		against: keptBoxesCopies,
		decides: "kept_boxes_max_bytes takes at most 16 TiB, so a larger limit renders 16 TiB",
		digest:  "ac079ce73906bf09ce4a5c7d02b02e1cff7cc5e9005f28fe917607a4ebce6d37",
		read:    keptBoxesRead,
	},
	{
		file: configSandboxGo, name: "(*LocalSandbox).KeptBoxesBudget",
		against: keptBoxesCopies,
		decides: "kept_boxes_max_bytes is one budget every node of the company holds its kept boxes to, so the " +
			"render writes the least of its engine pods'",
		digest: "0fe36152d3fe1681d110f231d75516e9d0989a0b45a6f1e6f459159219accf62",
		read:   keptBoxesRead,
	},
	{
		file: "internal/org/role.go", name: "DefaultMaxConcurrentRuns",
		against: keptBoxesCopies,
		decides: "a seat at Fixed whose maxConcurrentRuns is unset holds two runs, each in a box of its own, at once",
		digest:  "fbe490f8a75bc52811944baeccd8450de318844ab6deb575fa3ea28934907210",
		read:    keptBoxesRead,
	},
	{
		file: "internal/config/sandbox.go", name: "(*SandboxProvider).MaxTurns",
		against: []string{companyTypesGo, seatTypesGo, harnessesMd},
		decides: "an executor run on a seat and a catalogue that name no round cap is uncapped: default_max_turns " +
			"left out or 0 caps nothing",
		digest: "5f4b921bb6655891c825a9fe835ca28284286970a5bce857c353e4846b42c601",
		read:   uncappedRead,
	},
	{
		file: configSandboxGo, name: "(*SandboxProvider).HoldCheck",
		against: []string{companyTypesGo, seatTypesGo, harnessesMd},
		decides: "a run held open on a seat and a catalogue that name no interval is checked at the engine's default",
		digest:  "6397190cd47f2bf7d4aa48092207a0cddf8ff2699f2b1473ae2f8e5cbccc4fd6",
		read:    holdCheckRead,
	},
	{
		file: configSandboxGo, name: "DefaultHoldCheck",
		against: []string{companyTypesGo},
		decides: "that default is two hours, which defaultHoldCheckSeconds' documentation states as 7200",
		digest:  "f8effc6dde601d5eb54f2c885ffd4807800025a2481d2bcafcae35900ee512a8",
		read:    holdCheckRead,
	},
	{
		file: configSandboxGo, name: "MinHoldCheckSeconds",
		against: []string{companyTypesGo, seatTypesGo},
		decides: "a hold check under 60 seconds is refused, the minimum of both fields",
		digest:  "d7e2107fe373782d070fe66a8a757f746def54bdce9db77b5d937d92dde3b342",
		read:    holdCheckRead,
	},
	{
		file: configSandboxGo, name: "MaxHoldCheckSeconds",
		against: []string{companyTypesGo, seatTypesGo},
		decides: "a hold check past 86400 seconds is refused, the maximum of both fields",
		digest:  "353e8900333442ab00b25da72b31b9c16082abfa856a28d99e6e49334c20e095",
		read:    holdCheckMaxRead,
	},
	{
		file: sandboxGo, name: "newExecutorRun",
		against: append(slices.Clone(executorLogin), executorBox...),
		decides: "a run on the member a launch picked is handed that member's model as its runs in the engine's pod " +
			"pass it, and its login, the harness's credential files or the document " +
			"OpenCode 2's export printed, as the run's credential files, which its direct box is seeded with, " +
			"every path the harness keeps a login at, each with the rule of the file there, which a box continued " +
			"in is held to its launch's login by, " +
			"the harness's own files whose addresses are held to the entry's, with how it is asked whose a " +
			"provider's name is, " +
			"the entry's web_tools: denied, which its runner honours by handing its harness no web tool of " +
			"its own, the entry's workflows, which its runner honours by offering its harness's own " +
			"workflows to a run with a turn cap, and the entry's auto_mode, which its runner honours by having " +
			"its harness review the run's steps",
		digest: "9804b18137896024736cd94fb258d39b4f0dc3d11d6127657fbe522a718124b6",
		read:   autoModeRead,
	},
	{
		file: sandboxGo, name: "newExecutorEnv",
		against: append(slices.Clone(executorLogin), executorBox...),
		decides: "a run's environment is the seat's over its entry's (entryEnv, judged on the seat's own without its " +
			"credentials for a tool in its box, and less the seat's own sign-in where the address it is for resolves " +
			"to nothing) over an integration's box settings, and the variables naming its " +
			"box files beneath those (homePaths), none of which under one of the harness's CredentialEnvNames " +
			"reaches the box, the agent's own integration credentials over all of it, withheld under one of " +
			"those names (withheld), and, in a run the entry signs in, its cloud's own address over the one the " +
			"seat sets for its tools (SignIns.Regional); and which of its names are the entry's own, set by " +
			"neither the seat nor an integration (entryVars), whose addresses a launch holds the box's login " +
			"files to",
		digest: "66429ca6e0b1d6356177d61351d75b765c911ef662a1f6e9f7c421ea189bc083",
		read:   moduleBoxRead,
	},
	{
		file: sandboxGo, name: "entryEnv",
		against: append(slices.Clone(executorLogin), executorBox...),
		decides: "a run is handed its member's environment (SandboxEnv) beneath the seat's, less every sign-in of it " +
			"the seat declares its own in place of (agentSignIn.replaces), and the rest of that environment",
		digest: "85a056a167dce2637ef3c621f9e44152fdb2b3c261bb15015431f5a23fd8a5ef",
		read:   launchValuesRead,
	},
	{
		file: sandboxGo, name: "signInName",
		against: append(slices.Clone(executorLogin), executorBox...),
		decides: "a member's sign-in, which a seat that signs its harness in itself keeps out of its run, is every " +
			"variable that signs the harness in (IsSignIn: its token and key variables, sign_in_env, subscription_env " +
			"and what its sign_in_routes switch on or sign in by, a custom header among them) and every " +
			"credential-named one, and nothing else, so a gateway's address stays",
		digest: "2e3c556da04311fd7bccb3f99e3adb07cb31c1344edcaec11d65327b76811541",
		read:   launchValuesRead,
	},
	{
		file: sandboxGo, name: "declaredEnv",
		against: append([]string{
			renderCompanyGo, renderOptionalGo, configOptionalGo, seatTypesGo, companyTypesGo, harnessesMd,
		}, executorBox...),
		decides: "a run's environment is the agent's identity, then the env of the catalogue's and the seat's " +
			"setup steps, then the seat's role.sandbox.env, each later layer winning a name and the optional_keys " +
			"beside the value that wins it said with it, less the names the agent's own credentials an " +
			"integration puts in its box take from every layer",
		digest: "860e3d743d15ef4df010632cdbd330e3c646dc9f582085f67719148cfdeb585d",
		read:   declaredEnvRead,
	},
	{
		file: sandboxGo, name: "(*Engine).runEnvironment",
		against: append([]string{
			renderCompanyGo, renderOptionalGo, configOptionalGo, seatTypesGo, companyTypesGo, harnessesMd,
		}, executorBox...),
		decides: "a run's environment is declaredEnv's layers, each value resolved, and a value that " +
			"resolves to nothing is left out: quietly where the optional_keys beside the value that wins lists " +
			"its key (a setup file's path likewise), as a fact the launch notes where the identity supplied it, " +
			"and as the run's gap otherwise, which launch logs and starts the run without; an integration's box " +
			"settings for a lane the seat has on are returned apart, each dropped where a layer above sets its " +
			"name and a fact where it resolves to nothing; and the names whose value that wins references one of " +
			"the seat's own credentials at an integration (credentialVariables) are named apart as its tools; and " +
			"an integration's box files are written in a setup step of their own ahead of every other, never into " +
			"the environment and never a gap, the variables naming them returned apart (homePaths); and the " +
			"agent's own credentials an integration puts in its box take their names from every layer, a " +
			"credential file its path from every step, each returned apart (credentials), scrubbed, and the " +
			"run's gap where it resolves to nothing; and what an installed app's connection puts there is left out " +
			"whole, and logged, while the agent still needs something at it; and git's counted entries close up over " +
			"one left out; and a host that git signs in to with one of those files is returned apart (gitHosts), " +
			"with whom the commits there are by",
		digest: "c8d8216a6bc137f7104d496d14833f9f15420342b9ded181b11e41596d6900ae",
		read:   noAtlassianRead,
	},
	{
		file: toolCredentialsGo, name: "resolveServer",
		against: []string{renderOptionalGo, configOptionalGo, mcpServerTypesGo, toolServersMd},
		decides: "a tool server starts with its env (stdio) or headers (http), a seat's mcp_env for it over them key " +
			"by key, merged by the key the server reads (a header in any case) before anything resolves, so a seat's " +
			"key replaces the server's whole; a value that resolves to nothing, or to an empty value, is left out " +
			"where the server's optional_keys lists its key, whichever layer wrote it, and holds the server back " +
			"otherwise; and a url that resolves to nothing holds it back whatever optional_keys says (and, for a " +
			"server signed in to with OAuth, which the operator does not render, its client secret too)",
		digest: "a1fa2b1c107a8e538c25b99a2ba6d7964605979a2b86eccdf46b29e27edeb8a2",
		read:   noAtlassianRead,
	},
	{
		file: toolCredentialsGo, name: "(*refGap).hold",
		against: []string{renderCompanyGo, mcpServerTypesGo, seatTypesGo},
		decides: "a value the engine issues the seat holds a tool server back, and is logged as awaited where it is " +
			"missing from an executor run, whatever optional_keys says, and a declared key's value that it does " +
			"not issue is left out",
		digest: "80a1a232937673f2c748af54f7294a8b2292f386a117ec283cc086669fbb2020",
		read:   noAtlassianRead,
	},
	{
		file: engineMCPGo, name: "(*Engine).startSharedServers",
		against: []string{renderOptionalGo, configOptionalGo, toolServersMd},
		decides: "a shared server is started once for the company, with its own values alone (no seat's block), " +
			"unless it is turned off, which starts nothing (or signed in to with OAuth, by a person or as its " +
			"service identity, and not yet able to get a token, which the operator does not render)",
		digest: "557d2c8465ba98ecd2d5c790b616b47959f9db3037f5ad09d7cbc4859b8d4fa6",
		read:   orgKeyRead,
	},
	{
		file: engineMCPGo, name: "seatSpecs",
		against: []string{renderOptionalGo, configOptionalGo, toolServersMd},
		decides: "a seat's instance is started of every per-seat server it is granted (Grants), whether or not the " +
			"seat holds a block of values for it, with the seat's block for it where it holds one",
		digest: "d8e12f522b6ea44fc231bb81b07cca8f43900333742901aa433d2713e1cf65f6",
		read:   noAWSRead,
	},
	{
		file: mcpConfigGo, name: "(*MCPServer).Grants",
		against: []string{renderOptionalGo, configOptionalGo},
		decides: "a server is granted to the agent seats its grant reaches (Reach) while it is on, and to none once " +
			"it is turned off, nor to a seat a limit of its own or of a unit above it turns the server off for; a " +
			"seat's block of values for it plays no part",
		digest: "099af6924ade74dae8ff6475c6a1144503cc737bf397153b96f378093fb8590a",
		read:   mcpLimitsRead,
	},
	{
		file: mcpAccessGo, name: "(*MCPServer).Reach",
		against: []string{renderOptionalGo, configOptionalGo, mcpServerTypesGo, toolServersMd},
		decides: "a server reaches every agent seat when it has no access, else a seat access.seats names, else " +
			"none access.except names, else one in or beneath a unit access.units names; seats wins over except, " +
			"and a person's seat is reached by nothing",
		digest: "21a66ccc22b5a580e325c1f63c28cb712dd88efc2fb81c0c49c2ca47da065439",
		read:   noAtlassianRead,
	},
	{
		file: orgGo, name: "(*Organization).placeSeats",
		against: []string{renderOptionalGo, mcpServerTypesGo},
		decides: "a seat sits in its own unit and in every unit enclosing it, each by its key, the chain a grant to " +
			"a unit is matched against",
		digest: "5eb18739035ebf9838d2fc3009bd01d0ea02384fbcf296c1686da494e35f3bb7",
		read:   mcpAccessRead,
	},
	{
		file: orgGo, name: "(*Organization).inheritMCPEnv",
		against: []string{renderOptionalGo, configOptionalGo, toolServersMd},
		decides: "a unit's block for a server is laid under each of its direct agent members' own, which wins a key " +
			"as written",
		digest: "dacbba6d65ca753f5b914c2804aa7ca95f2a17a405fcce1e829b93957eba440c",
		read:   optionalKeysRead,
	},
	{
		file: sandboxGo, name: "sandboxMCP",
		against: []string{renderOptionalGo, configOptionalGo, renderOrgGo},
		decides: "an executor's box is given every server its seat's sandbox scopes and the seat is granted, shared " +
			"or not, with the seat's block for it, none turned off (on its entry or by a limit), none at an address " +
			"Crewlet would not dial, and none that holds a tool back from the agents or a tool the seat's limits " +
			"hold back, nor one signed in to with OAuth, a listing the render refuses on the Seat, and none the " +
			"running company reaches otherwise or no longer has (movedAway)",
		digest: "0bc5fada643c4a86e1eb61bbfcbbd5acf066f561dd8858714cea1f598a52a7a5",
		read:   boxLimitsRead,
	},
	{
		file: sandboxGo, name: "boxHolds",
		against: []string{renderOptionalGo, configOptionalGo, renderOrgGo},
		decides: "a server a seat's sandbox scopes is kept from its box, whatever its values resolve to, where it is " +
			"turned off (on its entry or by a limit), not granted to the seat, holds a tool back from the agents or " +
			"by the seat's limits, or is signed in to with OAuth",
		digest: "fa2c0180898e3d394b26ff0d5bf4fdc6c076ad29a684cf822214af5ff430b45b",
		read:   noAWSRead,
	},
	{
		file: orgLimitsGo, name: "(*Organization).resolveMCPLimits",
		against: []string{renderOptionalGo, unitTypesGo, seatTypesGo, toolServersMd},
		decides: "an agent seat is held to its own mcp_limits and to every enclosing unit's, outward to the top, " +
			"and a person's seat to none",
		digest: "a33b83de86828dca3e3ecff1be462831295c1a1d6ca623cd219b14e65b66b833",
		read:   mcpLimitsRead,
	},
	{
		file: orgLimitsGo, name: "narrowed",
		against: []string{renderOptionalGo, unitTypesGo, toolServersMd},
		decides: "the strictest limit wins: a server any block turns off is off for the seat, and a tool any block " +
			"names is held back",
		digest: "9030e6da81e0392999a793049c0b2d674598a72abe884ee166918159bcf12cee",
		read:   mcpLimitsRead,
	},
	{
		file: mcpLimitsGo, name: "(*Company).validateMCPLimits",
		against: []string{renderOrgGo, unitTypesGo, toolServersMd},
		decides: "a limit holding nothing back, turning a server on, or holding a tool at a level other than " +
			"approve or blocked is refused, and so is a sandbox listing of a server a tool of which the seat's " +
			"limits hold back",
		digest: "6939956ff21765bd9d625c4d043bf14348ca6a553ef512cf03a7cfdc9123149e",
		read:   mcpLimitsRead,
	},
	{
		file: mcpToolsGo, name: "MCPToolLevels",
		against: []string{mcpServerTypesGo, renderEnumsGo, toolServersMd},
		decides: "a tool of a server runs at allow, approve or blocked",
		digest:  "92c79f9ba3098ddc56ea61ffc87f3756a5574123492b1565352b087ab10349f0",
		read:    toolApprovalRead,
	},
	{
		file: mcpToolsGo, name: "MCPToolPolicy.validate",
		against: []string{mcpServerTypesGo, toolServersMd},
		decides: "a tool's level is keyed by a name that is not empty and holds no space and no control character",
		digest:  "4d58be618fca743acee5ba382a443ad46848a6b0275857b20023bd5b83a68f39",
		read:    mcpLimitsRead,
	},
	{
		file: mcpToolsGo, name: "MCPToolPolicy.AllowsEveryTool",
		against: []string{renderCompanyGo, renderOptionalGo},
		decides: "a server runs every tool at allow only when its default is allow and every level it sets is " +
			"allow, an unset default leaving each tool at the level its hints give it",
		digest: "62135469f009d5fd8ddf19e2dcd58cfa7cd2a5e1516452e41d1069f76aabd2cc",
		read:   toolApprovalRead,
	},
	{
		file: mcpToolsGo, name: "(*Company).validateBoxToolLevels",
		against: []string{renderOrgGo, toolServersMd},
		decides: "a sandbox listing of a server not every tool of which runs at allow is refused at the listing",
		digest:  "b52e95de3ac718e384e8e67f9658cf60ec177ec5b92bf7fcfc7623bcb2d935e1",
		read:    toolApprovalRead,
	},
	{
		file: mcpRiskGo, name: "StartingLevel",
		against: []string{mcpServerTypesGo, renderCompanyGo, toolServersMd},
		decides: "a tool nothing sets runs at allow when its hints read read-only, and at approve otherwise",
		digest:  "68e92649740c227c8c724238ca1ef8bda47377a816d629e98f8c1eefb2288479",
		read:    toolApprovalRead,
	},
	{
		file: mcpRiskGo, name: "RiskOf",
		against: []string{mcpServerTypesGo, toolServersMd},
		decides: "a tool reads as read-only only when it asserts so, and a tool whose hints say nothing as " +
			"destructive",
		digest: "c43d6964244fe179032a1557eb26272bd195d789336dce2b245fcd1861436d79",
		read:   toolApprovalRead,
	},
	{
		file: mcpNamesGo, name: "mcpServerName",
		against: []string{mcpServerTypesGo},
		decides: "a tool server's name is lowercase letters, digits and hyphens, starting and ending with a letter " +
			"or a digit",
		digest: "ba9e38f2e23fe0e81dba24db66dab87fc899b80a5d53afc0980e723e8afa6943",
		read:   entryRulesRead,
	},
	{
		file: mcpNamesGo, name: "MaxMCPServerName",
		against: []string{mcpServerTypesGo},
		decides: "a tool server's name is at most 32 characters",
		digest:  "46cb2d0fc055c6520bbeaba7c4076e98e0dab8cde92a8d5c0e7b8003ca355269",
		read:    entryRulesRead,
	},
	{
		file: mcpNamesGo, name: "(*MCPServer).validateToolPrefix",
		against: []string{mcpServerTypesGo},
		decides: "a tool prefix is letters, digits, _ and -, and leaves room for a name in the longest tool name " +
			"(its bound read from the engine by TestContractMCPServerEntryRulesAreTheEngines)",
		digest: "4cc7f7426386159a15e40feb1ff664cc5faed301be4d9af86c7728b51d569d46",
		read:   entryRulesRead,
	},
	{
		file: mcpNamesGo, name: "(*MCPServer).keyProblem",
		against: []string{renderOptionalGo, mcpServerTypesGo, unitTypesGo},
		decides: "an HTTP server's values are named as headers and a Stdio server's as variables, its own, a " +
			"seat's and a unit's alike",
		digest: "f6161deb6e4d11bb66e1d3da0e7c1f5ef4aa39ec4ebd8302478ac0f628caf7ac",
		read:   noGitHubRead,
	},
	{
		file: mcpNamesGo, name: "headerName",
		against: []string{mcpServerTypesGo, unitTypesGo},
		decides: "a header's name is RFC 9110's token, which the API holds every value's name to less the backtick",
		digest:  "2ddfda23f093e956c8a0c57846950be055869ebee6ebeef9a7a79ef8f851b574",
		read:    entryRulesRead,
	},
	{
		file: mcpNamesGo, name: "MCPAddressProblem",
		against: []string{mcpServerTypesGo},
		decides: "a tool server's url is https, or plain http to a host on no public network, with no user in it",
		digest:  "cb91ae707a84e6705d39ee5be609af0fcf3aaa4a4ba8aeda07f0b4cc9df4f071",
		read:    privateHostRead,
	},
	{
		file: privateHostGo, name: "PrivateHost",
		against: []string{mcpServerTypesGo},
		decides: "a host on no public network is an address httpx.Public does not route, a one-label name, " +
			"localhost, or a name under .localhost, .local, .home.arpa or .internal; the API accepts the loopback, " +
			"private, link-local and shared (RFC 6598) ones of those addresses and refuses the rest",
		digest: "7df79de1d23b5088db7a09bea5b3da24066e0e3e9fe579bbe988459c954db2de",
		read:   privateHostRead,
	},
	{
		file: "internal/unseen/unseen.go", name: "BreaksLine",
		against: []string{mcpServerTypesGo, "api/v1alpha1/email_types.go", seatTypesGo},
		decides: "a tool server's description, an email system's name and a seat's title are one line: no control " +
			"character, line separator or paragraph separator",
		digest: "704fd23ad94477720d581accd034b0ee28e28e35365c2f5ba424d52afcd0c8ae",
		read:   lineBreakRead,
	},
	{
		file: fileRulesGo, name: "(*Company).validateHeaderSpellings",
		against: []string{renderOptionalGo, toolServersMd},
		decides: "a seat's value for an http server under a header its unit's block writes in another case is " +
			"refused on every write, and a stdio server's keys are compared as written",
		digest: "5ee6ced04f6db8e78a19c3a5b0f983ad4588acfa061181f24ef401436e0e782f",
		read:   optionalKeysRead,
	},
	{
		file: fileRulesGo, name: "spelledUnlike",
		against: []string{renderOptionalGo},
		decides: "a seat's key is refused where its unit's block writes the same header under another spelling",
		digest:  "5727b98d86c5bf29f1799e6bfbbd9fdae77f5c7c78d6ffebfc9aeeb7604dc064",
		read:    optionalKeysRead,
	},
	{
		file: doctorGo, name: "(*Provider).CredentialEnvNames",
		against: append(slices.Clone(executorLogin), executorBox...),
		decides: "the variables that sign a harness in inside a box are its profile's for its env " +
			"((*Profile).CredentialEnvNames)",
		digest: "bffdf4f58ae5b7564d0ce7a0fbd3bb05ed7cb26f7aff2dcc8f9528ffcc53e75b",
		read:   digitaloceanRead,
	},
	{
		file: "internal/providers/llm/harness/harnessprofile/signin.go", name: "(*Profile).CredentialEnvNames",
		against: append(slices.Clone(executorLogin), executorBox...),
		decides: "the variables that sign a harness in inside a box: its token and key variables, the names its profile " +
			"signs it in by from env (sign_in_env: ClaudeCode's gateway token and cloud switches), those of a route " +
			"its env leaves on (sign_in_routes), and for an env sign-in harness the credential-named variables of its " +
			"env",
		digest: "f4ba731cc9e53d10d999351d85d04d55e8265da8506ddbf459b1a32bef97ef2e",
		read:   launchValuesRead,
	},
	{
		file: doctorGo, name: "(*Provider).SandboxCredentials",
		against: append(slices.Clone(executorLogin), executorBox...),
		decides: "a Direct box is seeded with its provider's login, its credential files, only where the provider " +
			"signs in with one: an APIKey or Env provider's box, and one handed a key, is seeded with none, as its " +
			"key or its env signs the run in",
		digest: "dc8db6274961434364726c08ce591b7fb73d2dc78bbebc02a21603107b34f084",
		read:   envSignInRead,
	},
	{
		file: doctorGo, name: "(*Provider).SandboxCredentialDocument",
		against: append(slices.Clone(executorLogin), executorBox...),
		decides: "a Direct box of an OpenCode provider is seeded with the document its export printed only where " +
			"the provider signs in with a login, as SandboxCredentials seeds credential files",
		digest: "43e00f3286f884c3623679e523446928c51068b5754f904cdd5c697bed69a689",
		read:   envSignInRead,
	},
	{
		file: "internal/providers/llm/harness/signin.go", name: "(*Provider).signsInWithKey",
		against: append(slices.Clone(executorLogin), executorBox...),
		decides: "an entry signs in with no login under auth mode api-key and env, whatever else it holds, which " +
			"SandboxCredentials and SandboxCredentialDocument seed its Direct box with none of",
		digest: "1ce030093a2da737623dc5ce2342eb217bba9996902258afd8d71c250737d63d",
		read:   envSignInRead,
	},
	{
		file: doctorGo, name: "SandboxEnvOf",
		against: append(append([]string{engineClassGo, multiTenancyMd}, executorLogin...), executorBox...),
		decides: "a provider's whole env follows an executor run into its box, with the sign-in its auth mode " +
			"sets, less what the mode removes, the isolation variables and blank values: a gateway's address and " +
			"bearer token, a cloud switch and its region reach every executor run; and the engine's zone, TZ, " +
			"reaches every run",
		digest: "e00c6450139d6d1ecebebd7136ae101e91f64f39c7d2b01d65214834fd3f7dc7",
		read:   machineLacksRead,
	},
	{
		file: doctorGo, name: "(*Provider).SandboxEnv",
		against: append(append([]string{engineClassGo, multiTenancyMd}, executorLogin...), executorBox...),
		decides: "an executor run's box is given what SandboxEnvOf makes of the provider's own env and sign-in",
		digest:  "f0cbfe5c936657009220cf66797f2893fb4006f7c746769781f9fbc65f9fd1f2",
		read:    machineLacksRead,
	},
	{
		file: agentRunGo, name: "(*agentLauncher).LaunchExecutor",
		against: append([]string{renderCompanyGo, configOptionalGo}, executorLogin...),
		decides: "every executor launch past the turn's fence is launch's, whose refusal is returned as it was " +
			"unless the seat moved meanwhile",
		digest: "1e37171a6a740ea0e499b0de145ebc64527ba2a8a557c18dab631bd67bb96480",
		read:   noSeatMemoryRead,
	},
	{
		file: agentRunGo, name: "(*agentLauncher).launch",
		against: append([]string{renderCompanyGo, configOptionalGo}, executorLogin...),
		decides: "a launch, on a node with a sandbox runtime, picks its member (member), places the run in the " +
			"member's cell (memberCell: its own run_in, else the catalogue's default), refuses a cell whose box " +
			"would reach none of its agent's tools (toolsOutOfReach: a direct box dials its node's own listener, " +
			"which every engine pod serves its own boxes), gives the box what is read once the launch's waits are over " +
			"(launchGiven), seeds the box with the picked member's login but where the seat's own sign-in stands in " +
			"place of it (agentSignIn.replacesLogin), records the providers.llm entry the run runs under, which a " +
			"carried session continues only under unless its harness resumes on its launch's route, hands its run the " +
			"verdict on a session it does not continue and, each read once the turn's previous job is over, the " +
			"seat's own harness memory as the executor log keeps it, Claude Code's index in the order of the project " +
			"the turn works on (none where the read fails), and the seat's trusts " +
			"in repositories' own config for the member's harness (unread where the read fails, so it loads none), " +
			"hands it the entry's workflows, and its auto_mode with the people whose words count there, and names a " +
			"Copilot run its repositories' GitHub mirrors (none for one " +
			"the seat may not read)",
		digest: "f32a757ad1ce393478d54199abe2c29dee217675b6e69070b98ad4c2d774d8be",
		read:   fleetAddressRead,
	},
	{
		file: boxReachGo, name: "(*Engine).toolsOutOfReach",
		against: append([]string{companyWorkloadGo}, bridgeVerdict...),
		decides: "a launch is refused where toolsOutOfReach says so of its cell, and beyond that only where the cell is a " +
			"container's that dials the fleet's own address, a cell the operator places no run in",
		digest: "98d236f8af944dd28299b78ca076082272106bd6e9c635f331286b75b0891140",
		read:   fleetAddressRead,
	},
	{
		file: boxReachGo, name: "toolsOutOfReach",
		against: append([]string{companyWorkloadGo}, bridgeVerdict...),
		decides: "a box reaches its seat's tools wherever its node serves the bridge's route and the bridge has an address " +
			"for it (Reaches), which for a cell on another machine is none of this host's loopback: so a direct box of " +
			"any engine pod does, at the pod's own listener, and a box pod at the Service its engine pod names",
		digest: "39bfeda4b0da99e1b9f692eaebeb35aec9b65c3f2aa49a4801b8abfb646b7caf",
		read:   fleetAddressRead,
	},
	{
		file: launchValuesGo, name: "(*Engine).launchGiven",
		against: append([]string{renderCompanyGo, configOptionalGo}, executorBox...),
		decides: "a run starts without a value of its environment that resolves to nothing, and without a credential " +
			"not issued within the read's one deadline, each logged, as is an integration credential withheld from a " +
			"name the harness signs in by, and signs in under its providers.llm entry as entryNow answers it, or, " +
			"where the seat's own sign-in resolves to nothing, turns the entry's cloud off or takes over the address " +
			"the model's key serves, to no model, and is handed the names the entry brings (entryVars); and once " +
			"its box runs, what an integration issued is read again, an unanswered one staying while it is good and " +
			"a withdrawn one going",
		digest: "20d821b67fda0bcfa45ddef7c687913ee161197d72db7f12564287d18c28bdd7",
		read:   boxGitRead,
	},
	{
		file: launchValuesGo, name: "entryNow",
		against: append([]string{renderCompanyGo, configOptionalGo}, executorBox...),
		decides: "a run signs in under its providers.llm entry as the running configuration has it once the launch " +
			"has waited, so a key changed meanwhile is the new one; an entry taken out, or changed to another " +
			"harness, sign-in or route, ends a turn's first launch before its box, and a resumed turn's goes on " +
			"under the entry its turn had",
		digest: "f3d1912f8c4fdd6a6fcc9437fc8dd4bc3c7dd5fd41174be98e4d298211bc9bda",
		read:   launchValuesRead,
	},
	{
		file: launchSignInGo, name: "agentSignInOf",
		against: append(slices.Clone(executorLogin), append([]string{seatTypesGo}, executorBox...)...),
		decides: "a seat signs its harness in itself by what it declares, whether or not it resolved: a run without " +
			"the value of its own sign-in, or of the address set beside it, is signed in to no model, and a sign-in " +
			"its optional_keys list that resolves to nothing counts as none unless the seat sets the address it is " +
			"for; a run whose seat only turns off the cloud its entry signs in on is signed in to no model either",
		digest: "11f94b7b8c8e72dae056d7c62ff897dc4c4498474a1958e70320e348e7e2f6aa",
		read:   launchValuesRead,
	},
	{
		file: signInRouteGo, name: "SignIns.Own",
		against: append(slices.Clone(executorLogin), append([]string{seatTypesGo}, executorBox...)...),
		decides: "a seat's own sign-ins are the variables its member's harness always signs in by, those of a cloud or " +
			"gateway that is switched on or whose address the seat sets (sign_in_routes), and, for a harness that " +
			"signs in by any credential-named variable, one its member sets too, never an address; keys a cloud's " +
			"tools read too count only beside that cloud's address, under the seat's own switch or in place of the " +
			"member's where the member does not skip signing, and a switch set to off only where the member has it on",
		digest: "0bc796a3c48498fe99b8373d15d4dc57c25ec3110ae73061f17ac901e094c791",
		read:   launchValuesRead,
	},
	{
		file: launchSignInGo, name: "agentSignIn.replaces",
		against: append(slices.Clone(executorLogin), append([]string{seatTypesGo}, executorBox...)...),
		decides: "a seat's own sign-in stands in place of every one of its member's on a harness of one vendor, but the " +
			"switch of a cloud the seat signs in to itself, and of the same name's and the same model provider's on " +
			"one of many (OpenCode, Hermes and Pi)",
		digest: "f0dd5abf58f1049ed1a3cc01bd960797a0b3f176d7489a3d32ec6e6a1fbfd426",
		read:   launchValuesRead,
	},
	{
		file: launchSignInGo, name: "agentSignIn.replacesLogin",
		against: append(slices.Clone(executorLogin), append([]string{seatTypesGo}, executorBox...)...),
		decides: "the login a seat's member keeps in files stays out of the seat's box where the seat signs in itself, " +
			"and on a harness of many model providers only where the seat sets that provider's address too",
		digest: "faf8cf183dc8a92b24634a8fbde92707630c668d3a10069e628eef84ed77833d",
		read:   launchValuesRead,
	},
	{
		file: launchSignInGo, name: "(*Engine).agentSignInNow",
		against: append([]string{renderCompanyGo, seatTypesGo}, executorBox...),
		decides: "a seat's own address or sign-in changed while its run waited to start ends a turn's first launch, " +
			"and a resumed turn's goes on with both as they are now, or with its provider's where the seat has none left",
		digest: "dedee80827497504054b65e58f83d754ddbc63b3c7583f1e2a8ad6c3fa95bbbe",
		read:   launchValuesRead,
	},
	{
		file: launchValuesGo, name: "(*Engine).launchValues",
		against: append([]string{renderCompanyGo, configOptionalGo}, executorBox...),
		decides: "a launch reads the names its own revision gives the run, each at the value it holds once the " +
			"launch's waits are over, and one the seat's running configuration no longer names resolves to nothing, " +
			"so what a Seat stops naming is withheld from a run still waiting to start, as is a tool server whose " +
			"url, command or stdio environment changed meanwhile",
		digest: "78d6cebd17ff75a81f32cfacd55d4fa51fc2116c2af2e5f60ead5e2e3a8ca307",
		read:   renewedLaunchRead,
	},
	{
		file: launchValuesGo, name: "(*Engine).launchMint",
		against: append([]string{renderCompanyGo, configOptionalGo}, executorBox...),
		decides: "each read of a launch's values issues the seat's integration credentials as the running " +
			"configuration has the seat, withdraws every name that configuration no longer gives it, and names each " +
			"tool server it changed meanwhile (movedServers)",
		digest: "30de89fa9aa2acf4f0393db0c646cb32e9ae90408e09d8a8b70ffca6fee9dd7e",
		read:   issuedBoxRead,
	},
	{
		file: "internal/sandbox/launch.go", name: "withTelemetry",
		against: runTelemetry,
		decides: "an executor launch whose runner's harness exports by it (exportsTelemetry) is given the run's " +
			"OTel environment, and every other launch none of it: an endpoint with a token signed for the run " +
			"under the receiver address its cell reaches: a direct box its own node's listener, on loopback, " +
			"where the node has one",
		digest: "4dd8d2dfa2a8a899bbbb788e8dcbce1b2210c84990a1408dbf29f03edba4882a",
		read:   sessionLoadsRead,
	},
	{
		file: otelGo, name: "BuildOtelReceiver",
		against: runTelemetry,
		decides: "a node builds the receiver with its own listener's loopback address only where it forwards to a " +
			"collector (OTEL_EXPORTER_OTLP_ENDPOINT), which the operator sets on every engine pod given the class's " +
			"collector, so every such pod hands a direct box its own listener, and with an address its boot read " +
			"for a box off its loopback where it was given one, which the operator gives no pod; with neither " +
			"address it builds none",
		digest: "c0fc2870b5b2ee0cf6243f08a42fe1675590b553a014fb342c798b1d3ba6622a",
		read:   oneModeRead,
	},
	{
		file: agentRunGo, name: "(*agentLauncher).member",
		against: []string{executorGo, headsGo, seatTypesGo, llmProviderTypes, harnessesMd},
		decides: "a launch runs on the first member of the seat's executor chain with an in-box runner that is not " +
			"sitting out its spent plan on the node, passing over every other harness silently, and when every runner " +
			"member is sitting out runs on none",
		digest: "2100370c0985bd16fb1de44843c45cb4cdd3cf8e8dda1c73f70ceed9bd7e3cd2",
		read:   llmFleetsRead,
	},
	{
		file: agentRunGo, name: "executorRunners",
		against: []string{executorGo, headsGo, seatTypesGo, llmProviderTypes, harnessesMd},
		decides: "the members a launch picks among are the executor chain's members, in order, whose harness has an " +
			"in-box runner (the built-in profiles' executor blocks, held by TestExecutorHarnessesFollowTheEngineSource), " +
			"and a chain with none launches nothing",
		digest: "1febff2d2c31e9eaacad9c32cd3d394f0dbb93ac096c122994fe94d01a59cf31",
		read:   llmFleetsRead,
	},
	{
		file: agentRunGo, name: "memberCell",
		against: []string{executorGo, renderCompanyGo, llmProviderTypes},
		decides: "the cell a launch places its run in, and the cell a relaunch target names, is the member's own " +
			"run_in, and with none the catalogue's default_run_in, which the render always writes direct and an " +
			"LLMProvider never overrides, as it names no run_in",
		digest: "1af1b40591da54cf7c6a4e709dab5dfdd06d82a2a95c1badfc52a411aa0de849",
		read:   sessionContinueRead,
	},
	{
		file: localGo, name: "NewLocal",
		against: directBox,
		decides: "a direct box is made under its box root (BoxRoot), made absolute, so the state_dir the render " +
			"writes puts every box on the pod's sandboxes volume",
		digest: "d0ffd68f08a5c833b2f89c7dc763c678416471e508b8c44592b80d2a9188203e",
		read:   machineLacksRead,
	},
	{
		file: kubeGo, name: "(*KubeBoxes).podOf",
		against: boxShape,
		decides: "every box pod, a question's too, is labelled app.kubernetes.io/managed-by=crewlet and " +
			"app.kubernetes.io/component=box, which the box pods policy requires and the sweep and withdrawal " +
			"select by, and carries the class's RuntimeClass, image (in its one container, with no port and no " +
			"readiness probe), node selector and tolerations, no finalizers, activeDeadlineSeconds of " +
			"maxRunSeconds, no node name, priority class or affinity, and automountServiceAccountToken false " +
			"under the default ServiceAccount",
		digest: "c7ac686e3e12d223aaeafbadf701e019de13dbe0bdf797d4dd4c91c01e427002",
		read:   questionPodRead,
	},
	{
		file: kubeGo, name: "(*KubeBoxes).pod",
		against: boxShape,
		decides: "an agent's box pod sleeps for maxRunSeconds with HOME=/home/user and a grace period of 10 " +
			"seconds, and has emptyDir volumes, with as its home volume, while the class keeps homes, the claim its " +
			"crewlet.ai/box-claim annotation names (and, where it took a kept home, a crewlet.ai/box-took " +
			"annotation naming the turn that left it) and a crewlet.ai/box-seat-epoch annotation naming the epoch " +
			"of its seat's lease, both of which the policy admits as any annotation, which is the shape the box " +
			"pods policy admits and nothing more",
		digest: "545610026826d9c1d2c7a454384e75ea6f5d0f670e99f9d1dd98b31e3f10fe34",
		read:   questionPodRead,
	},
	{
		file: kubeClosedGo, name: "(*KubeBoxes).closedPod",
		against: questionBox,
		decides: "the box pod of a question to Ask Crewlet is labelled crewlet.ai/box-for=question, by which its " +
			"NetworkPolicy closes it and the boxes' own leaves it out, waits for its one command with a grace " +
			"period of 1 second, and has emptyDir volumes in memory alone, no claim among them, within the " +
			"class's ceiling, which the box pods policy admits as any box pod",
		digest: "bd238fbd01e71f5e69f8694e53aa5eaada04266ad65befc865eb60b94705188c",
		read:   triedBoxRead,
	},
	{
		file: kubeGo, name: "(*KubeBoxes).start",
		against: boxStart,
		decides: "the engine creates a box's pod and no Secret, which the box engine role lets it make none of; " +
			"a home it keeps it claims before the pod, makes the pod the claim's one owner, neither " +
			"controller nor blocking, names the epoch of its seat's lease on a claim it takes and ends every other " +
			"pod on it before it runs anything there, tries the pod from inside before a run is in it, and on a " +
			"failed start disowns a taken claim its own pod owns or deletes a new one, which the box engine role's " +
			"pod, exec and claim rights " +
			"and the box pods policy's claim rules allow",
		digest: "e5c65cc6d98d22e6377173d9fc91273c2642dc4bfaf92c00679bcf292fbfbcfa",
		read:   triedBoxRead,
	},
	{
		file: kubeGo, name: "kubeBoxName",
		against: boxExec,
		decides: "every box pod is named box- and 12 lowercase hexadecimal digits, the one name the box pods " +
			"policy lets the engine exec into a pod by, and holds every pod that takes one to a box",
		digest: "b8f7a3f2cac3453eef0026c179a3933d03a40883c5a1cae11f3213844486d390",
		read:   boxExecRead,
	},
	{
		file: kubeGo, name: "kubeQuantities",
		against: boxDisk,
		decides: "a box pod's requests and limits name CPU and memory alone, so its ephemeral-storage request and " +
			"limit are the box disk policy's",
		digest: "a57444895d042d7696f614355fd50dfe1839fb1181023fc58a9b85c25b3d6797",
		read:   kubernetesExecRead,
	},
	{
		file: browserGo, name: "(*Company).validateBrowserSeats",
		against: browserSeat,
		decides: "a seat's sandbox.browser is refused where a box its executor can launch in is in neither the " +
			"container nor the kubernetes cell, as every box is outside box pods, or on an entry that denies the web",
		digest: "08ed0b5105b95214232ef71ba6c90d7f043c5f38506ca5ea66c9259c0b3e498e",
		read:   kubernetesBrowserRead,
	},
	{
		file: browserGo, name: "(*Company).chromiumSandboxRead",
		against: browserSeat,
		decides: "a kubernetes.chromium_sandbox is refused unless a seat with sandbox.browser launches in the " +
			"kubernetes cell, so the render writes it only beside a browser seat and a provider",
		digest: "39cd9e5793ba2c8f17c533bdfa5a6d88a2c2b66dff05693715a28882bbf7113f",
		read:   kubernetesBrowserRead,
	},
	{
		file: companyGo, name: "(*Company).executorSeats",
		against: browserSeat,
		decides: "a seat whose executor chain names a fleet with no member is no executor seat, so it launches no " +
			"box to read a chromium_sandbox, and the render writes the waiver beside no such seat alone",
		digest: "13a28ac7beaa87ee5938e7823e6fe5d4e9f5fbe225cdc4000e973c4e368fa1b9",
		read:   kubernetesBrowserRead,
	},
	{
		file: "internal/config/seatboxes.go", name: "(*Company).SeatBoxes",
		against: browserSeat,
		decides: "an executor seat launches a box in the cell of each entry of its chain that runs an executor, and " +
			"a chain with none is refused on its own, so a browser seat on providers or a staffed fleet reads its " +
			"cell's chromium_sandbox",
		digest: "86338835867e6422a7b5b0c6b5182f2fd496eb95398c6baa44ee440d7f4c77e0",
		read:   kubernetesBrowserRead,
	},
	{
		file: configSandboxGo, name: "(*SandboxProvider).ChromiumSandbox",
		against: browserSeat,
		decides: "Chromium's own sandbox is waived only where the cell's block writes chromium_sandbox exactly " +
			"waived, and required otherwise, so the render never writes required",
		digest: "882018fe7a9777da812291943880e2b6f9790900b8fc85941845e39a3cb86255",
		read:   kubernetesBrowserRead,
	},
	{
		file: localGo, name: "DefaultBoxRoot",
		against: directBox,
		decides: "with no state_dir a direct box would be made under CREWLET_SANDBOX_LOCAL_HOME, else the engine " +
			"user's ~/.crewlet/sandboxes, which on a seat pod is its scratch volume",
		digest: "b9396f0a8dd34eab0baa36e6332036133d1d850d27f3a91b7cf2567af87ec872",
		read:   executorRead,
	},
	{
		file: sandboxGo, name: "localOptions",
		against: directBox,
		decides: "the local backend is handed the catalogue's local.state_dir as written, for NewLocal to place its " +
			"boxes under, and the catalogue's host grace as its orphan reaper's cutoff",
		digest: "47e3581e33a231e1d7dfd788817635a82eb5cdadbeec43dd49755d3dd3713c67",
		read:   engineIDRead,
	},
	{
		file: localBoxGo, name: "(*directBox).childEnv",
		against: directBox,
		decides: "a direct box's processes are given the engine's environment through hostbox.Inherit alone, the " +
			"box's home, XDG and temporary directories, the run's environment, the engine's PATH once more for its " +
			"login shells and the box's id, so of the pod's environment only what PassthroughEnv names reaches a " +
			"Direct run",
		digest: "ef02eb9e4fa80488c54c671825191c0415a973ee64a7e9b9032f13263e51472c",
		read:   machineLacksRead,
	},
	{
		file: localGo, name: "(*Local).reattach",
		against: directRunEnds,
		decides: "a box whose directory is no longer on its node's host is gone (ErrBoxGone), as every box of a " +
			"pod replaced with its sandboxes emptyDir is, so its lost run's round is carried on in a fresh box, " +
			"and one whose directory is there is read back as it is, as every box of a pod whose engine's " +
			"container alone restarted is, so the round is carried on in it",
		digest: "4f65e07b6e17cf789ac3a4e0a8920186ffe30c3e76b2b654612fb144b0695c7e",
		read:   engineIDRead,
	},
	{
		file: "internal/sandbox/local_witness.go", name: "jobEnd",
		against: directRunEnds,
		decides: "a direct box's job that is not running was lost, not ended, once the engine process that last " +
			"saw it running is gone, as a restart of an engine pod's container takes it, so its round is " +
			"carried on rather than collected as its result",
		digest: "79b1d6c93cc645fb43b5b6afc40111f646e0e60e78fa6e043993ed2cd8b526fb",
		read:   executorFinalRead,
	},
	{
		file: "internal/sandbox/lost.go", name: "(*Coordinator).carryOnLost",
		against: directRunEnds,
		decides: "a job lost with its host is never collected as the run's result: what it spent is read off its " +
			"box where the box is left and its pod can read it, else it is what an earlier read of the job " +
			"found, or unknown where there was none, and the seat's turn resumes, with what this " +
			"returns, to carry its round on, in the kept box after its engine restarted — continuing the lost " +
			"job's own session there where Crewlet kept it — and in a fresh box where the box went with its pod " +
			"or its node, or is left on a pod that could not read the run's record off the coordination store " +
			"for the host grace (launch_node_store_silent), continuing there the newest session Crewlet saved " +
			"of a job as it worked or as its pod drained, where it saved one, else the session the " +
			"turn's conversation's last turn left where the turn has kept none of its own and its first launch " +
			"was handed one, and a fresh session otherwise; a job that a meet carried on while its run waits " +
			"for a person's answer carries nothing on, and the run waits for them again",
		digest: "9eae24c092672d21d6d6c84f0c6771e680421d35b9408c214a97c7e12726914a",
		read:   besideQuestionRead,
	},
	{
		file: "internal/sandbox/lost.go", name: "MaxRoundLosses",
		against: directRunEnds,
		decides: "a round is carried on after two losses at most, and the third ends the seat's turn",
		digest:  "3348ab90d8005a621166bb4d0023764e94f1de531aec0dc5476945797f382508",
		read:    executorFinalRead,
	},
	{
		file: "internal/sandbox/waiterhost.go", name: "(*Waiter).goneAfter",
		against: directRunEnds,
		decides: "a running job whose box is on the host of a node that has run no engine for the host grace " +
			"(host_grace_seconds) is recorded lost (launch_node_gone) once another node holds the agent's seat, " +
			"which carries its round on, and one whose node is back before that is not, nor one whose result was " +
			"read, which is kept and which its turn goes on with; a harness's own passes after a " +
			"turn that still run in such a box are recorded lost with it, and their end announced as for any " +
			"passes that end, as is one recorded before the node went that nobody has collected",
		digest: "499360b349b05928358782a0d65f03527943f5aad8dfccae7e9bdcff2ec18b98",
		read:   silentNodeRead,
	},
	{
		file: "internal/sandbox/pending.go", name: "Holding",
		against: parkedBoxes,
		decides: "a run holds its seat while it launches, runs or resumes, and not while it is parked on a " +
			"person's question, so the seat's next run gets a box of its own beside the parked run's",
		digest: "a06607cd7ae9b1818f9c00edbb72df7914713fe7334712b0d70c049256eb7137",
		read:   executorRead,
	},
	{
		file: localBoxGo, name: "(*directBox).Pause",
		against: parkedBoxes,
		decides: "a Direct box parked on a person's question keeps its processes, stopped, and so their memory, " +
			"until it resumes or the pause reaper reclaims it at its pause TTL",
		digest: "6c58339bbf4d0d0b30643d50402a5c8ca3cef73090a3a35bd0011f5e5cdafc94",
		read:   supervisedJobRead,
	},
	{
		file: localBoxGo, name: "TempRootEnv",
		against: boxWrites,
		decides: "a direct box's temporary directories are pointed into the box by these variables alone, and a " +
			"seat's Direct run is confined to nothing else, so a write that names /tmp or the engine's home " +
			"outright lands on the pod's scratch volume, and one under the data volume's path on a data pod's " +
			"data volume, not on the sandboxes volume",
		digest: "69bdff646457f3acb5c84fe10e4bbb7c54117265e34250ccbf2af2520a26a198",
		read:   runnerSeamRead,
	},
	{
		file: "internal/hostbox/hostbox.go", name: "PassthroughEnv",
		against: directBox,
		decides: "of the engine's environment a child is given PATH, the locale, TERM, TZ, the TLS trust and the " +
			"proxy variables alone",
		digest: "8d6d9651cbfe5473746bf48ae12b5348f0bf439c84b98c8302b300c1f86ec3a7",
		read:   executorRead,
	},
	{
		file: localGo, name: "BoxRoot",
		against: append([]string{topologyGo, adr0008Md}, directBox...),
		decides: "every box the engine makes on its host for a seat's run is made under the state_dir as written, " +
			"and only with none under DefaultBoxRoot",
		digest: "63f5a8ac99347ea69e69ca315d9199267b3433213b05f3a22e19f66b77f9e6b8",
		read:   executorFinalRead,
	},
	{
		file: profileFile, name: "IsCredentialName",
		against: credentialNames,
		decides: "a name says it holds a credential when one of its parts, cut at every character that is not a " +
			"letter or a digit and read without case, is one of credentialWords (which " +
			"TestCredentialNameFollowsTheEngineSource holds), and never one that NamesGitSetting knows",
		digest: "c80e1f9de2dad3857470c298f25653857e751f5609ae1cebba60d69505df7b94",
		read:   gitSettingNameRead,
	},
	{
		file: profileFile, name: "NamesGitSetting",
		against: credentialNames,
		decides: "GIT_CONFIG_KEY_ and a number holds the name of a git setting, so the rules over a harness's " +
			"sign-in count it as none (gitSettingExcluded)",
		digest: "de73fa6e9b47ad11e1cd0b4ff9a7dc28d3e72d47e68f1d9cc6d24cc026f5894e",
		read:   gitSettingNameRead,
	},
	{
		file: mcpbridgeGo, name: "Build",
		against: []string{executorGo, companyWorkloadGo},
		decides: "a node builds its tool bridge from the loopback address of its own listener, from a base its boot " +
			"read for a box off that loopback, from the fleet's own address, or from as many of them as it has, and " +
			"given none builds none, so a node the operator runs, given no such base, builds its bridge on loopback " +
			"for its direct boxes",
		digest: "ce4698967999841212449a1b028e40b979967470511862efe4c306e3fcd64ff8",
		read:   fleetAddressRead,
	},
	{
		file: listenersGo, name: "(*nodeListeners).boxHostURL",
		against: append([]string{companyWorkloadGo, seatPoolsGo, companyExposureGo}, bridgeVerdict...),
		decides: "every node that runs seats and binds a listener its boxes reach has a loopback address of its own " +
			"bridge and telemetry receiver: an ingress node at api.public where it binds one, and a node without " +
			"the role, a seat pod, at api.port where loopback reaches it, so no engine pod's direct boxes need an " +
			"address of the operator's, the operator gives no engine pod one, no engine pod's network policy " +
			"reaches the public route's proxies, and ExecutorOf states every seat's executor as running in a box " +
			"on the pod that holds it, in any pool, with no address",
		digest: "24f42453fc8d7c6a4366c1ff8feeb748dbffb20a389dbba35546a550afadbb0d",
		read:   executorFinalRead,
	},
	{
		file: listenersGo, name: "reachedOnLoopback",
		against: append([]string{companyWorkloadGo}, bridgeVerdict...),
		decides: "a listener bound on every interface, as a seat pod's api.port is, is one loopback reaches, so a " +
			"seat pod derives its own boxes' address",
		digest: "4a505982fd19d6c0aba6b35135e59f124cc70777a2b141b0e848d80cc042119c",
		read:   executorFinalRead,
	},
	{
		file: listenersGo, name: "loopbackURL",
		against: append([]string{companyWorkloadGo}, bridgeVerdict...),
		decides: "a listener bound on every interface, as a data pod's api.public and a seat pod's api.port are, is " +
			"dialled at 127.0.0.1 and its port over plain http, so an engine pod's direct boxes reach its bridge " +
			"with no address of the operator's, whether or not the Company has one",
		digest: "3858556fc7840e1e4d62f1a9b73a8888c265c299aa8c766886017d23db43dc0b",
		read:   executorRead,
	},
	{
		file: bridgeGo, name: "(*Bridge).Reaches",
		against: []string{companyWorkloadGo, executorGo},
		decides: "a box on its node's own host dials the node's own listener wherever the node has one, ahead of " +
			"any address the node was given for a box off its loopback, which the operator gives an engine pod only " +
			"for runs in pods of their own, and ahead of the fleet's own, which is what is left without either",
		digest: "7d8fe87ef3226786ce5db3516c683620364d818a9b10666e79c3ca18accdb8a2",
		read:   fleetAddressRead,
	},
	{
		file: seedGo, name: "decideFile",
		against: []string{configServingGo, bootstrapGo},
		decides: "a node whose store is scratch reads nothing of it at boot and starts on its seed alone, which the " +
			"operator never gives a seat pod, so a seat pod whose engine is not running starts on no revision and " +
			"needs no value kept for it",
		digest: "712f6a1328c920bade21f954015f268e8afead6cd200b75df7dc6215a085390e",
		read:   bootRevisionRead,
	},
	{
		file: storeGo, name: "OpenNode",
		against: []string{configServingGo, bootstrapGo},
		decides: "a scratch store's file is deleted before the node opens it, so a seat pod's emptyDir holds no " +
			"revision across a restart of its container",
		digest: "e6bccb9596966fc6cd3bba04a8622830b5be4173996ef0cf56dc034f86da3302",
		read:   bootRevisionRead,
	},
	{
		file: bootGo, name: "PublicListener",
		against: []string{bootstrapGo},
		decides: "a node without the ingress role never binds api.public, so a seat pod is given no api.public block",
		digest:  "83a3c86ffc1eed9410a71fd6d1298c907c1e444406e1dedf6170a7ab02128b8b",
		read:    fleetBridgeRead,
	},
	{
		file: oidcGo, name: "CheckIssuer",
		against: []string{engineClassGo},
		decides: "an issuer is an https URL with a host, at most 2048 characters of printable ASCII with no space, and " +
			"no query, fragment or user information, which spec.signIn.oidcIssuer's rules refuse before the engine would",
		digest: "9a05de1740576bdfda9414b86e182f1034056f14a88b732be4ee09e2745a496e",
		read:   issuerRead,
	},
	{
		file: oidcConfigGo, name: "IssuerSessionLifetimeCeiling",
		against: []string{engineClassGo, companyTypesGo},
		decides: "with an issuer a session lives at most a week, 604800 seconds, which the class's and the company's " +
			"session ceilings are held to",
		digest: "26b9259977c8fcc9331abe293f6e86edecc39f8872a0ec063312ae032017b885",
		read:   issuerRead,
	},
	{
		file: oidcConfigGo, name: "maxClientID",
		against: []string{companyTypesGo},
		decides: "a client id is at most 255 characters, spec.signIn.oidcClientID's MaxLength",
		digest:  "d6c144faf11c7016d65581874f18cfc11b9b0904069b23b3cad773e9a4cfa6ff",
		read:    issuerRead,
	},
	{
		file: oidcConfigGo, name: "visibleASCII",
		against: []string{companyTypesGo},
		decides: "a client id is printable ASCII with no space, spec.signIn.oidcClientID's pattern",
		digest:  "cc6d641a1ffc9203d9f972720ffe1efef8cc69b21b47fc05687cd6b3b47a1bde",
		read:    issuerRead,
	},
	{
		file: oidcConfigGo, name: "APIOIDC.validate",
		against: []string{bootstrapGo},
		decides: "an issuer needs api.external_url to be https and both its issuer and client id, which the render " +
			"refuses first (ErrIssuerSignInRefused) rather than start an engine that will not boot",
		digest: "6ab11dcd6ca98556ff023997f4a3c05f8692d31be116b4af290bfc0e1b8b720c",
		read:   issuerRead,
	},
	{
		file: apiConfigGo, name: "API.externalLoopback",
		against: signInPosture,
		decides: "a node is reached on loopback when the host of its api.external_url is localhost, case aside, or a " +
			"loopback IP, where an optional second factor limit needs no accept_insecure, and on no other address, where the node " +
			"refuses to start without it",
		digest: "fa3825b5e04b0790d1336150a10d421dfbfbbda3a21c962868a8c0795ff6134f",
		read:   signInRead,
	},
	{
		file: apiConfigGo, name: "API.ExternalBase",
		against: signInPosture,
		decides: "the address externalLoopback judges is api.external_url with its surrounding spaces and trailing " +
			"'/' removed",
		digest: "783e12fe587aeebcb7817c63074c01025e278b1885608e55a927740aed6f5d6b",
		read:   signInRead,
	},
	{
		file: normalizeGo, name: "(*Bootstrap).normalize",
		against: addressCopies,
		decides: "every string of a Tier A is judged and used with the white space around it removed, an " +
			"api.auth.allowed_origins entry included",
		digest: "a480dc172c0c2b1953dfb3b69f6c021eb00b0b9e2114cb93e76bf208055a8d82",
		read:   oneStoreRead,
	},
	{
		file: apiConfigGo, name: "(*API).validateExternalURL",
		against: addressCopies,
		decides: "api.external_url is judged with its surrounding spaces removed, by checkAddressLength, then by " +
			"checkExternalURL and then, as a browser's address, by checkBrowserHost",
		digest: "0297348be640c06f48d4bc648d44943a28f633af18f6bce0a179f52c6d24c0d8",
		read:   noE2BMergedRead,
	},
	{
		file: apiConfigGo, name: "(*APIPublic).validate",
		against: addressCopies,
		decides: "api.public.external_url is judged with its surrounding spaces removed by checkAddressLength and " +
			"checkExternalURL alone, since no browser compares an origin with it",
		digest: "7d51e52f3a2457a49e521de4535e297c45340c9fdfa5401a031014de76985e38",
		read:   noE2BMergedRead,
	},
	{
		file: apiConfigGo, name: "checkAddressLength",
		against: addressCopies,
		decides: "an external address is refused past MaxExternalURLLength characters as written, counted in " +
			"runes, before any other rule judges it",
		digest: "5cd92f54b5ab2d801fde12482b855c517237eb889187d41d806c8287ecca8302",
		read:   noE2BMergedRead,
	},
	{
		file: apiConfigGo, name: "MaxExternalURLLength",
		against: addressCopies,
		decides: "an external address is at most 2,048 characters, the maxLength the API holds dashboardBaseURL, " +
			"publicBaseURL and artifactsBaseURL to, and the bound the render holds an address it expands to",
		digest: "25c5bb30daa5b72995a3ba4ad756a25e4490ac31e90648d9a399b9bcad17e04b",
		read:   noE2BMergedRead,
	},
	{
		file: apiConfigGo, name: "checkExternalURL",
		against: addressCopies,
		decides: "an address a node is reached at starts with http:// or https:// in lower case, parses as a URL, " +
			"has a host, a port checkPort takes, and no query or fragment; a path is taken",
		digest: "60a7a52edb8851b986b55a57ccbe60e49652ac1669a357b4607c3a2d9fec9635",
		read:   addressShapeRead,
	},
	{
		file: integrationsGo, name: "hasHTTPScheme",
		against: addressCopies,
		decides: "the scheme checkExternalURL takes is http:// or https:// spelled in lower case",
		digest:  "a76612d926d38783c3ef5be235aa48a1f5dadd645271cc1ea44e70edb2b77130",
		read:    addressShapeRead,
	},
	{
		file: apiConfigGo, name: "checkPort",
		against: addressCopies,
		decides: "a URL's port, when it has one, is a number from 1 to 65535",
		digest:  "4dfe1cf753019e1c41f3e579509d5a5e790c28fa4bdc953170954e1e8aff4858",
		read:    addressShapeRead,
	},
	{
		file: apiConfigGo, name: "checkBrowserHost",
		against: addressCopies,
		decides: "a browser's address has a host in ASCII, holding no '%', and one whose last label is a number " +
			"(endsInNumber) only as an IPv4 address of four decimal octets",
		digest: "ab83e9286e1d46a7ec8a9fbde1ad32e031f1f1a408d1659425d5c3be39a81fca",
		read:   addressShapeRead,
	},
	{
		file: apiConfigGo, name: "endsInNumber",
		against: addressCopies,
		decides: "a host's last label, one trailing dot aside, is a number when it is all digits or 0x and hex " +
			"digits, in either case",
		digest: "9dac04214bdf618b1a3663e98c90e93c66ad5e8a52839b2c22a69da014ccb6c0",
		read:   addressShapeRead,
	},
	{
		file: apiConfigGo, name: "checkOrigin",
		against: addressCopies,
		decides: "an api.auth.allowed_origins entry, as written, is scheme://host[:port] and nothing more, on http " +
			"or https, with a port checkPort takes and a host checkBrowserHost takes",
		digest: "b1847a33a8f613437ac8c52830fe6abbf7840d4dd9f0ce79f0550b2c8702f8cc",
		read:   addressShapeRead,
	},
	{
		file: filesRecordGo, name: "agreeObjects",
		against: bootWindows,
		decides: "a start reads the fleet's record of where the company's files are, creates it where nobody has, and " +
			"reads it again where another's create came first",
		digest: "55ee01e32c7c29ec1fdc299b4d041eb3b68ee2ce982f116856dcd246863a92f1",
		read:   filesRecordRead,
	},
	{
		file: filesRecordGo, name: "recordTries",
		against: bootWindows,
		decides: "a number of tries bounds that, and no time",
		digest:  "31039060e35bfcfde2766e39408f41bb4fe16e68b1d76303490b8651f093ee7c",
		read:    filesRecordRead,
	},
	{
		file: filesRecordKVGo, name: "(*FleetStore).ObjectBackends",
		against: bootWindows,
		decides: "the record is read as its class reads its one entry (entryClass.read)",
		digest:  "d21f323f81c5dbcea26ec5e9bc4d261235bbd74bdb15569683dab9326471fd06",
		read:    filesRecordRead,
	},
	{
		file: filesRecordKVGo, name: "(*FleetStore).SetObjectBackends",
		against: bootWindows,
		decides: "a record that was never read is created, by its class's create of its one entry (entryClass.create)",
		digest:  "4cf6040d976a0327068ccd62b6acbac2c67fc67b3c594548e8512a487a782220",
		read:    filesRecordRead,
	},
	{
		file: recordClassGo, name: "entryClass.read",
		against: bootWindows,
		decides: "a class's entry is read from the stream's leader (getLatest)",
		digest:  "ee3fd95aef9055e95a20c35d84722c1908d40dc12f900584f6aedccef52d16f2",
		read:    filesRecordRead,
	},
	{
		file: recordClassGo, name: "entryClass.readBy",
		against: bootWindows,
		decides: "that is the one read of its key",
		digest:  "b1affb58974304f465267bed06d8ae070a8a03f6cc94f839437ae1dc0e349ca5",
		read:    filesRecordRead,
	},
	{
		file: recordClassGo, name: "entryClass.create",
		against: bootWindows,
		decides: "a class's entry is created by one create of its key ((*FleetStore).create), and one that is there " +
			"already is left to the caller",
		digest: "5e30f0d5d86ba862a136646a64bec257ce470b545144a0839599153d8d861608",
		read:   filesRecordRead,
	},
	{
		file: "internal/coord/objectbackends.go", name: "MaxObjectBackendBytes",
		against: bootWindows,
		decides: "the settings that say which object store it is take at most 5 KiB of the record",
		digest:  "31d9137e085adffa36815ad18237aa6b06859829966e480865d7014011687192",
		read:    filesRecordRead,
	},
	{
		file: positionsGo, name: "(*FleetStore).Floor",
		against: bootWindows,
		decides: "a domain's trim floor is one leader read of its key, at the client's 5 s default",
		digest:  "79f9a423b628af334930d4fcdb3357a6e95add4d241add38cec7bc1cc0107afd",
		read:    lateTrimRowRead,
	},
	{
		file: positionsGo, name: "(*FleetStore).ReadablePositions",
		against: bootWindows,
		decides: "the fleet's positions are one certified listing, which a row that can't be read doesn't end",
		digest:  "ab43463f8084863252448a4aef64167d9c2beb06c0c3ac85d0e6ca326393ee3e",
		read:    readableRowsRead,
	},
	{
		file: positionsGo, name: "(*FleetStore).eachPositionKey",
		against: bootWindows,
		decides: "a key class of the positions register is one filtered walk of the register, each of its entries " +
			"handed on with the instant the broker stored it, which the entry already carries",
		digest: "83df20cf60e4055f9128abff059d92044a3441b313244a9ee127c54e7205062a",
		read:   fleetSizesRead,
	},
	{
		file: fleetGo, name: "(*FleetStore).eachUnder",
		against: bootWindows,
		decides: "a filtered walk of a fleet bucket is one eachEntryUnder on the store's client",
		digest:  "24d6c44892f1ec779606075259970a7c3a60f278428c6486661c3fb1df98884f",
		read:    clockSkewRead,
	},
	{
		file: walkGo, name: "eachEntryUnder",
		against: bootWindows,
		decides: "a filtered walk of a fleet bucket is eachEntryUnderAny over its one filter",
		digest:  "6a0fdf42955864ac312b0bea96403c68e42a43dc14d57009597d6db3190cde8c",
		read:    leadersCopyRead,
	},
	{
		file: walkGo, name: "eachEntryUnderAny",
		against: bootWindows,
		decides: "a filtered walk addresses its reads by key without a request, then is one certified listing of the " +
			"keys' values",
		digest: "29086f841ce2c6b49e78816a51b282f030efbbefc9aa531fb758df3944245b0d",
		read:   leadersCopyRead,
	},
	{
		file: walkGo, name: "newLeaderReader",
		against: bootWindows,
		decides: "a bucket's leader reads are addressed by NewLeader for the bucket's stream, without a request, and " +
			"carry the key classes and the pace of a settled bucket, by which each read is timed (leaderFor)",
		digest: "62cc1c43d8ce2e21df470d2eff4c3489c206a9a56ad599b2ab113467e9ed5aa9",
		read:   provenKeyRead,
	},
	{
		file: walkGo, name: "(*leaderReader).leaderFor",
		against: bootWindows,
		decides: "a read of a key asks the bucket's leader as its key's class says (holding.of, timed), and one " +
			"whose reply its caller sized adds its arrival",
		digest: "14cf3f9e405c2eeb090d9e12c0834882d9bbaeb28f05a04eb0febb84035c2881",
		read:   provenKeyRead,
	},
	{
		file: walkGo, name: "(*leaderReader).timed",
		against: bootWindows,
		decides: "a read of a class read at the term adds nothing to the read term, which every key a boot reads " +
			"before /health answers 200 outside the coordination buckets' window is; a deciding class (a run's " +
			"value) adds its reply's crossing at the bucket's pace, none in process, and a carrying class (the " +
			"activation's body) its arrival",
		digest: "cd14403b6b2b8af826a6bf7817d7f8da1e9713448f7cf04a37ff4e54a10c0c94",
		read:   provenKeyRead,
	},
	{
		file: walkGo, name: "listUnder",
		against: bootWindows,
		decides: "a certified listing is one answer (answerUnder), over the keys' values or their headers alone, " +
			"handed on without another request",
		digest: "0b308ed38c78b8dc67a2a413c1e758e5ce8fa5b659f1f343e048ee6336a99c0a",
		read:   leadersCopyRead,
	},
	{
		file: walkGo, name: "answerUnder",
		against: bootWindows,
		decides: "a certified listing makes its passes by (*Leader).Passes, each on a key index of its own (indexUnder, " +
			"passUnder), and reads each key by itself where none came to its end; what a pass missed, or that read, " +
			"is one certify, after which no pass is made",
		digest: "f01955e013d81c17015f08c34bc4fe05f896a223467c1c9c933aceeb56a022c2",
		read:   onePassRead,
	},
	{
		file: jsapiCopyGo, name: "(*Leader).Passes",
		against: bootWindows,
		decides: "a reading with another way to read, as a listing of keys has, makes PassesMost passes at most and none " +
			"after them, nor after one in whose whole quiet no word of the leader came; only one with none goes on, " +
			"for as long as a read of the leader is asked",
		digest: "af87d44495d93033478bc2a0b4108cb5d28c4bf92cbfbc8ddfc4592b0db978ed",
		read:   onePassRead,
	},
	{
		file: jsapiCopyGo, name: "PassesMost",
		against: bootWindows,
		decides: "a certified listing makes at most three passes before it reads each key by itself",
		digest:  "3bde917ec745938bd0156133414c3a2084b18dbe10460370f61fbee870ebc715",
		read:    onePassRead,
	},
	{
		file: jsapiCopyGo, name: "(*Leader).asked",
		against: bootWindows,
		decides: "a read of a key is asked again for the client's DefaultTimeout where its caller set no deadline, and for " +
			"LookupBudget where it did",
		digest: "7ccc1e02cf959dc841910b044d76958ea622e087f86df3810f9bfda9fb00c073",
		read:   onePassRead,
	},
	{
		file: walkGo, name: "indexUnder",
		against: bootWindows,
		decides: "a pass's key index is one keysUnder, under the filter itself where there is one, else under every " +
			"key; the subject of the bucket's newest message is asked for beside it unless the listing is of every " +
			"key",
		digest: "790a0bc49501b859a907c55cdcc561702cc54ee04e104ab40eca81de8c6539d1",
		read:   onePassRead,
	},
	{
		file: leaderCopyGo, name: "settledBucket.passUnder",
		against: bootWindows,
		decides: "a pass over a bucket's keys is one Newest of its stream's leader, as passOf says",
		digest:  "10d22c06c70dcdbc5a1edd1d62e96c76a60c7e283a79b3664ba0a9bdce689aec",
		read:    provenKeyRead,
	},
	{
		file: leaderCopyGo, name: "settledBucket.passOf",
		against: bootWindows,
		decides: "a pass's consumer is waited for as long as its bucket's timing gives one its maker alone reads " +
			"(OwnTerm), and each word from it for the quiet of its keys (settledBucket.passQuiet); its copy always " +
			"shows that it reaches the index's last revision, by the bucket's newest message where that is read " +
			"along: in process, and across a link where that message's class is read at the term, as every class of " +
			"the positions is; over a larger one a heartbeat shows it",
		digest: "bd23929b8ccb800fbc7237305b2ce8e9cea7e303bd08eb9264427478b64c48c4",
		read:   olderBrokerRead,
	},
	{
		file: jsapiNewestGo, name: "(*Leader).Newest",
		against: bootWindows,
		decides: "a pass is one over, whose consumer delivers the stream's newest message beside the filters' where " +
			"they do not cover it",
		digest: "67e1639f6585026c5b06fd9b3bfbc53331e8ed5652ea4bf965f066de13d5753c",
		read:   leadersCopyRead,
	},
	{
		file: jsapiNewestGo, name: "(*Leader).over",
		against: bootWindows,
		decides: "a pass listens, has the leader make its consumer once ((*Leader).pass), and takes what that delivers " +
			"(deliveries), each next word of it by word; whatever cuts one of them short ends the pass, and no step is " +
			"made twice",
		digest: "3bf81a479855d1329b8b7a99534c90a056d9088bc5a6c306c7453a3bb27334b3",
		read:   onePassRead,
	},
	{
		file: jsapiNewestGo, name: "(*Leader).IndexAndNewest",
		against: bootWindows,
		decides: "the subject of a stream's newest message is asked for beside the index and waited for past it for " +
			"a passBeat at most",
		digest: "08992cceb0e8f5145ed64e09c97732a242a8f9004dcecdec8bd23751b26d5784",
		read:   leadersCopyRead,
	},
	{
		file: jsapiNewestGo, name: "passBeat",
		against: bootWindows,
		decides: "a pass's consumer that stands still says how far it has looked every 100 ms",
		digest:  "10e93df73ddb10e5341a22ede10b018bbe041ad058b2ab05f5550c7f98457f02",
		read:    leadersCopyRead,
	},
	{
		file: jsapiEveryGo, name: "openInbox",
		against: bootWindows,
		decides: "a pass listens on an inbox of its own, which asks the server nothing and waits for nothing",
		digest:  "872ef9f06c6ff8eca290aff5e675550cf236f827b0c8377436b2818fbba925de",
		read:    everyLogAtOnceRead,
	},
	{
		file: jsapiNewestGo, name: "(*Leader).pass",
		against: bootWindows,
		decides: "a pass's consumer is asked for once (API.makeConsumer) and waited for within the pass's Term",
		digest:  "1ef387343833723cb0f0e0c127af107c8b0bb1de64ecca99e0a982916359e673",
		read:    olderBrokerRead,
	},
	{
		file: jsapiNewestGo, name: "API.makeConsumer",
		against: bootWindows,
		decides: "a consumer is asked for in one request, which is not repeated, and waited for no longer than the context it " +
			"is handed lasts",
		digest: "7c1145dd6e7e393e97bc983a61c0fc83a38537c5c47e01a86d71dfd2c36c4781",
		read:   olderBrokerRead,
	},
	{
		file: jsapiNewestGo, name: "deliveries",
		against: bootWindows,
		decides: "a pass ends with the last message its consumer had pending as it was made, once one of them or a " +
			"heartbeat has shown that the copy reaches the index's last revision: so a pass over one row, which nothing " +
			"holds back, waits for two words at most, the row and the newest message or a heartbeat; one that looks for a " +
			"single message, as no listing does, ends with it",
		digest: "adbda9870c580f430669a814be0f00be8f8b33dce94ebbf8eb3d0205f4e3a6d9",
		read:   secondBeatRead,
	},
	{
		file: jsapiNewestGo, name: "word",
		against: bootWindows,
		decides: "the next word of a pass is waited for no longer than its Quiet in all; where that is longer than PassIdle, " +
			"as a listing of the positions' never is, the leader is asked for another word beside the wait, which can " +
			"only end it sooner",
		digest: "249fd72b24ea18156db18e5e912d90698e52efc5fd322ccad128b3c92792c260",
		read:   olderBrokerRead,
	},
	{
		file: jsapiNewestGo, name: "unlessSpoken",
		against: bootWindows,
		decides: "once the leader's word is here that nothing more is on its way, the next word of a consumer is waited for one " +
			"read term (ReadTerm) more; before, no longer than the context it is handed lasts, which for a pass is its " +
			"Quiet",
		digest: "f2f8c2402ed7503105664bb4bb072cd1ce73bcf1552673b9cb5d2db037e0e9d1",
		read:   olderBrokerRead,
	},
	{
		file: jsapiNewestGo, name: "beat",
		against: bootWindows,
		decides: "a heartbeat of a consumer that is not held back ends a pass or loses it, and one of a consumer " +
			"held back, which more than a mebibyte of deliveries is, has it go on",
		digest: "52ba2fd3b94274f540543c79f53f3787ec1bcc5a73e7bf8dded5b4a4be21ae3d",
		read:   leadersCopyRead,
	},
	{
		file: jsapiNewestGo, name: "waited",
		against: bootWindows,
		decides: "one wait of a pass ends at the bound it is handed, or sooner with its caller's context",
		digest:  "ba67ab7f2104bc6ff960c711f356c16a433b414342c0d55b405967fd68ca1535",
		read:    leadersCopyRead,
	},
	{
		file: jsapiCopyGo, name: "PassIdle",
		against: bootWindows,
		decides: "a pass whose consumer says nothing for 5 s, in process and over a class read at the term, is lost",
		digest:  "852114d5bd3877fe2d4fe66312f039b4ce7c2013b157b7807a99b9baaafcdb2d",
		read:    onePassRead,
	},
	{
		file: jsapiCopyGo, name: "PassQuiet",
		against: bootWindows,
		decides: "where a pass may deliver a message larger than the term covers, its quiet adds that message's crossing to " +
			"PassIdle, at the link's pace and at a route's own at the least",
		digest: "8d0cb52a3db916f710ceb8200d880d0449d14036c672c312aaf1a4fb576ee559",
		read:   onePassRead,
	},
	{
		file: backendsGo, name: "attachCoordination",
		against: bootWindows,
		decides: "the coordination buckets are opened with the configuration and the reach every node opens them " +
			"with (coordinationStoresOf), and each seat's fencing epoch floored above its sandbox runs' standing, " +
			"one listing of their headers alone, under one sequence ceiling of their own, which every write among " +
			"them ends by; the lease buckets' holds on the lease connection, gated on the data path; the fleet " +
			"buckets and every lease read on the coordination connection; and the clock that the leases' numbers " +
			"are made of, the fleet's once the heartbeat has measured it",
		digest: "ecd9d90f349668a4281a77f5829c7c7f00b451d48ebe91775d345ddde85dd4d5",
		read:   oneStoreRead,
	},
	{
		file: lastHolderGo, name: "releaseLastHolder",
		against: bootWindows,
		decides: "a start gives back what the node's last process still holds, where that one is gone for certain or " +
			"the broker is the node's own, before it takes a lease, and goes on where that fails",
		digest: "702e63f687330ef02fb2eb0ce8d2a2b7b2deeed14bb43ac7fc92c839ea3c7295",
		read:   oneStoreRead,
	},
	{
		file: lastHolderGo, name: "releaseHeldBy",
		against: bootWindows,
		decides: "the listing of those leases and the release of each are within lastHolderWait in all",
		digest:  "cae79ca76bf3b1c2e149a47c97e85757fb41dd982cdf524f5e2cfda15a1a5aa9",
		read:    oneStoreRead,
	},
	{
		file: lastHolderGo, name: "lastHolderWait",
		against: bootWindows,
		decides: "giving those leases back ends within 15 s",
		digest:  "9ce272889dcacf4e7efe16014e7df57bd409ecb739f9f1132775e7abcc81fc73",
		read:    oneStoreRead,
	},
	{
		file: leftConsumersGo, name: "clearLeftConsumers",
		against: bootWindows,
		decides: "a start looks for what the node's earlier processes left on the broker's streams, asking first who " +
			"holds the node's presence, within leftConsumersBound in all, waits for none of the removals, and goes on " +
			"where the look fails",
		digest: "b4be361281e1f5c86123a8f59738edcae9279be3586e747d10180569129e3e17",
		read:   leftConsumersRead,
	},
	{
		file: leftConsumersGo, name: "leftConsumersBound",
		against: bootWindows,
		decides: "that look ends within 5 s",
		digest:  "af190f4e4102bff9fe001bae0f6c1163010bef47e775c2bfec2036e06526951b",
		read:    leftConsumersRead,
	},
	{
		file: backendsGo, name: "clusteredStream",
		against: bootWindows,
		decides: "a node that is not a broker member, or one with a cluster, provisions coordination and objects " +
			"on the clustered budgets",
		digest: "be2b4afb51da5337abf7c792b01b2ad2ccdbf2ce42b7380ecfd3f9d79d3b03b7",
		read:   bootBoundsRead,
	},
	{
		file: backendsGo, name: "objectsReservation",
		against: bootWindows,
		decides: "sizing the nats bucket reads the broker's limit under LookupBudget, and carries on from a limit " +
			"made of the volume's free space past it",
		digest: "5d898cbebd6091f1c3b653fdf1785b5bb96004469d4426184dbc3e165a9db364",
		read:   filesLeftRead,
	},
	{
		file: "internal/engine/fleetkeys.go", name: "openKeys",
		against: bootWindows,
		decides: "a start reads the company's own keys, and in a new company makes the first, all of it under one " +
			"sequence ceiling (SequenceBudget)",
		digest: "1a0d1086d6d93a221faa1ad345d8e9bca44f0334dc1d41fdf56d950d05ab3ba7",
		read:   keysInUseRead,
	},
	{
		file: backendsGo, name: "openObjects",
		against: bootWindows,
		decides: "the object store is held to the fleet's record of where the company's files are on the boot's own " +
			"context, under no ceiling, then each store that this names is opened (whereabouts.Open)",
		digest: "fab0c45773af86e97530c03ef00637c0be4ccc0b40174013c6459a6bcb31fb2e",
		read:   filesToldRead,
	},
	{
		file: filesFollowedGo, name: "Open",
		against: bootWindows,
		decides: "a start waits for the store that new files go into under no ceiling of its own, and opens any other " +
			"beside it, under startWait",
		digest: "fcce512b7f76c9584bf83d9332e200fdaee77bbcf3fc1faf1aa76916319a36d3",
		read:   filesToldRead,
	},
	{
		file: filesFollowedGo, name: "startWait",
		against: bootWindows,
		decides: "that is ten seconds",
		digest:  "4db6a67c68c364e3d8ba9afb1e516509ce204680f68671f2463bf883ef35c809",
		read:    filesFollowedRead,
	},
	{
		file: backendsGo, name: "openObjectStore",
		against: bootWindows,
		decides: "a store is the nats bucket (openBrokerBucket), the S3 bucket of the node's own file (openBucket), or " +
			"one that every node is told of (openToldBucket)",
		digest: "b27ac119c12560ca7eeeca616f7a1f65aaa67553677f2bdba688a6a63cf6dee4",
		read:   keysInUseRead,
	},
	{
		file: backendsGo, name: "openBrokerBucket",
		against: bootWindows,
		decides: "the nats bucket is sized and opened under a sequence ceiling of its own",
		digest:  "ce494f15d71d5dc3217470c538d9247d0fa390713122a9e889337cf88a5149f0",
		read:    wholeCopiesRead,
	},
	{
		file: backendsGo, name: "openBucketOn",
		against: bootWindows,
		decides: "the nats bucket is opened once (natsobj.Open), on its caller's context",
		digest:  "40eab748e450ffd75db76975eb6d437ccecbaab4e2061df71a71a03c1ed97b05",
		read:    filesLeftRead,
	},
	{
		file: backendsGo, name: "openToldBucket",
		against: bootWindows,
		decides: "an S3 bucket that every node is told of is opened once its credentials are read (toldBucket)",
		digest:  "16feb373450d4dac40bdc3ca974ba530772c68f9db804ca349adc9e73e40bb20",
		read:    keysInUseRead,
	},
	{
		file: backendsGo, name: "toldBucket",
		against: bootWindows,
		decides: "they are read once (bucketKeys.read)",
		digest:  "3610dd14aa0cc7f4c433a3baabaa73f07005f952a6fd28c9e88f7b7cf67ec0c4",
		read:    keysInUseRead,
	},
	{
		file: filesRecordGo, name: "bucketKeys.read",
		against: bootWindows,
		decides: "both of them are read under one LookupBudget",
		digest:  "241d4f83a0feb55eee781196024bb908333f938d4c75ecf1addb43d5003a8dd3",
		read:    filesToldRead,
	},
	{
		file: backendsGo, name: "openBucket",
		against: bootWindows,
		decides: "an S3 bucket is opened once, which probes it (s3obj.Open), on its caller's context",
		digest:  "35ddadf3736488001a116ad207a80e26005a53fc1ca0adf2886f049119291f01",
		read:    filesToldRead,
	},
	{
		file: "internal/engine/core.go", name: "(*Engine).startCore",
		against: bootWindows,
		decides: "a data node starts its state logs, then makes the queue for harness memory of what they leave, " +
			"before it reports itself recovered",
		digest: "9df8a7f50410867584ba47b305beb57f714a209ce3d783b091d3a4f13c11da8a",
		read:   evictionPriceRead,
	},
	{
		file: backendsGo, name: "(*Engine).keepHarnessPending",
		against: bootWindows,
		decides: "a data node has the queue for harness memory kept once at its boot: one with no " +
			"room for it boots without, and a broker that does not answer fails the boot",
		digest: "8eb49a5da773bae6657edb82b4413cc14a6d377470540f9264681964c751b765",
		read:   oneModeRead,
	},
	{
		file: backendsGo, name: "roomForHarnessPending",
		against: bootWindows,
		decides: "the room a data pod's queue is held to is read off the broker in its own process, which asks nothing " +
			"of the network; the broker's limit is asked for, under LookupBudget, only of another broker",
		digest: "5201bccf859a9d34a53f5e5d1f274e07ee7ee4eb28c330de01e2e47514ebfa78",
		read:   harnessQueueRead,
	},
	{
		file: backendsGo, name: "harnessPendingReserved",
		against: bootWindows,
		decides: "what the queue reserves is one stream's ceiling, read as a log's is and beside theirs",
		digest:  "1aaa43a2f044b8f9fd9d7a55d7fb12f2b03cf24acecf680de7cab17a7fbb5077",
		read:    harnessQueueRead,
	},
	{
		file: harnessPendingGo, name: "(*FleetStore).KeepHarnessPending",
		against: bootWindows,
		decides: "keeping the queue is its bucket's lookup, one create where there is none and the room is there, and one " +
			"read of its facts",
		digest: "9b409c708800a0f7e1ed1a49057b78c55943f7f2f8bddd116e6939768b42ea11",
		read:   fleetSettingsRead,
	},
	{
		file: harnessPendingGo, name: "openPending",
		against: bootWindows,
		decides: "the queue's bucket is looked up once (LookupBucket), and never again once it was found",
		digest:  "99235185b4e91ba084297c0ecebd24528d26234645a6c76ac89506ab00fbac91",
		read:    harnessQueueRead,
	},
	{
		file: harnessPendingGo, name: "(*pendingBucket).create",
		against: bootWindows,
		decides: "the queue's bucket is created under the topology's Budget, and read back under ReadBack where the " +
			"create went unanswered; a broker with no room for it is an answer, never asked again",
		digest: "95e4f59cc2d0b897577e89a41f64fcd19f7f0554a1fb51edb2c46376815b96b6",
		read:   harnessQueueRead,
	},
	{
		file: "internal/coord/kv/kv.go", name: "readBucket",
		against: bootWindows,
		decides: "a bucket's facts are what its stream is set to, read back under ReadBack (SettledSettings), and which " +
			"stream of its name that is (ProofOf), which asks nothing",
		digest: "0e5b298f197aa6dbe29f465107ad738a59cdb65a3d7df13025765295322bd476",
		read:   provenKeyRead,
	},
	{
		file: "internal/engine/evicted.go", name: "(*stateLog).fleetGenerations",
		against: bootWindows,
		decides: "the join asks every log at once which generation it is on (fleetGenerationOf), so it waits as long as " +
			"the slowest one takes",
		digest: "13c38605a09e48b4441a575cd71a44c710c5365aff7bd6ff1bc725b1b03e68af",
		read:   everyLogAtOnceRead,
	},
	{
		file: "internal/engine/evicted.go", name: "(*stateLog).fleetGenerationOf",
		against: bootWindows,
		decides: "a log's generation is judged from the floors the join read, and the log itself read only where a row " +
			"or a floor stands past this node's rows, its stats once and whether it may go past each other node ahead, or " +
			"where a node's row can't be read or can't say where that node's rows are, or the log's trim floor is " +
			"damaged, its stats once and who opened its generations. A node whose row can't say that counts where it " +
			"last stood as well, by the row already read. A lone data node has no other but one now gone, and its own " +
			"row is ahead only of a database older than its broker's store",
		digest: "89cf482151275cb7ca37b0fd0be42237388174385beed21f8e4ca932cd17bdc1",
		read:   damagedOpenerRead,
	},
	{
		file: "internal/engine/fleetbroker.go", name: "(*Engine).serveFleetBroker",
		against: bootWindows,
		decides: "a broker member registers its fleet broker answerer, one flush",
		digest:  "2bab035ad40fa7b298446866d36e491e1397be11ef445059eeafeaba7534b596",
		read:    memoryGuardRead,
	},
	{
		file: "internal/engine/history.go", name: "(*Engine).armHistory",
		against: bootWindows,
		decides: "a data node registers its history answerer, one flush",
		digest:  "4c0ae21435e0b4a0bae8e5eca354546597d6e0c267be5d99678f3e766dc053c5",
		read:    everyNodeHistoryRead,
	},
	{
		file: "internal/engine/liverelay.go", name: "(*Engine).armLiveRelay",
		against: bootWindows,
		decides: "a data node registers its live relay, one flush",
		digest:  "b086e007ad3ec81f5b6f07658426edc55f5772a78e0eba1d99a63a29aa6ad870",
		read:    keptGuardRead,
	},
	{
		file: "internal/engine/liverelay.go", name: "(*liveRelay).serve",
		against: bootWindows,
		decides: "the live relay a data node arms (armLiveRelay) registers one subject, its node's own, through " +
			"the queue's Serve",
		digest: "a7f8770865d8dbe8fa7fe2ea421cd00bb5642d8614eb40297819c839563f61ce",
		read:   answerBudgetRead,
	},
	{
		file: "internal/engine/presence.go", name: "(*Engine).armPresence",
		against: bootWindows,
		decides: "every node registers its presence answerer, one flush, and its listener for who is using the " +
			"dashboard, one more",
		digest: "ca9e5be0640b21b69ab85534b75be2bb23b8d1016594917a0904933d9849f6e1",
		read:   peopleToldRead,
	},
	{
		file: "internal/engine/away.go", name: "(*Engine).answerForNode",
		against: bootWindows,
		decides: "a node answers for itself in two steps, one after the other: what the process before it owed, and " +
			"the orders it takes",
		digest: "57fe4d28a9ec19979e77ca535a8956d3dd8b1c4228f1a95056c19c469d4031f0",
		read:   keysRenewedRead,
	},
	{
		file: "internal/engine/away.go", name: "(*awayKept).takeOver",
		against: bootWindows,
		decides: "what the process before this one owed is one read, bounded at a third of the lease's term, and one that " +
			"fails is no reason not to start",
		digest: "00664b58f65d29bcd4a0f94f31c596fd7045be2333fdd0818156a95413268510",
		read:   nodeJudgedRead,
	},
	{
		file: "internal/seat/seat.go", name: "SeatLeaseTTL",
		against: bootWindows,
		decides: "a lease stands for 45 s where the document names no other term, and the render names none",
		digest:  "9768c5ec4cccf99d6952b6825afe2578a4106535a7d6a70bfd490c28490d1213",
		read:    answersForNodeRead,
	},
	{
		file: "internal/engine/fleetnodes.go", name: "(*Engine).serveNodeOrders",
		against: bootWindows,
		decides: "a node has its orders taken by one desk, on its queue, which also says what its settings file holds, " +
			"changes it and has a change stay, and says what goes on inside the node",
		digest: "1c5fabf9bc1520737b33f1b9c7dfeba843740f303f97df34db2a3e089436d1b7",
		read:   nodeLooksRead,
	},
	{
		file: "internal/engine/fleetnodes.go", name: "nodeOrderDesk.serve",
		against: bootWindows,
		decides: "a desk registers one subject for the orders its node takes, one flush",
		digest:  "b64b5c51998fb5e991d3eec59e297aa7ba28bfefbb415f2f0520de8e84db1db1",
		read:    failedOrdersRead,
	},
	{
		file: "internal/engine/remote.go", name: "(*Engine).serveEstate",
		against: bootWindows,
		decides: "a data node registers its estate service, and hands it a git half only where the node has the " +
			"gitlet role, which no pod the operator runs has",
		digest: "2d28c5a87f114566e3fabb0fa53612356d1d4bc63dcc0531f36506ac72074f9c",
		read:   memoryGuardRead,
	},
	{
		file: "internal/engine/remote.go", name: "(*Engine).takeCustody",
		against: bootWindows,
		decides: "a data node attaches its custody keeper to the custody group",
		digest:  "bf26445c8ed37c6bf4aee6c4805b6bac4410ecf8cb058477d09c99433a4cebc8",
		read:    bootBoundsRead,
	},
	{
		file: "internal/engine/secrets.go", name: "(*Engine).bootSecrets",
		against: bootWindows,
		decides: "a boot's read of the company's secrets has no bound: it asks a store that did not answer again " +
			"for as long as the boot lives, and fails only on a value under a key that the company lost",
		digest: "644d22c6100a82e3b7341c086dc4132855ab26bc7539cd0be0f7aad6ca7cd55b",
		read:   keysInUseRead,
	},
	{
		file: stateLogGo, name: "(*Engine).join",
		against: bootWindows,
		decides: "a node's join reads whether its rows can replay, and asks for a donor only when they cannot " +
			"and hold nothing a log lost, or may have lost where nothing tells how far they go, holding every offer " +
			"against the logs before the first transfer, and keeps its rows, asking nothing more, where no donor that " +
			"answered is shown to hold them. The usage days a snapshot lacks it keeps in its own file before it " +
			"installs that",
		digest: "7d83551cef1ff2668ebe81d12d4cdfa3ec169cad20652e7c6b9ff5b325d15bd4",
		read:   damagedRowRead,
	},
	{
		file: stateLogGo, name: "(*Engine).startStateLog",
		against: bootWindows,
		decides: "the state logs read their ceilings, are provisioned under one sequence ceiling, which the node's " +
			"record of the fields its build reads and, after them, one read of how far the node had read each log " +
			"share (120 s in a data pod), joined once the node's own database has said what it keeps of the others' " +
			"rows, and started under another, which ends no start over a consumer that has no leader",
		digest: "10f0440ad29a44b962ffc71d2a2347636c8cb8edee151fe2592c7d4943fd02e2",
		read:   lostMajorityRead,
	},
	{
		file: stateLogGo, name: "(*stateLog).provisionAll",
		against: bootWindows,
		decides: "every registered domain's log is provisioned in turn",
		digest:  "1cb3ef19075fc9b3537ad040be545f6e995da3862bf96d78855d0e697bd0bc34",
		read:    bootBoundsRead,
	},
	{
		file: stateLogGo, name: "(*stateLog).replayable",
		against: bootWindows,
		decides: "the join asks what its logs need (lacking), and only where one of them can't replay asks every log at " +
			"once what the node's rows hold that it lost (undecided)",
		digest: "db37dc213cf99ae0a91619e883afed808d555c61fabd63fcdc47543b97dd0d0c",
		read:   damagedRowRead,
	},
	{
		file: stateLogGo, name: "(*stateLog).lacking",
		against: bootWindows,
		decides: "what the logs need is read from the fleet's positions, going by those that read, from each log for a " +
			"readmission of another node whose row can't be read, from every log's trim floor at once, and from each log's " +
			"stats, by a member's word at a start whose log has no leader, and its floor, a damaged one as one that says " +
			"nothing, and what the trim removed are judged from that one read. Only of a log whose checkpoint can't be read " +
			"does it ask the stats once more, and twice for the newest record that the rows name (rowsOf)",
		digest: "2c869b6d55e4593e2b5da486b9593f6ce30828798a84627249a10b5e8e540d1f",
		read:   damagedRowRead,
	},
	{
		file: "internal/engine/adoptundecided.go", name: "askEveryLog",
		against: bootWindows,
		decides: "what a node's rows hold that the logs lost is asked of every log at once, and all of it inside " +
			"one budget, whatever one log is asked. Once one has settled it, the others are waited for five seconds in all",
		digest: "c43696860b54739de6a0cf5012708edc7d67c1dc88d1f6f55ee0714304237dbc",
		read:   ownReanchorRead,
	},
	{
		file: "internal/statelog/adopt.go", name: "WeighBudget",
		against: bootWindows,
		decides: "every log is asked about a node's rows, and about the offers it was made, inside 41 s",
		digest:  "1d1fd942f59a3d7c0d42d5cecba109390425eb88e615889d890230965c142320",
		read:    lateRowsRead,
	},
	{
		file: stateLogGo, name: "(*stateLog).start",
		against: bootWindows,
		decides: "a log's start reads its stats (AnyStats), hands the runner the stream its rows are on and, on the usage log, " +
			"the read of what the trim removed and the keeping of what the log lost. Only while the log has a leader it " +
			"attaches its consumer, judges whether the log lost what the node had read and verifies its checkpoint, each " +
			"ended as soon as a member says that the leader is gone; else it leaves the consumer to the applier's loop, " +
			"writes down in the node's own database what it couldn't read of that (asksUnheard), and the applier waits " +
			"for the heartbeat that judges both, which no start waits for. Of a log whose checkpoint can't be read it asks " +
			"and writes down neither",
		digest: "eef10f93759375c4f2d03c23830683b57eba5c9dc6ef822b95502d62aefb0c8b",
		read:   lostMajorityRead,
	},
	{
		file: stateLogGo, name: "(*stateLog).startLog",
		against: bootWindows,
		decides: "each log is started in turn, under the consumers' sequence ceiling",
		digest:  "501906b3addfef47df47b6da4a96209f955b9da2788e709d41f9d3c34a748efe",
		read:    bootBoundsRead,
	},
	{
		file: stateLogGo, name: "(*stateLog).readFloors",
		against: bootWindows,
		decides: "the join reads the trim floor of every registered domain in one read of them all",
		digest:  "1acf7c934f5bf9c9fd523ca54345b6ba7a4a37fdaaf7f1db5529f82f6b49299f",
		read:    gitletRead,
	},
	{
		file: stateLogGo, name: "readFloorsOf",
		against: bootWindows,
		decides: "the floors of the domains a read names are read all at once, each by its key",
		digest:  "7801568deb89f4c30dc12954adefd594b07127b236c4b0c599e195862b981d16",
		read:    gitletRead,
	},
	{
		file: ceilingsGo, name: "ceilingsFor",
		against: bootWindows,
		decides: "the logs' ceilings are sized from the volume's free space (sizeCeilings)",
		digest:  "d9c608a3477092c197dae9ce0776c77f773fa26aca82f0dc7942c8fab5b93015",
		read:    wholeCopiesRead,
	},
	{
		file: ceilingsGo, name: "sizeCeilings",
		against: bootWindows,
		decides: "the state logs' ceilings are read together, then the broker's limit once",
		digest:  "037f81b0d1c01ea2cf78abd4e2cb541966059178c7283922d463cdeb1638422a",
		read:    wholeCopiesRead,
	},
	{
		file: ceilingsGo, name: "readHeld",
		against: bootWindows,
		decides: "every log's ceiling is read concurrently, each under LookupBudget",
		digest:  "f55d995c036ee5fb4a72a67308b8e55fcc75889795a2af49de0d9358438db8b8",
		read:    bootBoundsRead,
	},
	{
		file: "internal/engine/steer.go", name: "(*Engine).armSteer",
		against: bootWindows,
		decides: "every node registers its steer answerer, one flush",
		digest:  "34db69352bc8adc9f9674878dad7db6d59b7000f5b2a14b5fbbb54e10cc846c4",
		read:    gitletRead,
	},
	{
		file: "internal/estate/server.go", name: "Serve",
		against: bootWindows,
		decides: "the estate service registers its lanes one after the other, each through the queue's Serve, " +
			"and the git lanes beside them only when it is handed a git half",
		digest: "89c0e43c7918586dcb84274f8a54dcbc550082d5c10ff35f535f772e0e9a5ba9",
		read:   memoryGuardRead,
	},
	{
		file: "internal/estate/wire.go", name: "lanes",
		against: bootWindows,
		decides: "every node that serves the estate registers two lanes, the shared one and the proposals'",
		digest:  "90f732344404e8d6f55ea3da000d0630598a0f724861fea1e46afa81220d5e38",
		read:    gitLaneRead,
	},
	{
		file: "internal/eventfan/fanwire.go", name: "Serve",
		against: bootWindows,
		decides: "the history answerer a data node arms (armHistory) registers one subject, through the queue's Serve",
		digest:  "d1af61bab31e3a5e84337f14c6cbb6571479ac44adc19b2f86809ad6ae111894",
		read:    answerBudgetRead,
	},
	{
		file: jsprovisionGo, name: "LookupBudget",
		against: bootWindows,
		decides: "a lookup of a stream or bucket, the broker's limit read, and every read asked again while nobody " +
			"answers it, a boot's read of a state log among them, are bounded at 30 s, beside the arrival a read " +
			"of a large message is given (Timing.Arriving), and, for a read whose timing follows a metered link " +
			"(Timing.Following), held past it while the link moves, by Beyond at most; no read the engine makes " +
			"follows a link, so each a boot window counts is counted at 30 s with no Beyond",
		digest: "fa87cb9b864068dc2bf52d7f9d17a79b008f788acbf791b1f3737e298adf9de0",
		read:   noSeatMemoryRead,
	},
	{
		file: jsprovisionGo, name: "Clustered.Timing",
		against: bootWindows,
		decides: "a topology's provisioning timing takes its budgets, its term for a consumer its maker alone reads " +
			"among them, and bounds a read at LookupBudget whatever the topology",
		digest: "2d7efdba7c4cc83efe8487ba0f80eba8ee85ff011cc5b1fecfee0f70d3b983a8",
		read:   ownConsumerRead,
	},
	{
		file: jsprovisionGo, name: "OwnTerm",
		against: bootWindows,
		decides: "a consumer its maker alone reads is waited for as long as a create on a lone member (AskTerm), and " +
			"a read's term on a clustered one",
		digest: "3320ab326bd43c0695d7a9574ceff5f80b15184d101704263be26b05067fd5b5",
		read:   leadersCopyRead,
	},
	{
		file: jsprovisionGo, name: "AskTerm",
		against: bootWindows,
		decides: "a create on a lone member is waited for as long as its whole budget (soloBudget)",
		digest:  "4832bc77be230af87e9dddc80805e6184343913aea8dc120dc4e4ca0b25da6a2",
		read:    leadersCopyRead,
	},
	{
		file: jsprovisionGo, name: "Timing.Arriving",
		against: bootWindows,
		decides: "a read whose reply takes an arrival is given that arrival beyond both its timing's read term and " +
			"its lookup ceiling",
		digest: "88d3d712601b3f6506316e8a4206483abb71efad7ae160047f039fd132b8344e",
		read:   arrivalRead,
	},
	{
		file: jsprovisionGo, name: "Timing.Crossing",
		against: bootWindows,
		decides: "a read whose reply is handled and crosses a link is given both beyond its timing's read term and its " +
			"lookup ceiling (Timing.Arriving), and asks the leader something behind its request only where there is " +
			"a crossing, so never on a member's own connection",
		digest: "f93301e35caf53dd606ab06ee55c9272ee9628c1e149ac6563143e1a6371f998",
		read:   lostAnswerRead,
	},
	{
		file: jsprovisionGo, name: "ReadBack",
		against: bootWindows,
		decides: "a create's read-back is bounded at 5 s",
		digest:  "0a5a56836bb851f95d3e62cf9eb7aadfe894766f2899274f59f46ee66daabe59",
		read:    bootBoundsRead,
	},
	{
		file: jsprovisionGo, name: "ReadTerm",
		against: bootWindows,
		decides: "a read of a stream's existence is given a second",
		digest:  "9b1814c736031af0d54ea98aad986deea84fdf3beb58a962ae0e4bf8bcf36ac9",
		read:    bootBoundsRead,
	},
	{
		file: jsprovisionGo, name: "clusterBudget",
		against: bootWindows,
		decides: "one clustered create is bounded at two minutes",
		digest:  "44ca09aac04b2b49fca3652db639bd8dad3c1203e22740bbaa2b6f5ed8f652a7",
		read:    bootBoundsRead,
	},
	{
		file: jsprovisionGo, name: "clusterSequenceBudget",
		against: bootWindows,
		decides: "a clustered bring-up of many creates is bounded at five minutes",
		digest:  "06979cf6f3c68a0eebdea814a96ac2cb8bfa9a09acfa49e70ad2eb3bec3f749e",
		read:    bootBoundsRead,
	},
	{
		file: jsprovisionGo, name: "soloBudget",
		against: bootWindows,
		decides: "one create on a lone member is bounded at 30 s",
		digest:  "714fc4a3fac977cf4ce24b797a61b4ed5ac4abdb6e7cceb1c357f57bfebbb360",
		read:    bootBoundsRead,
	},
	{
		file: jsprovisionGo, name: "soloSequenceBudget",
		against: bootWindows,
		decides: "a lone member's bring-up of many creates is bounded at two minutes",
		digest:  "b1ea5d569d918231b9f10db39bd61597d725f546f6a0880dbdc94285f8ad960d",
		read:    bootBoundsRead,
	},
	{
		file: "internal/objstore/backend.go", name: "MiBPace",
		against: bootWindows,
		decides: "a body is given 30 s a started mebibyte, and a write's request across a link 30 s a mebibyte " +
			"(Reach.pace, Sending)",
		digest: "5a7270aaad55629662d0fafb7703ad817c56817ff6984bb48b1e89842ec274e7",
		read:   writeCrossingRead,
	},
	{
		file: natsObjGo, name: "Open",
		against: bootWindows,
		decides: "the nats bucket is looked up, created, read back and bound, each under its own budget",
		digest:  "5e82172c360586410fb0be7742cdad7e99bd63ce699cd0568c1f3617490b1aa1",
		read:    filesLeftRead,
	},
	{
		file: "internal/objstore/s3obj/probe.go", name: "(*Backend).probe",
		against: bootWindows,
		decides: "the S3 probe makes a put, a delete, three presigned puts, a conditional delete and a cleanup " +
			"delete",
		digest: "3bf14aa09f242bfba27b58e9ce1fee363675aeb4694d01f8f005143a51665832",
		read:   objectBuffersRead,
	},
	{
		file: "internal/objstore/s3obj/s3obj.go", name: "callBudget",
		against: bootWindows,
		decides: "an S3 request is bounded at 30 s, plus MiBPace for a body",
		digest:  "84d7159868e348fb81b3350f140d50d338cf34adc68c7788c7dc5ffde6002f24",
		read:    bootBoundsRead,
	},
	{
		file: "internal/observe/custody.go", name: "(*Keeper).Start",
		against: bootWindows,
		decides: "the custody keeper reconciles what it holds, then attaches to its group",
		digest:  "1fa472fde8f947abeb6decd310f3ef13b878eb2fd283dc54e23e8a69b3f6ddb3",
		read:    bootBoundsRead,
	},
	{
		file: "internal/presence/hub.go", name: "(*Hub).Start",
		against: bootWindows,
		decides: "the presence answerer every node starts (armPresence) registers one subject, through the queue's " +
			"Serve, and runs its loops on goroutines the boot does not wait for",
		digest: "ac17cd3be72b09e76034e3d261e4fb64f92503582df2a445958c9b2425810e61",
		read:   tenLogsRead,
	},
	{
		file: "internal/presence/people.go", name: "(*People).Start",
		against: bootWindows,
		decides: "the listener every node starts for who is using the dashboard (armPresence) registers one subject, " +
			"through the queue's Listen, and tells the others what it knows on a goroutine the boot does not wait for",
		digest: "8bb7a9df41d63134a2264438914a9fb777174e55f0c72ee4b4c7f9549b3e7ecc",
		read:   peopleToldRead,
	},
	{
		file: "internal/queue/jetstream/attach.go", name: "(*Queue).attach",
		against: bootWindows,
		decides: "attaching a durable group looks up, creates and reads back its consumer, then looks it up and " +
			"reads it back again, and an agent's inbox its lane's consumer too",
		digest: "3be03006e0211b1948e6e30bba04233911e8640539bcb7af3f76d7fc56e62601",
		read:   lostDeliveryRead,
	},
	{
		file: "internal/queue/jetstream/broadcast.go", name: "(*Queue).Listen",
		against: bootWindows,
		decides: "registering what a node hears subscribes to its subject, then flushes the subscription once",
		digest:  "3b325c9248ea98ac74a6c8d4061de243e8b2ab5407440e9d4bd19a83f5494593",
		read:    failedOrdersRead,
	},
	{
		file: "internal/queue/jetstream/budget.go", name: "(*Queue).budget",
		against: bootWindows,
		decides: "a queue asks for the broker's limit once, with its own client and timing, on its caller's context " +
			"(storageAsked.budget)",
		digest: "3c13569b9858ca137ee1f97562d83f33aa3488bca2c3c0b849b7c5b80dfaffb1",
		read:   filesToldRead,
	},
	{
		file: "internal/queue/jetstream/budget.go", name: "storageAsked.budget",
		against: bootWindows,
		decides: "that is a read asked again while nobody answers it, held to the client's DefaultTimeout where its " +
			"caller set no deadline",
		digest: "393991708f4f0fddedded9afa962f4246b914f9cfef7b44290911a3e17c1b9a0",
		read:   filesToldRead,
	},
	{
		file: embeddedGo, name: "(*embeddedServer).awaitLeafReady",
		against: bootWindows,
		decides: "a leaf asks for the fleet's JetStream over its data link (the global account), through " +
			"awaitLinked",
		digest: "613134325df92e4eb09b3327612f282fb1d176e5295c4bc6e7151822c2e8d78f",
		read:   leaseAccountRead,
	},
	{
		file: embeddedGo, name: "(*embeddedServer).awaitLeaseLink",
		against: bootWindows,
		decides: "a leaf asks for the fleet's JetStream over its lease link (the lease account), through " +
			"awaitLinked",
		digest: "e9bc00fef757662c73e50c2aadfe3737d96ab75cb3fbe630254612d83c4c6ed4",
		read:   leaseConnectionRead,
	},
	{
		file: embeddedGo, name: "(*embeddedServer).awaitLinked",
		against: bootWindows,
		decides: "a leaf asks for the fleet's JetStream over its link in one account, through awaitAnswer",
		digest:  "fd8321f4098f50b05258e037d8d3109b4cf3153ad1dcf3556552422353dd4939",
		read:    linkOverAPIRead,
	},
	{
		file: embeddedGo, name: "(*embeddedServer).awaitAnswer",
		against: bootWindows,
		decides: "the fleet's JetStream is asked for until clusterReadyTimeout, the deadline checked only before " +
			"each ask",
		digest: "eac739c94a0dbd583cf7227672f52851fc0283412f16dd2698eb5ba07b32eaaf",
		read:   failedEngineRead,
	},
	{
		file: embeddedGo, name: "(*embeddedServer).connect",
		against: bootWindows,
		decides: "a connection to the node's own broker is a handshake bounded by listenTimeout, then held to the " +
			"contract",
		digest: "247c4eb6219c5ffe440e5b49f1be4fe36a30e7be98d6a4fca91973bb3103687f",
		read:   lostAnswerRead,
	},
	{
		file: embeddedGo, name: "awaitBoot",
		against: bootWindows,
		decides: "a member's listeners are waited for under listenTimeout once the broker has started, and a " +
			"leaf's pass at once",
		digest: "034f931f369cf60c59727138f592c3abb4a017386adf9250a8a8b7dbf13faba3",
		read:   bootBoundsRead,
	},
	{
		file: embeddedGo, name: "clusterReadyAsk",
		against: bootWindows,
		decides: "each ask of a leaf's readiness wait is a ReadTerm, begun before its deadline is checked again",
		digest:  "47d1f25a48ce5a2d0b6d22c23ed1fd2385abd80cc2738b213966e72e5e39038b",
		read:    bootBoundsRead,
	},
	{
		file: embeddedGo, name: "clusterReadyTimeout",
		against: bootWindows,
		decides: "a leaf waits 60 s for its link to a member and the fleet's JetStream to answer across it",
		digest:  "e113ad46469a3410dbdfb88eb60d1797073b03de61d9248f4ad4264bc23d45b2",
		read:    bootBoundsRead,
	},
	{
		file: embeddedGo, name: "listenTimeout",
		against: bootWindows,
		decides: "a connection to the node's own broker has 30 s for its handshake and 30 s for the flush that " +
			"reads max_payload, and a member's listeners 30 s to be ready",
		digest: "c86fc21135cf320e770660373a8825aeb93af3f01077e8041adc80e107d477a1",
		read:   bootBoundsRead,
	},
	{
		file: "internal/queue/jetstream/payload.go", name: "announcedMaxPayload",
		against: bootWindows,
		decides: "holding a connection to the contract flushes it once, under the connection's own timeout",
		digest:  "68b9138e708c957990f490b4e67734758eb6968950ac8198524ef08a39356b86",
		read:    bootBoundsRead,
	},
	{
		file: "internal/queue/jetstream/payload.go", name: "heldToTheContract",
		against: bootWindows,
		decides: "every connection to the node's own broker reads the broker's max_payload before it is used",
		digest:  "3763a4087ba9c572f2b5ce5296ad09c660bb52822269b9a1fa6bb54ab67fdab7",
		read:    bootBoundsRead,
	},
	{
		file: queueGo, name: "(*Queue).DialWatched",
		against: bootWindows,
		decides: "the coordination connection is a second connection to the node's own broker",
		digest:  "2f2801f816363be34f7e0e54a083e0ecce03a2c9a341de51f2d18f4eb7d84dd7",
		read:    bootBoundsRead,
	},
	{
		file: queueGo, name: "(*Queue).DialLeases",
		against: bootWindows,
		decides: "the lease connection is a third connection to the node's own broker, handed out on a leaf only " +
			"once its lease link answers (awaitLeaseLink), then probed and moved off a member that answers nothing",
		digest: "8717ade6d5d7e22193f925643da696174d9016a623e1456fd563dd360c6d4931",
		read:   leaseConnectionRead,
	},
	{
		file: queueGo, name: "(*Queue).ensureStreams",
		against: bootWindows,
		decides: "whether this node was removed is asked, what the whole fleet has set is read, and the engine's " +
			"streams are provisioned, under one sequence ceiling",
		digest: "3d3dbc0c269a4bf7888e1cba46384a45dfb919658cb96c832a296a9fda97cc7f",
		read:   nodeRemovalRead,
	},
	{
		file: queueGo, name: "Config.Clustered",
		against: bootWindows,
		decides: "a leaf, and a member with a cluster or a URL, provisions on the clustered budgets, and a lone " +
			"member on the solo ones",
		digest: "18ddd1c5ce31decde14d4b90b5447baff44efcc20777bd54b549bf225b4a1558",
		read:   bootBoundsRead,
	},
	{
		file: queueGo, name: "newQueueOn",
		against: bootWindows,
		decides: "the queue's boot connects, waits for a leaf's link and a member's cluster, then provisions the " +
			"streams, in that order, deciding without a request what stands between its connection and the " +
			"streams (linkOf)",
		digest: "05ce01d627d93ee4463fa94a0ae36e40e2e11bba531600975910d9524ba56c71",
		read:   leaseAccountRead,
	},
	{
		file: queueWriteGo, name: "linkOf",
		against: append(slices.Clone(bootWindows), meshGo),
		decides: "a member's own connection crosses nothing and stands on no leaf's link, so its logs read their " +
			"records from their leaders, given no crossing; only a leaf's own connection stands on a leaf's link, " +
			"and a leaf's and an external dial's connection is metered and has its link's one window, a " +
			"member's has neither",
		digest: "650d1e1590e793b20a7faef400cccefb2a8acba31f00538d340a2fadb32904ce",
		read:   oneWindowRead,
	},
	{
		file: queueGo, name: "(*Queue).provisioning",
		against: bootWindows,
		decides: "the queue's reads, a log's among them, are asked on its topology's provisioning timing, and hear of " +
			"its connection's drops",
		digest: "c1c1c5ffeb16fe5a318ce6e24fbf91cf75b3c348776e1d5826e69ffd2393bd74",
		read:   lostAnswerRead,
	},
	{
		file: scatterGo, name: "(*Queue).Serve",
		against: bootWindows,
		decides: "registering what a node answers on its queue is one answerClient.serve, on the queue's own connection",
		digest:  "ace27b9e70a2d5dd327c135ef6e19c4f00afc1836102fb4f496c562342040db5",
		read:    failedOrdersRead,
	},
	{
		file: scatterGo, name: "answerClient.serve",
		against: bootWindows,
		decides: "registering what a node answers subscribes to its subject, then flushes the subscription once",
		digest:  "d21ff0c9dda22970e84cfc04990bcfbbcbc4617dedb8f4fc11fb26f81ca51cdd",
		read:    failedOrdersRead,
	},
	{
		file: scatterGo, name: "flush",
		against: bootWindows,
		decides: "a flush waits for the broker's answer for at most flushBudget",
		digest:  "5ab30023f40b999c29fdb7d34440bb4e9423c9e88e9489608e748f677013d03a",
		read:    failedOrdersRead,
	},
	{
		file: scatterGo, name: "flushBudget",
		against: bootWindows,
		decides: "registering what a node answers flushes its subscription within 10 s",
		digest:  "d30349eb1ca8de06f83cefe4a40a5f7a04a530d0c795602242581534196ac1e6",
		read:    bootBoundsRead,
	},
	{
		file: "internal/statelog/apply.go", name: "(*Runner).VerifyCheckpoint",
		against: bootWindows,
		decides: "verifying a log's checkpoint reads the stream's info and one message",
		digest:  "c7f3f944d82fb6d6344d69c83a83051144c4b50264d8123a663292bff6b8aad9",
		read:    writeComparesRead,
	},
	{
		file: "internal/statelog/transfer.go", name: "OfferWindow",
		against: bootWindows,
		decides: "a node behind its logs waits 5 s for a donor's offer",
		digest:  "cc939f4812fb244a16ecd0c6a1d5104a92c132f0d7eb0c697d5bead6a2c427e3",
		read:    bootBoundsRead,
	},
	{
		file: "internal/nativelib/nativelib.go", name: "Lock",
		against: bootWindows,
		decides: "the native library's extraction lock is polled until its caller's bound, and only a process still " +
			"running holds it",
		digest: "d13ee394976c40e5ac6440d1a9f737a8fd62ebaa77f82cb4a8ab023b16fdfcc9",
		read:   nativeLibRead,
	},
	{
		file: "internal/store/turso.go", name: "tursoPrepareTimeout",
		against: bootWindows,
		decides: "the native library's extraction lock is waited for a minute, then the store carries on without " +
			"it",
		digest: "642997e5d66a77954f7a4dcc1a90d12572440f35fa5e750cd2fb0283c01c5807",
		read:   bootBoundsRead,
	},
	{
		file: walkGo, name: "certify",
		against: bootWindows,
		decides: "a certified listing reads by itself every key its index names that its pass did not deliver, and every key " +
			"where no pass came to its end ((*leaderReader).each), and asks nothing after that: one that then holds " +
			"nothing is gone",
		digest: "726f478847454752a0a6412c35dcefc8b119a463401eec80dea579dc9c4465d7",
		read:   provenKeyRead,
	},
	{
		file: walkGo, name: "(*leaderReader).each",
		against: bootWindows,
		decides: "the keys a listing reads by themselves are read side by side (atOnce), and one after another where " +
			"a read's reply is given a crossing of its own, which none is in process",
		digest: "63161985482eda3c7b4b9960b336b7425c6c1c66cd400a77af5cb07c3133dc7c",
		read:   ledgerAtOnceRead,
	},
	{
		file: walkGo, name: "atOnce",
		against: bootWindows,
		decides: "each of the keys read side by side is one read of its own ((*leaderReader).proven), and the first that " +
			"fails ends them all",
		digest: "f77313272a900562eab7fa7894b78543639d0596acc5f889b8f11f4b9f09b13b",
		read:   ledgerAtOnceRead,
	},
	{
		file: fleetGo, name: "(*FleetStore).get",
		against: bootWindows,
		decides: "the fleet store's read of one key is one getLatest on the store's client",
		digest:  "6b976d59a8c3cb725e30ff4cd913f2fe317c36a912e0ba804d73f8ef979d1a41",
		read:    clockSkewRead,
	},
	{
		file: walkGo, name: "getLatest",
		against: bootWindows,
		decides: "a read of one key addresses its leader reads without a request, then is one read of the key's live " +
			"value (live)",
		digest: "6e289db52cad44133ae891fd3ab23152bf91e349c8cf700ccc84cc12c3061d39",
		read:   clockSkewRead,
	},
	{
		file: walkGo, name: "(*leaderReader).live",
		against: bootWindows,
		decides: "a key's live value is one read of its newest message (last)",
		digest:  "49c30248ccfd5bdbf1fac4931841df6886e4526e165ada4155bde1d16bd0c567",
		read:    clockSkewRead,
	},
	{
		file: walkGo, name: "(*leaderReader).last",
		against: bootWindows,
		decides: "a key's newest message is one (*leaderReader).proven",
		digest:  "fcd776a2a5e5237c2511f0219ff65353a45a681a8447ae6ddacc6acd5ca76740",
		read:    provenKeyRead,
	},
	{
		file: walkGo, name: "(*leaderReader).anew",
		against: bootWindows,
		decides: "a create's first read of its key is one (*leaderReader).proven, which asks where the stream ends anew",
		digest:  "18ade294ea88288163a877be7b611d30e547519f3ca1bb445f48c8df96af92f0",
		read:    provenKeyRead,
	},
	{
		file: walkGo, name: "(*leaderReader).proven",
		against: bootWindows,
		decides: "a key's newest message is one (*Leader).Proven, asked of the leader that its key's class is timed by " +
			"(leaderFor), with a pass's terms inside that read's bound",
		digest: "aa2fa810d2bc1886b9e118a27883fff59162edfb7623b2513f2a8b3afff1e650",
		read:   onePassRead,
	},
	{
		file: walkGo, name: "keysUnder",
		against: bootWindows,
		decides: "a pass's key index is one listing of the bucket's subjects from its leader, with the newest " +
			"message's subject ((*Leader).IndexAndNewest) or without it ((*Leader).Index)",
		digest: "a8a3fd0571f3dc8cc4816689e909dd2db544bba5d954ab4af9337bc772562281",
		read:   leadersCopyRead,
	},
	{
		file: jsapiLeaderGo, name: "(*Leader).get",
		against: bootWindows,
		decides: "a leader read is asked through read on the read timing given its reader's arrival (timed), and its " +
			"bound and that arrival, so one on a context with no deadline is held to the client's DefaultTimeout " +
			"beside the arrival, none for a reader of small messages",
		digest: "bb593eaf08d176d39368a5579068a35ae687b840b6a3d164760c3e323ea09932",
		read:   decodedOnceRead,
	},
	{
		file: jsapiLeaderGo, name: "(*Leader).Read",
		against: bootWindows,
		decides: "a read whose caller times it, a log's record among them, is asked through read on that timing, " +
			"with its Lookup as the bound, which a boot's read waits out, its context having no deadline",
		digest: "d5f106dbc859f740f8c4901d4bc8183065aba6a1cd27a1375f7dee6037c121a2",
		read:   decodedOnceRead,
	},
	{
		file: jsapiLeaderGo, name: "(*Leader).read",
		against: bootWindows,
		decides: "a leader read is asked through ask on the timing and with the bound it is handed, and again inside " +
			"that bound while nobody answers",
		digest: "9abd87541ec53083ffc724f4ecefa162b89c6c410109f8f82e225ae7d81408cb",
		read:   everyLogAtOnceRead,
	},
	{
		file: jsapiProvenGo, name: "(*Leader).Proven",
		against: bootWindows,
		decides: "a read of a key is held to one bound for all it asks (the leader for the message and for where the stream " +
			"ends, up to four members for a newer one, a pass beside them, and all of it again after a pause): the " +
			"client's DefaultTimeout beside its reader's arrival where its caller set no deadline, and where it did " +
			"LookupBudget at most, inside that deadline",
		digest: "f55cafbaa92f6d3bb9cb98bbf8c8cbb9c419bc39ce3fcec116f81ab2dac8b9ce",
		read:   onePassRead,
	},
	{
		file: jsapiLeaderGo, name: "NewLeader",
		against: bootWindows,
		decides: "a leader reader's bound is its client's own DefaultTimeout, and it carries no arrival, so its term is " +
			"the read term and its ceiling the lookup ceiling",
		digest: "1e60c04745191af222c45ebb2f077af247d2c4f2dc59d954467d405502a09219",
		read:   provenKeyRead,
	},
	{
		file: jsapiLeaderGo, name: "(*Leader).arrival",
		against: bootWindows,
		decides: "a leader reader's arrival is its handling and its crossing, none for a reader of small messages",
		digest:  "e00b106b36c326748328dd8b1c846fdd9908ba980729ec11dce3275fff7e7214",
		read:    lostAnswerRead,
	},
	{
		file: jsapiLeaderGo, name: "(*Leader).Timed",
		against: bootWindows,
		decides: "a read of one message that its caller asks itself, a log's of its record, is given that message's " +
			"handling and its crossing at the connection's pace: on a member's own connection, which linkOf gives " +
			"no pace, its handling alone",
		digest: "8459c9da781ce92eb91a5170148d4d9f22d982c108a8eff95469a4520a921951",
		read:   lostAnswerRead,
	},
	{
		file: jsapiLeaderGo, name: "(*Leader).timed",
		against: bootWindows,
		decides: "a leader read's timing is grown by its reply's handling and crossing (Timing.Crossing)",
		digest:  "97d2f99bd80e6c21b0116e95a2b6f5afa054d0d304dc491de1026984f7b1f7e1",
		read:    lostAnswerRead,
	},
	{
		file: jsapiLeaderGo, name: "Arrival",
		against: bootWindows,
		decides: "a reply's arrival is its handling, on every connection, and its crossing of a link at the link's " +
			"pace",
		digest: "f7ce02ad56a6c9671ccef0fbc22a5aa649119b106b151801ff5356c73bce0ca7",
		read:   arrivalRead,
	},
	{
		file: jsapiLeaderGo, name: "Handling",
		against: bootWindows,
		decides: "a reply's handling is its bytes at HandlingPace",
		digest:  "68ae8f5e2ab5f72e9a6f2ab930f28c0c04259a1a2691ef7445d4a1114b73d5b2",
		read:    arrivalRead,
	},
	{
		file: jsapiLeaderGo, name: "HandlingPace",
		against: bootWindows,
		decides: "a mebibyte of a leader's reply is given a second to be built, carried in process and decoded",
		digest:  "6fa59f10ee2826b58ccb0240f983d5a1f9ff0199a478e79eaf2f4087dd290325",
		read:    arrivalRead,
	},
	{
		file: jsapiLeaderGo, name: "Crossing",
		against: bootWindows,
		decides: "a reply's crossing is its bytes at the link's pace, none at no pace, a member's own connection's",
		digest:  "dac03934c3690605571de540e0715d0ffea9dd6ba72e84ec83caebbfd45d7245",
		read:    arrivalRead,
	},
	{
		file: jsapiLeaderGo, name: "ReplyBytes",
		against: bootWindows,
		decides: "a message read's reply is the message base64-encoded beside replyOverhead",
		digest:  "33430f62d42ed2a4a6dd961c54b119d878bfdaa8dc0c45aa7348577aa3a33dff",
		read:    arrivalRead,
	},
	{
		file: jsapiLeaderGo, name: "replyOverhead",
		against: bootWindows,
		decides: "a message read's reply carries a kibibyte beside the message",
		digest:  "87487139113b548973ae1e2134174b39bd9de2ffabf9bfe0ecdf2a42ce0346c2",
		read:    arrivalRead,
	},
	{
		file: jsapiListingGo, name: "ask",
		against: bootWindows,
		decides: "a leader request is asked through askWith on the timing it is handed, its term and its ceiling, with " +
			"the bound it is handed",
		digest: "2b441779b2df886e7b3bafa67864288f233c330bc96ff6a69cf34a38a6530f52",
		read:   everyLogAtOnceRead,
	},
	{
		file: jsapiListingGo, name: "askTimed",
		against: bootWindows,
		decides: "a leader request is asked through askWith at the term it is handed and the lookup ceiling, with " +
			"the bound it is handed",
		digest: "a2628dbf5e58a2c814aca6bfdb20509abb6107048c18952d321a1cf1cb63bfa2",
		read:   ownCopyRead,
	},
	{
		file: jsapiListingGo, name: "askWith",
		against: bootWindows,
		decides: "a leader request is asked again at its timing's term while nobody answers it or its reply, as it is " +
			"read, says that the group has no leader, and once its connection was made anew, held to the bound it is handed " +
			"where its caller set no deadline, and to its timing's ceiling (ReadBoundedWith). One refused for want of a " +
			"leader is put where every member's answer comes back as well (heard), inside the same bounds",
		digest: "f79ceac0d7cd0d09f03a9bc69fdbb49a819756c3e227161d02e4378ec7713734",
		read:   everyLogAtOnceRead,
	},
	{
		file: jsapiEveryGo, name: "heard",
		against: bootWindows,
		decides: "a leader request that a member refuses for want of a leader is put once more, where every member's " +
			"answer comes back, and waited for no longer than the context it was asked on lasts",
		digest: "406125dab7b8ae1be8ed0d6f714fb96be9c80666e76d534c9c2727e1d645d212",
		read:   everyLogAtOnceRead,
	},
	{
		file: jsapiListingGo, name: "(*Leader).Info",
		against: bootWindows,
		decides: "a stream's info is one leader request at the read term (askTimed), so it ends by its caller's deadline " +
			"and the lookup ceiling; the answer of a leader out of touch with its group is asked past inside them",
		digest: "8c32a00336fc7042dfdf7def6f16d01149c8c59d86638166282339ee78bc14cc",
		read:   heardLeaderRead,
	},
	{
		file: jsapiListingGo, name: "LookupStreamWith",
		against: bootWindows,
		decides: "a stream's info asked for without a reader of it is one lookup of its leader, which is addressed without a request",
		digest:  "8cd9a88a0609de2dafc0369459e4ae0ee1cf396c34de1581066b0cb702db2c05",
		read:    olderBrokerRead,
	},
	{
		file: jsapiListingGo, name: "(*Leader).lookup",
		against: bootWindows,
		decides: "a stream's info is a read through ReadWith, bounded by the timing's Lookup",
		digest:  "2ef3c69126ab4af32d776ee14604f641ba8b36613c17839f091817b3630aad96",
		read:    olderBrokerRead,
	},
	{
		file: jsapiListingGo, name: "page",
		against: bootWindows,
		decides: "a page of a listing is one leader request, asked as askTimed asks it, with the term and the " +
			"bound it is handed",
		digest: "d253a2441b4eb3f31ae433945d70f5a5079671dd8dd4be1fbd3dfd88c5a98579",
		read:   ownCopyRead,
	},
	{
		file: jsapiListingGo, name: "sorted",
		against: bootWindows,
		decides: "a listing asks no page past the first that reaches the end of its list, so a short list is one page",
		digest:  "13c9c190383fc71842f410477aacaee4a66d630cd215fbc0b9a7441f62f09286",
		read:    hedgeCeilingRead,
	},
	{
		file: jsapiListingGo, name: "(*Leader).Index",
		against: bootWindows,
		decides: "a listing of a stream's subjects asks its leader a page at a time (subjectsPage), and where the stream ends " +
			"and when it was made are read off the first page, which asks nothing more",
		digest: "a9b4190654b490fcadcf880ac80469536cbc210cd64cb64ca420d8bf52336c80",
		read:   onePassRead,
	},
	{
		file: jsapiListingGo, name: "(*Leader).subjectsPage",
		against: bootWindows,
		decides: "a page of a stream's subjects is one read of its info, asked as answerTo asks it, where the answer " +
			"of a leader out of touch with its group is asked for again inside the same bound",
		digest: "ec3f7f1ab86a29be229f97fa97c7c313b327ca7e21f7f402ba596349d28728fd",
		read:   heardLeaderRead,
	},
	{
		file: jsapiListingGo, name: "(*Leader).answerTo",
		against: bootWindows,
		decides: "a read of a stream's info, asked as askTimed asks it, is held to the reader's bound, the client's " +
			"DefaultTimeout, whatever its caller reads the answer by",
		digest: "ebd089158cbb6a1a7f952588ae415a45cd516237d00e552dd1f4068df8df743f",
		read:   heardLeaderRead,
	},
	{
		file: hedgeGo, name: "ReadWith",
		against: bootWindows,
		decides: "a read hedged from the start, of what a stream is set to among them, is handed its timing's Lookup as " +
			"its bound, which a boot's read waits out, its context having no deadline",
		digest: "72eb5391be043593b8c06e4b59bc4b470eeff3015db304f9191c4a77de5684fc",
		read:   hedgeCeilingRead,
	},
	{
		file: hedgeGo, name: "ReadBoundedWith",
		against: bootWindows,
		decides: "a read asked again while nobody answers it is held to the bound it is handed where its caller set " +
			"no deadline, before it is asked, and every such read to its timing's Lookup, each of which runs " +
			"only while a link its timing follows is still, held past it while that link moves, by Beyond at " +
			"most, with nothing more asked past it",
		digest: "f70f3f1cdae8fe25efa86dfc67d8df59acd16f1eabd83ec4ebe27294f3d232e5",
		read:   metadataTermRead,
	},
	{
		file: hedgeGo, name: "hedge",
		against: bootWindows,
		decides: "a read nobody answers, or that a member answers has no leader, or whose connection was made anew, is " +
			"asked again, every request left waiting for its answer, and one that a member refused heard further " +
			"(StillAsked), until one is answered, its context ends, or the span it is asked for passes, which a connection " +
			"made anew begins afresh and its context's end does not, after which the requests already out are waited for. " +
			"The rest after a refusal doubles up to the term, which moves neither end",
		digest: "350a58cbed559392ed7e9db0f3c1f320929c7d6dcb39d3aedd74f1540dc943bc",
		read:   everyLogAtOnceRead,
	},
	{
		file: domainLogGo, name: "(*DomainLog).Stats",
		against: bootWindows,
		decides: "a log's stats are one read of its state, its first record's age and its last one's instant " +
			"with it, on its caller's context",
		digest: "84cac4d3cedcba7fbd25cc00c556a7b3127aedd3e3ce3bc270e5f5e630b0845f",
		read:   heardLeaderRead,
	},
	{
		file: domainLogGo, name: "(*DomainLog).AnyStats",
		against: bootWindows,
		decides: "a log's stats at its start are one read of its stream's info, by its leader or by a member while it has none " +
			"((*Leader).AnyInfo), at the queue's timing",
		digest: "134c9baf2fd665b5a33118e10ac7d5fcc970cc96c228db75a24ff171135c6001",
		read:   heardLeaderRead,
	},
	{
		file: domainLogGo, name: "(*DomainLog).stateInfo",
		against: bootWindows,
		decides: "a log's state is asked of its leader ((*Leader).Info), and held to its timing's Lookup",
		digest:  "939616a42e36d03cf4940712c06db002a1985224b2f8030564f024eeb0fa71f8",
		read:    everyLogAtOnceRead,
	},
	{
		file: domainLogGo, name: "(*DomainLog).At",
		against: bootWindows,
		decides: "a log's record at a sequence is read through (*Leader).Read on its caller's context, on the " +
			"queue's timing grown by the arrival of the log's largest record ((*Leader).Timed), its term and its " +
			"ceiling, which the leader's second read of one it did not find ends by too, wherever the log reads " +
			"nothing through its copies; " +
			"across a leaf's link, a log opened to read through them probes the record's headers through a consumer " +
			"and reads it from the leader, given that record's own arrival, or raw through a consumer on the " +
			"leader's server, beside its crossing, and probes again, inside the same ceiling, for one the leader " +
			"did not find",
		digest: "ca0ebdb2b99d5a942bbc01edf57f386c6612c7e830538ae76b90424b262b5466",
		read:   decodedOnceRead,
	},
	{
		file: domainLogGo, name: "(*Queue).DomainLog",
		against: bootWindows,
		decides: "a log's open reads back what the stream it provisioned is set to, under ReadBack (SettledSettings), as " +
			"it did, fixes the size of the largest record it may hold (largestMessage), and opens the log to read through " +
			"its copies, asking nothing more, only where a leader's read of its largest record does not reach the queue's " +
			"connection (leaderCarries)",
		digest: "450808ee9b2e2d8b754b0723e8789e8162344ea85749506c3e37db5134585210",
		read:   everyLogAtOnceRead,
	},
	{
		file: domainLogGo, name: "(*Queue).largestMessage",
		against: bootWindows,
		decides: "the largest message a log's stream stores is never more than the max_payload its connection is held to",
		digest:  "7163e92c1e1d5c6a6829e88c49088e5d94254427b24c2d33f02d924f43d5bfaf",
		read:    everyLogAtOnceRead,
	},
	{
		file: queueContractGo, name: "MaxPayloadBytes",
		against: bootWindows,
		decides: "the transport carries 8 MiB a message, the max_payload every embedded member's server holds its " +
			"connections to",
		digest: "70ac7ae494be2e91ab9ce7bcd13a589afbd9db64d8eadd3afae352ce7ea72169",
		read:   arrivalRead,
	},
	{
		file: copyReadGo, name: "(*Queue).leaderCarries",
		against: bootWindows,
		decides: "a stream leader's read of any message reaches every connection no leaf's link stands on, a " +
			"member's own among them; across a leaf's link, any whose reply the leaf's server carries",
		digest: "fa9231464e835f5aaf1d2a8714b7b47bdc4fa8c208cda4a52b16e48f83ade17e",
		read:   arrivalRead,
	},
	{
		file: "internal/statelog/transfer.go", name: "collectOffers",
		against: bootWindows,
		decides: "a donor's offers are collected for the window, and the collection then waits for the listing it " +
			"started to stop",
		digest: "98dfc07c6d8452c5c03f582b19bc5a31fe49337bbb2824444c0a988622e20e5a",
		read:   joinAnswerRead,
	},
	{
		file: fleetGo, name: "(*FleetStore).create",
		against: bootWindows,
		decides: "the fleet store's create of one key is one createKey on the store's client, stating no standing",
		digest:  "04deba499d814a06aebdaf0d6b72db100c9651c99246ae8cec7b19c715fedd12",
		read:    runStandingRead,
	},
	{
		file: "internal/coord/kv/markers.go", name: "createRounds",
		against: bootWindows,
		decides: "a create-only write goes on for at most eight rounds over removal markers",
		digest:  "cd96404addaa827263e86bb4eb59cb3faa86b3fc2f0fca0c562541ea65946431",
		read:    bootBoundsRead,
	},
	{
		file: "internal/coord/kv/markers.go", name: "createKey",
		against: bootWindows,
		decides: "each round of a create-only write is a read of its key at the request term (anew on the first, last after " +
			"a refusal), then a settled update, carrying the header it is handed (none on a boot's write) in the " +
			"message of its value, at the request term and, across a link, three crossings of its record; a value past " +
			"what one key holds, refused before it is sent, is returned at once, with no round after it",
		digest: "8d30426dbe48b0a5445085e667026eafbbf929d21e2823a990f8f318a0cf8445",
		read:   provenKeyRead,
	},
	{
		file: settleGo, name: "settled",
		against: bootWindows,
		decides: "a settled bucket's writes are paced by the reach its bucket was opened with (Reach.pace), beside " +
			"its client's request term, its metadata requests and the consumers of its passes on its topology's " +
			"timing, and held, and its reads and passes timed, by the key classes declared where it is opened; one " +
			"settled with none, or again with others, is refused",
		digest: "cc982e7b8fd01a0315756a814aa36ba47210dcd11664405b612d996c1202bb0a",
		read:   olderBrokerRead,
	},
	{
		file: settleGo, name: "settledBucket.passQuiet",
		against: bootWindows,
		decides: "a pass over keys whose every class is read at the term, as a listing of the positions is, may go PassIdle " +
			"without a word from its consumer; over a larger class, the longest PassQuiet of its bounds: the one " +
			"such pass of a boot, over the sandbox runs' standing, ends by the bring-up's own ceiling",
		digest: "60db7d2836c7f61ac7ea9eace4c861ff1fb2178e59744c98cbbe12b6e1557554",
		read:   onePassRead,
	},
	{
		file: settleGo, name: "holding.of",
		against: bootWindows,
		decides: "a key's class is the first of its bucket's declared classes whose key filter matches it, else the " +
			"bucket's rest",
		digest: "6b46975f0f3d031ab1faf2612044dae62eb4acdf6bf0ff97bef8d8d5457d2c63",
		read:   keyClassRead,
	},
	{
		file: settleGo, name: "holding.most",
		against: bootWindows,
		decides: "the largest class under a key filter is a literal key's own, else the largest of the rest and every " +
			"class a key under the filter could match",
		digest: "b1a8f577336c3cc75ef4a16e33c4f17610adb2e4899766f11e099b746f0d3fb9",
		read:   keyClassRead,
	},
	{
		file: settleGo, name: "smallValue",
		against: bootWindows,
		decides: "a small value is held to coord.SmallValueBytes and read at the term",
		digest:  "d1fdb8534b0d039ce0ef5ae27af69ec4fd0bdad22c83553fdd9fd21c84c2bc4e",
		read:    everyKeyClassedRead,
	},
	{
		file: coordValuesGo, name: "SmallValueBytes",
		against: bootWindows,
		decides: "a small value is at most 16,384 bytes, past the object store's fleet record the API admits, at " +
			"most 9,759 bytes",
		digest: "b440d9bbff31d67ec38197121419d3c877ec7fc8c56df57a659dc03371cda79a",
		read:   everyKeyClassedRead,
	},
	{
		file: settleGo, name: "positionsHolding",
		against: bootWindows,
		decides: "the positions register declares a class for every key it holds, every key a boot lists among " +
			"them a small class read at the term, as where the company's files are is, and a key none matches is a " +
			"small value; the nodes away, which a boot reads inside takeOver's bound alone, are more",
		digest: "2b679383386f86e1d4efb22bd7bad94ec04d93275fb778215701d85d790a6f02",
		read:   serverJoinRead,
	},
	{
		file: settleGo, name: "runValue",
		against: bootWindows,
		decides: "a sandbox run's value is held to coord.MaxValueBytes, its reads deciding: given its reply's crossing " +
			"at the bucket's pace",
		digest: "7797cbdef68bfd068d48d89e653a1e6b9810c16edac0e7bb9dd171eb9873e15b",
		read:   keyClassRead,
	},
	{
		file: settleGo, name: "runsHolding",
		against: bootWindows,
		decides: "a sandbox run's record and each of its parts is a run's value, and a minted session's claim beside " +
			"them and a key none matches a small value: of the classes a boot reads before /health answers 200, a " +
			"run's value is the one declared large, which it reads only inside the coordination buckets' window",
		digest: "ac652b199a247f57c857d083cb988198d69918926ddff60e83fa6275027e3968",
		read:   everyKeyClassedRead,
	},
	{
		file: settleGo, name: "pointerClass",
		against: bootWindows,
		decides: "the activation pointer is held to coord.MaxPointerBytes and read at the term",
		digest:  "0fd18936f461b8c25ee7ae16df9b309b1229a868ada5ef02fe65d96526951c0c",
		read:    keyClassRead,
	},
	{
		file: settleGo, name: "bodyClass",
		against: bootWindows,
		decides: "an activation's body is held to coord.MaxValueBytes, its reads carrying: given its reply's arrival",
		digest:  "6e3787d5e56ad3e5a0ca9f2edd27e516919f8e52019c1c1a700519856cf6c1b3",
		read:    keyClassRead,
	},
	{
		file: settleGo, name: "configHolding",
		against: bootWindows,
		decides: "the config bucket's activation pointer is a pointerClass, each body it names a bodyClass, and a " +
			"key neither matches a small value",
		digest: "97cb8f884ac3d298038d96f706128b7a001357eb9a256148f08cc5eaa1fc3e8a",
		read:   bodyClassKeyedRead,
	},
	{
		file: settleGo, name: "settledBucket.Update",
		against: bootWindows,
		decides: "a settled bucket's conditional update is its update stating no standing (settledBucket.update)",
		digest:  "c183e6320a3982adce30c89cd4a771038d41b37de5efe35c59263b544cb83558",
		read:    runStandingRead,
	},
	{
		file: settleGo, name: "settledBucket.update",
		against: bootWindows,
		decides: "that update is the bucket's one write (settledBucket.write), conditioned on its key's revision",
		digest:  "691b40c2c254e724527fbb7282ccfe645aa1d4f63f19be269384a1c3b221bd8d",
		read:    filesRecordRead,
	},
	{
		file: settleGo, name: "settledBucket.write",
		against: bootWindows,
		decides: "a settled bucket's conditional write holds its value, and what its header counts beside it, to its " +
			"key's class first (settledBucket.carriedBack), and is then one settle of one publish of the value, " +
			"on the condition it is handed, on the subject the client's own update writes (putSubject), carrying in " +
			"the same message the header it is handed: a run's standing, or a waiting capture's head",
		digest: "b500683d054216d967f9ff0b5b3646edea1f7d1a57de0f713fbe5c1598c9650e",
		read:   provenKeyRead,
	},
	{
		file: walkGo, name: "putSubject",
		against: bootWindows,
		decides: "a write is published on its key's subject under the bucket, behind its domain's API prefix on a " +
			"leaf's domain client, as the client's own update addresses it, asking nothing",
		digest: "bb4867426296e095989075bb7687f70f00bbff3f82e4b7a221afd1fe26468c27",
		read:   runStandingRead,
	},
	{
		file: settleGo, name: "settledBucket.settle",
		against: bootWindows,
		decides: "a settled write is one Decide within one budget of its key and its size (settledBucket.budget), " +
			"each attempt's call waiting in that budget's whole bound (Sends.Whole), fixed when the write starts: the " +
			"request term and, across a link, three crossings of its bytes; what it tells the bucket's proof after it " +
			"is in memory",
		digest: "113243c80cb1476456e5ca5a90630f233460b243d883d49930a9b6b598a4c84e",
		read:   provenKeyRead,
	},
	{
		file: "internal/jsinflight/jsinflight.go", name: "Decide",
		against: bootWindows,
		decides: "a publish the leader answers in flight is asked again within the budget it is handed, each " +
			"attempt sending within it and each wait between two held to it as it stands (Sends.Pause), so neither " +
			"moves its end",
		digest: "3c2a008256054d53dae67c8e65a874b4240eb33b1c6433aaf0514be642797216",
		read:   writeCrossingRead,
	},
	{
		file: settleGo, name: "settledBucket.Put",
		against: bootWindows,
		decides: "a settled bucket's Put holds its value's size to its key's class first (settledBucket.carriedBack), " +
			"and is then one settle of one call of the client's, which no leader answers in flight, so it is made once, " +
			"waiting in its budget's whole bound",
		digest: "e744981942f5e3a7b98ca457e16e95b3be440168d1fb5bc9b151a9994c32bdce",
		read:   provenKeyRead,
	},
	{
		file: settleGo, name: "settledBucket.carriedBack",
		against: bootWindows,
		decides: "a settled write's size, its value and what its header counts beside it, is held to the bound of " +
			"its key's class without a request: one within it goes on to the write, and one past it is refused " +
			"before anything is sent",
		digest: "fa372570afb2a0882a2c27776db0b7c5b25483a5ca6f8f9bf4fd54af3f906c36",
		read:   harnessQueueRead,
	},
	{
		file: coordValuesGo, name: "MaxValueBytes",
		against: []string{engineClientGo},
		decides: "the largest company document the engine stores is one whose activation's body, the document " +
			"sealed a third larger, fits one value of 6,290,346 bytes: about 4.5 MiB, which the client reads whole " +
			"in an answer it holds to 16 MiB (maxResponseBytes)",
		digest: "3aff3dfc715912e11cf0f57edd6eca91dd936146958b905ff77130f40560918e",
		read:   runStandingRead,
	},
	{
		file: settleGo, name: "settledBucket.budget",
		against: bootWindows,
		decides: "a settled write's budget is one jsapi.Budget of the crossing one send of its key and its size " +
			"takes at its bucket's pace (sendCrossing)",
		digest: "0d651b8dad5914e891b98787db05d5cdb076974babceee075af38f4d308aee55",
		read:   harnessQueueRead,
	},
	{
		file: settleGo, name: "sendCrossing",
		against: bootWindows,
		decides: "one send of a write crosses with its key, its value and kvHeaderBytes beside them, as " +
			"jsapi.Sending counts a write's request at the connection's pace, and crosses nothing at no pace",
		digest: "c6e028a31484052e64845a8f2da4a703fa0acc6ae36117fcc37e46075f5953d8",
		read:   rowCrossingRead,
	},
	{
		file: settleGo, name: "kvHeaderBytes",
		against: bootWindows,
		decides: "a write of the client's KV handle is counted with 342 bytes of header beside its key and its " +
			"value, a run's standing among them",
		digest: "d793c3af821873a16c9ec713bf3cf839a0f271a996b9e89d2d9f3b62fbc39058",
		read:   runStandingRead,
	},
	{
		file: settleGo, name: "Reach.pace",
		against: bootWindows,
		decides: "a bucket reached across a link is written at objstore.MiBPace, and one in process at no pace",
		digest:  "3013225b5cf353c3038f39c424f42cdfad0892b9c9d847986ef3358e25bb209f",
		read:    writeCrossingRead,
	},
	{
		file: jsapiGo, name: "RequestTerm",
		against: bootWindows,
		decides: "a request of every client the engine builds, a read's or a write's, waits 5 s where its caller set " +
			"no deadline",
		digest: "bfbf13cfd43dcf94a88f395405c140067f849beaf0548677c1af095f974da7a3",
		read:   writeCrossingRead,
	},
	{
		file: jsapiGo, name: "API.Client",
		against: bootWindows,
		decides: "every JetStream client the engine builds is given RequestTerm as its DefaultTimeout, on its own " +
			"domain or another",
		digest: "5aa54eea361eb6c869927e48f7454d45705d4726fe7736129fcc00f801e799e1",
		read:   leftConsumersRead,
	},
	{
		file: jsapiWriteGo, name: "WriteBound",
		against: bootWindows,
		decides: "a write's first send waits its client's DefaultTimeout and one crossing of its request",
		digest:  "793ff5740dcfcb9197b92390072542e9d008e963472969116ca0dfd63ba339d1",
		read:    writeCrossingRead,
	},
	{
		file: jsapiWriteGo, name: "WriteSends",
		against: bootWindows,
		decides: "a write's budget gives a crossing to three of its sends, the client's first and its two re-sends",
		digest:  "a6d1b5a0874fd3df2c45c6957dc1594fdbca66375a5341f28bcf7e5f600c679c",
		read:    writeCrossingRead,
	},
	{
		file: jsapiWriteGo, name: "Budget",
		against: bootWindows,
		decides: "a write's budget runs from when the write starts, WriteBound first",
		digest:  "ca4a8148f10aa2a2263dd6b0fb9cfdfc014112c630c0f9e3de55ac020d310b64",
		read:    writeCrossingRead,
	},
	{
		file: jsapiWriteGo, name: "(*Sends).Whole",
		against: bootWindows,
		decides: "a call that may make every send of a write itself waits the request term and WriteSends crossings " +
			"from the budget's start, and a later call nothing more",
		digest: "3136f98ac2c928c61b2261f5fd1608b598c74dcbe5310e7634d05ff595e7ccf0",
		read:   writeCrossingRead,
	},
	{
		file: jsapiWriteGo, name: "(*Sends).Pause",
		against: bootWindows,
		decides: "a wait between two sends of a write ends where its budget, as it stands, does",
		digest:  "c3bda775a7f4591922e3fb0cf7fd206a342680ba5ee10d021f73c9ffee2018fb",
		read:    writeCrossingRead,
	},
	{
		file: jsapiLeaderGo, name: "Sending",
		against: bootWindows,
		decides: "a write's request crosses a link as its message, raw, and requestOverhead, at the pace it is handed",
		digest:  "a02f4b2449a549b041bd21ae1bf700832293f3b9db35cbdf9feb2ec13b4632c0",
		read:    oneWindowRead,
	},
	{
		file: jsapiLeaderGo, name: "requestOverhead",
		against: bootWindows,
		decides: "a write's request carries 1 KiB beside its message",
		digest:  "1fc1fd1ad5fe4bff53d678b162bde5ad6dcf551904428bd1c70e835f911e4ca4",
		read:    writeCrossingRead,
	},
	{
		file: backendsGo, name: "coordinationStoresOf",
		against: bootWindows,
		decides: "every coordination store a node opens, the fleet's and the leases', is told the reach " +
			"coordinationReach gives",
		digest: "30dd309291da0bb0666f43f740ffb49b566190c9a3b97e6b662f3576d61d66ff",
		read:   oneStoreRead,
	},
	{
		file: backendsGo, name: "coordinationReach",
		against: bootWindows,
		decides: "a node reaches the coordination buckets across a link where acrossLink says it does, and in its " +
			"own process otherwise",
		digest: "839d213d5929da66cc9d898952754cca65dc3dfeb05464fac0a0e0bab41bbf91",
		read:   writeCrossingRead,
	},
	{
		file: backendsGo, name: "acrossLink",
		against: bootWindows,
		decides: "a node reaches its broker across a link unless it is a broker member: a leaf, a seat pod, does, " +
			"and a lone member, a data pod, does not",
		digest: "e93f35eddfbe3d1d7e932f35352b5b2d6068cf8223b3e7cd0dee5994b82a44d3",
		read:   writeCrossingRead,
	},
	{
		file: "internal/config/objects.go", name: "StoreObjects.Recorded",
		against: bootWindows,
		decides: "the record holds the settings that say which object store it is, in JSON: the backend, named where " +
			"none is set, and on S3 how its bucket is found, with no credential",
		digest: "3cb96c5e600931e9844c59246b813b778c77d53d876821fdf1434d6c9bccfc50",
		read:   filesRecordRead,
	},
	{
		file: natsObjGo, name: "open",
		against: bootWindows,
		decides: "what the nats bucket's stream is set to is looked up (SettingsOf), the bucket created and read back " +
			"where that names none, and its settings read back once more (SettledSettings), then a ceiling given to one " +
			"that has none (boundBucket), under the window it is handed",
		digest: "84171a3640abaf72ba916beb1d5daecbbf988da75370d7723b0055c54ae8d791",
		read:   filesLeftRead,
	},
	{
		file: jsapiSettingsGo, name: "SettingsOf",
		against: bootWindows,
		decides: "what a stream is set to is a read through ReadWith, bounded by the timing's Lookup",
		digest:  "9209cbcd8c3b36f2fb74db61969d567b0ea0aaedc16956903820a8c25fd7b10c",
		read:    everyLogAtOnceRead,
	},
	{
		file: jsapiSettingsGo, name: "SettledSettings",
		against: bootWindows,
		decides: "what a stream just made is set to is read back under ReadBack (SettleWith)",
		digest:  "688121af1d03fd163d82f0c4188a8e3a69d67a979ea6c6f66c581a0c1f085a8e",
		read:    everyLogAtOnceRead,
	},
	{
		file: jsapiSettingsGo, name: "settings",
		against: bootWindows,
		decides: "what a stream is set to is asked of its leader or a member (byAnyone), its words taken in the timing's " +
			"Lookup or, for one just made, its ReadBack",
		digest: "d66df8c9394c33bf03eca65ea19f392bf4fe7fffa2a5d2def8fa611b5fae2542",
		read:   heardLeaderRead,
	},
	{
		file: jsapiSettingsGo, name: "byAnyone",
		against: bootWindows,
		decides: "a question about a stream is asked of its leader, and a member that names none has its word taken once " +
			"the leader had its time to answer after it: a member's word can only end a question sooner",
		digest: "85295cc85b7879f3decb3d15da961f67110ddd460718191f0282ff28ee99cae6",
		read:   heardLeaderRead,
	},
	{
		file: jsapiSettingsGo, name: "(*Leader).AnyInfo",
		against: bootWindows,
		decides: "a stream's info by anybody's word (byAnyone) is a read through ReadWith, bounded by the timing's Lookup",
		digest:  "48def9954e611bb0e0c857919cd044d89cec4340e0a155d12da5fd3795326efb",
		read:    heardLeaderRead,
	},
	{
		file: jsapiSettingsGo, name: "ChangeSettings",
		against: bootWindows,
		decides: "a stream's settings are changed as change does, asked for again as Timing.Place asks, inside its Budget",
		digest:  "d8add241acf333d2bb4b03aa6852877b1c05c132f33d34da73b1d65d1b7cd916",
		read:    heardLeaderRead,
	},
	{
		file: jsapiSettingsGo, name: "change",
		against: bootWindows,
		decides: "a stream's settings are read from its leader first (LookupStreamWith), under the timing's Lookup, and then " +
			"changed under its Budget, every further read inside that",
		digest: "0c8c9a39170a4c52e5dd9aa3238d6f9cc6f9eb2befc1c16b4c5e65bbc7309466",
		read:   heardLeaderRead,
	},
	{
		file: natsObjGo, name: "createBucket",
		against: bootWindows,
		decides: "the bucket's create is bounded by the timing's Budget, and read back under ReadBack",
		digest:  "e113ae0689ca888c3b6a971a70a6821fa0631329d7535aeb77a31dd04c531f40",
		read:    everyLogAtOnceRead,
	},
	{
		file: natsObjGo, name: "boundBucket",
		against: bootWindows,
		decides: "a bucket with no ceiling is given one only when the ceiling is named explicitly (ChangeSettings). A " +
			"start that does so found the bucket, so it made none, and it asked the broker for no limit: 95 s on a data pod " +
			"and 185 on a seat pod, inside the 100 and 190 counted. One whose lookup nobody answered for its whole 30 s, " +
			"whose create then found the name taken, and whose bucket has no ceiling would do both; it is not counted, " +
			"since every create of the engine's gives the bucket a ceiling",
		digest: "622e1b119ece82b9b693f70ee54aaa3b821f42f50f51a9cce6bc4bce1b58ac25",
		read:   heardLeaderRead,
	},
	{
		file: "internal/seataccess/seataccess.go", name: "Lanes",
		against: []string{renderCompanyGo, seatTypesGo},
		decides: "a seat holds per-seat access at one of the engine's own integrations on the lane ssh alone; no " +
			"Seat renders an ssh block, as v1alpha1 does not offer the SSH integration",
		digest: "06de32ba668e4a64dd9b74c971756edb58c9313f08753ced7d048a64d72e8f9d",
		read:   noAtlassianRead,
	},
	{
		file: envrefGo, name: "NameGrammar",
		against: referenceNameCopies,
		decides: "the name a ${NAME} reference carries is a letter or '_' followed by letters, digits and '_'",
		digest:  "899e769f8a33e665e581affe629e3d8b64740fef0acba681fce4d81d94970fe9",
		read:    referenceGrammarRead,
	},
	{
		file: envrefGo, name: "pattern",
		against: referenceCopies,
		decides: "a reference is ${, a NameGrammar name and }, and nothing else: neither a shell parameter " +
			"expansion such as ${1:-x} nor an unbraced $NAME",
		digest: "2752c9e9c04519b95b39ce18c4477d994b7417266d4f8a9c839f50832ea0fb7a",
		read:   referenceGrammarRead,
	},
	{
		file: envrefGo, name: "Expand",
		against: referenceCopies,
		decides: "every match of pattern in a value is replaced with what its lookup finds for the name, and with " +
			"nothing where it finds none",
		digest: "c36e9ef0b5dce21b5a54596d1f0a0ea40312db501e8a21d65b87a5d8b57d4bcb",
		read:   referenceGrammarRead,
	},
	{
		file: resolveGo, name: "(*Resolver).Expand",
		against: referenceCopies,
		decides: "a resolver expands a value, the company document's among them, with Expand over its own sources",
		digest:  "7bc24ab9cceb84baddac72d2bb08a988ec8cf63ec3fd502b165b73c4ca6fa349",
		read:    referenceGrammarRead,
	},
	{
		file: resolveGo, name: "(*Resolver).Document",
		against: tierAExpansion,
		decides: "every string scalar of a parsed document, whatever field it lands in, is expanded in place by " +
			"the resolver's Expand: into a text field wherever a reference stands in it, and into a number or a " +
			"switch only as one whole reference, which is refused mixed with other text",
		digest: "1ab4d98529d57af4ca652e6a788a988c23eb46f86a48088efa1c0fd1b9010887",
		read:   referenceGrammarRead,
	},
	{
		file: "internal/config/load.go", name: "readBootstrap",
		against: tierAExpansion,
		decides: "a crewlet.yaml is expanded whole (Document), from the process environment when it is handed no " +
			"resolver, before it is decoded and validated, so every rule judges a string as expanded",
		digest: "a026b3b1d2921b878942fd0fee1ba5a388d35f79db4455b359560166fc18212f",
		read:   nodeSettingsRead,
	},
	{
		file: roleAccessGo, name: "scopeRequiredLanes",
		against: []string{seatTypesGo, integrationsMd},
		decides: "a seat that is on at ssh must name at least one host, which no Seat " +
			"renders, as v1alpha1 does not offer the SSH integration",
		digest: "cb62a78ebd599389388d54c4ab3a87f6dd0ffe55cb53206c9e57b7e09f85f3e7",
		read:   noGoogleCloudRead,
	},
	// THE SHAPES THE API'S PATTERNS COPY, each a value the engine refuses
	// otherwise: an Integration or a Seat the API admits outside one would be
	// held with EngineRefuses rather than refused on write.
	{
		file: modulePlanGo, name: "IsRef",
		against: []string{integrationTypesGo},
		decides: "a module's plan names an account by letters, digits and, after the first, _.:/- in at most 128 " +
			"characters, which a spend cap's account copies",
		digest: "441ac68412ee9a66a3950701813baf9eed1bf4f6630b0b382b60519bd371ff79",
		read:   plannedIDsRead,
	},
	{
		file: growthGo, name: "(*GrowthSpend).validate",
		against: []string{integrationTypesGo, integrationsMd},
		decides: "a connection caps at most 200 accounts, each named, once, with an ISO 4217 currency and " +
			"decimal amounts, its per-change cap no more than its daily one, which the engine's dry run alone holds",
		digest: "120f8c91dc0ddd2523515928840b720770bdd07054a9dcb47072b585fe5b9d7a",
		read:   growthCapsRead,
	},
	{
		file: growthGo, name: "growthMaxCapAccounts",
		against: []string{integrationTypesGo, integrationsMd},
		decides: "a connection caps at most 200 accounts, which spend.accounts copies",
		digest:  "00d6f2c0aa3602679d798b928f4412d5229e534bf319a201c166d4780362b033",
		read:    growthCapsRead,
	},
	{
		file: growthMoneyGo, name: "amountPattern",
		against: []string{integrationTypesGo, integrationsMd},
		decides: "a cap is a non-negative decimal amount of 1 to 12 whole digits and at most six decimals",
		digest:  "574a98716a95797a152aa1646dc801301f8823f518964c3be1689507bdb97097",
		read:    growthCapsRead,
	},
	{
		file: growthMoneyGo, name: "currencyCode",
		against: []string{integrationTypesGo, integrationsMd},
		decides: "a cap's currency is an ISO 4217 code's shape, three capital letters",
		digest:  "d3e5bab823eac32b6428c3c19415892e971797ebb9b9da68fd8e214a7869560b",
		read:    growthCapsRead,
	},
	{
		// THE SCOPE RULE ITSELF, whose lanes are scopeRequiredLanes': a lane
		// added there or here moves one of the two digests.
		file: roleAccessGo, name: "SeatScopeRequired",
		against: []string{seatTypesGo, integrationsMd},
		decides: "a seat that is on must name at least one scope entry on the lanes scopeRequiredLanes lists, and " +
			"on no other",
		digest: "f0fcb03733fa4392a07b1a92089b71a7930a27aa0b299c39c93d5d3ef4b999c8",
		read:   noMetaAdsRead,
	},
	{
		file: limitsGo, name: "SessionMaxBytes",
		against: sessionSpools,
		decides: "a kept executor session's text is 48 MiB at most",
		digest:  "f3c8dfcfc47e63a756b2cf2690a439ede06b061db10bf23050f84086f9677b79",
		read:    sessionKeptRead,
	},
	{
		file: limitsGo, name: "SealedMaxBytes",
		against: sessionSpools,
		decides: "a kept session's text is spooled and stored sealed, 50,344,229 bytes at most, and is a " +
			"take's sealed spools at the text bound",
		digest: "993d15134f59fd998ececf6b9b8d65886740dbe9233f047f5493d0c5b90811f1",
		read:   sessionKeptRead,
	},
	{
		file: limitsGo, name: "SessionKeptMaxBytes",
		against: sessionSpools,
		decides: "one capture keeps 94 MiB at most in all, its text and every large payload it keeps apart",
		digest:  "5f1bd72d45794924ecd97f65072ea715e57ce9968aec7dbb4c2e880990dadb64",
		read:    sessionKeptRead,
	},
	{
		file: limitsGo, name: "KeptSealedMaxBytes",
		against: sessionSpools,
		decides: "a capture's spools hold 98,600,389 bytes at most sealed together, which a take at the kept " +
			"bound writes within takeRoomBytes as its scrub's spool drains",
		digest: "4b4741e9d5f22cf1e21b8f5dd792bc064c9321ef82d06b56ab3adfe79aa84b42",
		read:   sessionKeptRead,
	},
	{
		file: limitsGo, name: "SpoolSegmentBytes",
		against: sessionSpools,
		decides: "a take's scrub spool is written in files of 1 MiB its second reading removes as it reads, so " +
			"a take holds its scrub's spool, one file and its seals' overhead at once, within takeRoomBytes",
		digest: "ecd2370a66bb2930f792a82403e171865eb5615342cd2620cf81b8d0372d7f48",
		read:   sessionKeptRead,
	},
	{
		file: "internal/sandbox/spooldir.go", name: "(*Coordinator).spoolDirectory",
		against: sessionSpools,
		decides: "a node's engine process spools the sessions it keeps in a directory of its own under its " +
			"temporary directory (os.TempDir), /tmp on an engine pod, unless its coordinator is given a " +
			"directory of its own",
		digest: "2a049246fdbad3959b0cbf2a44a73fafbf2bd194bb65654576138046fb02bd7a",
		read:   spoolRoomRead,
	},
	{
		file: "internal/sandbox/spooldir.go", name: "(*Coordinator).sweepSpools",
		against: sessionSpools,
		decides: "every start and every take removes the spool directory of each engine process that ended, " +
			"however it ended, so a container restarted on its /tmp holds one process's room of spools",
		digest: "7c482436ac646c43d26f240727c3510ec0170e9bd889e48cfd03dd87b4d05cf3",
		read:   spoolRoomRead,
	},
	{
		file: spoolRoomGo, name: "spoolRoomBytes",
		against: sessionSpools,
		decides: "every session spool of one engine process shares one room of (maxConcurrentSaves + 1) x " +
			"takeRoomBytes, 504,538,480 bytes (481.17 MiB), which engineSpoolRoomBytes copies",
		digest: "bcb677bbf9e213f2d867e756ebc48956ec5e83bad37fd3a99b564f70bfe1b900",
		read:   scrubSpoolRead,
	},
	{
		file: spoolRoomGo, name: "takeRoomBytes",
		against: sessionSpools,
		decides: "a take holds 2 x (GzipMostBytes(SealedMaxBytes) + SpoolMembersMostBytes), 100,907,696 bytes " +
			"(96.23 MiB), one room for its scrub's spool and its sealed spools, the scrub's drained into the " +
			"seal, which holds a capture at the kept bound; engineSpoolRoomBytes copies five",
		digest: "60b77f3acfa26a824f454d42b660b71f20c789230eeafef4ae9e9da3039b56f4",
		read:   sessionKeptRead,
	},
	{
		file: limitsGo, name: "GzipMostBytes",
		against: sessionSpools,
		decides: "gzip writes at most n + 5 bytes per 16 KiB block + GzipMemberBytes of n bytes it cannot " +
			"shrink, 50,359,617 bytes of a sealed archive at its bound",
		digest: "912913e933944fe5e531c7944a9eda61ba2b2de12d082d4c5fd1194d8228723b",
		read:   scrubSpoolRead,
	},
	{
		file: limitsGo, name: "GzipMemberBytes",
		against: sessionSpools,
		decides: "one gzip member adds 23 bytes to its data",
		digest:  "137e42bc38dbbb2d19a82a8fd490c29cfa00920abe3978a0190c0f0bd3db7c09",
		read:    scrubSpoolRead,
	},
	{
		file: limitsGo, name: "SpoolMembersMostBytes",
		against: sessionSpools,
		decides: "a take's scrub spool adds at most 4,097 gzip members, 94,231 bytes, to the room",
		digest:  "ad1f89a72afb8db7b6c7c166f265ec0ce22b354398c79690c7501d71ca1301ae",
		read:    scrubSpoolRead,
	},
	{
		file: "internal/sandbox/session.go", name: "(*Coordinator).spool",
		against: sessionSpools,
		decides: "a take seals its session and each large payload it keeps apart into spools of its own, " +
			"each written through the take's hold ((*spoolHold).sealing), so none is written outside the " +
			"room the take holds of the process's room",
		digest: "07997b5becd69a0fbeecd17cad8fee1e4467e78001555d34fa192b4d34ff76e4",
		read:   sessionKeptRead,
	},
	{
		file: spoolRoomGo, name: "(*spoolHold).takeLocked",
		against: sessionSpools,
		decides: "every byte a take's spools write is taken from the room the take holds before it is " +
			"written, refused past it, so a take never holds more than takeRoomBytes of the volume",
		digest: "a218ff9ba1ce44b57cccd4853545b3e9576274d98e6e33a2d8872e77b181a911",
		read:   sessionKeptRead,
	},
	{
		file: spoolRoomGo, name: "(*spoolHold).scrubbing",
		against: sessionSpools,
		decides: "a take's scrub spool takes from the take's own room, held to scrubSpoolMaxBytes of it, " +
			"and gives what its second reading drains back to the take, never to the process's room; its " +
			"store rebuilds reserve from the process's rebuild room",
		digest: "c139eda5e2802afdf33af34e6ddb7bf94b2f80b265af3e06924db02951bb6f7e",
		read:   rebuildRoomRead,
	},
	{
		file: spoolRoomGo, name: "rebuildRoomBytes",
		against: sessionSpools,
		decides: "every session store rebuild of one engine process shares one room of StoreRoomBytes, " +
			"838,860,800 bytes (800 MiB), which engineRebuildRoomBytes copies",
		digest: "d8a50ada5f43d58c719c5f79c31b397fac322a30b52251bd25c63278fdd653e1",
		read:   rebuildRoomRead,
	},
	{
		file: limitsGo, name: "StoreRoomBytes",
		against: sessionSpools,
		decides: "the rebuild room is StoreRebuildBytes(StoreMaxBytes), what a store at the plaintext bound needs",
		digest:  "5c854f4055a55cabddf2276f900d364b21729ffb4207b3dd31973b0e321f47d3",
		read:    rebuildRoomRead,
	},
	{
		file: limitsGo, name: "StoreRebuildBytes",
		against: sessionSpools,
		decides: "a store's rebuild needs its store and log and twice StoreCopyBytes of them",
		digest:  "ca7cf5a3337bb7fb41f062f196ea11e1a33cd65daec451d958829e34c5af2f70",
		read:    rebuildPeakRead,
	},
	{
		file: limitsGo, name: "StoreMaxBytes",
		against: sessionSpools,
		decides: "a take's stores and their logs come to SessionPlainMaxBytes at most",
		digest:  "d7d5884be8c1581dbc1931c9d6975578ae3917dfdd36065ccc7eb1276c9098bb",
		read:    rebuildPeakRead,
	},
	{
		file: limitsGo, name: "StoreCopyBytes",
		against: sessionSpools,
		decides: "a store's copy and the copy's log are each held to the store, 3/64 of it and StoreLogMaxBytes",
		digest:  "36d46a41561cec5230abff3807149460968c15a33bd0301f63337e7ba1cecc09",
		read:    rebuildPeakRead,
	},
	{
		file: limitsGo, name: "SessionPlainMaxBytes",
		against: sessionSpools,
		decides: "the plaintext one reading of an archive yields, which StoreMaxBytes is, is 256 MiB",
		digest:  "9dde919ee8a65249130987b8ac9b5f1fb7e0601cc3ee0308582034aba1eb45df",
		read:    rebuildPeakRead,
	},
	{
		file: limitsGo, name: "StoreLogMaxBytes",
		against: sessionSpools,
		decides: "a rebuilt copy's log is held to 4 MiB",
		digest:  "a8a420451fecd12a815bf59f80a28e6baec43550c2b3f3c1a0fefe77b42f0cd6",
		read:    rebuildRoomRead,
	},
	{
		file: nodeLogGo, name: "fileMB",
		against: nodeLogRoom,
		decides: "each file of the copy an engine keeps of its log is 8 MiB at most",
		digest:  "49ebb8f8a4a0ede570a9d88fa7658f56cc66721201b3592f8727b38c711d02bf",
		read:    nodeLogRead,
	},
	{
		file: nodeLogGo, name: "backups",
		against: nodeLogRoom,
		decides: "seven older files of it stay beside the one being written, eight in all, engineLogBytes",
		digest:  "32065119fb76d6aeff8cac11ed412ce3bdb487489a2b9158c8ced1da792312b5",
		read:    nodeLogRead,
	},
	{
		file: rebuildRoomGo, name: "(*rebuildRoom).reserve",
		against: sessionSpools,
		decides: "a rebuild waits for its need of the room, refuses one past it at once and gives up after " +
			"spoolRoomWait, so every rebuild of the process stays within the room",
		digest: "e8a6d7e1717fc497d7c58cbbe1d7141512e950657ec94ef4da4dfd164e0b2d4f",
		read:   rebuildRoomFieldsRead,
	},
	{
		file: rebuildRoomGo, name: "(*rebuildRoom).give",
		against: sessionSpools,
		decides: "a rebuild's reservation goes back to the room as it ends",
		digest:  "282e15b2816f6b80b1e6bd7e8d1a1942269b996e7fd34d0a887a531af4e7e7be",
		read:    rebuildRoomFieldsRead,
	},
	{
		file: spoolRoomGo, name: "rebuildRoomMemoryBytes",
		against: rebuildMemoryLine,
		decides: "every session store rebuild of one engine process shares one room of memory, StoreRoomMemoryBytes",
		digest:  "96e360f2917a37385492332faf0fcf6606c384f54ed147ac7b7e0ebe7f1b9ef4",
		read:    rebuildMemoryRead,
	},
	{
		file: limitsGo, name: "StoreRoomMemoryBytes",
		against: rebuildMemoryLine,
		decides: "the rebuilds' memory room is StoreRebuildMemoryBytes(StoreMaxBytes), 3,048 MiB, the line a " +
			"node hosting boxes keeps of its memory",
		digest: "ec760220f8ffc8c95f4f88ee1129d25dbf1ef12ef08924be55e6e62194597519",
		read:   rebuildMemoryRead,
	},
	{
		file: limitsGo, name: "StoreRebuildDataBytes",
		against: rebuildMemoryLine,
		decides: "a store's rebuild may hold StoreRebuildBaseBytes, 64 MiB and eleven times its store and log " +
			"of data",
		digest: "e71b4e5e9996f1ca69f372054787a9cddbe39922d4b640b49fc7ddf4b929e734",
		read:   rebuildMemoryRead,
	},
	{
		file: limitsGo, name: "StoreRebuildBaseBytes",
		against: rebuildMemoryLine,
		decides: "a rebuild's base, the data it may hold before its limit, is 160 MiB",
		digest:  "e7aa12604b2f04db4dc25cf3fda3287543bcdf12ca3404bae5095fd0805fdf1e",
		read:    rebuildMemoryRead,
	},
	{
		file: limitsGo, name: "StoreRebuildMemoryBytes",
		against: rebuildMemoryLine,
		decides: "a store's rebuild reserves its data, StoreRebuildDataBytes, and its main stack, " +
			"StoreRebuildStackBytes",
		digest: "7ae272ce24ac6d44a3879b05cc548657ae5c7f1cc4475dd0f81bdd66add1f36b",
		read:   rebuildMemoryRead,
	},
	{
		file: limitsGo, name: "StoreRebuildStackBytes",
		against: rebuildMemoryLine,
		decides: "a rebuild's main stack, which its data limit does not count, is held to 8 MiB",
		digest:  "fc5854855406b50459132a7b7090695e197841fc728946ce786791b9db7c4d14",
		read:    rebuildMemoryRead,
	},
	{
		file: spoolRoomGo, name: "(*spoolHold).settleLocked",
		against: sessionSpools,
		decides: "a take's room shrinks, once its scrub spool and its archive's counted size are known, to " +
			"what the two hold together, never below what its spools use",
		digest: "e65bfb48121d4a6825b4043e01d085f2dbe6cd73008625d0c7ea7237d412d9fe",
		read:   sessionKeptRead,
	},
	{
		file: spoolRoomGo, name: "(*heldWriter).Write",
		against: sessionSpools,
		decides: "a sealed spool takes every byte from its take's room before writing it, and its take's " +
			"sealed spools together stay within the archive's counted size",
		digest: "67b61413b438c575e478c56be1dce93d4f8ba78f0d4f720f661748c431084070",
		read:   sessionKeptRead,
	},
	{
		file: spoolRoomGo, name: "scrubSpoolMaxBytes",
		against: sessionSpools,
		decides: "a take's scrub spool holds at most the kept bound as gzip writes it with every member, " +
			"98,690,478 bytes (94.12 MiB) of its take's room",
		digest: "7385ce41e48937e96a26f9fb9e6c53e09e636f737924c156b4770b3df85dee87",
		read:   sessionKeptRead,
	},
	{
		file: spoolRoomGo, name: "drainPeakFor",
		against: sessionSpools,
		decides: "a take at the kept bound holds at most its scrub spool, one 1 MiB file and its seals' " +
			"overhead at once, 99,803,417 bytes (95.18 MiB), within takeRoomBytes",
		digest: "a3786d5a47f710fc9c37f63eb97b978402b3eb3e5b15af98d6c50e41594489f2",
		read:   sessionKeptRead,
	},
	{
		file: scrubSpoolGo, name: "(*spoolDisk).Write",
		against: sessionSpools,
		decides: "a take's scrub spool takes every byte it writes from its take's room before writing it, " +
			"refused whole past it, in files of SpoolSegmentBytes",
		digest: "7bfc219d4ff72bf6da64ade85e3086fc72e8302f09062ddb01f9587f2e9feda5",
		read:   sessionKeptRead,
	},
	{
		file: scrubSpoolGo, name: "(*spoolDisk).Read",
		against: sessionSpools,
		decides: "a take's scrub spool's second reading removes each file once it has read past it and " +
			"gives its bytes back to the take, so the seal writes into what the scrub held",
		digest: "545ec726a28dcc7dd883f108130774b315dfd395fb59f952a3e22a696f7279a0",
		read:   sessionKeptRead,
	},
	{
		file: scrubSpoolGo, name: "(*spoolDisk).truncate",
		against: sessionSpools,
		decides: "a take's scrub spool cut back removes every file past the cut and gives back to the take " +
			"only the bytes it removed from the disk",
		digest: "3df6b622d2007ab2bff3501dda4daee3bdaf00c90d666542a07415485787e8cb",
		read:   sessionKeptRead,
	},
	{
		file: scrubSpoolGo, name: "(*spoolDisk).remove",
		against: sessionSpools,
		decides: "a take's scrub spool, as its scrub ends however it ends, removes every file left and gives " +
			"back what they held",
		digest: "36cd30956258bb9112f7d874277f91081619eb5cdd8eeceabfbd5cd73d775524",
		read:   sessionKeptRead,
	},
	{
		file: spoolRoomGo, name: "(*Coordinator).awaitSpoolRoom",
		against: sessionSpools,
		decides: "a final take waits for room in the process's room at most spoolRoomWait, and past it keeps " +
			"nothing, so the turn's next launch continues its newest kept capture",
		digest: "f9f66153628acd833e5c354ef855de075a5e5a4bc903ef70896115e67d08d5fb",
		read:   sessionKeptRead,
	},
	{
		file: spoolRoomGo, name: "spoolRoomWait",
		against: sessionSpools,
		decides: "a final take waits a minute at most for room to spool its session",
		digest:  "b0090fd411165940b2e50b72f1c85c530ca20262ed1aa1f82f469018014edf37",
		read:    spoolRoomRead,
	},
	{
		file: "internal/sandbox/session.go", name: "(*Coordinator).keepLater",
		against: sessionSpools,
		decides: "a capture's upload runs off the read that took it, on the coordinator's own lifetime, started " +
			"the moment its take is spooled, for every read alike, so its spool, and the room it holds, stays " +
			"from the take until the upload is done, past the read where the upload outlasts it; a stopping " +
			"coordinator keeps nothing more, and drops the spool saying why (keep_failed)",
		digest: "8f0bb854ba21f7f0265acc8167480080bd8601bd8f45e26a687d531270b49e78",
		read:   notContinuedRead,
	},
	{
		file: "internal/sandbox/save.go", name: "maxConcurrentSaves",
		against: sessionSpools,
		decides: "a node takes four saves of running executor sessions at most at once, each holding a take's " +
			"room in the process's room from its take, shrunk to its sealed spools until its upload ends, which " +
			"holds one more session at its bound beside them",
		digest: "d77ca0aeaaaf658e8b8642c4f27270d1efbceaa98eddc12c7eaf50dc20bd529a",
		read:   sessionKeptRead,
	},
	{
		file: "internal/sandbox/save.go", name: "drainSaveWait",
		against: directRunEnds,
		decides: "a draining node saves the session of each Direct run whose session moved, for at most 30 " +
			"seconds, beside its wait for turns; a run it does not reach keeps its newest periodic save",
		digest: "9b5079c7c112ce3732fb4e50a0767c311759645e3e694df168ef61bfd01b95ad",
		read:   saveRunningRead,
	},
	{
		file: restoreGo, name: "(*Coordinator).fetchSession",
		against: sessionSpools,
		decides: "a launch that continues a kept session, its turn's own or its conversation's last, first " +
			"reads it whole from the object store and checks its seal opens, spooling none of it on the node's " +
			"disk, then streams it into the box",
		digest: "cec0f10f5761a4693117e094081c50724b48682b76ae737b64e5643c0c0283de",
		read:   spoolRoomRead,
	},
	{
		file: blindGo, name: "InvitationSecretShaped",
		against: []string{founderGo},
		decides: "an invitation link's secret is admitted only as 32 bytes in unpadded base64url, so the render " +
			"refuses a founder seed whose secret is any other shape rather than seed a link nobody can redeem",
		digest: "65ab9203243efc9e756258835633826efe5e0539e12ca2512777794d1b0d63d5",
		read:   founderRead,
	},
	{
		file: blindGo, name: "InvitationVerifier",
		against: []string{founderGo, renderBootstrap},
		decides: "an invitation link's secret is kept as its lowercase hex SHA-256, which the render writes as " +
			"api.auth.founder.invitation_sha256 (digest)",
		digest: "ad65fc6527195f907054213a176827ea78bde2aa53fa4fdaeae34865836df483",
		read:   founderRead,
	},
	{
		file: inviteGo, name: "(*Service).inviteURL",
		against: []string{configRunGo, peopleMd},
		decides: "an invitation's link is api.external_url, the dashboard's path and the invite route, then " +
			"<id>.<secret>, which IdentityClaimed and the people guide tell a provisioner to deliver",
		digest: "e31134fef625182b6d0e0c1a2e4ecb364c684256a5f36ea99567d54b912309a4",
		read:   founderRead,
	},
	{
		file: inviteGo, name: "inviteRoute",
		against: []string{configRunGo, peopleMd},
		decides: "the invite screen is the dashboard's #/invite/ fragment route",
		digest:  "ac165e431632318e8017dc74e2dd8e19729745fc1b35de2a2a93a3bd82268258",
		read:    founderRead,
	},
	{
		file: authGo, name: "PathDashboard",
		against: []string{configRunGo, peopleMd},
		decides: "the dashboard is served at /dashboard",
		digest:  "0b2c8632d224a814f747353a74c11aa1afb19daf91cfd97d2b7da2b4c9ba89b6",
		read:    founderRead,
	},
	{
		file: resetGo, name: "EnrolmentLinkLifetime",
		against: []string{peopleMd},
		decides: "an invitation, a seeded one included, is open for a week",
		digest:  "6b0abae9bf3bb34eaa80c0a292f00bca89a440d92ac3575708e6cd6858c4265e",
		read:    founderRead,
	},
	{
		file: engineFounderGo, name: "(*Engine).issueFounderSeed",
		against: []string{configRunGo, troubleshootingMd, peopleMd},
		decides: "a seed is issued only while nobody is enrolled, and logged founder_seed_issued, _not_issued, " +
			"_spent, _mismatch or _unconfirmed, which IdentityClaimed and the guides name; a write refused for " +
			"now is follow_step_pending, retried on the reconciler's tick",
		digest: "88315af4a77ab2d45905869292d7103b2747889ba39038d4eb6bfd4df77bcb9c",
		read:   founderClockHomeRead,
	},
	{
		file: engineFounderGo, name: "(*Engine).founderIDFresh",
		against: []string{configRunGo, troubleshootingMd, peopleMd},
		decides: "a seed's id minted before the operation keys' horizon or ahead of the clock is refused and logged " +
			"founder_seed_refused",
		digest: "849703dc2388c70a5c1f6d8ab546ee8a2ab35239a53482d9b6ee77ceb4d6c3be",
		read:   founderRead,
	},
	{
		file: engineFounderGo, name: "(*Engine).withdrawFounderSeeds",
		against: []string{troubleshootingMd, peopleMd},
		decides: "a rotated or removed seed withdraws the earlier seed's open invitation, logged founder_seed_withdrawn; " +
			"a cancel refused for now is follow_step_pending, retried on the reconciler's tick",
		digest: "ec1117785d2b2aaa8bd0c1cd5980bba8c799a417fdcecc7be5ba868e89647bfe",
		read:   founderFleetTimeRead,
	},
	{
		file: blindGo, name: "InvitationSecretChars",
		against: []string{founderGo},
		decides: "an invitation link's secret is 43 characters (invitationSecretChars)",
		digest:  "86fefae1c887ed7c32a0d8c451e2b5017c9eb3576a99b64d225c72392d5598fc",
		read:    founderRead,
	},
}

// TestMirroredEngineDeclarationsAreUnchanged holds every declaration in
// mirrored to the engine the suites run: one whose digest moved is a
// declaration somebody reads again against the operator file named, and one
// that is gone is a decision somebody finds again. The test fails until its new digest is
// recorded, so the read is made before the change lands, not when a seat
// first meets the difference.
func TestMirroredEngineDeclarationsAreUnchanged(t *testing.T) {
	source, version := openSource(t, enginetest.Source(t)), enginetest.Version(t)
	for i := range mirrored {
		if problem := mirrored[i].check(source, version); problem != "" {
			t.Error(problem)
		}
	}
}

// bootSteps is every function the engine's start is laid out in, and the steps
// each hands its context on to, in order: the list the boot windows add up. The
// rows above hold what a step waits for, not that the start takes no other one.
var bootSteps = []struct {
	file, name, until string
	steps             []string
}{
	{
		file: "internal/engine/run.go", name: "New", until: "engine_recovered",
		// refusedDuring (crewlet/crewlet#3495, read at its merge a2c7738169) is on the path of a start that
		// failed: it asks the other members which of them refuses what a start asks for, 4 s at most
		// (placeWait), and that start is over after it. So no window moves. Nor does one for startObjects
		// (filesFollowedRead) or followKeys (keysInUseRead), whose contexts are for what follows the files'
		// record and the company's keys beside the start.
		steps: []string{
			"OpenBackends", "releaseLastHolder", "holdEstate", "backends.Store.TakeUsageStart", "sizedByTheMachine", "nodememory.Declared",
			"e.custody.Start", "refusedDuring", "e.followKeys", "e.startDataView", "e.startAuthEvents", "e.armHistory", "e.armSteer",
			"e.armLiveRelay", "e.armPresence", "e.serveEstate", "e.takeCustody", "e.serveFleetBroker",
			"e.answerForNode", "e.startObjects", "e.startCore", "e.startRoutedDirectory",
		},
	},
	{
		file: backendsGo, name: "openNATS",
		steps: []string{
			"streamConfig", "overlaid", "openStream", "undeclaredBrokerLimit", "attachCoordination",
			"clearLeftConsumers", "openStore", "openKeys", "openObjects",
		},
	},
	{
		file: backendsGo, name: "openStream",
		steps: []string{
			"jetstream.Open", "dialLeases", "jetstream.Join", "dialLeases",
		},
	},
	{
		file: "internal/queue/jetstream/join.go", name: "Join",
		// Once: only a member of a cluster can hear that the others took it out, which is what has it
		// started over (server.embedded.forgets), and no pod's broker is one.
		steps: []string{
			"startsOver", "StartServer", "server.Client", "server.embedded.forgets",
		},
	},
}

// TestTheEnginesStartTakesTheStepsTheWindowsCount holds the boot windows to the
// start they add up: a step the engine puts on it, or moves, is one somebody
// reads for what it waits, since no row moves with a function nothing mirrors.
func TestTheEnginesStartTakesTheStepsTheWindowsCount(t *testing.T) {
	source, version := openSource(t, enginetest.Source(t)), enginetest.Version(t)
	for _, boot := range bootSteps {
		src, err := source.ReadFile(boot.file)
		if err != nil {
			t.Error(err)
			continue
		}
		steps, err := enginetest.Steps(boot.file, src, boot.name, boot.until)
		if err != nil {
			t.Error(err)
			continue
		}
		if !slices.Equal(steps, boot.steps) {
			t.Errorf("%s %s, in crewlet %s, takes the steps\n%q\nand the boot windows were counted over\n%q\n"+
				"Read what each step that is new or moved waits for, count it in each of %s, mirror what bounds it, "+
				"then record the steps in bootSteps in %s",
				boot.file, boot.name, version, steps, boot.steps, strings.Join(bootWindows, ", "), mirrorTable)
		}
	}
}

// openSource is the module source at dir, every read confined to it.
func openSource(t *testing.T, dir string) *os.Root {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = root.Close() })
	return root
}

// check is what is wrong with m in the crewlet module source at version, or
// nothing when the declaration there is the one that was read.
func (m *mirror) check(source *os.Root, version string) string {
	at := fmt.Sprintf("%s %s, in crewlet %s,", m.file, m.name, version)
	copies := strings.Join(m.against, ", ")
	src, err := source.ReadFile(m.file)
	if err == nil {
		var digest string
		if digest, err = enginetest.Fingerprint(m.file, src, m.name); err == nil {
			if digest == m.digest {
				return ""
			}
			return fmt.Sprintf("%s is not the declaration the operator's copies of it were read against, which copy "+
				"from it that %s. `git log -p %s..%s -- %s` in a crewlet checkout shows what changed since. Read it "+
				"against each of %s, make the operator follow it where it no longer does, then record digest %q "+
				"and read %q for it in %s",
				at, m.decides, gitRev(m.read), gitRev(version), m.file, copies, digest, version, mirrorTable)
		}
	}
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, enginetest.ErrNoDeclaration) {
		return fmt.Sprintf("%s is gone (%v), and the operator copies from it that %s. Find where the engine "+
			"decides that now, read it against each of %s, and name that declaration in %s in place of this one, "+
			"with any digest at first: the next run fails with the digest and version to record for it",
			at, err, m.decides, copies, mirrorTable)
	}
	return fmt.Sprintf("%s cannot be read: %v", at, err)
}

// pseudoRev is the commit a pseudo-version names: its last twelve hex digits,
// after the fourteen of its time, which every form of one ends in
// (v0.0.0-<time>-<commit>, v0.1.1-0.<time>-<commit> after a release,
// v0.2.0-rc.1.0.<time>-<commit> after a pre-release).
var pseudoRev = regexp.MustCompile(`[-.]\d{14}-([0-9a-f]{12})$`)

// gitRev is a crewlet module version as git names it: the commit of a
// pseudo-version, or the tag a release is.
func gitRev(version string) string {
	if m := pseudoRev.FindStringSubmatch(version); m != nil {
		return m[1]
	}
	return strings.TrimSuffix(version, "+incompatible")
}

// TestAMirroredDeclarationThatMovedFails holds check to its job, on a module
// source of its own: the function as read passes, and a digest that differs,
// a function the file no longer declares and a file that is gone each fail,
// naming the function, the operator file to read it against, and what to
// record.
func TestAMirroredDeclarationThatMovedFails(t *testing.T) {
	dir := t.TempDir()
	const file, decides = sandboxGo, "a pick"
	src := []byte("package engine\n\nfunc pick(n int) int { return n }\n")
	if err := os.MkdirAll(filepath.Join(dir, "internal", "engine"), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, filepath.FromSlash(file)), src, 0o600); err != nil {
		t.Fatal(err)
	}
	source := openSource(t, dir)
	digest, err := enginetest.Fingerprint(file, src, "pick")
	if err != nil {
		t.Fatal(err)
	}
	const version = "v0.1.1-0.20261011000000-0123456789ab"
	read := mirror{file: file, name: "pick", against: []string{headsGo, executorGo}, decides: decides,
		digest: digest, read: "v0.1.1-0.20261010000000-ba9876543210"}
	if problem := read.check(source, version); problem != "" {
		t.Fatalf("the function as read fails: %s", problem)
	}

	moved := read
	moved.digest = strings.Repeat("0", len(digest))
	gone := read
	gone.name = "choose"
	elsewhere := read
	elsewhere.file = "internal/engine/launch.go"
	for name, c := range map[string]struct {
		m    mirror
		want []string
	}{
		"a digest that differs": {moved, []string{
			file, "pick", "crewlet " + version, headsGo, executorGo, decides,
			"git log -p ba9876543210..0123456789ab -- " + file,
			fmt.Sprintf("record digest %q and read %q", digest, version), mirrorTable,
		}},
		"a function that is gone": {gone, []string{
			file, "choose", "is gone", headsGo, executorGo, decides, mirrorTable,
			"the digest and version to record",
		}},
		"a file that is gone": {elsewhere, []string{
			"internal/engine/launch.go", "is gone", headsGo, executorGo, mirrorTable,
		}},
	} {
		problem := c.m.check(source, version)
		if problem == "" {
			t.Errorf("%s passes", name)
			continue
		}
		for _, want := range c.want {
			if !strings.Contains(problem, want) {
				t.Errorf("%s fails with %q, which does not say %q", name, problem, want)
			}
		}
	}

	// Every form of pseudo-version names its commit, and a release its tag.
	const release, commit = "v0.2.0", "c298682e6417"
	for version, want := range map[string]string{
		release:                                      release,
		release + "+incompatible":                    release,
		release + "-rc.1":                            release + "-rc.1",
		"v0.0.0-20261011151308-" + commit:            commit,
		"v0.1.1-0.20261011151308-" + commit:          commit,
		release + "-rc.1.0.20261011151308-" + commit: commit,
	} {
		if got := gitRev(version); got != want {
			t.Errorf("gitRev(%s) = %s, want %s", version, got, want)
		}
	}
}
