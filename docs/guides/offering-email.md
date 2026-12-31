# Offering Email to Companies

With email on, every agent of a company has an address and does the work an email
asks for. The mail server is the company's own engine, so other mail servers have
to reach the engine's pod at port 25, and the agents' own pods must not send past
it. An `EngineClass` that sets `spec.email` arranges both for its companies; each
company then sets its own email up ([Email for a Company's
Agents](agents-email.md)). This page is for whoever runs the platform.

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: EngineClass
metadata:
  name: with-email
spec:
  # engine, data, networkPolicy, boxPods: as for any class with box pods
  email: {}
```

That is an offer. What goes into it is what your load balancer needs, which
differs [by cloud](#your-cloud).

## What it needs

- **Box pods** (`spec.boxPods`, [Box Pods](../reference/box-pods.md)). An agent
  that reads a stranger's email works in a pod of its own, never beside the
  engine. The API refuses `spec.email` on a class without them.
- **Memory.** The engine opens each email, and has two models check it, in
  processes of its own beside everything else on the pod. The API refuses the offer
  on a class whose `data.resources.limits.memory` is under 10Gi. A company whose two
  models run in Claude Code needs 9,357 MiB with one check at once of each model,
  9,681 MiB with two and 10,330 MiB with four (the `maxConcurrent` of its
  `LLMProvider`), and 259 MiB more with its files in S3: 10Gi is enough for two, and
  12Gi leaves room for more. Where a company's pod has too little for its models,
  its condition `EmailOn` gives the figure.
- **An engine that has email**: `v1.2.0` or later. An earlier one runs as before,
  and a company of the class that sets `spec.email` on it is refused in words. An
  image by digest alone, or with a tag that is no version, counts as the newest. A
  running company's pods become mail servers only once that image has accepted their
  new `crewlet.yaml`, so one from before email leaves them as they are, with
  `RuntimeReady=False PreflightFailed`; a company's first start is not held, and its
  pod's log says the same. Give the version beside the digest
  (`v1.2.0@sha256:…`), and the operator goes by it.
- **An address for each company.** A mail server speaks before the other side
  does, so nothing in front of it can tell two companies apart: they can't share
  port 25 of one address. Each company of the class gets a load balancer of its
  own, **which costs money with the company's email off too**. Offer email on a
  class of its own if not every company is to have it.
- **Nodes with Landlock**, by which the kernel keeps the reader of an email from
  everything else on the pod. It is in Linux since 5.13, where the node's system
  switches it on; Google's own system for nodes does only since December 2026
  (build 133-19999-372-9), and the default version of every GKE channel was older
  than that when this was written. On a node without it the engine opens no email,
  and `EmailOn` names that node. Keep the data pods on nodes that have it with
  `podTemplate.spec.nodeSelector`.
- **A network plugin that enforces NetworkPolicy**, port ranges included. The
  agents' pods lose port 25 by a rule that names every other port. A plugin that
  can't read a range takes its first port alone, so the agents' pods reach nearly
  nothing there; one that enforces no policy leaves port 25 open. While a company's
  email is on, its engine tries each of its agents' pods first, and starts no agent
  in one that reaches port 25.

## What the operator makes

For each company of the class, whether its email is on or off:

| What | How it is |
|---|---|
| Service `<company>-mail` | Type LoadBalancer, port 25 to 2525 of the data pod, `externalTrafficPolicy: Local`, with your annotations and class |
| The data pod | The role `mail` and `mail.port: 2525` in its `crewlet.yaml`, the container port `mail`, and its node's name in `CREWLET_KUBERNETES_NODE` |
| NetworkPolicy `<company>-engine` | Lets port 2525 in from everywhere: other mail servers, and your balancer's own checks |
| NetworkPolicy `crewlet-boxes` | Lets the agents' pods out on every port of TCP and UDP but TCP's 25, over IPv4 and IPv6, to `boxPods.egress.to` as well |
| A service mesh | Port 2525 in and port 25 out are left out of Istio's and Linkerd's capture |

None of it changes when a company turns its email on or off, so its agents run on
and its address stays ([ADR-0021](../../adr/0021-set-email-up-once-and-let-the-switch-open-it.md)).
Adding `spec.email` to a class replaces the data pod of each of its companies
once.

Removing it does so again, **deletes the load balancers and their addresses**, and
opens port 25 to the agents' pods, as in a class that never offered email. So have
each company turn its email off and take its SPF entry out first, or an email that an
agent's command sends past every check passes for the company's own.

A second NetworkPolicy that selects the agents' pods and allows everything opens
port 25 to them again, since what any policy allows is allowed. The rule also
doesn't reach a tool server that runs beside the engine (an `MCPServer` with
`transport: Stdio`), which has the engine's own way out.

In a mesh, an email relay on another port than 25 needs that port in the class's
`podTemplate.metadata.annotations`
([Out of a service mesh's capture](../concepts/runtime.md#out-of-a-service-meshs-capture)).

## The writer's address

Every rule against spam, and the proof of who wrote, rests on the address a
connection came from. There are two ways for it to arrive:

- **The balancer passes it on.** This is what `externalTrafficPolicy: Local` is
  for: the balancer sends to the node of the pod, and the node changes nothing.
  Leave `trustedProxies` unset.
- **The balancer is a proxy**, and the engine sees the balancer's address for
  every writer. Switch its PROXY line on with an annotation, and give the
  addresses the balancer connects from in `trustedProxies`. The engine believes
  the line of those alone, and takes no email from one of them that sends none.
  **Name the balancers' own addresses and nothing wider**, never the network of
  the cluster's pods or nodes: port 2525 is open to every pod, and whatever runs in
  one you name could write as any mail server.

**Where the address is lost, no email comes in.** Every writer then seems to come
from inside the network, where nobody can tell who that is, so each hears "try
again later" until the balancer passes the address on or sends its PROXY line.
Crewlet's alarm `email_not_taken` says so. The engine tells a balancer's check from
a writer by its saying nothing, so the checks need no setting.

## Your cloud

Look each up at your provider before you start; these were read in December 2026.

| Where | The load balancer | Port 25 outwards |
|---|---|---|
| **Google Cloud** | Passes the address on. Takes a static address only with the class and the annotation [below](#an-address-that-stays) | [Closed](https://cloud.google.com/vpc/docs/firewalls#blockedtraffic), but for some projects: a relay |
| **Amazon** | A Network Load Balancer by the AWS Load Balancer Controller, as [below](#amazon) | [Closed until you ask](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-resource-limits.html#port-25-throttle): ask, or a relay |
| **Azure** | Passes the address on. Takes a static address by the annotation `service.beta.kubernetes.io/azure-pip-name` | [Open only under an agreement for enterprises](https://learn.microsoft.com/en-us/azure/virtual-network/troubleshoot-outbound-smtp-connectivity): a relay otherwise |
| **DigitalOcean** | Passes the address on with the type `REGIONAL_NETWORK`, the default since version 1.33 of its Kubernetes | [Closed, as are 465 and 587](https://docs.digitalocean.com/support/why-is-smtp-blocked/): a relay at another port, such as 2525 |
| **Hetzner Cloud** | A proxy, as [below](#a-balancer-that-is-a-proxy) | [Closed, as is 465, and opened on request](https://docs.hetzner.com/cloud/servers/faq/) after the first month and invoice. A relay at 587 works at once |
| **OVHcloud** | A proxy: `loadbalancer.openstack.org/proxy-protocol: v2`, and `trustedProxies` | Public Cloud: closed at first. VPS and dedicated servers: open |
| **Your own servers** | [MetalLB](https://metallb.io/) with an address of its own for each company | Ask whoever gives you the line |

**Choose `loadBalancerClass` before the first company runs with the class.**
Kubernetes takes it only when it makes a Service. A company whose Service was made
under another, or without one, keeps that, and its `EmailExposed` says
`EmailServiceRefused` until you delete the Service, and the address with it.

### An address that stays

The address that a load balancer is given goes with its Service. One that you reserve
yourself outlives it. It belongs to one company, and the class's annotations go onto
the Service of each, so a value may hold `{{namespace}}`, `{{name}}` and `{{uid}}`,
the Company's: reserve an address under the name that comes out, before the Company
is made. On Google Cloud, a regional one:

```yaml
spec:
  email:
    service:
      loadBalancerClass: networking.gke.io/l4-regional-external
      annotations:
        networking.gke.io/load-balancer-ip-addresses: "{{namespace}}-{{name}}-mail"
