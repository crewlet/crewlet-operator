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
  email:
    service:
      annotations: {}           # what your load balancer needs, below
      loadBalancerClass: ""     # unset is the cluster's own
    trustedProxies: []          # only for a balancer that is a proxy, below
```

`email: {}` is an offer too: every field in it is optional.

## What it needs

- **Box pods** (`spec.boxPods`, [Box Pods](../reference/box-pods.md)). An agent
  that reads a stranger's email works in a pod of its own, never beside the
  engine. The API refuses `spec.email` on a class without them.
- **Memory.** The engine checks each email in processes of its own, outside the
  pods of the agents, and asks for room for them. The API refuses the offer on a
  class whose `data.resources.limits.memory` is under 9Gi. With four checks at
  once for each model, the engine's own figure for a company whose two models run
  in Claude Code is 10,330 MiB, or 10,589 MiB with its files in S3; other models
  ask for other amounts. Where a pod has less, the company's condition `EmailOn`
  gives the figure.
- **An engine that has email**: `v1.2.0` or later. An earlier one runs as before,
  and a company of the class that sets `spec.email` on it is refused in words.
- **An address for each company.** A mail server speaks before the other side
  does, so nothing in front of it can tell two companies apart: they can't share
  port 25 of one address. Each company of the class gets a load balancer of its
  own, **which costs money with the company's email off too**. Offer email on a
  class of its own if not every company is to have it.
- **Nodes with Landlock**, by which the kernel keeps the reader of an email from
  everything else on the pod. It is in Linux since 5.13, where the node's system
  switches it on; Google's own system for nodes does only since December 2026
  (build 133-19999-372-9), and the default version of every GKE channel was older
  than that when this was written. The engine raises an alarm that names each node
  without it. Keep the data pods on nodes that have it with
  `podTemplate.spec.nodeSelector`.
- **A network plugin that enforces NetworkPolicy**, port ranges included. The
  agents' pods lose port 25 by a rule that names every other port. A plugin that
  can't read a range takes its first port alone, so the agents' pods reach nearly
  nothing there; one that enforces no policy leaves port 25 open.

## What the operator makes

For each company of the class, whether its email is on or off:

| What | How it is |
|---|---|
| Service `<company>-mail` | Type LoadBalancer, port 25 to 2525 of the data pod, `externalTrafficPolicy: Local`, with your annotations and class |
| The data pod | The role `mail` and `mail.port: 2525` in its `crewlet.yaml`, and the container port `mail` |
| NetworkPolicy `<company>-engine` | Lets port 2525 in from everywhere: other mail servers, and your balancer's own checks |
| NetworkPolicy `crewlet-boxes` | Lets the agents' pods out on every port of TCP and UDP but TCP's 25, over IPv4 and IPv6, to `boxPods.egress.to` as well |
| A service mesh | Port 2525 in and port 25 out are left out of Istio's and Linkerd's capture |

None of it changes when a company turns its email on or off, so its agents run on
and its address stays ([ADR-0021](../../adr/0021-set-email-up-once-and-let-the-switch-open-it.md)).
Adding `spec.email` to a class replaces the data pod of each of its companies
once. Removing it does so again, and **deletes the load balancers and their
addresses**.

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

An address of a private network never counts as proof of who wrote, so where the
address is lost no agent acts on an email's word that a person of the company
wrote it. The engine tells a balancer's check from a writer by its saying nothing,
so the checks need no setting.

## Your cloud

Look each up at your provider before you start; these were read in December 2026.

| Where | The load balancer | Port 25 outwards |
|---|---|---|
| **Google Cloud** | Passes the address on. Reserve a static address and name it with `networking.gke.io/load-balancer-ip-addresses` | [Closed](https://cloud.google.com/vpc/docs/firewalls#blockedtraffic), but for some projects: a relay |
| **Amazon** | A Network Load Balancer by the AWS Load Balancer Controller (`loadBalancerClass: service.k8s.aws/nlb`), with the three annotations below. Give it an Elastic IP in each zone | [Closed until you ask](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/ec2-resource-limits.html#port-25-throttle): ask, or a relay |
| **Azure** | Passes the address on. Name a static public address with `service.beta.kubernetes.io/azure-pip-name` | [Open only under an agreement for enterprises](https://learn.microsoft.com/en-us/azure/virtual-network/troubleshoot-outbound-smtp-connectivity): a relay otherwise |
| **DigitalOcean** | Passes the address on with its default type, `REGIONAL_NETWORK` | [Closed](https://docs.digitalocean.com/support/why-is-smtp-blocked/): a relay |
| **Hetzner Cloud** | A proxy: its PROXY line and `trustedProxies` | [Closed, opened on request](https://docs.hetzner.com/cloud/servers/faq/) after the first month and invoice |
| **OVHcloud** | A proxy: its PROXY line and `trustedProxies` | Public Cloud: closed at first. VPS and dedicated servers: open |
| **Your own servers** | [MetalLB](https://metallb.io/) with an address of its own for each company | Ask whoever gives you the line |

On Amazon:

```yaml
spec:
  email:
    service:
      loadBalancerClass: service.k8s.aws/nlb
      annotations:
        service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing
        service.beta.kubernetes.io/aws-load-balancer-nlb-target-type: ip
        service.beta.kubernetes.io/aws-load-balancer-target-group-attributes: preserve_client_ip.enabled=true
```

The VPC CNI enforces no NetworkPolicy until you turn it on, and at first lets a
new pod do everything until its rules arrive. Turn it on
[in its strict mode](https://docs.aws.amazon.com/eks/latest/userguide/cni-network-policy-configure.html)
(`NETWORK_POLICY_ENFORCING_MODE=strict`), so that a pod starts closed. That holds
for every pod of the cluster, CoreDNS's too, so each needs a policy that opens what
it uses. Email isn't offered on Amazon's IPv6 clusters.

**Where port 25 is closed outwards**, no agent can send to other mail servers
directly, and a company sends through a relay instead (`Company.spec.email.relay`),
which most providers of transactional email are. Receiving needs no relay.

## The address the engine sends from

A pod's connections leave from the address of its node, or of the gateway in
front of it, which is not the load balancer's. Other mail servers look that
address up:

1. Give the companies' data pods one address outwards that stays: a NAT gateway
   with a static address, or a node with one.
2. Give that address a name in its reverse entry, at your provider, such as
   `out.mail.example.com`, and an A entry that leads back to it.
3. Tell each company the name, for `spec.email.outgoingName`, and the address, for
   its SPF entry. Where other programs of the cluster send from that address too,
   say so: the entry then lists it as neutral (`?ip4:` in front of it), so that only
   the engine's signature proves an email.

If the address changes later, the company goes on receiving, and only its sending
is held back until the entries are right.

## Check it

```sh
kubectl get service <company>-mail -n <namespace>
kubectl get company <company> -n <namespace> \
  -o jsonpath='{.status.email}{"\n"}{range .status.conditions[?(@.type=="EmailExposed")]}{.reason}: {.message}{"\n"}{end}'
```

`EmailAddressAssigned` with an address is all the platform's part. Some platforms
give a balancer a name instead (Amazon does): `status.email.hostname` has it, and
the operator doesn't resolve it. Look up its addresses, make sure they stay (an
Elastic IP), and give the company those.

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
