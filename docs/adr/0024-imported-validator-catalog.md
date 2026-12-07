# ADR-24 — Imported validator catalog and artifact bindings

- **Decision status:** Accepted (2026-11-14; revised 2026-12-02). Binding a published release or a validation plan
  target, declared TestEnvironments with target platforms and properties, input placement and declared suite
  parameters (§3, §5, §10 to §13) are proposed and outside that acceptance.
- **Implementation maturity:** `main` implements registration discovery, selection, Run binding, the
  `container-command/v1` executor with the `go-test-json/v1` result interpreter and `validators run` over
  registrations; the earlier provisional slice is removed (§9). Nothing proposed here is implemented.
- **Acceptance-test maturity:** No catalog execution against an actual upstream suite and no native-platform
  catalog acceptance is claimed.
- **Deciders:** njhensley
- **Relates to:** ADR-03 (coded errors), ADR-13 (supply-chain evidence), ADR-16 (diagnostic and conformance
  boundaries), ADR-17 (package ownership), ADR-20 (artifact publication), ADR-21 (generated workflows), ADR-23
  (upstream artifact-test interfaces), ADR-26 (composite Definitions), ADR-32 (validation plan).
- **Scope:** Discovery, selection, binding to a completed Run, a published release or a validation plan target,
  test-environment admission, execution and result recording for imported validation suites. It does not define
  hardware provider integrations, CI scheduling, authenticated publication membership or release qualification.
  Binding a published release reads it by ADR-32's fast route and is no membership evidence.
  [ADR-32](0032-validation-plan.md) describes what to validate for a published release; this ADR's `validators run`
  is one executor of its targets.

## Context

[ADR-23](0023-upstream-artifact-behavioral-validation.md) lets NVKR run upstream tests against NVKR-built
artifacts without owning their assertions. The current CLI diagnostic does this for `nvkectl` only, with
suite, component and execution conventions hard-coded for that one case. Controller images, charts,
end-to-end suites and other repositories need the same capability, and per-suite command branches or a Go
adapter per repository would scatter requirements and repeat Plan interpretation.

Upstream artifact-test interfaces are commands run in a container from a source checkout. One executor with
fixed isolation can therefore serve every repository, provided a registration can declare what it needs but
cannot grant itself access, credentials or runners. AICR's [validator catalog](https://github.com/NVIDIA/aicr/blob/3a6e8609a6c3661b3e0220054232180b50388a67/recipes/validators/catalog.yaml)
is the organizational precedent: checks are named and described separately from their implementations and
from what selects them.

## Decision

### 1. Register suites as container commands

A validation suite is a registered container command that tests selected outputs of a completed NVKR Run or,
proposed, a published release (§10).
Assertions, fixtures and entrypoints stay upstream; upstream repositories never depend on NVKR. One versioned
executor, `container-command/v1`, admits each registration's:

