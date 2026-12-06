# ADR-0015: Route webhooks on the API's host, and keep the first host they are routed on

- **Status:** accepted
- **Authority:** `internal/controller`, `reconcileExposure`,
  `webhooksHostOf`, `recordWebhooksHost`, `webhooksRouteOf`, `apiRouteOf`
  and the Company's status write (`finish`); `docs/guides/exposure.md`, "On
  the API's host"
- **Enforced-by:**
  - `test/crd.TestEngineClassExposure` (the cases of webhooks on the API's
    host)
  - `test/crd.TestCompanyImmutability` (the `publicBaseURL` cases)
  - `internal/render.TestContractWebhookPrefixIsThePublicListeners`
  - `internal/controller.TestUnroutedOnHost`
  - `internal/controller.TestAWebhooksHostChangeQueuesTheCompaniesItDecides`
  - the runtime suite's "webhooks on the API's host" specs

## Context

A class gives vendors' webhooks a host of their own (`webhooks.hostname`),
and the API refuses one host for both the webhooks' route and the API's,
since each takes every path of its host. v0.1.0 ships those fields and that
rule. A platform whose people reach each company's dashboard on a public host
of its own wants vendors to deliver to that same host: one name, one DNS
record and one certificate per company.

The engine's public listener serves vendors' webhooks under `/webhooks/`
and a box's routes (`/mcp/`, `/otlp/`, a box's git). A box calls its routes on
its own pod's listener, on loopback, so only `/webhooks/` needs a route from
outside. The engine builds every webhook address on
`api.public.external_url`, and vendors keep those addresses: when the address
moves, every hook has to be registered again.

The API's host is the class's `api.hostname` template expanded with the
Company's namespace, name and UID, none of which ever change, so it moves only
when the class's `api.hostname` changes or the Company changes class. The API
has no host per Company: a platform that renames a company's host has no
field to say so in.

A Company is its tenant's to write. Only the class's templates make the hosts
the operator routes, and their rules keep them unique per Company. A host a
Company could name would be routed on the class's shared Gateways or Ingress
controller beside every other company's, where of two equal matches the
oldest route wins: one company could take another's deliveries.

While the engine restarts, a delivery is answered `503` with a `Retry-After`
and waits at its vendor; nothing on the route stores it.

## Decision

- **A new webhooks mode, `APIHost`.** It routes `render.WebhookPrefix`
  (`/webhooks/`) of the API route's host to the public listener, through the
  API's Gateways or Ingress, and leaves every other path of that host to the
  API port. A class rule requires `api.mode` `Gateway` or `Ingress`; the
  existing rules already refuse `gateway`, `ingress`, `hostname` and
  `external` on the webhooks under it, and the rule that the two host names
  differ is unchanged, so every class v0.1.0 accepted stays valid.
- **The routes.** Through Gateways, an HTTPRoute `<company>-webhooks` on the
  API's Gateways takes `/webhooks/` of the first host alone, beside the API's
  own route, and the Gateway merges the two by the longer prefix. It exists
  from the start, so nothing is created when the hosts part: an HTTPRoute's
  host names hold for every rule, so a host the API's route leaves needs a
  route of its own. Through an Ingress, the API's own Ingress carries a rule
  per host (every path of its host to the API port, `/webhooks/` of the first
  host to the public port). Once the hosts part, the first host gets a TLS
  entry of its own, with the Secret `<tls.secretName>-webhooks`, so the API's
  certificate is never reissued for, or waits on, a host only vendors use. A
  second Ingress would share a host with the API's, which not every Ingress
  controller merges.
- **The first host.** `status.endpoints.webhooksHost` records it: the API's
  host when the operator first reconciles the Company under `APIHost`, kept
  from then on, whatever the API's host becomes. The address the engine is
  told and vendors are given (`status.endpoints.publicBaseURL`) is the
  Company's `spec.exposure.publicBaseURL`, else `https://<webhooksHost>`.
- **The record has a write of its own.** The operator writes it with
  server-side apply, as the field manager `crewlet-operator-webhooks-host`,
  as soon as it chooses the host and before it renders a route on it. The
  Company's status write leaves the field alone, so a status write that
  conflicts, or that a stale cache fed, never drops or moves it, and a cache
  that does not hold the record yet is checked against the API server before
  another host is chosen.
- **The operator never clears the record.** Under another webhooks mode it is
  kept and routed nowhere, and a class that takes the webhooks on the API's
  host again routes the same host. Only an administrator clears it, with a
  write to the status subresource; under `APIHost` the operator then records
  the API's host as it is.
