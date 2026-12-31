# Engine Settings

Every engine pod starts from a file of its own, `crewlet.yaml`, which the
operator writes from the Company and its EngineClass and the engine never
changes ([The data pod's
`crewlet.yaml`](../concepts/company-document.md#the-data-pods-crewletyaml)).
Most of its settings are given by a field of one of the two, or are the
operator's own. The class gives the rest by name, in `spec.engine.settings`:

```yaml
spec:
  engine:
    settings:
      - name: logging.level
        value: debug
      - name: api.auth.audit.sessions
        value: 2160h
```

`name` is the setting's path in `crewlet.yaml`, and `value` what the file is to
hold there. [Crewlet's
reference](https://github.com/crewlet/crewlet/blob/main/docs/getting-started/configuration.md#tier-a)
says what each does and which values it takes. The API takes the names marked
"by name" [below](#where-each-setting-is-given) and refuses any other
([ADR-0020](../../adr/0020-give-the-engine-a-setting-by-name-and-have-it-judged-first.md)).

## When they change

- **The engine judges the values.** The operator passes each on as it is, and
  a running company's pods keep what they run until the engine image has
  accepted the new `crewlet.yaml`, whatever the class's `engine.preflight` says
  ([Changes, versions and
  suspension](../concepts/runtime.md#changes-versions-and-suspension)). A value
  it refuses is `RuntimeReady=False PreflightFailed` on each Company of the
  class, with what the engine said.
- **A company's first start is not held.** An engine that refuses a value ends,
  and its pod's log says why ([The data pod is not
  ready](../guides/troubleshooting.md#the-data-pod-is-not-ready)).
- **Every engine pod of the class's companies restarts**, since the engine reads
  the file only at start. A setting under `api.` is in the data pods' file
  alone, and restarts only them.
- **Nothing is put back by itself.** Where the engine accepts a value and its
  pods still do not become ready with it, set it back on the class.
- **No value may hold a `${NAME}` reference**, which Crewlet would replace from
  the pod's environment at every start. The class is then not accepted, and its
  companies' pods are held as they are (`ReferenceNotAllowed`).

To give one company other settings than the rest, give it a class of its own: a
copy with the setting changed, named in the Company's `spec.engineClassName`.

## Where each setting is given

| Setting | Where it is given |
|---|---|
| `api.host`, `api.port`, `api.public.host`, `api.public.port`, `api.artifacts.host`, `api.artifacts.port` | The operator's: ports 8080, 8081 and 8082 on every address of the pod |
| `api.external_url`, `api.public.external_url`, `api.artifacts.external_url`, `api.auth.allowed_origins` | `Company.spec.exposure`, and the class's routes in `EngineClass.spec.exposure` |
| `api.trusted_proxies` | `EngineClass.spec.exposure.trustedProxies` |
| `api.auth.admin` | The operator's: the data pods serve it |
| `api.auth.tokens` | The operator's: its own, and the one `EngineClass.spec.accessToken` publishes |
| `api.auth.company_writers` | `Company.spec.config.managementPolicy` |
| `api.auth.founder.*` | `Company.spec.founder` |
| `api.auth.oidc.issuer` | `EngineClass.spec.signIn.oidcIssuer` |
| `api.auth.oidc.offline_access` | `EngineClass.spec.signIn.oidcOfflineAccess` |
| `api.auth.oidc.client_id` | `Company.spec.signIn.oidcClientID` |
| `api.auth.accept_insecure` | `EngineClass.spec.signIn.acceptInsecure` |
| `api.auth.limits.second_factor` | `EngineClass.spec.signIn.secondFactor` |
| `api.auth.limits.min_password_length` | `EngineClass.spec.signIn.minPasswordLength` |
| `api.auth.limits.max_session_lifetime` | `EngineClass.spec.signIn.maxSessionLifetimeSeconds` |
| `api.auth.limits.max_idle_timeout` | `EngineClass.spec.signIn.maxIdleTimeoutSeconds` |
| `api.auth.limits.max_step_up` | `EngineClass.spec.signIn.maxStepUpSeconds` |
| `api.auth.limits.max_issuer_grace` | `EngineClass.spec.signIn.maxIssuerGraceSeconds` |
| `api.auth.limits.issuer_second_factor` | By name |
| `api.auth.audit.sessions`, `api.auth.audit.changes` | By name |
| `artifacts.limits.*` | By name |
| `artifacts.render.browser_url` | By name. Under the network policy `Isolated`, the class also lets the engine reach the browser, in `EngineClass.spec.networkPolicy.egress.to` |
| `backup.enabled`, `backup.interval`, `backup.keep_last`, `backup.keep_daily`, `backup.offsite.*` | `EngineClass.spec.engineBackup`, with the bucket's keys in `Company.spec.engineBackup.credentialsSecretRef` |
| `backup.dir` | Crewlet's default, on the data volume |
| `coordination.type` | The operator's: `embedded-kv` |
| `dictation.*` | `EngineClass.spec.dictation` |
| `gitlet.*` | Not offered: no engine pod is a Gitlet node ([Gitlet](../concepts/company-document.md#gitlet)) |
| `logging.level` | By name |
| `logging.format` | The operator's: `json` |
| `logging.stderr`, `logging.file.*` | Crewlet's default: every line goes to the pod's log, and to no file but [the copy each engine answers from](https://github.com/crewlet/crewlet/blob/main/docs/guides/fleet.md#what-a-node-logged) |
| `mail.host` | Crewlet's default, every address of the pod |
| `mail.port` | The operator's: 2525, on a class with `EngineClass.spec.email` and an engine that has email |
| `mail.trusted_proxies` | `EngineClass.spec.email.trustedProxies` |
| `modules.store` | `EngineClass.spec.modules.store` |
| `node.id`, `node.labels`, `node.roles`, `node.managed_by` | The operator's |
| `node.max_concurrent` | `EngineClass.spec.data.maxConcurrentTurns` for a data pod; `Company.spec.topology.seatPools[].maxConcurrentTurns`, or `EngineClass.spec.seatPools.defaults.maxConcurrentTurns`, for a seat pod |
| `node.boxes.*` | Crewlet's default: all that the pod's `EngineClass.spec.data.resources` or `EngineClass.spec.seatPools.defaults.resources` leave the boxes |
| `operate.allowed_sources` | `EngineClass.spec.operate.allowedSources` |
| `operate.credential_sha256`, `operate.backup_dir` | The operator's, on a class with `EngineClass.spec.operate` |
| `operate.backup_limit` | Crewlet's default: the operator moves each backup off the volume |
| `platform_mail.url` | `EngineClass.spec.platformMail.url` |
| `platform_mail.key`, `platform_mail.key_id` | The operator's: a key of the company's own |
| `retention.backup_owner` | `EngineClass.spec.retention.backupOwner` |
| `secrets.keys`, `secrets.active_key_id` | The operator's: the keyring in the Secret `<company>-keyring` |
| `secrets.vault.*` | `EngineClass.spec.keyring.vault` |
| `store.path`, `store.replicated_path`, `store.snapshot_dir`, `store.scratch` | The operator's |
| `store.busy_timeout_seconds`, `store.max_open_conns` | By name |
| `store.objects.backend`, `store.objects.s3.*` | `EngineClass.spec.objects`, with the bucket's keys in `Company.spec.objects.credentialsSecretRef`, until a company's own administrator [moves its files](https://github.com/crewlet/crewlet/blob/main/docs/concepts/object-store.md#moving-the-files-to-a-bucket) in Crewlet, which restarts nothing |
| `stream.type`, `stream.store_dir`, `stream.replicas`, `stream.leaf.*` | The operator's: the data pod holds the stream, and seat pods join it |
| `stream.cluster.*`, `stream.url`, `stream.credentials`, `stream.token`, `stream.tls.*` | Not offered: a company runs on the broker in its own data pod |
| `stream.store_max_bytes` | Three quarters of `EngineClass.spec.data.storage.size` |
| `stream.sync` | Crewlet's default, the only one it takes for a stream with one copy |
| `stream.debug` | By name, with `logging.level` at `debug`: nothing records it otherwise |
| `stream.tracker_retention.*` | By name |
| `coordination.lease_ttl_seconds` | Crewlet's default: it was settled when the company's stream was made, and [a change takes a procedure](https://github.com/crewlet/crewlet/blob/main/docs/guides/node-settings.md#settings-that-take-more-than-a-restart), which the API offers none of |
| `stream.event_retention_hours`, `stream.*_log_max_bytes`, `store.objects.nats_max_bytes` | Crewlet's default, until a company's own administrator sets it in Crewlet, [which restarts nothing](https://github.com/crewlet/crewlet/blob/main/docs/guides/node-settings.md#settings-of-the-whole-fleet) |
