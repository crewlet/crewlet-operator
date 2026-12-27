# ADR-0020: Give the engine a setting this API has no field for by its name, from a list the API keeps, and have the engine judge it before a running company's pods start with it

- **Status:** accepted
- **Authority:** `docs/reference/engine-settings.md`; `internal/render`,
  `settings.go`; `internal/controller`, `company_preflight.go`
- **Enforced-by:**
  `internal/render.TestEngineSettingsPageAnswersForEverySetting`,
  `internal/render.TestSettingsAreNothingTheOperatorRenders`,
  `internal/render.TestSettingsRefuseAReference`,
  `internal/render.TestEverySettingIsTried`,
  `internal/render.TestContractBootstrap`,
  `internal/render.TestContractSeatPod`,
  `test/crd.TestEngineClassSettings`,
  the runtime suite's engine settings specs

## Context

The operator writes every engine pod's `crewlet.yaml`, and the engine changes
nothing in it, so a setting the operator has no field for cannot be set on
Kubernetes at all. The log level was one, with about twenty others a platform may
have a reason to choose, and nothing said so when Crewlet added another.

A typed field for each would copy Crewlet's names, ranges, defaults and words
into this API, to be followed whenever the engine changes one, for settings
most platforms never touch. The whole file as a class's own text would let a
class contradict what the operator writes into it (a port its Services name,
the keyring, a node's roles), or change what Crewlet settles once, when a
company's stream is made.

The API server cannot judge a value of a setting it does not know, and an
engine that refuses its file does not start. A class runs many companies, so
one wrong value would stop every one of them.

## Decision

`spec.engine.settings` on the EngineClass is a list of a setting's path in
`crewlet.yaml` and its value. The API admits the paths it lists and no other
(`EngineSettingName`): settings that are the platform's to choose, may be alike
on every engine pod of a company, can be changed with a restart, and are
neither written by the operator nor given by another field. The render puts
each value at its path as it was written, and refuses one that holds a
`${NAME}` reference.

The engine judges the values. Before a running company's pods start with other
settings, its engine image validates the `crewlet.yaml` they make in the
preflight Job, whatever the class's `engine.preflight` says, and a refusal
leaves the pods as they are and is reported on the Company.

`docs/reference/engine-settings.md` says of every setting of `crewlet.yaml`
where it is given, and a test holds the page to the engine's schema: a setting
Crewlet adds fails the suite until somebody decides where a platform gives it.

## Consequences

A change of a class's settings runs one Job per company, and whatever else would
change that company's engine pods waits for its verdict with it. The Job judges
the data pod's file; a seat pod's holds the same values, without those of the
API. A company's first start is not held: it has no pods to keep, and its
engine's log names what it refuses.

A list of what a class may not set, in place of one of what it may, would pass
on a setting Crewlet adds before anybody has looked at it. A setting that turns
out to be one most platforms state, or one the operator has to reason about,
becomes a field and leaves the list.

Outside Kubernetes a server goes back to its earlier file when its engine does not
come up with a changed one ([Changing a node's
settings](https://github.com/crewlet/crewlet/blob/main/docs/guides/node-settings.md)).
The operator puts nothing back: a class is what a platform declared, and pods
that ran something else would make it say what is not so. Most of what such a
trial catches and a validation cannot, a port in use or a path that cannot be
written, is the operator's own here. Pods that do not become ready with a value
the engine accepts are reported as after a change of image, and changing the
class back starts them as before.

The settings are the class's alone. One company with others has a class of its
own; what a Company may state of its engine's file is not decided here.