| Configuration | Meaning |
|---|---|
| Input roles | Exact outputs, expected formats, the required producer component and, proposed, where the input runs (§12) |
| Test origin | Source relationship to an input's producer (§4) |
| Execution image | The selected producer's pinned toolchain image |
| Working directory and command | A path beneath the verified source, and an argument vector run without a shell |
| Environment bindings | Literals, `${inputs.<role>.path}` (the staged input), `${inputs.<role>.version}` (the producer's expected version) or, proposed, `${parameters.<name>}` (§13) |
| Parameters | Proposed: the names of the dynamic values the suite reads, each with an optional default (§13) |
| Acquisition command | Optional dependency preparation, run without the artifact |
| Requirements and timeout | Platforms, capabilities and the suite execution budget |
| Credential and network requirements | Logical credentials and their delivery; destinations and ports, declared separately for acquisition and test |
| Result interpreter | Optional versioned interpreter that decides the verdict from the suite's output (§7), and what it requires |

Isolation is executor-owned: the schema has no fields for mounts, devices, privileges, credential values or
host paths, so a registration cannot weaken it. The baseline is the existing CLI diagnostic container
(non-root, read-only root and source, all capabilities dropped, no new privileges, no proxy configuration
inherited from the container client, offline test phase with the artifact mounted read-only). Only a new executor version changes it. Arguments of `command` and
`acquisition.command`, like environment values, may contain `${inputs.<declared role>.path|version}` and,
proposed, `${parameters.<name>}`, `${platforms.target}` and `${properties.<key>}` (§5, §13); each
reference is replaced with the bound text before the container starts, without shell evaluation, and any other `${` text fails loading. Optional fields are added to `v1` once
the executor can enforce or apply them: `results`, which names a result interpreter, exists now; an input's `on`
and `parameters` are proposed (§12, §13); credential and network fields come later, and until then suites needing
them cannot be registered. An older reader refuses such a field as
unknown, and changing a field's meaning needs a new API version.

### 2. Discover registrations by repository, suite group and suite

A registration lives at `{repository}/{suite-group}/{suite}.yaml`; its ID is that path without `.yaml`. A suite
group usually names an artifact (`nvke/nvkectl`) but may be an end-to-end group consuming several. NVKR uses its
shipped catalog by default; `--validator-catalog <dir>` selects a complete replacement with nothing inherited,
and `--data` keeps its producer-catalog meaning. Loading is strict and bounded: any unexpected entry, symlink,
duplicate ID, unknown field or invalid document fails the whole catalog, even when unselected. Readers dispatch
on exact `apiVersion` and `kind` and refuse duplicate keys, nulls, YAML aliases, anchors, merge keys and
multi-document streams. A registration has at most 64 input roles, platforms, capabilities and parameters, and at
most 256 command arguments and environment bindings.

```yaml
apiVersion: nvkr.dev/validator-registration/v1
kind: ValidatorRegistration
id: nvke/nvkectl/contract
description: Run upstream process contracts against a built nvkectl executable.
inputs:
  executable: {output: nvkectl, component: nvkectl, format: executable}
testOrigin: {fromInput: executable}
image: {fromInput: executable}       # the producer's pinned toolchain image
workingDirectory: cli
acquisition:
  command: [go, mod, download]
command: [make, --no-print-directory, test-artifact, GO=go, "GO_TEST_FLAGS=-count=1 -timeout=15m -json"]
environment:
  NVKECTL: "${inputs.executable.path}"
  NVKECTL_EXPECTED_VERSION: "${inputs.executable.version}"
results: {interpreter: go-test-json/v1, goTestJSON: {requiredPackages: [command-line-arguments]}}
requires: {platforms: [linux/amd64, linux/arm64], capabilities: [docker]}
timeout: 30m
```

`make test-artifact` is NVKE's supplied-executable entrypoint, proposed in
[NVKE #1578](https://github.com/dsx-ai-factory/nvke/pull/1578). It compiles the upstream harness and never
rebuilds `nvkectl`; on a revision without it, the suite fails rather than testing a rebuilt binary.

### 3. Select suites and bind them to their inputs

Selections are exact IDs or parent paths, processed in user order with duplicates keeping their first
position; a selection matching nothing fails, and there is no implicit run-all. Input is exactly one of four
modes:

| Mode | Flags | Binds to |
|---|---|---|
| Build first | `--definition`, `--environment`, `--attempt` | The Run it builds |
| Existing Run | `--run .nvkr/runs/<attempt>` | A completed local Run |
| Published release (proposed) | `--release <reference> --qualification-policy <file>` | A release NVKR authenticates itself (§10) |
| Plan target (proposed) | `--plan-target <plan>#<target id>` | One validation plan target generated in the same workflow run (§11) |

A plan target names its own suite, so it takes no selection. Build-first checks that every selected input is a planned output
before building, and a failed build binds nothing. Validation continues only from a successfully completed Run.

Lifecycle opens the Run through `CaptureLocalDiagnosticArtifacts`, which checks every output's bytes. Each input
role binds to exactly one named output with the declared format, a declared platform and one build subject of
the declared component. Callers supply no artifact paths or digests. An existing Run must be a local Run with
captured inputs: the default `run local` captures them, and a Run with an explicit `--environment` needs
`--capture-inputs-root`. Hosted Runs need lifecycle capture first;
composite Runs stay deferred under ADR-26.

```sh
nvkr validators run --validator-catalog ./company-validators --run .nvkr/runs/<attempt> \
  --test-env local nvke/nvkectl/contract
```

### 4. Derive the test origin from the artifact's build source

For a Run, factory derives the test source's repository, commit and tree from the origin role's producer in the
Run's Plan. For a published release (proposed), they come from the SBOM the authenticated root binds to the output
bound to the origin role, by the rule of ADR-32 §8, and one package owns that derivation for both the planner and
the catalog. A plan target carries the origin the planner derived by that rule (§11). In every mode `sourcegit`
imports and verifies it. Registrations and invocations cannot substitute a branch,
`latest` or a local checkout, or override toolchain pins. Other inputs keep their own source identity; sharing a
repository or version string does not establish a common revision.

### 5. Admit one TestEnvironment per invocation

A TestEnvironment is a versioned declaration of a provider, capabilities, credential bindings and permitted
network. It is diagnostic configuration, not the lifecycle Environment, and does not affect Build identity.

```yaml
apiVersion: nvkr.dev/test-environment/v1
kind: TestEnvironment
metadata: {name: forge}
provider: forge
credentialRefs:
  forgeAPIKey: {source: env, name: FORGE_API_KEY}
provides: {capabilities: [bare-metal]}
network:
  egress:
    - {host: api.forge.example.invalid, port: 443}
```

`--test-env <name>` selects it; the default is `local`, which provides Docker with no credentials and no
test-phase network. This is a resolution rule, not a fallback: an environment that cannot satisfy a selected
suite fails the invocation before any build, and a named environment never falls back to another. The first
stage ships only `local`.

**Proposed: declared environments offer sets; an invocation selects from them.** Declared TestEnvironments are
read from a directory (`--test-environments <dir>`) with the same strict loading as registrations, and `local`
stays built in. A TestEnvironment declares what it can provide as sets of allowed values:

```yaml
provides:
  capabilities: [bare-metal, gpu]        # names a registration may require
  platforms: [linux/amd64, linux/arm64]  # platforms of the hardware it can offer
  properties:                            # other hardware and versions it can offer
    gpu: [gb200, l40s]
    ubuntu: ["24.04", "26.04"]
    kube: ["1.36"]
```

Property keys are the capability keys of the streams that a plan target is derived from (ADR-32), so NVKE's
`gpu`, `ubuntu` and `kube` keep their names here.

The split is:

| Kind | Owner | Decides |
|---|---|---|
| Static | Registration | How the suite runs: inputs, command, environment, requirements, timeout, result interpreter, and the names of the parameters it reads (§13) |
| Static | TestEnvironment | Where and how the test runs: provider, credentials, network, and the platforms and property values it can offer |
| Dynamic | Invocation | Which of those combinations this run uses: one target platform and one value for each property, and a value for each parameter (§13) |

Static values are reviewed in files before a run and do not change between runs. Dynamic values are chosen per
run, on the command line with `--platform`, `--property <key>=<value>` and `--parameters <key>=<value>`, or by
a plan target, and are recorded with the result.

`--platform` selects the target platform and `--property <key>=<value>`, repeatable, selects a property value.
A plan target supplies both from its capabilities (§11). Each selection must be in the environment's set. A
platform or property with exactly one allowed value is selected implicitly; one with several must be selected,
and an invocation that leaves one unselected, selects an undeclared key or selects a value outside its set is
refused before any build or download. The selected target platform must also be in each selected suite's
`requires.platforms`.

`capabilities` keeps its meaning, a set of names a registration requires, so `requires.capabilities` does not
change shape within `v1`. Properties describe the environment, so they are never suite parameters (§13); the
architecture is never a parameter either, because binding uses the target platform to choose artifacts. A command
may read the selections as `${platforms.target}` and `${properties.<key>}`, substituted as plain text like inputs,
so a suite that needs the Kubernetes minor does not declare it again.

An invocation has two platforms. The runner platform is where the test container runs and is always the host's.
The target platform is the hardware under test. `local` offers only the host's platform and no properties, so
locally the two platforms are the same and nothing needs selecting.

Registrations declare requirements; they do not authorize access, credential use or runners. Selecting a
network-capable environment never widens a suite's access. Credentials reach only the phases that need them and
are excluded from retained configuration and results. Test commands run without network. Until pipeline can
enforce declared destinations, acquisition keeps the current unrestricted egress (see Boundaries). Suites
needing test-phase network, credentials or a cluster fail admission until the executor can enforce that access.

### 6. Execute through the existing owners

`pkg/nvkr/validation` owns loading, selection, preparation, binding and result recording. Factory keeps Plan
interpretation, `sourcegit` source import, pipeline container execution and process lifetime, and lifecycle
Run opening and the local build path. The CLI and SDK delegate.

Suites run in order. For each: acquire source and image; prepare a private workspace and dependencies; prepare
runtime resources; stage checked inputs; execute; capture outcome and diagnostics; stop and join; clean up;
persist the result. Timeout and cancellation stop the suite, still run cleanup and are recorded as the suite's
termination. Setup and cleanup have bounded timeouts separate from the suite timeout. Cleanup failure is
reported without hiding a suite failure. Suites needing a Kubernetes cluster get an NVKR-managed kind cluster,
one per suite by default, with cleanup ownership registered before creation. Hardware suites need an explicitly
supported integration, such as Forge or DSX, with defined resource ownership and cleanup.

### 7. Record results without granting evidence authority

Four records carry an invocation from input to result:

| Record | Contents |
|---|---|
| ValidationRequest | Selections, catalog, input mode, TestEnvironment and, proposed, selected target platform, property values and parameters |
| PreparedValidation | Ordered suites, admitted registrations and their file digests, the admitted TestEnvironment, build inputs, Run locator, release reference or plan target (frozen) |
| BoundValidation | Completed Run identity or, proposed, release reference and root digest or plan target id; exact artifact bindings with each input's side and platform; resolved test origins |
| ValidationResult | Build outcome, environment, per-suite execution state, verdict, inputs, test origin, image, reports, timing and cleanup; proposed, the release or plan target, runner and target platforms, selected property values and parameters as optional `v1` fields |

The ValidationResult (`nvkr.dev/validation-result/v1`) is created before any build and updated as execution
progresses. In the first stage it is printed once, after the last suite and the Run's release, and only for a
bound Run: a refusal or failed build prints none, and its build field names the bound Run rather than a build
outcome. Recording a failed build, progress updates and retention come later within `v1`: a failed build's
record has a null `build.run`, which the first stage already allows, and other additions are optional fields
omitted when unset. Each suite reports passed, failed or execution error. The verdict starts from the process
outcome: any exit status other than zero is failed, except 125–127. The container runtime exits with those when
it cannot launch the command, and a suite's own use of them cannot be told apart, so they are execution errors,
as are a timeout, cancellation or failed setup. At exit zero, a registration may declare a versioned result
interpreter that decides between passed and failed from the suite's output, and the result records which
interpreter decided. The first, `go-test-json/v1`, carries over the earlier CLI result checks: it reads
`go test -json` events from standard output and fails results that are failed, skipped, empty or incomplete, or
that have no passing top-level test in each package the registration requires. Interpreters are compiled into NVKR,
because each decides what passed means, and are named with a version; a catalog names one but cannot supply
one. Each owns one settings block under `results`, so a later interpreter brings its own settings rather than
reusing another's, and a registration may carry only its interpreter's block. Without an interpreter, exit zero
is passed; that rule cannot detect a suite that skips its tests and exits zero, and the result records that no
interpreter decided. A pass stands only if the inputs still match their bound bytes afterwards and the Run was
held throughout; otherwise it is an execution error. Neither rule proves exhaustive coverage, so a verdict never
establishes that testing was
complete.

The lane is **none (descriptive)**. A pass is a diagnostic result: it issues no ConformanceReceipt, satisfies
no ADR-13 evidence and cannot authorize signing or promotion (ADR-16).

### 8. Keep Build identity unchanged

Registration and TestEnvironment edits never change Build Digests or a Plan. Results are not reused because
Build Digests match. Raw SHA-256 records exact file integrity only; no new digest family or receipt is added.

### 9. Migrate in stages

The model replaced the provisional slice in order: discovery, selection and binding, execution and results,
then the `validators run` route. `validators list|describe` moved from `--catalog <index>` to
`--validator-catalog <dir>`. Once `validators run` had migrated and the shipped `nvke/nvkectl` registrations
declared the CLI result interpreter, the index, `nvkr.dev/validator/v1` entries, the `nvke-cli/v1` adapter and
`--profile` were removed, so retiring `--profile` did not drop its skipped-test checks; profiles were never
reinterpreted as Run bindings.
`test --validation-config` (formerly `validate --config`) retains its separate diagnostic semantics; ADR-17 owns the command alias window.

Errors use existing ADR-03 codes; none are added. Invalid configuration is `invalid-catalog` or `usage`; unknown
selections and environments `unsupported`; unmet capabilities, platforms and formats, including a bound output
whose format differs from the registration, `engine-capability`; missing or ambiguous outputs and subjects and
producer disagreements `verify-failed`; an incomplete Run `gate-unmet`; source acquisition `fetch-failed`; a
failed suite keeps the current diagnostic's `build-failed`; timeout and cancellation `timeout`. Proposed: a release
root that fails its policy, a payload digest mismatch or a plan target whose components or test origin disagree
with the registration is `verify-failed`; an artifact download is `fetch-failed`; an unnamed, oversized or missing
parameter, a plan target with a foreign executor, or flags combined with `--plan-target` is `usage`; an
unselected, undeclared or unoffered platform or property value is `engine-capability`.

### 10. Proposed: bind a published release

`--release` takes an immutable publication reference, never a file describing one. NVKR authenticates the root
under the producer identity and issuer of the supplied qualification policy and reads the outputs it binds,
through the `lifecycle` reader ADR-32 §3 uses. The qualification policy (`nvkr.dev/qualification-policy/v1`) is
NVKR's trust file for the release's producer; it is not a consumer Verification Policy, and it is not NVKE's
streams-and-scopes document, which only a planner reads (ADR-32 §5) and which plays no part in binding. An exported `nvkr.dev/release-description/v1` document is not accepted: it is an unsigned read model
(ADR-17) and creates no lifecycle input.

Each input role binds as in §3 to exactly one named output with the declared format, the selected platform of its
side (§12) and one build subject of the declared component. Its bytes are downloaded by digest into the suite
workspace and checked against the payload digest the root binds before staging. `${inputs.<role>.version}` is the
version the build stamped, derived from the source tag the output's SBOM records; a release whose SBOMs lack the
tag cannot be bound, as ADR-32 already requires for planning. Binding checks the root and the payload digests only
and is no membership evidence; ADR-16 and ADR-20 remain the authority for membership.

### 11. Proposed: run one validation plan target

`--plan-target` reads one target of an `nvkr.dev/validation-plan/v1` plan. The plan is unsigned, so it is used only
inside the workflow run that generated it (ADR-32 §4), and the catalog does not read the release again: every
component of a target is already resolved.

- **Executor and suite.** The target's executor must be `validators`. Its `suite` is an ADR-24 suite ID, resolved
  and admitted by the loader as any selection is.
- **Environment.** `testEnv` selects the TestEnvironment. Capabilities map as follows, under the rules of §5,
  and a mismatch is refused, never reconciled:
  - `provider` must equal the environment's `provider`.
  - `arch` selects the offered platform with that architecture; none or more than one is refused.
  - Every other capability selects the property of the same key and must be in its set. This includes labels
    that only group streams, such as `profile: perf`: an environment that serves them declares them, as a
    `forge-perf` environment would declare `profile: [perf]` and `machineType: [cpu]`. A capability the
    environment does not declare is refused.
- **Parameters.** `testParams` supplies the suite's dynamic parameters (§13).
- **Components.** Each key of `components` is an input role of the registration; a missing or undeclared role is
  refused. A component must carry the `release` origin and a digest-pinned reference, or a url with a payload
  digest; its bytes are downloaded and checked against that digest. Components of other origins are refused.
- **Test origin.** `testOrigin` is required and must name the component bound to `testOrigin.fromInput`.
  `sourcegit` imports and verifies it as §4 does.

The plan target is the only source of these values: `--test-env`, `--platform`, `--property`, `--parameters` and
suite selections are refused with `--plan-target`, so a workflow cannot drift from its plan.

### 12. Proposed: place each input on the runner or the target

An input may declare `on: runner`, the default and today's behavior, or `on: target`:

```yaml
inputs:
  executable: {output: nvkectl, component: nvkectl, format: executable}
  nodeImage: {output: node-image, component: node-image, format: disk, on: target}
```

Runner inputs bind to the runner platform and are staged into the test container. Target inputs bind to the
target platform and are handed to the environment's provider integration. §3's rule that a suite's inputs share
one platform becomes one platform per side. Until a provider integration exists, a registration with a target
input is admitted only where the target platform is the host's.

### 13. Proposed: pass dynamic suite parameters

Parameters are the suite's dynamic values (§5). There is no shared parameter schema: each registration names the
keys its own commands read, and the key an invocation supplies must match one of them. A name may carry a default:

```yaml
parameters:
  tenantWorkers: {default: "1"}
  stage: {default: full}
  kapsBenchRecipes: {}
command: [make, test-e2e, "TENANT_WORKERS=${parameters.tenantWorkers}", "STAGE=${parameters.stage}"]
environment:
  KAPS_BENCH_RECIPES: ${parameters.kapsBenchRecipes}
```

`--parameters <key>=<value>`, repeatable and split at the first `=` so a value may hold commas, or a plan
target's `testParams` supplies values. NVKR does not interpret a value: the suite owns its meaning and its
validation, and a list is passed in whatever text form the suite reads. A key the registration does not name, a value with a NUL byte or over 4 KiB, or a name with no value
and no default is refused before any build or download, because a misspelled key would otherwise run the suite on
its default silently. Values are substituted as plain text, as inputs are, with no shell evaluation, and the
values used are recorded with the result. Parameters are not credentials, which reach a suite only through
`credentialRefs`, and they change no Build identity (§8). Values that describe the environment, such as the
Kubernetes minor and GPU, are TestEnvironment properties selected per invocation (§5), not parameters.

The same suite then runs the same way locally and on a hardware runner:

```sh
# local or manual: NVKR authenticates the release; the host is the target
nvkr validators run --release "$REF" --qualification-policy policy.yaml nvke/nvkectl/cli

# hardware runner, by hand
nvkr validators run --release "$REF" --qualification-policy policy.yaml \
  --test-environments ./test-environments --test-env gh-hw --platform linux/arm64 \
  --property gpu=gb200 --property ubuntu=24.04 --property kube=1.36 --parameters tenantWorkers=2 --parameters stage=deployment nvke/e2e

# hardware runner, from a plan generated earlier in the same workflow run
nvkr validators run --test-environments ./test-environments --plan-target plan.json#<target id>
```

## Boundaries

| Boundary | Owner | Catalog limitation |
|---|---|---|
| Upstream interface | Upstream owners (for the CLI, NVKE #1578) | A registration cannot create a missing entrypoint |
| Suite completeness | Upstream inventory, checked by the interpreter | Exit zero and test counts do not prove exhaustive coverage |
| Run membership | Lifecycle checks local Run bytes; publication owners authenticate | Local binding is diagnostic, not authenticated membership |
| Release authentication (proposed) | ADR-16 and ADR-20; ADR-32 §3's fast route | Release binding checks the root and payload digests and is no membership evidence |
| Plan trust (proposed) | ADR-32 §4 | A plan target is accepted only in the workflow run that generated it |
| Target hardware (proposed) | Supported provider integrations | Target inputs need one; until then they are admitted only where the target platform is the host's |
| Network and credentials | Executor and pipeline enforce; a delivery owner injects | Acquisition currently has unrestricted egress, and the shared `/cache` mount is inside the trust boundary |
| Infrastructure | NVKR-managed kind clusters; supported hardware integrations | A declared capability is not capacity or a lease |
| CI and qualification | ADR-21 generator; ADR-16 evidence | Catalog files grant no workflow, runner or release authority |

## Consequences

Engineers find suites by repository and suite group and add new ones as data when the upstream interface fits
the executor. Run binding replaces caller-supplied artifact paths, and unsupported selections fail before any
build. The cost is one generic executor whose isolation must be reviewed once and changed only by version, a
TestEnvironment schema, and a staged migration. Registrations move a suite's entrypoint and arguments from
reviewed Go into catalog data, so the catalog owner reviews them; a registration can narrow a suite and still
pass, which is why completeness stays unknown.

If the proposed sections are accepted, the suites that test a local Run also test what was published, and a
hardware job runs a plan target with the same command a person runs locally. The costs are a release download
path inside the catalog, declared TestEnvironments with two platforms, and parameter names each suite owner
maintains beside its commands.

## Alternatives considered

| Alternative | Decision |
|---|---|
| Typed Go adapter per upstream interface | Reject: Go changes for every repository; the executor keeps the same container isolation |
| Explicit `catalog.yaml` index | Reject: path-derived IDs give each registration one owner |
| Profiles binding a local Plan and artifact paths | Reject: Run binding checks bytes and removes caller paths |
| Shell commands, mounts or provisioning in YAML | Reject: lets registrations weaken isolation |
| Group by deployment, conformance or performance | Reject: repository and suite group are the navigation keys |
| Copy AICR's schema and Job runtime | Reject: no artifact roles; imposes cluster execution on CLI checks |
| Copy upstream tests into NVKR | Reject: duplicates assertion ownership |
| Read an exported `release-description/v1` file as input | Reject: an unsigned read model that anyone can edit |
| Read the release again from a plan target | Reject: ADR-32 §4 resolves every component so an executor never does |
| Architecture as a suite parameter | Reject: binding must use it to choose artifacts |
| Kubernetes version or GPU as suite parameters | Reject: they describe the environment, as ADR-32 records them |
| One fixed value per property, one TestEnvironment per combination | Reject: environments multiply with every GPU and version; sets with per-invocation selection keep one environment per provider |
| Key-value `requires.capabilities` | Reject within `v1`: a shape change needs a new API version; `properties` is additive |
| Free-form parameters with no declaration | Reject: a misspelled key would run the suite on its default without notice |
| A pattern or type for each parameter in the registration | Reject: the suite already owns its values' meaning; NVKR bounds and records them and substitutes them without a shell |

## Acceptance and follow-ups

Each stage has its own acceptance.

1. **CLI through Run binding:** both `nvke/nvkectl` suites through `container-command/v1` in `local` on native
   Linux AMD64 and ARM64, from `--run` and build-first, at an NVKE revision with #1578. Negatives include a
   broken or wrong-version executable, changed bytes, unknown or ambiguous output, incomplete Run, missing
   entrypoint, unsupported capability, timeout and signals.
2. **Multiple inputs and a cluster:** enforced test-phase access confined to the suite's own kind cluster, then
   one suite consuming two named inputs with teardown after failure, timeout and cancellation.
3. **CI:** hosted Run capture first, then the same registrations on generator-owned workflows.
4. **Release binding (proposed):** both `nvke/nvkectl` suites from `--release` on native Linux AMD64 and ARM64.
   Negatives include a root that fails its policy, an unknown or ambiguous output, a payload digest mismatch and
   a release whose SBOMs lack source tags.
5. **Dynamic parameters (proposed):** substitution, defaults, recording and every refusal of §13.
6. **Declared environments and selections (proposed):** directory loading, `--platform` and `--property`
   resolution, implicit single values, refusals of unselected, undeclared and unoffered values, and target inputs
   admitted only where the target platform is the host's.
7. **Plan targets (proposed):** a plan generated and consumed in one hosted workflow run, refusing a foreign
   executor, mismatched capabilities, a missing or mismatched test origin and components of other origins.
8. **Hardware:** a supported provider integration with resource ownership and cleanup, which lifts the
   restriction on target inputs.

Open questions for the proposed sections: whether `--qualification-policy` accepts any policy file, as the planner
does, or only the production policy, and whether a future `--verification-policy` file, once ADR-17 gives the
Verification Policy an authored form, should replace it as the trust input; whether a plan target's `declared`, `resolved` or `override` components may
ever bind, recorded as unauthenticated; whether ADR-32 renames its `capabilities` map to `properties`; and which
package owns the rule that turns a recorded source tag into `${inputs.<role>.version}`; whether a run may extend the
registration's timeout, as NVKE streams that set a suite timeout or enable the GPU runtime need, or a registration
declares its upper bound; and where a TestEnvironment keeps non-secret site settings, such as a registry
organization or node user, that are neither credentials nor offered properties.

Diagnostic results never become qualification evidence. Named validation, artifact-production and upstream
interface owners must approve the schemas and executor before maintained adoption.