- **One host, one Company.** The record that came first keeps a host. The
  operator records a host only while no other Company's record holds it,
  whatever that Company's class or mode, so a record beats none. Two records
  of one host arise only when two Companies record it before either sees the
  other's, and the older Company (by creation time, then UID) keeps it then. A
  field index, and a selectable field on the CRD for readers without the
  cache, find a host's holders. Every other Company the host would go to
  reports `Exposed=False WebhooksHostInUse`, gets no webhook route and no
  public address of the class's, and keeps its own record if it has one. It
  fails closed: consumers that read `status.endpoints.publicBaseURL` see none
  and treat the engine as unbound, rather than hand vendors an address another
  company answers. The condition does not name the holder, which may be
  another tenant's. The check reads the records alone: a Company without one
  never beats a Company with one, and within a class the template keeps the
  hosts of Companies without a record apart.
- **The stated address never changes.** `spec.exposure.publicBaseURL` is
  immutable once set (`self == oldSelf`), and a rule on the Company's spec
  refuses removing it or `spec.exposure` around it. It is the address the
  engine is told, under every mode, and it is never routed: an address on
  another host is one something in front of the routes forwards, as under
  the other modes. Under `APIHost`, an address on the first host under a
  path, or on a port other than 443, is reported as
  `Exposed=False PublicBaseURLNotRouted`, since the route takes `/webhooks/`
  of the host and no other prefix.
- **The network policy.** Under `APIHost` the data pods admit the API route's
  proxies or Ingress controller to the public port as well as the API port.
- **Certificates.** A Gateway's certificate is its listener's, which the
  platform configures; the operator writes none. Under an Ingress the first
  host's own TLS entry names `<tls.secretName>-webhooks`, which the class's
  certificate controller issues.
- **A class move.** A Company that changes class takes the first host to the
  new class's Gateways or Ingress controller. The platform moves what serves
  that host: its DNS record, a certificate for it on the new class's listener
  or for its Ingress, and a listener that admits the route's host and
  namespace. Until then the route reports `RouteNotAccepted`.

This record adds `https://<webhooksHost>` to the sources ADR-0006 gives the
public listener's address, and supersedes the part of it in which a
Company's `spec.exposure.publicBaseURL` may change that address: once set, it
does not change.

## Consequences

The API's route then serves vendors: its Gateways' listener, or its Ingress
and that Ingress's annotations, must admit them, where the class's
documentation otherwise puts the API on an internal listener. The API still
needs a credential for every request, and its HTTPRoute still answers the
operate routes at the Gateway.

The record is in the status, which a restore that drops the status loses;
the operator then records the API's host as it is. A restore that creates
the Company again gives it a new UID, which owner references on the routes
would not match either, and a Company created again under a `{{uid}}`
template gets a new host, kept webhooks host included, so every hook is
registered again. The record is not kept on the routes, which the operator
recreates whenever someone deletes one, nor in the Company's spec or
metadata, which the tenant writes.

The record is made when the operator first reconciles the Company under
`APIHost`, before any route is accepted, since the engine is told the address
at once. Its write moves the Company's resource version, so that reconcile's
own status write conflicts once, and the Company is reconciled again at once.
A class whose `api.hostname` is corrected afterwards leaves every Company
already recorded on the old host; an administrator moves one with no hooks
registered yet by clearing its record.

A first host stays the Company's until it is deleted or an administrator
clears its record, under every class and mode. The check holds it against
every other Company's API host under `APIHost`; hosts that classes route
under `webhooks.hostname` (modes `Gateway` and `Ingress`) are not checked
against the records, and keeping those apart from API hosts stays the
platform's. Under an Ingress, the first host's own certificate is issued once
the hosts part, and deliveries meet the controller's default certificate
until it is, unless the platform issues that Secret ahead of the move.

The obvious alternative, routing `/webhooks/` on the host of the Company's
`publicBaseURL`, needs no record, but lets a Company name a host its routes
take, which is how one company could take another's deliveries. Clearing the
record when the class leaves `APIHost` would let a mode flip move a host
nobody asked to move, and writing it with the rest of the status would let a
write fed by a stale read drop it. Allowing
`webhooks.hostname` to equal `api.hostname` under the existing modes would
change a rule a release shipped and still route every path of the host to
the public listener.

This record does not give a Company a host of its own: a platform that renames
a company's host needs a field for it, which no class allows today. Nor does
it decide what fronts the routes.