```

Where the annotation takes an id in place of a name, as Amazon's for Elastic IPs and
Hetzner's for Primary IPs do, each company with such an address needs a class of its
own.

### A balancer that is a proxy

On Hetzner Cloud, with the balancers in a subnet that holds nothing else:

```yaml
spec:
  email:
    service:
      annotations:
        load-balancer.hetzner.cloud/uses-proxyprotocol: "true"
        load-balancer.hetzner.cloud/use-private-ip: "true"
        load-balancer.hetzner.cloud/private-subnet-ip-range: 10.0.9.0/24
    trustedProxies: [10.0.9.0/24]
```

### Amazon

```yaml
spec:
  email:
    service:
      loadBalancerClass: service.k8s.aws/nlb
      annotations:
        service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing
        service.beta.kubernetes.io/aws-load-balancer-nlb-target-type: ip
        service.beta.kubernetes.io/aws-load-balancer-target-group-attributes: preserve_client_ip.enabled=true
        service.beta.kubernetes.io/aws-load-balancer-attributes: load_balancing.cross_zone.enabled=true
```

The balancer has an address in each zone, and the pod is in one of them: the last
annotation has every address lead there.

The VPC CNI enforces no NetworkPolicy until you turn it on, and at first lets a
new pod do everything until its rules arrive. Turn it on
[in its strict mode](https://docs.aws.amazon.com/eks/latest/userguide/cni-network-policy-configure.html)
(`NETWORK_POLICY_ENFORCING_MODE=strict`), so that a pod starts closed. That holds
for every pod of the cluster, CoreDNS's too, so each needs a policy that opens what
it uses. Email isn't offered on Amazon's IPv6 clusters.

### Port 25 closed outwards

There no agent can send to other mail servers directly, and a company sends through a
relay instead (`Company.spec.email.relay`), which most providers of transactional
email are. Receiving needs no relay.

## The address the engine sends from

A pod's connections leave from the address of its node, or of the gateway in
front of it, which is not the load balancer's. Other mail servers look that
address up:

1. Give the companies' data pods one address outwards that stays: a NAT gateway
   with a static address, or a node with one.
2. Give that address a name in its reverse entry, at your provider, such as
   `out.mail.example.com`, and an A entry that leads back to it.
3. Tell each company the name, for `spec.email.outgoingName`. The SPF entry that the
   engine then prints lists the address as neutral (`?ip4:` in front of it), since
   other programs of the cluster may send from it too: only the engine's signature
   proves an email.

If the address changes later, the company goes on receiving, and only its sending
is held back until the entries are right.

A company that sends through a relay needs none of these entries, and sets
`outgoingName` all the same: it tells the engine that `serverName` leads to the load
balancer and not to its own pod.

## Check it

```sh
kubectl get service <company>-mail -n <namespace>
kubectl get company <company> -n <namespace> \
  -o jsonpath='{.status.email}{"\n"}{range .status.conditions[?(@.type=="EmailExposed")]}{.reason}: {.message}{"\n"}{end}'
```

`EmailAddressAssigned` with an address is all the platform's part. With
`EmailAddressPrivate` nobody outside reaches the address, and the class's annotations
have to ask for a public one. Some platforms give a balancer a name instead (Amazon
does): `status.email.hostname` has it, and the operator doesn't resolve it. Look its
addresses up, and give the company those: Amazon's stay for as long as the balancer.

`kubectl` can also show that the agents' pods are held: from a pod with the labels
`app.kubernetes.io/managed-by: crewlet` and `app.kubernetes.io/component: box`,
port 443 of an outside address answers and port 25 doesn't.

An update of the operator, the engine or the class replaces a company's only data
pod. Port 25 is closed for those minutes, and other mail servers try again, most
for some days.

## See also

- [Email for a Company's Agents](agents-email.md): the company's own part
- [Exposure and Network Policy](exposure.md): the routes and rules beside this one
- [Box Pods](../reference/box-pods.md): the pods the agents work in
- [Troubleshooting](troubleshooting.md#company): every reason of `EmailExposed` and
  `EmailOn`
