# Architecture decision records

A decision that binds **more than one package** — or the API and the
controllers together — is recorded here. A decision that lives inside one
package is recorded in that package's doc comment, where `go doc` puts it
beside the code, and gets no record here. That single rule keeps this
directory from becoming a second, drifting copy of the package docs.

## The fields

| Field | What it is for |
|---|---|
| **Status** | `proposed`, `accepted`, or `superseded by ADR-NNNN`. Once a release has carried a record, it is never edited into a different decision, because the reasoning somebody acted on has to stay readable: a superseded record keeps its number and its text, and a record a later one changes in part stays `accepted` and names the part that later record supersedes. A record no release has carried has had no reader outside this repository, so when its decision changes it is rewritten in place, its file renamed for its new title, like any other surface no release has shipped. Numbers are never reused. |
| **Authority** | The one package or page whose own doc holds the detail. The record states the decision and why; the detail stays at the authority, and the authority's doc names the record back (`ADR-NNNN`), so the decision is in front of whoever is about to change the code. |
| **Enforced-by** | A named test, a compile error, or the literal `nothing`. A rule held by prose alone decays; this field makes it visible which rules have a gate. `nothing` is an allowed and honest answer, but it has to be written down. |
| **Context** | The forces that make the decision necessary. |
| **Decision** | What is decided and what it forbids. |
| **Consequences** | What it costs, the obvious alternative and why it is wrong here, and what the record does not decide. |

## Writing one

Copy [`0000-template.md`](0000-template.md), take the next free number, name
the file `NNNN-a-short-imperative-title.md`, add the record's id to its
authority's doc, and add a row below. A record is proposed in a pull request
like any other change.

## The records

