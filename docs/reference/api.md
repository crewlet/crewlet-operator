# API Reference

## Packages
- [crewlet.ai/v1alpha1](#crewletaiv1alpha1)


## crewlet.ai/v1alpha1

Package v1alpha1 contains the v1alpha1 API of the crewlet.ai group: a
Crewlet company and its org chart as Kubernetes objects.

Each typed field maps onto one field of Crewlet's company document, which
its doc comment names; enum values are PascalCase here and Crewlet's own
spelling there. Engine tuning without a typed field passes through
Company.spec.engineConfig.

No field holds a credential. Every position Crewlet marks as a credential in
the company document is filled from a Secret through a SecretKeyReference or
a SecretReference (NamespacedSecretKeyReference and NamespacedSecretReference
on the cluster-scoped EngineClass), or, for a seat's account the engine
creates under an Integration with provisioning Engine, is a value the engine
mints into its own store (ProvisionedCredential). docs/concepts/credentials.md
in the repository maps every position to its field.


### Resource Types
- [Company](#company)
- [EngineClass](#engineclass)
- [Integration](#integration)
- [LLMProvider](#llmprovider)
- [MCPServer](#mcpserver)
- [Schedule](#schedule)
- [Seat](#seat)
- [Unit](#unit)



#### APIExposure



APIExposure is how a company's engine API is reached. Every request needs
a credential, but for the probes, the vendors' webhooks and a box's
per-run endpoints: a person's session, signed in at the dashboard, or a
bearer token, such as the one the operator generates per company and
publishes in a Secret named by the Company's status.apiAccessSecretRef.

_Validation:_
- MinProperties: 1

_Appears in:_
- [ExposureSettings](#exposuresettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mode` _[APIExposureMode](#apiexposuremode)_ | mode is how the API is reached. | ClusterInternal | Enum: [ClusterInternal Gateway Ingress] <br />Optional: \{\} <br /> |
| `gateway` _[GatewayExposure](#gatewayexposure)_ | gateway is the Gateways to attach to, for mode Gateway. |  | Optional: \{\} <br /> |
| `ingress` _[IngressExposure](#ingressexposure)_ | ingress is the Ingress settings, for mode Ingress. |  | Optional: \{\} <br /> |
| `hostname` _string_ | hostname is the API's host name, as a template with the variables and<br />rules of webhooks.hostname, and one rule more.<br />It is also where a browser reaches the engine (the Company's<br />status.endpoints.dashboardBaseURL, unless the Company states its own),<br />and an origin the engine accepts a person's write from, and Crewlet<br />refuses to start on a browser's address whose host ends in a label<br />that is a number: a browser reads such a host as an IPv4 address and<br />rewrites it before it sends it. So its last label may not be one<br />(\{\{uid\}\}.123, \{\{uid\}\}.0x1f). A last<br />label a variable fills is a number only for some Companies: one whose<br />namespace is a number (4711, 0x1f) under \{\{name\}\}.\{\{namespace\}\}, or<br />whose namespace or name makes one with the template's own characters<br />beside it (\{\{uid\}\}.0x\{\{name\}\} for a Company named cafe; a Company's<br />name begins with a letter, so it is never a number alone). That<br />Company's engine is held back, with RuntimeReady=False AddressRefused,<br />rather than started to refuse. Ending the template in a domain of your<br />own, as in \{\{name\}\}.\{\{namespace\}\}.crewlet.example.com, leaves it to no<br />Company. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### APIExposureMode

_Underlying type:_ _string_

APIExposureMode is how a company's engine API is reached from outside its
namespace.

_Validation:_
- Enum: [ClusterInternal Gateway Ingress]

_Appears in:_
- [APIExposure](#apiexposure)

| Field | Description |
| --- | --- |
| `ClusterInternal` | APIExposureClusterInternal reaches the API only through the company's<br />Service, from inside the cluster.<br /> |
| `Gateway` | APIExposureGateway also routes a host name to the API with an<br />HTTPRoute. Attach it to an internal Gateway: the API includes the<br />company's configuration and secret store.<br /> |
| `Ingress` | APIExposureIngress does the same with an Ingress.<br /> |


#### APITokensStatus



APITokensStatus is which API tokens the engine's data pods admit.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyStatus](#companystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `className` _string_ | className is the EngineClass the template's crewlet.yaml was written<br />under. Withdrawal is judged by its mode while the Company is not<br />accepted, whatever spec.engineClassName names then. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `template` _[TokenDigest](#tokendigest) array_ | template are the tokens of the crewlet.yaml the operator last wrote<br />into the data pods' template. |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `previous` _[TokenDigest](#tokendigest) array_ | previous are the tokens of an earlier crewlet.yaml that a data pod not<br />yet rolled onto the template may still admit. Empty once every data<br />pod runs the template; never cut short (RuntimeReady=False, TokenRecordFull). |  | MaxItems: 16 <br />Optional: \{\} <br /> |


#### AWSIntegration



AWSIntegration connects a company's AWS account, in which the engine gives
each agent Seat whose spec.integrations.aws is enabled its own IAM role, at
that seat's level, through the provisioner role of one CloudFormation stack
the engine renders. The engine signs in through IAM Roles Anywhere with the
certificate authority this Integration references, and issues each agent's
session when a run or a tool needs it, so no AWS credential is stored. It
maps onto Crewlet's integrations.aws, so the Integration's provisioning is
Engine. AWS delivers nothing to the engine: the Integration has no webhook.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `slug` _string_ | slug is the short name every Crewlet name in the account carries, as<br />crewlet-<slug>: the stack, its roles and its policies. It cannot change<br />once the stack exists. Crewlet's `provisioning.slug`. |  | MaxLength: 20 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([a-z0-9-]\{0,18\}[a-z0-9])?$` <br />Required: \{\} <br /> |
| `homeRegion` _string_ | homeRegion is the Region code the stack, its trust anchor and its<br />profiles live in, such as eu-west-1, where the engine signs in.<br />Crewlet's `provisioning.home_region`. |  | MaxLength: 32 <br />MinLength: 6 <br />Pattern: `^[a-z]\{2\}(-gov)?-[a-z]+-[0-9]$` <br />Required: \{\} <br /> |
| `regions` _string array_ | regions are the Region codes agents may work in; the stack's<br />permissions boundary refuses them every other Region, global services<br />aside. Unset is the home Region and us-east-1. A changed list reaches<br />AWS when the stack is deployed again. Crewlet's `provisioning.regions`. |  | MaxItems: 64 <br />items:MaxLength: 32 <br />items:MinLength: 6 <br />items:Pattern: `^[a-z]\{2\}(-gov)?-[a-z]+-[0-9]$` <br />Optional: \{\} <br /> |
| `iamRead` _boolean_ | iamRead lets every agent that is on read the account's IAM users,<br />groups, roles and policies. Unset is false, since it shows the people<br />in the account. Crewlet's `provisioning.iam_read`. |  | Optional: \{\} <br /> |
| `atlasRead` _boolean_ | atlasRead adds a read-only role for the atlas to the stack the engine<br />renders, which the engine signs in as to list what the account runs:<br />its Regions in use, instances, databases, load balancers, queues,<br />bucket names and public DNS. Unset is false. Changing it changes the<br />stack: deploy it again, and set connection to the output it prints,<br />which holds two more ARNs while this is true. No agent depends on it.<br />Crewlet's `provisioning.atlas_read`. |  | Optional: \{\} <br /> |
| `certificateAuthoritySecretRef` _[SecretKeyReference](#secretkeyreference)_ | certificateAuthoritySecretRef is the Secret key holding the engine's<br />certificate authority: its P-256 private key (an EC PRIVATE KEY PEM<br />block), then its self-signed CA certificate, whose common name matches<br />crewlet-[a-z0-9-]\{1,53\}. The stack's trust anchor holds only the<br />certificate; the key can sign in as the provisioner. Crewlet's<br />`provisioning.certificate_authority`, a credential position. |  | Required: \{\} <br /> |
| `connection` _string_ | connection is the stack's CrewletConnection output, as the stack<br />prints it: the trust anchor, the provisioner's profile and role, the<br />agents' profile and the broker role, then the atlas's profile and role<br />where the stack holds them (atlasRead), joined by commas with no space.<br />The engine checks that they are one stack's, in one account, with the<br />trust anchor and profiles in the home Region. Until it is set, no<br />agent's role is made. Crewlet's `provisioning.connection`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Pattern: `^arn:aws[a-z-]*:rolesanywhere:[a-z0-9-]+:[0-9]\{12\}:trust-anchor/[0-9a-f-]\{36\},arn:aws[a-z-]*:rolesanywhere:[a-z0-9-]+:[0-9]\{12\}:profile/[0-9a-f-]\{36\},arn:aws[a-z-]*:iam::[0-9]\{12\}:role/crewlet/[a-z0-9-]+/crewlet-[a-z0-9-]+-provisioner,arn:aws[a-z-]*:rolesanywhere:[a-z0-9-]+:[0-9]\{12\}:profile/[0-9a-f-]\{36\},arn:aws[a-z-]*:iam::[0-9]\{12\}:role/crewlet/[a-z0-9-]+/crewlet-[a-z0-9-]+-broker(,arn:aws[a-z-]*:rolesanywhere:[a-z0-9-]+:[0-9]\{12\}:profile/[0-9a-f-]\{36\},arn:aws[a-z-]*:iam::[0-9]\{12\}:role/crewlet/[a-z0-9-]+/crewlet-[a-z0-9-]+-atlas)?$` <br />Optional: \{\} <br /> |


#### AWSLevel

_Underlying type:_ _string_

AWSLevel is what a seat's IAM role may do in the company's account. It maps
onto Crewlet's level (Read `read`, Operate `operate`, Administer
`administer`), least access first; a level attaches its own policy and
every lower one. Read describes and lists, with no object, parameter or
secret contents; Operate adds starting, stopping, scaling, invoking and S3
object reads and writes; Administer adds managing those services whole,
which can leave access behind, and granting it needs a fresh sign-in on the
dashboard.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [AWSSeatIntegration](#awsseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### AWSSeatIntegration



AWSSeatIntegration is a seat's own IAM role in the company's AWS account. It
maps onto Crewlet's role integrations.aws and needs the company's AWS
Integration, under which the engine makes the role and attaches its level's
policies. The engine issues the seat's session when a run or a tool needs
it and never stores it, so no Seat names an AWS credential.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat has its own IAM role. False attaches AWS's<br />AWSDenyAll policy and detaches its levels; the role and its CloudTrail<br />history stay. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[AWSLevel](#awslevel)_ | level is what the role may do. Unset is Read. Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |


#### AccessTokenPolicy

_Underlying type:_ _string_

AccessTokenPolicy is whether a class's companies get an access token for
their consumers.

_Validation:_
- Enum: [Publish None]

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description |
| --- | --- |
| `Publish` | AccessTokenPublish mints an access token per company, which holds<br />Crewlet's admin grant, and publishes it in the Secret the Company's<br />status.apiAccessSecretRef names.<br /> |
| `None` | AccessTokenNone mints no access token and publishes none: the engine<br />knows the operator's own token alone.<br /> |


#### AdMobIntegration



AdMobIntegration lets agent seats read and change the company's AdMob app
monetization through the engine's tools. Google refuses service accounts at
AdMob, so a person who manages the AdMob account signs in with Google once,
on the engine's dashboard, as the company's own OAuth client: its oauth, or
else the Google Cloud Integration's signInClient. The engine seals and
renews that grant and makes every agent's call through it, held to the
seat's level and accounts. It maps onto Crewlet's integrations.admob, which
it turns on, and needs no Google Cloud Integration where it names its own
oauth. The grant never reaches the document: the one credential here is the
OAuth client's secret. The engine creates nothing at AdMob for a seat and
AdMob delivers nothing to the engine, so the Integration's provisioning is
External and it has no webhook. An empty block is a setting of its own:
every account, signed in as signInClient.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `oauth` _[GoogleOAuthClient](#googleoauthclient)_ | oauth is the OAuth client the AdMob sign-in alone is made as, a Web<br />application in a Google Cloud project the company controls, in place of<br />the Google Cloud Integration's signInClient. Unset, AdMob signs in as<br />signInClient; with neither, the engine's dry run refuses the block,<br />Invalid on this Integration. The AdSense Integration may name the same<br />client. Crewlet's `oauth`. |  | Optional: \{\} <br /> |
| `accounts` _string array_ | accounts are the AdMob publisher IDs agents may be given, such as<br />pub-1234567890123456, each once. Unset is every account the person who<br />signs in reaches. Crewlet's `accounts`. |  | MaxItems: 50 <br />items:MaxLength: 20 <br />items:MinLength: 20 <br />items:Pattern: `^pub-[0-9]\{16\}$` <br />Optional: \{\} <br /> |
| `approverRefs` _[LocalObjectReference](#localobjectreference) array_ | approverRefs name the Human Seats, in this namespace, an agent's held<br />acts, the changes that cannot be undone, are routed to first. Only an<br />administrator answers one, at a fresh sign-in; unset asks every<br />administrator. Crewlet's `approvers`, which names a seat by its handle. |  | MaxItems: 64 <br />Optional: \{\} <br /> |


#### AdMobLevel

_Underlying type:_ _string_

AdMobLevel is what a seat may do in each of its AdMob accounts, least access
first. It maps onto Crewlet's level (Read `read`, Operate `operate`,
Administer `administer`). Read reads accounts, apps, ad units, mediation and
the reports, changing nothing; Operate adds creating apps, ad units and ad
unit mappings and changing mediation groups and A/B experiments, at once and
recorded; Administer adds asking an administrator to approve each change that
cannot be undone, such as linking an app to its store listing or removing a
mediation line. Raised on the dashboard, Operate and Administer ask for a
fresh sign-in there; at either, the company's Google sign-in is made again
to allow changes. The role of the person who signed in is AdMob's own
ceiling beside the level, for every seat alike.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [AdMobSeatIntegration](#admobseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### AdMobSeatIntegration



AdMobSeatIntegration is a seat's access to the company's AdMob accounts. It
maps onto Crewlet's role integrations.admob and needs the company's AdMob
Integration. Every seat's call goes as the one grant a person signed in
with, so nothing at Google tells two seats apart: the engine holds each call
to the seat's level and accounts before Google is asked, and no Seat names
an AdMob credential.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat may reach AdMob. False takes its access<br />away at once. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[AdMobLevel](#admoblevel)_ | level is what the seat may do in each of its accounts. Unset is Read.<br />Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |
| `accounts` _string array_ | accounts are the AdMob publisher IDs the seat may reach, such as<br />pub-1234567890123456, each within the AdMob Integration's accounts<br />where it lists them: Crewlet refuses another, which the engine's dry<br />run reports as Invalid on the Seat. Required while the seat is on. At<br />most 50, the Integration's own bound, held here where it lists none.<br />Crewlet's `accounts`. |  | MaxItems: 50 <br />items:MaxLength: 20 <br />items:MinLength: 20 <br />items:Pattern: `^pub-[0-9]\{16\}$` <br />Optional: \{\} <br /> |


#### AdSenseIntegration



AdSenseIntegration lets agent seats read and change the company's AdSense
website monetization through the engine's tools. Google refuses service
accounts at AdSense, so a person who manages the AdSense account signs in
with Google once, on the engine's dashboard, as the company's own OAuth
client: its oauth, or else the Google Cloud Integration's signInClient. The
engine seals and renews that grant and makes every agent's call through it,
held to the seat's level and accounts. It maps onto Crewlet's
integrations.adsense, which it turns on, and needs no Google Cloud
Integration where it names its own oauth. The grant never reaches the
document: the one credential here is the OAuth client's secret, which
AdMob's may share. The engine creates nothing at AdSense for a seat and
AdSense delivers nothing to the engine, so the Integration's provisioning is
External and it has no webhook. An empty block is a setting of its own:
every account, signed in as signInClient.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `oauth` _[GoogleOAuthClient](#googleoauthclient)_ | oauth is the OAuth client the AdSense sign-in alone is made as, a Web<br />application in a Google Cloud project the company controls, in place of<br />the Google Cloud Integration's signInClient. Unset, AdSense signs in as<br />signInClient; with neither, the engine's dry run refuses the block,<br />Invalid on this Integration. The AdMob Integration may name the same<br />client. Crewlet's `oauth`. |  | Optional: \{\} <br /> |
| `accounts` _string array_ | accounts are the AdSense publisher IDs agents may be given, such as<br />pub-1234567890123456, each once. Unset is every account the person who<br />signs in reaches. Crewlet's `accounts`. |  | MaxItems: 50 <br />items:MaxLength: 20 <br />items:MinLength: 20 <br />items:Pattern: `^pub-[0-9]\{16\}$` <br />Optional: \{\} <br /> |
| `approverRefs` _[LocalObjectReference](#localobjectreference) array_ | approverRefs name the Human Seats, in this namespace, an agent's held<br />acts, the changes visitors see and those that cannot be undone, are<br />routed to first. Only an administrator answers one, at a fresh<br />sign-in; unset asks every administrator. Crewlet's `approvers`, which<br />names a seat by its handle. |  | MaxItems: 64 <br />Optional: \{\} <br /> |


#### AdSenseLevel

_Underlying type:_ _string_

AdSenseLevel is what a seat may do in each of its AdSense accounts, least
access first. It maps onto Crewlet's level (Read `read`, Operate `operate`,
Administer `administer`). Read reads accounts, sites, ad clients, ad units,
channels, alerts, policy issues, payments, ad code and the reports, changing
nothing; Operate adds creating ad units and custom channels and renaming,
archiving or turning them on, at once and recorded, and asking an
administrator to approve each change visitors see, a live ad unit's size or
type or a platform site's review; Administer adds asking an administrator to
approve each change that cannot be undone or sets up accounts, such as
deleting a custom channel or moving a site to another revenue group. Raised
on the dashboard, Operate and Administer ask for a fresh sign-in there; at
either, the company's Google sign-in is made again to allow changes.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [AdSenseSeatIntegration](#adsenseseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### AdSenseSeatIntegration



AdSenseSeatIntegration is a seat's access to the company's AdSense accounts.
It maps onto Crewlet's role integrations.adsense and needs the company's
AdSense Integration. Every seat's call goes as the one grant a person signed
in with, so nothing at Google tells two seats apart: the engine holds each
call to the seat's level and accounts before Google is asked, and no Seat
names an AdSense credential.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat may reach AdSense. False takes its access<br />away at once. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[AdSenseLevel](#adsenselevel)_ | level is what the seat may do in each of its accounts. Unset is Read.<br />Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |
| `accounts` _string array_ | accounts are the AdSense publisher IDs the seat may reach, such as<br />pub-1234567890123456, each within the AdSense Integration's accounts<br />where it lists them: Crewlet refuses another, which the engine's dry<br />run reports as Invalid on the Seat. Required while the seat is on. At<br />most 50, the Integration's own bound, held here where it lists none.<br />Crewlet's `accounts`. |  | MaxItems: 50 <br />items:MaxLength: 20 <br />items:MinLength: 20 <br />items:Pattern: `^pub-[0-9]\{16\}$` <br />Optional: \{\} <br /> |


#### AnswerFormat

_Underlying type:_ _string_

AnswerFormat is how Ask Crewlet lays an answer out. It maps onto Crewlet's
assistant.instructions.format (Lead is `lead`, Lists `lists`, TLDR `tldr`).

_Validation:_
- Enum: [Lead Lists TLDR]

_Appears in:_
- [AssistantInstructions](#assistantinstructions)

| Field | Description |
| --- | --- |
| `Lead` | AnswerFormatLead puts the answer first, in plain sentences.<br /> |
| `Lists` | AnswerFormatLists uses bullets and tables where they help.<br /> |
| `TLDR` | AnswerFormatTLDR opens with a one-line TL;DR.<br /> |


#### AnswerLength

_Underlying type:_ _string_

AnswerLength is how long Ask Crewlet's answers run. It maps onto Crewlet's
assistant.instructions.length (Brief is `brief`, Balanced `balanced`,
Detailed `detailed`).

_Validation:_
- Enum: [Brief Balanced Detailed]

_Appears in:_
- [AssistantInstructions](#assistantinstructions)

| Field | Description |
| --- | --- |
| `Brief` | AnswerLengthBrief is a few sentences.<br /> |
| `Balanced` | AnswerLengthBalanced is a short paragraph or list.<br /> |
| `Detailed` | AnswerLengthDetailed adds the reasons and relevant detail.<br /> |


#### AppStoreConnectConnection



AppStoreConnectConnection is one App Store Connect team: the issuer its
agents' keys sign in with. It maps onto one entry of Crewlet's connections.



_Appears in:_
- [AppStoreConnectIntegration](#appstoreconnectintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the connection's id, by which a call that names no app names<br />its team where the company connects several: lowercase letters, digits<br />and hyphens, starting with a letter. Crewlet's key of the entry in<br />`connections`. |  | MaxLength: 32 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9-]\{0,31\}$` <br />Required: \{\} <br /> |
| `issuerID` _string_ | issuerID is the team's issuer ID, a UUID shown above the keys on Users<br />and Access, Integrations, App Store Connect API. Crewlet's<br />`issuer_id`. |  | MaxLength: 36 <br />MinLength: 36 <br />Pattern: `^[0-9a-fA-F]\{8\}-[0-9a-fA-F]\{4\}-[0-9a-fA-F]\{4\}-[0-9a-fA-F]\{4\}-[0-9a-fA-F]\{12\}$` <br />Required: \{\} <br /> |


#### AppStoreConnectIntegration



AppStoreConnectIntegration connects a company's App Store Connect teams.
Each agent signs every call it makes through Crewlet's own tools with its
own verified team key, which a person hands in on the integration's Agents
tab in the engine's dashboard; the company holds no key, so the Integration
names only each team's issuer, and its provisioning stays unset. A Seat's
apps are chosen among the apps of the connected teams. It maps onto
Crewlet's integrations.app_store_connect, which it turns on. App Store
Connect delivers nothing to the engine: the Integration has no webhook.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `approverRefs` _[LocalObjectReference](#localobjectreference) array_ | approverRefs name the Human Seats asked first about a reply, a<br />submission, a price or an account change an agent asks for. Only an<br />administrator answers, at a fresh sign-in; unset asks every<br />administrator. Crewlet's `approvers`, which names a Seat by its handle;<br />the engine's dry run refuses an Agent seat. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `connections` _[AppStoreConnectConnection](#appstoreconnectconnection) array_ | connections are the teams the agents work in, each under its name.<br />Crewlet's `connections`, a mapping keyed by the name. |  | MaxItems: 16 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### AppStoreConnectLevel

_Underlying type:_ _string_

AppStoreConnectLevel is what a seat may do through the engine's App Store
Connect tools on its apps, least access first. It maps onto Crewlet's level
(Read `read`, Operate `operate`, Administer `administer`). Read reads apps,
listings, reviews, TestFlight and reports; Operate adds changes nobody
outside the team sees at once (drafts, internal testing), and asking an
administrator for anything customers or external testers see; Administer
adds asking for the account changes and deletes the seat's own key may make
(certificates, devices, profiles). A change only Apple's Admin role may make
is refused: Crewlet holds no Admin key, so a person makes it in App Store
Connect.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [AppStoreConnectSeatIntegration](#appstoreconnectseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### AppStoreConnectSeatIntegration



AppStoreConnectSeatIntegration is a seat's access to App Store Connect. It
maps onto Crewlet's role integrations.app_store_connect and needs the
company's App Store Connect Integration. The engine signs each call the seat
asks for, within its level and apps, with the seat's own team key: a person
makes it at Apple with the role the level needs and hands it in with Set up
identity on the integration's Agents tab in the engine's dashboard, which
seals it, so no Secret holds it. Until the engine has verified the key, the
seat makes no call. A call customers or external testers would see, or an
account change, is held for an administrator.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat may use App Store Connect through the<br />engine's tools. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[AppStoreConnectLevel](#appstoreconnectlevel)_ | level is what the seat may do on its apps. Unset is Read. Crewlet's<br />`level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |
| `apps` _string array_ | apps are the Apple IDs, each the app's digits, of the apps the seat<br />may touch, in the team its own key is in. Required while the seat is<br />on. Crewlet's `apps`. |  | MaxItems: 128 <br />items:MaxLength: 20 <br />items:MinLength: 1 <br />items:Pattern: `^[0-9]+$` <br />Optional: \{\} <br /> |
| `teamResources` _boolean_ | teamResources lets the seat reach, within its level, the team's<br />resources no app owns: users, devices, certificates, profiles, sandbox<br />testers and reports across apps. Unset is false. Crewlet's<br />`team_resources`. |  | Optional: \{\} <br /> |


#### AppleAdsConnection



AppleAdsConnection is one Apple Ads API user: its organization, the client
credentials Apple shows under Account Settings, API, and its private key.
It maps onto one entry of Crewlet's connections.



_Appears in:_
- [AppleAdsIntegration](#appleadsintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the connection's id: lowercase letters, digits and hyphens,<br />starting with a letter. Crewlet's key of the entry in `connections`. |  | MaxLength: 32 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9-]\{0,31\}$` <br />Required: \{\} <br /> |
| `orgID` _string_ | orgID is the organization's ID, its digits, shown beside the account<br />name in Apple Ads. When set, the engine checks that the API user<br />answers it. Crewlet's `org_id`. |  | MaxLength: 20 <br />MinLength: 1 <br />Pattern: `^[0-9]+$` <br />Optional: \{\} <br /> |
| `clientID` _string_ | clientID is the API user's client ID, SEARCHADS. followed by an<br />identifier, shown under Account Settings, API once its public key is<br />uploaded. No two connections share one. Crewlet's `client_id`. |  | MaxLength: 74 <br />MinLength: 11 <br />Pattern: `^SEARCHADS\.[0-9A-Za-z-]+$` <br />Required: \{\} <br /> |
| `teamID` _string_ | teamID is the API user's team ID, SEARCHADS. followed by an<br />identifier, shown beside the client ID. Crewlet's `team_id`. |  | MaxLength: 74 <br />MinLength: 11 <br />Pattern: `^SEARCHADS\.[0-9A-Za-z-]+$` <br />Required: \{\} <br /> |
| `keyID` _string_ | keyID is the uploaded public key's ID, shown beside the client ID: one<br />word, as Apple shows it. Crewlet's `key_id`. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[^\s]+$` <br />Required: \{\} <br /> |
| `privateKeySecretRef` _[SecretKeyReference](#secretkeyreference)_ | privateKeySecretRef is the Secret key holding the API user's private<br />key whose public half was uploaded: the PEM block from BEGIN EC<br />PRIVATE KEY to END EC PRIVATE KEY that openssl ecparam wrote, or the<br />same P-256 key as one PKCS#8 block. Apple keeps no copy. No other field<br />of the company may reference the same Secret key: the engine's dry run<br />refuses one. Crewlet's `private_key`, a credential position. |  | Required: \{\} <br /> |


#### AppleAdsIntegration



AppleAdsIntegration connects a company's Apple Ads organizations through
the Apple Ads Platform API. The engine holds each API user's private key
and makes every call for the agents through Crewlet's own tools. No seat
holds a key or a token and no account is made for one, so the
Integration's provisioning stays unset. It maps onto Crewlet's
integrations.apple_ads, which it turns on. Apple Ads delivers nothing to the
engine: the Integration has no webhook.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `approverRefs` _[LocalObjectReference](#localobjectreference) array_ | approverRefs name the Human Seats asked first about a spend, a<br />creative or an account change an agent asks for. Only an<br />administrator answers, at a fresh sign-in; unset asks every<br />administrator. Crewlet's `approvers`, which names a Seat by its handle;<br />the engine's dry run refuses an Agent seat. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `adAccounts` _string array_ | adAccounts are the IDs, each the ad account's digits, of the ad<br />accounts agents may be given; every Seat's adAccounts are among them.<br />Unset is every ad account the connections' API users reach. Crewlet's<br />`ad_accounts`. |  | MaxItems: 200 <br />items:MaxLength: 20 <br />items:MinLength: 1 <br />items:Pattern: `^[0-9]+$` <br />Optional: \{\} <br /> |
| `connections` _[AppleAdsConnection](#appleadsconnection) array_ | connections are the API users the engine signs in as, each under its<br />name. Crewlet's `connections`, a mapping keyed by the name. |  | MaxItems: 16 <br />MinItems: 1 <br />Required: \{\} <br /> |
| `spend` _[GrowthSpend](#growthspend)_ | spend caps each ad account's daily capacity, in its own currency. An<br />ad account without both caps refuses every spend call. Crewlet's<br />`spend`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### AppleAdsLevel

_Underlying type:_ _string_

AppleAdsLevel is what a seat may do through the engine's Apple Ads tools on
its ad accounts, least access first. It maps onto Crewlet's level (Read
`read`, Operate `operate`, Administer `administer`). Read reads campaigns,
ad groups, keywords, ads, creatives and reports; Operate adds, at once, a
change that raises no spend and publishes nothing (a pause, a lowered
budget or bid, a negative keyword), and asking an administrator for any
spend or creative customers see; Administer adds asking for ad account
changes and deletes.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [AppleAdsSeatIntegration](#appleadsseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### AppleAdsSeatIntegration



AppleAdsSeatIntegration is a seat's access to Apple Ads. It maps onto
Crewlet's role integrations.apple_ads and needs the company's Apple Ads
Integration. The seat holds no key or token: the engine makes each call the
seat asks for with the company's API users, within its level and ad
accounts, and holds a spend, a creative customers see or an account change
for an administrator.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat may use Apple Ads through the engine's<br />tools. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[AppleAdsLevel](#appleadslevel)_ | level is what the seat may do on its ad accounts. Unset is Read.<br />Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |
| `adAccounts` _string array_ | adAccounts are the IDs, each the ad account's digits, of the ad<br />accounts the seat may touch, among the Integration's adAccounts where<br />it lists them: the engine's dry run refuses another. Required while the<br />seat is on. Crewlet's `ad_accounts`. |  | MaxItems: 200 <br />items:MaxLength: 20 <br />items:MinLength: 1 <br />items:Pattern: `^[0-9]+$` <br />Optional: \{\} <br /> |


#### AppliedObjectCounts



AppliedObjectCounts is how many objects of each kind the applied revision
was rendered from.

_Validation:_
- MinProperties: 1

_Appears in:_
- [ConfigStatus](#configstatus)
- [UnconfirmedRevision](#unconfirmedrevision)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `units` _integer_ | units is the number of Units. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `seats` _integer_ | seats is the number of Seats. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `llmProviders` _integer_ | llmProviders is the number of model providers, platform providers<br />included. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `mcpServers` _integer_ | mcpServers is the number of MCPServers. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `integrations` _integer_ | integrations is the number of Integrations. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `schedules` _integer_ | schedules is the number of Schedules. |  | Minimum: 0 <br />Optional: \{\} <br /> |


#### ArtifactExposure



ArtifactExposure is how browsers reach the engine's artifact listener
(Crewlet's api.artifacts), which serves artifacts and nothing else. Crewlet
refuses it over plain http on a routable host, so a route serves https only.

_Validation:_
- MinProperties: 1

_Appears in:_
- [ExposureSettings](#exposuresettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mode` _[ArtifactExposureMode](#artifactexposuremode)_ | mode is how the artifact origin is reached. | None | Enum: [None Gateway Ingress External] <br />Optional: \{\} <br /> |
| `gateway` _[GatewayExposure](#gatewayexposure)_ | gateway is the Gateways to attach to, for mode Gateway; a listener the<br />route attaches to must be HTTPS. |  | Optional: \{\} <br /> |
| `ingress` _[IngressExposure](#ingressexposure)_ | ingress is the Ingress settings, for mode Ingress; tls is required. |  | Optional: \{\} <br /> |
| `external` _[ExternalExposure](#externalexposure)_ | external is where the forwarder runs, for mode External. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `hostname` _string_ | hostname is the artifact origin's host name, a template with the<br />variables and rules of api.hostname. Use a registrable domain of its<br />own: on the dashboard's site Crewlet serves every artifact opaque. |  | MaxLength: 200 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `origins` _[ArtifactOrigins](#artifactorigins)_ | origins is PerArtifact (unset), where the route takes *.<hostname>, or<br />Shared, where it takes <hostname>. |  | Enum: [PerArtifact Shared] <br />Optional: \{\} <br /> |


#### ArtifactExposureMode

_Underlying type:_ _string_

ArtifactExposureMode is how browsers reach a company's artifact origin.

_Validation:_
- Enum: [None Gateway Ingress External]

_Appears in:_
- [ArtifactExposure](#artifactexposure)

| Field | Description |
| --- | --- |
| `None` | ArtifactExposureNone routes nothing; the Company may state an address<br />(spec.exposure.artifactsBaseURL).<br /> |
| `Gateway` | ArtifactExposureGateway routes the artifact hosts with an HTTPRoute.<br /> |
| `Ingress` | ArtifactExposureIngress does the same with an Ingress.<br /> |
| `External` | ArtifactExposureExternal creates no route: something outside the<br />operator (a tunnel, a router of your own) forwards browsers to the<br />artifacts port of the engine's Service, and each Company states the<br />address it is reached on in spec.exposure.artifactsBaseURL.<br /> |


#### ArtifactOrigins

_Underlying type:_ _string_

ArtifactOrigins is how artifacts are kept apart in a browser.

_Validation:_
- Enum: [PerArtifact Shared]

_Appears in:_
- [ArtifactExposure](#artifactexposure)

| Field | Description |
| --- | --- |
| `PerArtifact` | ArtifactOriginsPerArtifact gives each artifact a host under the route's<br />host name: its own origin, which needs a wildcard DNS name and certificate.<br /> |
| `Shared` | ArtifactOriginsShared serves every artifact from one host, each with an<br />opaque origin and no browser storage.<br /> |


#### AssistantInstructions



AssistantInstructions is standing guidance on how Ask Crewlet writes. It
shapes tone, length and layout only: Crewlet places it below its own rules,
and enforces every permission and approval whatever it says. It maps onto
Crewlet's assistant.instructions, each field onto the field it names.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyAssistant](#companyassistant)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `length` _[AnswerLength](#answerlength)_ | length is how long answers run: Brief (a few sentences), Balanced (a<br />short paragraph or list) or Detailed (the reasons and relevant detail<br />too). Unset, answers are as short as each question allows. Crewlet's<br />`length`. |  | Enum: [Brief Balanced Detailed] <br />Optional: \{\} <br /> |
| `format` _[AnswerFormat](#answerformat)_ | format is how answers are laid out: Lead (the answer first, in plain<br />sentences), Lists (bullets and tables where they help) or TLDR (a<br />one-line TL;DR first). Unset, the answer comes first, with lists and<br />tables only where they carry structure. Crewlet's `format`. |  | Enum: [Lead Lists TLDR] <br />Optional: \{\} <br /> |
| `text` _string_ | text is anything else about how Ask Crewlet writes, in the company's<br />own words: tone, terms to use or avoid, structure. At most 1000<br />characters. It reaches the prompt of every answer, so Crewlet refuses<br />a text holding what looks like a credential in the dry run before<br />every apply, reported on the Company, without repeating it. Crewlet's<br />`text`. |  | MaxLength: 1000 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### AtlasSettings



AtlasSettings is the company's policy over its atlas, the map and catalogue
of what the company runs on: how long its history is kept, how often each
connected integration's vendor is read whole for it, and whether its agents
record in it. It maps onto Crewlet's atlas block. The atlas itself is never
declared here.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `retentionSeconds` _integer_ | retentionSeconds is how long the atlas keeps its history: a value<br />somebody replaced, and an entry a person retired that nothing has<br />reported since. What the atlas holds now never expires. Crewlet keeps<br />the horizon in whole days, so it is a whole number of days in seconds,<br />from 90 days (7776000) to 3650 days (315360000). Unset takes Crewlet's<br />default of 400 days. Crewlet's `atlas.retention_days`, which is this<br />divided by 86400. |  | Maximum: 3.1536e+08 <br />Minimum: 7.776e+06 <br />Optional: \{\} <br /> |
| `refreshIntervalSeconds` _integer_ | refreshIntervalSeconds is how often each connected integration's<br />vendor is read whole for the atlas, in seconds. Crewlet refuses an<br />interval under 300: a read shares the credential's rate-limit window<br />with the integration reconcile loop, and an unchanged read writes<br />nothing anyway. Unset takes Crewlet's default of 3600. Crewlet's<br />`atlas.refresh_interval_seconds`. |  | Minimum: 300 <br />Optional: \{\} <br /> |
| `agentRecords` _boolean_ | agentRecords is whether the company's agents record in the atlas what<br />a tool call of their own turn showed them, and dispute what it holds.<br />false stops both; what agents recorded before stays until a person<br />retires it. Unset takes Crewlet's default, which is on. Crewlet's<br />`atlas.agent_records`. |  | Optional: \{\} <br /> |
| `ownerWakes` _boolean_ | ownerWakes is whether the agent seat that owns an atlas entry is woken<br />when the entry drifts: its health turns to alerting, or its sources<br />come to disagree. Crewlet wakes a seat at most once an entry a day.<br />false wakes nobody; the entry still waits in the atlas's Review. Unset<br />takes Crewlet's default, which is on. Crewlet's `atlas.owner_wakes`. |  | Optional: \{\} <br /> |


#### AtlassianIntegration



AtlassianIntegration connects a company's Atlassian Cloud organization, in
which the engine creates a service account for each agent seat, grants it
the company's Jira and Confluence sites, and mints its API token. It maps
onto Crewlet's integrations.atlassian. Each seat names the minted token and
the account's address as provisioned values of its MCPServer named
atlassian, so the Integration's provisioning is Engine. A Data Center
deployment has no organization; its accounts are made by hand and each
seat's token comes from a Secret.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `orgID` _string_ | orgID is the organization's id, from admin.atlassian.com. Crewlet's<br />`org_id`. |  | MaxLength: 64 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9-]+$` <br />Required: \{\} <br /> |
| `apiKeySecretRef` _[SecretKeyReference](#secretkeyreference)_ | apiKeySecretRef is the Secret key holding an organization API key<br />created without scopes: Atlassian refuses a scoped key the call that<br />creates an account. Crewlet's `api_key`, a credential position. |  | Required: \{\} <br /> |


#### BackupSettings



BackupSettings has the operator take each company's backups on a schedule
and hand every one to a shipper of the platform's choosing. Through the
operate grant (spec.operate) the operator asks the company's first data pod
for a backup, POST /operate/v1/backup, which the engine writes on its own
data volume under Crewlet's operate.backup_dir; it then runs the shipper as
a Job on that pod's node, with that volume's backup directory mounted, to
move the backup off the node. The shipper's exit says whether it did. Before
asking, the operator checks that the engine announces the operate.backup
feature; BackupCurrent says Unsupported where it does not.



_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `intervalSeconds` _integer_ | intervalSeconds is how long after the operator last asked for a backup<br />it asks again: at least 15 minutes, at most a week. A backup that could<br />not be taken or shipped is tried again after a quarter of the<br />interval, and never sooner than 15 minutes: one taken but not shipped<br />is shipped again by a new Job, and a new one is asked for only once it<br />is shipped (or its shipper finds it gone). A Company's first backup is<br />due at an instant of the interval its UID decides (status.backup's<br />firstDueTime), so the Companies a class turns backups on for at once<br />are spread over the interval. |  | Maximum: 604800 <br />Minimum: 900 <br />Required: \{\} <br /> |
| `maxAgeSeconds` _integer_ | maxAgeSeconds is how old the newest backup the shipper shipped may be,<br />counted from when the engine took it, before the Company's<br />BackupCurrent condition turns False (Stale, or NeverShipped while none<br />was): longer than intervalSeconds, at most 30 days. |  | Maximum: 2.592e+06 <br />Minimum: 1800 <br />Required: \{\} <br /> |
| `shipper` _[BackupShipper](#backupshipper)_ | shipper is what each backup's Job runs. |  | Required: \{\} <br /> |


#### BackupShipper



BackupShipper is the container that moves one company's backups off its
node. The operator runs it in the namespace the engine runs in, on the
node of the engine's first data pod, as the engine's user and group, with
the data volume's backup directory, and nothing else of the volume,
mounted at the path CREWLET_BACKUP_DIR names. Every backup the engine
finished there is a directory holding manifest.json, which the engine
writes last. The shipper ships each one and removes it once shipped. A
Job started for a backup, which CREWLET_BACKUP_TAKEN_AT names by its
manifest's taken_at verbatim as the engine answered it (RFC 3339), exits 0
once that one is shipped; a Job that only drains a full directory, with no
CREWLET_BACKUP_TAKEN_AT, exits 0 once every one is. Any other exit is a
failed backup, and 3 says no backup taken then is on the volume, so the
operator asks the engine for a new one instead of shipping that one again. A
shipper Job is stopped where the data pod is pending or placed on another
node, which could not attach the volume the shipper holds. It
runs as the ServiceAccount <company>-backup, which the operator creates
with serviceAccountAnnotations and no token mounted: a platform grants it
the shipper's destination through its cloud's workload identity, never
a credential in env. Besides env it gets CREWLET_COMPANY, the Company's
name, and CREWLET_NAMESPACE, the namespace it runs in.



_Appears in:_
- [BackupSettings](#backupsettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `image` _string_ | image is the shipper's image, by tag or, better, by digest. |  | MaxLength: 512 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `env` _[BackupShipperEnvVar](#backupshipperenvvar) array_ | env is the shipper's own configuration, such as where it ships to:<br />values only, never a credential, and no name starting CREWLET_, which<br />are the operator's. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `serviceAccountAnnotations` _object (keys:string, values:string)_ | serviceAccountAnnotations are the annotations of the <company>-backup<br />ServiceAccount the shipper runs as, such as the one that binds it to a<br />cloud identity. Where a cloud binds an identity to a namespace and<br />ServiceAccount by its own record instead, the platform makes that<br />record for each Company's account. |  | MaxProperties: 16 <br />Optional: \{\} <br /> |
| `resources` _[ResourceRequirements](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#resourcerequirements-v1-core)_ | resources are the shipper container's requests and limits, which count<br />towards the namespace's quota beside the engine's. Unset, the<br />namespace's defaults apply. |  | Optional: \{\} <br /> |
| `egress` _[NetworkPolicyEgressRule](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#networkpolicyegressrule-v1-networking) array_ | egress is where the shipper's pod may connect to: the NetworkPolicy<br />the operator writes for it admits nothing in and these rules out.<br />List the cluster's DNS, the destination (an object store's addresses<br />on 443, say) and the cloud's workload identity endpoint. Unset, the<br />pod may connect nowhere. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `activeDeadlineSeconds` _integer_ | activeDeadlineSeconds bounds one Job: a shipper still running after it<br />is stopped, and its backup is tried again later. Unset, one hour. |  | Maximum: 86400 <br />Minimum: 300 <br />Optional: \{\} <br /> |


#### BackupShipperEnvVar



BackupShipperEnvVar is one environment variable of the shipper, by value.



_Appears in:_
- [BackupShipper](#backupshipper)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the variable's name. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z_][A-Za-z0-9_]*$` <br />Required: \{\} <br /> |
| `value` _string_ | value is the variable's value. |  | MaxLength: 1024 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### BackupStatus



BackupStatus is what became of a company's scheduled backups.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyStatus](#companystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `firstDueTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | firstDueTime is when the Company's first backup is due: the instant of<br />the interval its UID decides, recorded once its class takes backups<br />for it and cleared once the class takes none. |  | Optional: \{\} <br /> |
| `lastAttemptTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | lastAttemptTime is when the operator last asked the engine for a<br />backup, or ran a shipper again for one taken but not shipped,<br />whatever came of it. Cleared with firstDueTime once the class takes<br />no backups, so a class that takes them again spreads its Companies<br />over the interval rather than finding each due at once. |  | Optional: \{\} <br /> |
| `lastTakenAt` _string_ | lastTakenAt is when the engine took the newest backup the operator<br />asked for: its manifest's taken_at, verbatim as the engine answered<br />it (RFC 3339, to the engine's fraction of a second), which a Job that<br />ships that backup again is given to find it by. |  | MaxLength: 64 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `lastSuccessfulTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | lastSuccessfulTime is when the engine took the newest backup the<br />shipper shipped: the age BackupCurrent measures. |  | Optional: \{\} <br /> |
| `lastFailureTime` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | lastFailureTime is when the last backup that could not be taken or<br />shipped failed; lastFailure says why. |  | Optional: \{\} <br /> |
| `lastFailure` _string_ | lastFailure says why the last backup that failed did. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `job` _string_ | job is the shipper Job of the newest backup. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### BoxChromiumSandbox

_Underlying type:_ _string_

BoxChromiumSandbox is whether Chromium runs with its own sandbox in a
seat's box.

_Validation:_
- Enum: [Required Waived]

_Appears in:_
- [BoxPodsSettings](#boxpodssettings)

| Field | Description |
| --- | --- |
| `Required` | BoxChromiumSandboxRequired runs Chromium with its own sandbox.<br /> |
| `Waived` | BoxChromiumSandboxWaived runs Chromium with --no-sandbox.<br /> |


#### BoxHomes



BoxHomes is where a company's engine keeps its conversations' box homes:
one PersistentVolumeClaim per conversation's box, of storageClassName and
size, in the Company's namespace (docs/reference/box-pods.md, "Kept
homes", ADR-0019).

The engine's role grants claim rights whatever the class: the one
ClusterRole crewlet-box-engine is bound to every company's engine, and the
box pods policy refuses every claim the engine makes while the box shape
names no homes' class, and holds the rest to a home.

The boxes' room is a count, not bytes: the ResourceQuota crewlet-box-homes
admits quota.pods claims of the class beside every other claim of it in
the namespace, and the box pods policy holds each to size, so the homes
hold at most quota.pods times size. A count is the box budget the class
already states (the most boxes that run at once, each with its home), and
unlike a bound on bytes it leaves a data volume of the same class free to
grow: the operator counts every other claim of the class at one claim each,
so expanding one never meets the boxes' bound. A field of its own for the
homes' count would state the same budget twice.



_Appears in:_
- [BoxPodsSettings](#boxpodssettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `storageClassName` _string_ | storageClassName is the StorageClass each home's claim is made in. It<br />binds a claim at its first pod (volumeBindingMode<br />WaitForFirstConsumer), so the volume is made where the box runs, and<br />deletes a released claim's volume (reclaimPolicy Delete), so a home<br />that is let go frees its disk; the operator reads it every minute,<br />keeps no home while it does neither, and says why on the Company's<br />BoxHomesKept. The class must also encrypt its volumes at rest with a<br />key you control (your cloud's KMS key, say), because a kept home holds<br />the conversation's files in plaintext; the operator cannot tell that<br />from a StorageClass and does not check it. See<br />https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#kubernetes-boxes.<br />Crewlet's providers.sandbox.kubernetes.storage_class. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `size` _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#quantity-resource-api)_ | size is each home's claim. Unset, 10Gi: over twice the largest home a<br />turn left that Crewlet measured (4.08 GB, a cold Go build). From 1Gi,<br />below which a checkout and a harness's own files fill a home at its<br />first turn, to 1Ti. Crewlet's<br />providers.sandbox.kubernetes.home_bytes. |  | Optional: \{\} <br /> |


#### BoxLimit



BoxLimit is a cap on a company's box pods that another controller sets
and renews, for whatever it counts: the operator holds the boxes quota to
it and names its ceilings to the company's members, and judges nothing
itself. A limit holds only until expiresAt, so a writer that stops
renewing it closes the boxes rather than leaving them open. Boxes already
running finish.



_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `pods` _integer_ | pods is the most box pods the box pods' quota admits at once,<br />those not yet ended included. 0 closes the boxes. Unset, the class's<br />quota alone bounds how many run until the limit expires. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `expiresAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | expiresAt is when the limit lapses: from then the quota admits no new<br />box pod until whoever set the limit renews it. It is read on the<br />operator's clock, within a minute. |  | Required: \{\} <br /> |
| `ceilings` _[BoxLimitCeiling](#boxlimitceiling) array_ | ceilings say why the limit stands, for the company's members: the<br />operator names them, as they are, in its notice of why the boxes are<br />closed, and enforces nothing from them. |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `observedAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | observedAt is when the figures in ceilings were read, on the clock of<br />whatever read them. |  | Optional: \{\} <br /> |


#### BoxLimitCeiling



BoxLimitCeiling is one ceiling a box limit reports to the company's
members, in whatever unit its writer counts in. Amounts are base-10
integers.



_Appears in:_
- [BoxLimit](#boxlimit)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name names the ceiling in the members' notice. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9_-]*$` <br />Required: \{\} <br /> |
| `limit` _string_ | limit is the ceiling. |  | MaxLength: 20 <br />MinLength: 1 <br />Pattern: `^-?[0-9]\{1,19\}$` <br />Required: \{\} <br /> |
| `spent` _string_ | spent is what has been counted against it. |  | MaxLength: 20 <br />MinLength: 1 <br />Pattern: `^-?[0-9]\{1,19\}$` <br />Optional: \{\} <br /> |
| `committed` _string_ | committed is what is held against it but not yet counted. |  | MaxLength: 20 <br />MinLength: 1 <br />Pattern: `^-?[0-9]\{1,19\}$` <br />Optional: \{\} <br /> |
| `reached` _boolean_ | reached is whether the ceiling lets no new box start. Unset, false. |  | Optional: \{\} <br /> |


#### BoxPodSize



BoxPodSize is a box pod's size. Each list names cpu and memory, and may
name ephemeral-storage, the box's disk: its home, /tmp and state, which it
writes on its node since its root filesystem is read-only. Named in
neither, every box requests 2Gi of disk and is limited at 10Gi.



_Appears in:_
- [BoxPodsSettings](#boxpodssettings)



#### BoxPodTaintEffect

_Underlying type:_ _string_

BoxPodTaintEffect is the effect of a taint a toleration matches.

_Validation:_
- Enum: [NoSchedule PreferNoSchedule NoExecute]

_Appears in:_
- [BoxPodToleration](#boxpodtoleration)



#### BoxPodToleration



BoxPodToleration is one taint every box pod tolerates, as Kubernetes
spells it.



_Appears in:_
- [BoxPodsSettings](#boxpodssettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `key` _string_ | key is the taint's key. Unset with operator Exists tolerates every<br />taint. |  | MaxLength: 317 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `operator` _[BoxPodTolerationOperator](#boxpodtolerationoperator)_ | operator is Equal, which tolerates the taint of key and value, or<br />Exists, which tolerates any value of key. |  | Enum: [Equal Exists] <br />Required: \{\} <br /> |
| `value` _string_ | value is the taint's value, for operator Equal. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9]([-A-Za-z0-9_.]*[A-Za-z0-9])?$` <br />Optional: \{\} <br /> |
| `effect` _[BoxPodTaintEffect](#boxpodtainteffect)_ | effect is the taint's effect. Unset tolerates every effect. |  | Enum: [NoSchedule PreferNoSchedule NoExecute] <br />Optional: \{\} <br /> |


#### BoxPodTolerationOperator

_Underlying type:_ _string_

BoxPodTolerationOperator is how a toleration matches a taint.

_Validation:_
- Enum: [Equal Exists]

_Appears in:_
- [BoxPodToleration](#boxpodtoleration)

| Field | Description |
| --- | --- |
| `Equal` |  |
| `Exists` |  |


#### BoxPodsAPIServer



BoxPodsAPIServer is the Kubernetes API server's endpoints as the engine
pods' packets reach them, after the kubernetes Service's address is
translated: the addresses its EndpointSlice in the default namespace lists
(kubectl get endpointslices -n default -l
kubernetes.io/service-name=kubernetes), and their port.



_Appears in:_
- [BoxPodsSettings](#boxpodssettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `cidrs` _string array_ | cidrs are the blocks that hold the API server's endpoints, a /32 or<br />/128 for each address, which the engine pods may reach on port alone.<br />A NetworkPolicy names them by address because they are host-network<br />pods or lie outside the cluster, which no pod selector matches, and<br />networkPolicy.egress.exceptCIDRs otherwise keeps the engine off them.<br />Each is a canonical IPv4 or IPv6 CIDR, narrower than the whole<br />address space. |  | MaxItems: 8 <br />MinItems: 1 <br />items:MaxLength: 43 <br />Required: \{\} <br /> |
| `port` _integer_ | port is the endpoints' port: 6443 on a kubeadm or kind cluster, 443 on<br />many managed ones. It is the endpoints' port and not the Service's,<br />which a NetworkPolicy never sees. | 443 | Maximum: 65535 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### BoxPodsSettings



BoxPodsSettings has each company's engine start its executor boxes as pods
in the Company's own namespace, Crewlet's kubernetes cell, inside guards
the operator owns (ADR-0016, docs/reference/box-pods.md). Each field maps
onto one field of the engine's providers.sandbox.kubernetes, named in its
comment, or onto a guard the operator keeps around the box pods: their
quota, their network policy and the shape admission holds them to.



_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `image` _string_ | image is every box pod's image, pinned by digest (name@sha256:<64 hex<br />digits>), so every box runs exactly the image that was reviewed. It<br />holds sh, cat, dd, wc, mv, mkdir, rm, sleep, stat and the harnesses the seats<br />run, and runs as user 10001: the engine runs every command in a box<br />over pods/exec, so nothing of Crewlet goes in it. For a seat with a<br />browser (a Seat's spec.sandbox.browser) it also holds Node.js 22 or<br />later, npm and a Chromium, and each box's npm installs Playwright MCP<br />into its empty home, from a registry or mirror the boxes reach unless<br />the image carries the whole locked npm cache. Crewlet's<br />providers.sandbox.kubernetes.image. |  | MaxLength: 512 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `runtimeClassName` _string_ | runtimeClassName is the RuntimeClass every box pod runs under: a<br />sandboxed runtime such as gVisor, since a box runs code the company's<br />people and agents supply. The RuntimeClass and its nodes are the<br />platform's; the operator only names it. Crewlet's<br />providers.sandbox.kubernetes.runtime_class. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `nodeSelector` _object (keys:string, values:string)_ | nodeSelector places every box pod on the nodes with these labels. The<br />engine refuses a key or value that is not a label's, and with it the<br />company's document (ConfigApplied). Crewlet's<br />providers.sandbox.kubernetes.node_selector. |  | MaxProperties: 16 <br />Optional: \{\} <br /> |
| `tolerations` _[BoxPodToleration](#boxpodtoleration) array_ | tolerations are the taints of the box nodes every box pod tolerates.<br />Crewlet's providers.sandbox.kubernetes.tolerations. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `maxRunSeconds` _integer_ | maxRunSeconds is every box pod's hard time limit, its<br />activeDeadlineSeconds, paused or not: the most one box can use is<br />known when it starts. Crewlet's<br />providers.sandbox.kubernetes.max_run_seconds. | 86400 | Minimum: 600 <br />Optional: \{\} <br /> |
| `chromiumSandbox` _[BoxChromiumSandbox](#boxchromiumsandbox)_ | chromiumSandbox is Chromium's own sandbox in the box of a seat with a<br />browser: Required, the default, or Waived, which runs Chromium with<br />--no-sandbox, for a RuntimeClass under which Chromium's own sandbox<br />cannot start. Waived, a page that exploits Chromium's renderer runs as<br />the box's user, beside the run's credentials and workspace, and the<br />RuntimeClass only keeps it off the node. Waive it only where<br />runtimeClassName names a sandboxed runtime: boxPods always names a<br />RuntimeClass, but the operator cannot tell what it isolates. Required,<br />where the runtime's default seccomp profile refuses Chromium's sandbox,<br />Crewlet withholds the browser from each run and the run goes on without<br />it. Written into a company's document only while one of its seats has a<br />browser and launches a box (a seat on a fleet with no member launches<br />none), since Crewlet refuses it otherwise. Crewlet's<br />providers.sandbox.kubernetes.chromium_sandbox. |  | Enum: [Required Waived] <br />Optional: \{\} <br /> |
| `apiServer` _[BoxPodsAPIServer](#boxpodsapiserver)_ | apiServer is where the engine pods reach the Kubernetes API server,<br />which their NetworkPolicy admits: the engine starts its boxes through<br />it. Unlike the engine's other addresses this is not in the engine's<br />document: the engine finds the API server through the<br />KUBERNETES_SERVICE_HOST the kubelet gives every pod. |  | Required: \{\} <br /> |
| `size` _[BoxPodSize](#boxpodsize)_ | size is every box pod's size: the default size it requests at least<br />and the ceiling it is limited at, for CPU, memory and disk. Crewlet's<br />providers.sandbox.kubernetes.default_size and ceiling, for CPU and<br />memory; the disk is the operator's, set on each box pod as it is<br />admitted. |  | Required: \{\} <br /> |
| `egress` _[NetworkPolicyEgress](#networkpolicyegress)_ | egress narrows where a box may connect to besides the cluster's DNS<br />and its engine's public port. A box may reach addresses outside the<br />cluster except the cloud metadata endpoints,<br />networkPolicy.egress.exceptCIDRs, apiServer.cidrs and these<br />exceptCIDRs, in each address family those lists name a block of, and<br />the pods of egress.to; never another box, an engine pod or the<br />class's networkPolicy.egress.to. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `dns` _[NetworkPolicyPeer](#networkpolicypeer) array_ | dns is where the cluster's DNS resolver pods run, which a box may<br />reach on port 53 and no other DNS server. Unset, the pods labelled<br />k8s-app=kube-dns in kube-system. |  | MaxItems: 4 <br />MinItems: 1 <br />Optional: \{\} <br /> |
| `homes` _[BoxHomes](#boxhomes)_ | homes keeps each conversation's box home on a PersistentVolumeClaim,<br />so the conversation's next turn continues in it on any node (Crewlet's<br />ADR-0204). Unset, every box home is its pod's own and goes with it.<br />The boxes' room is quota.pods homes of homes.size each: every box<br />running at once has its home, and the room they leave holds the homes<br />waiting for a next turn (BoxHomes). |  | Optional: \{\} <br /> |


#### ChatBackend

_Underlying type:_ _string_

ChatBackend is which chat surface a company runs. It maps onto Crewlet's
chat.backend (Chatlet is `chatlet`, Vendor is `vendor`, None is `none`).

_Validation:_
- Enum: [Chatlet Vendor None]

_Appears in:_
- [ChatSettings](#chatsettings)

| Field | Description |
| --- | --- |
| `Chatlet` | ChatChatlet is Chatlet, Crewlet's own chat: rooms the engine keeps, a<br />room for each unit's channel, read on the dashboard.<br /> |
| `Vendor` | ChatVendor is the Slack the company's Slack Integration (or a seat's<br />Slack app) connects it to.<br /> |
| `None` | ChatNone is a company with no chat.<br /> |


#### ChatSettings



ChatSettings is which chat surface a company runs and the policy of
Chatlet. It maps onto Crewlet's chat block.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `backend` _[ChatBackend](#chatbackend)_ | backend is which chat surface the company runs. Unset derives it, as<br />Crewlet does: Vendor for a company with a Slack Integration or a seat<br />with a Slack app, Chatlet for every other. So<br />there is no default here: a Chatlet written beside such an<br />Integration, or a Vendor without one, is refused by the engine's dry<br />run, reported on the Company, since a company's conversations cannot<br />live in two places. |  | Enum: [Chatlet Vendor None] <br />Optional: \{\} <br /> |
| `chatlet` _[ChatletSettings](#chatletsettings)_ | chatlet is the policy of Chatlet: for backend Chatlet, or for no<br />backend on a company Crewlet derives Chatlet for. On a company whose<br />chat is a vendor's nothing would read it, so the engine's dry run<br />refuses it there, reported on the Company. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### ChatletSettings



ChatletSettings is the policy of Chatlet. It maps onto Crewlet's
chat.chatlet.

_Validation:_
- MinProperties: 1

_Appears in:_
- [ChatSettings](#chatsettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `messageRetentionDays` _integer_ | messageRetentionDays is how long a message lives before the engine<br />prunes it: 0 keeps messages for ever, and a horizon is 30 to 3650<br />days, since under a month somebody away could miss a decision before<br />reading it. Unset takes Crewlet's default of 365. Crewlet's<br />`message_retention_days`. |  | Maximum: 3650 <br />Minimum: 0 <br />Optional: \{\} <br /> |
| `defaultChannelPrivate` _boolean_ | defaultChannelPrivate makes a room created without a stated<br />visibility private; unset, such a room is public, readable by the<br />company's seats. A room created with a visibility keeps it. Crewlet's<br />`default_channel_private`. |  | Optional: \{\} <br /> |
| `typingStatus` _[WorkingStatus](#workingstatus)_ | typingStatus is when a seat shows in a room that it is working on a<br />message. Unset takes Crewlet's default, Always. Crewlet's<br />`typing_status`. |  | Enum: [Always Addressed] <br />Optional: \{\} <br /> |


#### ClassEnvVar



ClassEnvVar is an environment variable an EngineClass sets on the engine
pods of every Company of the class: platform wiring such as the address of
the platform's own API. A value from a Secret is copied by the operator into
a Secret it owns in each Company's namespace and referenced from the pod, as
telemetry headers are, so the value never appears in the pod template and the
platform's Secret never has to be readable from a tenant namespace. The
value is in every tenant's engine pod all the same, where code the tenant
runs can read it: put nothing here a tenant must not hold.



_Appears in:_
- [EnginePodSpec](#enginepodspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the variable's name. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z_][A-Za-z0-9_]*$` <br />Required: \{\} <br /> |
| `value` _string_ | value is the variable's literal value. An empty string is a valid<br />value, which is why the field is a pointer. |  | MaxLength: 4096 <br />Optional: \{\} <br /> |
| `valueFrom` _[NamespacedSecretValueSource](#namespacedsecretvaluesource)_ | valueFrom reads the value from a Secret key in a namespace the<br />platform controls. |  | Optional: \{\} <br /> |


#### CloudflareIntegration



CloudflareIntegration connects a company's Cloudflare account, in which the
engine mints one account API token for each agent Seat whose
spec.integrations.cloudflare is enabled, at that seat's level, through the
provisioner token. It maps onto Crewlet's integrations.cloudflare, so the
Integration's provisioning is Engine. Cloudflare delivers nothing to the
engine: the Integration has no webhook.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `accountID` _string_ | accountID is the Cloudflare account the agents' tokens are minted in,<br />from the account's overview page. Crewlet's `provisioning.account_id`. |  | MaxLength: 32 <br />MinLength: 32 <br />Pattern: `^[0-9a-f]\{32\}$` <br />Required: \{\} <br /> |
| `apiTokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | apiTokenSecretRef is the Secret key holding the provisioner token: an<br />account API token with Account API Tokens Write, Account Settings<br />Read, Zone Read and every permission group a seat level grants, since<br />the engine grants an agent nothing it does not hold itself. Crewlet's<br />`provisioning.api_token`, a credential position. |  | Required: \{\} <br /> |
| `zones` _string array_ | zones are the zones, by name as Cloudflare lists them (example.com),<br />every agent's token is scoped to. Unset scopes each token to every<br />zone in the account, zones added later included. A name the account<br />does not have is reported by the engine and left out of every token.<br />Crewlet's `provisioning.zones`. |  | MaxItems: 128 <br />items:MaxLength: 253 <br />items:MinLength: 3 <br />items:Pattern: `^([a-z0-9]([a-z0-9-]\{0,61\}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]\{0,61\}[a-z0-9])?$` <br />Optional: \{\} <br /> |


#### CloudflareLevel

_Underlying type:_ _string_

CloudflareLevel is what a seat's Cloudflare token may do. It maps onto
Crewlet's level (Read `read`, Operate `operate`, Configure `configure`, Secure
`secure`). Read reads zones, zone settings, DNS, cache rules, transform rules,
firewall, WAF rules, IP lists, SSL and analytics; Operate adds purging the
cache and editing cache rules; Configure adds editing transform rules,
compression rules and every zone setting, the SSL mode and security level
included; Secure adds editing WAF rules and IP lists.

_Validation:_
- Enum: [Read Operate Configure Secure]

_Appears in:_
- [CloudflareSeatIntegration](#cloudflareseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Configure` |  |
| `Secure` |  |


#### CloudflareSeatIntegration



CloudflareSeatIntegration is a seat's own account API token on Cloudflare. It
maps onto Crewlet's role integrations.cloudflare and needs the company's
Cloudflare Integration, under which the engine mints the token at the
seat's level on the company's zones, rolls it before it expires and hands
it to the seat's Cloudflare tool server itself.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat has its own Cloudflare token. False<br />deletes the token at Cloudflare; true again mints a new one.<br />Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[CloudflareLevel](#cloudflarelevel)_ | level is what the token may do. Unset is Read. Crewlet's `level`. |  | Enum: [Read Operate Configure Secure] <br />Optional: \{\} <br /> |


#### Company



Company is one Crewlet company: the operator runs an engine for it and keeps
the engine's company document equal to what the Company and the objects that
name it declare.

The Company's name becomes part of the names of the objects the operator
creates for it (the data StatefulSet and the engine Service), so it must be
a DNS label of at most 47 characters: a StatefulSet name longer than 52
characters overflows its pods' controller-revision-hash label.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `crewlet.ai/v1alpha1` | | |
| `kind` _string_ | `Company` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[CompanySpec](#companyspec)_ | spec is the company's desired state. |  | Required: \{\} <br /> |
| `status` _[CompanyStatus](#companystatus)_ | status is the company's observed state. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### CompanyAssistant



CompanyAssistant is Ask Crewlet: the model it runs on, each person's token
ceilings and the company's instructions on how it writes. It maps onto
Crewlet's `assistant` block, each field onto the field it names.

Ask Crewlet answers a signed-in person's questions about the company and
prepares changes for that person to approve, acting only as them: every
read is a request of theirs, and nothing is written until they approve. It
is off until model names the provider it runs on. The bounds of a turn
(its steps, its time, how long a proposed change waits, how long a
conversation is kept) are fixed in Crewlet, and so is its web: the engine
reads any public https page for it, and it searches through its model's
harness where that harness has a web search of its own (ClaudeCode does,
Pi does not).

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `model` _[LLMProviderReference](#llmproviderreference)_ | model is the provider Ask Crewlet runs on, an LLMProvider, a<br />platform provider or a fleet, named as a Seat's chain names one. Unset, Ask<br />Crewlet is off. It may be any provider driving ClaudeCode or Pi, one<br />the seats run on included: Crewlet runs it for Ask Crewlet in the<br />engine's pod with no tool of its own and its web tools off, whatever<br />the provider's webTools says, which the seats on it keep. Codex keeps<br />a shell its sandbox only confines, OpenCode's tools have not been<br />measured to go, and no other harness has a measured way to turn its<br />web off, so Crewlet refuses a provider of any of them in the dry run<br />before every apply, reported on the Company, since the rule turns on<br />the provider's own spec. Crewlet's `model`. |  | Optional: \{\} <br /> |
| `tokenBudget` _[TokenBudget](#tokenbudget)_ | tokenBudget caps the tokens Ask Crewlet may spend for each person per<br />window, charged on top of the company's own spec.tokenBudget.<br />Crewlet's `token_budget`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `instructions` _[AssistantInstructions](#assistantinstructions)_ | instructions are how Ask Crewlet writes for everybody in the company:<br />answer length, layout and free text on tone and style. Each person<br />may add their own on the engine's dashboard, which win where the two<br />differ. They never change what Ask Crewlet may read, propose or do.<br />Crewlet's `instructions`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### CompanyEndpoints



CompanyEndpoints is where a company is reached. Every address is a base URL
with its scheme, so that a caller appends a path to it and never
reconstructs one from the EngineClass's templates.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyStatus](#companystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `api` _string_ | api is the in-cluster base URL of the engine's API: the company's<br />Service, for callers inside the cluster. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `exposedAPI` _string_ | exposedAPI is the base URL of the engine's API through the class's<br />exposure.api, for callers outside the cluster: https://<hostname><br />when the route terminates TLS (the Ingress has tls, or the Gateway<br />listener the route attaches to is HTTPS), http://<hostname> otherwise,<br />with the hostname template expanded. Set only while exposure.api.mode<br />is Gateway or Ingress and the route has been accepted. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `publicBaseURL` _string_ | publicBaseURL is the address vendors deliver webhooks to, when the<br />company has one: spec.exposure.publicBaseURL, or https://<hostname><br />from the class's webhooks.hostname, or under webhooks.mode APIHost<br />https://<webhooksHost>, which stays when the API's host moves. It<br />reaches the engine's public<br />listener, and every vendor route is a path under it, such as<br />/webhooks/forge for an Atlassian Forge relay. Unset while the class's<br />webhooks.mode is None, which exposes nothing, and under External<br />before the Company states its address: the engine is then told the<br />listener's address inside the cluster, http://<company>-engine.<br /><namespace>.svc:8081, which no vendor can reach. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `webhooksHost` _string_ | webhooksHost is the host a class whose webhooks.mode is APIHost takes<br />the vendors' webhooks on for this Company: the host of the API's route<br />when the operator first reconciled the Company under that mode, before<br />any route is accepted. It is kept when the API's host moves, as a<br />change of the class's api.hostname or of the Company's class moves it,<br />so the address vendors were given goes on reaching the engine for as<br />long as the Company exists. It is the operator's record, which the<br />routes are rebuilt from, and the operator never clears it: under<br />another mode it is kept and routed nowhere, and taken up again when the<br />Company returns to APIHost. Only an administrator clears it, with a<br />write to the status subresource. The operator records a host only while<br />no other Company's record holds it, whatever that Company's class, and<br />a field selector finds the Company that holds one. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `dashboardBaseURL` _string_ | dashboardBaseURL is where a browser reaches the engine, its dashboard<br />and its people's sign-in: spec.exposure.dashboardBaseURL, else the<br />address of the class's API route, on the scheme exposedAPI takes, else<br />http://localhost:8080, the address kubectl port-forward serves the<br />engine Service's API port at. It does not wait for the route to be<br />accepted, as exposedAPI does: it is the engine's api.external_url,<br />which the engine reads only at start, and a flip of acceptance would<br />otherwise restart the data pod. The engine builds every link a person<br />follows on it, an invitation's included, so with the third these lead<br />to a localhost only a port-forwarding browser reaches. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `artifactsBaseURL` _string_ | artifactsBaseURL is where a browser reaches the artifact origin:<br />spec.exposure.artifactsBaseURL, else the class's artifacts route while it<br />serves https. Unset, the data pod opens no artifact listener. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### CompanyEngineBackup



CompanyEngineBackup is a company's own access to the bucket its class has its
backups copied to.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `credentialsSecretRef` _[SecretReference](#secretreference)_ | credentialsSecretRef is a Secret, in the Company's namespace, holding the<br />keys accessKeyID and secretAccessKey (S3AccessKeyIDKey,<br />S3SecretAccessKeyKey) the engine reaches the bucket with: Crewlet's<br />backup.offsite.s3.access_key_id and secret_access_key. Used only while the<br />class sets engineBackup.offsite.<br />All spec.objects.credentialsSecretRef says of its keys holds for these: issue<br />them per company, for the company's own prefix alone (the class's<br />engineBackup.offsite.s3.prefix, expanded); unset uses the pod's own<br />identity; and neither may hold a $\{NAME\} reference (RuntimeReady=False<br />BackupCredentialsInvalid). |  | Optional: \{\} <br /> |


#### CompanyExposure



CompanyExposure overrides how a company is reached.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `publicBaseURL` _string_ | publicBaseURL is the HTTPS address vendors deliver webhooks to,<br />overriding the one the class's routes derive: https://<hostname> of<br />webhooks.hostname, or under webhooks.mode APIHost<br />https://<status.endpoints.webhooksHost>. A seat's<br />executor run never dials it: its box, on a data pod or a seat pod,<br />calls the seat's tools and exports its traces on its own pod's<br />listener, on loopback. Required when the class's webhooks.mode is<br />External, where something outside the operator (a relay, an API<br />gateway) forwards it to the engine's public listener. A trailing '/'<br />is dropped, as Crewlet drops it. Crewlet's api.public.external_url, in<br />the data pod's crewlet.yaml, which the engine reads only at start.<br />It is immutable once set, and cannot be removed: every vendor keeps<br />the webhook addresses the engine built on it, so a new address would<br />need every hook registered again. Set it when the Company is created,<br />or leave it unset for the class's routes to derive it.<br />Its host is a name, an IPv4<br />address or an IPv6 address in brackets, followed by at most one port,<br />1 to 65535: Crewlet refuses to start on any other, but for an IPv6<br />address whose zone holds a ']' (https://[fe80::1%25eth0]]/), which it<br />starts on and no vendor reaches. The API judges the host and the port<br />itself rather than leaving them to the API server's URL parser, which<br />is Go's net/url as the API server was built and is run: it takes such<br />a zone, and under Go's GODEBUG setting urlstrictcolons=0<br />https://h.example:80:80 too. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `dashboardBaseURL` _string_ | dashboardBaseURL is where a browser reaches the engine: its dashboard,<br />and the sign-in of the company's people. It overrides the address of<br />the class's API route: set it when the class routes no API, or people<br />reach it through something in front of the route (a single sign-on<br />proxy, say). Crewlet's api.external_url, in the data pod's<br />crewlet.yaml, which the engine reads only at start: changing it<br />restarts the data pod. The engine takes from it the origin a person's<br />write must come from, whether the session cookie is Secure (https)<br />and its scope, and the base of every link a person follows: a link an<br />agent composes, an invitation (/dashboard#/invite/...), a password<br />link. An address other than the route's must serve the engine, its<br />/dashboard and its /auth routes included. The route, when the class<br />has one, stays an origin the engine accepts. It is never the public<br />address: the public listener serves no dashboard. A trailing '/' is<br />dropped.<br />Crewlet compares the origin of a person's write with this address as a<br />browser spells it, and refuses to start on an address whose host a<br />browser rewrites before it sends it, so the API refuses it too: a host<br />outside ASCII, as it is or percent-encoded (write its xn-- form,<br />https://xn--bcher-kva.example for https://bücher.example), a host<br />whose last label is a number and that is not an IPv4 address of four<br />decimal octets (127.1, 2130706433, 0x7f.0.0.1, 192.168.010.1,<br />crewlet.123: write 127.0.0.1, or a name that ends in a word), and an<br />IPv6 address with a zone ([fe80::1%25eth0]). Its host is a name, an<br />IPv4 address or an IPv6 address in brackets, followed by at most one<br />port, 1 to 65535 (http://[::1]:8080, not http://::1:8080), which the<br />API judges itself, as for publicBaseURL. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `artifactsBaseURL` _string_ | artifactsBaseURL is where a browser reaches the artifact origin,<br />ahead of the class's artifacts route: a tunnel, or http://localhost:8082<br />for a browser that port-forwards it. Crewlet's api.artifacts.external_url;<br />changing it restarts the data pod. https, or http on localhost or<br />127.x.x.x; \{artifact\} at the start of the host gives each artifact a host<br />of its own. It may not be the dashboard's or the public listener's<br />origin, nor a parent of either's host (RuntimeReady=False AddressRefused). |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### CompanyHold



CompanyHold stops new work across a company while the work already running
finishes: Crewlet's hold on the engine's limits record (operate.hold),
which the operator writes through the operate grant (the class's
spec.operate), with a notice that tells every member why in the same write.
While it is set no node starts a new turn: a seat's mail waits on its inbox,
a scheduled run that comes due is skipped, and the Dashboard Assistant
answers no new question. Removing it lifts the hold, and the work that
waited starts.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `reason` _[CompanyHoldReason](#companyholdreason)_ | reason is why the company is held, which the engine names in its<br />refusals and the notice's kind carries: the hold's reason<br />(maintenance, limit, billing or general). Changing it keeps when the<br />company was first held. |  | Enum: [Maintenance Limit Billing General] <br />Required: \{\} <br /> |
| `message` _string_ | message is what the company's members read on the dashboard while<br />the company is held: the body of the operator's notice beside the<br />hold. Unset, the notice says that running work finishes and nothing<br />new starts until the hold is lifted. At most 160 characters, which<br />the engine stores within a notice's 1000 bytes however they are<br />escaped. |  | MaxLength: 160 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### CompanyHoldReason

_Underlying type:_ _string_

CompanyHoldReason is why a company is held.

_Validation:_
- Enum: [Maintenance Limit Billing General]

_Appears in:_
- [CompanyHold](#companyhold)

| Field | Description |
| --- | --- |
| `Maintenance` | HoldMaintenance is maintenance of whatever runs the engine.<br /> |
| `Limit` | HoldLimit is a limit the company reached, such as a spending limit.<br /> |
| `Billing` | HoldBilling is a billing problem, such as a declined payment.<br /> |
| `General` | HoldGeneral is any other reason.<br /> |


#### CompanyHoldStatus



CompanyHoldStatus is the hold the engine reports on its limits record.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyStatus](#companystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `reason` _string_ | reason is the engine's hold reason in this API's spelling: Maintenance,<br />Limit, Billing or General, or the engine's own word, capitalized, for<br />a reason a later engine adds. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[A-Z][a-z0-9_]*$` <br />Required: \{\} <br /> |
| `since` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | since is when the company was first held: the hold's since, which<br />the engine keeps while a hold stays, whatever its reason becomes. |  | Required: \{\} <br /> |


#### CompanyIntegrationSettings



CompanyIntegrationSettings is company-wide behaviour of the integration
reconcile loop. The vendors themselves are Integration objects.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `checkIntervalSeconds` _integer_ | checkIntervalSeconds is how long a working integration is trusted<br />before the engine reads it back, and so how long access revoked at the<br />vendor goes unnoticed. Unset takes Crewlet's default of 600. Crewlet's<br />integrations.check_interval_seconds. |  | Minimum: 60 <br />Optional: \{\} <br /> |


#### CompanyLLMSettings



CompanyLLMSettings is how a company chooses among its model providers.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `order` _[LLMProviderReference](#llmproviderreference) array_ | order is the providers' precedence. A seat with no default chain runs<br />on the first provider here, and on it alone, while default-fleet has<br />no member: Crewlet tries no other provider of the order when its keys<br />are all cooling down, so give a seat a chain or a fleet for a fallback. The providers the order leaves out follow<br />it: the company's LLMProviders by name, then the platform providers by<br />name. Crewlet's providers.llm_order. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `fleets` _[LLMFleet](#llmfleet) array_ | fleets are named sets of model providers on one harness. A seat's<br />chain or the assistant's model naming one runs on whichever member<br />has room for each new piece of work, Crewlet balancing them on their<br />usage. default-fleet exists without being listed, with no members;<br />list it to give it some. A fleet with no members is valid: what runs<br />on it waits until one joins. Crewlet's providers.llm_fleets. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `usePlatformProviders` _boolean_ | usePlatformProviders adds the EngineClass's platformLLMProviders to the<br />company, so seats can run on models the platform provides. Their keys<br />are pushed into the company's engine, where the tenant can read them<br />(see the class's platformLLMProviders). |  | Optional: \{\} <br /> |


#### CompanyMCPRegistry



CompanyMCPRegistry names a community registry of MCP servers. It maps onto
Crewlet's mcp_registry. A block naming no registry says nothing, so it is
refused rather than read as none.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `url` _string_ | url is the address of a registry that speaks the MCP Registry v0.1 API;<br />Crewlet appends /v0.1/servers to it. An https address with no<br />credentials, query or fragment, a private host included: what the<br />registry answers is drafted into launch lines, so a plain http answer<br />would be one any network peer could rewrite. A result is only ever a<br />draft in Crewlet's add flow, marked as not reviewed, and Crewlet dials<br />nothing a listing names. Crewlet's `url`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### CompanyModule



CompanyModule is one integration the company installs beside Crewlet's own:
a package its author publishes, which every engine pod runs by its digest.
Installing one connects nothing: an Integration with a module member does.



_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is what the company calls the module: small letters, digits and<br />single underscores, beginning with a letter. An Integration names it<br />under module.name. |  | MaxLength: 40 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9]*(_[a-z0-9]+)*$` <br />Required: \{\} <br /> |
| `source` _string_ | source is the address the module was published to, in a public registry<br />and without a version, such as ghcr.io/acme/crewlet-stripe. Unset is a<br />module somebody added to the company as a file, whose package the<br />engine must hold already: it has nowhere to fetch it from. |  | MaxLength: 320 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `version` _string_ | version is the module's version, as its author numbers it (2.1.0). The<br />package has to say the same. |  | MaxLength: 40 <br />MinLength: 5 <br />Pattern: `^[0-9]+\.[0-9]+\.[0-9]+(-[a-z0-9.-]+)?$` <br />Required: \{\} <br /> |
| `digest` _string_ | digest is the SHA-256 of the module's package, as sha256: and 64 hex<br />digits. The engine runs the package with this digest and no other. |  | MaxLength: 71 <br />MinLength: 71 <br />Pattern: `^sha256:[a-f0-9]\{64\}$` <br />Required: \{\} <br /> |


#### CompanyObjects



CompanyObjects is a company's own access to its class's object store.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `credentialsSecretRef` _[SecretReference](#secretreference)_ | credentialsSecretRef is a Secret, in the Company's namespace, holding<br />the keys accessKeyID and secretAccessKey (S3AccessKeyIDKey,<br />S3SecretAccessKeyKey) the engine reaches its class's S3 bucket with:<br />Crewlet's store.objects.s3.access_key_id and secret_access_key. Used<br />only while the class's objects.backend is S3.<br />Issue them per company, with a policy that admits the company's own<br />prefix of the bucket only (the class's objects.s3.prefix, expanded):<br />they are written into the engine pod's crewlet.yaml, and code the<br />tenant runs in the pod (a stdio MCP server, a harness) can read<br />them. Unset uses the pod's own credentials through the SDK's<br />default chain: a workload identity bound through the class's<br />serviceAccount.annotations, which every company of the class shares<br />unless it is scoped per tenant.<br />Neither key may hold a $\{NAME\} reference: they are written into the<br />crewlet.yaml as they are, where Crewlet replaces every one with a<br />value of the pod's environment, so the operator holds the pods back<br />(RuntimeReady=False ObjectCredentialsInvalid) until the key holds none. |  | Optional: \{\} <br /> |


#### CompanyReference



CompanyReference names the Company a namespaced object belongs to. The
Company is always in the referring object's own namespace: an object can be
part of exactly one company, and a reference across namespaces would let one
tenant attach objects to another's company.



_Appears in:_
- [IntegrationSpec](#integrationspec)
- [LLMProviderSpec](#llmproviderspec)
- [MCPServerSpec](#mcpserverspec)
- [ScheduleSpec](#schedulespec)
- [SeatSpec](#seatspec)
- [UnitSpec](#unitspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the metadata.name of a Company in this object's namespace. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### CompanyRuntime



CompanyRuntime is a company's bounded overrides of its class.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `version` _string_ | version replaces the tag of the class's engine image, for example<br />v1.2.4. It is honoured only when the class sets<br />engine.allowVersionOverride; the operator refuses a version older than<br />the one the company's data was last written by. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9_][A-Za-z0-9_.-]\{0,127\}$` <br />Optional: \{\} <br /> |
| `env` _[EnvVar](#envvar) array_ | env adds environment variables to the engine container, for platform<br />wiring the engine reads from its environment. They are merged over the<br />class's podTemplate.spec.env by name: a variable here replaces the<br />class's variable of the same name. They are the engine's environment,<br />not that of the processes it starts: a Stdio tool server is handed only<br />the part Crewlet's allowlist names, such as PATH and the TLS and proxy<br />variables, a harness that part and the variables its Crewlet profile<br />passes through, such as AntigravityCLI's GOOGLE_CLOUD_PROJECT, and a<br />seat's executor run that part alone<br />(the allowlist: PATH, the locale, TERM, TZ, the TLS trust and proxy<br />variables), its TZ set to the zone Crewlet reads a limit's reset in<br />(UTC where TZ names no zone it knows). So a variable a tool server<br />reads goes in its MCPServer's env (docs/guides/tool-servers.md), one a<br />harness reads in the engine's pod in its LLMProvider's spec.env,<br />and one a seat's executor run reads in the Seat's spec.sandbox.env.<br />Names starting with CREWLET_ or OTEL_ are the operator's own.<br />ANTHROPIC_API_KEY and OPENAI_API_KEY are refused too: each is a model<br />provider's key, and a value here would be a credential outside the<br />engine's secret store, the first of them read as the key of a ClaudeCode<br />provider in auth mode api-key that names none; give the provider its key<br />with auth.apiKeySecretRef. |  | MaxItems: 32 <br />Optional: \{\} <br /> |


#### CompanySignInSettings



CompanySignInSettings is the company's sign-in policy, Crewlet's sign_in,
held within its EngineClass's spec.signIn: a value past a limit is refused
by the engine (Applied=False). Every value left out is Crewlet's default.
Beside it, oidcClientID is the company's client at its class's issuer.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `requireSecondFactor` _boolean_ | requireSecondFactor is whether a person signing in with a password<br />must also give a code from an authenticator app. Unset is true. false<br />needs a class whose spec.signIn.secondFactor is Optional. Crewlet's<br />`sign_in.require_second_factor`. |  | Optional: \{\} <br /> |
| `minPasswordLength` _integer_ | minPasswordLength is the shortest password a person may set, from 12<br />to 256 characters. Unset is 12. Crewlet's<br />`sign_in.min_password_length`. |  | Maximum: 256 <br />Minimum: 12 <br />Optional: \{\} <br /> |
| `sessionLifetimeSeconds` _integer_ | sessionLifetimeSeconds is the longest a session lives from sign-in,<br />however it is used, from an hour (3600) to 30 days (2592000). Unset is<br />7 days. A shorter value ends a live session at its next request; a<br />longer one reaches only sessions signed in after it. Crewlet's<br />`sign_in.session_lifetime_seconds`. |  | Maximum: 2.592e+06 <br />Minimum: 3600 <br />Optional: \{\} <br /> |
| `idleTimeoutSeconds` _integer_ | idleTimeoutSeconds is how long a session lives unused before its<br />person signs in again, from 15 minutes (900) to 30 days (2592000).<br />Unset is 12 hours. Crewlet's `sign_in.idle_timeout_seconds`. |  | Maximum: 2.592e+06 <br />Minimum: 900 <br />Optional: \{\} <br /> |
| `stepUpSeconds` _integer_ | stepUpSeconds is how long one proof of identity authorises sensitive<br />changes before it is asked for again, from 5 minutes (300) to a day<br />(86400). Unset is an hour. Crewlet's `sign_in.step_up_seconds`. |  | Maximum: 86400 <br />Minimum: 300 <br />Optional: \{\} <br /> |
| `issuerGraceSeconds` _integer_ | issuerGraceSeconds is how long a session opened through the class's<br />OpenID Connect issuer goes on while the issuer does not confirm it, past<br />the hour in which it is asked, from none (0) to a day (86400). Unset is<br />4 hours. Crewlet's `sign_in.issuer_grace_seconds`. |  | Maximum: 86400 <br />Minimum: 0 <br />Optional: \{\} <br /> |
| `oidcClientID` _string_ | oidcClientID is this company's client at the OpenID Connect issuer its<br />class names (EngineClass spec.signIn.oidcIssuer): a public client with<br />no secret, whose one redirect URI is the company's<br />status.endpoints.dashboardBaseURL followed by /auth/oidc/callback. Set,<br />people the company links to the issuer sign in through it; unset, nobody<br />does. Not the company document's: Crewlet's api.auth.oidc.client_id in<br />the data pod's crewlet.yaml, so a change restarts the data pod. |  | MaxLength: 255 <br />MinLength: 1 <br />Pattern: `^[!-~]+$` <br />Optional: \{\} <br /> |


#### CompanySpec



CompanySpec is a company: the engine that runs it and the company-wide part
of its document. Its units, seats, model providers, tool servers and
integrations are objects of their own that name the Company in their
spec.companyRef.



_Appears in:_
- [Company](#company)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `engineClassName` _string_ | engineClassName is the EngineClass the company runs with. Unset uses<br />the class annotated crewlet.ai/is-default-class=true.<br />Whoever may write a Company may name any class, including one that<br />offers platformLLMProviders or larger limits; a class admits only the<br />namespaces its spec.allowedNamespaces selects, and a Company in any<br />other is not accepted (ClassNotAllowed). |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `companyName` _string_ | companyName is the company's name. Crewlet derives every seat's<br />identity from it and the seat's handle, so it cannot be changed: a new<br />name would orphan every seat's memory. Crewlet's `name`. |  | MaxLength: 256 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `mission` _string_ | mission is one line on what the company is for; every seat's prompt<br />carries it. Crewlet's `mission`, held to its bounds: at most 1024<br />characters and one line, both judged with the space around it trimmed<br />(CEL's trim() is Go's strings.TrimSpace, which Crewlet trims with, and<br />size() counts characters as Crewlet does).<br />Judged only when it CHANGES, as Crewlet judges a charter: a Company<br />written before these bounds keeps applying, and is refused only for a<br />mission it edits and leaves at fault. maxLength is the bound this field<br />had before them, kept so such a Company stays valid; it also bounds the<br />rules' cost. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `vision` _string_ | vision is a longer statement of where the company is going, in<br />paragraphs if it needs them. Crewlet's `vision`, held to its bound: at<br />most 2048 characters with the space around it trimmed, judged only when<br />it changes, and with the bound it had before as maxLength, as on<br />mission. |  | MaxLength: 8192 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `policies` _string array_ | policies are company-wide rules every seat's prompt carries, one item<br />of a list each. Crewlet's `policies`, held to its bounds: at most 25,<br />each with the space around it trimmed not blank, at most 1024<br />characters and one line, and none a repeat of another.<br />Judged on what a change makes, as Crewlet judges it: a policy the<br />Company already held is not judged again, so reordering and removing<br />policies are never refused; the count only when it passes 25 and grows;<br />a repeat only when the change adds a copy. One difference is forced by<br />the API server's budget for a rule's cost: this API recognises a policy<br />it already held, and a repeat, by its exact text, where Crewlet compares<br />them trimmed. Two policies differing only in the space around them are<br />admitted here and refused by Crewlet's write, which the Company reports<br />as Applied=False. maxItems and items' maxLength are the bounds this<br />field had before, as on mission. |  | MaxItems: 64 <br />items:MaxLength: 2048 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `timeZone` _string_ | timeZone is the company's clock, an IANA time zone such as<br />Europe/Berlin: where its days begin for budgets, due dates and<br />schedules. Unset is UTC. Crewlet's `timezone`. |  | MaxLength: 64 <br />MinLength: 1 <br />Pattern: `^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+)*$` <br />Optional: \{\} <br /> |
| `tracker` _[TrackerSettings](#trackersettings)_ | tracker is which work tracker the company runs. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `knowledge` _[KnowledgeSettings](#knowledgesettings)_ | knowledge is which knowledge base the company runs. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `inbox` _[InboxSettings](#inboxsettings)_ | inbox is the company's policy over a person's inbox. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `signIn` _[CompanySignInSettings](#companysigninsettings)_ | signIn is how the company's people sign in: whether a second factor is<br />required, the shortest password, and how long a session and a proof of<br />identity last. Crewlet's `sign_in`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `founder` _[FounderSeed](#founderseed)_ | founder seeds the company's first person: an invitation to admin on a<br />Human seat, whose link whoever provisions the company mints and<br />delivers, issued while nobody has joined. Crewlet's api.auth.founder,<br />which the engine reads at start, so a change restarts the data pod. |  | Optional: \{\} <br /> |
| `atlas` _[AtlasSettings](#atlassettings)_ | atlas is the company's policy over its atlas, the map of what it runs<br />on: its history's horizon, how often its vendors are read for it, and<br />whether its agents record in it. Crewlet's `atlas`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `diagnostics` _[DiagnosticsSettings](#diagnosticssettings)_ | diagnostics is what the engine may say about its own defects outside<br />the company. Crewlet's `diagnostics`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `chat` _[ChatSettings](#chatsettings)_ | chat is which chat surface the company runs: Chatlet, Crewlet's own,<br />unless it is connected to Slack. Crewlet's `chat`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `tokenBudget` _[TokenBudget](#tokenbudget)_ | tokenBudget caps the tokens all seats together may spend per window.<br />Each window binds every agent seat, so Crewlet refuses one below<br />turn_engine.executor_min_budget_tokens (Crewlet's default unless<br />spec.engineConfig sets turn_engine): an executor launch needs that<br />much of every window left, and a seat under a smaller ceiling would<br />never launch one. The refusal comes from the engine's dry run,<br />Invalid on the Company.<br />Crewlet's `token_budget`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `llm` _[CompanyLLMSettings](#companyllmsettings)_ | llm is how the company chooses among its model providers. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `assistant` _[CompanyAssistant](#companyassistant)_ | assistant configures Ask Crewlet, which is off until its model is<br />set. Crewlet's `assistant`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `sandbox` _[SandboxSettings](#sandboxsettings)_ | sandbox tunes the boxes the company's agent seats' executors run in,<br />on the engine pods that hold the seats. Unset takes Crewlet's defaults:<br />the operator writes Crewlet's providers.sandbox for every company. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `integrations` _[CompanyIntegrationSettings](#companyintegrationsettings)_ | integrations is company-wide integration behaviour. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `modules` _[CompanyModule](#companymodule) array_ | modules are the integrations the company installs beside Crewlet's<br />own. The engine fetches each package, holds it to its digest and keeps<br />it; one it can't have refuses the change. An Integration with a module<br />member connects one. |  | MaxItems: 100 <br />Optional: \{\} <br /> |
| `mcpRegistry` _[CompanyMCPRegistry](#companymcpregistry)_ | mcpRegistry is the community MCP registry Crewlet's Settings › MCP &<br />tools searches beside its curated catalogue when somebody adds a tool<br />server. Unset, there is no community search. Crewlet's `mcp_registry`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `engineConfig` _[EngineConfigEntry](#engineconfigentry) array_ | engineConfig is passed through into the company document as written,<br />for the engine's tuning blocks that have no field here: turn_engine,<br />scheduling, skill_variables, artifacts and the<br />notification_* settings, spelled as Crewlet spells them. Each entry is<br />one top-level key of the document and its value. The operator does not<br />interpret it; the engine validates it in the dry run before every<br />apply, and a refusal is reported on the Company.<br />It may not set what another field or object of this API owns: name,<br />mission, vision, policies, timezone, tracker, knowledge, inbox, atlas, diagnostics, chat,<br />token_budget, assistant, providers, integrations, modules, mcp_registry,<br />mcp_servers, roles or units. Every position Crewlet holds a credential<br />in lives under one of those keys or under code, below, so engineConfig<br />can never carry a credential: the API server refuses a Company whose<br />engineConfig names one of them, before anything is stored.<br />Nor may it set code, Gitlet's block. Gitlet, the engine's own git host,<br />keeps the company's git repositories in the engine, and v1alpha1 does<br />not offer it: Gitlet serves them only from a node with the gitlet role and<br />a cache of them on its volume, and no pod the operator runs has either,<br />so a document that set code would declare repositories nothing can<br />clone or push. The block also holds credentials: a repository's import<br />and mirror credentials (code.repos[].import, mirror_from and mirror_to)<br />and the secrets its checks are given (code.checks.env).<br />Nor may it set email, agents' email: an address for every agent, at a<br />mail server inside the engine. The operator can't run it yet: other mail<br />servers reach that one at port 25 of a public address, which nothing the<br />operator makes for a company has. |  | MaxItems: 64 <br />Optional: \{\} <br /> |
| `config` _[ConfigSettings](#configsettings)_ | config is how the operator manages the company's document. | \{ managementPolicy:Enforce \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `topology` _[CompanyTopology](#companytopology)_ | topology is how the engine is laid out in pods. | \{ data:map[replicas:1] \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `exposure` _[CompanyExposure](#companyexposure)_ | exposure overrides how the company is reached. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `runtime` _[CompanyRuntime](#companyruntime)_ | runtime is the company's bounded overrides of its class. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `objects` _[CompanyObjects](#companyobjects)_ | objects is the company's own access to its class's object store. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `engineBackup` _[CompanyEngineBackup](#companyenginebackup)_ | engineBackup is the company's own access to the bucket its class has its<br />backups copied to. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `boxLimit` _[BoxLimit](#boxlimit)_ | boxLimit caps the company's box pods for as long as whoever sets it<br />renews it, where the class sets spec.boxPods: a number of box pods<br />the boxes quota admits at once, and a lease past which the quota<br />admits no new box pod (BoxesOpen). It narrows what the class's boxes<br />quota allows and can never widen it. Unset, the class's quota alone<br />bounds the boxes. |  | Optional: \{\} <br /> |
| `hold` _[CompanyHold](#companyhold)_ | hold stops new work across the company while the work already running<br />finishes, and tells its members why on the dashboard, where the class<br />sets spec.operate and the engine announces operate.hold (HoldApplied).<br />Removing it lifts the hold. The operator owns the engine's hold: a<br />hold written on the engine's limits record by any other means is<br />brought back to this field. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `withheld` _[WithheldFeature](#withheldfeature) array_ | withheld are the features the engine refuses the company's members,<br />linking each refusal to planPage, where the class sets spec.operate and<br />the engine announces operate.withheld (WithheldApplied): Crewlet's<br />withheld. Nothing the company holds is deleted; removing one gives it<br />back. The operator owns the engine's list and brings it back to this. |  | Enum: [Approvals TeamBudgets AuditLog AuditExport] <br />MaxItems: 4 <br />MinItems: 1 <br />Optional: \{\} <br /> |
| `planPage` _string_ | planPage is the https page where the company's plan is changed, which a<br />refusal links to with want set to the feature: Crewlet's plan_page. At<br />most 1024 bytes as stored, each '&' six. Unset, a refusal links nowhere. |  | MaxLength: 1024 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `suspend` _boolean_ | suspend stops the engine and keeps its data volumes; setting it back<br />to false starts it again. It takes effect whatever else is wrong with<br />the Company, even while it is not Accepted. Meanwhile the Company<br />reports Ready=False with the reason Suspended, and vendors keep<br />delivering webhooks, some disabling a subscription after a long run of<br />failed deliveries. |  | Optional: \{\} <br /> |
| `deletionPolicy` _[DeletionPolicy](#deletionpolicy)_ | deletionPolicy is what happens to the data volumes when the Company is<br />deleted. With Retain the keyring Secret is kept as well, since the<br />volumes cannot be read without it. | Retain | Enum: [Retain Delete] <br />Optional: \{\} <br /> |


#### CompanyStatus



CompanyStatus is what the operator observed about a Company.

_Validation:_
- MinProperties: 1

_Appears in:_
- [Company](#company)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions are Ready (the summary), Accepted, RuntimeReady,<br />SecretsSynced, ConfigApplied and Exposed, which Ready summarizes, and<br />EngineHealthy, IdentityClaimed, OperateServed, SeatsPlaced,<br />UsageTotalsReported, GaugesReported, BackupCurrent, BoxesOpen,<br />CredentialsPlaced, HoldApplied and WithheldApplied, which it does not:<br />seventeen types, each at most once, and room for a few more. |  | MaxItems: 24 <br />Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the metadata.generation this status describes. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `engine` _[EngineStatus](#enginestatus)_ | engine is what runs the company. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `topology` _[TopologyStatus](#topologystatus)_ | topology is the state of the company's pods. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `config` _[ConfigStatus](#configstatus)_ | config is the revision the engine runs. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `endpoints` _[CompanyEndpoints](#companyendpoints)_ | endpoints is where the company is reached. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `apiAccessSecretRef` _[SecretReference](#secretreference)_ | apiAccessSecretRef names the Secret, in the Company's namespace, that<br />holds a bearer token for the engine's API under the key token<br />(APIAccessTokenKey) and the API's in-cluster base URL under the key<br />url (APIAccessURLKey). It is for the company's consumers (a control<br />plane, a dashboard); the operator uses a token of its own, so revoking<br />this one never locks the operator out. Unset where the class's<br />spec.accessToken is None, which publishes no token.<br />The token holds Crewlet's admin grant, which takes in every app, so<br />whoever holds it can rewrite the company document where the operator<br />does not manage it, reveal every value in the engine's secret store<br />(the class's platform model keys included: it is a deployment's own<br />token, not a person's machine token, which Crewlet refuses a reveal),<br />and invite or create the company's people. Grant read on this Secret<br />only to whoever may do that, by resourceNames: read on every Secret of<br />the namespace also exposes <company>-api-tokens, <company>-keyring and<br /><company>-bootstrap. |  | Optional: \{\} <br /> |
| `apiTokens` _[APITokensStatus](#apitokensstatus)_ | apiTokens are the API tokens the engine's data pods admit, by id and SHA-256, never the value.<br />Only the operator writes it, and it decides from it whether a withdrawn token still opens the<br />engine (RuntimeReady=False, AccessTokenWithdrawn). |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `usageTotals` _[UsageTotalsStatus](#usagetotalsstatus)_ | usageTotals is the company's cumulative usage, as the engine last<br />answered GET /operate/v1/usage/totals to the operator, so that a reader<br />gets it from the Company rather than from the engine. The operator asks<br />every few minutes, only where the class sets spec.operate and the engine<br />announces the operate.usage_totals feature, and copies the answer<br />whole but for an agent it leaves out, whose last figure in the series<br />stays; an answer it could not read leaves the last one here<br />(UsageTotalsReported says why). Within one source and epoch no total<br />here ever decreases, an agent's included. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `gauges` _[GaugesStatus](#gaugesstatus)_ | gauges is what the company holds and does now, as the engine answered<br />GET /operate/v1/gauges to the operator. The operator asks every minute,<br />only where the class sets spec.operate and the engine announces the<br />operate.gauges feature, and writes an answer only when its gauges<br />differ from the ones here or GaugesReported was not True, so an idle<br />company costs no write. While GaugesReported is True these are the<br />engine's latest answer; otherwise they are the last one read. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `hold` _[CompanyHoldStatus](#companyholdstatus)_ | hold is the company's hold as the engine last reported it on its<br />limits record to the operator, where it holds the company; unset where<br />it holds nothing or the operator has not read a hold. HoldApplied says<br />whether it is the one spec.hold asks for. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `withheld` _string array_ | withheld are the features the engine last reported withholding, in this<br />API's spelling (a later engine's own name in PascalCase), unset for none.<br />WithheldApplied says whether they are the ones spec.withheld asks for. |  | MaxItems: 16 <br />items:MaxLength: 63 <br />items:MinLength: 1 <br />items:Pattern: `^[A-Z][a-z0-9]*([A-Z][a-z0-9]*)*$` <br />Optional: \{\} <br /> |
| `planPage` _string_ | planPage is the plan page the engine last reported linking refusals<br />to, unset for none. |  | MaxLength: 1024 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `backup` _[BackupStatus](#backupstatus)_ | backup is what became of the company's scheduled backups, where its<br />class sets spec.backup: when the operator last asked for one, when<br />the newest one taken and the newest one shipped were taken, and the<br />last failure. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### CompanyTopology



CompanyTopology is how a company's engine is laid out in pods: one data pod
that holds the estate, serves the API and runs the background workers, and
the seat pools, stateless pods that run the seats placed in them. Without
seat pools every seat runs on the data pod.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `data` _[DataTopology](#datatopology)_ | data is the pods that hold the estate. | \{ replicas:1 \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `defaultSeatPool` _string_ | defaultSeatPool is the pool of every agent seat whose Seat names no<br />spec.placement.pool: data, or the name of a Shared pool of seatPools. | data | MaxLength: 20 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br />Optional: \{\} <br /> |
| `seatPools` _[SeatPool](#seatpool) array_ | seatPools are stateless pods that run seats. They need the class's<br />spec.seatPools.policy Allowed, and together run at most its maxPods<br />pods. |  | MaxItems: 8 <br />Optional: \{\} <br /> |


#### ConfigSettings



ConfigSettings is how the operator manages a company's document.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementPolicy` _[ManagementPolicy](#managementpolicy)_ | managementPolicy says who owns the document. Under Enforce the data<br />pod's crewlet.yaml sets Crewlet's api.auth.company_writers to the<br />operator's own token, so the engine refuses every other credential a<br />change to the document; under Observe and Seed it sets none, and<br />Crewlet's authority table decides who may. The engine reads<br />crewlet.yaml only at start, so changing the policy to or from Enforce<br />restarts the data pod. | Enforce | Enum: [Enforce Observe Seed] <br />Optional: \{\} <br /> |


#### ConfigStatus



ConfigStatus is the revision of the company document the engine runs.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyStatus](#companystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `revisionID` _string_ | revisionID is the engine's id of the last revision the operator saw<br />run the rendered document: the one it applied, one the engine<br />activated with the same content (a reload), or, under Observe, the<br />one it found in sync. Under Seed it is the revision the document was<br />seeded as. |  | MaxLength: 128 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `epoch` _integer_ | epoch is the engine's activation counter for that revision. The<br />engine applies a revision asynchronously; it runs it once the applied<br />epoch its /health reports has reached this. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `appliedHash` _string_ | appliedHash is the hash of the rendered document and of the values<br />of the Secret keys it references, as the revision recorded runs<br />them: the operator's last write, or a revision it found running that<br />document after every value it wrote. The values enter it only as<br />keyed fingerprints, so it reveals nothing about them. |  | MaxLength: 128 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `appliedAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | appliedAt is when the operator activated the revision this records,<br />or found the engine running it where it adopted a revision of the<br />rendered document it did not write (a reload), or a write of its own<br />whose activation the engine could not confirm (unconfirmed), which may<br />have landed any time since it was written: what the operator's wait<br />for the engine to apply its epoch counts from. |  | Optional: \{\} <br /> |
| `objects` _[AppliedObjectCounts](#appliedobjectcounts)_ | objects counts the objects the revision was rendered from. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `unconfirmed` _[UnconfirmedRevision](#unconfirmedrevision) array_ | unconfirmed are the revisions of the rendered document the operator<br />wrote, which the engine stored, and whose activation the engine sent<br />to its fleet and could not confirm (a 503 naming the revision it<br />stored): the fleet may run one of them or none. Before it writes<br />again, the operator reads which revision the engine runs. If it runs<br />one of these, that write landed: status.config records it as the<br />operator's write, as though the engine had confirmed it. If it runs the<br />revision one of them was built on, that one has not landed and still<br />may, so it stays, and the write is sent again on the same condition,<br />which the engine refuses once one of them lands. Any other can no<br />longer land, and goes, to overtaken where it was written into an<br />engine that ran no document. A reload the operator asks for, to<br />activate a revision of its own again, is recorded here too when the<br />engine stores it and cannot confirm activating it, as a write of that<br />revision's document, whether or not a read after it could say which<br />revision runs. They are oldest first, and a seventeenth drops the<br />oldest. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `overtaken` _[UnconfirmedRevision](#unconfirmedrevision) array_ | overtaken are writes from unconfirmed into an engine that ran no<br />document that another revision the engine activated has overtaken.<br />None of them can land any more, and under Seed one of them is taken as<br />the seed whatever revision runs now: the engine stored it while it had<br />none, so either it landed and was replaced since, or another writer's<br />create reached the engine first, which nothing the engine says tells<br />apart. Each is kept until a reconcile decides with it, and they go<br />once status.config records a revision of the rendered document in<br />sync, a write of it, or the seed. They are oldest first, and a<br />seventeenth drops the oldest. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `placement` _[RevisionPlacement](#revisionplacement)_ | placement is where the revision the engine runs pins its agent seats,<br />read from the engine's document under every management policy. The<br />operator keeps a seat pool's pods running while the running revision<br />pins a seat to them, even after the pool or the seat's placement is<br />gone from the spec: a pod stopped while its seat is still pinned to<br />it would leave the seat held by nobody, and a blocked document keeps<br />the last good revision running. Once a revision that pins nothing to<br />them runs, the pods are deleted. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### ConfluenceIntegration



ConfluenceIntegration turns Confluence on for a company: page changes wake
the seats they concern, and the company may run Confluence as its knowledge
base (the Company's spec.knowledge.backend Confluence). It maps onto
Crewlet's integrations.confluence. Each seat's Confluence identity is its
own token, a credential of the MCPServer named atlassian in its Seat's
spec.mcp.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `url` _string_ | url is a Data Center instance's or a Cloud site's base URL. Unset<br />with cloudID unset, the company's Atlassian Integration discovers the<br />site. Crewlet's `url`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `cloudID` _string_ | cloudID is an Atlassian Cloud site's id; requests go through the API<br />gateway of the Cloud siteURL is on: Atlassian Government Cloud's,<br />api.atlassian-us-gov-mod.com, for a site under<br />atlassian-us-gov-mod.net, and api.atlassian.com otherwise. Crewlet's<br />`cloud_id`. |  | MaxLength: 64 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9-]+$` <br />Optional: \{\} <br /> |
| `siteURL` _string_ | siteURL is the site's address as a browser opens it, for the links<br />the engine hands people; needed with cloudID, which is read through<br />the gateway of this site's Cloud. Unset is url. Crewlet's<br />`site_url`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `email` _string_ | email is the account's address, for Confluence Cloud's basic<br />authentication. Unset sends the token as a bearer token. Crewlet's<br />`email`. |  | MaxLength: 254 <br />MinLength: 3 <br />Pattern: `^[^@\s]+@[^@\s]+$` <br />Optional: \{\} <br /> |
| `tokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | tokenSecretRef is the Secret key holding the API token (Cloud) or<br />personal access token (Data Center) of the account a seat without a<br />Confluence credential of its own searches as, which also reads the<br />tool-skill pages. Crewlet's `token`, a credential position. |  | Required: \{\} <br /> |
| `webhookSecretRef` _[SecretKeyReference](#secretkeyreference)_ | webhookSecretRef is the Secret key holding the secret a Data Center<br />instance signs webhook deliveries with. Required for Data Center.<br />Crewlet's `webhook_secret`, a credential position. |  | Optional: \{\} <br /> |
| `webhookTokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | webhookTokenSecretRef is the Secret key holding the token a Confluence<br />Cloud webhook carries in its delivery URL, Cloud signing nothing: at<br />least 26 characters, random. Crewlet's `webhook_token`, a credential<br />position. |  | Optional: \{\} <br /> |


#### ConfluenceSeatIntegration



ConfluenceSeatIntegration is a seat's access on Confluence. It maps onto
Crewlet's role integrations.confluence and needs the company's Confluence
Integration. With the company's Atlassian Integration the engine creates
the seat's account, grants it Confluence and gives it the access in the
spaces; without one the account is made outside the engine, and the engine
reports the seat's access as managed outside Crewlet. A site with
Confluence's role-based access grants by spaceRole; a site without it
grants space permissions by operation.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat is on Confluence. False takes away the<br />account's access in its spaces and narrows its token, and keeps the<br />account and its Confluence product access. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `spaceRole` _string_ | spaceRole is the space role the seat holds in each of spaces, by its<br />id on the site (Confluence's role-based access): Viewer, Collaborator,<br />Manager, Admin, or a custom role. The engine checks it against the<br />site's roles on every pass, and reports one that no longer exists<br />rather than falling back to another. It or operations is required<br />while the seat is on in spaces; with neither and no spaces, the seat<br />holds Confluence product access only. Crewlet's `space_role`. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9][A-Za-z0-9_:-]*$` <br />Optional: \{\} <br /> |
| `operations` _string array_ | operations are Confluence's space permissions, as<br /><operation>:<target> under Confluence's own names, such as read:space<br />or create:page, the seat holds in each of spaces, for a site whose<br />role-based access is off. Crewlet's `operations`. |  | MaxItems: 64 <br />items:MaxLength: 64 <br />items:MinLength: 3 <br />items:Pattern: `^[a-z_]+:[a-z_]+$` <br />Optional: \{\} <br /> |
| `spaces` _string array_ | spaces are the spaces, by key, the seat holds spaceRole or<br />operations in. Each must be a space the company's document names, as<br />a Unit's or a Seat's spec.space: Crewlet refuses another, which the<br />engine's dry run reports as Invalid on the Seat. Crewlet's `spaces`. |  | MaxItems: 128 <br />items:MaxLength: 255 <br />items:MinLength: 1 <br />items:Pattern: `^~?[A-Za-z0-9]+$` <br />Optional: \{\} <br /> |


#### ContainerWebhookMode

_Underlying type:_ _string_

ContainerWebhookMode is how webhooks are registered at GitHub: once on the
organization, or once per repository. It maps onto Crewlet's org_webhook
(Auto is `auto`, Require is `true`, Never is `false`).

_Validation:_
- Enum: [Auto Require Never]

_Appears in:_
- [GitHubProvisioning](#githubprovisioning)
- [GitLabEngineProvisioning](#gitlabengineprovisioning)

| Field | Description |
| --- | --- |
| `Auto` | ContainerWebhookAuto uses one organization hook where the token may<br />create one, and per-repository hooks otherwise.<br /> |
| `Require` | ContainerWebhookRequire demands an organization hook.<br /> |
| `Never` | ContainerWebhookNever always registers per-repository hooks.<br /> |


#### DataPodSettings



DataPodSettings sizes the pods that hold a company's estate. In v1alpha1 a
company runs exactly one data pod, which also serves the API, runs the
background workers and runs every seat placed in the pool data.



_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `allowedReplicas` _integer array_ | allowedReplicas is the set of data-pod counts a Company of this class<br />may choose in spec.topology.data.replicas. v1alpha1 runs exactly one<br />data pod, so the only value admitted is 1; 3 and 5, a highly available<br />estate, are added when the operator can run them. | [1] | MaxItems: 1 <br />MinItems: 1 <br />items:Enum: [1] <br />Optional: \{\} <br /> |
| `maxConcurrentTurns` _integer_ | maxConcurrentTurns is how many turn segments a data pod runs at once in<br />the engine: Crewlet's node.max_concurrent. Unset takes the engine's<br />default, 32. What a segment is, and what an executor run is not, is as<br />seatPools.defaults.maxConcurrentTurns says of a seat pod. A change<br />restarts each company's data pod. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `resources` _[ResourceRequirements](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#resourcerequirements-v1-core)_ | resources are the compute resources of the engine container. Its<br />memory holds the engine, the harness processes its providers run in its<br />process (each provider's maxConcurrent of them, 120 to 630 MiB each),<br />the Direct executor runs of the seats it holds, each one harness and the<br />tools it starts, the stopped processes<br />of each Direct run parked on a person's question, which keep their<br />memory until the run resumes or its pause TTL expires, and, one at a<br />time, the export of a Direct OpenCode run's session Crewlet saves or<br />packs, up to about ten times the session at its peak; a save waits<br />while the container lacks the room. A run that takes the container<br />past its limit can take the engine with it. Crewlet keeps a line of the<br />container's memory for its Direct runs, and one of 3,048 MiB for the<br />processes that rebuild its sessions' stores, out of its own memory<br />limit, and does not start where the container cannot hold one run<br />beside its own lines. It starts a run only where the container has the<br />memory and the CPU for it beside those already there, by what the<br />agent's last runs used, and has the others wait: so these resources, not<br />a number of runs, say how much the pod takes on (Crewlet's deployment<br />guide, "How many runs a node takes"). |  | Optional: \{\} <br /> |
| `storage` _[DataStorage](#datastorage)_ | storage is the data volume each data pod gets. |  | Required: \{\} <br /> |
| `startupSeconds` _integer_ | startupSeconds is how long a data pod's engine may take, from its<br />start, to answer /health 200: the time it takes to recover what it holds<br />on its volume (the store, the event stream, the replicated estate) and<br />bring its broker up. Crewlet waits that recovery out rather than<br />bounding it, because it grows with the data, so the startup probe is<br />what bounds it: it allows at least this long from the container's<br />start, and less than ten seconds more. A boot that runs past it is<br />restarted and begins its recovery again, so err long: a window that is<br />too long costs nothing on a healthy boot, only the time to restart one<br />that hung.<br />It is at least every bound Crewlet puts on a data pod's boot, laid end<br />to end, which a window may not cut short: 1878 seconds, or 2018 with<br />objects.backend S3, whose bucket every boot probes. A value an older<br />floor admitted, which the API server keeps until the field is written<br />again, gives way to those bounds. They are its waits<br />for its own broker and store (provisioning the event stream, the<br />coordination buckets, the object store and the state logs, two minutes<br />a window on the broker of one member a data pod runs, and the requests<br />around them), never for a peer or a seat pod. One of them grows with<br />what the node holds and is left to the recovery's share, as the<br />recovery is: the claim of each batch of a seat pod's events the node<br />kept and could not settle, 15 s a batch. And a read of a state log's<br />state is counted at the 30 s Crewlet asks it for while the broker<br />answers none, past which it gives the read up, and a read of a record<br />at those 30 s and the time its reply takes to be built and read, at<br />most 11 s for the largest record a log holds, so no broker that never<br />answers holds a boot past the window. Unset derives it from<br />the data volume: that floor plus six seconds per GiB of the volume.<br />That is four times the second and a half per GiB Crewlet measured<br />recovering after a crash on a fast local disk, for volumes that are<br />network-attached; set this for disks slower than that. Nothing the<br />company configures counts: the engine answers /health once it has<br />recovered, and only then reads the company's secrets, starts its tool<br />servers and restores its harnesses' logins.<br />Changing it changes the data pods' template, which restarts them. |  | Maximum: 86400 <br />Minimum: 1878 <br />Optional: \{\} <br /> |
| `terminationGracePeriodSeconds` _integer_ | terminationGracePeriodSeconds is how long a data pod may take to stop.<br />The engine finishes the turn segments it runs in its own process<br />before it exits (a seat's launch, the collection of its run, the<br />review) and puts no bound on that itself; after<br />them, on a pod that runs seats, as a data pod does, its own stop can<br />take about 141 s more, its sandbox coordinator's records among it, so<br />Crewlet asks for a pod's longest segment plus 150 s, plus its preStop<br />sleep, which Kubernetes counts inside the grace. So the default is 455<br />seconds: a long segment of five minutes, those 150 s and the data<br />pod's 5 s preStop sleep, rather than the Kubernetes default of thirty<br />seconds, which covers none of it. Beside its wait for turns the drain<br />saves the session of each Direct run whose session moved, for at most<br />30 s, which the segment holds wherever it is 30 s or more. A seat's<br />executor run is not waited for: a Direct one on the pod is a process<br />of it and ends with it, its box with the pod's sandboxes volume, and<br />Crewlet carries its round on in a fresh run once the pod is back,<br />continuing its newest save where one landed. | 455 | Maximum: 3600 <br />Minimum: 30 <br />Optional: \{\} <br /> |
| `scratchSizeLimit` _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#quantity-resource-api)_ | scratchSizeLimit caps the emptyDir a data pod keeps its /tmp and HOME<br />on: what the processes the engine runs on the pod write off its data<br />volume, the packages and files of the stdio tool servers it starts<br />(a launcher such as npx or uvx installs a server under HOME), git's<br />and their scratch files, the sockets of its tool sessions, and what a<br />seat's Direct executor run writes outside its box. Crewlet points a<br />run's temporary directories into its box but confines it to nothing<br />else, so a command that names /tmp or the engine's home outright<br />writes here. A pod that writes more is evicted, with every run and<br />turn on it and the company's API; its data volume is untouched. Unset<br />is 10Gi.<br />It holds the executor sessions Crewlet keeps, too, unless a company turns<br />them off (turn_engine.conversation_session.enabled: false in its<br />spec.engineConfig): a run's session waits here, sealed, from the run's<br />collection until its upload to the object store is done, and so does<br />each save of a run's session as it works and as the pod drains, four at<br />most at once. Each is a sealed text of 48 MiB at most, and each large<br />payload it keeps apart (a PDF or an image a run read) sealed beside it,<br />94 MiB at most together, beside the spool its scrub keeps the session in<br />as it reads it, which it gives back as the seal writes, and Crewlet<br />holds them all to one room of 481 MiB a pod, the four<br />saves and one more session at their bound. It rebuilds the SQLite<br />stores a session keeps (Antigravity CLI's, Grok Build's) here too, in<br />a room of 800 MiB a pod, so the two rooms come to 1281 MiB. A run's last<br />session that finds no room within a minute is not kept, and the turn's<br />next launch continues its newest kept one. A launch that continues a<br />session streams it from the object store into its box and spools none<br />of it here. The 10Gi default holds those rooms beside the rest with<br />plenty to spare; the 1425Mi minimum holds them beside the files of a few<br />small processes, not a tool server's packages. Neither counts the temporary database and sort<br />spill the store writes under /tmp as it copies itself for a snapshot or a<br />backup, which grow with the store: give a class whose data pods hold a<br />large store room for them.<br />It does not hold the live output of the harnesses the engine runs on<br />the pod: Crewlet captures each one's output into files on the data<br />volume, unlinked as the harness starts, 64 MiB of room as a call starts<br />and up to 128 MiB while it runs, and bounds them itself.<br />It bounds and reserves as sandboxSizeLimit does, and the<br />ephemeral-storage limit in resources bounds the two together with the<br />container's own writes. Changing it changes the data pods' template,<br />which restarts them. |  | Optional: \{\} <br /> |
| `sandboxSizeLimit` _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#quantity-resource-api)_ | sandboxSizeLimit caps the emptyDir a data pod keeps its sandboxes in,<br />at /var/lib/crewlet-sandboxes: the boxes Crewlet makes on the pod<br />itself for the executor runs it places there (its direct cell, under<br />Crewlet's providers.sandbox.local.state_dir): one for each run of an<br />agent seat of the pod, up to the Seat's maxConcurrentRuns (two unless<br />set, and no fixed number for a Seat whose concurrency is Auto and that<br />sets none), and one for each run parked on a person's question, which frees<br />its place for the seat's next run and keeps its box, its processes<br />stopped, until it resumes or its pause TTL expires (the Seat's<br />pauseTTLSeconds, else the Company's spec.sandbox.defaultPauseTTLSeconds,<br />1800 seconds unless set; 0 removes the box at once). A box holds the<br />run's checkout, its harness's home and temporary files, whatever the<br />run installs and builds, and an OpenCode save's staging, the session's<br />export and its gzip, one at a time. A pod whose boxes write more is<br />evicted, with every run and turn on it; its data volume is untouched.<br />Unset is 20Gi. It bounds the boxes alone: what a run writes outside its<br />box counts against scratchSizeLimit, or, under /var/lib/crewlet,<br />against the data volume.<br />A box is removed when its run ends, or kept, stopped, for its<br />conversation's next turn (Crewlet's kept boxes), within a budget the<br />operator renders as Crewlet's<br />providers.sandbox.local.kept_boxes_max_bytes: this limit less 5 GiB, the<br />largest box Crewlet measured rounded up, for each run the pod's seats<br />may hold at once, their maxConcurrentRuns together as if every seat of<br />the data pods ran on one. Crewlet holds every node to one budget, so it<br />is the least of the company's engine pods that run a seat, this one's<br />and seatPools.defaults.sandboxSizeLimit's; at most 16 TiB, and 0,<br />keeping no box, below 5 GiB or where one of those pods runs a Seat held<br />to no number of runs, which no limit is sure to hold. With both limits<br />unset and every seat on the data pods, one seat keeps 10 GiB and two<br />keep none. The engine reads<br />the node's disk, not this limit, so the budget is what keeps its kept<br />boxes from evicting the pod; a run parked on a question shares it.<br />It bounds the boxes and reserves nothing: the scheduler places the<br />pod by the ephemeral-storage request in resources, and an<br />ephemeral-storage limit there bounds the container's own writes and<br />every emptyDir of the pod together, so give it room for this one.<br />Changing it changes the data pods' template, which restarts them. |  | Optional: \{\} <br /> |


#### DataStorage



DataStorage is the volume each data pod keeps the company's estate on.



_Appears in:_
- [DataPodSettings](#datapodsettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `storageClassName` _string_ | storageClassName is the StorageClass of the data volumes. Unset uses<br />the cluster's default class. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `size` _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#quantity-resource-api)_ | size is the capacity requested for each data volume. It holds the<br />store, the event stream and the store's cache. There is no default: how<br />much a tenant may keep is a platform decision.<br />Three quarters of it is the engine's event stream, Crewlet's<br />stream.store_max_bytes: the stream reserves what a node keeps there up<br />front, and a fresh node refuses to boot on a share that cannot hold it<br />(Crewlet's engine.BrokerFloor, and its deployment guide's "minimum room<br />for a fresh node"). Its thirteen state logs' ceilings at their smallest<br />(Gitlet's code log among them, which a node reserves whether or not<br />the company hosts code) come to 8388608000 bytes, so a volume must be<br />at least 11Gi, whose share of 8.25Gi holds them. With objects.backend<br />NATS, the default, the object store's bucket reserves a quarter of the<br />share beside them, 11184810666 bytes in all, so such a class must give<br />at least 14Gi, whose share is 10.5Gi. A seat's executor sessions, with the<br />saves they replaced, reach up to twice<br />Crewlet's max_bytes_per_seat, 128 MiB at its default, so twenty seats<br />fill that bucket alone, and every upload is refused from then on: put<br />such a company's objects on S3. That is the least that boots: the<br />mailboxes and coordination buckets grow into what is left, so give a<br />company that runs for long more. The stream's ceiling is 64Ti<br />(config.StoreMaxBytesCeiling, a guard against a unit mistake), so a<br />volume larger than about 85Ti gives the stream 64Ti and the rest to the<br />store and its snapshots.<br />The floors are the volume's size, not the free space its filesystem<br />reports once it is made. The operator states the stream's share,<br />three quarters of the size the claim asks for (or, grown, was given),<br />as the broker's limit, so neither nats-server nor the engine sizes it<br />from the disk, as both do where the limit is unset; and no engine pod<br />the operator runs builds a code cache, the one other step of a boot<br />that can refuse for want of free space, which only a node with the git<br />role serving the company's code builds. So 14Gi's share of 10.5 GiB<br />holds the 11184810666 bytes a fresh node reserves with about 85 MiB to<br />spare, and 11Gi's of 8.25 GiB the 8388608000 of its logs with 448 MiB,<br />whatever filesystem the volume is made with. The disk still has to<br />hold that limit beside the node's own files, its store and the<br />store's snapshots: by mke2fs's default layout an ext4 filesystem<br />leaves about 13.7 GiB of 14Gi free made with -m0, as Kubernetes makes<br />it, and about 13.0 GiB with mke2fs's default 5% reserve for root, and<br />of 11Gi about 10.7 GiB and 10.2 GiB (computed from that layout, not<br />measured), so about 1.9 to 3.2 GiB beyond the stream's limit is<br />theirs. Backups, a donor's snapshot and the retention alarm read the<br />free space as they run, and refuse only their own work, never a boot.<br />It applies to the data volumes of companies created after it is set.<br />An existing company's volumes keep the size they were created with:<br />they are claimed through the StatefulSet's volume claim templates,<br />which Kubernetes does not let change, and growing a volume is a<br />decision about one company's storage class and data, not the class's.<br />Its owner expands the company's claim instead, and once the expansion<br />lands the operator sizes the stream from what the claim then has.<br />A class stored below the floor, under an older one, keeps its size,<br />and every Company created under it gets a volume no fresh node boots<br />on, so raise it. Until it is raised the API refuses any change to the<br />class's spec, or, with objects.backend S3, a change of its size that<br />leaves it below the floor. |  | Required: \{\} <br /> |


#### DataTopology



DataTopology is the pods that hold a company's estate.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyTopology](#companytopology)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `replicas` _integer_ | replicas is the number of data pods. It must be one of the class's<br />spec.data.allowedReplicas. v1alpha1 runs exactly one data pod, so 1 is<br />the only value admitted. A highly available estate of 3 or 5 is a<br />later addition, and it comes with a rule that the count cannot change<br />once set, because the event stream's replication is fixed when the<br />estate is created: admitting 3 or 5 before the operator can run them<br />would leave Companies that could never be corrected. | 1 | Enum: [1] <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### DataTopologyStatus



DataTopologyStatus is the state of a company's data pods.

_Validation:_
- MinProperties: 1

_Appears in:_
- [TopologyStatus](#topologystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `replicas` _integer_ | replicas is the number of data pods. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `readyReplicas` _integer_ | readyReplicas is the number of data pods that are ready. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `updatedReplicas` _integer_ | updatedReplicas is the number of data pods that run the current pod<br />template. |  | Minimum: 0 <br />Optional: \{\} <br /> |


#### DeletionPolicy

_Underlying type:_ _string_

DeletionPolicy is what happens to a company's data volumes when the Company
is deleted.

_Validation:_
- Enum: [Retain Delete]

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description |
| --- | --- |
| `Retain` | DeletionPolicyRetain keeps the data volumes and the keyring Secret<br /><name>-keyring that opens the secrets sealed on them. A Company created<br />again with the same name and namespace finds both and its estate again.<br /> |
| `Delete` | DeletionPolicyDelete deletes them with the Company.<br /> |


#### DiagnosticsSettings



DiagnosticsSettings is what the engine may say about its own defects outside
the company. It maps onto Crewlet's diagnostics block.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `issueReports` _[IssueReportsSettings](#issuereportssettings)_ | issueReports is whether the engine reports its own defects to the<br />project. Crewlet's `diagnostics.issue_reports`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### DictationSettings



DictationSettings is how each company's data pod serves voice dictation from
the engine's own recognizer: Crewlet's Tier A `dictation`. Each field left
unset takes Crewlet's default, and a class that says nothing serves it.
Allow the data pod about 400 MB more memory, and a fifth of a core per live
dictation, where people dictate. A seat pod serves no dictation.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled switches dictation on the data pods; unset is on. Crewlet's<br />dictation.enabled. |  | Optional: \{\} <br /> |
| `recognizerDir` _string_ | recognizerDir is a directory holding a recognizer prepared with<br />`crewlet speech prepare -dir`, which the engine reads and never writes.<br />A relative path is resolved against the store's directory,<br />/var/lib/crewlet/store on the data volume. Unset uses the recognizer<br />the published engine image carries, or downloads it on the first<br />dictation onto the data volume. At most 4096 bytes once the space<br />around it is trimmed, as Crewlet counts it. Crewlet's<br />dictation.recognizer_dir. |  | MaxLength: 4096 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `maxConcurrent` _integer_ | maxConcurrent is the most dictations a data pod transcribes at once,<br />from 1 to 1024; past it a person is told the engine is busy. Unset is<br />4 per available core. Crewlet's dictation.max_concurrent. |  | Maximum: 1024 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `sessionSeconds` _integer_ | sessionSeconds is the longest single dictation, in seconds of time and<br />of audio, from 1 to 3600. Unset is 300. Crewlet's<br />dictation.session_seconds. |  | Maximum: 3600 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `idleSeconds` _integer_ | idleSeconds ends a dictation that sent no audio for this long, from 1<br />to 300, and no longer than sessionSeconds. Unset is 15, so a<br />sessionSeconds under 15 needs an idleSeconds too. Crewlet's<br />dictation.idle_seconds. |  | Maximum: 300 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### DigitalOceanIntegration



DigitalOceanIntegration connects a company's DigitalOcean team, in which each
agent Seat whose spec.integrations.digitalocean is enabled has its own
personal access token. DigitalOcean lets no API create a token, so a person
creates each one in the control panel and pastes it on the dashboard, and the
engine proves its scopes against the seat's level, seals it, and revokes it
itself when the seat is turned off or its token replaced. It maps onto
Crewlet's integrations.digitalocean, so the Integration's provisioning is
Engine and it holds no agent's credential. DigitalOcean delivers nothing to
the engine: the Integration has no webhook.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `team` _string_ | team is the team the tokens act in, by its name as the control panel's<br />team menu shows it, on one line with no leading or trailing space.<br />Crewlet's `provisioning.team`. |  | MaxLength: 255 <br />MinLength: 1 <br />Pattern: `^[^\s$]([^\r\n\t$]*[^\s$])?$` <br />Required: \{\} <br /> |
| `atlasTokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | atlasTokenSecretRef is the Secret key holding a personal access token<br />made for the company's atlas alone, with read scopes only, which the<br />engine reads the team's Droplets, clusters, databases, load balancers,<br />domains, apps and buckets with. The engine refuses a token it proves<br />able to change anything and any seat's own token. Unset reads nothing<br />at DigitalOcean for the atlas. Crewlet's `atlas.token`, a credential<br />position. |  | Optional: \{\} <br /> |


#### DigitalOceanLevel

_Underlying type:_ _string_

DigitalOceanLevel is what a seat's DigitalOcean token may do in the
company's team, a fixed set of DigitalOcean's custom scopes. It maps onto
Crewlet's level (Read `read`, Operate `operate`, Administer `administer`),
least access first. Administer adds access that can outlive the token
(cluster credentials, database passwords, consoles), so the engine asks for
a fresh step-up before granting it.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [DigitalOceanSeatIntegration](#digitaloceanseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### DigitalOceanSeatIntegration



DigitalOceanSeatIntegration is a seat's own personal access token on
DigitalOcean. It maps onto Crewlet's role integrations.digitalocean and
needs the company's DigitalOcean Integration. A person creates the token in
DigitalOcean's control panel and pastes it on the dashboard; the engine
proves its scopes against the seat's level and seals it.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat has its own DigitalOcean token. False clears<br />its sealed token at once and revokes it at DigitalOcean. Crewlet's<br />`enabled`. |  | Required: \{\} <br /> |
| `level` _[DigitalOceanLevel](#digitaloceanlevel)_ | level is the set of scopes the token must hold. Unset is Read.<br />Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |


#### EngineBackupOffsite



EngineBackupOffsite is the bucket a class's data pods copy their backups to.
Each pod keeps to its own part of it, <prefix><company>-data-0/, and removes
there what it put there. A bucket that cannot be reached stops no pod: the
engine tries it again and says why (its log's backup_copy_failed).



_Appears in:_
- [EngineBackupSettings](#enginebackupsettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `s3` _[S3BucketSettings](#s3bucketsettings)_ | s3 is the bucket, best one of its own in an account of its own: what is<br />there holds every sealed credential of each company. Each Company names its<br />keys (spec.engineBackup.credentialsSecretRef). Crewlet's backup.offsite.s3. |  | Required: \{\} <br /> |
| `keepLast` _integer_ | keepLast is how many of a data pod's newest copies are kept there, from 1<br />to 100. Unset is 4. Crewlet's backup.offsite.keep_last. |  | Maximum: 100 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `keepDaily` _integer_ | keepDaily is of how many days (UTC), the newest that have a copy, the<br />last one is kept there beside keepLast, from 0 to 366. Unset is 14.<br />Crewlet's backup.offsite.keep_daily. |  | Maximum: 366 <br />Minimum: 0 <br />Optional: \{\} <br /> |


#### EngineBackupSettings



EngineBackupSettings is the schedule each company's data pod backs itself up
on: Crewlet's Tier A `backup`. The engine writes each copy, verified, on the
data volume, under /var/lib/crewlet/store/backups. That keeps its logs trimmed
and gives the company something to go back to, and is lost with the volume
unless offsite copies it to a bucket, or spec.backup has the operator move
backups off. The oldest copies go before the volume runs short, and one it has
no room for is skipped. Each field left unset takes Crewlet's default.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled switches the schedule; unset is on. Crewlet's backup.enabled. |  | Optional: \{\} <br /> |
| `intervalSeconds` _integer_ | intervalSeconds is how old the newest copy may be before the data pod<br />takes another, from half an hour to twelve hours: half of the 24 hours<br />past which the engine stops trimming its logs (Crewlet's<br />stream.tracker_retention.backup_max_age, which the operator leaves at its<br />default), so one missed run is no late backup. Unset is six hours.<br />Crewlet's backup.interval. |  | Maximum: 43200 <br />Minimum: 1800 <br />Optional: \{\} <br /> |
| `keepLast` _integer_ | keepLast is how many of the newest copies are kept, from 1 to 100. Unset<br />is 2. Crewlet's backup.keep_last. |  | Maximum: 100 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `keepDaily` _integer_ | keepDaily is of how many days (UTC), the newest that have a copy, the<br />last one is kept beside keepLast, from 0 to 366. Unset is 3. Crewlet's<br />backup.keep_daily. |  | Maximum: 366 <br />Minimum: 0 <br />Optional: \{\} <br /> |
| `offsite` _[EngineBackupOffsite](#enginebackupoffsite)_ | offsite is the bucket each finished backup is copied to as well, so that<br />a company outlives its data volume. Unset copies them nowhere, and with<br />enabled false there is none to copy. Crewlet's backup.offsite. |  | Optional: \{\} <br /> |


#### EngineClass



EngineClass is a platform's defaults and guard rails for running Crewlet
engines: the image, the size of the data pods, how companies are exposed,
and limits. A Company names one in spec.engineClassName; a platform that
hosts many tenants usually writes one class for each service tier it
offers them.

Anyone who may write a Company may name any class; a class admits the
namespaces its spec.allowedNamespaces selects, and no others.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `crewlet.ai/v1alpha1` | | |
| `kind` _string_ | `EngineClass` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[EngineClassSpec](#engineclassspec)_ | spec is the class's desired state. |  | Required: \{\} <br /> |
| `status` _[EngineClassStatus](#engineclassstatus)_ | status is the class's observed state. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### EngineClassSpec



EngineClassSpec is the defaults and guard rails a platform sets once for
every Company that names the class, the way a StorageClass does for volumes.
The data volume's floor and the data pods' startup window follow where the
class keeps files (see DataStorage.size and DataPodSettings.startupSeconds):
a company's object store cannot move under them, since Crewlet refuses to
start a node that names another store than the one it recorded, so the
backend a volume and a window were sized for is the one it runs with. Both
floors on data.storage.size are of the volume's size, three quarters of
which the operator states as the broker's limit, and no pod it runs builds
a code cache, so what a filesystem keeps for itself moves neither
(DataStorage.size gives the figures).



_Appears in:_
- [EngineClass](#engineclass)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `allowedNamespaces` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#labelselector-v1-meta)_ | allowedNamespaces selects, by their labels, the namespaces whose<br />Companies may run with this class, as a Gateway's<br />allowedRoutes.namespaces.selector does; a Company in any other<br />namespace is not accepted (Accepted=False, ClassNotAllowed). Unset, or<br />an empty selector, admits every namespace.<br />Running with a class is a privilege, and any subject that may write a<br />Company may name any class: the class carries the platform's Secrets<br />it references (platform model keys, telemetry headers, env values)<br />into each of its companies' namespaces and engines, its workload<br />identity onto the engine ServiceAccount, and its scheduling onto the<br />platform's nodes. A class with any of those should name the<br />namespaces it is for. To select namespaces by name, match the label<br />kubernetes.io/metadata.name, which the API server sets on every<br />namespace. |  | Optional: \{\} <br /> |
| `engine` _[EngineSettings](#enginesettings)_ | engine is the engine image, and the settings it runs with that have no<br />field of their own. |  | Required: \{\} <br /> |
| `data` _[DataPodSettings](#datapodsettings)_ | data sizes the pods that hold each company's estate. |  | Required: \{\} <br /> |
| `seatPools` _[SeatPoolSettings](#seatpoolsettings)_ | seatPools is whether each company may run seats on stateless pods of<br />its own, and how many. | \{ policy:Forbidden \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `stream` _[StreamSettings](#streamsettings)_ | stream is how each company's event stream runs. | \{ mode:Embedded \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `objects` _[ObjectSettings](#objectsettings)_ | objects is where each company's files are kept. | \{ backend:NATS \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `exposure` _[ExposureSettings](#exposuresettings)_ | exposure is how each company is reached from outside its namespace. | \{ api:map[mode:ClusterInternal] artifacts:map[mode:None] webhooks:map[mode:None] \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `networkPolicy` _[NetworkPolicySettings](#networkpolicysettings)_ | networkPolicy is the NetworkPolicy the operator puts around each<br />company's engine pods. | \{ mode:Isolated \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `boxPods` _[BoxPodsSettings](#boxpodssettings)_ | boxPods has each company's engine start its executor boxes as pods in<br />the Company's own namespace, instead of on the engine pods: the<br />operator grants the engine the box pods there, and an admission<br />policy holds every box pod to the class's shape (ADR-0016, docs/reference/box-pods.md). One Company of a<br />namespace may run box pods. Unset, boxes run in the engine pod. |  | Optional: \{\} <br /> |
| `podTemplate` _[EnginePodTemplate](#enginepodtemplate)_ | podTemplate is what is added to every engine pod. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `serviceAccount` _[EngineServiceAccount](#engineserviceaccount)_ | serviceAccount is what is added to each company's engine<br />ServiceAccount. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `service` _[EngineService](#engineservice)_ | service is what is added to each company's engine Service, which the<br />class's routes send to. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `platformLLMProviders` _[PlatformLLMProvider](#platformllmprovider) array_ | platformLLMProviders are model providers the platform offers to<br />companies that opt in. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `limits` _[EngineLimits](#enginelimits)_ | limits caps what a company may declare. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `telemetry` _[TelemetrySettings](#telemetrysettings)_ | telemetry sends the engine's traces to a collector. Unset exports<br />nothing. |  | Optional: \{\} <br /> |
| `platformMail` _[PlatformMailSettings](#platformmailsettings)_ | platformMail hands each company's platform mail to a relay the<br />platform runs. Unset, the engine is given no relay and the operator<br />mints no key. |  | Optional: \{\} <br /> |
| `retention` _[RetentionSettings](#retentionsettings)_ | retention is who answers for backups. |  | Optional: \{\} <br /> |
| `signIn` _[SignInSettings](#signinsettings)_ | signIn are the limits each company's own sign-in policy is held<br />within. Unset, every company requires a second factor, as Crewlet does<br />by default, and may set its other values anywhere in Crewlet's ranges. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `dictation` _[DictationSettings](#dictationsettings)_ | dictation is how each company's data pod serves voice dictation.<br />Unset, it serves it on Crewlet's defaults. The engine reads it only at<br />start, so a change restarts each company's data pod. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `modules` _[ModuleSettings](#modulesettings)_ | modules is where each company's data pod looks for the integrations on<br />offer. Unset, it reads Crewlet's own list. The engine reads it only at<br />start, so a change restarts each company's data pod. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `operate` _[OperateSettings](#operatesettings)_ | operate grants the operator each company engine's operate routes:<br />Crewlet's Tier A operate block. Unset, the engine serves no operate<br />route. The engine reads it only at start, so a change restarts each<br />company's data pod. |  | Optional: \{\} <br /> |
| `accessToken` _[AccessTokenPolicy](#accesstokenpolicy)_ | accessToken is whether each company's engine gets a token for its<br />consumers beside the operator's own: Publish, the default, mints one<br />and publishes it with the API's address in the Secret the Company's<br />status.apiAccessSecretRef names; None mints and publishes none, so no<br />bearer token but the operator's opens the engine's API, and the<br />company's first person comes from its founder seed (spec.founder).<br />The operator then reads each engine's health, fleet and integrations<br />through the operate routes, so None needs spec.operate. Crewlet's<br />api.auth.tokens. A change restarts each company's data pod. | Publish | Enum: [Publish None] <br />Optional: \{\} <br /> |
| `keyring` _[KeyringSettings](#keyringsettings)_ | keyring is where each company's engine keyring is kept. Unset, or<br />source Secret, it is the Secret <company>-keyring holding the keys,<br />which the operator renders into the engine's crewlet.yaml (Crewlet's<br />secrets.keys). Source Vault keeps each key only as Vault transit<br />ciphertext, which the engine unwraps at start (Crewlet's<br />secrets.vault). The engine reads it only at start, so a change<br />restarts each company's pods. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `backup` _[BackupSettings](#backupsettings)_ | backup has the operator take each company's backups on a schedule<br />through the operate routes, so it needs spec.operate, and hand each one<br />to the shipper it names, which moves it off the engine's node. Each<br />Company reports how old its newest shipped backup is (status.backup,<br />BackupCurrent). Unset, the operator takes none. Setting or removing it<br />restarts each company's data pod in a class with no engineBackup. |  | Optional: \{\} <br /> |
| `engineBackup` _[EngineBackupSettings](#enginebackupsettings)_ | engineBackup is the schedule each company's data pod backs itself up on,<br />onto its own data volume, and the bucket it copies each backup to. Unset,<br />it does so on Crewlet's defaults and copies them nowhere, except in a<br />class whose spec.backup has the operator take the backups: there it takes<br />none of its own, whose copies could leave the operator's next one no room.<br />The engine reads it only at start, so a change restarts each company's<br />data pod. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### EngineClassStatus



EngineClassStatus is what the operator observed about an EngineClass.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClass](#engineclass)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions has Accepted: whether the objects the class names in other<br />namespaces exist, and its engine settings hold no reference, which its<br />schema cannot check. It is False with<br />SecretNotFound when a Secret or key the class references does not<br />exist, GatewayAPINotInstalled when it routes through Gateways on a<br />cluster without the Gateway API, GatewayNotFound when a Gateway a<br />route names with its namespace does not exist, and ReferenceNotAllowed<br />when an engine setting holds a $\{NAME\} reference. Companies of a class<br />that is not accepted still run,<br />and report what the problem does to them on their own conditions. |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the metadata.generation this status describes. |  | Minimum: 1 <br />Optional: \{\} <br /> |


#### EngineConfigEntry



EngineConfigEntry is one top-level key of the company document that
spec.engineConfig passes through, and its value.



_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the key, as Crewlet spells it, such as turn_engine. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9_]*$` <br />Required: \{\} <br /> |
| `value` _[EngineConfigValue](#engineconfigvalue)_ | value is the key's value: an object, a list, a string, a number or a<br />boolean, kept as written. |  | Type:  <br />Required: \{\} <br /> |


#### EngineConfigValue



EngineConfigValue is any JSON value, kept byte for byte as it was written.

_Validation:_
- Type: 

_Appears in:_
- [EngineConfigEntry](#engineconfigentry)
- [EngineSetting](#enginesetting)



#### EngineLimits



EngineLimits caps what a Company of a class may declare. The operator
refuses to apply a company that exceeds a limit and reports it on the
Company. A control plane should refuse such a request before it writes the
Company; this is the cluster's defence in depth.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `maxSeats` _integer_ | maxSeats is the most Seats a Company may have. Unset is unlimited. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `maxMCPServers` _integer_ | maxMCPServers is the most MCPServers a Company may have. Unset is<br />unlimited. |  | Minimum: 0 <br />Optional: \{\} <br /> |


#### EnginePodMetadata



EnginePodMetadata is metadata added to every engine pod.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EnginePodTemplate](#enginepodtemplate)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `labels` _object (keys:string, values:string)_ | labels are added to every engine pod. |  | MaxProperties: 32 <br />Optional: \{\} <br /> |
| `annotations` _object (keys:string, values:string)_ | annotations are added to every engine pod. Those under crewlet.ai/<br />are the operator's own, which it reads back off the pods (whether a<br />data pod opens the leaf listener among them), so a class may not set<br />one. Four are merged rather than copied: a service mesh's port<br />exclusions, Istio's traffic.sidecar.istio.io/excludeInboundPorts and<br />excludeOutboundPorts and Linkerd's config.linkerd.io/skip-inbound-ports<br />and skip-outbound-ports. The operator adds the leaf port, 7422, to the<br />inbound ones on a data pod whose leaf listener is open and to the<br />outbound ones on a seat pod, after the ports given here (for Linkerd's,<br />where none is given here, after those the Company's namespace gives),<br />because Crewlet reads a seat pod's leaf link off its own socket and a<br />sidecar that ends the connection hides what the far end has taken. |  | MaxProperties: 32 <br />Optional: \{\} <br /> |


#### EnginePodSpec



EnginePodSpec is the part of a pod's spec a class may set on engine pods.
It is a closed list rather than a whole PodSpec: the operator owns the
containers, volumes, probes and security context, because the engine's data
safety depends on them.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EnginePodTemplate](#enginepodtemplate)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `nodeSelector` _object (keys:string, values:string)_ | nodeSelector constrains engine pods to nodes with these labels. |  | MaxProperties: 32 <br />Optional: \{\} <br /> |
| `tolerations` _[Toleration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#toleration-v1-core) array_ | tolerations let engine pods run on tainted nodes. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `affinity` _[Affinity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#affinity-v1-core)_ | affinity is the engine pods' scheduling affinity. |  | Optional: \{\} <br /> |
| `topologySpreadConstraints` _[TopologySpreadConstraint](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#topologyspreadconstraint-v1-core) array_ | topologySpreadConstraints spread engine pods across topology domains. |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `runtimeClassName` _string_ | runtimeClassName is the RuntimeClass engine pods run with, for example<br />a sandboxed runtime such as gVisor. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `priorityClassName` _string_ | priorityClassName is the PriorityClass of engine pods. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `env` _[ClassEnvVar](#classenvvar) array_ | env adds environment variables to the engine container of every<br />Company of the class: platform wiring that is the same for all of<br />them, such as the address of the platform's own API. Every value,<br />one from a Secret included, reaches every tenant of the class: code<br />the tenant runs in the engine's pod can read its environment. They are<br />the engine's environment, not that of the processes it starts: a Stdio<br />tool server is handed only the part Crewlet's allowlist names, such as<br />PATH and the TLS and proxy variables, a harness that part and the<br />variables its Crewlet profile passes through, such as<br />AntigravityCLI's GOOGLE_CLOUD_PROJECT, and a seat's executor<br />run that part alone (the allowlist: PATH, the locale, TERM, TZ, the<br />TLS trust and proxy variables), its TZ set to the zone Crewlet reads<br />a limit's reset in (UTC where TZ names no zone it knows). So a<br />variable a tool server reads goes in its MCPServer's env<br />(docs/guides/tool-servers.md), one a harness reads in the engine's<br />pod in its LLMProvider's spec.env, and one a seat's executor run reads<br />in the Seat's spec.sandbox.env. A Company's spec.runtime.env is merged over<br />this env by name. The same names are refused as there: those<br />starting with CREWLET_ or OTEL_, and ANTHROPIC_API_KEY and<br />OPENAI_API_KEY. |  | MaxItems: 32 <br />Optional: \{\} <br /> |


#### EnginePodTemplate



EnginePodTemplate is what a class adds to every engine pod.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `metadata` _[EnginePodMetadata](#enginepodmetadata)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `spec` _[EnginePodSpec](#enginepodspec)_ | spec is merged into every engine pod's spec. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### EngineService



EngineService is what a class adds to the Service <company>-engine the
operator creates in front of each Company's data pods, which the class's
routes send to. It has no Crewlet field: the engine never sees its
Service.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `annotations` _object (keys:string, values:string)_ | annotations are added to the Service, for a load balancer controller<br />that reads a backend's settings from it. On GKE an Ingress takes its<br />health check from cloud.google.com/backend-config, naming a<br />BackendConfig in each company's namespace: point its check at port<br />8080, path /ready, since the public port the webhooks' route sends to<br />answers 404 on every path it does not serve, / included. |  | MaxProperties: 16 <br />Optional: \{\} <br /> |


#### EngineServiceAccount



EngineServiceAccount is what a class adds to the ServiceAccount the operator
creates for each Company's engine pods.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `annotations` _object (keys:string, values:string)_ | annotations are added to the ServiceAccount, for a workload identity<br />that is bound through one: eks.amazonaws.com/role-arn for IRSA,<br />iam.gke.io/gcp-service-account for GKE Workload Identity. That is how<br />the engine reaches an S3 bucket when its Company names no<br />spec.objects.credentialsSecretRef. The same annotations go on every<br />company's ServiceAccount, so the identity is every tenant's: scope it<br />per tenant (a role per company, or a session policy limited to the<br />company's prefix), or give each Company keys of its own instead. |  | MaxProperties: 16 <br />Optional: \{\} <br /> |


#### EngineSetting



EngineSetting is one setting of the engine's crewlet.yaml, and its value.



_Appears in:_
- [EngineSettings](#enginesettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _[EngineSettingName](#enginesettingname)_ | name is the setting's path in crewlet.yaml, as Crewlet spells it. |  | Enum: [api.auth.audit.changes api.auth.audit.sessions api.auth.limits.issuer_second_factor artifacts.limits.artifacts artifacts.limits.company_bytes artifacts.limits.data_bytes artifacts.limits.data_store_bytes artifacts.limits.pending_bytes artifacts.render.browser_url logging.level store.busy_timeout_seconds store.max_open_conns store.objects.nats_max_bytes stream.debug stream.tracker_retention.backup_floor stream.tracker_retention.backup_max_age stream.tracker_retention.min_age stream.tracker_retention.rejoin_window stream.tracker_retention.snapshot_interval] <br />Required: \{\} <br /> |
| `value` _[EngineConfigValue](#engineconfigvalue)_ | value is the setting's value: a string, a number or a boolean, kept as<br />written. |  | Type:  <br />Required: \{\} <br /> |


#### EngineSettingName

_Underlying type:_ _string_

EngineSettingName is the path of a setting that spec.engine.settings may
give: one that is the platform's to choose and that every engine pod of a
company may hold alike. A setting that the operator writes itself, that
another field gives, or that takes a procedure to change on a company that
runs is not among them (ADR-0020).

_Validation:_
- Enum: [api.auth.audit.changes api.auth.audit.sessions api.auth.limits.issuer_second_factor artifacts.limits.artifacts artifacts.limits.company_bytes artifacts.limits.data_bytes artifacts.limits.data_store_bytes artifacts.limits.pending_bytes artifacts.render.browser_url logging.level store.busy_timeout_seconds store.max_open_conns store.objects.nats_max_bytes stream.debug stream.tracker_retention.backup_floor stream.tracker_retention.backup_max_age stream.tracker_retention.min_age stream.tracker_retention.rejoin_window stream.tracker_retention.snapshot_interval]

_Appears in:_
- [EngineSetting](#enginesetting)



#### EngineSettings



EngineSettings is the engine image a class runs, and the settings it runs
with that this API has no field for.



_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `image` _string_ | image is the Crewlet engine image, by tag or by digest, for example<br />registry.example.com/crewlet:v1.2.3. There is no default: the platform<br />decides which build its tenants run. A Company's spec.runtime.version<br />replaces the tag, so an image pinned by digest cannot be combined with<br />allowVersionOverride. |  | MaxLength: 512 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `imagePullPolicy` _[PullPolicy](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#pullpolicy-v1-core)_ | imagePullPolicy is the pull policy of the engine container. Unset<br />takes the Kubernetes default for the image reference. |  | Enum: [Always IfNotPresent Never] <br />Optional: \{\} <br /> |
| `imagePullSecrets` _[LocalObjectReference](#localobjectreference) array_ | imagePullSecrets name Secrets in each Company's namespace that pull<br />the image. They are referenced, not copied: the platform puts them<br />into the tenant namespaces it creates. |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `allowVersionOverride` _boolean_ | allowVersionOverride lets a Company of this class choose its own engine<br />version with spec.runtime.version. Off by default: the platform<br />usually decides which version a class's tenants run. |  | Optional: \{\} <br /> |
| `preflight` _[PreflightMode](#preflightmode)_ | preflight is whether a Company's data pods move to another engine<br />image only once that image has accepted their configuration. Under<br />Required the operator first runs the new image as a Job that runs<br />crewlet validate on the pods' crewlet.yaml and the company document<br />the engine runs, reaching nothing; until it passes the pods keep the<br />image they run and RuntimeReady says why. A newer engine that would<br />refuse the configuration at boot is so stopped before any pod is<br />replaced. A Company's first start has no running image and is not<br />held. Off by default. A change of settings, below, is judged in the same<br />way whatever this says. | Disabled | Enum: [Required Disabled] <br />Optional: \{\} <br /> |
| `settings` _[EngineSetting](#enginesetting) array_ | settings are settings of the engine's own file, crewlet.yaml, that this<br />API has no field for: each by the path Crewlet gives it, such as<br />logging.level, with its value. Every engine pod of the class's companies<br />runs with them, but for those under api., which are the data pods' alone.<br />docs/reference/engine-settings.md lists the names, and says where every<br />other setting of that file is given.<br />The operator does not judge a value; the engine does. When a class's<br />settings change, or a Company comes to a class with others, the engine<br />image first runs as preflight describes, whatever preflight says, and<br />until it has accepted the crewlet.yaml they make, the Company's pods keep<br />what they run and RuntimeReady says why. A Company's first start is not<br />held. The engine reads the file only at start, so a change restarts the<br />pods.<br />A value may not hold a $\{NAME\} reference, which Crewlet would expand from<br />each pod's environment at every start: the class is then not accepted,<br />and its companies' pods are held (ReferenceNotAllowed). |  | MaxItems: 64 <br />Optional: \{\} <br /> |


#### EngineStatus



EngineStatus is what runs a company.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyStatus](#companystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `image` _string_ | image is the engine image the data pods last ran on, recorded once<br />every data pod ran it and was ready. A rollout that has not finished<br />leaves the previous image here. |  | MaxLength: 512 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `version` _string_ | version is the tag of that image, such as v1.2.3; unset for an image<br />pinned by digest alone. The engine migrates its data forward only, so<br />the operator refuses to roll the data pods to an image whose tag is an<br />older semantic version than this one (RuntimeReady=False,<br />DowngradeRefused). The operator also records it on each data volume<br />claim (the annotation crewlet.ai/engine-version), which keeps the floor<br />when this status is lost. A version that never became ready is never<br />recorded, so a rollout that failed can still be taken back. |  | MaxLength: 128 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### EnvVar



EnvVar is an environment variable set on the engine's pods. Unlike
SecretEnvVar it may carry a literal value, because it is not a Crewlet
credential position but platform wiring (a feature flag, an endpoint); a
sensitive value is referenced from a Secret with valueFrom, which Kubernetes
resolves when it starts the container, so the value never appears in the pod
template.



_Appears in:_
- [CompanyRuntime](#companyruntime)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the variable's name. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z_][A-Za-z0-9_]*$` <br />Required: \{\} <br /> |
| `value` _string_ | value is the variable's literal value. An empty string is a valid<br />value, which is why the field is a pointer. |  | MaxLength: 4096 <br />Optional: \{\} <br /> |
| `valueFrom` _[SecretValueSource](#secretvaluesource)_ | valueFrom reads the value from a Secret key in the Company's namespace. |  | Optional: \{\} <br /> |


#### ExposureSettings



ExposureSettings is how a class's companies are reached.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `webhooks` _[WebhookExposure](#webhookexposure)_ | webhooks is how vendors' webhooks reach the engine. | \{ mode:None \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `api` _[APIExposure](#apiexposure)_ | api is how the engine's API is reached. | \{ mode:ClusterInternal \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `artifacts` _[ArtifactExposure](#artifactexposure)_ | artifacts is how browsers reach the artifact origin. | \{ mode:None \} | MinProperties: 1 <br />Optional: \{\} <br /> |
| `trustedProxies` _string array_ | trustedProxies are the address blocks of what forwards requests to<br />the engine: the Gateway's proxies or the Ingress controller of the<br />class's routes, and whatever balances in front of them. Crewlet takes<br />a request's client address from its X-Forwarded-For header only when<br />the request arrives from one of these, and otherwise uses the address<br />it arrives from, which behind a proxy is the proxy's for every<br />caller: the sign-in throttle then counts everyone's attempts at one<br />login together, so a stranger guessing at a person's login holds up<br />that person's own sign-in, and the audit trail names the proxy. Each<br />is a canonical IPv4 or IPv6 CIDR narrower than the whole address<br />space; a single host is a /32 or /128. Unset, no forwarded header is<br />believed. Crewlet's api.trusted_proxies. |  | MaxItems: 16 <br />MinItems: 1 <br />items:MaxLength: 43 <br />Optional: \{\} <br /> |


#### ExternalExposure



ExternalExposure is where the forwarder of a class's webhooks or artifacts
runs, when something outside the operator forwards them (mode External).

_Validation:_
- MinProperties: 1

_Appears in:_
- [ArtifactExposure](#artifactexposure)
- [WebhookExposure](#webhookexposure)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `forwarders` _[NetworkPolicyPeer](#networkpolicypeer) array_ | forwarders are the pods that forward to the engine's port: the public<br />port for webhooks, the artifact port for artifacts. They are a<br />tunnel's, a relay's or a router's pods in the cluster. They are<br />required under networkPolicy Isolated, which admits them to that port<br />and to nothing else of the engine, and refused under any other mode,<br />which has no policy to admit them to. A forwarder outside the pod network (a<br />load balancer of your own that sends traffic from the nodes or from<br />outside the cluster) cannot be admitted by namespace: isolate those<br />engines with your CNI's own policy and networkPolicy.mode None. |  | MaxItems: 16 <br />MinItems: 1 <br />Optional: \{\} <br /> |


#### FounderSeed



FounderSeed is a company's first person, seeded as an invitation to admin on
a Human seat (Crewlet's api.auth.founder). The invitation's address, its
link's id and the link's secret are in a Secret; only the secret's SHA-256
reaches the engine. Delivering the link,
<dashboardBaseURL>/dashboard#/invite/<invitationID>.<secret>, is the
provisioner's.



_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `seat` _string_ | seat is the handle of the Human seat the first person holds. The engine<br />issues the invitation once the company it runs declares the seat.<br />Crewlet's api.auth.founder.seat. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-z0-9][a-z0-9-]*$` <br />Required: \{\} <br /> |
| `invitationSecretRef` _[SecretReference](#secretreference)_ | invitationSecretRef names the Secret, in the Company's namespace, that<br />holds the invitation: the first person's email address under email<br />(FounderEmailKey), the link's id, a lowercase UUIDv7 minted when the<br />seed is set, under invitationID (FounderInvitationIDKey), and the<br />link's secret, 32 random bytes in unpadded base64url, under secret<br />(FounderSecretKey). Crewlet's api.auth.founder email, invitation_id and<br />invitation_sha256. |  | Required: \{\} <br /> |


#### GatewayExposure



GatewayExposure attaches a company's routes to Gateways.



_Appears in:_
- [APIExposure](#apiexposure)
- [ArtifactExposure](#artifactexposure)
- [WebhookExposure](#webhookexposure)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `parentRefs` _[GatewayParentReference](#gatewayparentreference) array_ | parentRefs are the Gateways the HTTPRoute attaches to. |  | MaxItems: 8 <br />MinItems: 1 <br />Required: \{\} <br /> |
| `proxyNamespaces` _string array_ | proxyNamespaces are the namespaces the pods that carry the Gateways'<br />traffic run in. Under networkPolicy Isolated they are admitted to the<br />one port of the engine the route reaches: the public listener for the<br />webhooks' route, the API port for the API's, the artifact listener for<br />the artifacts'. Unset is the namespaces<br />of parentRefs, which is right for<br />implementations that run a proxy beside each Gateway (Istio, for<br />example); implementations with a shared data plane run it elsewhere<br />(Envoy Gateway in envoy-gateway-system, for example) and need it named<br />here. |  | MaxItems: 8 <br />MinItems: 1 <br />items:MaxLength: 63 <br />items:MinLength: 1 <br />items:Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br />Optional: \{\} <br /> |


#### GatewayParentReference



GatewayParentReference names a Gateway API Gateway (or one listener of it)
that the operator attaches a company's HTTPRoute to.



_Appears in:_
- [GatewayExposure](#gatewayexposure)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `namespace` _string_ | namespace is the Gateway's namespace. Unset is the Company's own<br />namespace. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `name` _string_ | name is the Gateway's name. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `sectionName` _string_ | sectionName is the name of one listener of the Gateway. Unset attaches<br />to every listener that accepts the route. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### GaugesStatus



GaugesStatus is one answer of the engine's GET /operate/v1/gauges: counts
only, naming no turn, seat or person.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyStatus](#companystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `observedAt` _[MicroTime](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#microtime-v1-meta)_ | observedAt is when the engine answered the gauges here, on the<br />answering node's clock, to the microsecond: the engine's observed_at.<br />An answer with the same gauges is not written again, so while<br />GaugesReported is True the engine has answered these gauges at every<br />read since. |  | Required: \{\} <br /> |
| `runningTurns` _integer_ | runningTurns is the agent turns running now, on every node, not those<br />waiting on a person: the engine's running_turns. |  | Minimum: 0 <br />Required: \{\} <br /> |
| `agentSeats` _integer_ | agentSeats is the agent seats the active revision declares, 0 before<br />the first: the engine's agent_seats. |  | Minimum: 0 <br />Required: \{\} <br /> |
| `people` _integer_ | people is every person in the company's directory but a retired one:<br />the engine's people. |  | Minimum: 0 <br />Required: \{\} <br /> |


#### GitHubApp



GitHubApp is the GitHub App a seat acts as. An app carries exactly one bot
identity, so every agent seat that works on GitHub has its own.



_Appears in:_
- [GitHubSeatIntegration](#githubseatintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _integer_ | id is the app's numeric id. Crewlet's `app_id`. |  | Minimum: 1 <br />Required: \{\} <br /> |
| `slug` _string_ | slug is the app's slug; the bot's login, and so how the seat is<br />mentioned, derives from it. Crewlet's `app_slug`. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[a-z0-9][a-z0-9-]*$` <br />Required: \{\} <br /> |
| `installationID` _integer_ | installationID is the app's installation on the organization. Unset<br />while the app is created but not yet installed. Crewlet's<br />`installation_id`. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `credentialsSecretRef` _[SecretReference](#secretreference)_ | credentialsSecretRef is a Secret holding the app's credentials under<br />the keys privateKey (the app's PEM key) and webhookSecret (which<br />verifies the app's own webhook deliveries). Crewlet's `private_key`<br />and `webhook_secret`, both credential positions. The Secret is the<br />seat's alone: Crewlet refuses one another seat or an Integration names<br />too. |  | Required: \{\} <br /> |


#### GitHubIntegration



GitHubIntegration turns GitHub on for a company: webhooks from github.com or
a GitHub Enterprise Server wake the seats they concern. It maps onto
Crewlet's integrations.github. Each agent seat's own GitHub App is in its
Seat's spec.integrations.github; the GitHub tools are an MCPServer.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `url` _string_ | url is the base URL of a GitHub Enterprise Server, such as<br />https://github.example.com. Unset is github.com. Crewlet's `url`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `webhookSecretRef` _[SecretKeyReference](#secretkeyreference)_ | webhookSecretRef is the Secret key holding the secret that verifies<br />webhooks delivered to the company-wide route. Crewlet's<br />`webhook_secret`, a credential position. |  | Required: \{\} <br /> |
| `tokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | tokenSecretRef is the Secret key holding an organization token with<br />the admin:org_hook scope, which the engine registers the company's<br />webhooks with. Unset registers none. Crewlet's `token`, a credential<br />position. |  | Optional: \{\} <br /> |
| `provisioning` _[GitHubProvisioning](#githubprovisioning)_ | provisioning is where the webhooks are registered. It requires<br />tokenSecretRef, without which the engine registers nothing. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### GitHubPermission

_Underlying type:_ _string_

GitHubPermission is how much of one GitHub App permission a seat holds. It
maps onto the level GitHub's API takes for it (Read is `read`, Write is
`write`), and the dashboard shows it under GitHub's names, Read-only and
Read and write. A permission left unset is GitHub's No access.

_Validation:_
- Enum: [Read Write]

_Appears in:_
- [GitHubPermissions](#githubpermissions)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Write` |  |


#### GitHubPermissions



GitHubPermissions are the GitHub App permissions a seat holds, one field per
permission GitHub defines for an app, each under GitHub's own key. They map
onto Crewlet's role integrations.github.permissions. A permission left unset
is No access; Metadata, which GitHub grants every app read-only, is not
listed. The engine registers the seat's app with these permissions and
narrows each installation token to them, so lowering one applies to the next
token, and raising one past what the app was registered with waits for an
owner of the organization to accept the app's new permissions.

_Validation:_
- MinProperties: 1

_Appears in:_
- [GitHubSeatIntegration](#githubseatintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `contents` _[GitHubPermission](#githubpermission)_ | contents is the repository's code, branches and releases. Crewlet's<br />`contents`. |  | Enum: [Read Write] <br />Optional: \{\} <br /> |
| `issues` _[GitHubPermission](#githubpermission)_ | issues is the repository's issues and their comments. Crewlet's<br />`issues`. |  | Enum: [Read Write] <br />Optional: \{\} <br /> |
| `pullRequests` _[GitHubPermission](#githubpermission)_ | pullRequests is the repository's pull requests, their reviews and<br />comments. Crewlet's `pull_requests`. |  | Enum: [Read Write] <br />Optional: \{\} <br /> |
| `checks` _[GitHubPermission](#githubpermission)_ | checks is the check runs and suites on the repository's commits.<br />Crewlet's `checks`. |  | Enum: [Read Write] <br />Optional: \{\} <br /> |
| `actions` _[GitHubPermission](#githubpermission)_ | actions is the repository's workflow runs and artifacts. Crewlet's<br />`actions`. |  | Enum: [Read Write] <br />Optional: \{\} <br /> |
| `deployments` _[GitHubPermission](#githubpermission)_ | deployments is the repository's deployments and their statuses.<br />Crewlet's `deployments`. |  | Enum: [Read Write] <br />Optional: \{\} <br /> |
| `workflows` _[GitHubPermission](#githubpermission)_ | workflows lets the seat push a commit that changes a file under<br />.github/workflows, which GitHub refuses otherwise. GitHub offers it as<br />Read and write alone, and a push needs contents Write too. The same<br />grant lets<br />the seat's branches run a workflow it rewrote with the secrets the<br />repository hands its runs, so pair it with branch protection and<br />environment-scoped secrets. Crewlet's `workflows`. |  | Enum: [Read Write] <br />Optional: \{\} <br /> |


#### GitHubProvisioning



GitHubProvisioning is where the engine registers the company's webhooks at
GitHub. It maps onto Crewlet's integrations.github.provisioning. The engine
registers them with the organization token (tokenSecretRef); without one it
registers nothing and each seat's own app delivers its own webhooks.

_Validation:_
- MinProperties: 1

_Appears in:_
- [GitHubIntegration](#githubintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `org` _string_ | org is the GitHub organization holding the repositories. Crewlet's<br />`org`. |  | MaxLength: 39 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9-]+$` <br />Optional: \{\} <br /> |
| `repos` _string array_ | repos are repositories, as owner/name, to register a webhook on one by<br />one. Crewlet's `repos`. |  | MaxItems: 128 <br />items:MaxLength: 201 <br />items:Pattern: `^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$` <br />Optional: \{\} <br /> |
| `orgWebhook` _[ContainerWebhookMode](#containerwebhookmode)_ | orgWebhook is whether one organization hook replaces the<br />per-repository ones. Unset is Auto. Crewlet's `org_webhook`. |  | Enum: [Auto Require Never] <br />Optional: \{\} <br /> |


#### GitHubSeatIntegration



GitHubSeatIntegration is a seat's identity and access on GitHub. It maps
onto Crewlet's role integrations.github and needs the company's GitHub
Integration.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat is on GitHub. False keeps the block, and<br />the engine suspends the app's installation rather than uninstalling<br />it, so turning it back on needs no person. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `permissions` _[GitHubPermissions](#githubpermissions)_ | permissions are the GitHub App permissions the seat holds. Unset is<br />No access on every permission but Metadata. Crewlet's `permissions`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `repos` _string array_ | repos are the repositories the seat's tokens are narrowed to, as<br />owner/name. Unset is every repository the app's installation covers,<br />which is the organization's choice at GitHub. Where the Integration<br />lists provisioning repos, each must be one of them: Crewlet refuses<br />another, which the engine's dry run reports as Invalid on the Seat.<br />Crewlet's `repos`. |  | MaxItems: 64 <br />items:MaxLength: 201 <br />items:Pattern: `^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$` <br />Optional: \{\} <br /> |
| `app` _[GitHubApp](#githubapp)_ | app is the GitHub App the seat acts as. |  | Optional: \{\} <br /> |


#### GitHubSeatStatus



GitHubSeatStatus is the GitHub side of a seat, as the operator computed it.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatIntegrationsStatus](#seatintegrationsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `webhookURL` _string_ | webhookURL is the URL the seat's GitHub App must deliver webhooks to,<br /><publicBaseURL>/webhooks/github/<handle>. Like the Slack requestURL it<br />is set whenever the Company has a GitHub Integration and a public base<br />URL, before the seat's app exists, and it never changes for a seat. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### GitLabAccessLevel

_Underlying type:_ _string_

GitLabAccessLevel is a GitLab role, the level of a seat's membership in the
group and its projects, under GitLab's own name. It maps onto Crewlet's
access_level, the integer GitLab's Members API takes (Guest is 10, Planner
15, Reporter 20, Developer 30, Maintainer 40, Owner 50). Security Manager,
a beta GitLab leaves off by default, and Minimal Access, which grants an
agent nothing, are not offered. The token the engine mints follows the
role: below Developer it can read the API and the repositories but not
push.

_Validation:_
- Enum: [Guest Planner Reporter Developer Maintainer Owner]

_Appears in:_
- [GitLabSeatIntegration](#gitlabseatintegration)

| Field | Description |
| --- | --- |
| `Guest` |  |
| `Planner` |  |
| `Reporter` |  |
| `Developer` |  |
| `Maintainer` |  |
| `Owner` |  |


#### GitLabAccountOwner

_Underlying type:_ _string_

GitLabAccountOwner is where the engine creates the seats' GitLab service
accounts. It maps onto Crewlet's provisioning mode (Group is `group`,
Instance is `instance`).

_Validation:_
- Enum: [Group Instance]

_Appears in:_
- [GitLabEngineProvisioning](#gitlabengineprovisioning)

| Field | Description |
| --- | --- |
| `Group` | GitLabAccountOwnerGroup creates them under the group, which is all<br />GitLab.com offers.<br /> |
| `Instance` | GitLabAccountOwnerInstance creates them on a self-managed instance<br />itself, with an instance administrator's token.<br /> |


#### GitLabEngineProvisioning



GitLabEngineProvisioning is how the engine provisions the seats' GitLab
accounts under provisioning Engine. It maps onto Crewlet's
integrations.gitlab.provisioning: for each agent Seat whose
spec.integrations.gitlab is enabled, the engine creates a service account,
makes it a member of the group, or of the seat's projects, at the seat's
role, mints its token into an entry of its secret store it names for the
seat, and registers the webhook. Each seat's role and projects are on its
Seat.



_Appears in:_
- [GitLabIntegration](#gitlabintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `group` _string_ | group is the top-level group, by its path, the service accounts join<br />and the webhook is registered on. Crewlet's `group`. |  | MaxLength: 255 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9_.][A-Za-z0-9_./-]*$` <br />Required: \{\} <br /> |
| `adminTokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | adminTokenSecretRef is the Secret key holding a personal access token<br />with the api scope of an Owner of the group (of an instance<br />administrator, for accountOwner Instance), which creates and removes<br />the service accounts. Crewlet's `admin_token`, a credential position. |  | Required: \{\} <br /> |
| `accountOwner` _[GitLabAccountOwner](#gitlabaccountowner)_ | accountOwner is where the service accounts are created. Unset is<br />Group. Crewlet's `mode`. |  | Enum: [Group Instance] <br />Optional: \{\} <br /> |
| `usernamePrefix` _string_ | usernamePrefix is put before each seat's handle to form its account's<br />username, for a group shared with people. Crewlet's<br />`username_prefix`. |  | MaxLength: 32 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9_.-]+$` <br />Optional: \{\} <br /> |
| `projects` _string array_ | projects are the projects, by path, a seat's spec.integrations.gitlab<br />projects may name, and the ones the webhook is registered on one by<br />one when no group hook is. Crewlet's `projects`. |  | MaxItems: 128 <br />items:MaxLength: 255 <br />items:MinLength: 1 <br />items:Pattern: `^[A-Za-z0-9_.][A-Za-z0-9_./-]*$` <br />Optional: \{\} <br /> |
| `groupWebhook` _[ContainerWebhookMode](#containerwebhookmode)_ | groupWebhook is whether one group hook replaces the per-project ones.<br />Unset is Auto. Crewlet's `group_webhook`. |  | Enum: [Auto Require Never] <br />Optional: \{\} <br /> |


#### GitLabIntegration



GitLabIntegration turns GitLab on for a company: webhooks from a GitLab
instance wake the seats they concern. It maps onto Crewlet's
integrations.gitlab. Each seat's GitLab account and access are in its
Seat's spec.integrations.gitlab.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `url` _string_ | url is the instance's base URL, such as https://gitlab.com. Crewlet's<br />`url`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `signingSecretRef` _[SecretKeyReference](#secretkeyreference)_ | signingSecretRef is the Secret key holding the signing token every<br />webhook delivery is verified against: whsec_ followed by the standard<br />base64 of 32 bytes, the only form GitLab signs with (its "Generate<br />signing token" button makes one). Crewlet's `signing_secret`, a<br />credential position. |  | Required: \{\} <br /> |
| `tokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | tokenSecretRef is the Secret key holding a personal access token with<br />the read_api scope, which the engine reads an issue's or merge<br />request's participants with, so that everyone in a thread hears its<br />activity. Unset routes to the people a delivery names only. Crewlet's<br />`token`, a credential position. |  | Optional: \{\} <br /> |
| `webhookName` _string_ | webhookName is the name of the hooks the engine registers, which is<br />how it tells its own from others on the instance: two deployments<br />watching one instance need two names. Unset is crewlet. Crewlet's<br />`webhook_name`. |  | MaxLength: 255 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `engineProvisioning` _[GitLabEngineProvisioning](#gitlabengineprovisioning)_ | engineProvisioning is how the engine creates the seats' accounts.<br />Required with provisioning Engine, and not allowed with External. |  | Optional: \{\} <br /> |


#### GitLabSeatIntegration



GitLabSeatIntegration is a seat's account and access on GitLab. It maps onto
Crewlet's role integrations.gitlab and needs the company's GitLab
Integration. Under its provisioning Engine the engine creates the seat's
service account, gives it the role in the projects, and mints its token.
Under External the account is made outside the engine, which changes
nothing at GitLab: enabled then turns the seat's own GitLab tools on and
off, and the engine reports the seat's access as managed outside Crewlet.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat is on GitLab. False keeps the account,<br />which the engine blocks and whose tokens it revokes, so its history<br />keeps its author and turning it back on needs no person. Crewlet's<br />`enabled`. |  | Required: \{\} <br /> |
| `accessLevel` _[GitLabAccessLevel](#gitlabaccesslevel)_ | accessLevel is the seat's GitLab role. One of it and memberRoleID is<br />required while the seat is on. Crewlet's `access_level`. |  | Enum: [Guest Planner Reporter Developer Maintainer Owner] <br />Optional: \{\} <br /> |
| `memberRoleID` _integer_ | memberRoleID is a custom role of the group, by its id, in place of<br />accessLevel: GitLab Ultimate only. The engine checks it against the<br />group's roles on every pass, and reports one that no longer exists<br />rather than falling back to another. Crewlet's `member_role_id`. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `projects` _string array_ | projects are the projects, by path, the seat is a member of. Unset is<br />the whole group. Where the Integration lists engineProvisioning<br />projects, each must be one of them, so a seat cannot widen the<br />company's reach: Crewlet refuses another, which the engine's dry run<br />reports as Invalid on the Seat. Crewlet's `projects`. |  | MaxItems: 128 <br />items:MaxLength: 255 <br />items:MinLength: 1 <br />items:Pattern: `^[A-Za-z0-9_.][A-Za-z0-9_./-]*$` <br />Optional: \{\} <br /> |


#### GoogleAdsCustomer



GoogleAdsCustomer is one Google Ads account agents may be given. It maps
onto one entry of Crewlet's integrations.google_ads.customers.



_Appears in:_
- [GoogleAdsIntegration](#googleadsintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _string_ | id is the account's 10-digit customer ID, without hyphens, such as<br />1234567890 for 123-456-7890. Crewlet's `id`. |  | MaxLength: 10 <br />MinLength: 10 <br />Pattern: `^[0-9]\{10\}$` <br />Required: \{\} <br /> |
| `manager` _string_ | manager is the 10-digit customer ID of the manager account the<br />identity is added to, where it reaches this account through a<br />manager; the engine sends it as login-customer-id. Unset is an<br />account the identity is added to directly. Crewlet's `manager`. |  | MaxLength: 10 <br />MinLength: 10 <br />Pattern: `^[0-9]\{10\}$` <br />Optional: \{\} <br /> |


#### GoogleAdsIntegration



GoogleAdsIntegration lets agent seats read and manage the company's Google
Ads accounts through the engine's tools, each as its own Google growth
identity, which the engine makes through the company's Google Cloud
Integration and a person adds to each account at the access level the seat
may act with. It maps onto Crewlet's integrations.google_ads, which needs
integrations.google_cloud: without the company's Google Cloud Integration
the engine's dry run refuses it, Invalid on this Integration. It holds no
credential, the engine creates nothing at Google Ads, and Google Ads
delivers nothing to the engine, so the Integration's provisioning is
External and it has no webhook. An empty block is a setting of its own:
every account an agent's identity is added to directly.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `customers` _[GoogleAdsCustomer](#googleadscustomer) array_ | customers are the Google Ads accounts agents may be given, each once,<br />with the manager account it is reached through. Unset is every<br />account an agent's identity is added to directly. Crewlet's<br />`customers`. |  | MaxItems: 200 <br />Optional: \{\} <br /> |
| `approverRefs` _[LocalObjectReference](#localobjectreference) array_ | approverRefs name the Human Seats, in this namespace, an agent's held<br />acts, the ones an administrator must approve, are routed to first. Only<br />an administrator answers one, at a fresh sign-in; unset asks every<br />administrator. Crewlet's `approvers`, which names a seat by its handle. |  | MaxItems: 64 <br />Optional: \{\} <br /> |
| `spend` _[GrowthSpend](#growthspend)_ | spend caps each account's daily capacity, in its own currency. An<br />account without both caps refuses every spend call. Crewlet's<br />`spend`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### GoogleAdsLevel

_Underlying type:_ _string_

GoogleAdsLevel is what a seat may do in each of its Google Ads accounts,
least access first. It maps onto Crewlet's level (Read `read`, Operate
`operate`, Administer `administer`). Read runs reports and planning and
reads every setting, changing nothing; Operate adds pausing, lowering
budgets and bids, negatives and other changes that spend nothing more;
Administer adds asking an administrator to approve each change that spends,
publishes ad text, removes, or touches users, links and billing, every
spend held to the account's caps. Raising a seat to Operate or Administer
needs a fresh sign-in on the dashboard. The access level a person gives the
seat's identity in each account is Google's own ceiling beside it.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [GoogleAdsSeatIntegration](#googleadsseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### GoogleAdsSeatIntegration



GoogleAdsSeatIntegration is a seat's access to the company's Google Ads
accounts. It maps onto Crewlet's role integrations.google_ads and needs the
company's Google Ads Integration. The seat signs in as its own Google growth
identity, which the engine makes through the company's Google Cloud
Integration and a person adds to each account; the engine mints its tokens
inside itself at use and holds every call to the seat's level and accounts,
so no Seat names a Google Ads credential.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat may reach Google Ads. False turns its<br />Google growth identity off once no other Google growth product is on<br />for it. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[GoogleAdsLevel](#googleadslevel)_ | level is what the seat may do in each of its accounts. Unset is Read.<br />Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |
| `customers` _string array_ | customers are the 10-digit customer IDs, without hyphens, of the<br />accounts the seat may reach, each within the Google Ads Integration's<br />customers where it lists them: Crewlet refuses another, which the<br />engine's dry run reports as Invalid on the Seat. Required while the<br />seat is on. Crewlet's `customers`. |  | MaxItems: 200 <br />items:MaxLength: 10 <br />items:MinLength: 10 <br />items:Pattern: `^[0-9]\{10\}$` <br />Optional: \{\} <br /> |


#### GoogleAnalyticsIntegration



GoogleAnalyticsIntegration lets agent seats read and manage the company's
Google Analytics 4 properties through the engine's tools, each as its own
Google growth identity, which the engine makes through the company's Google
Cloud Integration and a person adds to each property at the role the seat
may act with. It maps onto Crewlet's integrations.google_analytics, which
needs integrations.google_cloud: without the company's Google Cloud
Integration the engine's dry run refuses it, Invalid on this Integration.
Its one credential is the optional OAuth client's secret, which an
Administrator signs in as so the engine adds each agent's identity itself.
The engine creates nothing else at Google Analytics, and Google Analytics
delivers nothing to the engine, so the Integration's provisioning is
External and it has no webhook. An empty block is a setting of its own:
every property an agent's identity is added to.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `properties` _string array_ | properties are the numeric Google Analytics property IDs agents may be<br />given, such as 123456789 from properties/123456789, each once. Unset<br />is every property an agent's identity is added to. Crewlet's<br />`properties`. |  | MaxItems: 200 <br />items:MaxLength: 20 <br />items:MinLength: 1 <br />items:Pattern: `^[0-9]+$` <br />Optional: \{\} <br /> |
| `oauth` _[GoogleOAuthClient](#googleoauthclient)_ | oauth is the company's own Google OAuth client, a Web application in a<br />Google Cloud project it controls, which a Google Analytics<br />Administrator signs in as on the engine's dashboard, so the engine adds<br />each agent's identity to its properties itself. The sign-in signs no<br />agent's call. Unset, the sign-in is made as the Google Cloud<br />Integration's signInClient; with neither, a person adds each identity<br />by hand. The Google Play Integration may name the same client.<br />Crewlet's `oauth`. |  | Optional: \{\} <br /> |
| `approverRefs` _[LocalObjectReference](#localobjectreference) array_ | approverRefs name the Human Seats, in this namespace, an agent's held<br />acts, the ones an administrator must approve, are routed to first. Only<br />an administrator answers one, at a fresh sign-in; unset asks every<br />administrator. Crewlet's `approvers`, which names a seat by its handle. |  | MaxItems: 64 <br />Optional: \{\} <br /> |


#### GoogleAnalyticsLevel

_Underlying type:_ _string_

GoogleAnalyticsLevel is what a seat may do in each of its Google Analytics
properties, least access first. It maps onto Crewlet's level (Read `read`,
Operate `operate`, Administer `administer`). Read runs every report and
reads every setting, changing nothing; Operate adds reversible changes made
at once and recorded, such as key events, custom definitions, audiences and
settings; Administer adds asking an administrator to approve each account,
access, link, key or irreversible change. Raising a seat to Operate or
Administer needs a fresh sign-in on the dashboard. The role a person gives
the seat's identity in each property is Google's own ceiling beside it.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [GoogleAnalyticsSeatIntegration](#googleanalyticsseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### GoogleAnalyticsRole

_Underlying type:_ _string_

GoogleAnalyticsRole is the Google Analytics role a seat at Operate runs as,
narrower than Operate's own. It maps onto Crewlet's role (Marketer
`marketer`). Marketer holds the seat's changes to Marketer's: audiences,
key events, attribution settings and event create rules, each made at once
and recorded; the engine refuses any other change before Google is asked.

_Validation:_
- Enum: [Marketer]

_Appears in:_
- [GoogleAnalyticsSeatIntegration](#googleanalyticsseatintegration)

| Field | Description |
| --- | --- |
| `Marketer` |  |


#### GoogleAnalyticsSeatIntegration



GoogleAnalyticsSeatIntegration is a seat's access to the company's Google
Analytics 4 properties. It maps onto Crewlet's role
integrations.google_analytics and needs the company's Google Analytics
Integration. The seat signs in as its own Google growth identity, which the
engine makes through the company's Google Cloud Integration and a person
adds to each property; the engine mints its tokens inside itself at use and
holds every call to the seat's level and properties, so no Seat names a
Google Analytics credential.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat may reach Google Analytics. False turns its<br />Google growth identity off once no other Google growth product is on<br />for it. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[GoogleAnalyticsLevel](#googleanalyticslevel)_ | level is what the seat may do in each of its properties. Unset is Read.<br />Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |
| `role` _[GoogleAnalyticsRole](#googleanalyticsrole)_ | role runs a seat at level Operate as Google Analytics' Marketer, with<br />Marketer's changes alone, and is set with level Operate only. Unset,<br />Operate makes every reversible change, as Editor. The identity needs<br />Marketer in each property, which a person adds: Google Analytics' API<br />can neither grant Marketer nor list it, so the engine reports the<br />seat's role as not checked. Crewlet's `role`. |  | Enum: [Marketer] <br />Optional: \{\} <br /> |
| `properties` _string array_ | properties are the numeric Google Analytics property IDs the seat may<br />reach, such as 123456789, each within the Google Analytics<br />Integration's properties where it lists them: Crewlet refuses another,<br />which the engine's dry run reports as Invalid on the Seat. Required<br />while the seat is on. Crewlet's `properties`. |  | MaxItems: 200 <br />items:MaxLength: 20 <br />items:MinLength: 1 <br />items:Pattern: `^[0-9]+$` <br />Optional: \{\} <br /> |


#### GoogleCloudIntegration



GoogleCloudIntegration connects a company's Google Cloud, in which the
engine makes one service account for each agent Seat whose
spec.integrations.googleCloud is enabled, in the identity project, and
grants it that seat's level on the projects the Seat names. The engine acts
as the provisioner through Workload Identity Federation, signing with a key
of its own whose public half the provider holds, so no service account key
is ever made, and it issues each agent's access token at use, for an hour,
sealing none. It maps onto Crewlet's integrations.google_cloud, so the
Integration's provisioning is Engine. Google Cloud delivers nothing to the
engine: the Integration has no webhook.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `identityProject` _string_ | identityProject is the ID of the project kept for Crewlet's own service<br />accounts: the provisioner, crewlet-provisioner@<identityProject>.iam.gserviceaccount.com,<br />and every agent's account are made there. Crewlet's<br />`provisioning.identity_project`. |  | MaxLength: 30 <br />MinLength: 6 <br />Pattern: `^[a-z][a-z0-9-]\{4,28\}[a-z0-9]$` <br />Required: \{\} <br /> |
| `provider` _string_ | provider is the full resource name of the Workload Identity Federation<br />provider holding the public half of the federation key,<br />projects/<number>/locations/global/workloadIdentityPools/<pool>/providers/<provider>.<br />It is also the audience of every token the engine signs. Unset until<br />the provider exists: the engine then makes no agent's account and<br />reports the step that creates it. Crewlet's `provisioning.provider`. |  | MaxLength: 144 <br />MinLength: 69 <br />Pattern: `^projects/[0-9]\{1,20\}/locations/global/workloadIdentityPools/[a-z0-9-]\{4,32\}/providers/[a-z0-9-]\{4,32\}$` <br />Optional: \{\} <br /> |
| `atlasRead` _boolean_ | atlasRead lets the atlas search what each project the provisioner<br />reads runs (instances, databases, Cloud Run services, functions,<br />buckets and topics), by name and type, as the service account<br />crewlet-atlas in the identity project, which holds one permission.<br />Unset is false. Turning it on changes the Cloud Shell block the<br />engine's card shows: run it again. No agent depends on it. Crewlet's<br />`provisioning.atlas_read`. |  | Optional: \{\} <br /> |
| `federationKeySecretRef` _[SecretKeyReference](#secretkeyreference)_ | federationKeySecretRef is the Secret key holding the engine's<br />federation key: an ES256 private key, one PKCS#8 PEM block holding a<br />P-256 key, whose public half the provider holds. It signs nothing but<br />a ten-minute token for the provider, and through it the engine acts as<br />the provisioner, which can make service accounts in the identity<br />project and grant the agents' levels. Crewlet's<br />`provisioning.federation_key`, a credential position. |  | Required: \{\} <br /> |
| `signInClient` _[GoogleOAuthClient](#googleoauthclient)_ | signInClient is the company's own Google OAuth client, a Web<br />application in a Google Cloud project it controls, that every Google<br />sign-in is made as: the AdMob and AdSense Integrations' sign-ins, and<br />the admin sign-ins of the Google Analytics and Google Play<br />Integrations. A product's own oauth overrides it for that product.<br />Unset, each product signs in as its own oauth alone. Crewlet's<br />`sign_in_client`. |  | Optional: \{\} <br /> |


#### GoogleCloudLevel

_Underlying type:_ _string_

GoogleCloudLevel is what a seat's Google Cloud service account is granted on
each of its projects, least access first. It maps onto Crewlet's level
(Viewer `viewer`, Operator `operator`, Administer `administer`). Viewer
reads the project, Compute, GKE, Cloud Run, Cloud SQL, DNS, buckets, metrics
and logs, and calls Google's MCP tools; Operator adds restarting and scaling
VMs, pods and Cloud SQL, running Cloud Run jobs, editing alerting and reading
and writing Cloud Storage objects; Administer adds managing VMs, networks,
firewalls, clusters, Cloud SQL, DNS and buckets, which can leave access
behind in them, and granting it needs a fresh sign-in on the dashboard.

_Validation:_
- Enum: [Viewer Operator Administer]

_Appears in:_
- [GoogleCloudSeatIntegration](#googlecloudseatintegration)

| Field | Description |
| --- | --- |
| `Viewer` |  |
| `Operator` |  |
| `Administer` |  |


#### GoogleCloudSeatIntegration



GoogleCloudSeatIntegration is a seat's own service account on Google Cloud.
It maps onto Crewlet's role integrations.google_cloud and needs the
company's Google Cloud Integration, under which the engine makes the
account in the identity project, grants it the seat's level on each of
its projects, and issues its access token at use, for an hour, which it
hands to the seat's Google Cloud tool servers and writes into the seat's box
for the Google Cloud CLI itself.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat has its own Google Cloud service account.<br />False disables the account and removes its roles from every project;<br />the account and its audit history stay, and true again enables it and<br />grants its roles again. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[GoogleCloudLevel](#googlecloudlevel)_ | level is what the account is granted on each of its projects. Unset is<br />Viewer. Crewlet's `level`. |  | Enum: [Viewer Operator Administer] <br />Optional: \{\} <br /> |
| `projects` _string array_ | projects are the Google Cloud project IDs the seat's level is granted<br />on, each one prepared for Crewlet, the first also the Google Cloud<br />CLI's default project in the seat's box. Required while the seat is on:<br />an empty list is no project, never every project. Crewlet's<br />`projects`. |  | MaxItems: 128 <br />items:MaxLength: 284 <br />items:MinLength: 6 <br />items:Pattern: `^([a-z0-9][a-z0-9.-]*[a-z0-9]:)?[a-z][a-z0-9-]\{4,28\}[a-z0-9]$` <br />Optional: \{\} <br /> |


#### GoogleOAuthClient



GoogleOAuthClient is a company's own Google OAuth client, from a Google
Cloud project it controls, that a product signing in with a person's Google
consent signs in as: AdMob's and AdSense's for every call, Google Play's and
Google Analytics' for an admin adding agents' identities. It maps onto
Crewlet's oauth, and the Google Cloud Integration's signInClient onto its
sign_in_client.



_Appears in:_
- [AdMobIntegration](#admobintegration)
- [AdSenseIntegration](#adsenseintegration)
- [GoogleAnalyticsIntegration](#googleanalyticsintegration)
- [GoogleCloudIntegration](#googlecloudintegration)
- [GooglePlayIntegration](#googleplayintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `clientID` _string_ | clientID is the OAuth client's ID,<br /><project number>-<id>.apps.googleusercontent.com. Changing it ends the<br />company's sign-in: Google renews one only for the client it was made<br />as, so a person signs in again. Crewlet's `client_id`. |  | MaxLength: 255 <br />MinLength: 30 <br />Pattern: `^[0-9]+-[a-z0-9]+\.apps\.googleusercontent\.com$` <br />Required: \{\} <br /> |
| `clientSecretRef` _[SecretKeyReference](#secretkeyreference)_ | clientSecretRef is the Secret key holding the OAuth client's secret, as<br />Google shows it beside the client. AdMob, AdSense, Google Play, Google<br />Analytics and the Google Cloud Integration's signInClient may sign in as<br />one client and name the same Secret key; no other field of the company<br />may reference it: the engine's dry run refuses one. Crewlet's<br />`client_secret`, a credential position. |  | Required: \{\} <br /> |


#### GooglePlayIntegration



GooglePlayIntegration lets agent seats read and manage the company's Google
Play apps through the engine's tools (reviews and replies, store listings,
releases and rollouts, testers, products and subscriptions, orders and
refunds, vitals and the monthly reports), each as its own Google growth
identity, which the engine makes through the company's Google Cloud
Integration and a person invites in Play Console with the permissions the
seat may act with. It maps onto Crewlet's integrations.google_play, which
needs integrations.google_cloud: without the company's Google Cloud
Integration the engine's dry run refuses it, Invalid on this Integration.
Its one credential is the optional OAuth client's secret, which a Play
Console admin signs in as so the engine adds each agent's identity itself.
The engine creates nothing else at Google Play, and Google Play delivers
nothing to the engine, so the Integration's provisioning is External and it
has no webhook. An empty block is a setting of its own: every app an
agent's identity is invited to.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apps` _string array_ | apps are the package names of the apps agents may be given<br />(com.example.app), each once. Unset is every app an agent's identity is<br />invited to. Crewlet's `apps`. |  | MaxItems: 200 <br />items:MaxLength: 150 <br />items:MinLength: 3 <br />items:Pattern: `^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$` <br />Optional: \{\} <br /> |
| `developerAccounts` _string array_ | developerAccounts are the Google Play developer accounts, each by its<br />ID (the digits after /developers/ in a Play Console address) and once,<br />whose users and permissions an Administer agent may ask an<br />administrator to change, and whose account-wide reports an agent that<br />reaches every listed app may read. Crewlet's `developer_accounts`. |  | MaxItems: 20 <br />items:MaxLength: 25 <br />items:MinLength: 1 <br />items:Pattern: `^[0-9]\{1,25\}$` <br />Optional: \{\} <br /> |
| `reportsBuckets` _string array_ | reportsBuckets are each developer account's monthly reports bucket, as<br />Play Console's Download reports page copies it without gs://<br />(pubsite_prod_rev_ and digits), each once. The engine reads installs,<br />ratings, reviews and financial reports from them as the company's<br />reader. Crewlet's `reports_buckets`. |  | MaxItems: 20 <br />items:MaxLength: 42 <br />items:MinLength: 14 <br />items:Pattern: `^pubsite_prod(_rev)?_[0-9]\{1,25\}$` <br />Optional: \{\} <br /> |
| `oauth` _[GoogleOAuthClient](#googleoauthclient)_ | oauth is the company's own Google OAuth client, a Web application in a<br />Google Cloud project it controls, which a Play Console admin signs in<br />as on the engine's dashboard, so the engine adds each agent's identity<br />to its apps itself, in the developer account developerAccounts names<br />that holds each app. The sign-in signs no agent's call. Unset, the<br />sign-in is made as the Google Cloud Integration's signInClient; with<br />neither, a person invites each identity by hand. The Google Analytics<br />Integration may name the same client. Crewlet's `oauth`. |  | Optional: \{\} <br /> |
| `approverRefs` _[LocalObjectReference](#localobjectreference) array_ | approverRefs name the Human Seats, in this namespace, an agent's held<br />acts (a review reply, a listing change, a release, a price, a refund,<br />a user or key change) are routed to first. Only an administrator<br />answers one, at a fresh sign-in; unset asks every administrator.<br />Crewlet's `approvers`, which names a seat by its handle. |  | MaxItems: 64 <br />Optional: \{\} <br /> |


#### GooglePlayLevel

_Underlying type:_ _string_

GooglePlayLevel is what a seat may do in each of its Google Play apps, least
access first. It maps onto Crewlet's level (Read `read`, Operate `operate`,
Administer `administer`). Read reads reviews, listings, releases, products,
vitals and reports, changing nothing; Operate adds draft releases, halted
rollouts, tester groups and draft products made at once, and asking an
administrator to approve each review reply, listing change, release, price
and refund; Administer adds asking for user, access, key, deletion and
other irreversible changes. Raising a seat to Operate or Administer needs a
fresh sign-in on the dashboard. The Play Console permissions a person gives
the seat's identity on each app are Google's own ceiling beside it.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [GooglePlaySeatIntegration](#googleplayseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### GooglePlaySeatIntegration



GooglePlaySeatIntegration is a seat's access to the company's Google Play
apps. It maps onto Crewlet's role integrations.google_play and needs the
company's Google Play Integration. The seat signs in as its own Google
growth identity, which the engine makes through the company's Google Cloud
Integration and a person invites in Play Console; the engine mints its
tokens inside itself at use and holds every call to the seat's level and
apps, so no Seat names a Google Play credential.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat may reach Google Play. False turns its<br />Google growth identity off once no other Google growth product is on<br />for it. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[GooglePlayLevel](#googleplaylevel)_ | level is what the seat may do in each of its apps. Unset is Read.<br />Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |
| `apps` _string array_ | apps are the package names of the apps the seat may reach<br />(com.example.app), each within the Google Play Integration's apps where<br />it lists them: Crewlet refuses another, which the engine's dry run<br />reports as Invalid on the Seat. Required while the seat is on.<br />Crewlet's `apps`. |  | MaxItems: 200 <br />items:MaxLength: 150 <br />items:MinLength: 3 <br />items:Pattern: `^[A-Za-z][A-Za-z0-9_]*(\.[A-Za-z][A-Za-z0-9_]*)+$` <br />Optional: \{\} <br /> |


#### GrowthSpend



GrowthSpend is a spending growth integration's caps, per ad account. It
maps onto Crewlet's spend block of the integration.

_Validation:_
- MinProperties: 1

_Appears in:_
- [AppleAdsIntegration](#appleadsintegration)
- [GoogleAdsIntegration](#googleadsintegration)
- [MetaAdsIntegration](#metaadsintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `accounts` _[GrowthSpendCap](#growthspendcap) array_ | accounts are the caps of each ad account agents may ask to spend on.<br />Crewlet's `accounts`. |  | MaxItems: 200 <br />Optional: \{\} <br /> |


#### GrowthSpendCap



GrowthSpendCap is one ad account's two spending caps, each a decimal amount
in the account's own currency. It maps onto one entry of Crewlet's
spend.accounts. An account without both caps refuses every spend call;
reads, operate calls and pausing still work. Crewlet refuses a perChange
above daily, which the engine's dry run reports as Invalid on the
Integration.



_Appears in:_
- [GrowthSpend](#growthspend)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `account` _string_ | account is the ad account's ID, as the vendor writes it. Crewlet's<br />`account`. |  | MaxLength: 64 <br />MinLength: 1 <br />Pattern: `^[0-9A-Za-z_-]+$` <br />Required: \{\} <br /> |
| `currency` _string_ | currency is the account's currency as an ISO 4217 code, such as EUR.<br />It must equal the account's own currency, which the engine reads<br />live, or every spend call on the account is refused. Crewlet's<br />`currency`. |  | MaxLength: 3 <br />MinLength: 3 <br />Pattern: `^[A-Z]\{3\}$` <br />Optional: \{\} <br /> |
| `perChange` _string_ | perChange is the most one approved change may add to the account's<br />daily capacity, such as 50.00. Crewlet's `per_change`. |  | MaxLength: 19 <br />MinLength: 1 <br />Pattern: `^[0-9]\{1,12\}(\.[0-9]\{1,6\})?$` <br />Optional: \{\} <br /> |
| `daily` _string_ | daily is the ceiling on the account's daily capacity after any<br />approved change, such as 200.00. It limits the budgets agents may<br />set, not what the vendor delivers on one day. Crewlet's `daily`. |  | MaxLength: 19 <br />MinLength: 1 <br />Pattern: `^[0-9]\{1,12\}(\.[0-9]\{1,6\})?$` <br />Optional: \{\} <br /> |


#### Harness

_Underlying type:_ _string_

Harness is which harness a model provider drives: the vendor's own
command-line tool that runs the model, such as Claude Code, Codex or
OpenCode. It maps onto
the `harness` of a Crewlet providers.llm entry,
providers.llm.<name>.harness (ClaudeCode is `claude-code`, Codex is
`codex`, QwenCode is `qwen-code`, OpenCode is
`opencode`, Copilot is `copilot`, Grok is `grok`, MuseCode is
`muse-code`, KimiCode is `kimi-code`, Hermes is `hermes`, Pi is `pi`,
AntigravityCLI is `antigravity-cli`).
Crewlet's `custom`, a harness described wholly by profile overrides, is not
offered: the overrides name the binary and the arguments the engine's pod
runs.

_Validation:_
- Enum: [ClaudeCode Codex QwenCode OpenCode Copilot Grok MuseCode KimiCode Hermes Pi AntigravityCLI]

_Appears in:_
- [LLMProviderSettings](#llmprovidersettings)
- [LLMProviderSpec](#llmproviderspec)
- [PlatformLLMProvider](#platformllmprovider)

| Field | Description |
| --- | --- |
| `ClaudeCode` |  |
| `Codex` |  |
| `QwenCode` |  |
| `OpenCode` |  |
| `Copilot` |  |
| `Grok` |  |
| `MuseCode` |  |
| `KimiCode` |  |
| `Hermes` |  |
| `Pi` |  |
| `AntigravityCLI` |  |


#### HarnessAuth



HarnessAuth is how a company's model provider signs its harness in. It maps
onto the `auth` of a Crewlet providers.llm entry.

A subscription login is made at a terminal, by `crewlet llm login` or the
harness's own command, and a pod has no terminal: Subscription signs in with a
headless token, such as the CLAUDE_CODE_OAUTH_TOKEN `claude setup-token`
mints, or with a credential bundle `crewlet llm export` wrote from a login
made elsewhere: the harness's login, which is its credential files, or, for
OpenCode, which keeps its logins in a database of its own, the document
OpenCode 2's auth export printed. A bundle is restored only into a
provider's login on the data volume that is empty or that was installed
before the bundle's own login, by the install record each carries; a
refresh keeps its login's record, so the refreshed login a running engine
keeps there wins over a bundle of the same login, and only a bundle
exported after a newer login replaces it. A token never needs refreshing,
which makes it the better of the two wherever the harness mints one. A provider names one of the two: given both, which login the harness acts
on would be the harness's choice between its environment and its own files,
which nothing here can see.

APIKey signs in with the one key of apiKeySecretRef, which Crewlet puts in
the harness's key variable. Without it Crewlet would read that variable itself
from its secret store and the engine's environment, which hold credentials
that are not this object's to name, so the key is required with the mode;
it is refused under any other, where Crewlet reads none.

Crewlet hands a harness a token or a key only through the variable its profile
names, and refuses one for a harness whose profile names none, since it would
reach nothing: so LLMProviderSpec holds tokenSecretRef to the harnesses with a
token variable and mode APIKey to the harnesses with a key variable.

Env signs the harness in with the provider's env and nothing else: Crewlet
hands it neither its token variable nor its key variable and seeds no
login, so a cloud provider or a gateway is the harness's one sign-in rather than
a second one the harness ranks against a token or a key by rules of its own. It
takes a harness whose Crewlet profile says what in env signs it in: ClaudeCode
and Copilot, whose profiles list the names that do (sign_in_env:
ANTHROPIC_AUTH_TOKEN and the platform switches CLAUDE_CODE_USE_BEDROCK,
_VERTEX, _FOUNDRY, _ANTHROPIC_AWS, _ANTHROPIC_GOOGLE_CLOUD, _MANTLE and
_GATEWAY for ClaudeCode, GH_TOKEN and GITHUB_TOKEN for
Copilot), one of which env must set, and Hermes, Pi and OpenCode, whose env
must hold their model provider's key under a credential's name (below). Those
sign_in_env names are refused in env under every other mode, which hands the
harness a credential of its own beside them. tokenSecretRef and
credentialBundleSecretRef are refused with it, as no token or login reaches
the harness. The rules are LLMProviderSpec's, which sees the harness and env
beside auth.

Hermes, Pi and OpenCode may sign in to a Subscription with neither: each
fronts many model providers and reads each provider's key from that
provider's own variable, so Crewlet's profile for it names no key variable
and marks it as signing in through its environment (env_sign_in), and
Crewlet documents the provider's key in the entry's env as its metered
sign-in, and hands that env to the harness untouched. Crewlet counts an entry of
env as a sign-in only when its name says it holds a credential: one of
its parts between underscores is, in any case, KEY, KEYS, APIKEY,
ACCESSKEY, SECRETKEY, TOKEN, SECRET, PASSWORD, PASSWD, CREDENTIAL,
CREDENTIALS, AUTH, OAUTH or PAT (harnessprofile.IsCredentialName). So
OPENROUTER_API_KEY signs such a harness in and HTTPS_PROXY or
HERMES_MAX_TOKENS does not, and one whose env holds no such name is
signed in to nothing, and refused. Every other harness keeps to a token, a
bundle or a key: one with a key variable takes its key through mode APIKey,
and Crewlet refuses that variable in env, which auth owns. The rule is
LLMProviderSpec's, which sees the harness and env beside auth.

_Validation:_
- MinProperties: 1

_Appears in:_
- [LLMProviderSpec](#llmproviderspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mode` _[HarnessAuthMode](#harnessauthmode)_ | mode is how the harness signs in. Unset is Subscription. Crewlet's<br />`mode`. |  | Enum: [Subscription APIKey Env] <br />Optional: \{\} <br /> |
| `tokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | tokenSecretRef is the Secret key holding a long-lived subscription<br />token the harness mints for headless use. Crewlet's `token`, a credential<br />position. |  | Optional: \{\} <br /> |
| `apiKeySecretRef` _[SecretKeyReference](#secretkeyreference)_ | apiKeySecretRef is the Secret key holding the metered API key auth<br />mode APIKey hands the harness, in the key variable Crewlet's profile for<br />it names (ClaudeCode's ANTHROPIC_API_KEY, Codex's CODEX_API_KEY).<br />One key: a harness holds one sign-in and rotates nothing, so a second key<br />is a provider of its own, later in a seat's chain. Crewlet's<br />`api_key`, a credential position: the value is pushed into the<br />engine's secret store and the document refers to it by name only. |  | Optional: \{\} <br /> |
| `credentialBundleSecretRef` _[SecretKeyReference](#secretkeyreference)_ | credentialBundleSecretRef is the Secret key holding a credential<br />bundle `crewlet llm export` wrote. A bundle holding a login OpenCode<br />1.x made (its auth.json) is refused when the engine restores it, and<br />the provider runs signed out: export it again from OpenCode 2.<br />Crewlet's `credential_bundle`, a credential position. |  | Optional: \{\} <br /> |


#### HarnessAuthMode

_Underlying type:_ _string_

HarnessAuthMode is how a model provider's harness authenticates. It maps
onto the `auth.mode` of a Crewlet providers.llm entry (Subscription is
`subscription`, APIKey is `api-key`, Env is `env`).

Crewlet's `inherit-env`, which hands the harness whichever token or key the
engine's own environment holds, is not offered: a credential in the
engine's environment is outside the encrypted store, readable by every
process the engine runs, and resolvable by a ${NAME} written in many fields
of the company document, so it would be the one credential the API takes by
another route than a Secret reference. Subscription, APIKey and Env cover
what it is for.

_Validation:_
- Enum: [Subscription APIKey Env]

_Appears in:_
- [HarnessAuth](#harnessauth)
- [PlatformLLMProviderAuth](#platformllmproviderauth)

| Field | Description |
| --- | --- |
| `Subscription` | HarnessAuthSubscription signs the harness in to a subscription with<br />tokenSecretRef or credentialBundleSecretRef, or signs Hermes, Pi or<br />OpenCode in with its model provider's key in the provider's env.<br /> |
| `APIKey` | HarnessAuthAPIKey gives the harness the key of apiKeySecretRef, in the<br />key variable Crewlet's profile for it names, billing the metered<br />account.<br /> |
| `Env` | HarnessAuthEnv signs the harness in with the provider's env alone: a<br />cloud provider's switch and its credentials (ClaudeCode's<br />CLAUDE_CODE_USE_BEDROCK with the AWS variables), a gateway's address<br />and the token it takes (ANTHROPIC_BASE_URL with ANTHROPIC_AUTH_TOKEN),<br />Copilot's GitHub token (GH_TOKEN or GITHUB_TOKEN), or, for Hermes, Pi<br />and OpenCode, their model provider's key. Crewlet hands the harness<br />neither its token variable nor its key variable, and seeds no login, so<br />nothing competes with what env signs in with.<br /> |


#### HarnessWebTools

_Underlying type:_ _string_

HarnessWebTools is whether a model provider's harness keeps its own web
tools (its fetch and its search). It maps onto the `web_tools` of a Crewlet
providers.llm entry's overrides (Allowed is `allowed`, Denied is
`denied`).

A seat keeps its harness's web tools by default: it must not have less
reach than the same harness at a terminal. Ask Crewlet does not read the
stance: Crewlet runs the provider spec.assistant.model names with its web
tools off whatever this says, and searches through a run of it with the
harness's web search alone; the seats on it keep their own.
Crewlet turns them off only for a harness whose profile carries a measured
way to (its web_denial) or has none to turn off (no_web_tools): ClaudeCode,
Codex, OpenCode, Copilot, KimiCode, Pi and AntigravityCLI.

_Validation:_
- Enum: [Allowed Denied]

_Appears in:_
- [LLMProviderSettings](#llmprovidersettings)
- [LLMProviderSpec](#llmproviderspec)
- [PlatformLLMProvider](#platformllmprovider)

| Field | Description |
| --- | --- |
| `Allowed` | HarnessWebToolsAllowed keeps the harness's web tools, every seat's<br />default.<br /> |
| `Denied` | HarnessWebToolsDenied runs the harness with its web tools off.<br /> |


#### InboxSettings



InboxSettings is the company's policy over a person's inbox: the notices
the engine writes to each person its work concerns. It maps onto
Crewlet's inbox block.

It is the company's rather than its tracker's, and applies whatever
tracker the company runs: a person's inbox holds the notices of every part
of the engine that writes them, Worklet's among them, and one horizon ages
them all.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `retentionSeconds` _integer_ | retentionSeconds is how long a person's inbox keeps a notice; the<br />history the notice points at is kept regardless. Crewlet keeps the<br />horizon in whole days, so it is a whole number of days in seconds,<br />from 30 days (2592000) to 3650 days (315360000), such as 7776000 for<br />90 days. Unset takes Crewlet's default of 365 days. Crewlet's<br />`inbox.retention_days`, which is this divided by 86400. |  | Maximum: 3.1536e+08 <br />Minimum: 2.592e+06 <br />Optional: \{\} <br /> |


#### IngressExposure



IngressExposure puts a company's routes on an Ingress.



_Appears in:_
- [APIExposure](#apiexposure)
- [ArtifactExposure](#artifactexposure)
- [WebhookExposure](#webhookexposure)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `className` _string_ | className is the IngressClass. Unset uses the cluster's default class. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `annotations` _object (keys:string, values:string)_ | annotations are added to the Ingress, for the controller that serves it<br />or a certificate controller. |  | MaxProperties: 32 <br />Optional: \{\} <br /> |
| `tls` _[IngressTLS](#ingresstls)_ | tls terminates TLS on the Ingress. Unset serves plain HTTP, which is<br />right only behind something else that terminates TLS: vendors deliver<br />webhooks over HTTPS only. |  | Optional: \{\} <br /> |
| `controllerNamespaces` _string array_ | controllerNamespaces are the namespaces the Ingress controller's pods<br />run in. Under networkPolicy Isolated they are admitted to the one port<br />of the engine the Ingress reaches (the public listener for the<br />webhooks' Ingress, the API port for the API's, the artifact listener<br />for the artifacts'), and they are required<br />there: an Ingress does not say which pods<br />serve it, and without them the policy would refuse every request the<br />Ingress forwards. |  | MaxItems: 8 <br />MinItems: 1 <br />items:MaxLength: 63 <br />items:MinLength: 1 <br />items:Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br />Optional: \{\} <br /> |


#### IngressTLS



IngressTLS terminates TLS on a company's Ingress.



_Appears in:_
- [IngressExposure](#ingressexposure)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretName` _string_ | secretName is the TLS Secret, in the Company's namespace, the Ingress<br />presents. It is a template like the hostname: \{\{namespace\}\}, \{\{name\}\}<br />and \{\{uid\}\} are replaced. A certificate controller that issues<br />certificates from Ingress annotations creates it; set those annotations<br />under ingress.annotations. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### Integration



Integration connects a company to a vendor (Slack, GitHub, GitLab,
Jira, Confluence, Cloudflare, DigitalOcean,
Scaleway, AWS, Google Cloud, Google Analytics, Google Ads, Search Console, Google Play, AdMob, AdSense, App Store Connect, Apple Ads, Meta Ads or an Atlassian organization): the company-wide settings, the credentials that verify the
vendor's webhooks, and, where the engine creates the seats' accounts,
signs in or makes the calls itself, the credential it does so with. Credentials that belong to one seat, such
as its own Slack app or its GitLab token, are on the Seat.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `crewlet.ai/v1alpha1` | | |
| `kind` _string_ | `Integration` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[IntegrationSpec](#integrationspec)_ | spec is the integration's desired state. |  | Required: \{\} <br /> |
| `status` _[IntegrationStatus](#integrationstatus)_ | status is the integration's observed state. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### IntegrationProvisioning

_Underlying type:_ _string_

IntegrationProvisioning is who creates the seats' accounts at a vendor, and
so where their credentials come from.

_Validation:_
- Enum: [External Engine]

_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description |
| --- | --- |
| `External` | IntegrationProvisioningExternal leaves the seats' accounts to someone<br />outside the engine (a person, a platform): each seat's credentials are<br />Secrets its Seat references, and the engine is given no administrator<br />credential, so it creates, changes and removes nothing at the vendor.<br /> |
| `Engine` | IntegrationProvisioningEngine has the engine create each agent seat's<br />account with an administrator credential the Integration references,<br />mint the account's credential into the engine's secret store, register<br />the company's webhooks, and heal all of it on a schedule. Seats name<br />the minted credentials as provisioned values.<br /> |


#### IntegrationSpec



IntegrationSpec connects a company to one vendor. Exactly one vendor member
is set; the Integration's kind of vendor cannot change, and a company has at
most one Integration per vendor (a second is reported as a conflict).

provisioning says who creates the seats' accounts at the vendor. Under
External (the default) someone else does, and every per-seat credential
comes from a Secret its Seat references; the Integration then holds no
administrator credential. Under Engine the engine creates them, from the
administrator credential the vendor member references, and seats name the
credentials it mints as provisioned values. The engine can create accounts
at GitLab, Cloudflare, Scaleway, Google Cloud and Atlassian, holds each
DigitalOcean seat's personal access token, which a person pastes, and makes
each AWS seat's IAM role, whose session it issues at use; Cloudflare,
DigitalOcean, Scaleway, AWS, Google Cloud and Atlassian are always
provisioned by the engine, and Slack, GitHub, Jira, Confluence, Google
Analytics, Google Ads, Search Console, Google Play, AdMob and AdSense never
are (the engine mints no credential there; a seat of a Google growth product
signs in as the identity the Google Cloud Integration makes it, and every
AdMob or AdSense call goes as the grant a person signs in with). App Store
Connect, Apple Ads and Meta Ads are neither: the engine makes every call
itself and mints no seat credential there (an App Store Connect agent signs
with its own key, which a person hands in on the engine's dashboard).



_Appears in:_
- [Integration](#integration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `companyRef` _[CompanyReference](#companyreference)_ | companyRef names the Company this integration belongs to. Immutable. |  | Required: \{\} <br /> |
| `provisioning` _[IntegrationProvisioning](#integrationprovisioning)_ | provisioning is who creates the seats' accounts at the vendor. Unset<br />is External. |  | Enum: [External Engine] <br />Optional: \{\} <br /> |
| `slack` _[SlackIntegration](#slackintegration)_ | slack connects Slack. |  | Optional: \{\} <br /> |
| `github` _[GitHubIntegration](#githubintegration)_ | github connects GitHub. |  | Optional: \{\} <br /> |
| `gitlab` _[GitLabIntegration](#gitlabintegration)_ | gitlab connects GitLab. |  | Optional: \{\} <br /> |
| `jira` _[JiraIntegration](#jiraintegration)_ | jira connects Jira. |  | Optional: \{\} <br /> |
| `confluence` _[ConfluenceIntegration](#confluenceintegration)_ | confluence connects Confluence. |  | Optional: \{\} <br /> |
| `cloudflare` _[CloudflareIntegration](#cloudflareintegration)_ | cloudflare connects a Cloudflare account. |  | Optional: \{\} <br /> |
| `digitalocean` _[DigitalOceanIntegration](#digitaloceanintegration)_ | digitalocean connects a DigitalOcean team. |  | Optional: \{\} <br /> |
| `scaleway` _[ScalewayIntegration](#scalewayintegration)_ | scaleway connects a Scaleway Organization. |  | Optional: \{\} <br /> |
| `aws` _[AWSIntegration](#awsintegration)_ | aws connects an AWS account. |  | Optional: \{\} <br /> |
| `googleCloud` _[GoogleCloudIntegration](#googlecloudintegration)_ | googleCloud connects a company's Google Cloud. |  | Optional: \{\} <br /> |
| `googleAnalytics` _[GoogleAnalyticsIntegration](#googleanalyticsintegration)_ | googleAnalytics connects a company's Google Analytics 4 properties.<br />An empty block, \{\}, connects every property an agent's identity is<br />added to. |  | Optional: \{\} <br /> |
| `admob` _[AdMobIntegration](#admobintegration)_ | admob connects a company's AdMob accounts. An empty block, \{\},<br />connects every account, signed in as the Google Cloud Integration's<br />signInClient. |  | Optional: \{\} <br /> |
| `adsense` _[AdSenseIntegration](#adsenseintegration)_ | adsense connects a company's AdSense accounts. An empty block, \{\},<br />connects every account, signed in as the Google Cloud Integration's<br />signInClient. |  | Optional: \{\} <br /> |
| `appStoreConnect` _[AppStoreConnectIntegration](#appstoreconnectintegration)_ | appStoreConnect connects a company's App Store Connect teams. |  | Optional: \{\} <br /> |
| `appleAds` _[AppleAdsIntegration](#appleadsintegration)_ | appleAds connects a company's Apple Ads organizations. |  | Optional: \{\} <br /> |
| `metaAds` _[MetaAdsIntegration](#metaadsintegration)_ | metaAds connects a company's Meta ad accounts. |  | Optional: \{\} <br /> |
| `googleAds` _[GoogleAdsIntegration](#googleadsintegration)_ | googleAds connects a company's Google Ads accounts. An empty block,<br />\{\}, connects every account an agent's identity is added to directly. |  | Optional: \{\} <br /> |
| `searchConsole` _[SearchConsoleIntegration](#searchconsoleintegration)_ | searchConsole connects a company's Google Search Console properties.<br />An empty block, \{\}, connects every property an agent's identity is<br />added to. |  | Optional: \{\} <br /> |
| `googlePlay` _[GooglePlayIntegration](#googleplayintegration)_ | googlePlay connects a company's Google Play apps. An empty block, \{\},<br />connects every app an agent's identity is invited to. |  | Optional: \{\} <br /> |
| `atlassian` _[AtlassianIntegration](#atlassianintegration)_ | atlassian connects an Atlassian Cloud organization. |  | Optional: \{\} <br /> |
| `module` _[ModuleIntegration](#moduleintegration)_ | module connects an integration the company installed, one its<br />Company's spec.modules lists. |  | Optional: \{\} <br /> |


#### IntegrationStatus



IntegrationStatus is what the operator observed about an Integration.

_Validation:_
- MinProperties: 1

_Appears in:_
- [Integration](#integration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions are Accepted (the Company exists and has no other<br />Integration for the vendor), ResolvedRefs (every Secret key exists),<br />Applied (the integration is in the revision the engine runs) and<br />Healthy (the engine's own check of the vendor passes). |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the metadata.generation this status describes. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `webhookURL` _string_ | webhookURL is the company-wide URL the vendor delivers webhooks to,<br />when the company is exposed and the vendor has one:<br /><publicBaseURL>/webhooks/<vendor> for GitHub, GitLab, Jira and<br />Confluence (a Data Center instance's; Confluence Cloud delivers to<br /><webhookURL>/<event>, a hook the engine registers per event).<br />Slack, Cloudflare, DigitalOcean, Scaleway, AWS,<br />Google Cloud, Google Analytics, Google Ads, Search Console, Google Play,<br />AdMob, AdSense, App Store Connect, Apple Ads, Meta Ads and Atlassian have<br />none; Slack's and<br />GitHub's per-seat URLs are in each Seat's status.<br />For a module it is <publicBaseURL>/webhooks/<connection>, where the app<br />delivers if the module takes events at all; one that gives each agent an<br />address of its own takes them at <webhookURL>/<handle>. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### IssueReportsSettings



IssueReportsSettings is the company's choice to report the engine's own
defects to the project, as anonymous GitHub issues filed by a relay. Each is a
typed record that holds nothing of the company's, and only a released or clean
module build of the engine sends one. Where the reports go is the engine's
constant, and nothing here names it.

_Validation:_
- MinProperties: 1

_Appears in:_
- [DiagnosticsSettings](#diagnosticssettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled turns the reports on. Unset is off. Crewlet's<br />`diagnostics.issue_reports.enabled`. |  | Optional: \{\} <br /> |


#### JiraIntegration



JiraIntegration turns Jira on for a company: webhooks from a Jira site wake
the seats they concern, and the company may run Jira as its tracker (the
Company's spec.tracker.backend Jira). It maps onto Crewlet's
integrations.jira. Each seat's Jira identity is its own token, a credential
of the MCPServer named atlassian (or jira) in its Seat's spec.mcp.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `url` _string_ | url is a Data Center instance's or a Cloud site's base URL. Unset<br />with cloudID unset, the company's Atlassian Integration discovers the<br />site. Crewlet's `url`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `cloudID` _string_ | cloudID is an Atlassian Cloud site's id; requests go through the API<br />gateway of the Cloud siteURL is on: Atlassian Government Cloud's,<br />api.atlassian-us-gov-mod.com, for a site under<br />atlassian-us-gov-mod.net, and api.atlassian.com otherwise. Crewlet's<br />`cloud_id`. |  | MaxLength: 64 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9-]+$` <br />Optional: \{\} <br /> |
| `siteURL` _string_ | siteURL is the site's address as a browser opens it, for the links<br />the engine hands people; needed with cloudID, whose gateway address<br />opens nothing in a browser, and which is read through the gateway of<br />this site's Cloud. Unset is url. Crewlet's `site_url`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `email` _string_ | email is the account's address, for Jira Cloud's basic<br />authentication. Unset sends the token as a bearer token, as a service<br />account and a Data Center personal access token want. Crewlet's<br />`email`. |  | MaxLength: 254 <br />MinLength: 3 <br />Pattern: `^[^@\s]+@[^@\s]+$` <br />Optional: \{\} <br /> |
| `tokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | tokenSecretRef is the Secret key holding the API token (Cloud) or<br />personal access token (Data Center) of an administrator account. The<br />engine reads an issue's watchers with it, which no webhook carries,<br />and registers the company's webhook. Crewlet's `token`, a credential<br />position. |  | Required: \{\} <br /> |
| `webhookSecretRef` _[SecretKeyReference](#secretkeyreference)_ | webhookSecretRef is the Secret key holding the secret webhook<br />deliveries are signed with. Required for a Data Center instance, whose<br />route answers none without it; on Cloud, webhooks the engine<br />registers are signed with it, and the Forge relay needs none.<br />Crewlet's `webhook_secret`, a credential position. |  | Optional: \{\} <br /> |
| `webhookName` _string_ | webhookName is the name of the webhook the engine registers, which is<br />how it tells its own from others on the site: two deployments<br />watching one site need two names. Unset is crewlet. Crewlet's<br />`webhook_name`. |  | MaxLength: 255 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### JiraSeatIntegration



JiraSeatIntegration is a seat's access on Jira. It maps onto Crewlet's role
integrations.jira and needs the company's Jira Integration. With the
company's Atlassian Integration the engine creates the seat's account,
grants it Jira and gives it the project role in the projects; without one
(a Data Center instance) the account is made outside the engine, and the
engine reports the seat's access as managed outside Crewlet.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat is on Jira. False takes the account out of<br />its project roles and narrows its token, and keeps the account and its<br />Jira product access. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `projectRole` _string_ | projectRole is the project role the seat holds in each of projects,<br />by its id on the site (GET /rest/api/3/role), such as 10101. What a<br />role may do is each project's permission scheme. The engine checks it<br />against the site's roles on every pass, and reports one that no<br />longer exists rather than falling back to another. Required while<br />the seat is on in projects; with neither, the seat holds Jira product<br />access only. Crewlet's `project_role`. |  | MaxLength: 32 <br />MinLength: 1 <br />Pattern: `^[0-9]+$` <br />Optional: \{\} <br /> |
| `projects` _string array_ | projects are the projects, by key, the seat holds projectRole in.<br />Each must be a project the company's document names, as a Unit's or<br />a Seat's spec.project, so a seat cannot widen the company's reach:<br />Crewlet refuses another, which the engine's dry run reports as<br />Invalid on the Seat. Crewlet's `projects`. |  | MaxItems: 128 <br />items:MaxLength: 255 <br />items:MinLength: 1 <br />items:Pattern: `^[A-Z][A-Z0-9_]*$` <br />Optional: \{\} <br /> |


#### KeyringSettings



KeyringSettings is where a class's companies keep their engine keyring.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `source` _[KeyringSource](#keyringsource)_ | source is Secret, the default, or Vault. | Secret | Enum: [Secret Vault] <br />Optional: \{\} <br /> |
| `vault` _[VaultKeyring](#vaultkeyring)_ | vault is the Vault each company's keyring is wrapped in, with source<br />Vault. |  | Optional: \{\} <br /> |


#### KeyringSource

_Underlying type:_ _string_

KeyringSource is where a company's engine keyring is kept.

_Validation:_
- Enum: [Secret Vault]

_Appears in:_
- [KeyringSettings](#keyringsettings)

| Field | Description |
| --- | --- |
| `Secret` | KeyringSourceSecret keeps the keys in the Secret <company>-keyring,<br />which the operator generates once and renders into the engine's<br />crewlet.yaml.<br /> |
| `Vault` | KeyringSourceVault keeps each key only as Vault transit ciphertext in<br />the Secret <company>-keyring: the operator asks Vault for wrapped data<br />keys and never sees a key, and the engine unwraps them at start.<br /> |


#### KnowledgeBackend

_Underlying type:_ _string_

KnowledgeBackend is which knowledge base a company runs. It maps onto
Crewlet's knowledge.backend (Doclet is `doclet`, Confluence is
`confluence`, None is `none`).

_Validation:_
- Enum: [Doclet Confluence None]

_Appears in:_
- [KnowledgeSettings](#knowledgesettings)

| Field | Description |
| --- | --- |
| `Doclet` | KnowledgeDoclet is Doclet, the engine's own knowledge base.<br /> |
| `Confluence` | KnowledgeConfluence is Confluence, connected by the company's<br />Confluence Integration.<br /> |
| `None` | KnowledgeNone is a company with no knowledge base.<br /> |


#### KnowledgeSettings



KnowledgeSettings is which knowledge base a company runs and how it is
searched. It maps onto Crewlet's knowledge block.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `backend` _[KnowledgeBackend](#knowledgebackend)_ | backend is which knowledge base the company runs. | Doclet | Enum: [Doclet Confluence None] <br />Optional: \{\} <br /> |
| `scope` _string array_ | scope narrows every knowledge search to these containers. Empty<br />searches the whole company. Each is a container key, which Crewlet<br />requires to be an upper-case letter followed by 1 to 9 upper-case<br />letters or digits, such as PLAT. Crewlet's `scope`. |  | MaxItems: 64 <br />items:MaxLength: 10 <br />items:MinLength: 2 <br />items:Pattern: `^[A-Z][A-Z0-9]\{1,9\}$` <br />Optional: \{\} <br /> |
| `skillsContainer` _string_ | skillsContainer is the container holding tool-skill pages, a container<br />key (see scope). Unset takes Crewlet's default container; an empty<br />string turns tool skills off. Crewlet's `skills_container`. |  | MaxLength: 10 <br />Optional: \{\} <br /> |
| `rootSpace` _string_ | rootSpace is the container holding the company's own pages, a<br />container key (see scope). Unset takes Crewlet's default. Crewlet's<br />`root_space`. |  | MaxLength: 10 <br />MinLength: 2 <br />Pattern: `^[A-Z][A-Z0-9]\{1,9\}$` <br />Optional: \{\} <br /> |


#### LLMFleet



LLMFleet is one fleet of the Company's model providers. It maps onto one
entry of Crewlet's providers.llm_fleets.



_Appears in:_
- [CompanyLLMSettings](#companyllmsettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the fleet's key, which a reference of kind LLMFleet names. It<br />never changes: rename a fleet with displayName. The key under<br />Crewlet's providers.llm_fleets. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br />Required: \{\} <br /> |
| `displayName` _string_ | displayName is what a person reads; unset, the name. Crewlet's `name`. |  | MaxLength: 60 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `strategy` _[LLMFleetStrategy](#llmfleetstrategy)_ | strategy is how new work is spread across the members; unset,<br />Balanced. Crewlet's `strategy`. |  | Enum: [Balanced Sequential] <br />Optional: \{\} <br /> |
| `members` _[LLMProviderReference](#llmproviderreference) array_ | members are the providers the fleet runs on, all on one harness, which<br />Crewlet's dry run holds them to; their models may differ, and any seat<br />on the fleet may run on any of them. Their order is the Sequential<br />order. Crewlet's `members`. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `thresholdPoints` _integer_ | thresholdPoints is how many points of usage above the least used<br />member a seat's work may stay on the member it last ran on, for its<br />cache; unset, 5. Crewlet's `threshold_points`. |  | Maximum: 50 <br />Minimum: 1 <br />Optional: \{\} <br /> |


#### LLMFleetStrategy

_Underlying type:_ _string_

LLMFleetStrategy is how a fleet spreads new work across its members.

_Validation:_
- Enum: [Balanced Sequential]

_Appears in:_
- [LLMFleet](#llmfleet)

| Field | Description |
| --- | --- |
| `Balanced` | LLMFleetBalanced keeps every member at a similar share of its limits,<br />plans before keys.<br /> |
| `Sequential` | LLMFleetSequential fills the members in list order, moving to the next<br />as one nears its limit.<br /> |


#### LLMProvider



LLMProvider is a model a company's seats can run on: a harness the
engine drives, one entry of Crewlet's providers.llm, keyed by its name. The
name default is refused: Crewlet runs a seat that names no chain on the
provider keyed default when there is one, whatever the Company's
spec.llm.order says.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `crewlet.ai/v1alpha1` | | |
| `kind` _string_ | `LLMProvider` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[LLMProviderSpec](#llmproviderspec)_ | spec is the provider's desired state. |  | Required: \{\} <br /> |
| `status` _[LLMProviderStatus](#llmproviderstatus)_ | status is the provider's observed state. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### LLMProviderKind

_Underlying type:_ _string_

LLMProviderKind is the kind of model provider a reference names.

_Validation:_
- Enum: [LLMProvider PlatformLLMProvider LLMFleet]

_Appears in:_
- [LLMProviderReference](#llmproviderreference)

| Field | Description |
| --- | --- |
| `LLMProvider` | LLMProviderKindLLMProvider is an LLMProvider in the referring object's<br />namespace.<br /> |
| `PlatformLLMProvider` | LLMProviderKindPlatform is an entry of the Company's EngineClass<br />spec.platformLLMProviders; the Company must set<br />spec.llm.usePlatformProviders.<br /> |
| `LLMFleet` | LLMProviderKindFleet is an entry of the Company's spec.llm.fleets, or<br />default-fleet, which every company has. It stands alone: a chain naming<br />one names nothing else.<br /> |


#### LLMProviderReference



LLMProviderReference names a model provider: an LLMProvider in the
referring object's namespace, a provider the EngineClass offers, or a fleet
of the Company's, rendered fleet:<name>.



_Appears in:_
- [CompanyAssistant](#companyassistant)
- [CompanyLLMSettings](#companyllmsettings)
- [LLMFleet](#llmfleet)
- [SeatLLM](#seatllm)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `kind` _[LLMProviderKind](#llmproviderkind)_ | kind is the kind of provider named. | LLMProvider | Enum: [LLMProvider PlatformLLMProvider LLMFleet] <br />Optional: \{\} <br /> |
| `name` _string_ | name is the LLMProvider's metadata.name, the platform provider's<br />name, or the fleet's name. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### LLMProviderSettings



LLMProviderSettings is what a company's model provider and a platform's
share: the harness, the model it runs, and the bounds on its calls.
LLMProvider and the EngineClass's platform providers embed it, so a
platform-provided model is described exactly like a tenant's own. Each field
maps onto the same-named field of a Crewlet providers.llm entry.

Every model Crewlet runs is a harness it drives: Claude Code for
Anthropic's models, on a subscription or an API key, Codex for OpenAI's,
OpenCode for open models on any provider. The harness is a binary in the
engine's image, which the official image does not ship: a class running a
company's seats names an image derived from the engine's with the harness
installed (docs/guides/harnesses.md). For OpenCode that is OpenCode 2.3.2
or newer, the @opencode/cli package: Crewlet refuses an older release, and
every command it runs carries --standalone, which OpenCode 1.x (npm's
opencode-ai) rejects.

The cross-field rules over these fields are declared on each type that
embeds this one (LLMProviderSpec and PlatformLLMProvider), because
controller-gen does not carry a validation declared on an embedded type into
the schema of the type that inlines it. The API tests exercise both copies.



_Appears in:_
- [LLMProviderSpec](#llmproviderspec)
- [PlatformLLMProvider](#platformllmprovider)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `harness` _[Harness](#harness)_ | harness is which harness to drive: the vendor's own command-line tool<br />that runs the model. The model is written as this harness reads it, and a seat's executor<br />run on the provider is handed it unchanged: OpenCode reads<br />`<provider>/<model>`, such as `anthropic/claude-sonnet-5`. Only<br />ClaudeCode, Codex, QwenCode, OpenCode, Copilot,<br />Grok, MuseCode, KimiCode, Hermes, Pi and AntigravityCLI run a seat's executor; every harness serves a seat's<br />other phases. Crewlet's `harness`<br />(providers.llm.<name>.harness). |  | Enum: [ClaudeCode Codex QwenCode OpenCode Copilot Grok MuseCode KimiCode Hermes Pi AntigravityCLI] <br />Required: \{\} <br /> |
| `model` _string_ | model is the model the harness runs, in the harness's own grammar: an alias<br />or an id for ClaudeCode (`sonnet`, `claude-opus-5-5`), an OpenAI id<br />for Codex, `<provider>/<model>` for OpenCode. Crewlet's `model`.<br />Crewlet trims it of white space and refuses a provider with nothing<br />left, as naming no model. |  | MaxLength: 256 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `timeoutSeconds` _integer_ | timeoutSeconds bounds one stretch of the harness's model work, wall clock,<br />with no call of a seat's tool in flight: from the harness's launch, or the<br />answer to its last tool call, to its next tool call or its end, the<br />model's answer and the harness's own retries in it. It is not a bound on<br />a run of the harness, which asks the model many times and calls the<br />seat's tools between: a tool call stops the clock however long it<br />takes (a slow tool server), and the next stretch starts afresh. Unset<br />takes Crewlet's default of 600, the ceiling Anthropic documents for one<br />answer of a current Claude model at its full output. A timeout is<br />retryable, so a seat's chain moves on to its next provider. It bounds<br />the phases the harness runs in the engine's process (the reviewer and<br />intake); a seat's executor run on the provider, its harness's own run in<br />a box, is not on this clock: its rounds are capped only where the<br />Company's spec.sandbox.defaultMaxTurns or the Seat's<br />spec.sandbox.maxTurns sets a cap.<br />Crewlet's `timeout_seconds`. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `maxConcurrent` _integer_ | maxConcurrent is how many of the provider's harness processes run at once<br />in each engine pod; each takes 120 to 630 MiB of the pod's memory,<br />OpenCode's at the top of that range (docs/guides/harnesses.md). One<br />process lives for a whole run of the harness, many model requests and<br />tool calls long, and holds its place for all of it, so this is also<br />how many seats' runs the provider has going at once in a pod: a run<br />past it waits for a place. A model call made on the same provider<br />from inside one of a run's tool calls (an auxiliary pass the tool<br />makes) borrows the run's place rather than wait for another, which the<br />runs holding every place could leave it waiting for forever. Unset takes<br />Crewlet's default of 4. A seat's executor run takes none: it is a<br />process of its own box, which a pod starts only where it has room for<br />it. Crewlet's `max_concurrent`. |  | Maximum: 64 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `webTools` _[HarnessWebTools](#harnesswebtools)_ | webTools is whether the harness keeps its own web tools in the seats'<br />runs. Unset is Allowed, every seat's default. Ask Crewlet's runs of the<br />provider (spec.assistant.model) do not read it: a turn has the web tools<br />off and a search has the harness's web search alone.<br />Denied is refused for a harness Crewlet cannot run with the web off: it<br />takes ClaudeCode, Codex, OpenCode, Copilot, KimiCode, Pi or<br />AntigravityCLI. Crewlet's `overrides.web_tools`. |  | Enum: [Allowed Denied] <br />Optional: \{\} <br /> |
| `effort` _string_ | effort is how hard the model reasons, in the harness's own levels; unset<br />runs the harness's default. Crewlet's `effort`. |  | MaxLength: 16 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `workflows` _boolean_ | workflows turns on the harness's own multi-agent workflows, a script<br />that starts many agents at once, in the seats' executor runs on the<br />provider; unset or false leaves them off, since one call can spend what<br />many runs do. Crewlet turns on ClaudeCode's and Copilot's and refuses the<br />setting on every other harness. It refuses it too while a Seat whose chain can launch on<br />the provider has no round cap (its spec.sandbox.maxTurns, else the<br />Company's spec.sandbox.defaultMaxTurns): the cap is all that holds a<br />workflow's agents. Crewlet's `workflows`. |  | Optional: \{\} <br /> |


#### LLMProviderSpec



LLMProviderSpec is one model provider of a company: a harness the engine
drives. It renders to one entry of Crewlet's providers.llm, keyed by the
LLMProvider's metadata.name; Seats and the Company's model order refer to it
by that name.

Its login, and the per-seat homes the harness keeps, are on the data volume, so
a restart or a new pod keeps them.

Its rules hold every credential to a variable Crewlet's profile for the
harness reads, as Crewlet's own admission does (providers.llm.*): the engine
refuses a write that names a credential its harness would never be given, so
the API refuses it on the object instead. The lists of harnesses the rules name
and the variables they quote are those whose profiles set token_env,
api_key_env, env_sign_in or sign_in_env in the engine the operator is tested
against, Crewlet's main; a test holds them to that engine's own verdict. The rules also keep env off the variables
Crewlet sets on every call to keep each seat's harness inside its own home and
its call's working directory (HOME, the XDG directories, TMPDIR, and the
configuration directory or switch each harness's profile names in config_env,
work_config_env and isolation_env): env is layered over them, so a value
there would replace that isolation for every seat on the provider, and
Crewlet refuses the document. A test holds that list to the engine's
refusals too.

A seat's executor, which does the seat's work, is its harness's own agentic
run: the harness's loop with its own shell and editor, fully permissioned, as
a headless run has nobody to answer a permission prompt, calling the
seat's tools as one MCP server through the engine's tool bridge. Crewlet
runs it on the first member of the seat's executor chain that drives
ClaudeCode, Codex, QwenCode, OpenCode, Copilot,
Grok, MuseCode, KimiCode, Hermes, Pi or AntigravityCLI, the harnesses it has an in-box runner for, and is
not sitting out its spent plan on the node, in a box of its own on the
engine pod that holds the seat. Every other harness serves a seat's other phases
alone (the reviewer and intake), in
the engine's pod. Crewlet hands an executor run its provider's model
exactly as the provider's runs in the engine's pod pass it, so one model
serves every phase. The box is seeded with the provider's login, its
credential files or the document OpenCode 2's export printed, and writes a
refreshed login back. Under auth mode APIKey or Env no login is seeded:
the key, or env, is the sign-in.



_Appears in:_
- [LLMProvider](#llmprovider)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `companyRef` _[CompanyReference](#companyreference)_ | companyRef names the Company this provider belongs to. Immutable. |  | Required: \{\} <br /> |
| `harness` _[Harness](#harness)_ | harness is which harness to drive: the vendor's own command-line tool<br />that runs the model. The model is written as this harness reads it, and a seat's executor<br />run on the provider is handed it unchanged: OpenCode reads<br />`<provider>/<model>`, such as `anthropic/claude-sonnet-5`. Only<br />ClaudeCode, Codex, QwenCode, OpenCode, Copilot,<br />Grok, MuseCode, KimiCode, Hermes, Pi and AntigravityCLI run a seat's executor; every harness serves a seat's<br />other phases. Crewlet's `harness`<br />(providers.llm.<name>.harness). |  | Enum: [ClaudeCode Codex QwenCode OpenCode Copilot Grok MuseCode KimiCode Hermes Pi AntigravityCLI] <br />Required: \{\} <br /> |
| `model` _string_ | model is the model the harness runs, in the harness's own grammar: an alias<br />or an id for ClaudeCode (`sonnet`, `claude-opus-5-5`), an OpenAI id<br />for Codex, `<provider>/<model>` for OpenCode. Crewlet's `model`.<br />Crewlet trims it of white space and refuses a provider with nothing<br />left, as naming no model. |  | MaxLength: 256 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `timeoutSeconds` _integer_ | timeoutSeconds bounds one stretch of the harness's model work, wall clock,<br />with no call of a seat's tool in flight: from the harness's launch, or the<br />answer to its last tool call, to its next tool call or its end, the<br />model's answer and the harness's own retries in it. It is not a bound on<br />a run of the harness, which asks the model many times and calls the<br />seat's tools between: a tool call stops the clock however long it<br />takes (a slow tool server), and the next stretch starts afresh. Unset<br />takes Crewlet's default of 600, the ceiling Anthropic documents for one<br />answer of a current Claude model at its full output. A timeout is<br />retryable, so a seat's chain moves on to its next provider. It bounds<br />the phases the harness runs in the engine's process (the reviewer and<br />intake); a seat's executor run on the provider, its harness's own run in<br />a box, is not on this clock: its rounds are capped only where the<br />Company's spec.sandbox.defaultMaxTurns or the Seat's<br />spec.sandbox.maxTurns sets a cap.<br />Crewlet's `timeout_seconds`. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `maxConcurrent` _integer_ | maxConcurrent is how many of the provider's harness processes run at once<br />in each engine pod; each takes 120 to 630 MiB of the pod's memory,<br />OpenCode's at the top of that range (docs/guides/harnesses.md). One<br />process lives for a whole run of the harness, many model requests and<br />tool calls long, and holds its place for all of it, so this is also<br />how many seats' runs the provider has going at once in a pod: a run<br />past it waits for a place. A model call made on the same provider<br />from inside one of a run's tool calls (an auxiliary pass the tool<br />makes) borrows the run's place rather than wait for another, which the<br />runs holding every place could leave it waiting for forever. Unset takes<br />Crewlet's default of 4. A seat's executor run takes none: it is a<br />process of its own box, which a pod starts only where it has room for<br />it. Crewlet's `max_concurrent`. |  | Maximum: 64 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `webTools` _[HarnessWebTools](#harnesswebtools)_ | webTools is whether the harness keeps its own web tools in the seats'<br />runs. Unset is Allowed, every seat's default. Ask Crewlet's runs of the<br />provider (spec.assistant.model) do not read it: a turn has the web tools<br />off and a search has the harness's web search alone.<br />Denied is refused for a harness Crewlet cannot run with the web off: it<br />takes ClaudeCode, Codex, OpenCode, Copilot, KimiCode, Pi or<br />AntigravityCLI. Crewlet's `overrides.web_tools`. |  | Enum: [Allowed Denied] <br />Optional: \{\} <br /> |
| `effort` _string_ | effort is how hard the model reasons, in the harness's own levels; unset<br />runs the harness's default. Crewlet's `effort`. |  | MaxLength: 16 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `workflows` _boolean_ | workflows turns on the harness's own multi-agent workflows, a script<br />that starts many agents at once, in the seats' executor runs on the<br />provider; unset or false leaves them off, since one call can spend what<br />many runs do. Crewlet turns on ClaudeCode's and Copilot's and refuses the<br />setting on every other harness. It refuses it too while a Seat whose chain can launch on<br />the provider has no round cap (its spec.sandbox.maxTurns, else the<br />Company's spec.sandbox.defaultMaxTurns): the cap is all that holds a<br />workflow's agents. Crewlet's `workflows`. |  | Optional: \{\} <br /> |
| `auth` _[HarnessAuth](#harnessauth)_ | auth is how the harness signs in. Crewlet's `auth`. |  | MinProperties: 1 <br />Required: \{\} <br /> |
| `env` _[SecretEnvVar](#secretenvvar) array_ | env is extra environment of the harness, in every phase a seat runs on the<br />provider, its executor run included. In the engine's pod the harness does<br />not get the engine's environment: it gets the part Crewlet's<br />allowlist names, such as PATH and the TLS and proxy variables, and the<br />variables the harness's Crewlet profile passes through, such as<br />AntigravityCLI's GOOGLE_CLOUD_PROJECT, with a HOME, a<br />TMPDIR and XDG directories of its seat's own rather than the engine's.<br />So a variable the harness needs beyond that is given here, such as the<br />address of a gateway a harness reads from its environment (ClaudeCode's<br />ANTHROPIC_BASE_URL). It is how Hermes, Pi and OpenCode sign in under<br />auth mode Subscription or Env with no login of their own: their model<br />provider's key, under a name Crewlet reads as a credential, such as<br />OPENROUTER_API_KEY. Under auth mode Env it is the whole sign-in of<br />ClaudeCode too: a gateway's ANTHROPIC_AUTH_TOKEN, or a cloud<br />provider's or a gateway's switch (CLAUDE_CODE_USE_BEDROCK, _VERTEX,<br />_FOUNDRY, _ANTHROPIC_AWS, _ANTHROPIC_GOOGLE_CLOUD, _MANTLE, _GATEWAY)<br />with that provider's credentials, and of Copilot: a GitHub token in<br />GH_TOKEN or GITHUB_TOKEN. Those are names it may set under no other<br />mode, which hands the harness a credential of its own beside them. It may not set the harness's own token or key<br />variable, which auth owns, nor a variable Crewlet sets to keep the harness<br />inside its seat's home and its call's working directory: HOME, the XDG<br />directories, TMPDIR, and the harness's own configuration directory or<br />switch (docs/guides/harnesses.md), nor TZ, as Crewlet hands every harness<br />the engine's own zone and reads its limit resets in it. Under auth mode<br />Subscription it may<br />not set a variable Crewlet sets there to sign the harness in with its<br />seat's login either: AntigravityCLI's AGY_ADC_AUTH.<br />A seat's executor run on the provider gets all of env, beneath the<br />Seat's own spec.sandbox.env, which wins a name: a gateway's address<br />and the bearer token it takes, a cloud switch such as<br />CLAUDE_CODE_USE_BEDROCK and its region, a proxy, so the run reaches<br />its model as the provider's other phases do. A Seat whose spec.sandbox.env signs ClaudeCode or Copilot in itself<br />keeps every sign-in of the provider's out of its runs, and the rest of<br />env in them.<br />A variable the harness reads as where its calls go (its profile's<br />identity_env, and its sign_in_env switches) names the provider's route:<br />an address, a host:port, a plain name, a file's path, or a profile's,<br />a project's or a provider's name, spelled as its owner chose; none of<br />it shaped like a key, or Crewlet refuses the provider, naming the<br />variable.<br />A seat's carried session continues only under the provider and route it<br />ran under, unless its harness resumes on its launch's route (Crewlet's<br />"A relaunch continues the turn's session"). Crewlet's `env`, a<br />credential position. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `loginName` _string_ | loginName names the login, and the per-seat homes, the provider<br />keeps on the data volume. Providers of the company with the same<br />loginName that drive the same harness share one login, which is how<br />several models run off one subscription; each harness keeps its own<br />beside the others' (Crewlet's <state_dir>/<harness>), so one of another<br />harness shares the directory and nothing in it. Unset is the provider's<br />own metadata.name. Crewlet's `state_dir`, as<br />/var/lib/crewlet/llm-harness/<loginName>. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-z0-9][a-z0-9-]*$` <br />Optional: \{\} <br /> |


#### LLMProviderStatus



LLMProviderStatus is what the operator observed about an LLMProvider.

_Validation:_
- MinProperties: 1

_Appears in:_
- [LLMProvider](#llmprovider)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions are Accepted (the Company exists), ResolvedRefs (every<br />Secret key exists) and Applied (the provider is in the revision the<br />engine runs). |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the metadata.generation this status describes. |  | Minimum: 1 <br />Optional: \{\} <br /> |


#### LocalObjectReference



LocalObjectReference names another object of the kind the referring field
documents, in the referring object's own namespace.



_Appears in:_
- [AdMobIntegration](#admobintegration)
- [AdSenseIntegration](#adsenseintegration)
- [AppStoreConnectIntegration](#appstoreconnectintegration)
- [AppleAdsIntegration](#appleadsintegration)
- [EngineSettings](#enginesettings)
- [GoogleAdsIntegration](#googleadsintegration)
- [GoogleAnalyticsIntegration](#googleanalyticsintegration)
- [GooglePlayIntegration](#googleplayintegration)
- [MCPServerAccess](#mcpserveraccess)
- [MetaAdsIntegration](#metaadsintegration)
- [ModuleIntegration](#moduleintegration)
- [ModuleSetting](#modulesetting)
- [ScheduleTarget](#scheduletarget)
- [SearchConsoleIntegration](#searchconsoleintegration)
- [SeatSandbox](#seatsandbox)
- [SeatSpec](#seatspec)
- [UnitSpec](#unitspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the metadata.name of the referenced object. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### MCPCredentialValue



MCPCredentialValue is one value a tool server is started with for a seat:
one of its credentials, from a Secret, or a setting that is no credential,
written as a literal value. Whether it is an
environment variable or a request header depends on the server's
transport, which is why its name follows the grammar of an HTTP header
name, of which an environment variable's name is a subset.

A literal value is for a setting such as a path: slack-mcp-server, for one,
keeps the channels its bot can see in a file named after the workspace
alone, so each seat names its own (SLACK_MCP_CHANNELS_CACHE), or seats on
one engine pod are shown each other's private channels. Crewlet treats every
value of mcp_env as a credential and masks it on every read, and cannot
tell a setting from a credential; the name can, so a name that says it
holds a credential, as Crewlet reads one (see MCPEnvVar), takes valueFrom.



_Appears in:_
- [MCPCredentials](#mcpcredentials)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the environment variable's name (Stdio) or the header's name<br />(HTTP). |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9!#$%&'*+.^_\|~-]+$` <br />Required: \{\} <br /> |
| `value` _string_ | value is a literal value, for a setting that is no credential. It<br />lands in the company document as written, where anyone who can read<br />this object reads it too. An empty string is a valid value, which is<br />why the field is a pointer. |  | MaxLength: 4096 <br />Optional: \{\} <br /> |
| `valueFrom` _[SecretValueSource](#secretvaluesource)_ | valueFrom is the Secret key a credential comes from. For a header the<br />value is the whole header, scheme included (for example "Bearer<br /><token>"). A credential the engine mints for a seat's account at a<br />vendor it provisions is never named here: the engine gives it to the<br />vendor's tool server itself, and refuses a credential of that vendor's<br />server here. |  | Optional: \{\} <br /> |


#### MCPCredentials



MCPCredentials are the values one tool server is started with for a seat:
environment variables for a Stdio server, request headers for an HTTP one.
They map onto one server's entry of Crewlet's mcp_env, a credential
position.

The server is named by a top-level name, as an imagePullSecrets entry names
its Secret, rather than by a nested reference, because name is the key of
the list that holds these: with a scalar key, server-side apply merges the
list entry by entry, so that one field manager (a control plane's GitHub
flow, say) can own the credentials of one server without owning, or
overwriting, every other server's.



_Appears in:_
- [SeatSpec](#seatspec)
- [UnitSpec](#unitspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the metadata.name of the MCPServer, in this namespace, the<br />values are for. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `env` _[MCPCredentialValue](#mcpcredentialvalue) array_ | env are the values. For a Stdio server each is an environment<br />variable of its process; for an HTTP server each is a request header<br />(the name is the header's name). Names must differ in more than case:<br />HTTP header names are case-insensitive, so Authorization and<br />authorization are one header. |  | MaxItems: 32 <br />MinItems: 1 <br />Required: \{\} <br /> |


#### MCPEnvVar



MCPEnvVar is one variable of a Stdio tool server's environment, which every
instance of the server starts with: a credential, read from a Secret, or a
setting that is no credential, written as a literal value, such as the
address of the service the server reaches or a switch that turns one of its
tools on.

Crewlet treats a server's whole environment as credentials, masking every
value on every read, so it cannot tell the two apart; a name can. A name
says it holds a credential when one of its parts, cut at every character
that is not a letter or a digit and read without case, is KEY, KEYS,
APIKEY, ACCESSKEY, SECRETKEY, TOKEN, SECRET, PASSWORD, PASSWD, CREDENTIAL,
CREDENTIALS, AUTH, OAUTH or PAT, which is how Crewlet itself reads a
credential's name (harnessprofile.IsCredentialName), or when it is one of
the HTTP headers that carry one, Authorization, Proxy-Authorization and
Cookie; such a name takes valueFrom, never a literal. So GITLAB_TOKEN,
TAVILY_API_KEY and X-Api-Key come from Secrets, and JIRA_URL or
SLACK_MCP_ADD_MESSAGE_TOOL may be written out. The rule keeps a credential
from being typed where a setting goes; a credential under a name that says
nothing (a URL with a password in it, say) is still yours to keep in a
Secret.



_Appears in:_
- [MCPServerSpec](#mcpserverspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the variable's name. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z_][A-Za-z0-9_]*$` <br />Required: \{\} <br /> |
| `value` _string_ | value is a literal value, for a setting that is no credential. It<br />lands in the company document as written, where anyone who can read<br />this object reads it too. An empty string is a valid value, which is<br />why the field is a pointer. |  | MaxLength: 4096 <br />Optional: \{\} <br /> |
| `valueFrom` _[SecretValueSource](#secretvaluesource)_ | valueFrom reads a credential from a Secret key. |  | Optional: \{\} <br /> |


#### MCPHeader



MCPHeader is one header of every request to an HTTP tool server, which every
instance of the server sends: a credential, read from a Secret, such as the
Authorization header, or a setting that is no credential, written as a
literal value, by the rule MCPEnvVar states.



_Appears in:_
- [MCPServerSpec](#mcpserverspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the header's name. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9!#$%&'*+.^_\|~-]+$` <br />Required: \{\} <br /> |
| `value` _string_ | value is a literal value, for a setting that is no credential. It<br />lands in the company document as written, where anyone who can read<br />this object reads it too. An empty string is a valid value, which is<br />why the field is a pointer. |  | MaxLength: 4096 <br />Optional: \{\} <br /> |
| `valueFrom` _[SecretValueSource](#secretvaluesource)_ | valueFrom reads a credential from a Secret key, which holds the whole<br />header value, scheme included (for example "Bearer <token>"). |  | Optional: \{\} <br /> |


#### MCPLimit



MCPLimit narrows one tool server for the agent seats it applies to: a Seat,
or every agent seat beneath a Unit at any depth. It maps onto one entry of
Crewlet's `mcp_limits`, keyed by the server's name.

A limit only narrows. Crewlet holds each agent seat to the strictest of its
own limits, every enclosing unit's and the MCPServer's own spec.tools: a
server any of them turns off is off for the seat, and a tool runs at the
strictest level any of them sets, so no limit lets a tool run that the
MCPServer blocks or holds for approval. A server turned off keeps its grant
(the MCPServer's access) and the seat's values for it.

A seat's sandbox reaches a server whole, past the engine, so Crewlet refuses
spec.sandbox.mcpServerRefs naming a server the seat's limits hold a tool of
back, which its dry run reports as Invalid on the Seat. A server a limit
turns off is kept in the listing and given to no sandbox.



_Appears in:_
- [SeatSpec](#seatspec)
- [UnitSpec](#unitspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the metadata.name of the MCPServer, in this namespace, the<br />limit is on. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `enabled` _boolean_ | enabled false turns the server off for the seats the limit applies to:<br />nothing of it starts for them and none of its tools is offered to them.<br />A limit cannot turn a server on, so true is refused. Crewlet's<br />`enabled`, the MCPServer's own word for it. |  | Optional: \{\} <br /> |
| `tools` _[MCPToolLimit](#mcptoollimit) array_ | tools holds tools of the server back, one entry each, by the server's<br />own name for the tool. Crewlet's `tools`. At most 256, the most tools<br />Crewlet lists of one server. |  | MaxItems: 256 <br />MinItems: 1 <br />Optional: \{\} <br /> |


#### MCPLimitLevel

_Underlying type:_ _string_

MCPLimitLevel is the level a limit holds a tool of a server to. It maps onto
Crewlet's limit levels (Approve is `approve`, Blocked `blocked`): Approve
holds each call until a person allows or denies it, and Blocked never offers
the tool. A limit has no Allow: only the MCPServer's own spec.tools lets a
tool run.

_Validation:_
- Enum: [Approve Blocked]

_Appears in:_
- [MCPToolLimit](#mcptoollimit)

| Field | Description |
| --- | --- |
| `Approve` |  |
| `Blocked` |  |


#### MCPOAuth



MCPOAuth signs the company in to an HTTP tool server with OAuth: one grant
for the whole company, on every pod that runs the server. grant says which:
a person's sign-in, made once from the server's page in the engine's
dashboard and renewed by the engine (AuthorizationCode, the default), or a
service identity, the company's own client, which the engine signs in as
with its id and secret whenever it needs an access token
(ClientCredentials). It maps onto Crewlet's mcp_servers[].oauth.

The grant itself is not here, nor anywhere the operator writes: what a
person's sign-in is granted (its refresh token, and the client a
registration issues) is sealed in the engine's own store and never read
back out, and a service identity's access tokens are held in the memory of
the pod they were issued to alone. This says only how the engine signs in.

The rules below read grant as AuthorizationCode where it is unset, as
Crewlet does, and hold each field to the grant: client for a person's
sign-in alone, clientID and clientSecret for the company's own client,
whichever grant signs in as it. No field is required by every grant, so an
empty block is refused as one: it would say nothing of how to sign in.

_Validation:_
- MinProperties: 1

_Appears in:_
- [MCPServerSpec](#mcpserverspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `grant` _[MCPOAuthGrant](#mcpoauthgrant)_ | grant is how the engine is granted access to the server.<br />AuthorizationCode, a person's sign-in: an administrator signs the<br />company in once from the server's page in the engine's dashboard,<br />registered as client says, and the engine renews the grant.<br />ClientCredentials, a service identity: a client the company<br />registered at the vendor that signs in as itself, with no person<br />behind it. The engine signs in as it with clientID and clientSecret<br />whenever it needs an access token, so both are required, and client<br />is not allowed. Unset, it is a person's sign-in. Crewlet's `grant`. |  | Enum: [AuthorizationCode ClientCredentials] <br />Optional: \{\} <br /> |
| `client` _[MCPOAuthClient](#mcpoauthclient)_ | client is how the engine registers at the server's authorization<br />server for a person's sign-in: CIMD, by the client metadata document<br />it publishes; DCR, by registering a client when a sign-in starts; or<br />Own, as a client an administrator registered at the vendor<br />beforehand. The engine's check of a server's address says which the<br />server supports. Required unless grant is ClientCredentials, and not<br />allowed with it: a service identity always signs in as the company's<br />own client, so nothing is registered. Crewlet's `client`. |  | Enum: [CIMD DCR Own] <br />Optional: \{\} <br /> |
| `clientID` _string_ | clientID is the id the company's own client was registered under at<br />the vendor: required with client Own and with grant<br />ClientCredentials, and not allowed with client CIMD or DCR, where the<br />id is the engine's or the registration's. Printable ASCII and spaces,<br />as RFC 6749 spells a client id, with no space at either end, and at<br />most 256 characters: Crewlet takes up to 2,048 bytes, and the API<br />server holds it to less so it can cost the rules over it. Crewlet's<br />`client_id`. |  | MaxLength: 256 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `clientSecret` _[SecretValueSource](#secretvaluesource)_ | clientSecret reads the secret of the company's own client from a<br />Secret key: required with grant ClientCredentials, which signs in<br />with it; with client Own, given for a client registered at the vendor<br />as confidential and left unset for a public one; and not allowed with<br />client CIMD or DCR. Crewlet signs in with it, at every renewal of a<br />person's sign-in and at every access token a service identity is<br />issued, so it starts the server only once the value is there: a<br />Secret key that holds an empty value holds no document back, and the<br />MCPServer reports ResolvedRefs=False with SecretValueEmpty until it<br />holds one, while a Secret or key that does not exist holds the<br />document, as every reference does. Crewlet's `client_secret`, a<br />credential position. |  | Optional: \{\} <br /> |
| `scopes` _string array_ | scopes are the scopes the sign-in asks for, in any order. Unset, a<br />person's sign-in asks for the ones the server's own metadata lists, or<br />none where it lists none, and a service identity asks for none, which<br />its authorization server answers with the client's own default scopes.<br />Each is one scope token as RFC 6749 spells it: printable ASCII<br />characters with no space, double quote or backslash, at most 256 of<br />them, as Crewlet bounds a scope. At most 50 scopes, as Crewlet bounds<br />them. Crewlet's `scopes`. |  | MaxItems: 50 <br />items:MaxLength: 256 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |


#### MCPOAuthClient

_Underlying type:_ _string_

MCPOAuthClient is how the engine registers at a tool server's authorization
server for a person's sign-in. It maps onto Crewlet's
mcp_servers[].oauth.client (CIMD is `cimd`, DCR `dcr`, Own `own`).

_Validation:_
- Enum: [CIMD DCR Own]

_Appears in:_
- [MCPOAuth](#mcpoauth)

| Field | Description |
| --- | --- |
| `CIMD` | MCPOAuthClientCIMD signs in as the client the engine describes in the<br />client metadata document it publishes at its own address, which is<br />the client's id.<br /> |
| `DCR` | MCPOAuthClientDCR registers a client at the authorization server when a<br />sign-in starts (dynamic client registration), which issues the id.<br /> |
| `Own` | MCPOAuthClientOwn signs in as a client an administrator registered at<br />the vendor beforehand, whose id clientID gives.<br /> |


#### MCPOAuthGrant

_Underlying type:_ _string_

MCPOAuthGrant is how the engine is granted access to a tool server it signs
the company in to with OAuth. It maps onto Crewlet's
mcp_servers[].oauth.grant (AuthorizationCode is `authorization_code`,
ClientCredentials `client_credentials`).

_Validation:_
- Enum: [AuthorizationCode ClientCredentials]

_Appears in:_
- [MCPOAuth](#mcpoauth)

| Field | Description |
| --- | --- |
| `AuthorizationCode` | MCPOAuthGrantAuthorizationCode is a person's sign-in: an administrator<br />signs the company in once from the server's page in the engine's<br />dashboard, and the engine renews the grant (OAuth's authorization code<br />grant). A server whose oauth gives no grant is signed in to this way.<br /> |
| `ClientCredentials` | MCPOAuthGrantClientCredentials is a service identity: a client the<br />company registered at the vendor, which the engine signs in as with<br />its id and secret whenever it needs an access token, with no person<br />behind it (OAuth's client credentials grant).<br /> |


#### MCPSeatCredential



MCPSeatCredential is one per-seat credential a tool server reads. It maps
onto one entry of Crewlet's seat_credentials. The value is the engine's to
give each seat's instance; nothing here names a credential.



_Appears in:_
- [MCPServerSpec](#mcpserverspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `kind` _[SeatCredentialKind](#seatcredentialkind)_ | kind is the integration whose seat credential the server reads.<br />Crewlet's `kind`. |  | Enum: [Atlassian Cloudflare DigitalOcean GitHub GitLab GoogleCloud Scaleway Slack] <br />Required: \{\} <br /> |
| `field` _[SeatCredentialField](#seatcredentialfield)_ | field is which of the account's credentials: an Atlassian account's<br />Token or Email, a Scaleway key's SecretKey or AccessKey. Unset is the<br />integration's credential itself, an Atlassian account's Token or a<br />Scaleway key's SecretKey. Crewlet's `field`. |  | Enum: [Token Email SecretKey AccessKey] <br />Optional: \{\} <br /> |
| `key` _string_ | key is the variable (Stdio) or header (HTTP) the server reads it<br />under, which the server's transport decides. Crewlet's `key`. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9!#$%&'*+.^_\|~-]+$` <br />Required: \{\} <br /> |
| `prefix` _string_ | prefix is text the value follows, such as "Bearer " for an<br />Authorization header. Crewlet's `prefix`. |  | MaxLength: 32 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### MCPServer



MCPServer is a Model Context Protocol tool server a company's agents call.

Its name is the server's name in the company document, which Crewlet holds
to lowercase letters, digits and '-', with no '.', at most 32 characters:
it is the origin of every tool the server serves, the key a Seat's or a
Unit's spec.mcp names it by, and part of every tool name an executor's box
hands its model for a server it runs.

The name crewlet is reserved: the engine gives a seat's own tools that name,
as the one MCP server each run of its harness calls them through, inside
an executor's box beside the servers its spec.sandbox.mcpServerRefs name.
So is the name container: Claude Code takes a server of that name for its
own container's tools, and has the results of their calls cleared from a
long session as its built-in tools' own, so a run continuing the session
would lose them. So is the name browser: Crewlet gives a seat's own browser
that name in the seat's box, where a server called the same would be
replaced by it, and refuses such a server in every company document
(a Seat's spec.sandbox.browser).





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `crewlet.ai/v1alpha1` | | |
| `kind` _string_ | `MCPServer` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[MCPServerSpec](#mcpserverspec)_ | spec is the server's desired state. |  | Required: \{\} <br /> |
| `status` _[MCPServerStatus](#mcpserverstatus)_ | status is the server's observed state. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### MCPServerAccess



MCPServerAccess is which agent seats a tool server reaches. It maps onto
Crewlet's mcp_servers[].access. A seat is reached when seatRefs names it,
or when a Unit in unitRefs holds it at any depth and exceptSeatRefs does not
name it; seatRefs wins over exceptSeatRefs, which is why the two may not
name one Seat. A Human seat runs no tools and is reached by nothing, so
naming one is refused.



_Appears in:_
- [MCPServerSpec](#mcpserverspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `unitRefs` _[LocalObjectReference](#localobjectreference) array_ | unitRefs name Units whose agent seats get the server: every agent<br />seat in each Unit and in every Unit beneath it, at any depth, so a<br />seat that joins the Unit later gets it too. Crewlet's `access.units`,<br />which names a Unit by its metadata.name, the Unit's key. |  | MaxItems: 64 <br />Optional: \{\} <br /> |
| `seatRefs` _[LocalObjectReference](#localobjectreference) array_ | seatRefs name agent Seats that get the server, each by itself.<br />Crewlet's `access.seats`, which names a Seat by its handle. |  | MaxItems: 128 <br />Optional: \{\} <br /> |
| `exceptSeatRefs` _[LocalObjectReference](#localobjectreference) array_ | exceptSeatRefs name agent Seats left out although a Unit in unitRefs<br />holds them. Crewlet's `access.except`, which names a Seat by its<br />handle. |  | MaxItems: 64 <br />Optional: \{\} <br /> |


#### MCPServerSpec



MCPServerSpec is one tool server a company's agents call. It renders to one
entry of Crewlet's mcp_servers, named by the MCPServer's metadata.name;
Seats and Units give it per-seat values by that name.



_Appears in:_
- [MCPServer](#mcpserver)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `companyRef` _[CompanyReference](#companyreference)_ | companyRef names the Company this server belongs to. Immutable. |  | Required: \{\} <br /> |
| `enabled` _boolean_ | enabled runs the server. false turns it off and keeps it: the engine<br />starts no instance of it, the company's, a seat's or a box's, and grants<br />it to no seat, while this object, its access, and every Seat's and<br />Unit's spec.mcp and spec.sandbox.mcpServerRefs that name it stay as they<br />are, held to every rule they are held to now, for the day it is turned<br />back on. A<br />value it would be started with is then read by nothing, so one whose<br />Secret key holds an empty value is no failure; a Secret or key that<br />does not exist still holds the document, as every reference does.<br />Crewlet's `enabled`. | true | Optional: \{\} <br /> |
| `description` _string_ | description says what the server is for. Each agent's prompt lists<br />its tool servers by name before it shows any of their tools, and<br />prints this beside the name, so it is what tells an agent which server<br />to look in. One line of at most 200 characters, as Crewlet bounds it:<br />no control character, and neither of Unicode's line and paragraph<br />separators (U+2028, U+2029), which break a line too. Crewlet's<br />`description`. |  | MaxLength: 200 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `transport` _[MCPTransport](#mcptransport)_ | transport is how the engine reaches the server. Crewlet's `transport`. | Stdio | Enum: [Stdio HTTP] <br />Optional: \{\} <br /> |
| `shared` _boolean_ | shared launches one instance whose tools every agent seat the server<br />reaches (access) calls. false makes the server a template instead:<br />every agent seat it reaches gets an instance of its own, started with<br />the seat's values for it from its own and its unit's spec.mcp, which<br />is how each agent acts as itself on the server. A seat reached with no<br />such values gets one too, started with the server's own. spec.mcp holds<br />values and grants nothing. Crewlet's `shared`. | true | Optional: \{\} <br /> |
| `access` _[MCPServerAccess](#mcpserveraccess)_ | access is which agent seats the server reaches: whose turns are<br />offered its tools, from the one shared instance or, with shared<br />false, from an instance of the seat's own, and whose executor box a<br />spec.sandbox.mcpServerRefs entry may give it. Unset, every agent seat<br />of the company, one added later too. Set, exactly the seats it names;<br />set and empty (\{\}) reaches no seat, which Crewlet warns of, and a<br />shared server's one instance still starts (enabled false starts<br />nothing). A Seat's or a Unit's spec.mcp holds values for the seats a<br />server reaches and grants nothing: Crewlet refuses a Seat's spec.mcp<br />entry or spec.sandbox.mcpServerRefs entry for a server that does not<br />reach the seat, and a Unit's spec.mcp entry for one that reaches none<br />of the Unit's own agent seats, except an entry for a server named<br />github, gitlab, atlassian, jira or confluence, which Crewlet<br />reads itself. A server with seatCredentials, or one Crewlet recognises<br />by its command or address as reading a vendor's per-seat credential,<br />reaches the agent seats that are on at that vendor's integration<br />(spec.integrations.<vendor>.enabled) and takes no access. Crewlet's<br />`access`. |  | Optional: \{\} <br /> |
| `command` _string_ | command is the executable a Stdio server is launched with, as a process<br />of the engine's container, by the engine's user. It must be installed<br />in the engine image, and Crewlet's image ships no Python or Node.js<br />runtime (docs/guides/tool-servers.md). Crewlet's `command`, which it<br />passes on as written: it resolves no $\{NAME\} in it. |  | MaxLength: 1024 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `args` _string array_ | args are the executable's arguments. Crewlet's `args`, which it passes<br />on as written: it resolves no $\{NAME\} in them. |  | MaxItems: 64 <br />items:MaxLength: 4096 <br />Optional: \{\} <br /> |
| `env` _[MCPEnvVar](#mcpenvvar) array_ | env is the environment of a Stdio server's process, shared by every<br />instance; per-seat values belong in a Seat's or a Unit's spec.mcp,<br />which win over these. It is laid over the part of the engine's own<br />environment Crewlet hands a tool server: PATH, the locale, the TLS and<br />proxy variables and the engine user's HOME, among a few others<br />(docs/guides/tool-servers.md). Nothing else of the engine's<br />environment reaches the server: a variable the engine image sets with<br />ENV, or the class or the Company sets on the pod, reaches it only when<br />it is one of those, so every other variable the server reads is given<br />here. Crewlet's `env`, a credential position. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `url` _string_ | url is the endpoint of an HTTP server: https, or plain http only to a<br />host on no public network, since every request carries the server's<br />credentials. That is a loopback, private, link-local or shared (RFC<br />6598, where a tailnet addresses its machines) address, a one-label<br />name (a Service's own name in its namespace), localhost, or<br />a name under .localhost, .local (a Service's<br /><name>.<namespace>.svc.cluster.local), .home.arpa or .internal, judged<br />by what the address says, as Crewlet judges it. Read by one pattern<br />over the address rather than through url(), whose parses the API<br />server's cost budget for a rule cannot afford on an address this<br />long. Crewlet's `url`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `headers` _[MCPHeader](#mcpheader) array_ | headers are sent with every request to an HTTP server, shared by every<br />instance; per-seat values belong in a Seat's or a Unit's spec.mcp.<br />Header names are case-insensitive, so names must differ in more than<br />case. Crewlet's `headers`, a credential position. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `oauth` _[MCPOAuth](#mcpoauth)_ | oauth signs the company in to an HTTP server with OAuth, for a server<br />that takes no static token: the engine sends the access token it is<br />granted in the Authorization header of every request, and has a new<br />one before it runs out, on every pod that runs the server. Its grant<br />says how the engine is granted access. With AuthorizationCode, the<br />default, the engine registers at the server's authorization server as<br />its client says and a person signs in once from the server's page in<br />the engine's dashboard: until somebody signs in, and again once the<br />vendor refuses to renew the grant, the engine starts no instance of<br />the server and reports it as needing a sign-in, so its tools go<br />unserved, and a grant is sent only to the address it was issued for,<br />so a changed url waits for a sign-in at the new address. With<br />ClientCredentials the engine signs in as the company's own client, a<br />service identity, whenever it needs an access token: nobody signs in,<br />the server starts at once, and a vendor that refuses the client's<br />credentials fails the server's instances, which report the refusal.<br />One grant for the whole company, so only for a server whose shared is<br />true, and never beside an Authorization header in headers, which the<br />sign-in sends itself, nor beside a header named oauth.client_secret,<br />the key the engine's dashboard stores the client's secret under. No<br />executor's box is given such a server: a Seat's<br />spec.sandbox.mcpServerRefs naming it holds the company's document,<br />since a box is handed a server's credentials once, at its launch,<br />and cannot renew the access token, so the box reaches the server's<br />tools through its tool bridge instead. Crewlet's `oauth`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `optionalKeys` _string array_ | optionalKeys names the keys whose value may go missing: variables of env<br />(Stdio) or headers (HTTP), and the values every Seat and Unit gives the<br />server in spec.mcp, which land in the same environment or the same headers.<br />Crewlet starts a server only once every value it is started with has one, so<br />a value read from a Secret that does not exist, holds no such key or holds<br />an empty value keeps the server from starting. Under a key listed here, such<br />a value is left out instead, whole: the server starts without the variable,<br />or its requests go without the header, as Kubernetes starts a container<br />without an optional secretKeyRef. A missing Secret or key under one is then<br />no failure of the references of the object that gives the value, and holds<br />nothing back. Under the Enforce policy the operator also takes the value it<br />pushed for it out of the engine's secret store, and has the engine read the<br />store again whether or not the document can be applied, so the server is not<br />started again with a deleted Secret's value, but by a revision the engine<br />runs that reads the key as required (one from before the key was listed) or<br />whose reading the operator does not know (another document somebody else<br />activated), which keeps the value until the next document runs, and that one<br />is activated once with it and at once again without it; a Secret key that is<br />also read where it is required holds the document while it is missing, and<br />keeps the value it had in a revision the engine runs that requires it too<br />until the document applies. A Seat's or a Unit's value for a key replaces<br />the server's whole, so one that goes missing leaves the key out rather than<br />handing the server's own value back; and a provisioned value an Integration<br />mints for a seat is waited for whatever this says. Every entry must name a<br />key at least one value read from a Secret, or provisioned, is written under,<br />here or in a Seat's or a Unit's spec.mcp for this server: one under which<br />every value is a literal, which is never missing, or no value at all, leaves<br />nothing out and holds the document (ResolvedRefs=False with<br />OptionalKeyUnused), as Crewlet refuses it. A Stdio server's keys are<br />compared as written, an HTTP server's without case, as headers are.<br />Crewlet's `optional_keys`. |  | MaxItems: 32 <br />items:MaxLength: 128 <br />items:MinLength: 1 <br />items:Pattern: `^[A-Za-z0-9!#$%&'*+.^_\|~-]+$` <br />Optional: \{\} <br /> |
| `seatCredentials` _[MCPSeatCredential](#mcpseatcredential) array_ | seatCredentials declare which integration's per-seat credential the<br />server reads, and under which variable (Stdio) or header (HTTP), so<br />the engine gives each seat's instance that seat's own credential: the<br />one it minted for the seat's account, or the one the Seat hands in<br />for an integration it does not provision. Unset, a server the engine<br />recognises by its command or address (glab mcp serve, slack-mcp-server,<br />mcp-atlassian, GitHub's remote server) reads what the engine knows it<br />reads; a declaration replaces that. A shared server reads none. A server that reads one reaches the<br />agent seats that are on at its integration<br />(spec.integrations.<vendor>.enabled, where Jira and Confluence are<br />Atlassian's) and takes no access. Crewlet's `seat_credentials`. |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `toolPrefix` _string_ | toolPrefix is put in front of each of the server's tool names, to keep<br />them apart from another server's. Every harness puts a prefix of its<br />own in front of that before its model sees the tool, and a model takes<br />a tool name of at most 64 characters of letters, digits, _ and -, so<br />Crewlet offers a tool only where its prefixed name holds those alone<br />and is at most 50 characters long, what the longest such harness prefix<br />leaves; it never shortens one. A prefix of at most 49 leaves room for a<br />name. Crewlet's `tool_prefix`. |  | MaxLength: 49 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9_-]+$` <br />Optional: \{\} <br /> |
| `toolAnnotations` _[MCPToolAnnotations](#mcptoolannotations) array_ | toolAnnotations correct the hints individual tools advertise.<br />Crewlet's `tool_annotations`. |  | MaxItems: 128 <br />Optional: \{\} <br /> |
| `tools` _[MCPTools](#mcptools)_ | tools sets the level each of the server's tools runs at: default for<br />every tool, levels for one tool by the server's own name. A Blocked<br />tool is never offered to an agent, a call to a tool at Approve waits for<br />a person's answer, and a Seat's sandbox may list only a server whose<br />every tool runs at Allow. autoAcceptChanges accepts each change to the<br />server's tools without a review. Unset, a tool the server marks<br />read-only runs at Allow and every other tool at Approve, and each change<br />waits for a review. Crewlet's `tools`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `startupTimeoutSeconds` _integer_ | startupTimeoutSeconds bounds starting the server and the handshake,<br />and separately its first tool listing, so a start can take up to twice<br />it before Crewlet gives the server up. Unset takes Crewlet's default<br />of 120. Crewlet's `startup_timeout_seconds`. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `requestTimeoutSeconds` _integer_ | requestTimeoutSeconds bounds one tool call. Unset takes Crewlet's<br />default of 300. Crewlet's `request_timeout_seconds`. |  | Minimum: 1 <br />Optional: \{\} <br /> |


#### MCPServerStatus



MCPServerStatus is what the operator observed about an MCPServer.

_Validation:_
- MinProperties: 1

_Appears in:_
- [MCPServer](#mcpserver)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions are Accepted (the Company exists), ResolvedRefs (every<br />Secret key exists) and Applied (the server is in the revision the<br />engine runs). |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the metadata.generation this status describes. |  | Minimum: 1 <br />Optional: \{\} <br /> |


#### MCPToolAnnotations



MCPToolAnnotations corrects the behavioural hints one tool advertises. The
engine decides from them what a call does, such as whether it only reads
or acts outside the company. Each field maps onto Crewlet's
tool_annotations entry; unset keeps what the server says.



_Appears in:_
- [MCPServerSpec](#mcpserverspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `tool` _string_ | tool is the tool's name as the server publishes it, without any<br />prefix. |  | MaxLength: 128 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `readOnly` _boolean_ | readOnly marks a tool that changes nothing. Crewlet's `read_only`. |  | Optional: \{\} <br /> |
| `destructive` _boolean_ | destructive marks a tool whose effect cannot be undone. Crewlet's<br />`destructive`. |  | Optional: \{\} <br /> |
| `idempotent` _boolean_ | idempotent marks a tool that can be repeated safely. Crewlet's<br />`idempotent`. |  | Optional: \{\} <br /> |
| `openWorld` _boolean_ | openWorld marks a tool that reaches outside the company. Crewlet's<br />`open_world`. |  | Optional: \{\} <br /> |


#### MCPToolLevel

_Underlying type:_ _string_

MCPToolLevel is the level a tool of a server runs at. It maps onto Crewlet's
tool levels (Allow is `allow`, Approve `approve`, Blocked `blocked`): Allow
offers the tool to every agent the server reaches and runs each call, Approve
offers it and holds each call until a person allows or denies it, and Blocked
never offers it to an agent, which is then neither listed to nor callable by
any of them.

_Validation:_
- Enum: [Allow Approve Blocked]

_Appears in:_
- [MCPToolLevelEntry](#mcptoollevelentry)
- [MCPTools](#mcptools)

| Field | Description |
| --- | --- |
| `Allow` |  |
| `Approve` |  |
| `Blocked` |  |


#### MCPToolLevelEntry



MCPToolLevelEntry sets the level of one tool of a server. It maps onto one
key of Crewlet's tools.levels.



_Appears in:_
- [MCPTools](#mcptools)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `tool` _string_ | tool is the tool's name as the server lists it, before toolPrefix:<br />the name an operator reads off the server's listing, which stays the<br />same when the prefix changes. A name holds no space and no control<br />character, as no tool name does; a well-formed name the server does<br />not list blocks nothing, and Crewlet names it on the server's page. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[^\p\{Z\}\p\{Cc\}]+$` <br />Required: \{\} <br /> |
| `level` _[MCPToolLevel](#mcptoollevel)_ | level is the level the tool runs at. |  | Enum: [Allow Approve Blocked] <br />Required: \{\} <br /> |


#### MCPToolLimit



MCPToolLimit holds one tool of a server to a level. It maps onto one key of
an entry of Crewlet's `mcp_limits`, `tools`.



_Appears in:_
- [MCPLimit](#mcplimit)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `tool` _string_ | tool is the tool's name as the server lists it, before toolPrefix, as<br />the MCPServer's spec.tools.levels names it. A name holds no space and<br />no control character, as no tool name does. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[^\p\{Z\}\p\{Cc\}]+$` <br />Required: \{\} <br /> |
| `level` _[MCPLimitLevel](#mcplimitlevel)_ | level is the level the tool is held to. It runs at the stricter of this<br />and its own level on the MCPServer. |  | Enum: [Approve Blocked] <br />Required: \{\} <br /> |


#### MCPTools



MCPTools sets the level each tool of a server runs at, and whether a change
to its tools waits for a person's review. It maps onto Crewlet's tools. A
tool neither default nor levels sets starts at the level its hints give it
(toolAnnotations applied): Allow for a tool the server marks read-only,
Approve for every other, a tool with no hints included.

Crewlet never files a blocked tool, so no agent is offered, lists or calls
it, on the engine or from an executor's sandbox through the engine's bridge,
and it runs a call to a tool at Approve only once a person allows it: an
executor's run parks on the person's answer, and every other phase is
refused the call. A sandbox that lists the server in
spec.sandbox.mcpServerRefs would reach it whole, past the engine, so a Seat
may list only a server whose every tool runs at Allow (default Allow and no
other level): the operator reports any other listing on the Seat and holds
the document, as Crewlet refuses it.

_Validation:_
- MinProperties: 1

_Appears in:_
- [MCPServerSpec](#mcpserverspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `default` _[MCPToolLevel](#mcptoollevel)_ | default is the level of every tool levels does not name, a tool the<br />server adds later included. Unset, each such tool starts at the level<br />its hints give it: Allow for a tool the server marks read-only, Approve<br />for every other. Crewlet's `tools.default`. |  | Enum: [Allow Approve Blocked] <br />Optional: \{\} <br /> |
| `levels` _[MCPToolLevelEntry](#mcptoollevelentry) array_ | levels sets one tool's level each, by the server's own name for it.<br />Crewlet's `tools.levels`. At most 256, the most tools Crewlet lists of<br />one server. |  | MaxItems: 256 <br />MinItems: 1 <br />Optional: \{\} <br /> |
| `autoAcceptChanges` _boolean_ | autoAcceptChanges accepts each change the server makes to its tools (a<br />tool changed, added or removed) as soon as Crewlet lists it, audited as<br />accepted automatically with what moved, instead of holding the tool for<br />a person's review. Its tools can then change what they do unreviewed;<br />levels still decide every call. Unset is false. Crewlet's<br />`tools.auto_accept_changes`. |  | Optional: \{\} <br /> |


#### MCPTransport

_Underlying type:_ _string_

MCPTransport is how the engine reaches a tool server. It maps onto
Crewlet's mcp_servers[].transport (Stdio is `stdio`, HTTP is `http`).

_Validation:_
- Enum: [Stdio HTTP]

_Appears in:_
- [MCPServerSpec](#mcpserverspec)

| Field | Description |
| --- | --- |
| `Stdio` | MCPTransportStdio launches the server as a process next to the engine<br />and speaks to it over its standard input and output. The command must<br />exist in the engine image.<br /> |
| `HTTP` | MCPTransportHTTP connects to a remote server over Streamable HTTP.<br /> |


#### ManagedKind

_Underlying type:_ _string_

ManagedKind is the kind of object a seat manages.

_Validation:_
- Enum: [Seat Unit]

_Appears in:_
- [ManagedReference](#managedreference)

| Field | Description |
| --- | --- |
| `Seat` | ManagedKindSeat is a single Seat.<br /> |
| `Unit` | ManagedKindUnit is every seat of a Unit and of the units below it.<br /> |


#### ManagedReference



ManagedReference names a Seat or a Unit, in the referring Seat's namespace,
that a seat manages.



_Appears in:_
- [SeatSpec](#seatspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `kind` _[ManagedKind](#managedkind)_ | kind is the kind of object named. | Seat | Enum: [Seat Unit] <br />Optional: \{\} <br /> |
| `name` _string_ | name is the object's metadata.name. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### ManagementPolicy

_Underlying type:_ _string_

ManagementPolicy says who owns a company's live document.

_Validation:_
- Enum: [Enforce Observe Seed]

_Appears in:_
- [ConfigSettings](#configsettings)

| Field | Description |
| --- | --- |
| `Enforce` | ManagementPolicyEnforce makes the operator the document's only<br />writer. The engine refuses every other credential a change to the<br />document (403 config_managed), the published access token and a person<br />signed in at its dashboard included, and its dashboard shows the<br />document read-only; a revision made some other way all the same (the<br />engine's own writes, or one made before the data pod restarted onto the<br />policy) is reported and overwritten.<br /> |
| `Observe` | ManagementPolicyObserve renders and compares, and never writes; a<br />difference is reported only. The engine's own users may change the<br />document.<br /> |
| `Seed` | ManagementPolicySeed writes the document once, into an engine that<br />has none, and then leaves it to the engine and its dashboard, whose<br />users may change it. Changes to the Company's children are ignored<br />afterwards and say so in their status.<br /> |


#### MetaAdsIdentity

_Underlying type:_ _string_

MetaAdsIdentity is whose identity a seat's Meta Ads calls go as, which Meta
records against each one. It maps onto Crewlet's identity (Own `own`,
Company `company`). Own is the seat's own system user, which the engine
makes with the company's admin token, or a person makes in Business
settings; the engine checks it before keeping it and on every pass, and
until it keeps one the seat reads Needs you on its dashboard. Company is the
company's system user.

_Validation:_
- Enum: [Own Company]

_Appears in:_
- [MetaAdsSeatIntegration](#metaadsseatintegration)

| Field | Description |
| --- | --- |
| `Own` |  |
| `Company` |  |


#### MetaAdsIntegration



MetaAdsIntegration connects a company's Meta ad accounts through Meta's
Marketing API, with the company's own Meta app. The engine holds one system
user's tokens from that app and makes every call for the agents through
Crewlet's own tools. No seat holds a token and no account is made for one,
so the Integration's provisioning stays unset. It maps onto Crewlet's
integrations.meta_ads, which it turns on. Meta delivers nothing to the
engine: the Integration has no webhook.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `approverRefs` _[LocalObjectReference](#localobjectreference) array_ | approverRefs name the Human Seats asked first about a spend,<br />something customers see or an account change an agent asks for. Only<br />an administrator answers, at a fresh sign-in; unset asks every<br />administrator. Crewlet's `approvers`, which names a Seat by its handle;<br />the engine's dry run refuses an Agent seat. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `appID` _string_ | appID is the company's own Meta app's ID, its digits: a Business app<br />with the Marketing API product, whose tokens the engine holds.<br />Crewlet's `app_id`. |  | MaxLength: 20 <br />MinLength: 1 <br />Pattern: `^[0-9]+$` <br />Required: \{\} <br /> |
| `appSecretSecretRef` _[SecretKeyReference](#secretkeyreference)_ | appSecretSecretRef is the Secret key holding the app's secret, from<br />its Basic settings. Every call carries a proof made with it, so turn<br />on Require App Secret in the app's Advanced settings. Crewlet's<br />`app_secret`, a credential position. |  | Required: \{\} <br /> |
| `readTokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | readTokenSecretRef is the Secret key holding the token of the app's<br />Employee system user with ads_read and no permission that writes,<br />which every read goes through. Crewlet's `read_token`, a credential<br />position. |  | Required: \{\} <br /> |
| `operateTokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | operateTokenSecretRef is the Secret key holding the same system user's<br />token with ads_management, for the changes agents make at once and the<br />spend and public acts an administrator allows. Unset, agents read<br />only. Crewlet's `operate_token`, a credential position. |  | Optional: \{\} <br /> |
| `adminTokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | adminTokenSecretRef is the Secret key holding the same system user's<br />token with business_management, used only for an account change an<br />administrator allows (users, assets, catalogs, deletes), never for a<br />read or a change made at once. Crewlet's `admin_token`, a credential<br />position. |  | Optional: \{\} <br /> |
| `adminSystemUserTokenSecretRef` _[SecretKeyReference](#secretkeyreference)_ | adminSystemUserTokenSecretRef is the Secret key holding the token of<br />the business's Admin system user, from the same app, with<br />business_management. The engine uses it only to make each agent's own<br />Employee system user (a Seat with identity Own), assign it the Seat's<br />ad accounts, and mint, renew and revoke its token, never for an<br />agent's call. Needs businessID. Unset, a person makes each agent's<br />system user in Business settings. Crewlet's<br />`admin_system_user_token`, a credential position. |  | Optional: \{\} <br /> |
| `businessID` _string_ | businessID is the business portfolio's ID, its digits. When set, the<br />system user's ad accounts are read as this business's, and agents'<br />own system users are made in it. Crewlet's `business_id`. |  | MaxLength: 20 <br />MinLength: 1 <br />Pattern: `^[0-9]+$` <br />Optional: \{\} <br /> |
| `adAccounts` _string array_ | adAccounts are the IDs of the ad accounts agents may be given, each<br />act_ and its digits, or its digits alone, which Crewlet reads as act_<br />and them; every Seat's adAccounts are among them. Unset is every ad<br />account the system user is assigned. Crewlet's `ad_accounts`. |  | MaxItems: 200 <br />items:MaxLength: 24 <br />items:MinLength: 1 <br />items:Pattern: `^(act_)?[0-9]\{1,20\}$` <br />Optional: \{\} <br /> |
| `spend` _[GrowthSpend](#growthspend)_ | spend caps each ad account's daily capacity, in its own currency,<br />naming each ad account as act_ and its digits. An ad account without<br />both caps refuses every spend act. Crewlet's `spend`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### MetaAdsLevel

_Underlying type:_ _string_

MetaAdsLevel is what a seat may do through the engine's Meta Ads tools on
its ad accounts, least access first. It maps onto Crewlet's level (Read
`read`, Operate `operate`, Administer `administer`). Read reads ad accounts,
campaigns, ad sets, ads, creatives, audiences and insights; Operate adds, at
once, a change that raises no spend and shows nobody anything new (a pause,
a lowered budget or bid, a change nothing serves yet), and asking an
administrator for any spend or anything customers see; Administer adds
asking for account changes and deletes.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [MetaAdsSeatIntegration](#metaadsseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### MetaAdsSeatIntegration



MetaAdsSeatIntegration is a seat's access to Meta Ads. It maps onto
Crewlet's role integrations.meta_ads and needs the company's Meta Ads
Integration. The seat holds no token: the engine makes each call the seat
asks for as the company's system user or, with identity Own, as the seat's
own, within its level and ad accounts, and holds a spend, something
customers see or an account change for an administrator.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat may use Meta Ads through the engine's<br />tools. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[MetaAdsLevel](#metaadslevel)_ | level is what the seat may do on its ad accounts. Unset is Read.<br />Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |
| `adAccounts` _string array_ | adAccounts are the IDs of the ad accounts the seat may touch, each<br />act_ and its digits, or its digits alone, which Crewlet reads as act_<br />and them; each once, in either spelling. They are among the<br />Integration's adAccounts where it lists them: the engine's dry run<br />refuses another. Required while the seat is on. Crewlet's<br />`ad_accounts`. |  | MaxItems: 200 <br />items:MaxLength: 24 <br />items:MinLength: 1 <br />items:Pattern: `^(act_)?[0-9]\{1,20\}$` <br />Optional: \{\} <br /> |
| `businessResources` _boolean_ | businessResources lets the seat reach, within its level, what no ad<br />account owns (the business portfolio, Pages, Instagram accounts,<br />pixels, catalogs, apps, billing), and name it in a change. Unset is<br />false. Crewlet's `business_resources`. |  | Optional: \{\} <br /> |
| `identity` _[MetaAdsIdentity](#metaadsidentity)_ | identity is whose identity the seat's calls go as: Own, its own system<br />user, or Company, the company's system user. Unset is Company.<br />Crewlet's `identity`. |  | Enum: [Own Company] <br />Optional: \{\} <br /> |


#### ModuleIntegration



ModuleIntegration connects one of the company's modules to an account at its
app.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the module this connects, by its name in the Company's<br />spec.modules. |  | MaxLength: 40 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9]*(_[a-z0-9]+)*$` <br />Required: \{\} <br /> |
| `connection` _string_ | connection is what the company calls this connection. Unset is the<br />module's own name. A second account at the same app is a second<br />Integration with a connection of its own. Seats name it under<br />spec.integrations.modules, its events arrive at<br />/webhooks/<connection>, and its tools are called <connection>_<tool>. |  | MaxLength: 40 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9]*(_[a-z0-9]+)*$` <br />Optional: \{\} <br /> |
| `settings` _[ModuleSetting](#modulesetting) array_ | settings are the answers to the module's form. One that is still<br />missing is no fault: some apps show their key only once they have the<br />connection's address. |  | MaxItems: 64 <br />Optional: \{\} <br /> |
| `approverRefs` _[LocalObjectReference](#localobjectreference) array_ | approverRefs name the Human Seats asked first about a call the module<br />holds for an administrator's yes. Only an administrator answers one;<br />unset asks every administrator. Crewlet's `approvers`. |  | MaxItems: 32 <br />Optional: \{\} <br /> |


#### ModuleSeatIntegration



ModuleSeatIntegration is one agent's part in a connected module.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `connection` _string_ | connection is the connection's name: the Integration's<br />module.connection, or its module.name where it gives none. |  | MaxLength: 40 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9]*(_[a-z0-9]+)*$` <br />Required: \{\} <br /> |
| `enabled` _boolean_ | enabled turns the agent on or off there. |  | Required: \{\} <br /> |
| `level` _string_ | level is what the agent may do there: one of the levels the module<br />has. Unset is the module's first, which is the least. |  | MaxLength: 200 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `scope` _string array_ | scope is what the agent is narrowed to, where the module has a scope,<br />such as the projects it may work on. Unset is what the module says an<br />agent without one reaches. |  | MaxItems: 500 <br />items:MaxLength: 256 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `settings` _[ModuleSetting](#modulesetting) array_ | settings answer what the module asks about each agent. A secretKeyRef<br />here is the agent's own credential: it is never in the company<br />document. The operator hands it to the engine, which checks at the app<br />whose it is before it keeps it, and the Seat says what the engine<br />answered. |  | MaxItems: 64 <br />Optional: \{\} <br /> |


#### ModuleSeatStatus



ModuleSeatStatus is the last answer the engine gave about the credentials a
Seat gives one connected module.



_Appears in:_
- [SeatIntegrationsStatus](#seatintegrationsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `connection` _string_ | connection is the connection's name. |  | MaxLength: 40 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `observed` _string_ | observed identifies the Secrets' versions that were handed over: a hash<br />of their names, keys, UIDs and resource versions, and of no value. |  | MaxLength: 64 <br />MinLength: 64 <br />Pattern: `^[a-f0-9]\{64\}$` <br />Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the Seat's metadata.generation then. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `askedAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | askedAt is when the engine answered. |  | Optional: \{\} <br /> |
| `storedAs` _string array_ | storedAs are the names the engine keeps the credentials under, once it<br />took them. |  | MaxItems: 64 <br />items:MaxLength: 512 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `reason` _string_ | reason is why it did not: CredentialRefused or AppUnanswered. |  | MaxLength: 64 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `message` _string_ | message is the engine's account of it. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### ModuleSetting



ModuleSetting is the answer to one question of a module's form. The module
says which there are and what each may hold: the engine's dry run refuses an
answer that doesn't fit, at the object that gives it.



_Appears in:_
- [ModuleIntegration](#moduleintegration)
- [ModuleSeatIntegration](#moduleseatintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the setting's name, as the module's form has it. |  | MaxLength: 40 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9]*(_[a-z0-9]+)*$` <br />Required: \{\} <br /> |
| `text` _string_ | text answers a question for words, an address or one of the module's<br />choices. A $\{NAME\} in it, or in list, keeps the object from being<br />applied: name a credential through secretKeyRef. |  | MaxLength: 4096 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `toggle` _boolean_ | toggle answers a question that is on or off. |  | Optional: \{\} <br /> |
| `list` _string array_ | list answers a question for several texts. |  | MaxItems: 200 <br />MinItems: 1 <br />items:MaxLength: 512 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `seatRef` _[LocalObjectReference](#localobjectreference)_ | seatRef answers a question for one of the company's agents with an<br />Agent Seat. |  | Optional: \{\} <br /> |
| `secretKeyRef` _[SecretKeyReference](#secretkeyreference)_ | secretKeyRef answers a question for a credential with a Secret key. |  | Optional: \{\} <br /> |


#### ModuleSettings



ModuleSettings is where each company's data pod looks for the integrations
its Integrations page offers to install: Crewlet's Tier A `modules`. What a
company installed is in its own document and needs none of this. A seat pod
offers none.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `store` _string_ | store is the container registry address of the signed list of modules<br />on offer, or none to offer no list: a module is then installed by its<br />address or as a file. Unset is Crewlet's own list,<br />ghcr.io/crewlet/integrations/store. Name a copy of it where the pods<br />cannot reach that; the copy keeps its signature, which the engine<br />checks. Crewlet's modules.store. |  | MaxLength: 512 <br />MinLength: 1 <br />Pattern: `^(none\|[a-z0-9]([a-z0-9-]*[a-z0-9])?(\.[a-z0-9]([a-z0-9-]*[a-z0-9])?)+(:[0-9]\{1,5\})?/[a-z0-9]+((\.\|_\|__\|-+)[a-z0-9]+)*(/[a-z0-9]+((\.\|_\|__\|-+)[a-z0-9]+)*)*(:[A-Za-z0-9_][A-Za-z0-9._-]\{0,127\})?)$` <br />Optional: \{\} <br /> |


#### NamespacedSecretEnvVar



NamespacedSecretEnvVar is a named credential an EngineClass gives, delivered
as an environment variable whose value is read from a Secret in a namespace
the platform controls, such as a platform model provider's key. Like
SecretEnvVar it takes no literal value, and like NamespacedSecretKeyReference
it is used only by the cluster-scoped EngineClass.



_Appears in:_
- [PlatformLLMProvider](#platformllmprovider)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the variable's name. It may not be one bash or dash keeps for<br />itself, such as UID, RANDOM or SHLVL: not every box's shell would hand<br />a run's commands the value (Crewlet's envref.Exported). |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z_][A-Za-z0-9_]*$` <br />Required: \{\} <br /> |
| `valueFrom` _[NamespacedSecretValueSource](#namespacedsecretvaluesource)_ | valueFrom is the Secret key the value is read from. |  | Required: \{\} <br /> |


#### NamespacedSecretKeyReference



NamespacedSecretKeyReference selects one key of a Secret in a named
namespace. Only the cluster-scoped EngineClass uses it: a platform-owned
value (a managed LLM key, telemetry headers) lives in a namespace the
platform controls rather than in each tenant's. The value itself still
reaches every tenant that runs with it (see the field that references
it); the namespace keeps tenants from the platform's Secret, not from the
value.



_Appears in:_
- [NamespacedSecretValueSource](#namespacedsecretvaluesource)
- [PlatformLLMProviderAuth](#platformllmproviderauth)
- [TelemetrySettings](#telemetrysettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `namespace` _string_ | namespace is the namespace the Secret is in. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `name` _string_ | name is the metadata.name of the Secret. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `key` _string_ | key is the key within the Secret's data. |  | MaxLength: 253 <br />MinLength: 1 <br />Pattern: `^[-._a-zA-Z0-9]+$` <br />Required: \{\} <br /> |




#### NamespacedSecretValueSource



NamespacedSecretValueSource says where a value set by the cluster-scoped
EngineClass comes from: a Secret in a namespace the platform controls.



_Appears in:_
- [ClassEnvVar](#classenvvar)
- [NamespacedSecretEnvVar](#namespacedsecretenvvar)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretKeyRef` _[NamespacedSecretKeyReference](#namespacedsecretkeyreference)_ | secretKeyRef selects the Secret key that holds the value. |  | Required: \{\} <br /> |


#### NetworkPolicyEgress



NetworkPolicyEgress is where the engine may connect to, beyond DNS and
its own namespace.

_Validation:_
- MinProperties: 1

_Appears in:_
- [BoxPodsSettings](#boxpodssettings)
- [NetworkPolicySettings](#networkpolicysettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `exceptCIDRs` _string array_ | exceptCIDRs are address blocks the engine may not reach, besides the<br />cloud metadata endpoints. List the cluster's pod, Service and node<br />networks here: a NetworkPolicy has no other way to tell an address in<br />the cluster from one outside it, and without them an engine reaches<br />other tenants' pods, the Kubernetes API server and the nodes. Each is<br />a canonical IPv4 or IPv6 CIDR, narrower than the whole address space. |  | MaxItems: 32 <br />MinItems: 1 <br />items:MaxLength: 43 <br />Optional: \{\} <br /> |
| `to` _[NetworkPolicyPeer](#networkpolicypeer) array_ | to are pods in the cluster the engine may reach although<br />exceptCIDRs covers them: an in-cluster model gateway, the telemetry<br />collector, an object store. |  | MaxItems: 16 <br />MinItems: 1 <br />Optional: \{\} <br /> |


#### NetworkPolicyMode

_Underlying type:_ _string_

NetworkPolicyMode is whether the operator restricts traffic to the engine.

_Validation:_
- Enum: [Isolated None]

_Appears in:_
- [NetworkPolicySettings](#networkpolicysettings)

| Field | Description |
| --- | --- |
| `Isolated` | NetworkPolicyIsolated admits traffic to the engine's API port only<br />from the operator's pods, from the namespaces the Gateway proxies or<br />Ingress controller of the class's API route run in<br />(gateway.proxyNamespaces, ingress.controllerNamespaces), and from the<br />class's apiConsumers; to its public port only from where the webhooks'<br />route arrives from (the same fields of exposure.webhooks, or<br />webhooks.external.forwarders); and<br />lets the engine connect only as networkPolicy.egress says. It needs a<br />CNI that enforces NetworkPolicy, egress included.<br /> |
| `None` | NetworkPolicyNone creates no NetworkPolicy.<br /> |


#### NetworkPolicyPeer



NetworkPolicyPeer is the pods its podSelector selects in the namespaces
its namespaceSelector selects, as a NetworkPolicy peer that sets both.



_Appears in:_
- [BoxPodsSettings](#boxpodssettings)
- [ExternalExposure](#externalexposure)
- [NetworkPolicyEgress](#networkpolicyegress)
- [NetworkPolicySettings](#networkpolicysettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `namespaceSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#labelselector-v1-meta)_ | namespaceSelector selects namespaces by their labels; an empty one<br />selects every namespace. Select a namespace by name with the label<br />kubernetes.io/metadata.name, which the API server sets on every<br />namespace. |  | Required: \{\} <br /> |
| `podSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#labelselector-v1-meta)_ | podSelector selects pods in those namespaces by their labels. Unset<br />selects every pod in them. |  | Optional: \{\} <br /> |


#### NetworkPolicySettings



NetworkPolicySettings is the NetworkPolicy the operator puts around each
company's engine pods.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mode` _[NetworkPolicyMode](#networkpolicymode)_ | mode is whether the operator restricts the engine's traffic. | Isolated | Enum: [Isolated None] <br />Optional: \{\} <br /> |
| `apiConsumers` _[NetworkPolicyPeer](#networkpolicypeer) array_ | apiConsumers are the pods admitted to the engine's API port besides<br />the operator and the Gateway proxies or Ingress controller of the<br />class's API route, and to nothing else of the engine (the public<br />port, which the webhooks reach, admits only where they arrive from):<br />the platform's own components (a control plane, a dashboard) that<br />call the engines of this class's companies. Each holds an access<br />token, which the engine still requires. |  | MaxItems: 16 <br />MinItems: 1 <br />Optional: \{\} <br /> |
| `egress` _[NetworkPolicyEgress](#networkpolicyegress)_ | egress narrows where the engine may connect to. The engine runs code<br />the tenant supplies in its pod (stdio MCP servers, harnesses, and<br />what its agents have them do), so under Isolated its pods may reach<br />DNS, the pods of their own namespace, and every address outside the<br />cluster except the cloud metadata endpoints (169.254.169.254,<br />fd00:ec2::254), which hand out the node's credentials. What else is in<br />the cluster is unreachable only if listed in exceptCIDRs. A seat's<br />Direct executor run is a process of the engine pod, so it egresses<br />under this policy, its box's setup commands included: its vendor, its<br />code host and the package registries it installs from are reached<br />from the pod; it calls its tools and sends its traces to its own pod's<br />listener on loopback, which no policy polices. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### ObjectBackend

_Underlying type:_ _string_

ObjectBackend is where a company's files are kept. It maps onto Crewlet's
store.objects.backend (NATS is `nats`, S3 is `s3`).

_Validation:_
- Enum: [NATS S3]

_Appears in:_
- [ObjectSettings](#objectsettings)

| Field | Description |
| --- | --- |
| `NATS` | ObjectBackendNATS keeps files in a bucket on the company's own event<br />stream, on the data volume.<br /> |
| `S3` | ObjectBackendS3 keeps files in an S3-compatible bucket.<br /> |


#### ObjectSettings



ObjectSettings is where a class's companies keep their files.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `backend` _[ObjectBackend](#objectbackend)_ | backend is where files are kept. Changing it does not move existing<br />files. | NATS | Enum: [NATS S3] <br />Optional: \{\} <br /> |
| `s3` _[S3BucketSettings](#s3bucketsettings)_ | s3 is the bucket, for backend S3. |  | Optional: \{\} <br /> |


#### OperateSettings



OperateSettings grants the operator a company engine's operate routes, which
read how the company runs and write its backups, drain and limits, and never
read its work: Crewlet's operate block
(https://github.com/crewlet/crewlet/blob/main/docs/guides/operate.md). The
operator mints one credential per company, in the Secret <company>-operate
beside the engine, or, where the class's accessToken is None, in the Secret
<company namespace>.<company>-operate in the operator's own namespace, under
the key credential (OperateCredentialKey), and writes only its SHA-256 into
the data pods' crewlet.yaml, so that file opens nothing. A seat pod serves no
operate route.



_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `allowedSources` _string array_ | allowedSources are the address blocks the operator's pods call the<br />engine from, as the engine sees the caller. List the narrowest blocks<br />that hold only the operator's pods (their node pool's pod range, say),<br />never the whole pod network, which holds the data pod itself, whose tool<br />servers and sandbox runs reach its API at its own address, and under<br />networkPolicy mode None every workload of the cluster. The engine<br />answers every other caller as if the routes were not served. Crewlet's<br />operate.allowed_sources. |  | MaxItems: 16 <br />MinItems: 1 <br />items:MaxLength: 43 <br />Required: \{\} <br /> |


#### PlatformLLMProvider



PlatformLLMProvider is a model the platform offers to every Company of a
class that sets spec.llm.usePlatformProviders: a harness, as a tenant's
own LLMProvider is, signed in with a key whose Secret lives in a namespace
the platform controls and is pushed into the secret store of each opted-in
company's engine.

That store is the tenant's to read: the engine's API reveals any value in
it to whoever holds the company's access token (status.apiAccessSecretRef
of the Company), and code the tenant runs in the engine's pod can open it
with the keyring the pod holds. So every opted-in tenant can read these
keys. Offer keys you would give each of them: one per tenant, or the
per-tenant virtual keys of an LLM gateway, never the platform's own.

It signs its harness in with a key and nothing else: auth mode APIKey for a harness
Crewlet hands a key to; auth mode Env, whose env signs the harness in alone,
such as a ClaudeCode provider on the platform's gateway with the token it
issued the tenant in ANTHROPIC_AUTH_TOKEN, or a Copilot provider on a GitHub
token in GH_TOKEN or GITHUB_TOKEN; or, for Hermes, Pi and OpenCode,
which read their model provider's key from that provider's own variable,
the key in env. A
subscription's headless token or login is one account's, which every tenant
of the class would share: it belongs on a tenant's own LLMProvider. The
phases it serves in the engine's pod keep their per-seat homes on the data
volume under /var/lib/crewlet/llm-harness-platform/<name>, apart from every
tenant's loginName.

A ClaudeCode, Codex, QwenCode, OpenCode, Copilot,
Grok, MuseCode, KimiCode, Hermes, Pi or AntigravityCLI platform provider may also be the member a seat's
executor launches on, its harness's own run, on the tenant's engine pod
that holds the seat: its key is then in that pod, where the tenant reads it already.
That run gets its whole env, as of an LLMProvider's, so a
ClaudeCode platform provider whose env points it at the platform's gateway
(ANTHROPIC_BASE_URL) runs its seats'
executors through the gateway too, with the key it issued. Its rules are an
LLMProvider's that apply to such a provider, each with the same message's
start, and hold to the same engine.



_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the provider's name. Seats and the Company's model order refer<br />to it with kind PlatformLLMProvider. It may not be default, which<br />Crewlet would run every chainless seat of every opted-in company on,<br />whatever the company's own order says. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br />Required: \{\} <br /> |
| `harness` _[Harness](#harness)_ | harness is which harness to drive: the vendor's own command-line tool<br />that runs the model. The model is written as this harness reads it, and a seat's executor<br />run on the provider is handed it unchanged: OpenCode reads<br />`<provider>/<model>`, such as `anthropic/claude-sonnet-5`. Only<br />ClaudeCode, Codex, QwenCode, OpenCode, Copilot,<br />Grok, MuseCode, KimiCode, Hermes, Pi and AntigravityCLI run a seat's executor; every harness serves a seat's<br />other phases. Crewlet's `harness`<br />(providers.llm.<name>.harness). |  | Enum: [ClaudeCode Codex QwenCode OpenCode Copilot Grok MuseCode KimiCode Hermes Pi AntigravityCLI] <br />Required: \{\} <br /> |
| `model` _string_ | model is the model the harness runs, in the harness's own grammar: an alias<br />or an id for ClaudeCode (`sonnet`, `claude-opus-5-5`), an OpenAI id<br />for Codex, `<provider>/<model>` for OpenCode. Crewlet's `model`.<br />Crewlet trims it of white space and refuses a provider with nothing<br />left, as naming no model. |  | MaxLength: 256 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `timeoutSeconds` _integer_ | timeoutSeconds bounds one stretch of the harness's model work, wall clock,<br />with no call of a seat's tool in flight: from the harness's launch, or the<br />answer to its last tool call, to its next tool call or its end, the<br />model's answer and the harness's own retries in it. It is not a bound on<br />a run of the harness, which asks the model many times and calls the<br />seat's tools between: a tool call stops the clock however long it<br />takes (a slow tool server), and the next stretch starts afresh. Unset<br />takes Crewlet's default of 600, the ceiling Anthropic documents for one<br />answer of a current Claude model at its full output. A timeout is<br />retryable, so a seat's chain moves on to its next provider. It bounds<br />the phases the harness runs in the engine's process (the reviewer and<br />intake); a seat's executor run on the provider, its harness's own run in<br />a box, is not on this clock: its rounds are capped only where the<br />Company's spec.sandbox.defaultMaxTurns or the Seat's<br />spec.sandbox.maxTurns sets a cap.<br />Crewlet's `timeout_seconds`. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `maxConcurrent` _integer_ | maxConcurrent is how many of the provider's harness processes run at once<br />in each engine pod; each takes 120 to 630 MiB of the pod's memory,<br />OpenCode's at the top of that range (docs/guides/harnesses.md). One<br />process lives for a whole run of the harness, many model requests and<br />tool calls long, and holds its place for all of it, so this is also<br />how many seats' runs the provider has going at once in a pod: a run<br />past it waits for a place. A model call made on the same provider<br />from inside one of a run's tool calls (an auxiliary pass the tool<br />makes) borrows the run's place rather than wait for another, which the<br />runs holding every place could leave it waiting for forever. Unset takes<br />Crewlet's default of 4. A seat's executor run takes none: it is a<br />process of its own box, which a pod starts only where it has room for<br />it. Crewlet's `max_concurrent`. |  | Maximum: 64 <br />Minimum: 1 <br />Optional: \{\} <br /> |
| `webTools` _[HarnessWebTools](#harnesswebtools)_ | webTools is whether the harness keeps its own web tools in the seats'<br />runs. Unset is Allowed, every seat's default. Ask Crewlet's runs of the<br />provider (spec.assistant.model) do not read it: a turn has the web tools<br />off and a search has the harness's web search alone.<br />Denied is refused for a harness Crewlet cannot run with the web off: it<br />takes ClaudeCode, Codex, OpenCode, Copilot, KimiCode, Pi or<br />AntigravityCLI. Crewlet's `overrides.web_tools`. |  | Enum: [Allowed Denied] <br />Optional: \{\} <br /> |
| `effort` _string_ | effort is how hard the model reasons, in the harness's own levels; unset<br />runs the harness's default. Crewlet's `effort`. |  | MaxLength: 16 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `workflows` _boolean_ | workflows turns on the harness's own multi-agent workflows, a script<br />that starts many agents at once, in the seats' executor runs on the<br />provider; unset or false leaves them off, since one call can spend what<br />many runs do. Crewlet turns on ClaudeCode's and Copilot's and refuses the<br />setting on every other harness. It refuses it too while a Seat whose chain can launch on<br />the provider has no round cap (its spec.sandbox.maxTurns, else the<br />Company's spec.sandbox.defaultMaxTurns): the cap is all that holds a<br />workflow's agents. Crewlet's `workflows`. |  | Optional: \{\} <br /> |
| `auth` _[PlatformLLMProviderAuth](#platformllmproviderauth)_ | auth is how the harness signs in. Crewlet's `auth`. |  | MinProperties: 1 <br />Required: \{\} <br /> |
| `env` _[NamespacedSecretEnvVar](#namespacedsecretenvvar) array_ | env is extra environment of the harness, as an LLMProvider's spec.env is,<br />each value read from a Secret in a namespace the platform controls:<br />the model provider's key Hermes, Pi or OpenCode signs in with, the<br />address of the platform's gateway a harness reads from its environment<br />(ClaudeCode's ANTHROPIC_BASE_URL), or, under auth mode Env, the token<br />that gateway issued the tenant (ANTHROPIC_AUTH_TOKEN), for every phase<br />the provider serves. ClaudeCode's sign-in names (ANTHROPIC_AUTH_TOKEN<br />and the CLAUDE_CODE_USE_* switches) and Copilot's (GH_TOKEN and<br />GITHUB_TOKEN) are refused under every other mode. A seat's executor<br />run on the provider gets all of it, beneath the Seat's own<br />spec.sandbox.env, on the tenant's engine pod, the gateway's address<br />included.<br />Crewlet's `env`, a credential position. |  | MaxItems: 16 <br />Optional: \{\} <br /> |


#### PlatformLLMProviderAuth



PlatformLLMProviderAuth is how a platform provider signs its harness in. It maps
onto the `auth` of a Crewlet providers.llm entry, as an LLMProvider's
HarnessAuth does, without the subscription's headless token and credential
bundle, which are one account's.

_Validation:_
- MinProperties: 1

_Appears in:_
- [PlatformLLMProvider](#platformllmprovider)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mode` _[HarnessAuthMode](#harnessauthmode)_ | mode is how the harness signs in: APIKey, with apiKeySecretRef; Env, which<br />signs the harness in with env alone, as an LLMProvider's auth mode Env<br />does; or Subscription, which signs Hermes, Pi or OpenCode in with its<br />model provider's key in env. Unset is Subscription. Crewlet's `mode`. |  | Enum: [Subscription APIKey Env] <br />Optional: \{\} <br /> |
| `apiKeySecretRef` _[NamespacedSecretKeyReference](#namespacedsecretkeyreference)_ | apiKeySecretRef is the Secret key holding the API key auth mode<br />APIKey hands the harness, in the key variable Crewlet's profile for it<br />names. Crewlet's `api_key`, a credential position. |  | Optional: \{\} <br /> |


#### PlatformMailSettings



PlatformMailSettings has each company's engine hand the mail it sends on
the platform's behalf (an invitation, say) to a relay the platform runs,
rather than send it itself. The operator mints a key for each company,
gives it to the engine (Crewlet's platform_mail) and publishes it to the
relay in a Secret of the relay's namespace, so the relay can tell which
company each mail is from.



_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `url` _string_ | url is where each company's engine posts its platform mail, signed<br />with its company's key: Crewlet's platform_mail.url. The data pods<br />must reach it: under networkPolicy mode Isolated, name the relay's<br />pods in networkPolicy.egress.to. Every link a mail carries is built on<br />where people reach the company, so each company must be reached over<br />https on the default port, or its pods are held back. |  | MaxLength: 2048 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `allowedLinkDomains` _string array_ | allowedLinkDomains are the domains each company of the class may be<br />reached under: the host of its status.endpoints.dashboardBaseURL, which<br />every link a mail carries is built on and the relay accepts links to,<br />must be one of them or end in a dot and one of them. Whoever writes a<br />Company chooses that address, so the class bounds it: a company outside<br />them gets no key, and its pods are held back as they are. Each is a<br />domain of at least two labels whose last is not a number. |  | MaxItems: 16 <br />MinItems: 1 <br />items:MaxLength: 253 <br />items:Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?\.)+[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br />Required: \{\} <br /> |
| `keysNamespace` _string_ | keysNamespace is the relay's namespace. The operator keeps a Secret<br />there for each company, named <company namespace>.<company name> and<br />labelled crewlet.ai/notification-keys=true, that holds the keys the<br />relay accepts from the company, and deletes it with the Company. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br />Required: \{\} <br /> |
| `keyRotationSeconds` _integer_ | keyRotationSeconds is how long a company's engine signs with one key<br />before the operator rotates it. A rotation adds the new key to the<br />relay's Secret, gives it to the engine five minutes later, which<br />restarts the company's data pods, and removes the old key an hour<br />after every data pod runs with the new one. Unset, a key is replaced<br />only when its entry leaves the relay's Secret. |  | Minimum: 86400 <br />Optional: \{\} <br /> |


#### PreflightMode

_Underlying type:_ _string_

PreflightMode is whether an engine image is validated before a Company's
data pods move to it.

_Validation:_
- Enum: [Required Disabled]

_Appears in:_
- [EngineSettings](#enginesettings)

| Field | Description |
| --- | --- |
| `Required` | PreflightRequired runs the new image's crewlet validate before any<br />data pod moves to it.<br /> |
| `Disabled` | PreflightDisabled moves the data pods to a new image at once.<br /> |


#### ProvisionedCredential



ProvisionedCredential is one of a seat's credentials the engine mints: an
Integration with provisioning Engine (GitLab, Cloudflare, Scaleway,
Atlassian) makes the seat's account at the vendor, mints the account's
credential, and seals it in the engine's own secret store under a name the
engine gives it for the seat, `<VENDOR>_<FIELD>_<HANDLE>`, such as
GITLAB_TOKEN_ANA. At DigitalOcean a person makes the seat's personal access
token and pastes it; the engine checks it and seals it under the same kind of
name. The engine hands it to the vendor's tool server itself;
naming it here hands it to the seat's executor runs too, such as the GitLab
token git uses in the seat's box. Nothing but the engine ever writes that
store entry: the operator pushes no value into it and deletes none it finds
there (ADR-0004).



_Appears in:_
- [SeatCredentialSource](#seatcredentialsource)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `vendor` _[ProvisionedVendor](#provisionedvendor)_ | vendor is the vendor whose account the credential is of. |  | Enum: [GitLab Cloudflare DigitalOcean Scaleway Atlassian] <br />Required: \{\} <br /> |
| `field` _[ProvisionedField](#provisionedfield)_ | field is which of the account's credentials. |  | Enum: [Token Email APIToken SecretKey AccessKey] <br />Required: \{\} <br /> |


#### ProvisionedField

_Underlying type:_ _string_

ProvisionedField is one credential the engine mints for a seat's account at
a vendor. It maps onto the field in the engine's own name for it (Token is
`TOKEN`, Email `EMAIL`, APIToken `API_TOKEN`, SecretKey `SECRET_KEY`,
AccessKey `ACCESS_KEY`).

_Validation:_
- Enum: [Token Email APIToken SecretKey AccessKey]

_Appears in:_
- [ProvisionedCredential](#provisionedcredential)

| Field | Description |
| --- | --- |
| `Token` |  |
| `Email` |  |
| `APIToken` |  |
| `SecretKey` | SecretKey is an API key's secret, and AccessKey the identifier that<br />names it: Scaleway's scw CLI reads both.<br /> |
| `AccessKey` |  |


#### ProvisionedVendor

_Underlying type:_ _string_

ProvisionedVendor is a vendor whose seat accounts the engine creates, under
an Integration with provisioning Engine. It maps onto the vendor's name in
the engine's own name for a credential it mints (GitLab is `gitlab`,
Cloudflare `cloudflare`, DigitalOcean `digitalocean`,
Scaleway `scaleway`, Atlassian `atlassian`).

_Validation:_
- Enum: [GitLab Cloudflare DigitalOcean Scaleway Atlassian]

_Appears in:_
- [ProvisionedCredential](#provisionedcredential)

| Field | Description |
| --- | --- |
| `GitLab` |  |
| `Cloudflare` |  |
| `DigitalOcean` |  |
| `Scaleway` |  |
| `Atlassian` |  |


#### ReplacedRevision

_Underlying type:_ _string_

ReplacedRevision is what a write of the company document replaced where
that was more than the operator's own document.

_Validation:_
- Enum: [Unsealed Drifted]

_Appears in:_
- [UnconfirmedRevision](#unconfirmedrevision)

| Field | Description |
| --- | --- |
| `Unsealed` | ReplacedUnsealed is a revision the engine stores without a seal, which<br />nobody can read and a whole document replaces.<br /> |
| `Drifted` | ReplacedDrifted is a revision the operator did not write whose<br />document differed from the rendered one.<br /> |


#### RetentionSettings



RetentionSettings is who answers for a class's companies' backups.



_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `backupOwner` _string_ | backupOwner names whoever is responsible for backing up the companies'<br />data volumes; the engine warns while none is named. Crewlet's<br />retention.backup_owner. It may not hold a $\{NAME\} reference, which<br />Crewlet would expand from the pod's environment. |  | MaxLength: 256 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### RevisionPlacement



RevisionPlacement is where a revision of the company document pins its
agent seats: the values of the two placement labels its roles name. Only
values that can name one of the company's pods are recorded: a pool name
and a seat handle.

_Validation:_
- MinProperties: 1

_Appears in:_
- [ConfigStatus](#configstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `pools` _string array_ | pools are the values of the crewlet.ai/pool placement label: data,<br />and each Shared pool a seat is pinned to. |  | MaxItems: 64 <br />items:MaxLength: 20 <br />items:MinLength: 1 <br />items:Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br />Optional: \{\} <br /> |
| `seats` _string array_ | seats are the values of the crewlet.ai/seat placement label: the<br />handle of each seat pinned to its own pods in a PerSeat pool. A<br />revision that pins more seats than the list holds records the first<br />in handle order; the pods of the others are kept only while their<br />seats stay in a PerSeat pool. |  | MaxItems: 1024 <br />items:MaxLength: 63 <br />items:MinLength: 1 <br />items:Pattern: `^[a-z0-9][a-z0-9-]*$` <br />Optional: \{\} <br /> |


#### RunConcurrency

_Underlying type:_ _string_

RunConcurrency is how a seat takes on work beside the executor runs it has.

_Validation:_
- Enum: [Fixed Auto]

_Appears in:_
- [SeatSandbox](#seatsandbox)

| Field | Description |
| --- | --- |
| `Fixed` | RunConcurrencyFixed starts another run whenever there is room.<br /> |
| `Auto` | RunConcurrencyAuto has the seat decide, while one of its runs works,<br />whether to take each new piece of work on now, or in one of those runs.<br /> |


#### S3BucketSettings



S3BucketSettings is an S3-compatible bucket: the one a class's companies keep
their files in (spec.objects.s3, Crewlet's store.objects.s3), or the one their
data pods copy their backups to (spec.engineBackup.offsite.s3, Crewlet's
backup.offsite.s3). Each field maps onto the same-named field of either.

The bucket's credentials are each Company's own (its
spec.objects.credentialsSecretRef or spec.engineBackup.credentialsSecretRef),
not the class's: whatever reaches a company's engine pod is readable by code
the tenant runs there (a stdio MCP server, a harness), so a key the class
shared would let every tenant read and write every other tenant's files.

Crewlet reaches the files' bucket when it starts (a HeadBucket request, on the
data pods and the seat pods alike), and refuses to start when it cannot. The
backups' it reaches once there is one to copy, and starts without. Some
settings fail either request before it is sent, through the S3 client Crewlet
is built with (the AWS SDK for Go), however the bucket is set up, so the API
refuses them where they are written rather than every pod crash-looping on
them, or no backup leaving any: each rule below names one.



_Appears in:_
- [EngineBackupOffsite](#enginebackupoffsite)
- [ObjectSettings](#objectsettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `endpoint` _string_ | endpoint is the S3 API's base URL. Unset is Amazon S3's own endpoint<br />for the region. Crewlet refuses at start an endpoint that names no<br />host, one with a query, and one whose host is not a name, an IPv4<br />address or an IPv6 address in brackets (with no percent-encoding in its<br />zone) followed by at most one port, and no connection is made on a<br />port outside 1 to 65535, so the API refuses each. Nor may it hold a<br />$\{NAME\} reference, which Crewlet would expand from each pod's<br />environment.<br />It also refuses a host that is the pod's own, which Crewlet takes and<br />dials: localhost, an address of 127.0.0.0/8 or ::1 in any spelling<br />(::ffff:127.0.0.1 among them), the unspecified 0.0.0.0 or ::, and none<br />before a port (http://:9000, which Crewlet reads as this host). No pod<br />the operator runs carries a second container, so nothing listens on<br />its loopback, and no request would reach a bucket there. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `region` _string_ | region is the bucket's region. Every request is signed for one, even<br />where the provider ignores it (Cloudflare R2: auto, MinIO: us-east-1).<br />Crewlet's S3 client puts it into a host name, and refuses at start a<br />region that is not one: letters, digits and '-' in labels of at most 63<br />joined by '.', none starting or ending with '-'. Crewlet trims the white<br />space around it first, and refuses one of white space alone. |  | MaxLength: 64 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `bucket` _string_ | bucket is the bucket's name: a general purpose bucket's. Crewlet's S3<br />client reads a name that begins with arn: as an access point's ARN, and<br />one that ends with --x-s3, --xa-s3 or --op-s3 as an S3 Express One Zone<br />directory bucket or an Outposts access point alias, each of which it<br />addresses in a way of its own and refuses at start where it cannot, so<br />the API refuses those names. Crewlet trims the white space around it,<br />and refuses one of white space alone. It may not hold a $\{NAME\}<br />reference, which Crewlet would expand from each pod's environment. |  | MaxLength: 63 <br />MinLength: 3 <br />Required: \{\} <br /> |
| `prefix` _string_ | prefix is prepended to every key as it is, so that one bucket holds many<br />companies: Crewlet's prefix of the same bucket. It is a template:<br />\{\{namespace\}\}, \{\{name\}\} and \{\{uid\}\} are replaced by the Company's<br />namespace, name and UID, and the result must differ between<br />companies, so it must contain \{\{uid\}\}, or \{\{namespace\}\} and \{\{name\}\}<br />joined by a '/' or '.', which neither can hold (with a '-' between<br />them, team-a/b-web and team-a-b/web would share keys); and it ends<br />with '/', so that no company's prefix starts another's. The default<br />keys files by namespace and name, which is also what the data volumes<br />are named by: a Company re-created under its old name after a Retain<br />deletion finds both its estate and its files again.<br />Crewlet refuses to start on a prefix past 1024 characters, so the<br />template may come to at most 1024 once expanded for any Company:<br />counting each \{\{namespace\}\} as 63 characters, each \{\{name\}\} as 47 (a<br />Company's name is at most 47) and each \{\{uid\}\} as 36. The default<br />comes to at most 112. It may not hold a $\{NAME\} reference, which<br />Crewlet would expand from each pod's environment before it counts:<br />to another length, and to a prefix that differs between the pods of<br />one company. Nor may it make one once expanded, as $\{\{\{name\}\}\} does<br />for a Company named acme, whose own spec.runtime.env could then set<br />it: the rule reads \{\{name\}\} and \{\{namespace\}\} as a name that could<br />complete a reference, and \{\{uid\}\} as the '-' every UID holds, which<br />none can. Nor may it start with white space, which Crewlet trims,<br />so that every key starts with the prefix as it is written. | \{\{namespace\}\}/\{\{name\}\}/ | MaxLength: 256 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `pathStyle` _boolean_ | pathStyle addresses the bucket in the URL path rather than in the host<br />name; MinIO and most self-hosted gateways need it. |  | Optional: \{\} <br /> |


#### SandboxEnvVar



SandboxEnvVar is a variable a sandbox setup step merges into the
environment of its commands and of a coding run. Crewlet treats every value
there as a credential, so a literal value is not accepted: the value always
comes from a Secret.



_Appears in:_
- [SandboxSetupStep](#sandboxsetupstep)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the variable's name. It may not be one Crewlet sets in a box<br />itself, which Crewlet refuses in every company document:<br />CREWLET_GIT_ACCESS_FILE, CREWLET_GIT_URL, CREWLET_WORKSPACE,<br />CREWLET_CHECK_REPO, CREWLET_CHECK_SHA, CREWLET_CHECK_BASE,<br />CREWLET_CHECK_NAME, CREWLET_CHECK_ATTEMPT, CREWLET_CHECK_API or<br />CREWLET_CHECK_SUMMARY (Crewlet's ReservedSandboxEnv). Nor may it be one bash or dash<br />keeps for itself, such as UID, RANDOM or SHLVL: not every box's shell<br />would hand a command the value (Crewlet's envref.Exported). |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z_][A-Za-z0-9_]*$` <br />Required: \{\} <br /> |
| `valueFrom` _[SecretValueSource](#secretvaluesource)_ | valueFrom is the Secret key the value is read from. |  | Required: \{\} <br /> |


#### SandboxFile



SandboxFile is a file written into a seat's executor box before its
commands run. Its content is a credential position in Crewlet (it typically
holds a git or registry login), so it always comes from a Secret.



_Appears in:_
- [SandboxSetupStep](#sandboxsetupstep)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `path` _string_ | path is where the file is written in a seat's executor box. A box is a<br />directory Crewlet mints for each run on the engine pod that holds the<br />seat, and writes a setup file only inside its own home: a relative<br />path, such as .npmrc, and one starting ~/ are joined onto that home.<br />An absolute path, one that climbs out with .., and one naming the home<br />itself are refused, since no document can name a home minted per box,<br />and so is a path starting ~ and a name, such as ~root/.npmrc, since a<br />box does not expand another account's home, or ~ and a backslash, which<br />a box reads as part of a file name, not a separator. Crewlet's `files`<br />key.<br />The API refuses white space alone, an absolute path, and a leading ~<br />followed by anything but a /. How .. and repeated separators resolve is<br />left to Crewlet, which refuses a company document that gives a seat's<br />box a path its home cannot hold: that is reported on the Company as<br />ConfigApplied=False Invalid for a step of the Company's own, and on the<br />Seat as Applied=False Invalid for a step of a Seat's. Either way the<br />document is held and the running revision stays. |  | MaxLength: 1024 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `valueFrom` _[SecretValueSource](#secretvaluesource)_ | valueFrom is the Secret key holding the file's content. |  | Required: \{\} <br /> |


#### SandboxSettings



SandboxSettings tunes the boxes a company's agent seats' executors run
in. It maps onto Crewlet's providers.sandbox, which the operator writes for
every company whether or not this is set: every agent seat's executor is
its harness's own run in a box, and Crewlet refuses a company with an agent
seat and a model provider whose document configures none.

Every executor run is Crewlet's `direct` cell (default_run_in), a process
tree of the engine pod that holds the seat, a data pod or a seat pod, in a
box of its own on the pod's sandboxes volume (local.state_dir), with its
HOME, XDG and temporary directories inside the box and an allowlisted
environment. That isolates the run's state, as Crewlet puts it, but not the
host: the harness runs as the engine's user, with the pod's network, CPU
and memory, and reads what the engine reads, the keyring in its
crewlet.yaml and the store among it, and on a data pod the data volume. A
box is seeded with its provider's login, a credential bundle's included,
and calls the seat's tools back on the pod's own listener, on loopback,
with or without a public address. A run dies with its pod: a restart or a
rolling update ends the runs in flight on it, and Crewlet carries each
run's round on in a fresh run, at most twice a round. Crewlet's
`container` cell is not offered, as an engine pod has no container runtime.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `hostGraceSeconds` _integer_ | hostGraceSeconds is how long an engine pod that launched boxes may be<br />gone from the fleet, or its store silent, before each run it launched<br />whose seat another pod holds is found lost (launch_node_gone) and that<br />pod carries its round on in a fresh run; it is also how old a<br />box left on a pod's sandboxes volume must be before the pod reclaims<br />it. It never stops a running job. Unset takes Crewlet's default of<br />900. Crewlet's `host_grace_seconds`. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `defaultPauseTTLSeconds` _integer_ | defaultPauseTTLSeconds is how long a box waiting on a person's<br />answer stays paused before it is reclaimed. Unset takes Crewlet's<br />default of 1800; 0 never pauses. Crewlet's<br />`default_pause_ttl_seconds`. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `defaultMaxTurns` _integer_ | defaultMaxTurns caps the agentic rounds of one executor run on seats<br />that name none. Unset or 0 leaves runs uncapped: how many rounds a task<br />takes is its harness's to judge, and an executor run is never stopped<br />on a clock. A cap may be any size. Crewlet's `default_max_turns`. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `defaultHoldCheckSeconds` _integer_ | defaultHoldCheckSeconds is how often an agent whose finished turn left<br />work running is asked again whether to keep its run open, on seats that<br />name none: no answer ends the run. Unset takes Crewlet's default of<br />7200. Crewlet's `default_hold_check_seconds`. |  | Maximum: 86400 <br />Minimum: 60 <br />Optional: \{\} <br /> |
| `commitAttribution` _boolean_ | commitAttribution credits Crewlet on every commit an executor run<br />makes as itself, `Co-authored-by: Crewlet <noreply@crewlet.com>`, and<br />names what the commit was made for: `Crewlet-Seat:` the seat's handle,<br />`Crewlet-Run:` the run's turn and `Crewlet-Work-Item:` the item its<br />turn is charged to, or none. Git adds them, through a hook the run's<br />box is given, and a person's commit the run amends, cherry-picks or<br />rebases keeps no credit. Unset takes Crewlet's default, on; false<br />writes none of the four. Crewlet's `commit_attribution`. |  | Optional: \{\} <br /> |
| `setup` _[SandboxSetupStep](#sandboxsetupstep) array_ | setup is applied to every executor box before each seat's own steps.<br />Crewlet's `setup`. |  | MaxItems: 16 <br />Optional: \{\} <br /> |


#### SandboxSetupStep



SandboxSetupStep is one provisioning step applied to a seat's executor box
before its harness starts. It maps onto a Crewlet sandbox setup step,
which Crewlet refuses when it does nothing (no files, commands, env or
brief): that is almost always an unfinished edit, which would otherwise
apply cleanly for ever and look like it was working.



_Appears in:_
- [SandboxSettings](#sandboxsettings)
- [SeatSandbox](#seatsandbox)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name identifies the step in logs and failure messages, so Crewlet<br />refuses one of white space alone, and so does the API. |  | MaxLength: 63 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `files` _[SandboxFile](#sandboxfile) array_ | files are written into the box before the commands run. Crewlet's<br />`files`, a credential position. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `commands` _string array_ | commands are shell commands run in order; one that exits non-zero<br />fails the box. Crewlet's `commands`. Crewlet resolves nothing in a<br />command: the box's shell expands $NAME and $\{NAME\} from the box's own<br />environment (its HOME and PATH among it) and the run's, never from the<br />engine's. The run's is the steps' env, the Seat's sandbox env, and<br />what Crewlet adds: the agent's handle and, when it has one, its email,<br />and the variables that sign the executor's harness in to the provider it<br />runs on (docs/guides/credentials.md says which, and when the seat's<br />own env leaves them out). The API refuses $\{NAME\} (NAME an identifier)<br />all the same, as the operator refuses every $\{NAME\} it did not write<br />in a string it renders: write a box variable as $NAME. Parameter<br />expansions such as $\{1:-x\} are allowed. |  | MaxItems: 32 <br />items:MaxLength: 4096 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `env` _[SandboxEnvVar](#sandboxenvvar) array_ | env is merged into the environment of the commands and of the run.<br />It may not set a variable Crewlet sets in a box itself, which Crewlet<br />refuses in every company document, as a Seat's spec.sandbox.env may<br />not: CREWLET_GIT_ACCESS_FILE, CREWLET_GIT_URL, CREWLET_WORKSPACE and the<br />seven CREWLET_CHECK_ variables a check's box is told of its check: REPO,<br />SHA, BASE, NAME, ATTEMPT, API and SUMMARY (Crewlet's<br />ReservedSandboxEnv).<br />Crewlet's `env`, a credential position. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `optionalKeys` _string array_ | optionalKeys names variables of env, and paths of files, whose value<br />may go missing. A seat's executor run starts without a value that does<br />not resolve, a Secret that does not exist, holds no such key or holds<br />an empty value, whether or not it is listed here: the run is the<br />seat's turn itself, and refusing it would fail every message the seat<br />could answer meanwhile. Unlisted, the engine logs each such value as a<br />gap of the run (sandbox_env_unresolved), and the operator reports an<br />empty one on the object that gives it; listed, the variable is left<br />out of the run and the file is not written, quietly, as an absence<br />that is expected. A missing Secret or key under one is then no failure<br />of the object's references and holds nothing back. Under the Enforce<br />policy the operator also takes the value it pushed for it out of the<br />engine's secret store, and has the engine read the store again whether<br />or not the document can be applied, so no run starts with a deleted<br />Secret's value, but in a revision the engine runs that reads the key as<br />required (one from before the key was listed) or whose reading the<br />operator does not know (another document somebody else activated),<br />which keeps the value until the next document runs, and that one is<br />activated once with it and at once again without it; a Secret key that<br />is also read where it is required holds the document while it is<br />missing, and keeps the value it had in a revision the engine runs that<br />requires it too until the document applies. A later step's variable of<br />the same name wins over this one's, and the Seat's spec.sandbox.env<br />over every step's, and the list beside the value that wins is the one<br />that counts for it; a file is the step's own. Crewlet's<br />`optional_keys`. |  | MaxItems: 48 <br />items:MaxLength: 1024 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `brief` _string_ | brief tells the executor's harness what this step made true about its<br />box. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `timeoutSeconds` _integer_ | timeoutSeconds caps each command of the step. |  | Minimum: 1 <br />Optional: \{\} <br /> |


#### ScalewayIntegration



ScalewayIntegration connects a company's Scaleway Organization, in which the
engine makes one IAM application, with one policy at that seat's level on
its projects and its own API key, for each agent Seat whose
spec.integrations.scaleway is enabled, through the provisioner key. It maps
onto Crewlet's integrations.scaleway, so the Integration's provisioning is
Engine. Scaleway delivers nothing to the engine: the Integration has no
webhook.

The provisioner key can mint keys for, and grant anything to, any
application in the Organization: an API key has no attribute naming its
application, so no Scaleway condition can keep it to the agents'. Give it a
short expiry and rotate it.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `organizationID` _string_ | organizationID is the Organization the agents' applications are made<br />in, from the Organization settings. Crewlet's<br />`provisioning.organization_id`. |  | MaxLength: 36 <br />MinLength: 36 <br />Pattern: `^[0-9a-f]\{8\}-[0-9a-f]\{4\}-[0-9a-f]\{4\}-[0-9a-f]\{4\}-[0-9a-f]\{12\}$` <br />Required: \{\} <br /> |
| `accessKey` _string_ | accessKey is the provisioner API key's access key, which names the key<br />and grants nothing alone. Crewlet's `provisioning.access_key`. |  | MaxLength: 20 <br />MinLength: 20 <br />Pattern: `^SCW[A-Z0-9]\{17\}$` <br />Required: \{\} <br /> |
| `secretKeySecretRef` _[SecretKeyReference](#secretkeyreference)_ | secretKeySecretRef is the Secret key holding the provisioner key's<br />secret: an API key of an IAM application holding IAMApplicationManager,<br />IAMPolicyManager and ProjectReadOnly on the Organization. Crewlet's<br />`provisioning.secret_key`, a credential position. |  | Required: \{\} <br /> |
| `atlas` _boolean_ | atlas has the engine make one more IAM application, named for the<br />atlas, with read-only permission sets on every project and its own<br />API key, and read the Organization's servers, clusters, databases,<br />load balancers, bucket names, DNS zones, containers and functions<br />under it. Unset is false; false deletes the application, its policy<br />and its key. The engine seals that key itself, so there is no Secret<br />to reference. Crewlet's `atlas`. |  | Optional: \{\} <br /> |


#### ScalewayLevel

_Underlying type:_ _string_

ScalewayLevel is what a seat's Scaleway policy grants on its projects. It
maps onto Crewlet's level (Read `read`, Operate `operate`, Administer
`administer`), least access first. Read reads servers, storage, networks,
DNS and databases, and the audit trail; Operate adds restarting servers and
changing firewalls, IPs, load balancers and private networks; Administer
adds creating and changing servers, disks, databases, Kubernetes and the
registry, which can leave access behind in them, and granting it needs a
fresh sign-in on the dashboard.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [ScalewaySeatIntegration](#scalewayseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### ScalewaySeatIntegration



ScalewaySeatIntegration is a seat's own IAM application on Scaleway. It maps
onto Crewlet's role integrations.scaleway and needs the company's Scaleway
Integration, under which the engine makes the application with one policy
granting the seat's level on its projects, mints its API key and replaces
the key before it expires.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat has its own Scaleway application. False<br />deletes its keys, its policy and the application; true again makes new<br />ones. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[ScalewayLevel](#scalewaylevel)_ | level is what the seat's policy grants on its projects. Unset is Read.<br />Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |
| `projects` _string array_ | projects are the Scaleway project IDs the seat's policy grants its<br />level on, each a project of the Organization: the engine reports one<br />it does not have. Required while the seat is on. Crewlet's `projects`. |  | MaxItems: 128 <br />items:MaxLength: 36 <br />items:MinLength: 36 <br />items:Pattern: `^[0-9a-f]\{8\}-[0-9a-f]\{4\}-[0-9a-f]\{4\}-[0-9a-f]\{4\}-[0-9a-f]\{12\}$` <br />Optional: \{\} <br /> |


#### Schedule



Schedule is recurring work a seat or a unit owns, fired on a cron schedule:
the CronJob of a company.

The Schedule's metadata.name is the schedule's name in the engine, which
is half of the identity the engine claims each fire under, so that a fire
runs once however often the engine evaluates its minute. Two Schedules of
one seat or unit therefore never share a name, and a fire is never run
twice.

The name is also the schedule's session line. The engine keeps a schedule
as a conversation of each seat that runs it: each fire continues, on that
seat, the session the schedule's previous fire left there, and is told how
the earlier fires ended, for as long as the engine's
turn_engine.conversation_session.retention_days keeps that session (30
days unless the Company's spec.engineConfig sets turn_engine), and every
request of its run pays for that context. A Schedule of another name,
which is what renaming one makes, starts its line afresh, and so does
moving it between a seatRef and a unitRef; a seat that starts running it
(a Lead schedule's new lead, a new member of an Each one) starts it on its
own seat. A Schedule deleted and created again under the same name, on
the same seat or unit, continues the line while the retention still keeps
its last session, and an edit to its prompt, schedule, timeZone or
timeoutSeconds keeps it. A fire parked on a person's question holds no
later fire up: the next fires continue the line beside it.

A fire that comes due while its seat is paused is skipped, not queued.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `crewlet.ai/v1alpha1` | | |
| `kind` _string_ | `Schedule` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[ScheduleSpec](#schedulespec)_ | spec is the schedule's desired state. |  | Required: \{\} <br /> |
| `status` _[ScheduleStatus](#schedulestatus)_ | status is the schedule's observed state. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### ScheduleFanOut

_Underlying type:_ _string_

ScheduleFanOut is who runs a schedule that targets a unit. It maps onto
Crewlet's schedule `target` (Each is `each`, Lead is `lead`).

_Validation:_
- Enum: [Each Lead]

_Appears in:_
- [ScheduleTarget](#scheduletarget)

| Field | Description |
| --- | --- |
| `Each` | ScheduleFanOutEach runs one task per agent seat directly in the unit:<br />never the seats of the units below it, and never a Human seat. Each<br />seat runs its own turn, so a slow one never holds up the others.<br /> |
| `Lead` | ScheduleFanOutLead runs one task as the unit's lead: its leadRef, or,<br />unset, the lead it inherits from the units above it. It follows a<br />change of lead without a change to the Schedule.<br /> |


#### ScheduleSpec



ScheduleSpec is recurring work a seat or a unit owns: a task the engine
hands its runner on a cron schedule, as a CronJob runs a Job. It renders to
one entry of a Crewlet role's or unit's `schedules`, whose `name` is the
Schedule's metadata.name.



_Appears in:_
- [Schedule](#schedule)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `companyRef` _[CompanyReference](#companyreference)_ | companyRef names the Company this schedule belongs to. Immutable. |  | Required: \{\} <br /> |
| `target` _[ScheduleTarget](#scheduletarget)_ | target is the seat or the unit whose schedule this is. |  | MinProperties: 1 <br />Required: \{\} <br /> |
| `schedule` _string_ | schedule is when the task fires: a standard cron expression of five<br />fields (minute, hour, day of month, month, day of week), such as<br />"30 9 * * 1-5", evaluated in timeZone. When both the day of month and<br />the day of week are restricted, a day matches if either does. The<br />engine's dry run checks each field's values. Crewlet's `cron`. |  | MaxLength: 256 <br />MinLength: 9 <br />Required: \{\} <br /> |
| `timeZone` _string_ | timeZone is the IANA time zone the schedule is evaluated in, such as<br />Asia/Tokyo. Unset is the Company's spec.timeZone, which is UTC when<br />that is unset too. The engine refuses a zone it cannot load, and<br />Local, which would be whatever zone the engine's host is set to.<br />Crewlet's `timezone`. |  | MaxLength: 64 <br />MinLength: 1 <br />Pattern: `^[A-Za-z][A-Za-z0-9_+-]*(/[A-Za-z0-9_+-]+)*$` <br />Optional: \{\} <br /> |
| `prompt` _string_ | prompt is the task the runner is handed each time the schedule fires,<br />such as "Post your standup: what shipped yesterday, what is next,<br />what blocks you." Crewlet's `task`. |  | MaxLength: 8192 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `suspend` _boolean_ | suspend keeps the schedule in the company without firing it. Unset<br />is false. Crewlet's `enabled`, inverted. |  | Optional: \{\} <br /> |
| `timeoutSeconds` _integer_ | timeoutSeconds caps one scheduled turn's wall-clock time, the seat's<br />executor run included: a run still working when it passes is ended,<br />and the turn starts no further round and ends failed. Unset is the<br />engine's default, 1800 seconds, which leaves a slow ritual room for its<br />box's start, its setup, its run and a review sent back once. A<br />schedule that fires more often than its turns take queues its fires<br />behind the turn, and once it ends runs the fires that waited as one<br />turn, the latest, recording the rest as superseded: it runs late, and<br />fewer times than it fires, for as long as its turns outlast its<br />period. So give one that fires every few minutes a timeoutSeconds<br />below its period. Crewlet's `timeout_seconds`. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `catchUp` _boolean_ | catchUp says whether an engine that starts after missing a fire runs<br />the most recent missed one, when it is recent enough (half the<br />schedule's period, within the engine's catch-up bounds); older misses<br />are never run. Unset is true. Crewlet's `catchup`. |  | Optional: \{\} <br /> |


#### ScheduleStatus



ScheduleStatus is what the operator observed about a Schedule.

_Validation:_
- MinProperties: 1

_Appears in:_
- [Schedule](#schedule)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions are Accepted (the Company exists), ResolvedRefs (the seat<br />or unit it targets exists, and a seat is an Agent) and Applied (the<br />schedule is in the revision the engine runs). |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the metadata.generation this status describes. |  | Minimum: 1 <br />Optional: \{\} <br /> |


#### ScheduleTarget



ScheduleTarget is whose recurring work a schedule is: one seat's, or a
unit's. It decides which entry of the company document the schedule is
rendered into: the seat's role, or the unit's.

_Validation:_
- MinProperties: 1

_Appears in:_
- [ScheduleSpec](#schedulespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `seatRef` _[LocalObjectReference](#localobjectreference)_ | seatRef names the Seat, in this namespace, whose schedule this is; it<br />always runs as that seat. The Seat must be an Agent: the engine runs<br />no turn for a person. Rendered into the seat's role `schedules`. |  | Optional: \{\} <br /> |
| `unitRef` _[LocalObjectReference](#localobjectreference)_ | unitRef names the Unit, in this namespace, whose schedule this is;<br />fanOut says who in it runs it. A unit's schedule is not inherited by<br />the units below it. Rendered into the unit's `schedules`. |  | Optional: \{\} <br /> |
| `fanOut` _[ScheduleFanOut](#schedulefanout)_ | fanOut is who in the unit runs it. Unset is Each. Crewlet's `target`.<br />The engine refuses a schedule that could never run while it is not<br />suspended: Each on a unit with no agent seat directly in it, and Lead<br />on a unit whose lead is a Human seat. |  | Enum: [Each Lead] <br />Optional: \{\} <br /> |


#### SearchConsoleIntegration



SearchConsoleIntegration lets agent seats read and manage the company's
Google Search Console properties, their site verification and Indexing API
notifications through the engine's tools, each as its own Google growth
identity, which the engine makes through the company's Google Cloud
Integration and a person adds to each property at the permission the seat
may act with. It maps onto Crewlet's integrations.search_console, which
needs integrations.google_cloud: without the company's Google Cloud
Integration the engine's dry run refuses it, Invalid on this Integration.
It holds no credential, the engine creates nothing at Search Console, and
Search Console delivers nothing to the engine, so the Integration's
provisioning is External and it has no webhook. An empty block is a setting
of its own: every property an agent's identity is added to.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `sites` _string array_ | sites are the Search Console properties agents may be given, each<br />once, as Search Console writes it: a URL prefix with its scheme and<br />trailing slash (https://www.example.com/) or a domain<br />(sc-domain:example.com). Unset is every property an agent's identity<br />is added to. Crewlet's `sites`. |  | MaxItems: 1000 <br />items:MaxLength: 2048 <br />items:MinLength: 11 <br />items:Pattern: `^(sc-domain:([a-z0-9]([a-z0-9-]\{0,61\}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]\{0,61\}[a-z0-9])?\|https?://([a-z0-9]([a-z0-9-]\{0,61\}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]\{0,61\}[a-z0-9])?(:[0-9]\{1,5\})?/([A-Za-z0-9._~!&'()*+,;=:@%/-]*/)?)$` <br />Optional: \{\} <br /> |
| `approverRefs` _[LocalObjectReference](#localobjectreference) array_ | approverRefs name the Human Seats, in this namespace, an agent's held<br />acts, the ones an administrator must approve, are routed to first. Only<br />an administrator answers one, at a fresh sign-in; unset asks every<br />administrator. Crewlet's `approvers`, which names a seat by its handle. |  | MaxItems: 64 <br />Optional: \{\} <br /> |


#### SearchConsoleLevel

_Underlying type:_ _string_

SearchConsoleLevel is what a seat may do in each of its Search Console
properties, least access first. It maps onto Crewlet's level (Read `read`,
Operate `operate`, Administer `administer`). Read reads search performance,
sitemaps, URL inspection and verification, changing nothing; Operate adds
submitting and removing sitemaps and Indexing API notifications; Administer
adds asking an administrator to approve adding or removing a property,
verifying a site and changing its owners, one each. Raising a seat to
Operate or Administer needs a fresh sign-in on the dashboard. The permission
a person gives the seat's identity on each property is Google's own ceiling
beside it.

_Validation:_
- Enum: [Read Operate Administer]

_Appears in:_
- [SearchConsoleSeatIntegration](#searchconsoleseatintegration)

| Field | Description |
| --- | --- |
| `Read` |  |
| `Operate` |  |
| `Administer` |  |


#### SearchConsoleSeatIntegration



SearchConsoleSeatIntegration is a seat's access to the company's Search
Console properties. It maps onto Crewlet's role
integrations.search_console and needs the company's Search Console
Integration. The seat signs in as its own Google growth identity, which the
engine makes through the company's Google Cloud Integration and a person
adds to each property; the engine mints its tokens inside itself at use and
holds every call to the seat's level and sites, so no Seat names a Search
Console credential.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat may reach Search Console. False turns its<br />Google growth identity off once no other Google growth product is on<br />for it. Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `level` _[SearchConsoleLevel](#searchconsolelevel)_ | level is what the seat may do in each of its properties. Unset is Read.<br />Crewlet's `level`. |  | Enum: [Read Operate Administer] <br />Optional: \{\} <br /> |
| `sites` _string array_ | sites are the Search Console properties the seat may reach, as Search<br />Console writes each (https://www.example.com/ or<br />sc-domain:example.com), each within the Search Console Integration's<br />sites where it lists them: Crewlet refuses another, which the engine's<br />dry run reports as Invalid on the Seat. Required while the seat is on.<br />Crewlet's `sites`. |  | MaxItems: 1000 <br />items:MaxLength: 2048 <br />items:MinLength: 11 <br />items:Pattern: `^(sc-domain:([a-z0-9]([a-z0-9-]\{0,61\}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]\{0,61\}[a-z0-9])?\|https?://([a-z0-9]([a-z0-9-]\{0,61\}[a-z0-9])?\.)+[a-z0-9]([a-z0-9-]\{0,61\}[a-z0-9])?(:[0-9]\{1,5\})?/([A-Za-z0-9._~!&'()*+,;=:@%/-]*/)?)$` <br />Optional: \{\} <br /> |


#### Seat



Seat is one seat of a company's org chart: an AI agent the engine runs, or a
person agents work with.

spec.paused pauses an agent seat while keeping it in the chart; Company's
spec.suspend stops the whole engine instead.

Unless spec.handle is set, the Seat's metadata.name is its handle and must
follow the handle's rules: lowercase letters, digits and '-', starting with
a letter or digit, at most 63 characters. The handle cannot change.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `crewlet.ai/v1alpha1` | | |
| `kind` _string_ | `Seat` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[SeatSpec](#seatspec)_ | spec is the seat's desired state. |  | Required: \{\} <br /> |
| `status` _[SeatStatus](#seatstatus)_ | status is the seat's observed state. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### SeatContact



SeatContact is how agents reach a person: their accounts on the company's
surfaces, which tie what the person does there to their seat. It maps onto
Crewlet's role `contact`.

Crewlet refuses two seats that claim one account, so a Seat claiming an
account another Seat of the company already claims is reported as a
Conflict. Each field is compared as Crewlet compares it: githubLogin and
gitlabUsername without case, as GitHub and GitLab compare them;
slackUserID, atlassianAccount and accounts exactly. The engine refuses two
accounts that differ in case alone where the module says its app ignores it.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatSpec](#seatspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `slackUserID` _string_ | slackUserID is the person's Slack member id, such as U0123ABCD.<br />Crewlet's `slack_user_id`. |  | MaxLength: 64 <br />MinLength: 1 <br />Pattern: `^[A-Z0-9]+$` <br />Optional: \{\} <br /> |
| `atlassianAccount` _string_ | atlassianAccount is the person's identity on the company's Jira and<br />Confluence, one value for both: their account id on Atlassian Cloud,<br />such as 557058:f58131cb-b67d-43c7-b30d-6b58d40bd077 and never their<br />email address, and their username on a Data Center instance, such as<br />jane.doe. Webhooks name the person by it, so it attributes what they do<br />there to their seat, and agents assign and mention them by it.<br />Crewlet's `atlassian_account_id`, which holds the username on Data<br />Center despite its name. Any value up to 255 characters without<br />whitespace is taken, since a Data Center username may hold almost any<br />character. Where the company reaches Jira or Confluence on Atlassian<br />Cloud, a value outside the form of an account id (letters, digits,<br />'_', '\|', ':' and '-', at most 128 characters) is applied and reported<br />on the Seat as ResolvedRefs=False with the reason NotAnAccountID. |  | MaxLength: 255 <br />MinLength: 1 <br />Pattern: `^\S+$` <br />Optional: \{\} <br /> |
| `githubLogin` _string_ | githubLogin is the person's GitHub login. Crewlet's `github_login`. |  | MaxLength: 39 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9-]+$` <br />Optional: \{\} <br /> |
| `gitlabUsername` _string_ | gitlabUsername is the person's GitLab username, written without the<br />@: assignments, review requests, mentions, and the sender an inbound<br />webhook is attributed by. Crewlet's `gitlab_username`. GitLab's own<br />rule for a username's form holds it: letters, digits, '_', '-' and<br />'.', at most 255 characters, not starting with '-' and not ending<br />with '.'. |  | MaxLength: 255 <br />MinLength: 1 <br />Pattern: `^([A-Za-z0-9_.][A-Za-z0-9_.-]*[A-Za-z0-9_-]\|[A-Za-z0-9_])$` <br />Optional: \{\} <br /> |
| `accounts` _[SeatModuleAccount](#seatmoduleaccount) array_ | accounts are the person's accounts at the apps the company connected<br />through modules, one for each connection. Crewlet's `accounts`. The<br />module says what an account looks like at its app, so the engine<br />refuses one that doesn't fit, and any at an app that knows nobody by<br />an account. |  | MaxItems: 64 <br />MinItems: 1 <br />Optional: \{\} <br /> |


#### SeatCredentialField

_Underlying type:_ _string_

SeatCredentialField is which of a seat's credentials at an integration whose
account holds two: an Atlassian account's Token or Email, a Scaleway API
key's SecretKey or AccessKey. It maps onto Crewlet's seat_credentials[].field
(Token `TOKEN`, Email `EMAIL`, SecretKey `SECRET_KEY`, AccessKey
`ACCESS_KEY`).

_Validation:_
- Enum: [Token Email SecretKey AccessKey]

_Appears in:_
- [MCPSeatCredential](#mcpseatcredential)

| Field | Description |
| --- | --- |
| `Token` |  |
| `Email` |  |
| `SecretKey` |  |
| `AccessKey` |  |


#### SeatCredentialKind

_Underlying type:_ _string_

SeatCredentialKind is an integration whose per-seat credential a tool
server can read. It maps onto Crewlet's seat_credentials[].kind (Atlassian
is `atlassian`, Cloudflare `cloudflare`, DigitalOcean
`digitalocean`, GitHub `github`, GitLab `gitlab`, GoogleCloud
`google_cloud`, Scaleway `scaleway`, Slack `slack`).

_Validation:_
- Enum: [Atlassian Cloudflare DigitalOcean GitHub GitLab GoogleCloud Scaleway Slack]

_Appears in:_
- [MCPSeatCredential](#mcpseatcredential)

| Field | Description |
| --- | --- |
| `Atlassian` |  |
| `Cloudflare` |  |
| `DigitalOcean` |  |
| `GitHub` |  |
| `GitLab` |  |
| `GoogleCloud` |  |
| `Scaleway` |  |
| `Slack` |  |


#### SeatCredentialSource



SeatCredentialSource says where one of a seat's own credentials comes from:
a Secret key, or the engine, which provisions it (see
ProvisionedCredential).

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatEnvVar](#seatenvvar)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretKeyRef` _[SecretKeyReference](#secretkeyreference)_ | secretKeyRef selects the Secret key that holds the value. |  | Optional: \{\} <br /> |
| `provisioned` _[ProvisionedCredential](#provisionedcredential)_ | provisioned is a credential the engine mints for the seat's account<br />at a vendor, under that vendor's Integration with provisioning Engine. |  | Optional: \{\} <br /> |


#### SeatEnvVar



SeatEnvVar is a named credential of a seat delivered as an environment
variable of its sandbox runs (a Seat's spec.sandbox.env): from a Secret, or
provisioned by the engine.



_Appears in:_
- [SeatSandbox](#seatsandbox)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the variable's name. It may not be one Crewlet sets in a box<br />itself, which Crewlet refuses in every company document:<br />CREWLET_GIT_ACCESS_FILE, CREWLET_GIT_URL, CREWLET_WORKSPACE,<br />CREWLET_CHECK_REPO, CREWLET_CHECK_SHA, CREWLET_CHECK_BASE,<br />CREWLET_CHECK_NAME, CREWLET_CHECK_ATTEMPT, CREWLET_CHECK_API or<br />CREWLET_CHECK_SUMMARY (Crewlet's ReservedSandboxEnv). Nor may it be one bash or dash<br />keeps for itself, such as UID, RANDOM or SHLVL: not every box's shell<br />would hand a command the value (Crewlet's envref.Exported). |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z_][A-Za-z0-9_]*$` <br />Required: \{\} <br /> |
| `valueFrom` _[SeatCredentialSource](#seatcredentialsource)_ | valueFrom is where the value comes from. |  | MinProperties: 1 <br />Required: \{\} <br /> |


#### SeatIntegrations



SeatIntegrations is a seat's own identity and access on the company's
integrations, one block per vendor: whether the seat is on it, what it may
do there in the vendor's own terms, and, where the vendor has one, the scope
it may do it in. A vendor without a block is off for the seat. The
credential the engine mints for a seat's account is sealed under a name the
engine gives it for the seat, and the engine hands it to the vendor's tool
server itself, so spec.mcp holds none for these vendors.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatSpec](#seatspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `slack` _[SlackSeatIntegration](#slackseatintegration)_ | slack is the seat's own Slack app. |  | Optional: \{\} <br /> |
| `github` _[GitHubSeatIntegration](#githubseatintegration)_ | github is the seat's identity and access on GitHub. |  | Optional: \{\} <br /> |
| `gitlab` _[GitLabSeatIntegration](#gitlabseatintegration)_ | gitlab is the seat's account and access on GitLab. |  | Optional: \{\} <br /> |
| `jira` _[JiraSeatIntegration](#jiraseatintegration)_ | jira is the seat's access on Jira. |  | Optional: \{\} <br /> |
| `confluence` _[ConfluenceSeatIntegration](#confluenceseatintegration)_ | confluence is the seat's access on Confluence. |  | Optional: \{\} <br /> |
| `cloudflare` _[CloudflareSeatIntegration](#cloudflareseatintegration)_ | cloudflare is the seat's own account API token on Cloudflare. |  | Optional: \{\} <br /> |
| `digitalocean` _[DigitalOceanSeatIntegration](#digitaloceanseatintegration)_ | digitalocean is the seat's own personal access token on DigitalOcean. |  | Optional: \{\} <br /> |
| `scaleway` _[ScalewaySeatIntegration](#scalewayseatintegration)_ | scaleway is the seat's own IAM application on Scaleway. |  | Optional: \{\} <br /> |
| `aws` _[AWSSeatIntegration](#awsseatintegration)_ | aws is the seat's own IAM role on AWS. |  | Optional: \{\} <br /> |
| `googleCloud` _[GoogleCloudSeatIntegration](#googlecloudseatintegration)_ | googleCloud is the seat's own service account on Google Cloud. |  | Optional: \{\} <br /> |
| `googleAnalytics` _[GoogleAnalyticsSeatIntegration](#googleanalyticsseatintegration)_ | googleAnalytics is the seat's access to Google Analytics 4 properties. |  | Optional: \{\} <br /> |
| `admob` _[AdMobSeatIntegration](#admobseatintegration)_ | admob is the seat's access to AdMob accounts. |  | Optional: \{\} <br /> |
| `adsense` _[AdSenseSeatIntegration](#adsenseseatintegration)_ | adsense is the seat's access to AdSense accounts. |  | Optional: \{\} <br /> |
| `appStoreConnect` _[AppStoreConnectSeatIntegration](#appstoreconnectseatintegration)_ | appStoreConnect is the seat's access to App Store Connect, through the<br />engine's tools, signed with the seat's own team key. |  | Optional: \{\} <br /> |
| `appleAds` _[AppleAdsSeatIntegration](#appleadsseatintegration)_ | appleAds is the seat's access to Apple Ads, through the engine's<br />tools. |  | Optional: \{\} <br /> |
| `metaAds` _[MetaAdsSeatIntegration](#metaadsseatintegration)_ | metaAds is the seat's access to Meta Ads, through the engine's tools. |  | Optional: \{\} <br /> |
| `googleAds` _[GoogleAdsSeatIntegration](#googleadsseatintegration)_ | googleAds is the seat's access to Google Ads accounts. |  | Optional: \{\} <br /> |
| `searchConsole` _[SearchConsoleSeatIntegration](#searchconsoleseatintegration)_ | searchConsole is the seat's access to Search Console properties. |  | Optional: \{\} <br /> |
| `googlePlay` _[GooglePlaySeatIntegration](#googleplayseatintegration)_ | googlePlay is the seat's access to Google Play apps. |  | Optional: \{\} <br /> |
| `modules` _[ModuleSeatIntegration](#moduleseatintegration) array_ | modules is the seat's part in the modules the company connected, by<br />the connection's name. |  | MaxItems: 100 <br />Optional: \{\} <br /> |


#### SeatIntegrationsStatus



SeatIntegrationsStatus is the addresses a seat's vendor apps must use, and
what became of the credentials it gives the connected modules.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatStatus](#seatstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `slack` _[SlackSeatStatus](#slackseatstatus)_ | slack is the Slack side of the seat. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `github` _[GitHubSeatStatus](#githubseatstatus)_ | github is the GitHub side of the seat. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `modules` _[ModuleSeatStatus](#moduleseatstatus) array_ | modules is what became of the credentials the Seat gives each<br />connected module. |  | MaxItems: 100 <br />Optional: \{\} <br /> |


#### SeatKind

_Underlying type:_ _string_

SeatKind is whether a seat is an AI agent or a person. It maps onto
Crewlet's role `kind` (Agent is `agent`, Human is `human`).

_Validation:_
- Enum: [Agent Human]

_Appears in:_
- [SeatSpec](#seatspec)

| Field | Description |
| --- | --- |
| `Agent` | SeatKindAgent is an AI agent: the engine runs it, with its own inbox,<br />models and tools.<br /> |
| `Human` | SeatKindHuman is a person: part of the chart (a lead, an escalation<br />target, a colleague to mention) whom the engine never runs.<br /> |


#### SeatLLM



SeatLLM is the model providers a seat runs on, one fallback chain per phase
of its work: when every key of the first provider is cooling down, the next
is tried. A chain may instead name one fleet of the Company's
(spec.llm.fleets) alone, whose members Crewlet balances in place of a
hand-ordered fallback. It maps onto Crewlet's per-phase `llm` mapping. A
phase left unset uses the default chain; a seat with no default chain runs on the Company's
default-fleet once it lists a member, else on the first provider of the
Company's spec.llm.order alone, with no fallback.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatSpec](#seatspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `default` _[LLMProviderReference](#llmproviderreference) array_ | default is the chain of every phase not set below, and of the seat's<br />executor, which does its work. Crewlet runs the executor as the<br />agentic run of the chain's first member that is not sitting out its<br />spent plan on the node, in a box on the engine pod that holds the seat,<br />and a launch falls back along the chain to the next member; every<br />harness the API offers runs one. Crewlet's `default`. |  | MaxItems: 8 <br />MinItems: 1 <br />Optional: \{\} <br /> |
| `review` _[LLMProviderReference](#llmproviderreference) array_ | review is the chain of the reviewer that judges the executor's work.<br />Crewlet's `review`. |  | MaxItems: 8 <br />MinItems: 1 <br />Optional: \{\} <br /> |
| `intake` _[LLMProviderReference](#llmproviderreference) array_ | intake is the chain of the model that decides whether new work starts<br />beside the seat's runs, waits for one to finish or is part of what one<br />of them is doing, for a seat whose spec.sandbox.concurrency is Auto: one<br />bounded call a decision, so a cheap, fast model serves it. Crewlet's<br />`intake`. |  | MaxItems: 8 <br />MinItems: 1 <br />Optional: \{\} <br /> |


#### SeatModuleAccount



SeatModuleAccount is a person's account at one connected module's app.



_Appears in:_
- [SeatContact](#seatcontact)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `connection` _string_ | connection is the connection's name: the Integration's<br />module.connection, or its module.name where it gives none. |  | MaxLength: 40 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9]*(_[a-z0-9]+)*$` <br />Required: \{\} <br /> |
| `account` _string_ | account is the person's account there, as the module asks for it. |  | MaxLength: 255 <br />MinLength: 1 <br />Pattern: `^\S(.*\S)?$` <br />Required: \{\} <br /> |


#### SeatPauseStatus



SeatPauseStatus is a seat's pause, as the engine reports it.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatStatus](#seatstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `pausedBy` _string_ | pausedBy is who paused the seat, as Crewlet records the author of a<br />write: the seat of the person who paused it, or token:<id> for a<br />token no seat is bound to. A pause the operator took reads<br />token:operator. |  | MaxLength: 256 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `pausedAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | pausedAt is when the seat was paused, to the second. |  | Optional: \{\} <br /> |
| `reason` _string_ | reason is why, in the pauser's words. |  | MaxLength: 500 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `stopRunning` _boolean_ | stopRunning is whether the pause also ended the turn the seat was on. |  | Optional: \{\} <br /> |


#### SeatPlacement



SeatPlacement is where a seat runs.



_Appears in:_
- [SeatSpec](#seatspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `pool` _string_ | pool is the pool of pods that runs the seat: data, the company's data<br />pods, or the name of one of the Company's spec.topology.seatPools.<br />The seat is pinned to the pool with Crewlet's role.placement, which<br />the engine never widens: while the pool runs no pod, the seat runs<br />nowhere and its messages wait for one. |  | MaxLength: 20 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br />Required: \{\} <br /> |


#### SeatPlacementStatus



SeatPlacementStatus is where the engine runs a seat.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatStatus](#seatstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `pool` _string_ | pool is the pool of pods that runs the seat: spec.placement.pool, or<br />the Company's spec.topology.defaultSeatPool. The seat is rendered with<br />role.placement.labels \{crewlet.ai/pool: <pool>\}, which only the pool's<br />pods carry, or, in a PerSeat pool, \{crewlet.ai/seat: <handle>\}, which<br />only the seat's own pods carry. |  | MaxLength: 20 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `workload` _string_ | workload is the name of the StatefulSet whose pods may run the seat:<br />the data pods', the Shared pool's, or the seat's own in a PerSeat<br />pool. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `node` _string_ | node is the engine node, a pod's name, that holds the seat's lease<br />and runs it, as the engine's GET /fleet last reported. Unset while no<br />node holds it. |  | MaxLength: 64 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### SeatPool



SeatPool is a set of stateless pods that run seats: they hold no data, join
the company's event stream through the data pods, and keep a scratch store
they delete at every start. A seat runs in it when its Seat's
spec.placement.pool names it, or when it is the Company's defaultSeatPool
and the Seat names no pool. The class's spec.seatPools.policy must be
Allowed.

The operator runs a Shared pool as the StatefulSet
<company>-seats-<name>-<hash>, and each seat of a PerSeat pool as
<company>-seat-<handle>-<hash> (the hash keeps the name the Company's own
in a namespace another Company shares), started only
once the data pods are ready and rolled only after them. The pods serve
their probes alone, on the engine's port: a pod is ready once its engine
has joined the company's fleet and may claim seats, and a rollout replaces
the next pod only then.



_Appears in:_
- [CompanyTopology](#companytopology)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name identifies the pool: a DNS label of at most 20 characters, other<br />than data, which is the data pods' pool. It names the pool's pods and<br />is the value of the crewlet.ai/pool label a Shared pool's seats are<br />pinned to. |  | MaxLength: 20 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br />Required: \{\} <br /> |
| `mode` _[SeatPoolMode](#seatpoolmode)_ | mode is how the pool runs its seats. | Shared | Enum: [Shared PerSeat] <br />Optional: \{\} <br /> |
| `replicas` _integer_ | replicas is, for a Shared pool, how many pods it runs, 0 to 100: at 0<br />its seats run nowhere, and their messages wait for a pod. For a<br />PerSeat pool it is how many pods it runs for each of its seats, 1 or<br />2. | 1 | Maximum: 100 <br />Minimum: 0 <br />Optional: \{\} <br /> |
| `maxConcurrentTurns` _integer_ | maxConcurrentTurns is how many turn segments one of the pool's pods<br />runs at once in the engine (the launch of a seat's executor, the<br />collection of its run and the review): Crewlet's<br />node.max_concurrent. An executor run is not one: its turn gives the<br />place back while the run works, and a pod starts a Direct one only<br />where its container has the memory and the CPU for it beside those<br />already there. Unset takes the class's seatPools.defaults. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `terminationGracePeriodSeconds` _integer_ | terminationGracePeriodSeconds is how long one of the pool's pods may<br />take to stop, finishing the turn segments the engine runs in its own<br />process (a seat's launch, the collection of its run, the review): the<br />engine puts no bound of its own on that drain, so it must cover the<br />longest of them, and 150 s beside it for the engine's own stop after<br />the drain, which can take about 145 s on a pod that runs seats. Beside its wait for turns the drain saves the session<br />of each Direct run whose session moved, for at most 30 s, which the<br />longest segment holds wherever it is 30 s or more. A seat's executor<br />run is not waited for: a Direct one on the pod ends with it, and its<br />box with the pod's sandboxes volume, and Crewlet carries its round on<br />in a fresh run, continuing its newest save where one landed, once a<br />pod of the same name is back or once the pod has been gone for<br />spec.sandbox.hostGraceSeconds (launch_node_gone). Unset takes the<br />class's seatPools.defaults, else 450, a five-minute segment's. |  | Maximum: 3600 <br />Minimum: 30 <br />Optional: \{\} <br /> |


#### SeatPoolDefaults



SeatPoolDefaults sizes the pods of a seat pool that does not size its own,
and the compute of every seat pod, which the class alone sets: a
Company's pools choose how many pods they run, within maxPods, and the
class what each of them may take, as it does for the data pods.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatPoolSettings](#seatpoolsettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `maxConcurrentTurns` _integer_ | maxConcurrentTurns is how many turn segments one seat pod runs at once<br />in the engine (the launch of a seat's executor, the collection of its<br />run and the review): Crewlet's<br />node.max_concurrent. Unset takes the engine's default, 32. A seat runs<br />one turn at a time, so a pod never runs more at once than it holds<br />seats; and an executor run is not a segment, as its turn gives the<br />place back while the run works. How many Direct ones a pod runs is<br />what its resources have room for. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `resources` _[ResourceRequirements](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#resourcerequirements-v1-core)_ | resources are the compute resources of every seat pod's engine<br />container, sized as data.resources says of a data pod's: the engine,<br />its providers' harness processes, the Direct executor runs of the seats<br />it holds, as many as fit, the stopped processes of each Direct run<br />parked on a person's question, and, one at a time, the export of a<br />Direct OpenCode run's session Crewlet saves or packs, up to about ten<br />times the session at its peak; a save waits while the container lacks<br />the room. Unset sets none, and each pod then takes on as many Direct<br />runs as its whole machine has room for, whatever else runs there. |  | Optional: \{\} <br /> |
| `terminationGracePeriodSeconds` _integer_ | terminationGracePeriodSeconds is how long a seat pod may take to stop.<br />A seat pod finishes the turn segments it runs in its own process<br />before it exits, with no bound of its own, and its own stop can take<br />about 145 s after them, so unset is 450 seconds: a long segment of five<br />minutes and the 150 s Crewlet asks for beside it on a pod that runs<br />seats, as for a data pod less its 5 s preStop sleep, which a seat pod<br />has none of, rather than the Kubernetes default of thirty seconds.<br />Beside its wait for turns the drain saves the session of each Direct<br />run whose session moved, for at most 30 s, which the segment holds<br />wherever it is 30 s or more. A seat's executor run is not waited for:<br />a Direct one on the pod ends with it, its box with the pod's sandboxes<br />volume, and Crewlet carries its round on in a fresh run, continuing its<br />newest save where one landed. |  | Maximum: 3600 <br />Minimum: 30 <br />Optional: \{\} <br /> |
| `scratchSizeLimit` _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#quantity-resource-api)_ | scratchSizeLimit caps the emptyDir a seat pod keeps its scratch store in,<br />and its /tmp and HOME: a store the engine deletes at every start, its<br />native library (about 20 MB, extracted at every start), and what the<br />processes it runs write outside a box, as data.scratchSizeLimit says of a<br />data pod, the stdio tool servers' packages and files and what a seat's<br />Direct executor run writes to /tmp or the engine's home outright among<br />them; and the executor sessions Crewlet keeps and saves of the pod's<br />runs while each is uploaded, and the session stores it rebuilds, held to<br />rooms of 1281 MiB a pod, as data.scratchSizeLimit says; and the copy the<br />engine keeps of its own log to answer from, 64 MiB at most. The 1425Mi<br />minimum holds the library, those rooms and the log beside a small scratch<br />store and the files of a few small processes, not a tool server's packages.<br />A pod that writes more is evicted, with every run and turn on it. Unset<br />is 10Gi.<br />It does not count the live output of the harnesses the engine runs on<br />the pod, which the volume holds beside what it counts: Crewlet captures<br />each one's output into files there and unlinks them as the harness<br />starts, 64 MiB of room as a call starts and up to 128 MiB while it runs,<br />for each of a provider's maxConcurrent processes, and the kubelet,<br />which measures the volume by the files it finds, counts none of it.<br />Crewlet bounds them itself; give the node's disk room for them above<br />the limit. |  | Optional: \{\} <br /> |
| `sandboxSizeLimit` _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#quantity-resource-api)_ | sandboxSizeLimit caps the emptyDir every seat pod keeps its sandboxes<br />in, at /var/lib/crewlet-sandboxes, apart from its scratch volume: the<br />boxes Crewlet makes on the pod itself for the executor runs it places<br />there, as data.sandboxSizeLimit says of a data pod: one for each run of<br />a seat the pod holds, up to its maxConcurrentRuns, and one for each run<br />parked on a person's question. A box holds an OpenCode save's staging<br />too, the session's export and its gzip, one at a time. A pod whose<br />boxes write more is evicted, with every run and turn on it. Unset is<br />20Gi. It bounds the boxes alone: what a run writes outside its box<br />counts against scratchSizeLimit. The boxes Crewlet keeps for their<br />conversations' next turns are held to it as data.sandboxSizeLimit says:<br />this limit less 5 GiB for each run a seat pod's seats may hold at once,<br />all of a Shared pool's seats counted on each of its pods and a PerSeat<br />pod's own seat on it, is a candidate for the company's one budget. |  | Optional: \{\} <br /> |


#### SeatPoolMode

_Underlying type:_ _string_

SeatPoolMode is how a seat pool runs the seats placed in it.

_Validation:_
- Enum: [Shared PerSeat]

_Appears in:_
- [SeatPool](#seatpool)
- [SeatPoolStatus](#seatpoolstatus)

| Field | Description |
| --- | --- |
| `Shared` | SeatPoolShared runs replicas pods that share the pool's seats between<br />them: Crewlet spreads them by what the seats' runs use, and a pod that<br />stops hands its seats to the others.<br /> |
| `PerSeat` | SeatPoolPerSeat runs replicas pods for each seat placed in the pool,<br />each holding that seat alone. It needs the class's<br />seatPools.allowPerSeat.<br /> |


#### SeatPoolPolicy

_Underlying type:_ _string_

SeatPoolPolicy is whether a class's companies may run seats on pods of
their own, outside the data pods.

_Validation:_
- Enum: [Forbidden Allowed]

_Appears in:_
- [SeatPoolSettings](#seatpoolsettings)

| Field | Description |
| --- | --- |
| `Forbidden` | SeatPoolsForbidden runs every seat on the data pods. A Company of the<br />class may declare no spec.topology.seatPools.<br /> |
| `Allowed` | SeatPoolsAllowed lets a Company declare seat pools, and opens the<br />leaf listener its seat pods join the company's event stream through<br />on every data pod of the class, from the data pod's first start, so<br />that a company adding its first pool restarts nothing.<br /> |


#### SeatPoolSettings



SeatPoolSettings is whether, and how far, a class's companies may run seats
on stateless pods of their own (a Company's spec.topology.seatPools). A seat
pod holds no data: it joins the company's event stream as a NATS leaf of the
data pods, keeps a scratch store it deletes at every start, and runs the
seats placed in its pool.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `policy` _[SeatPoolPolicy](#seatpoolpolicy)_ | policy is whether the class's companies may declare seat pools.<br />Changing it restarts every data pod of the class, which opens or<br />closes the leaf listener. | Forbidden | Enum: [Forbidden Allowed] <br />Optional: \{\} <br /> |
| `allowPerSeat` _boolean_ | allowPerSeat lets a Company declare a PerSeat pool, which runs one<br />pod (or two, a warm standby) for each seat placed in it. Each costs a<br />pod, and every pod's work grows with the number of seats of the<br />company, so it is off by default and meant for the few seats that<br />need a pod to themselves. It isolates a seat's compute and its<br />failures, not its credentials: every pod of a company can read the<br />company's whole secret store. |  | Optional: \{\} <br /> |
| `maxPods` _integer_ | maxPods is the most seat pods a Company of the class may run, all of<br />its pools together: each Shared pool's replicas, and each PerSeat<br />pool's replicas for every seat placed in it. The data pods are not<br />counted. Required with policy Allowed: a class's companies size their<br />own pools, and only this bounds how many seat pods a company of the<br />class runs. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `defaults` _[SeatPoolDefaults](#seatpooldefaults)_ | defaults size the pods of a pool that does not size its own. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `runtimeClassName` _string_ | runtimeClassName is the RuntimeClass the seat pods run with, in place<br />of podTemplate.spec.runtimeClassName, which the data pods keep: a<br />sandboxed runtime such as gVisor for the pods that run the seats'<br />executor boxes, the tenant's code, while the data pods, which hold<br />the company's stream and serve its API, run on the node's own. The<br />operator only names it: the RuntimeClass, and its runtime on the<br />nodes the class schedules onto, are the platform's. Seats not placed<br />in a pool run on the data pods, under their runtime. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### SeatPoolStatus



SeatPoolStatus is the state of one seat pool's pods.



_Appears in:_
- [TopologyStatus](#topologystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the pool's name. |  | MaxLength: 20 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `mode` _[SeatPoolMode](#seatpoolmode)_ | mode is how the pool runs its seats. |  | Enum: [Shared PerSeat] <br />Optional: \{\} <br /> |
| `replicas` _integer_ | replicas is the number of the pool's pods, every seat's together for<br />a PerSeat pool. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `readyReplicas` _integer_ | readyReplicas is the number of the pool's pods that are ready. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `updatedReplicas` _integer_ | updatedReplicas is the number of the pool's pods that run the<br />current pod template. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `seats` _integer_ | seats is the number of agent seats placed in the pool. |  | Minimum: 0 <br />Optional: \{\} <br /> |


#### SeatSandbox



SeatSandbox is what a seat's executor box reads beyond the Company's
spec.sandbox: its own provisioning and environment, the tool servers it is
given, and the bounds of one run. It maps onto Crewlet's role `sandbox`.
Nothing here picks the box's harness: every agent seat's executor is its
harness's own run on the provider it launches on, so a seat with no
spec.sandbox runs on the Company's settings alone. An empty
one says nothing, and the API refuses it.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatSpec](#seatspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `pauseTTLSeconds` _integer_ | pauseTTLSeconds is how long the seat's box stays paused while its run<br />waits on a person. Unset takes the Company's default; 0 never pauses.<br />Crewlet's `pause_ttl_seconds`. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `maxTurns` _integer_ | maxTurns caps the agentic rounds of one of the seat's executor runs.<br />Unset takes the Company's spec.sandbox.defaultMaxTurns, which leaves<br />runs uncapped unless it is set; 0 is uncapped, lifting a Company's cap<br />for this seat. A cap may be any size. Crewlet's `max_turns`. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `holdCheckSeconds` _integer_ | holdCheckSeconds is how often the seat's agent is asked again whether<br />to keep a run open for the work its finished turn left running: no<br />answer ends the run. Unset takes the Company's<br />spec.sandbox.defaultHoldCheckSeconds. Crewlet's `hold_check_seconds`. |  | Maximum: 86400 <br />Minimum: 60 <br />Optional: \{\} <br /> |
| `maxConcurrentRuns` _integer_ | maxConcurrentRuns caps how many of the seat's executor runs hold it at<br />once, at most one per conversation. Unset is two at once with<br />concurrency Fixed, and no fixed number with Auto, where its pod's room<br />and what the seat decides hold it back: set a number there for what<br />neither sees, as 1 for runs that share one test database. Below 1 is<br />refused, since a seat that can hold no run could take no turn, so the<br />zero value is "unset" and needs no pointer. Crewlet's<br />`max_concurrent_runs`. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `concurrency` _[RunConcurrency](#runconcurrency)_ | concurrency is how the seat takes on work related to none of the runs<br />it has, up to maxConcurrentRuns. Fixed starts another run whenever<br />there is room. Auto has the seat decide, while one of its runs works,<br />whether to take each new piece of work on now, finish first, or give it<br />to a run whose work it is part of, from what its runs work on and what<br />is left of its token budgets and of its providers' limits: one call on<br />spec.llm.intake a decision. Unset is Fixed. Crewlet's `concurrency`. |  | Enum: [Fixed Auto] <br />Optional: \{\} <br /> |
| `mcpServerRefs` _[LocalObjectReference](#localobjectreference) array_ | mcpServerRefs name the MCPServers the seat's executor box is given,<br />beside its tool bridge, which every executor box is given. Each must<br />reach the seat (the MCPServer's access): the engine refuses one that<br />does not, which its dry run reports as Invalid on the Seat. An entry<br />naming one that signs in with OAuth (its spec.oauth) holds the<br />company's document (Accepted=False with Conflict), as Crewlet refuses<br />it: a box is handed a server's credentials once, at its launch, and<br />cannot renew the access token, so it reaches that server's tools<br />through its tool bridge instead. Crewlet's mcp.servers. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `env` _[SeatEnvVar](#seatenvvar) array_ | env is the environment of the seat's executor runs, for the external<br />tokens its work needs: from Secrets, or provisioned by the engine,<br />such as the GitLab token a provisioning Integration mints for the<br />seat's account, which the engine gives its gitlab tool server too, so<br />both are one token. A run gets<br />its provider's whole env beneath this, so a variable named here wins<br />over the provider's of that name. A ClaudeCode sign-in here<br />(CLAUDE_CODE_OAUTH_TOKEN, ANTHROPIC_API_KEY, ANTHROPIC_AUTH_TOKEN or a<br />CLAUDE_CODE_USE_* toggle) keeps the provider's own sign-in out of the<br />box, its token or key and every sign-in in its env, a gateway's<br />bearer token or a cloud switch, while the rest of its env, such as a<br />gateway's address, still reaches the run: a seat meant to bypass the<br />gateway names ANTHROPIC_BASE_URL here itself. So does a Copilot<br />sign-in here (COPILOT_GITHUB_TOKEN, GH_TOKEN or GITHUB_TOKEN). The<br />seat's own credential for a tool, provisioned or a Secret key its<br />tool server is given too, is refused under a name its executor's<br />harness signs in by. A run that goes without the value of its sign-in<br />here, or of the address set beside it, starts signed in to no model,<br />never with the provider's sign-in in its place, and the engine logs it<br />(sandbox_run_not_signed_in): a run signs in only at the address that<br />sign-in was configured with. A sign-in optionalKeys lists is the<br />exception where the seat sets no address for it: the provider's is used<br />then, at the provider's address. It may not set<br />a variable Crewlet sets in a box itself, which<br />Crewlet refuses in every company document, and nor may a setup step's<br />env: CREWLET_GIT_ACCESS_FILE and CREWLET_GIT_URL, the file holding a<br />box's credential on Gitlet, the engine's own git host, and the base its<br />clones and pushes reach; CREWLET_WORKSPACE, the path of the box's<br />workspace; and CREWLET_CHECK_REPO, CREWLET_CHECK_SHA, CREWLET_CHECK_BASE,<br />CREWLET_CHECK_NAME, CREWLET_CHECK_ATTEMPT, CREWLET_CHECK_API and<br />CREWLET_CHECK_SUMMARY, what a check's box is told of the check it runs<br />(Crewlet's ReservedSandboxEnv). A box of a company the operator runs is<br />given CREWLET_WORKSPACE alone of them, since the operator does not offer<br />Gitlet, but the names are the engine's all the same. Crewlet's `env`, a<br />credential position. |  | MaxItems: 32 <br />Optional: \{\} <br /> |
| `optionalKeys` _string array_ | optionalKeys names variables of env whose value may go missing. An<br />executor run starts without a value that does not resolve, a Secret<br />that does not exist, holds no such key or holds an empty value, or a<br />provisioned value nothing has minted yet, whether or not it is listed<br />here: the run is the seat's turn itself, and refusing it would fail<br />every message the seat could answer meanwhile. Unlisted, the engine<br />logs each such value as a gap of the run (sandbox_env_unresolved), and<br />the operator reports an empty one on the Seat; listed, the variable is<br />left out quietly, as an absence that is expected, but for a value an<br />Integration mints for the seat, which is logged as awaited whatever<br />this says. A missing Secret or key under a listed variable is then no<br />failure of the Seat's references and holds nothing back. Under the<br />Enforce policy the operator also takes the value it pushed for it out<br />of the engine's secret store, and has the engine read the store again<br />whether or not the document can be applied, so no run starts with a<br />deleted Secret's value, but in a revision the engine runs that reads<br />the key as required (one from before the key was listed) or whose<br />reading the operator does not know (another document somebody else<br />activated), which keeps the value until the next document runs, and<br />that one is activated once with it and at once again without it; a<br />Secret key that is also read where it is required holds the document<br />while it is missing, and keeps the value it had in a revision the<br />engine runs that requires it too until the document applies. env wins<br />over a setup step's variable of the same name, and so does this list<br />over the step's optionalKeys for it. Crewlet's `optional_keys`. |  | MaxItems: 32 <br />items:MaxLength: 128 <br />items:MinLength: 1 <br />items:Pattern: `^[A-Za-z_][A-Za-z0-9_]*$` <br />Optional: \{\} <br /> |
| `setup` _[SandboxSetupStep](#sandboxsetupstep) array_ | setup is the seat's own provisioning of its executor box, applied<br />after the Company's. Crewlet's `setup`. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `browser` _boolean_ | browser gives the seat's executor a headless Chromium in its box, which<br />its harness drives through the box's own MCP server named browser.<br />Crewlet runs it only in a box pod, so the engine's dry run refuses it,<br />as Invalid on the Seat, unless the Company's class has boxPods, and on<br />a model provider whose webTools is Denied. The box image needs Node.js<br />22 or later, npm and a Chromium (boxPods.image). Crewlet's `browser`. |  | Optional: \{\} <br /> |


#### SeatSpec



SeatSpec is one seat of a company: an AI agent or a person. It renders to
one entry of Crewlet's roles, nested under its unit's.



_Appears in:_
- [Seat](#seat)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `companyRef` _[CompanyReference](#companyreference)_ | companyRef names the Company this seat belongs to. Immutable. |  | Required: \{\} <br /> |
| `handle` _string_ | handle is the seat's canonical slug. Unset is the Seat's<br />metadata.name. Crewlet derives the seat's identity, and with it the<br />seat's memory, from the company name and the handle, so the handle<br />cannot be changed; a Seat deleted and created again with the same<br />handle gets its memory back. Crewlet's `handle`. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-z0-9][a-z0-9-]*$` <br />Optional: \{\} <br /> |
| `kind` _[SeatKind](#seatkind)_ | kind is whether the seat is an AI agent or a person. Crewlet's `kind`. | Agent | Enum: [Agent Human] <br />Optional: \{\} <br /> |
| `displayName` _string_ | displayName is the seat's name as people read it, such as "Ana".<br />Unset is the handle. Crewlet's `name`. It is for reading only: one<br />seat names another, a unit its lead and a seat what it manages, by the<br />handle, so two Seats may share a displayName. |  | MaxLength: 256 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `title` _string_ | title is what the seat does, such as "Platform Engineer" or<br />"Founder", so the displayName can be anything. Crewlet's `title`: it<br />stands beside the name wherever the seat is introduced, and a<br />colleague finds the seat by it. One line, not blank: Crewlet refuses<br />a control character or a line or paragraph separator in it. |  | MaxLength: 100 <br />MinLength: 1 <br />Pattern: `^[^\p\{Cc\}\p\{Zl\}\p\{Zp\}]*[^\p\{Cc\}\p\{Z\}][^\p\{Cc\}\p\{Zl\}\p\{Zp\}]*$` <br />Optional: \{\} <br /> |
| `email` _string_ | email is the seat's email address. Crewlet's `email`. Each seat has its<br />own: the engine finds a seat by its address, compared lower-cased and<br />with any plus tag dropped, so a Seat whose address another Seat's<br />matches that way is reported as a Conflict. |  | MaxLength: 254 <br />MinLength: 3 <br />Pattern: `^[^@\s]+@[^@\s]+$` <br />Optional: \{\} <br /> |
| `unitRef` _[LocalObjectReference](#localobjectreference)_ | unitRef names the Unit, in this namespace, the seat belongs to. Unset<br />is a seat outside every unit, such as a chief executive. |  | Optional: \{\} <br /> |
| `goal` _string_ | goal is what the seat is for; it reaches the seat's prompt. Crewlet's<br />`goal`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `backstory` _string_ | backstory is who the seat is; it reaches the seat's prompt. Crewlet's<br />`backstory`. |  | MaxLength: 8192 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `responsibilities` _string array_ | responsibilities are what the seat owns. Crewlet's<br />`responsibilities`. |  | MaxItems: 32 <br />items:MaxLength: 1024 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `behavioralGuidelines` _string array_ | behavioralGuidelines are how the seat should work. Crewlet's<br />`behavioral_guidelines`. |  | MaxItems: 32 <br />items:MaxLength: 1024 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `manages` _[ManagedReference](#managedreference) array_ | manages names the seats and units this seat manages; a unit stands<br />for every seat in it and below it. Crewlet's `manages`, which names a<br />Seat by its handle and a Unit by its metadata.name, the Unit's key; a<br />key that is also a seat's handle reads as the seat, so a Unit named so<br />is refused here as a Conflict. |  | MaxItems: 64 <br />Optional: \{\} <br /> |
| `tokenBudget` _[TokenBudget](#tokenbudget)_ | tokenBudget caps the tokens this seat may spend per window, on top of<br />the Company's caps. Crewlet refuses a window below<br />turn_engine.executor_min_budget_tokens (Crewlet's default unless the<br />Company's spec.engineConfig sets turn_engine) on an Agent seat: an<br />executor launch needs that much of the window left, so the seat would<br />never launch one. The refusal comes from the engine's dry run, Invalid<br />on the Seat. Crewlet's `token_budget`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `llm` _[SeatLLM](#seatllm)_ | llm is the model providers the seat runs on. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `mcp` _[MCPCredentials](#mcpcredentials) array_ | mcp are the seat's own tool-server credentials, which make it act as<br />itself on each server, and its own settings, such as the channel cache<br />of slack-mcp-server, which no other seat may share. They are merged<br />over its unit's, per variable. One entry per server, keyed by its<br />name. A credential of a vendor the engine provisions for the company<br />(GitLab under provisioning Engine, Cloudflare, Scaleway, Google Cloud,<br />an Atlassian organization) is never given here: the engine hands the seat's own to that vendor's server itself, and refuses<br />one given here, which the engine's dry run reports as Invalid on the<br />Seat. A credential given here is the seat's alone: Crewlet refuses a<br />Secret key another seat or an Integration names too. An entry holds<br />values for a server that reaches the seat (the MCPServer's access) and<br />grants nothing: one for a server that does not reach it is refused the<br />same way, unless the server is named github, gitlab,<br />atlassian, jira or confluence, which Crewlet reads itself. Crewlet's<br />`mcp_env`, a credential position. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `mcpLimits` _[MCPLimit](#mcplimit) array_ | mcpLimits narrow the tool servers granted to this seat: a server<br />turned off for it, a tool held at Approve or Blocked. One entry per<br />server, keyed by its name. They never widen a grant: the seat is held<br />to the strictest of its own limits, every enclosing unit's and the<br />MCPServer's own. Agent seats only. Crewlet's `mcp_limits`, which the<br />engine lets the seat's lead narrow and only an administrator lift. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `sandbox` _[SeatSandbox](#seatsandbox)_ | sandbox is the seat's own settings for its executor's box, which runs<br />whether or not it is set. Unset takes the Company's spec.sandbox alone.<br />Agent seats only. Crewlet's `sandbox`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `placement` _[SeatPlacement](#seatplacement)_ | placement is where the seat runs. Unset runs it in the Company's<br />spec.topology.defaultSeatPool. |  | Optional: \{\} <br /> |
| `paused` _boolean_ | paused says whether the seat may take work. True pauses it: it starts<br />no new turn, the mail it is sent waits on its inbox in order, and its<br />schedules' fires are skipped rather than queued; the turn it is on<br />finishes first unless stopRunning is set. False resumes it, and what<br />waited is delivered first. Unset leaves the seat's pause to the people<br />who run the company in the engine's dashboard: the operator reports a<br />pause they take, and never lifts it.<br />A pause is not part of the company document. Crewlet keeps it in its<br />coordination store, changed through its operator catalogue's<br />pause_seat and resume_seat tools, which the operator calls under the<br />Company's Enforce policy whenever the seat's pause differs from this<br />field; under Observe and Seed it only reports the difference. |  | Optional: \{\} <br /> |
| `pauseReason` _string_ | pauseReason is why the seat is paused, shown on the seat and in its<br />feed in the engine. Only with paused true. The engine keeps the<br />reason a pause was taken with, so a reason changed while the seat<br />stays paused shows from the seat's next pause on. Crewlet's pause<br />`reason`. |  | MaxLength: 500 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `stopRunning` _boolean_ | stopRunning ends the seat's running work when it is paused, rather<br />than letting it finish: the turn it is on at its next round, and its<br />executor run, launching or running, at once, its tool bridge closed,<br />what it spent charged and its box reclaimed. What was stopped is not<br />run again, and the engine records the stop as the operator's. A run<br />parked on a person's question stays parked behind the pause. Only with<br />paused true. Setting it on a seat already paused stops its running<br />work then; unsetting it changes nothing, since a stopped turn stays<br />stopped. Crewlet's pause `stop_running`. |  | Optional: \{\} <br /> |
| `integrations` _[SeatIntegrations](#seatintegrations)_ | integrations is the seat's own identity on the company's<br />integrations. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `project` _string_ | project is the tracker project a seat outside every unit owns, by its<br />key; a seat in a unit takes its unit's. Crewlet requires a container<br />key to be an upper-case letter followed by 1 to 9 upper-case letters or<br />digits, such as LEAD. Crewlet's `project`. |  | MaxLength: 10 <br />MinLength: 2 <br />Pattern: `^[A-Z][A-Z0-9]\{1,9\}$` <br />Optional: \{\} <br /> |
| `space` _string_ | space is the knowledge container a seat outside every unit owns, by<br />its key, which follows the same rule as project; a seat in a unit<br />takes its unit's. Crewlet's `space`. |  | MaxLength: 10 <br />MinLength: 2 <br />Pattern: `^[A-Z][A-Z0-9]\{1,9\}$` <br />Optional: \{\} <br /> |
| `contact` _[SeatContact](#seatcontact)_ | contact is how agents reach the person in a Human seat on a vendor's<br />chat surface or tool, and how what the person does there reaches the<br />engine as theirs. It applies to Human seats only, and is optional: a<br />person who works only through the engine's dashboard has no account to<br />name, and signs in on the seat through the engine's own identity<br />directory. On a company that talks on Slack (a Slack Integration, or a<br />seat's Slack app) the engine warns of a Human seat with no slackUserID,<br />since nothing addressed to it there reaches anybody; a GitHub, GitLab<br />or Atlassian account does not count, and the operator records the<br />warning as an EngineWarnings event on the Company. On Chatlet, which a<br />company without Slack talks on, the person reads the rooms on the<br />dashboard as their seat, and nothing is warned. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `availability` _string_ | availability tells colleagues of a Human seat when to expect an<br />answer, such as "CET business hours". Crewlet's `availability`. |  | MaxLength: 256 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### SeatStatus



SeatStatus is what the operator observed about a Seat.

_Validation:_
- MinProperties: 1

_Appears in:_
- [Seat](#seat)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions are Accepted (the Company exists, and no other Seat has the<br />handle, the email or a contact account; Conflict names the other),<br />ResolvedRefs (the unit, the providers, the tool servers and every<br />Secret key exist), Applied (the seat is in the revision the engine<br />runs), and on an Agent seat Ready and, once the engine runs it, Paused<br />(whether the engine holds it paused, and whether that is what<br />spec.paused asks). Ready is True, LeaseHeld, while an engine node holds<br />the seat's lease and runs it, naming the provider its executor runs on<br />and the pod it runs in; False while none does (Unplaced, or<br />PoolNotFound). A Seat that gives a connected module a credential has<br />SignedIn too: whether the engine took it. |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the metadata.generation this status describes. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `handle` _string_ | handle is the seat's handle: spec.handle, or the metadata.name. |  | MaxLength: 63 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `seatID` _string_ | seatID is the seat's identity in the engine, derived from the company<br />name and the handle, so that callers need not derive it themselves.<br />Unset for a Human seat, which the engine does not run and gives no<br />identity, and for a seat whose handle another Seat derives too. |  | MaxLength: 36 <br />MinLength: 36 <br />Optional: \{\} <br /> |
| `placement` _[SeatPlacementStatus](#seatplacementstatus)_ | placement is where the engine runs the seat. Unset for a Human seat,<br />which the engine does not run. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `integrations` _[SeatIntegrationsStatus](#seatintegrationsstatus)_ | integrations is the addresses the seat's vendor apps must use. Unset<br />for a Human seat, which has no vendor apps of its own. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `pause` _[SeatPauseStatus](#seatpausestatus)_ | pause is the seat's pause while the engine holds it paused, whoever<br />paused it: the operator, for spec.paused, or a person in the engine's<br />dashboard. Unset while the seat takes work. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### SecondFactor

_Underlying type:_ _string_

SecondFactor is whether the companies of a class must require a second factor
of a person signing in with a password, or may let them sign in with the
password alone. It maps onto Crewlet's api.auth.limits.second_factor
(Required is `required`, Optional is `optional`).

_Validation:_
- Enum: [Required Optional]

_Appears in:_
- [SignInSettings](#signinsettings)

| Field | Description |
| --- | --- |
| `Required` | SecondFactorRequired holds every company of the class to a second<br />factor: everyone who signs in with a password also gives a code from an<br />authenticator app, and a person without one sets it up at their first<br />sign-in. A company's spec.signIn.requireSecondFactor false is refused.<br />It is Crewlet's default.<br /> |
| `Optional` | SecondFactorOptional lets a company of the class choose, with its<br />spec.signIn.requireSecondFactor, to let people sign in with a password<br />alone. A company that says nothing still requires one.<br /> |


#### SecretEnvVar



SecretEnvVar is a named credential delivered as an environment variable,
such as a harness's model key. Crewlet treats every value in the
positions that use this type as a credential, so a literal value is not
accepted: the value always comes from a Secret.



_Appears in:_
- [LLMProviderSpec](#llmproviderspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the variable's name. It may not be one bash or dash keeps for<br />itself, such as UID, RANDOM or SHLVL: not every box's shell would hand<br />a run's commands the value (Crewlet's envref.Exported). |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^[A-Za-z_][A-Za-z0-9_]*$` <br />Required: \{\} <br /> |
| `valueFrom` _[SecretValueSource](#secretvaluesource)_ | valueFrom is the Secret key the value is read from. |  | Required: \{\} <br /> |


#### SecretKeyReference



SecretKeyReference selects one key of a Secret in the referring object's
namespace. The operator reads the value when it renders the company and
pushes it into the engine's encrypted secret store; the value itself never
appears in the company document, in a pod template or in any status.



_Appears in:_
- [AWSIntegration](#awsintegration)
- [AppleAdsConnection](#appleadsconnection)
- [AtlassianIntegration](#atlassianintegration)
- [CloudflareIntegration](#cloudflareintegration)
- [ConfluenceIntegration](#confluenceintegration)
- [DigitalOceanIntegration](#digitaloceanintegration)
- [GitHubIntegration](#githubintegration)
- [GitLabEngineProvisioning](#gitlabengineprovisioning)
- [GitLabIntegration](#gitlabintegration)
- [GoogleCloudIntegration](#googlecloudintegration)
- [GoogleOAuthClient](#googleoauthclient)
- [HarnessAuth](#harnessauth)
- [JiraIntegration](#jiraintegration)
- [MetaAdsIntegration](#metaadsintegration)
- [ModuleSetting](#modulesetting)
- [ScalewayIntegration](#scalewayintegration)
- [SeatCredentialSource](#seatcredentialsource)
- [SecretValueSource](#secretvaluesource)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the metadata.name of the Secret. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `key` _string_ | key is the key within the Secret's data. |  | MaxLength: 253 <br />MinLength: 1 <br />Pattern: `^[-._a-zA-Z0-9]+$` <br />Required: \{\} <br /> |


#### SecretReference



SecretReference names a whole Secret in the referring object's namespace.
It is used where one credential is several values that are always issued
together (a Slack app's bot token and signing secret, for example); the
field that holds the reference documents the keys the Secret must carry.



_Appears in:_
- [CompanyEngineBackup](#companyenginebackup)
- [CompanyObjects](#companyobjects)
- [CompanyStatus](#companystatus)
- [FounderSeed](#founderseed)
- [GitHubApp](#githubapp)
- [SlackSeatIntegration](#slackseatintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the metadata.name of the Secret. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |


#### SecretValueSource



SecretValueSource says where a credential's value comes from. It has one
member today; it is a struct so that a second source can be added without
reshaping every list that carries credentials.



_Appears in:_
- [EnvVar](#envvar)
- [MCPCredentialValue](#mcpcredentialvalue)
- [MCPEnvVar](#mcpenvvar)
- [MCPHeader](#mcpheader)
- [MCPOAuth](#mcpoauth)
- [SandboxEnvVar](#sandboxenvvar)
- [SandboxFile](#sandboxfile)
- [SecretEnvVar](#secretenvvar)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretKeyRef` _[SecretKeyReference](#secretkeyreference)_ | secretKeyRef selects the Secret key that holds the value. |  | Required: \{\} <br /> |


#### SignInSettings



SignInSettings are the limits a class holds its companies' own sign-in policy
(Company spec.signIn) within, Crewlet's api.auth.limits, and the issuer its
companies may sign people in through. They are the platform's, since they
bound how far a tenant may weaken how people sign in.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secondFactor` _[SecondFactor](#secondfactor)_ | secondFactor is whether every company of the class must require a<br />code from an authenticator app at a password sign-in (Required), or<br />may let people sign in with the password alone (Optional). Crewlet's<br />api.auth.limits.second_factor.<br />Optional is refused by Crewlet on an address a browser reaches over<br />the network unless acceptInsecure acknowledges it, and the engine<br />judges that by where it is told people reach it, the Company's<br />status.endpoints.dashboardBaseURL: a host of localhost (in any case)<br />or a loopback IP, such as the http://localhost:8080 of a company<br />reached through kubectl port-forward, needs no acknowledgement, and<br />any other host does. A company of the class whose address needs one<br />it does not have keeps its engine's pods as they are, with<br />RuntimeReady=False InsecureSignInNotAcknowledged, rather than start<br />an engine that refuses to boot. The engine reads its limits only at<br />start, so a change to any of them restarts each company's data pod. | Required | Enum: [Required Optional] <br />Optional: \{\} <br /> |
| `acceptInsecure` _boolean_ | acceptInsecure acknowledges that a company of the class lets people<br />sign in with a password alone on an address a browser reaches over<br />the network: it is what lets secondFactor Optional run there, and<br />applies to secondFactor Optional only. It lifts nothing else, plain<br />http on such an address included, which the engine warns of either<br />way. While it is set the engine logs a config_advisory line at WARN<br />at every start, saying the insecure sign-in settings are allowed at<br />its address, for as long as the class sets it. Crewlet's<br />api.auth.accept_insecure. |  | Optional: \{\} <br /> |
| `minPasswordLength` _integer_ | minPasswordLength is the shortest password floor a company of the<br />class may set, from 12 to 256 characters. Unset is Crewlet's own 12.<br />Crewlet's api.auth.limits.min_password_length. |  | Maximum: 256 <br />Minimum: 12 <br />Optional: \{\} <br /> |
| `maxSessionLifetimeSeconds` _integer_ | maxSessionLifetimeSeconds is the longest a company of the class may<br />let a session live from sign-in, from an hour (3600) to 30 days<br />(2592000). Unset is 30 days. Crewlet's<br />api.auth.limits.max_session_lifetime. |  | Maximum: 2.592e+06 <br />Minimum: 3600 <br />Optional: \{\} <br /> |
| `maxIdleTimeoutSeconds` _integer_ | maxIdleTimeoutSeconds is the longest a company of the class may let a<br />session sit unused, from 15 minutes (900) to 30 days (2592000). Unset<br />is 30 days. Crewlet's api.auth.limits.max_idle_timeout. |  | Maximum: 2.592e+06 <br />Minimum: 900 <br />Optional: \{\} <br /> |
| `maxStepUpSeconds` _integer_ | maxStepUpSeconds is the longest a company of the class may let one<br />proof of identity authorise sensitive changes, from 5 minutes (300) to<br />a day (86400). Unset is a day. Crewlet's api.auth.limits.max_step_up. |  | Maximum: 86400 <br />Minimum: 300 <br />Optional: \{\} <br /> |
| `maxIssuerGraceSeconds` _integer_ | maxIssuerGraceSeconds is the longest a company of the class may let a<br />session opened through its OpenID Connect issuer go on while the issuer<br />does not confirm it, from none (0) to a day (86400). Unset is a day. At<br />less than 4 hours (14400), a company that sets no issuerGraceSeconds of<br />its own is held to it. Crewlet's api.auth.limits.max_issuer_grace. |  | Maximum: 86400 <br />Minimum: 0 <br />Optional: \{\} <br /> |
| `oidcIssuer` _string_ | oidcIssuer is the OpenID Connect issuer a company of the class may sign<br />people in through, exactly as its ID tokens name it: an https URL with<br />no query, fragment or user information, in printable ASCII (an<br />internationalized host in its ASCII form). A company signs in through it<br />once its own spec.signIn.oidcClientID names its client there, and is<br />trusted for which person is at the keyboard and nothing else: the<br />company's people, seats and permissions stay its own. With it, a session<br />lives at most 7 days (maxSessionLifetimeSeconds 604800 at most, and the<br />engine's default). Crewlet's api.auth.oidc.issuer. |  | MaxLength: 2048 <br />MinLength: 9 <br />Pattern: `^[!-~]+$` <br />Optional: \{\} <br /> |
| `oidcOfflineAccess` _boolean_ | oidcOfflineAccess asks the issuer for the offline_access scope at every<br />sign-in, for an issuer that gives a refresh token only then: Crewlet asks<br />the issuer about each session every hour, and needs one to ask with. With<br />it, a session still ends once the person's account at the issuer is<br />closed, but not at a sign-out there that Crewlet never heard of. Unset is<br />false. Crewlet's api.auth.oidc.offline_access. |  | Optional: \{\} <br /> |


#### SlackIntegration



SlackIntegration turns Slack on for a company. It maps onto Crewlet's
integrations.slack. Slack has no company-wide credential: every agent seat
that speaks on Slack has its own app, in its Seat's spec.integrations.slack.



_Appears in:_
- [IntegrationSpec](#integrationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `typingStatus` _[WorkingStatus](#workingstatus)_ | typingStatus is when a seat shows that it is working. Unset takes<br />Crewlet's default, Always. Crewlet's `typing_status`. |  | Enum: [Always Addressed] <br />Optional: \{\} <br /> |
| `statusPhrases` _[StatusPhrases](#statusphrases)_ | statusPhrases replaces the words the working indicator shows.<br />Crewlet's `status_phrases`. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### SlackSeatIntegration



SlackSeatIntegration is a seat's own Slack app, so the seat posts as itself.
It maps onto Crewlet's role integrations.slack and needs the company's Slack
Integration. Slack gives a bot no role: what the app may do is the bot token
scopes of its manifest, and where it may do it is the channels it is
invited to, so the block holds no access of its own.



_Appears in:_
- [SeatIntegrations](#seatintegrations)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | enabled is whether the seat is on Slack. False keeps the block, and<br />the engine revokes the app's bot token rather than deleting the app;<br />turning it back on needs a person to approve the install again.<br />Crewlet's `enabled`. |  | Required: \{\} <br /> |
| `credentialsSecretRef` _[SecretReference](#secretreference)_ | credentialsSecretRef is a Secret holding the app's credentials under<br />the keys botToken (the bot token) and signingSecret (which verifies<br />the app's webhooks). Crewlet's `bot_token` and `signing_secret`, both<br />credential positions. Rewriting the Secret rotates them without a<br />restart. The Secret is the seat's alone: Crewlet refuses one another<br />seat or an Integration names too. |  | Required: \{\} <br /> |


#### SlackSeatStatus



SlackSeatStatus is the Slack side of a seat, as the operator computed it.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SeatIntegrationsStatus](#seatintegrationsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `requestURL` _string_ | requestURL is the URL the seat's Slack app must deliver events to: its<br />Event Subscriptions request URL, <publicBaseURL>/webhooks/slack/<handle>,<br />where publicBaseURL is the Company's status.endpoints.publicBaseURL.<br />It is set whenever the Company has a Slack Integration and a public<br />base URL, whether or not this Seat sets spec.integrations.slack: a<br />platform that creates the seat's Slack app needs the URL for the app's<br />manifest before the app, and so its credentials, exist. Derived from<br />the handle, which never changes, it never changes for a seat either. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### StatusPhrases



StatusPhrases replaces the words a seat's working indicator shows. Each line
completes the sentence "<seat> is …", and one line is picked per phase.
Each list maps onto the same-named list of Crewlet's status_phrases.

_Validation:_
- MinProperties: 1

_Appears in:_
- [SlackIntegration](#slackintegration)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `execute` _string array_ | execute is shown while the seat works. |  | MaxItems: 32 <br />items:MaxLength: 256 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `review` _string array_ | review is shown while the reviewer judges the seat's work. |  | MaxItems: 32 <br />items:MaxLength: 256 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `default` _string array_ | default is shown in any phase without lines of its own. |  | MaxItems: 32 <br />items:MaxLength: 256 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |


#### StreamMode

_Underlying type:_ _string_

StreamMode is where a company's event stream runs.

_Validation:_
- Enum: [Embedded]

_Appears in:_
- [StreamSettings](#streamsettings)

| Field | Description |
| --- | --- |
| `Embedded` | StreamModeEmbedded runs NATS JetStream inside the engine process, with<br />its data on the data volume. An external NATS cluster is not offered in<br />v1alpha1.<br /> |


#### StreamSettings



StreamSettings is how a company's event stream runs.

_Validation:_
- MinProperties: 1

_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mode` _[StreamMode](#streammode)_ | mode is where the stream runs. Embedded is the only mode in v1alpha1. | Embedded | Enum: [Embedded] <br />Optional: \{\} <br /> |


#### TelemetrySettings



TelemetrySettings sends the engine's traces and metrics to an OpenTelemetry
collector. The engine reads its exporter configuration from the standard
OTEL_* environment variables, which the operator sets from these fields;
with an endpoint set, Crewlet exports metrics as well as traces, and the
two cannot be turned off separately (OTEL_ names are the operator's, so
OTEL_METRICS_EXPORTER cannot be set in env). A seat's executor run exports
its traces to its own engine pod's listener, on loopback, with a token
signed for its one run, and the engine forwards them to this collector with
the headers below, which never enter the box.



_Appears in:_
- [EngineClassSpec](#engineclassspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `otlpEndpoint` _string_ | otlpEndpoint is the collector's OTLP/HTTP endpoint<br />(OTEL_EXPORTER_OTLP_ENDPOINT). |  | MaxLength: 2048 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `headersSecretRef` _[NamespacedSecretKeyReference](#namespacedsecretkeyreference)_ | headersSecretRef is a Secret key holding the headers sent to the<br />collector, in the OTEL_EXPORTER_OTLP_HEADERS format<br />(key1=value1,key2=value2), usually to authenticate. The operator copies<br />the value into a Secret it owns in each Company's namespace and<br />references it from the pod; the value never appears in the pod<br />template. It is in the engine's environment, which code the tenant<br />runs in the pod can read, so it reaches every tenant of the class: use<br />a credential that may only write telemetry, scoped per tenant where<br />the collector allows it. |  | Optional: \{\} <br /> |


#### TokenBudget



TokenBudget caps how many LLM tokens may be spent per calendar window on the
company's clock (spec.timeZone of the Company). Every window is optional and
independent; an absent window is uncapped. It maps onto Crewlet's
token_budget block.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyAssistant](#companyassistant)
- [CompanySpec](#companyspec)
- [SeatSpec](#seatspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `day` _integer_ | day is the most tokens one local day, midnight to midnight, may spend. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `week` _integer_ | week is the most tokens one ISO week, starting on Monday, may spend. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `month` _integer_ | month is the most tokens one calendar month may spend. |  | Minimum: 1 <br />Optional: \{\} <br /> |


#### TokenDigest



TokenDigest names an API token by its id and the SHA-256 of its value.



_Appears in:_
- [APITokensStatus](#apitokensstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `id` _string_ | id is the token's id in api.auth.tokens, such as operator or access. |  | MaxLength: 58 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `sha256` _string_ | sha256 is the lowercase hex SHA-256 of the token's value. |  | MaxLength: 64 <br />MinLength: 64 <br />Pattern: `^[0-9a-f]\{64\}$` <br />Required: \{\} <br /> |


#### TopologyStatus



TopologyStatus is the state of a company's pods.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyStatus](#companystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `data` _[DataTopologyStatus](#datatopologystatus)_ | data is the state of the data pods. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `seatPools` _[SeatPoolStatus](#seatpoolstatus) array_ | seatPools is the state of each seat pool's pods. |  | MaxItems: 8 <br />Optional: \{\} <br /> |


#### TrackerBackend

_Underlying type:_ _string_

TrackerBackend is which work tracker a company runs. It maps onto Crewlet's
tracker.backend (Worklet is `worklet`, Jira is `jira`, None is `none`).

_Validation:_
- Enum: [Worklet Jira None]

_Appears in:_
- [TrackerSettings](#trackersettings)

| Field | Description |
| --- | --- |
| `Worklet` | TrackerWorklet is Worklet, the engine's own tracker.<br /> |
| `Jira` | TrackerJira is Jira, connected by the company's Jira Integration.<br /> |
| `None` | TrackerNone is a company with no tracker.<br /> |


#### TrackerSettings



TrackerSettings is which work tracker a company runs. It maps onto
Crewlet's tracker block.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `backend` _[TrackerBackend](#trackerbackend)_ | backend is which tracker the company runs. | Worklet | Enum: [Worklet Jira None] <br />Optional: \{\} <br /> |


#### UnconfirmedRevision



UnconfirmedRevision is a write of the company document whose activation the
engine could not confirm.



_Appears in:_
- [ConfigStatus](#configstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `revisionID` _string_ | revisionID is the revision the engine stored for the write. |  | MaxLength: 128 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `baseRevisionID` _string_ | baseRevisionID is the revision the write was built on, which its<br />activation was conditioned on. Empty for a write into an engine that<br />ran no document, conditioned on there being none. |  | MaxLength: 128 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `appliedHash` _string_ | appliedHash is the appliedHash of the write: the rendered document's<br />and its values' hash as they were when it was written, which<br />status.config.appliedHash records once the engine is seen running the<br />revision. |  | MaxLength: 128 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `writtenAt` _[Time](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#time-v1-meta)_ | writtenAt is when the operator wrote it. A write the engine is seen<br />running is recorded as applied when the operator found it, since<br />nothing says when its activation landed; a seed taken from overtaken,<br />which nothing waits on, as applied when it was written. |  | Required: \{\} <br /> |
| `objects` _[AppliedObjectCounts](#appliedobjectcounts)_ | objects counts the objects the revision was rendered from, which<br />status.config.objects records once the engine is seen running it. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `replaced` _[ReplacedRevision](#replacedrevision)_ | replaced says what the write replaced where that was more than the<br />operator's own document, which ConfigApplied and a Warning event report<br />once the engine is seen running the revision, as they report a write the<br />engine confirmed: Unsealed, a revision the engine stores without a seal,<br />which the write replaces reading nothing from it; Drifted, a revision<br />the operator did not write whose document differed from the rendered<br />one, at driftedAt. Unset for any other base, and for a reload: its base<br />is a write of the operator's, and where that write is recorded here too,<br />the revision found running reports what that write replaced, once,<br />whichever of the two it is. |  | Enum: [Unsealed Drifted] <br />Optional: \{\} <br /> |
| `driftedAt` _string_ | driftedAt names where the Drifted revision the write replaced differed<br />from the rendered document, as ConfigApplied names it: up to five<br />places, and how many more there were. |  | MaxLength: 32768 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `documentSHA256` _string_ | documentSHA256 is set for a reload: the SHA-256, in hex, of the<br />document of the revision it activates again, as the engine answered<br />it. The engine activates again whichever revision is active when the<br />request lands, so the revision it stored is the operator's only where<br />its document is that one; one found running another document was a<br />reload of a revision somebody activated in between, and goes. |  | MaxLength: 64 <br />MinLength: 64 <br />Pattern: `^[0-9a-f]\{64\}$` <br />Optional: \{\} <br /> |


#### Unit



Unit is one node of a company's org chart. Units nest through
spec.parentRef; Seats join one through spec.unitRef.

The Unit's metadata.name is the unit's stable id in Crewlet, which has its
own rules: it must start with a lowercase letter and be at most 64
characters, and may hold lowercase letters, digits and '-'. (Crewlet also
admits '_' in a unit id, which no Kubernetes name can hold.)





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `crewlet.ai/v1alpha1` | | |
| `kind` _string_ | `Unit` | | |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  | Optional: \{\} <br /> |
| `spec` _[UnitSpec](#unitspec)_ | spec is the unit's desired state. |  | Required: \{\} <br /> |
| `status` _[UnitStatus](#unitstatus)_ | status is the unit's observed state. |  | MinProperties: 1 <br />Optional: \{\} <br /> |


#### UnitSpec



UnitSpec is one node of a company's org chart: a division, a team, a squad.
It renders to one entry of Crewlet's units, nested under its parent's.



_Appears in:_
- [Unit](#unit)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `companyRef` _[CompanyReference](#companyreference)_ | companyRef names the Company this unit belongs to. Immutable. |  | Required: \{\} <br /> |
| `displayName` _string_ | displayName is the unit's name as people read it, in prompts and on<br />boards. Unset is the Unit's metadata.name. The metadata.name itself is<br />the unit's stable id, which survives a rename. Crewlet's `name`; the<br />metadata.name is Crewlet's `id`, the key a seat's manages entry names<br />the unit by. The displayName is for reading only: nothing refers to a<br />unit by it, so two Units may share one. |  | MaxLength: 256 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `type` _[UnitType](#unittype)_ | type is an informational label. Crewlet's `type`. |  | Enum: [Division Department Group Team Squad Pod Guild Chapter Unit] <br />Optional: \{\} <br /> |
| `parentRef` _[LocalObjectReference](#localobjectreference)_ | parentRef names the Unit this one belongs to. Unset makes it a<br />top-level unit. A parent that does not exist, or a chain of parents<br />that leads back to this unit, is reported on this Unit. |  | Optional: \{\} <br /> |
| `leadRef` _[LocalObjectReference](#localobjectreference)_ | leadRef names the Seat that leads the unit. Unset inherits the<br />parent's lead. Crewlet's `lead`. |  | Optional: \{\} <br /> |
| `purpose` _string_ | purpose is what the unit is for. Crewlet's `purpose`. |  | MaxLength: 2048 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `goals` _string array_ | goals are what the unit is working toward. Crewlet's `goals`. |  | MaxItems: 32 <br />items:MaxLength: 1024 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `channel` _string_ | channel is the unit's channel on the company's chat surface, by name,<br />such as platform; child units without one inherit it. On Chatlet, the<br />engine's own chat and the surface of a company that declares no Slack<br />Integration, each channel a unit names is a room<br />whose members follow the org chart. Crewlet takes lowercase letters,<br />digits, - and _, starting with a letter or a digit, up to 64<br />characters: the name itself, never #platform or a vendor's channel id.<br />On Chatlet a room belongs to one unit, so Crewlet refuses a second unit<br />naming the same channel; a child unit that should share its parent's<br />room names none. Crewlet's `channel`. |  | MaxLength: 64 <br />MinLength: 1 <br />Pattern: `^[a-z0-9][a-z0-9_-]\{0,63\}$` <br />Optional: \{\} <br /> |
| `knowledge` _string array_ | knowledge are free-text references to knowledge the unit relies on.<br />They are not a read scope. Crewlet's `knowledge`. |  | MaxItems: 32 <br />items:MaxLength: 1024 <br />items:MinLength: 1 <br />Optional: \{\} <br /> |
| `project` _string_ | project is the tracker project the unit files work in, by its key.<br />Crewlet requires a container key to be an upper-case letter followed<br />by 1 to 9 upper-case letters or digits, such as PLAT. Crewlet's<br />`project`. |  | MaxLength: 10 <br />MinLength: 2 <br />Pattern: `^[A-Z][A-Z0-9]\{1,9\}$` <br />Optional: \{\} <br /> |
| `space` _string_ | space is the knowledge container the unit writes pages in, by its<br />key, which follows the same rule as project. Crewlet's `space`. |  | MaxLength: 10 <br />MinLength: 2 <br />Pattern: `^[A-Z][A-Z0-9]\{1,9\}$` <br />Optional: \{\} <br /> |
| `mcp` _[MCPCredentials](#mcpcredentials) array_ | mcp are tool-server credentials and settings every agent seat<br />directly in this unit inherits; a seat's own values win per variable.<br />One entry per server, keyed by its name. Crewlet's `mcp_env`, a<br />credential position. A value one seat must not share, such as<br />slack-mcp-server's channel cache or a seat's own credential, belongs<br />on the Seat. An entry holds values for the seats a server reaches (the<br />MCPServer's access) and grants nothing: one for a server that reaches<br />none of the unit's own agent seats is refused by the engine's dry run,<br />reported as Invalid on the Unit, unless the server is named github,<br />gitlab, atlassian, jira or confluence, which Crewlet reads<br />itself. |  | MaxItems: 16 <br />Optional: \{\} <br /> |
| `mcpLimits` _[MCPLimit](#mcplimit) array_ | mcpLimits narrow the tool servers granted to every agent seat beneath<br />this unit, at any depth: a server turned off for them, a tool held at<br />Approve or Blocked. One entry per server, keyed by its name. They never<br />widen a grant: each seat is held to the strictest of its own limits,<br />every enclosing unit's and the MCPServer's own. Crewlet's<br />`mcp_limits`, which the engine lets a unit's lead narrow and only an<br />administrator lift. |  | MaxItems: 16 <br />Optional: \{\} <br /> |


#### UnitStatus



UnitStatus is what the operator observed about a Unit.

_Validation:_
- MinProperties: 1

_Appears in:_
- [Unit](#unit)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `conditions` _[Condition](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#condition-v1-meta) array_ | conditions are Accepted (the Company exists), ResolvedRefs (the<br />parent, the lead, the tool servers and every Secret key exist, and the<br />parents form no cycle) and Applied (the unit is in the revision the<br />engine runs). |  | MaxItems: 8 <br />Optional: \{\} <br /> |
| `observedGeneration` _integer_ | observedGeneration is the metadata.generation this status describes. |  | Minimum: 1 <br />Optional: \{\} <br /> |
| `depth` _integer_ | depth is the unit's distance from the top of the chart: 0 for a<br />top-level unit. |  | Minimum: 0 <br />Optional: \{\} <br /> |
| `seats` _integer_ | seats is the number of Seats directly in the unit. |  | Minimum: 0 <br />Optional: \{\} <br /> |


#### UnitType

_Underlying type:_ _string_

UnitType is an informational label for a unit; nothing in the engine
behaves differently for one. It maps onto Crewlet's well-known unit types
(Division is `division`, Team is `team`, and so on).

_Validation:_
- Enum: [Division Department Group Team Squad Pod Guild Chapter Unit]

_Appears in:_
- [UnitSpec](#unitspec)

| Field | Description |
| --- | --- |
| `Division` |  |
| `Department` |  |
| `Group` |  |
| `Team` |  |
| `Squad` |  |
| `Pod` |  |
| `Guild` |  |
| `Chapter` |  |
| `Unit` |  |


#### UsageAgent



UsageAgent is one agent's busy seconds.



_Appears in:_
- [UsageTotalsStatus](#usagetotalsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `agentID` _string_ | agentID is the agent's seat's id, which the engine derives from the<br />organisation's name and the seat's handle: never a person or a display<br />name. The engine's agents[].agent_id. |  | MaxLength: 36 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `busySeconds` _integer_ | busySeconds is the time the agent's turns were in progress since the<br />epoch began, less their waits on a person, in whole seconds: the<br />engine's agents[].busy_seconds. |  | Minimum: 0 <br />Required: \{\} <br /> |


#### UsageMeter



UsageMeter is one meter's total.



_Appears in:_
- [UsageTotalsStatus](#usagetotalsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | name is the meter: the engine's meters[].name. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[a-z][a-z0-9_]*$` <br />Required: \{\} <br /> |
| `total` _integer_ | total is the meter's cumulative total since the epoch began: the<br />engine's meters[].total. |  | Minimum: 0 <br />Required: \{\} <br /> |


#### UsageTotalsStatus



UsageTotalsStatus is one answer of the engine's GET /operate/v1/usage/totals.
A reader keys a series by source and epoch: a new epoch is a new series,
whose totals may start lower.

_Validation:_
- MinProperties: 1

_Appears in:_
- [CompanyStatus](#companystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `source` _string_ | source names the company's estate, minted by the engine and kept<br />across restarts, upgrades and changes of nodes: the engine's source. |  | MaxLength: 253 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `epoch` _string_ | epoch is the series the totals count in: the engine's epoch, which<br />changes only when the totals go back, as after a restore. |  | MaxLength: 63 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9._-]+$` <br />Required: \{\} <br /> |
| `observedAt` _[MicroTime](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.37/#microtime-v1-meta)_ | observedAt is when the engine answered, on the answering node's clock,<br />to the microsecond: the engine's observed_at. |  | Required: \{\} <br /> |
| `meters` _[UsageMeter](#usagemeter) array_ | meters are every meter the engine counts, by name (the engine's<br />meters): agent_runs, busy_seconds, compute_seconds, llm_input_tokens,<br />llm_output_tokens, tool_calls and the box meters, and any a later<br />engine adds. busy_seconds holds every agent's busy seconds, those<br />agentsElided counts included. |  | MaxItems: 32 <br />MinItems: 1 <br />Required: \{\} <br /> |
| `agents` _[UsageAgent](#usageagent) array_ | agents are each agent's busy seconds since the epoch began, sorted by<br />agentID (the engine's agents): at most 4,096, the engine's bound, the<br />largest kept. An agent the engine leaves out of a later answer in the<br />same series keeps its last figure here. Atomic, so the API server<br />tracks one field rather than one per agent, which at the bound would<br />add about 400 KiB of managed fields to the Company. |  | MaxItems: 4096 <br />Optional: \{\} <br /> |
| `agentsElided` _integer_ | agentsElided is how many agents the engine counts and left out of its<br />answer (the engine's agents_elided): unset for none. Set, agents is<br />incomplete, and only the busy_seconds meter holds every agent's<br />seconds. |  | Minimum: 1 <br />Optional: \{\} <br /> |


#### VaultKeyring



VaultKeyring is how the operator and each company's engine reach Vault,
and the names of each company's roles and transit key there. Each name may
use {{namespace}}, {{name}} and {{uid}}, replaced by the Company's; once
replaced, each is at most 255 characters, Crewlet's bound, or the Company's
pods are held with KeyringNamesRefused.

{{uid}} changes when a Company is deleted with deletionPolicy Retain and
created again under its name: a transit key or engine role named by it is
then another one, and the retained keyring Secret, wrapped under the old
key, no longer opens. {{namespace}}.{{name}} names the same company again.

The operator logs in as operatorRole with its own projected service
account token (audience vault) and asks transit/datakey/wrapped/<key>
(bits 256) for each keyring entry: Vault returns ciphertext only. The
engine logs in as engineRole with a projected token of its pod's service
account, <company>-engine, also audience vault, and decrypts each entry at
start. Under networkPolicy mode Isolated, name Vault (or the relay in front
of it) in networkPolicy.egress.to.



_Appears in:_
- [KeyringSettings](#keyringsettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `address` _string_ | address is Vault's base URL, which the operator and the engine both<br />reach: Crewlet's secrets.vault.address. Vault's answers carry key<br />material only to the engine, but every call carries a token, so it is<br />https. |  | MaxLength: 2048 <br />MinLength: 1 <br />Required: \{\} <br /> |
| `caBundle` _string_ | caBundle is the PEM bundle Vault's certificate is verified against,<br />for the operator and the engine. Unset, both trust the system's roots. |  | MaxLength: 65536 <br />MinLength: 1 <br />Optional: \{\} <br /> |
| `authMount` _string_ | authMount is the JWT or Kubernetes auth mount both log in at, without<br />auth/: Crewlet's secrets.vault.auth_mount. |  | MaxLength: 255 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$` <br />Required: \{\} <br /> |
| `engineRole` _string_ | engineRole is the role each company's engine logs in as: Crewlet's<br />secrets.vault.role. It binds the service account<br />system:serviceaccount:<engine namespace>:<company>-engine, audience<br />vault, and its policy needs update on <transitMount>/decrypt/<transitKey><br />and nothing else. One role per company, so it names the company. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^([A-Za-z0-9._-]\|\\{\\{(namespace\|name\|uid)\\}\\})+$` <br />Required: \{\} <br /> |
| `operatorRole` _string_ | operatorRole is the role the operator logs in as for each company. Its<br />policy needs update on <transitMount>/datakey/wrapped/<transitKey>,<br />and never decrypt. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^([A-Za-z0-9._-]\|\\{\\{(namespace\|name\|uid)\\}\\})+$` <br />Required: \{\} <br /> |
| `transitMount` _string_ | transitMount is the transit secrets engine's mount path: Crewlet's<br />secrets.vault.transit_mount. Unset, it is transit. |  | MaxLength: 255 <br />MinLength: 1 <br />Pattern: `^[A-Za-z0-9_-][A-Za-z0-9._-]*(/[A-Za-z0-9_-][A-Za-z0-9._-]*)*$` <br />Optional: \{\} <br /> |
| `transitKey` _string_ | transitKey is the transit key each company's entries are wrapped<br />under: Crewlet's secrets.vault.transit_key. One key per company, so it<br />names the company. |  | MaxLength: 128 <br />MinLength: 1 <br />Pattern: `^([A-Za-z0-9._-]\|\\{\\{(namespace\|name\|uid)\\}\\})+$` <br />Required: \{\} <br /> |


#### WebhookExposure



WebhookExposure is how vendors' webhooks reach a company's engine. Whatever
the mode, they reach the engine's public listener (Crewlet's api.public), a
port of its own that serves only the routes outside parties call without an
operator credential (/webhooks/ and the sandbox routes) and answers every
other path as one nothing serves; the admin API, the dashboard and the
probes are on the API port, which this never reaches. A seat's executor run
never comes this way: its box calls the seat's tools and sends its traces
to its own engine pod's listener, on loopback. So under mode APIHost, where
the webhooks share the API route's host, only /webhooks/ of it reaches the
public listener, and the box's routes are not routed at all.

_Validation:_
- MinProperties: 1

_Appears in:_
- [ExposureSettings](#exposuresettings)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `mode` _[WebhookExposureMode](#webhookexposuremode)_ | mode is how webhooks reach the engine. | None | Enum: [Gateway Ingress APIHost External None] <br />Optional: \{\} <br /> |
| `gateway` _[GatewayExposure](#gatewayexposure)_ | gateway is the Gateways to attach to, for mode Gateway. |  | Optional: \{\} <br /> |
| `ingress` _[IngressExposure](#ingressexposure)_ | ingress is the Ingress settings, for mode Ingress. |  | Optional: \{\} <br /> |
| `external` _[ExternalExposure](#externalexposure)_ | external is where the forwarder runs, for mode External. |  | MinProperties: 1 <br />Optional: \{\} <br /> |
| `hostname` _string_ | hostname is the public host name of each company, as a template:<br />\{\{namespace\}\}, \{\{name\}\} and \{\{uid\}\} are replaced by the Company's<br />namespace, name and UID. The result is the company's public base URL,<br />https://<hostname>, which every vendor is told to deliver to. Prefer<br />\{\{uid\}\}: the host name is public, and a UID says nothing about the<br />tenant where a name can; and a UID is never reused, so a vendor still<br />configured for a deleted company can never reach a company created<br />later under the same name. The template must contain \{\{uid\}\}, or<br />\{\{name\}\} and \{\{namespace\}\} joined by a '.', which neither can hold, so<br />that no two companies share a host name: with a '-' between them,<br />team-a/b-web and team-a-b/web would. |  | MaxLength: 253 <br />MinLength: 1 <br />Optional: \{\} <br /> |


#### WebhookExposureMode

_Underlying type:_ _string_

WebhookExposureMode is how vendors' webhooks reach a company's engine.

_Validation:_
- Enum: [Gateway Ingress APIHost External None]

_Appears in:_
- [WebhookExposure](#webhookexposure)

| Field | Description |
| --- | --- |
| `Gateway` | WebhookExposureGateway routes the public hostname to the engine's<br />public listener with an HTTPRoute.<br /> |
| `Ingress` | WebhookExposureIngress does the same with an Ingress.<br /> |
| `APIHost` | WebhookExposureAPIHost routes the one path prefix /webhooks/ on the<br />host of the class's API route to the public listener, through the<br />API's Gateways or Ingress, and leaves every other path of that host<br />to the API, which vendors must then be able to reach. The API's host<br />when the operator first reconciles a company under this mode keeps<br />its webhooks for as long as the Company exists, should the API's host<br />move, unless an administrator clears the Company's<br />status.endpoints.webhooksHost (ADR-0015).<br /> |
| `External` | WebhookExposureExternal creates nothing public: something outside the<br />operator (a relay, an API gateway) forwards to the public port of the<br />engine's Service, and each Company states the address it is reached<br />on in spec.exposure.publicBaseURL.<br /> |
| `None` | WebhookExposureNone exposes nothing; integrations that need inbound<br />delivery report that they are not exposed.<br /> |


#### WithheldFeature

_Underlying type:_ _string_

WithheldFeature is a feature the engine refuses wherever it is used while a
host withholds it (operate.withheld), linking the refusal to the plan page.

_Validation:_
- Enum: [Approvals TeamBudgets AuditLog AuditExport]

_Appears in:_
- [CompanySpec](#companyspec)

| Field | Description |
| --- | --- |
| `Approvals` | WithheldApprovals is delegated decisions: Crewlet's approvals.<br />Withheld, every request goes to people; the rules are kept.<br /> |
| `TeamBudgets` | WithheldTeamBudgets is the seat and per-person token ceilings:<br />Crewlet's team_budgets. Withheld, set ones hold and none changes.<br /> |
| `AuditLog` | WithheldAuditLog is the identity and artifact trails: Crewlet's<br />audit_log. Withheld, entries are still written and not read.<br /> |
| `AuditExport` | WithheldAuditExport is the dashboard's audit download: Crewlet's<br />audit_export.<br /> |


#### WorkingStatus

_Underlying type:_ _string_

WorkingStatus is when a seat shows that it is working on a chat message. It
maps onto Crewlet's typing_status (Always is `always`, Addressed is
`addressed`).

_Validation:_
- Enum: [Always Addressed]

_Appears in:_
- [ChatletSettings](#chatletsettings)
- [SlackIntegration](#slackintegration)

| Field | Description |
| --- | --- |
| `Always` | WorkingStatusAlways shows it on every turn a chat message started.<br /> |
| `Addressed` | WorkingStatusAddressed shows it only when a person is plausibly<br />waiting on the seat: a direct message, a mention of it by name, and<br />on Slack a thread it is in because it was named there,<br />on Chatlet a reply in a thread it started or a person's message in a<br />unit's room that reached nobody else and so falls to it as the unit's<br />lead. Never a message it reached through a room-wide address, or only<br />by having spoken in the thread before.<br /> |


