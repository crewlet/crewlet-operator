# Connecting Integrations

An Integration connects a company to an app through a [module](#modules): an
integration somebody published, Crewlet or anybody else, which the company
installs.

Each renders one connection under Crewlet's `integrations`, and a company has
any number of them. Crewlet's SSH integration, through which agents reach the
company's servers with certificates the engine signs, is not offered in
v1alpha1: no Integration or Seat renders it, and `engineConfig` may not set
`integrations`
([Not offered in v1alpha1](../concepts/credentials.md#not-offered-in-v1alpha1)).
This guide shows how a module is connected, what a seat brings of its own, where
the app delivers its webhooks, and how a person is tied to their account there.
What a module does once connected is on its own page
([Crewlet's modules](https://github.com/crewlet/integrations)).

Every credential is a Secret reference ([Supplying credentials](credentials.md));
[Credential Positions](../concepts/credentials.md) lists every position and
the field that fills it.

A company talks on Chatlet, Crewlet's own chat, unless it names another, which needs no
Integration: the engine opens a room for each unit's `channel`, whose members
follow the org chart, and its seats and people talk there, a person on the
dashboard as their seat
([Chatlet](https://github.com/crewlet/crewlet/blob/main/docs/concepts/chatlet.md)).
In the app of a connected [module](#modules) that people talk on, such as
Slack's, a seat named in a message answers there, and nothing else moves. To make
that app the company's chat, name its connection in the Company's `spec.chat`:

```yaml
spec:
  chat:
    backend: Module
    connection: slack
```

`None` is a company with no chat of its own. For every chat a seat is written to
on, `spec.chat` says when the seat shows that it is working (`typingStatus`,
`Always` by default) and in what words (`statusPhrases`). It sets the policy of
Chatlet under `chatlet`, with that backend only: how long a message is kept
(`messageRetentionDays`, 365 by default, `0` for ever) and whether a room is
private unless its creator says otherwise (`defaultChannelPrivate`). The engine's
dry run refuses, on the Company, a connection that the company doesn't have, or
one to an app that people don't talk on.

An agent acts at a module's app, its chat replies included, through the
module's own tools, which are in its package. For anything else an agent calls,
an `MCPServer` names a tool server ([Running Tool Servers](tool-servers.md)).

## Modules

A module is an integration published as a package, by Crewlet or by anybody
else ([Crewlet's Modules](https://github.com/crewlet/crewlet/blob/main/docs/getting-started/configuration.md#modules)).
The Company installs it, by its address, version and digest. The engine runs
the package with that digest and no other:

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: Company
metadata: {name: acme}
spec:
  companyName: Acme
  modules:
    - name: pager
      source: ghcr.io/example/crewlet-pager
      version: 2.1.0
      digest: sha256:1f2e3d4c5b6a79881f2e3d4c5b6a79881f2e3d4c5b6a79881f2e3d4c5b6a7988
---
apiVersion: crewlet.ai/v1alpha1
kind: Integration
metadata: {name: acme-pager}
spec:
  companyRef: {name: acme}
  module:
    name: pager
    settings:
      - {name: region, text: eu}
      - {name: api_key, secretKeyRef: {name: acme-pager, key: apiKey}}
---
apiVersion: crewlet.ai/v1alpha1
kind: Seat
metadata: {name: ana}
spec:
  companyRef: {name: acme}
  integrations:
    modules:
      - connection: pager
        enabled: true
        level: responder
        settings:
          - {name: token, secretKeyRef: {name: ana-pager, key: token}}
```

The app of some modules keeps work, or pages. The Company runs one as its
tracker or its knowledge base by its connection:

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: Company
metadata: {name: acme}
spec:
  tracker: {backend: Module, connection: board}
  knowledge: {backend: Module, connection: shelf}
```

Without that the module gives its agents their tools and events, and the
company's work stays in Worklet and its pages in Doclet. The `project` of a Unit
or a Seat is then a project of the app's, and the `space` one of its spaces, as
are `knowledge.scope`, `skillsContainer` and `rootSpace`. Name another tracker or
knowledge base before you delete the Integration.

Some modules have permissions in place of levels, each held for reading or for
writing. The Seat lists those the agent has, and one that is not listed is No
access:

```yaml
      - connection: hub
        enabled: true
        permissions:
          - {name: contents, level: Write}
          - {name: issues, level: Read}
        scope: [acme/web]
```

Where Crewlet makes the agents' accounts at the app, the module may leave you
the choice of whose account an agent works with: `identity: Own` for its own,
or `identity: Company` for the company's. Moved to the company's, an agent
keeps its own account, turned off. Until its own is ready, each of its calls is
refused. Left out, it is what the module says, which another version of it may
say differently.

The module decides which settings, levels, permissions and scopes there are. The engine's
dry run refuses an answer that doesn't fit, and the object that gives it says
so. Each setting is answered by one of `text`, `toggle`, `list`, `seatRef` (one
of the company's agents) or `secretKeyRef`.

A connection is called after its module. For a second account at the same app,
create a second Integration and give it a `module.connection` of its own; Seats
name that. The name cannot change later. It may not be `ssh`, the name of the
engine's own integration.

Some modules have several products, which share the account that the module
itself is connected to
([a module's products](https://github.com/crewlet/crewlet/blob/main/docs/getting-started/configuration.md#connecting-a-modules-products)).
Each is an Integration of its own, beside the module's:

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: Integration
metadata: {name: acme-rota}
spec:
  companyRef: {name: acme}
  module:
    name: pager
    product: pager_rota
    settings:
      - {name: calendar, text: main}
```

Such a connection is called after the product, and Seats name it like any
other. It rests on the connection with the module's own name; `module.base`
names another one, where the module is connected twice.

Some modules have tools that spend money, such as one that raises a campaign's
budget. The module's Integration caps that for each account at its app:

```yaml
  module:
    name: campaigns
    approverRefs:
      - name: jane
    spend:
      accounts:
        - {account: act_1112223333, currency: EUR, perChange: "50.00", daily: "200.00"}
```

One call may add at most `perChange` to what the account can spend in a day, and
may leave it at most `daily`, both in the account's own currency; the engine's
dry run refuses a `perChange` above `daily`. Where `currency` is set, it has to
be that one. An account without both caps refuses every call that spends, while
reading and pausing go on. A call within the caps still waits for an
administrator, and `approverRefs` names the people asked first.

Give a module whose tools wait for an administrator a Secret key that nothing
else refers to. One Secret key is one name in the company document, so an
MCPServer, a Seat's box or an LLMProvider that refers to the same key hands an
agent the credential, and with it calls that nobody was asked about. The engine
refuses a change that does it, and the object that refers to the key says so.
Two Integrations may share one.

A Seat's `secretKeyRef` is what that agent alone signs in with. It is never in
the company document: once the engine runs the revision that connects the agent,
the operator hands the value over, and the engine asks the app whose it is
before it keeps it. The Seat's `SignedIn` condition says what came of it
([Seat conditions](troubleshooting.md#conditions-and-reasons)). When you write a
new value into the Secret, it is handed over again.

The operator hands over agents' credentials only under the `Enforce`
management policy.

### Whose credential an agent uses

The module says how its agents sign in:

- **With an account Crewlet makes.** The engine makes one for each agent that is
  on, at the level and scope its Seat names, with the administrator credential
  that the Integration references. It keeps the agent's credential itself, and
  puts right on every reconcile pass what somebody changed at the app. The Seat
  names no credential.
- **With a credential the Seat gives**, as a `secretKeyRef` setting.
- **With the company's**, where the module has no account for each agent, or
  leaves the choice and the Seat's `identity` is `Company`.

> **Caution: an administrator credential is readable by everything the company
> runs.** The administrator token or key that an Integration references goes
> into the company's secret store, which every engine pod of the company opens
> (the data pod and each seat pod hold its keyring), and so does every process
> that runs as the engine: its stdio MCP servers, a harness, the code a seat
> runs. A seat steered by a prompt injection, or a compromised MCP package, is
> then one step from administering the app. Give the Integration the narrowest
> credential that the module accepts. [Credential
> Positions](../concepts/credentials.md) says where each one goes.

The credentials that a module gives an agent's box, such as a git host's token,
are not named: the engine puts them there itself while the seat is on ([An
agent's own integration
credentials](https://github.com/crewlet/crewlet/blob/main/docs/concepts/code-sandbox.md#an-agents-own-integration-credentials)).
One under a variable that the seat's harness signs in by, such as `GITHUB_TOKEN`
for `Copilot`, is withheld from the box and reported as an advisory at the seat
([Where a seat's executor runs](harnesses.md#where-a-seats-executor-runs)).

### An agent's access

- **`enabled` is a stored setting, and every entry states it.** A connection
  with no entry is off for the seat, which is how a new agent starts. `false`
  turns the seat off and keeps its account at the app, so its history keeps its
  author and turning it back on needs nobody (but at a module whose app only a
  person lets an agent into, such as Slack's). Removing the account is a
  separate, confirmed action in the engine's dashboard, offered only while the
  seat is off.
- **The Seat is where access changes.** Under the Company's `Enforce` policy the
  engine's dashboard shows each agent's access read-only, like the rest of the
  document ([Applying](../concepts/applying.md#enforce-the-default)), and its
  "Keep the vendor's setting" and "Keep off" offers are changes to the Seat;
  "Turn back on", which acts at the app, still runs. Whoever may write a Seat
  grants any level it names, the administering ones included, which the
  dashboard gates behind a fresh sign-in: hold the Seat to the same review with
  RBAC.

### Where webhooks arrive

An app delivers its webhooks to the company's public address
(`Company.status.endpoints.publicBaseURL`, see [Exposure](exposure.md)). Each
Integration's `status.webhookURL` is the exact address:
`<publicBaseURL>/webhooks/<connection>`, and `/<handle>` after it where the
module gives each agent an app of its own. The engine registers it where the
module does that; you do otherwise, as the module's page says.

Without a public address `status.webhookURL` is empty and nothing arrives. The
engine still registers the webhooks it registers, at the only address its public
listener has then, `http://<company>-engine.<namespace>.svc:8081`: no app
reaches it, and it names the company's Service and namespace to the app. Give
the company a public address before an Integration holds the credentials the
engine registers with.

`Healthy` is the engine's own check of the connection.

### Slack

Slack is such a module ([its
page](https://github.com/crewlet/integrations/tree/main/modules/slack#readme)),
and a chat, so a company that connects it talks there. It makes each agent a
Slack app of its own with the one credential of its Integration, a refresh token
of an app configuration token, so no Seat names a Slack credential:

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: Integration
metadata: {name: acme-slack}
spec:
  companyRef: {name: acme}
  module:
    name: slack
    settings:
      - {name: refresh_token, secretKeyRef: {name: acme-slack, key: refreshToken}}
---
apiVersion: crewlet.ai/v1alpha1
kind: Seat
metadata: {name: ana}
spec:
  companyRef: {name: acme}
  integrations:
    modules:
      - {connection: slack, enabled: true}
```

Slack lets only a person add an app to a workspace, so the engine's dashboard
asks somebody to approve each agent's app once. Slack delivers to the company's
public address, so the module needs one. A person's account there is their
member ID, such as `U0123ABCD`.

### Jira and Confluence

Both are products of one module, Atlassian's ([its
page](https://github.com/crewlet/integrations/tree/main/modules/atlassian#readme)),
which works with Atlassian Cloud. The company connects its site once, and each
product beside it. Each agent gets one service account for both, which the engine
makes with the organization's API key, so no Seat names an Atlassian credential:

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: Integration
metadata: {name: acme-atlassian}
spec:
  companyRef: {name: acme}
  module:
    name: atlassian
    settings:
      - {name: site, text: "https://acme.atlassian.net"}
      - {name: org_id, text: 1a2b3c4d-5e6f-7a8b-9c0d-1e2f3a4b5c6d}
      - {name: org_key, secretKeyRef: {name: acme-atlassian, key: orgKey}}
      - {name: email, text: ops@acme.example}
      - {name: token, secretKeyRef: {name: acme-atlassian, key: token}}
---
apiVersion: crewlet.ai/v1alpha1
kind: Integration
metadata: {name: acme-jira}
spec:
  companyRef: {name: acme}
  module:
    name: atlassian
    product: atlassian_jira
    settings:
      - {name: projects, list: [OPS, WEB]}
---
apiVersion: crewlet.ai/v1alpha1
kind: Seat
metadata: {name: lead}
spec:
  companyRef: {name: acme}
  integrations:
    modules:
      - {connection: atlassian_jira, enabled: true, level: "10101", scope: [OPS]}
```

A `level` at Jira is the ID of one of the site's project roles, and at
Confluence (`product: atlassian_confluence`) of one of its space roles. With
`tracker: {backend: Module, connection: atlassian_jira}` the company's work is in
Jira, and with `knowledge: {backend: Module, connection: atlassian_confluence}`
its pages are in Confluence.

### Google Cloud

Google Cloud is another ([its
page](https://github.com/crewlet/integrations/tree/main/modules/google_cloud#readme)).
It makes each agent a service account of its own, in a project that is kept for
Crewlet alone. No key of an account is made, and the engine makes the key that it
signs in with and keeps it, so the Integration references no Secret:

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: Integration
metadata: {name: acme-google-cloud}
spec:
  companyRef: {name: acme}
  module:
    name: google_cloud
    settings:
      - {name: identity_project, text: acme-crewlet-id}
      - {name: projects, list: [acme-prod, acme-staging]}
---
apiVersion: crewlet.ai/v1alpha1
kind: Seat
metadata: {name: sre}
spec:
  companyRef: {name: acme}
  integrations:
    modules:
      - {connection: google_cloud, enabled: true, level: operator, scope: [acme-staging]}
```

The engine's card for it (Company › Integrations) then shows a script. Run it in
Cloud Shell as an Owner of the projects, and add the last line that it prints as
the setting `provider`. Until then no agent has an account, and the card says
what is missing.

An agent's `scope` is the projects it works on, at least one. Google's own tool
servers come with the module, so no `MCPServer` is declared for them, and in the
agent's box `gcloud` works as the agent.

## A person's accounts

The engine creates no account for a person. A Human seat is tied to the person's
own account at each app by its `spec.contact.accounts`, which renders to the
role's `contact` in Crewlet: agents mention the person there and message them
directly, and what the person does there, a post, a comment or a review, reaches
the engine as theirs. A Human seat needs none: a person who works only through
the engine's dashboard has no account to name, and signs in on their seat through
the engine's identity directory ([Bringing people in](people.md)). On a company
whose chat is a [module](#modules)'s app, the engine warns of a Human seat with
no account there (one of `accounts`), since a message addressed to it there
reaches nobody; the operator records the warning as an `EngineWarnings` event on
the Company. On Chatlet, the engine's own chat in its dashboard, every Human seat
is reached without a contact.

Each of the `accounts` names a `connection` and the person's `account` there,
which the module's page says how to find:

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: Seat
metadata:
  name: jane
spec:
  companyRef: {name: acme}
  kind: Human
  displayName: Jane Founder
  contact:
    accounts:
      - {connection: pager, account: P-1042}
      - {connection: atlassian, account: "557058:f58131cb-b67d-43c7-b30d-6b58d40bd077"}
```

What an account at a module's app looks like is the module's to say, so the
engine's dry run checks it, and refuses any at an app whose module knows nobody
by an account: `Invalid` on the Seat.

One account belongs to one person: a Seat claiming an account another Seat of
the company claims reports `Accepted=False` with the reason `Conflict`, naming
the other, and holds the company's document until one of them gives it up.
Accounts are compared exactly. Where a module says that its app ignores case,
the engine refuses two that differ in case alone.

[Humans in the Org Chart](https://github.com/crewlet/crewlet/blob/main/docs/concepts/humans-in-the-org.md)
describes what Crewlet does with each account.

## See also

- [Supplying Credentials](credentials.md) — writing and rotating each Secret
- [Exposure and Network Policy](exposure.md) — the public address apps deliver to
- [Crewlet's integrations](https://github.com/crewlet/crewlet/blob/main/docs/index.md#integrations) — what each one does once connected