| # | Decision | Enforced by |
|---|---|---|
| [0001](0001-name-store-entries-by-their-secret-reference.md) | Name every store entry the operator owns by its Secret reference | `TestCompanyRefsAreExactlyThePointers`, `TestStoreNameIsDeterministic`, `TestOwnsOnlyTheOperatorsNames`, `TestSyncCollectsOnlyTheOperatorsNames` |
| [0002](0002-test-against-crewlet-main-and-fail-without-it.md) | Test against the real engine, at Crewlet's main, and fail without it | `TestBinaryFailsWithoutTheEngine`, `TestMirroredEngineDeclarationsAreUnchanged`, `TestSamplesAreAccepted`, `TestGettingStartedIsAccepted` |
| [0003](0003-own-a-seats-pause-only-where-the-seat-asks.md) | Own a seat's pause only where its Seat sets `spec.paused` | `TestSyncPauseChangesNoPauseItDoesNotOwn`, the config suite's pause spec |
| [0004](0004-leave-a-seats-provisioned-credentials-to-the-engine.md) | Leave a seat's provisioned credentials to the engine, under the engine's own name | `TestProvisionedNameIsTheEnginesAlone`, `TestProvisionedNameIsDeterministic`, `TestMirroredEngineDeclarationsAreUnchanged`, `TestCompanyRefsAreExactlyThePointers`, `TestEveryReferenceInADocumentIsTheOperators` |
| [0005](0005-hold-a-document-only-for-what-cannot-be-applied-safely.md) | Hold a company's document only for what cannot be applied safely | a compile error, `TestEveryFindingHasABasis`, `TestTheDocsStateTheBases`, `TestAnUndeclaredPoolPinsNoPod`, `TestContractEngineRefusesWhatItHolds`, `TestContractReportedIsApplied`, `TestContractExecutorRefusalsReachTheirObject`, `TestContractStoreRefusesWhatResolveRefuses` |
| [0006](0006-tell-the-engine-an-address-it-is-reached-at.md) | Tell the engine an address it is reached at, always | `TestContractBootstrap`, `TestContractAddressShapes`, `TestAddressShapesFollowTheEngine`, `TestBootstrapNeedsTheEnginesAddresses`, `TestEngineAddressesFollowWhereTheEngineIsReached`, the runtime suite's exposure specs |
| [0007](0007-open-the-artifact-origin-only-where-it-is-reached.md) | Open the artifact origin only where it is reached | `TestBootstrapServesOutsidePartiesOnTheirOwnListener`, `TestContractArtifactAddressShapes`, `TestArtifactsBaseURLFollowsTheEngine`, `TestEngineAddressesFollowWhereTheEngineIsReached` |
| [0008](0008-run-a-seats-executor-in-the-engine-pod-that-holds-it.md) | Run a seat's executor in the engine pod that holds the seat, its boxes on a volume of their own, and hand no engine pod an address for them | `TestExecutor`, `TestContractDirectCell`, `TestExecutorHarnessesFollowTheEngineSource`, `TestSandboxSettingsValidation`, `TestEnginePodsKeepBoxesOnAVolumeOfTheirOwn`, `TestNoEnginePodTemplateReadsThePublicAddress`, the e2e pools spec and the rest the record names |
| [0009](0009-create-and-guard-each-companys-namespaces-when-its-class-asks.md) | Create and guard a workload and a boxes namespace for each company of a class that asks, refuse every Company or class whose names could meet another's, own them by a UID label only the operator may write, never adopt a namespace the operator did not create for that Company, and run the engine in the workload namespace with no owner reference; boxes still run in the engine pod | the controller suite's per-company namespaces specs, `TestCompanyNamespaceNames`, `TestCompanyOfLabelsMapsWhatTheOperatorLabelled`, `TestTheEngineRunsWhereStatusNamesItsWorkloadNamespace`, `TestEngineClassNamespaces`, `TestManagerCompanyNamespaces`, `TestOnlyTheOperatorLabelsACompanysNamespace`, `TestCompanyNamespaceRightsAreOptIn` |
| [0010](0010-keep-a-companys-namespaces-when-it-changes-class.md) | Keep the namespaces a Company owns, named by the class that created them, when it changes to another class with per-company namespaces; the new class governs their labels, guards and the engine pods; a kept namespace is found by its labels, an owned set that names no one place is refused, and a change between the two modes stays refused | the controller suite's per-company namespaces specs for a class change, `TestACompanyKeepsTheNamesOfTheNamespacesItOwns`, `TestStaleLabelsAreTheClassLabelsTheOperatorWroteAlone`, `TestOnlyTheOperatorLabelsACompanysNamespace` |
| [0011](0011-apply-a-classs-own-objects-in-each-companys-namespaces.md) | Apply the objects a class lists in each company's namespaces with the namespace and the Company's labels filled in, refuse a namespace, a repeated object or a kind that is cluster-scoped, not served, runs pods, grants rights or is the operator's own, prune only objects labelled as a class's, by a record of kinds only the operator may write, never adopt an object it did not apply, and write only the kinds the manager is granted by name, held to company namespaces by a policy | the controller suite's per-company namespaces specs on a class's objects, `TestClassObjectsRefuseWhatTheSchemaCannotSee`, `TestAppliedKindsReadTheRecord`, `TestEngineClassNamespaces`, `TestCompanyNamespaceObjectRules`, `TestCompanyNamespaceObjectsPolicy`, `TestOnlyTheOperatorLabelsACompanysNamespace` |
| [0012](0012-give-each-companys-engine-a-mail-key-of-its-own.md) | Give each company's engine a platform mail key of its own, published to the relay before the engine signs with it for a host the class allows, rotated with an overlap, and removed with the Company | `TestPlatformMailKeysRotateWithAnOverlap`, `TestPlatformMailKeysThatLeaveTheRelayAreReplaced`, `TestLinkHostAllowed`, `TestManagerWrites`, the runtime suite's platform mail specs, `TestBootstrapGivesTheEngineItsPlatformMailKey`, `TestBootstrapRefusesAPlatformMailKeyTheRelayWould`, `TestContractPlatformMail` |
| [0013](0013-copy-a-companys-usage-totals-onto-its-status.md) | Copy a company's usage totals from its engine onto `status.usageTotals`, whole, on a jittered five-minute interval and only where the engine announces them, keep the last answer when a read fails, and never record a total below the one held within a source and epoch | `TestUsageTotalsFollowTheEngine`, `TestUsageTotalsAreReadOnTheirIntervalAlone`, `TestAUsageReadIsJittered`, `TestNoTotalEverFallsWithinASeries`, `TestUsageTotalsReadsTheContract`, `TestEngineUsageTotalsAnswerTheGrantAlone`, `TestCompanyUsageTotalsStatus`, the config suite's operate spec |
