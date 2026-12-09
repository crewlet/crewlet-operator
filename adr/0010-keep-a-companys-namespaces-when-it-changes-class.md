# ADR-0010: Keep a company's namespaces when it changes class

- **Status:** superseded by ADR-0016, under which the operator creates no
  namespaces and a Company runs in its own
- **Authority:** `internal/controller` (`company_place.go`, `company_namespaces.go`),
  with the admission policy in `config/company-namespaces/labels_policy.yaml`
- **Enforced-by:** the controller suite's "A class's per-company namespaces"
  specs "keeps the namespaces of a Company that names another class with
  namespaces, under that class's guards", "finishes a move whose guards the
  API server refused right after the class changed", "keeps the namespaces
  of a Company whose default class moves to another class with namespaces",
  "gives a Company of a moved one's name the names of the class it joins",
  "refuses a Company the namespaces a moved one keeps would go to, under a
  new class of the old prefix", "finds the workload namespace a moved Company
  kept under Retain when it is created again under its new class", "refuses
  a Company whose namespaces name no one place, and leaves its engine as it
  is", "drops a label its class no longer sets, and keeps one somebody else
  set", and the two that refuse a Company moving between the modes;
  `TestACompanyKeepsTheNamesOfTheNamespacesItOwns`,
  `TestStaleLabelsAreTheClassLabelsTheOperatorWroteAlone`,
  `TestOnlyTheOperatorLabelsACompanysNamespace`

## Context

[ADR-0009](0009-create-and-guard-each-companys-namespaces-when-its-class-asks.md)
names a company's namespaces `<namePrefix><company>` and
`<namePrefix><company>-box`, after its class's prefix, and refuses a
Company whose class, named or the default, changes to another class with
namespaces mode `PerCompany` and another prefix (`NamespacesClassChanged`).
The new prefix names another workload namespace, the engine's volumes and
keyring cannot move there, and a second engine started there would leave the
first running unmanaged.

A platform that offers several classes, one per service tier say, moves a
company between them by changing its `engineClassName`. Under that rule the
only way to do so was to delete the Company and create it again, which loses
its data unless an administrator carries the volumes across by hand.

What a namespace's name decided is narrower than it looks. A namespace is a
Company's because it carries the Company's UID and identity labels, which
only the operator may write, never because of its name; the operator creates
an absent namespace with a create, which fails if the name was taken, and
never adopts one. The `manager-writes` admission policy lets the manager
create a namespace named after the company with any prefix of 1 to 12
characters, whatever class it belongs to. And the runtime reconciler already
follows a class change for a Company of a class without namespaces: it
applies the new class's pod settings in place and keeps the volumes.

## Decision

A Company keeps the namespaces it owns, found by its UID as before, whatever
class it runs with: their names are fixed when they are created, by the
prefix of the class it ran with then, and a Company that owns none is named
by its class's prefix. A change between two classes with namespaces mode
`PerCompany`, named or by a moved default annotation, is accepted, and the
new class governs what a class governs: the namespaces' labels (those the
old class set are removed), the quota, the limits, the boxes' network rules
and the engine pods. `NamespacesClassChanged` is gone.

A change between the two modes stays refused (`NamespacesModeChanged`): it
would run the engine in another namespace, the workload namespace or the
Company's own, and moving the data is not the operator's to decide.

An older Company of a name holds the names a class's prefix gives that name
only while it owns no namespaces: one that moved in from another class keeps
its own, so it never keeps a newer Company of its name from the new class's.

Since a name no longer says which namespaces are a Company's, the operator
holds what does to one answer:

- A Company that owns no namespace looks for a workload namespace a deleted
  Company of its name and namespace kept under `Retain` by that namespace's
  labels, whatever its prefix, and reports `NamespaceRetained` naming it,
  rather than creating new namespaces and a new keyring beside the kept data.
- The namespaces that carry a Company's UID must be one workload namespace
  and one boxes namespace named after it with `-box`. Anything else, which
  only an administrator's relabelling makes, refuses the Company
  (`Accepted=False`, `NamespacesAmbiguous`) and leaves its engine as it is.
- The `company-namespace-labels` admission policy keeps everyone but the
  manager and the cluster's administrators from changing or removing the
  `app.kubernetes.io/component` of a namespace the operator created, as
  ADR-0009 says of the operator's labels, so that nobody turns a company's
  workload namespace into its boxes namespace; on any other namespace the
  label stays anyone's.

## Consequences

A class's prefix no longer says where all of its companies run: a
Company that moved in runs in namespaces carrying another class's prefix,
which `status.namespaces` names. A Gateway, policy or tool that selects a
class's workload namespaces must select them by the class's `labels`, which
follow the Company, not by the name's prefix.

The names stay unique as before: every name a Company keeps was free when it
was created and carries its UID, a prefix still conflicts with any older
class's, and a later Company that would be given a kept name is refused
(`NamespaceTaken`) as for any namespace that is not its own.

The labels a namespace was created with were owned by the create, which an
apply never removes; the operator now removes a label it wrote that the
namespace should no longer carry, and only if nobody else set it, so a class
that drops a label, in place or by a move, takes it off.

The obvious alternative, creating the new class's namespaces and moving the
engine into them, would need the operator to copy or rebind the data
volumes and the keyring across namespaces while the engine is stopped,
which ADR-0009 leaves out of its hands. This record does not change how a
Company's namespaces are named at creation, nor make `namePrefix` mutable.
