# ADR-24 — Imported validator catalog and artifact bindings

- **Decision status:** Accepted (2026-11-14; revised 2026-12-02). Binding a published release, declared
  TestEnvironments with scoped runner and target capabilities, input placement and dynamic suite parameters (§3,
  §5, §10 to §12) are proposed and outside that acceptance.
- **Implementation maturity:** `main` implements registration discovery, selection, Run binding, the
  `container-command/v1` executor with the `go-test-json/v1` result interpreter and `validators run` over
  registrations; the earlier provisional slice is removed (§9). Nothing proposed here is implemented.
- **Acceptance-test maturity:** No catalog execution against an actual upstream suite and no native-platform
  catalog acceptance is claimed.
- **Deciders:** njhensley
- **Relates to:** ADR-03 (coded errors), ADR-13 (supply-chain evidence), ADR-16 (diagnostic and conformance
  boundaries), ADR-17 (package ownership), ADR-20 (artifact publication), ADR-21 (generated workflows), ADR-23
  (upstream artifact-test interfaces), ADR-26 (composite Definitions), ADR-32 (validation plan).
- **Scope:** Discovery, selection, binding to a completed Run or a published release, test-environment admission,
  execution and result recording for imported validation suites. It does not define hardware provider
  integrations, CI scheduling, authenticated publication membership or release qualification. Binding a published
  release reads it by ADR-32's fast route and is no membership evidence. [ADR-32](0032-validation-plan.md)
  describes what to validate for a published release; a workflow job that executes its targets passes each
  target's values as `validators run` arguments, and this ADR defines only those arguments.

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
| Input roles | Exact outputs, expected formats, the required producer component and, proposed, where the input runs (§11) |
| Test origin | Source relationship to an input's producer (§4) |
| Execution image | The selected producer's pinned toolchain image |
| Working directory and command | A path beneath the verified source, and an argument vector run without a shell |
| Environment bindings | Literals, `${inputs.<role>.path}` (the staged input), `${inputs.<role>.version}` (the producer's expected version) or, proposed, `${parameters.<name>}`, `${runner.<key>}` and `${target.<key>}` (§5, §12) |
| Parameters | Proposed: the names of the dynamic values the suite reads, each with an optional default (§12) |
| Acquisition command | Optional dependency preparation, run without the artifact |
| Requirements and timeout | Platforms, capabilities and the suite execution budget; proposed, scoped runner and target capabilities (§5) |
| Credential and network requirements | Logical credentials and their delivery; destinations and ports, declared separately for acquisition and test |
| Result interpreter | Optional versioned interpreter that decides the verdict from the suite's output (§7), and what it requires |

Isolation is executor-owned: the schema has no fields for mounts, devices, privileges, credential values or
host paths, so a registration cannot weaken it. The baseline is the existing CLI diagnostic container
(non-root, read-only root and source, all capabilities dropped, no new privileges, no proxy configuration
inherited from the container client, offline test phase with the artifact mounted read-only). Only a new executor version changes it. Arguments of `command` and
`acquisition.command`, like environment values, may contain `${inputs.<declared role>.path|version}` and,
proposed, `${parameters.<name>}`, `${runner.<key>}` and `${target.<key>}` (§5, §12); each
reference is replaced with the bound text before the container starts, without shell evaluation, and any other `${` text fails loading. Optional fields are added to `v1` once
the executor can enforce or apply them: `results`, which names a result interpreter, exists now; an input's `on`
and `parameters` are proposed (§11, §12); credential and network fields come later, and until then suites needing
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
position; a selection matching nothing fails, and there is no implicit run-all. Input is exactly one of three
modes:

| Mode | Flags | Binds to |
|---|---|---|
| Build first | `--definition`, `--environment`, `--attempt` | The Run it builds |
| Existing Run | `--run .nvkr/runs/<attempt>` | A completed local Run |
| Published release (proposed) | `--release <reference> --qualification-policy <file>` | A release NVKR authenticates itself (§10) |

Build-first checks that every selected input is a planned output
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
the catalog. In every mode `sourcegit`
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

**Proposed: one scoped capability model.** Declared TestEnvironments are read from a directory
(`--test-environments <dir>`) with the same strict loading as registrations, and `local` stays built in. An
environment's offers and a registration's requirements use one model: capability keys mapped to sets of values,
in two scopes. `runner` is the machine that runs the test container; its keys are checked and never selected.
`target` is the hardware under test; each run selects one value per key.

```yaml
# TestEnvironment
provider: forge
provides:
  runner:
    platform: [linux/amd64]
    docker: ["true"]
  target:
    arch: [amd64, arm64]
    gpu: [gb200, l40s]
    ubuntu: ["24.04", "26.04"]
    kube: ["1.36"]
```

```yaml
# Registration
requires:
  runner:
    platform: [linux/amd64, linux/arm64]
    docker: ["true"]
  target:
    arch: [amd64, arm64]
    gpu: [gb200, l40s]
```

A flag is a key with the single value `"true"`. Keys and values are tokens without commas, equals signs or
whitespace, so a selection list splits unambiguously. `runner.platform` is an `os/arch` pair. Target keys are the
capability keys of the streams a plan target derives from (ADR-32), such as `arch`, `gpu`, `ubuntu`, `kube` and
`profile`, so a job passes a plan target's capabilities through unchanged, apart from `provider`, which
selects the TestEnvironment. `target.arch` is an ordinary key: the target's
operating system is the node's and is already a key, such as `ubuntu`.

For each key, the effective set is what the environment provides intersected with what every selected suite
allows. A key a suite requires that the environment lacks, or an empty effective set, is refused before any build
or download. A runner key must contain the host's value. A target key with exactly one remaining value is
selected implicitly; otherwise `--target <key>=<value>[,<key>=<value>...]`, repeatable, selects one, and an invocation that
leaves a target key unselected or selects an unoffered key or value is refused. Locally the runner and the target
are the same machine: `local` provides the host's `runner.platform`, `docker` and the matching `target.arch`, so
nothing needs selecting. A command that reads `${target.<key>}` requires that key even when `requires` omits it, so
an environment that does not offer it is refused rather than substituting nothing.

Sets are independent per key, so an environment can offer a combination its provider cannot allocate, such as an
L40S on ARM64 at a site that has L40S only on AMD64. The provider integration refuses such a combination as
`engine-capability` before it takes a machine; an environment whose combinations matter can instead be split into
one environment per hardware pool.

The same registration runs without hardware in a non-hardware TestEnvironment that offers the target keys its
command reads, for example `local` with an NVKR-managed kind cluster standing in for the site. That is how the site
controller suite runs before it runs on hardware; it needs the cluster support of the multiple-input stage.

The split is:

| Kind | Owner | Decides |
|---|---|---|
| Static | Registration | How the suite runs: inputs, command, environment, required capabilities, timeout, result interpreter, and the names of the parameters it reads (§12) |
| Static | TestEnvironment | Where and how the test runs: provider, credentials, network, and the runner and target capability values it offers |
| Dynamic | Invocation | Which combination this run uses: one value for each target capability, and a value for each parameter (§12) |

Static values are reviewed in files before a run and do not change between runs. Dynamic values are chosen per
run with `--target <key>=<value>` and `--parameters <key>=<value>` and are recorded with the result.
Commands read them as `${runner.<key>}` and `${target.<key>}`, substituted as plain text like inputs, so a suite
that needs the Kubernetes minor does not declare it again. Target capabilities describe the hardware, so they are
never suite parameters (§12).

This replaces a registration's `requires.platforms` and its list of capability names. The scoped `requires` ships
as a new registration API version that refuses the old fields, and the shipped registrations migrate in the same
change, because nothing outside this repository reads registrations. Declared TestEnvironments have not shipped, so
they take the scoped shape directly.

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
| ValidationRequest | Selections, catalog, input mode, TestEnvironment and, proposed, selected target capabilities and parameters |
| PreparedValidation | Ordered suites, admitted registrations and their file digests, the admitted TestEnvironment, build inputs, Run locator or release reference (frozen) |
| BoundValidation | Completed Run identity or, proposed, release reference and root digest; exact artifact bindings with each input's side and platform; resolved test origins |
| ValidationResult | Build outcome, environment, per-suite execution state, verdict, inputs, test origin, image, reports, timing and cleanup; proposed, the release reference, root digest and every payload digest bound, runner and target capabilities, and parameters as optional `v1` fields |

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
root that fails its policy or a payload digest mismatch is `verify-failed`; an artifact download is
`fetch-failed`; an unnamed, oversized or missing parameter is `usage`; a required capability the environment
lacks, an empty effective set, or an unselected or unoffered target value is `engine-capability`.

### 10. Proposed: bind a published release

`--release` takes an immutable publication reference pinned by its root digest (`<repository>@sha256:<root
digest>`), never a tag or a file describing one. NVKR authenticates the root
under the producer identity and issuer of the supplied qualification policy and reads the outputs it binds,
through the `lifecycle` reader ADR-32 §3 uses. The qualification policy (`nvkr.dev/qualification-policy/v1`) is
NVKR's trust file for the release's producer; it is not a consumer Verification Policy, and it is not NVKE's
streams-and-scopes document, which only a planner reads (ADR-32 §5) and which plays no part in binding. An exported `nvkr.dev/release-description/v1` document is not accepted: it is an unsigned read model
(ADR-17) and creates no lifecycle input.

Each input role binds as in §3 to exactly one named output with the declared format, the platform of its side
(§11) and one build subject of the declared component. Its bytes are downloaded by digest into the suite
workspace and checked against the payload digest the root binds before staging. `${inputs.<role>.version}` is the
version the build stamped, derived from the source tag the output's SBOM records, in the form a Run binding yields
for the same producer: never the tag with its module prefix, such as `controller/v1.2.3`, and a suite expects that form; a release whose SBOMs lack the
tag cannot be bound, as ADR-32 already requires for planning. Binding checks the root and the payload digests only
and is no membership evidence; ADR-16 and ADR-20 remain the authority for membership. The result records the
reference, the root digest and every payload digest bound, so a caller that resolved the same release can compare
them with what it expected.

### 11. Proposed: place each input on the runner or the target

An input may declare `on: runner`, the default and today's behavior, or `on: target`:

```yaml
inputs:
  executable: {output: nvkectl, component: nvkectl, format: executable}
  nodeImage: {output: node-image, component: node-image, format: disk, on: target}
```

Runner inputs bind to the host's `runner.platform` and are staged into the test container. Target inputs bind to
`linux/<target.arch>`, because target nodes run Linux, and are handed to the environment's provider integration.
§3's rule that a suite's inputs share one platform becomes one platform per side; a suite that needs several
architectures at once names each per-architecture output as its own role. Until a provider integration exists, a
registration with a target input is admitted only where `target.arch` is the host's architecture.

A provider may accept only what a published release does not record. NVKE's `nvke/e2e` suite takes each OS image
as an HTTPS URL, and a release records an OCI reference and payload digest for a disk output. Until a provider
integration delivers target inputs and verifies them where they are used, such a suite takes the URLs as
parameters (§12). NVKR records them but does not tie them to the payload digests the release binds, so verifying
the download is the caller's job. This is a stated limit, not the design.

### 12. Proposed: pass dynamic suite parameters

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

`--parameters <key>=<value>`, repeatable and split at the first `=` so a value may hold commas, supplies values. NVKR does not interpret a value: the suite owns its meaning and its
validation, and a list is passed in whatever text form the suite reads. A key the registration does not name, a value with a NUL byte or over 4 KiB, or a name with no value
and no default is refused before any build or download, because a misspelled key would otherwise run the suite on
its default silently. Values are substituted as plain text, as inputs are, with no shell evaluation, and the
values used are recorded with the result. Parameters are not credentials, which reach a suite only through
`credentialRefs`, and they change no Build identity (§8). Values that describe the hardware, such as the
Kubernetes minor and GPU, are target capabilities selected per invocation (§5), not parameters.

A registration's command assembles the strings its suite expects from inputs, capabilities and parameters. For
example, an `nvke/e2e` registration might pass:

```yaml
parameters:
  osImageAmd64Url: {}
  osImageArm64Url: {}
command:
  - go
  - test
  - ./test/e2e
  - -args
  - "-e2e.versions=controller=${inputs.controller.version},cli=${inputs.cli.version},kube=${target.kube},os-image-amd64=${parameters.osImageAmd64Url},os-image-arm64=${parameters.osImageArm64Url}"
```

The same suite then runs the same way locally and on a hardware runner:

```sh
# local or manual: NVKR authenticates the release; the host is the target
nvkr validators run --release "$REF" --qualification-policy policy.yaml nvke/nvkectl/cli

# hardware runner
nvkr validators run --release "$REF" --qualification-policy policy.yaml \
  --test-environments ./test-environments --test-env forge \
  --target arch=arm64,gpu=gb200,ubuntu=24.04 \
  --parameters tenantWorkers=2 --parameters stage=deployment nvke/e2e
```

A workflow job that executes an ADR-32 plan target runs the second form. It selects the TestEnvironment from the
target's `testEnv`, whose `provider` must match the target's, passes every other capability as
`--target <key>=<value>` and each test parameter as `--parameters`. `validators run` never reads a plan.

## Boundaries

| Boundary | Owner | Catalog limitation |
|---|---|---|
| Upstream interface | Upstream owners (for the CLI, NVKE #1578) | A registration cannot create a missing entrypoint |
| Suite completeness | Upstream inventory, checked by the interpreter | Exit zero and test counts do not prove exhaustive coverage |
| Run membership | Lifecycle checks local Run bytes; publication owners authenticate | Local binding is diagnostic, not authenticated membership |
| Release authentication (proposed) | ADR-16 and ADR-20; ADR-32 §3's fast route | Release binding checks the root and payload digests and is no membership evidence |
| Plan consumption (proposed) | ADR-32 executor jobs | `validators run` reads no plan; the job maps a target to arguments and keeps the plan inside its workflow run |
| Target hardware (proposed) | Supported provider integrations | Target inputs need one; until then they are admitted only where `target.arch` is the host's, and URLs passed as parameters are unchecked |
| Network and credentials | Executor and pipeline enforce; a delivery owner injects | Acquisition currently has unrestricted egress, and the shared `/cache` mount is inside the trust boundary |
| Infrastructure | NVKR-managed kind clusters; supported hardware integrations | A declared capability is not capacity or a lease |
| CI and qualification | ADR-21 generator; ADR-16 evidence | Catalog files grant no workflow, runner or release authority |
| Shared hardware sites (proposed) | The calling workflow | One run at a time per shared site, as NVKE serializes runs per environment, is the workflow's concurrency control; a declared environment is not a lease |

## Consequences

Engineers find suites by repository and suite group and add new ones as data when the upstream interface fits
the executor. Run binding replaces caller-supplied artifact paths, and unsupported selections fail before any
build. The cost is one generic executor whose isolation must be reviewed once and changed only by version, a
TestEnvironment schema, and a staged migration. Registrations move a suite's entrypoint and arguments from
reviewed Go into catalog data, so the catalog owner reviews them; a registration can narrow a suite and still
pass, which is why completeness stays unknown.

If the proposed sections are accepted, the suites that test a local Run also test what was published, and a
hardware job runs the same command a person runs locally, with arguments taken from a plan target. The costs are a
release download path inside the catalog, declared TestEnvironments, a new registration API version for scoped
requirements, and parameter names each suite owner maintains beside its commands.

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
| Read a validation plan target in `validators run` (`--plan-target`) | Reject: couples the catalog to ADR-32's plan schema; every target value is already an argument, which the executor job maps |
| Take inputs a caller resolved instead of reading `--release` | Reject: `validators run` derives inputs and the test origin from the release pinned by its root digest and records the root and every bound digest, so a caller can compare them with its own resolution |
| Architecture as a suite parameter | Reject: binding uses `runner.platform` and `target.arch` to choose artifacts |
| Kubernetes version or GPU as suite parameters | Reject: they describe the hardware, as ADR-32 records them |
| One fixed value per target key, one TestEnvironment per combination | Reject: environments multiply with every GPU and version; sets with per-invocation selection keep one environment per provider |
| Separate capability names, platforms and properties | Reject: one scoped key-to-values model serves registrations and environments; registrations move to a new API version and the shipped ones migrate with it, since nothing outside this repository reads them |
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
5. **Dynamic parameters (proposed):** substitution, defaults, recording and every refusal of §12.
6. **Declared environments and capabilities (proposed):** directory loading, effective sets, runner checks,
   `--target` selection with implicit single values, refusals of missing keys, empty sets and
   unselected or unoffered values, the new registration API version with the shipped registrations migrated, and
   target inputs admitted only where `target.arch` is the host's.
7. **Site controller suite without hardware (proposed):** the `nvke/e2e` registration in a non-hardware
   TestEnvironment against a Run and against a release, after the cluster support of stage 2.
8. **Hardware:** a supported provider integration with resource ownership and cleanup, which lifts the
   restriction on target inputs and refuses unallocatable combinations, and the same `nvke/e2e` registration run
   with both architectures' OS images from a job that maps a plan target to arguments.

Open questions for the proposed sections: whether `--qualification-policy` accepts any policy file, as the planner
does, or only the production policy, and whether a future `--verification-policy` file, once ADR-17 gives the
Verification Policy an authored form, should replace it as the trust input; which package owns the rule that
turns a recorded source tag into `${inputs.<role>.version}`; whether a run may override one input with an
artifact from outside the release, as NVKE's qualification dispatch overrides single component versions, recorded
as unauthenticated; whether a run may extend the
registration's timeout, as NVKE streams that set a suite timeout or enable the GPU runtime need, or a registration
declares its upper bound; and where a TestEnvironment keeps non-secret site settings, such as a registry
organization or node user, that are neither credentials nor offered capabilities.

Diagnostic results never become qualification evidence. Named validation, artifact-production and upstream
interface owners must approve the schemas and executor before maintained adoption.
