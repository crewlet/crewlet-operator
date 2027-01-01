# Email for a Company's Agents

With email on, every agent of a company has an address of its own, such as
`support@agents.example.com`, and does the work an email asks for, as it does any
other. The mail server is part of the company's engine, and an AI checks every
email that comes in and every one an agent sends. How it works, what it stops and
what it can't is in Crewlet's own
[page about email](https://github.com/crewlet/crewlet/blob/main/docs/concepts/email.md).
This page sets it up with the operator, in `Company.spec.email`.

It needs an EngineClass that offers email
([Offering Email to Companies](offering-email.md)). On any other class
`spec.email` holds the company's document, with `ConfigApplied=False`, reason
`EmailNotOffered`; ask your platform for a class that offers it.

```yaml
apiVersion: crewlet.ai/v1alpha1
kind: Company
metadata:
  name: nimbus
spec:
  companyName: Nimbus
  engineClassName: with-email
  email:
    enabled: false                            # the switch: on at the end
    domain: agents.example.com                # behind the @ of every agent
    serverName: mx.agents.example.com         # the mail server's own name
    outgoingName: out.mail.example.com        # the name it sends by
    contact: https://example.com/contact      # where a sender reaches a person
    footer: |-                                # under every email an agent sends
      Example Ltd., 1 Main Street, Exampletown
      https://example.com/privacy
    postmasterRef: {name: support}            # who reads postmaster@
    checks:
      model: {name: checker}                  # two models, best of two vendors
      secondModel: {name: second-checker}
      tokenBudget: {day: 10000000}
      neverSend: Prices we have not published.
    budget:                                   # the whole company
      received: {day: 200}
      sent: {day: 200}
    seatBudget:                               # each agent
      sent: {day: 50}
```

Everything can be written while `enabled` is false, and Crewlet holds it to its
rules from then on: a refusal is in the Company's `ConfigApplied`, in Crewlet's
words.

## Set it up

**1. Choose the domain.** Take a subdomain that carries no other mail, such as
`agents.example.com`: the domain's mail goes to the agents, and mistakes with it
never touch your own. A Seat's handle is the part before the @. A Seat's
`spec.email` is another thing: the address of the person or agent in your other
tools.

**2. Write `spec.email`** as above, with `enabled: false`. The two checks run on
two of the company's `LLMProvider`s or fleets. `model` alone reads what leaves, so
give it the more careful of the two. `secondModel` is asked only about an email that
comes in and that the first objects to. Crewlet refuses two that share a member, and
they are best of two vendors: a good email is refused only where both are wrong about
it, and models of one vendor often make the same mistake.

**3. Read the address** the platform gave the company's mail server:

```sh
kubectl get company nimbus -o jsonpath='{.status.email}{"\n"}'
```

It stands with email off, so that the DNS entries can be made first. With a
`hostname` in place of `addresses`, look up the addresses behind the name, and ask
your platform whether they stay the same. With an address of a private network, which
`EmailExposed` says it is, nobody outside reaches the mail server: that is the
platform's to change.

**4. Make the DNS entries**, where your domain is kept. Once `spec.email` is
applied, `crewlet email status` prints each one ready to paste, with your own names
and signing key in it, and says whether it stands
([Reaching the engine](../concepts/runtime.md#reaching-the-engine)). They are, for
the example:

| Entry | Name | What it says |
|---|---|---|
| A | `mx.agents.example.com` | The address from step 3 |
| MX | `agents.example.com` | `10 mx.agents.example.com` |
| TXT (SPF) | `agents.example.com` | Which addresses send for the domain: the one behind `outgoingName`, or the relay's own entry |
| TXT (DKIM) | `<selector>._domainkey.agents.example.com` | The key the engine signs with |
| TXT (DMARC) | `_dmarc.agents.example.com` | What others do with an email that fails both |
| CAA (advice) | `agents.example.com` | That nobody may issue a certificate for the domain, since an agent reads its `postmaster@` |

The reverse entry is not in your domain but at whoever owns the address that the
engine sends from, which is mostly your platform: it leads to `outgoingName`, and
that name back to the address. With a relay none is needed. Set `outgoingName` even
then: it tells the engine that `serverName` leads to the load balancer and not to its
own pod.

**5. Set `enabled: true`.** Nothing restarts, and the address stays. The engine
tests its mail server every minute and opens it once it may take email. Three of the
tests hold back only what your agents send: `dns`, `reverse_name` and `out_25`, port
25 on the way out. The condition `EmailOn` says how it stands:

```sh
kubectl get company nimbus \
  -o jsonpath='{range .status.conditions[?(@.type=="EmailOn")]}{.status} {.reason}: {.message}{"\n"}{end}'
```

| `EmailOn` | What it means |
|---|---|
| `True`, `EmailTaken` | The mail server takes email. Where the message names a test that says no, what your agents send can wait until it says yes. |
| `False`, `EmailNotReady` | It is on, and not every test says yes. The message names each that says no or can't tell, and what to do about it. |
| `False`, `EmailSwitchedOff` | `enabled` isn't true in the settings the engine runs. |
| `False`, `EmailStopped` | An administrator stopped it in the engine, which wins over `enabled`. |
| `False`, `EmailOff` | The engine keeps it off for a reason of its own, in the message. |
| `False`, `Suspended` | The company is suspended, and its mail server with it. |
| `Unknown`, `EmailNotReported` | The operator could not ask the engine. |

Neither `EmailOn` nor `EmailExposed` counts towards `Ready`: an engine that takes
no email runs the company, and other mail servers try again, most for some days.

## Turn it off

Set `enabled: false`: the port closes, and the addresses, the entries and what was
received stay. To stop at once without a change of the Company, an administrator
runs `crewlet email stop`, and `crewlet email resume` lets it go on. Under the
management policy `Enforce` the engine takes a change of its settings from the
operator alone, so the switch is the Company's
([Choosing a Management Policy](management-policies.md)).

## What no check sees

An email that an agent writes goes out through the engine, which checks it, and an
agent's own pod reaches no port 25. A tool server of the transport `Stdio` (an
`MCPServer`) is neither: it runs beside the engine, where port 25 stays open for the
mail itself, and nothing checks what it sends. The company chooses its tool servers
itself, so give a company with email only those you trust with that, or reach them
over `HTTP`.

## Budgets

A budget is the most emails in a day, a week or a month, on the company's clock, 1
at least. A direction with no figure keeps Crewlet's default, and a window left out
beside another has no limit. `budget` is the whole company's and `seatBudget` each
agent's. One agent's own is on its Seat:

```yaml
kind: Seat
spec:
  emailBudget:
    received: {day: 80}
    sent: {day: 150}
```

`checks.tokenBudget` bounds the tokens of the two checks. When it is spent, email
waits: none is let through unchecked.

## Systems and sign-ups

An automatic email, such as a bill or the code that a site sends to whoever signs
up, is turned away. Two lists make exceptions:

```yaml
spec:
  email:
    systems:                 # a machine that writes to an agent about its work
      - name: Bills
        from: billing.example.net
        seatRef: {name: support}
        task: File this bill and tell Jane.
    signUps:                 # sites at which agents may open an account
      - tool.example.com
```

Each system writes to a private address of its own, not to the agent's: `crewlet
email status` shows it to an administrator, who enters it at the service. Keep it
secret, as a password is; another `name` gives the system another one. At a site,
the agent gets its address by itself.

## Send through a relay

Where the platform's cloud closes port 25 outwards, the engine hands what it sends
to a relay, over TLS and with a password from a Secret in the Company's
namespace. Receiving stays as it is.

```yaml
spec:
  email:
    relay:
      host: smtp.example.net
      port: 587                       # the default; 2525 where 587 is closed too
      username: nimbus
      passwordSecretRef: {name: email-relay, key: password}
```

```sh
read -rs PASSWORD
printf %s "$PASSWORD" | kubectl create secret generic email-relay \
  -n <namespace> --from-file=password=/dev/stdin
```

`printf` leaves out the line break of Enter, which would count as a part of the
password. A changed Secret reaches the engine without a restart.

At the relay, **verify the whole domain** and not one address: each email has a
return address of its own, so a relay that knows a single address takes none. Then
have the SPF entry of step 4 list the relay's servers, as its pages say, in place of
the address your pods send from. The engine goes on signing every email, so its DKIM
entry stays, and one that the relay gives you comes beside it.

## See also

- [Offering Email to Companies](offering-email.md): the platform's own part
- [Troubleshooting](troubleshooting.md#company): every reason of `EmailExposed` and
  `EmailOn`
- [API Reference](../reference/api.md): every field of `spec.email`
