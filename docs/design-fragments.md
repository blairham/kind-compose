# Design: fragments, as a kind-compose plugin

**Status:** built (kind-compose 0.10.0, 2026-12-21). All four steps of the Plan are done:
- **The registry** (step 1) publishes, signs, resolves and pins fragments, transitively.
- **kind-compose** (step 2) reads and checks the config (`requires.sources`, `fragments:`, `presets:`,
  `patches:`, `kind-compose.local.yml`), and `init` and `update` pin fragments. Every command that
  loads the project runs the source contract (`proto/kindcompose/source/v1`), the render cache, the
  placement check and the merge. Fragment outputs reach the project as
  `${FRAGMENT_<INSTANCE>_<OUTPUT>}`. `up` records the names `down` needs (see Lifecycle). The CLI
  layer (`--preset`, `--set`, `--feature`) and `fragments list/show/why/diff` are in place.
- **The renderer** (step 3) is [blairham/kind-fragments](https://github.com/blairham/kind-fragments),
  published as `kind-compose/source/fragments`, to the design in *Decided for the renderer* below.
- **Two real fragments** (step 4), `blairham/kind-compose/fragment/kafka` (which requires
  `zookeeper`) and `blairham/kind-compose/fragment/zookeeper`, are published from kind-fragments.
  #42 ran them end to end from ghcr.io in one project: `init`, `up --wait`, an output read by the
  project's own service, a message through the broker, and `down -v`. **`schema: 1` is stable**: a
  new field is additive, and a changed meaning is a new schema number.

What #42 changed, beyond the fragments:
- **Named volumes are filled as Docker fills them** (copy-up, #73). A non-root image such as
  cp-kafka (uid 1000) could not write its own data directory in a fresh, root-owned volume.
  Fragments depend on this more than hand-written projects do, because a fragment cannot know which
  target it will land on. The kind target fills volumes from the node; on a claim target the pod
  fills its own claims with init containers (#72).
- **A fragment versions on its own** (plugin-registry 0.4.0, blairham/plugin-registry#18). #42
  found that the registry trusted a fragment only when `publish-plugin.yml` signed it at
  `refs/tags/v<version>`, so the fragments of one repository versioned in lockstep with it. A
  fragment may now also be signed at its own tag, `<name>/v<version>`, and by
  `publish-fragment.yml`. A `trust:` entry's `fragmentIdentity` is matched instead of `identity` for
  a fragment, and the default trust sets it.
**Depends on:** the plugin registry (`blairham/plugin-registry`, `docs/design.md`), and kind-compose
becoming a plugin host (its Phase 1, step 5).
**Supersedes:** that design's "Phase 2: fragments and configuration overrides", which pointed here.

## Summary

A **fragment** is a service definition its owner publishes, so that every project needing that
service pulls one definition instead of keeping a copy. A project names the fragments it uses in
`kind-compose.yml` and supplies their inputs. kind-compose turns them into ordinary compose services
before it does anything else.

Not to be confused with the Compose specification's *fragments*, which are YAML anchors and aliases
within one file. A kind-compose fragment is a published, versioned artifact that is resolved,
verified and pinned. The name stays (#86): the config key, the commands, the artifact kind, the
plugin, its repository and the signing workflow already carry it.

kind-compose does not turn them itself. A **source plugin** does: a second plugin kind beside the
target providers (kind-aws is the first of those). The host resolves, pins and verifies fragments with
the same registry code it uses for plugins, hands them to the source plugin, and gets compose YAML
back.

```
kind-compose.yml ──► kind-compose (host)
  fragments:            │ resolves + verifies (plugin-registry module)
  with:, features…      ├──► source plugin "fragments"   ─ Render ─►  compose services
                        │                                             │
  compose: files  ──────┴──────────── compose-go merge ◄──────────────┘
                                          │
                                       targets (kind, context, vcluster, kind-aws)
```

- **kind-compose holds no fragment logic.** It knows one more artifact type and one more plugin kind.
  A project that uses no fragments never downloads the plugin and sees no new config.
- **The output is a plain compose model.** `kind-compose config` prints it, and `docker compose` can
  run what it prints, so kind-compose's rule that compose stays compose still holds.
- **Rendering is pure.** The same fragment digests and inputs give the same output, offline, on every
  machine.

## Why a plugin, and why a different kind

kind-aws is a **target** provider: `Ensure`, `Install`, `Describe`, `Uninstall`, `Delete`. It owns a
cluster and what runs in it beside the project, and it acts while the project runs. A fragment owns
nothing at run time. It decides what goes into the project, before any target is involved, so the
target calls mean nothing to it. It gets its own kind, `source`, with its own contract.

Three places for rendering were considered:

| Option | Against |
|---|---|
| Built into kind-compose | Every user carries the layer model, its schema and its bugs, and its version is tied to kind-compose's |
| A separate tool that writes compose files (the plugin-registry design's 2026-12-18 decision) | The generated files are either committed, and drift from their sources, or regenerated by a step everyone must remember. The tool's version is pinned nowhere a project can see |
| **A kind-compose source plugin** | One more plugin contract in kind-compose |

The plugin keeps what the separate tool was for: the host contains no fragment code, and projects
that do not use fragments pay nothing. It also gets the renderer pinned in `kind-compose.lock` like
any other plugin, and makes rendering part of every command instead of a step before it.

chaos-lab is unaffected. It sees only the environment kind-compose stands up, so a scenario whose
environment uses fragments (kind-compose-provider renders a scenario's declared environment) gets
them with no change to chaos-lab or its providers.

## A project that uses fragments

```yaml
# kind-compose.yml
requires:
  providers:
    kind-compose/provider/kind-aws: "^0.5"
  sources:
    kind-compose/source/fragments: "^0.1"
compose: docker-compose.yml            # the project's own services, unchanged
fragments:
  kafka:
    from: acme/kind-compose/fragment/kafka   # ghcr.io/acme/…
    version: "^2.1"
    with:
      topics: [orders, refunds]
      partitions: 3
    features: [+sasl]
  orders-db:
    from: blairham/kind-compose/fragment/postgres
    version: "1.4.0"
    with: {database: orders}
patches:
  - set: services.kafka-1.environment.KAFKA_LOG_RETENTION_HOURS
    value: "1"
targets:
  local: {provider: kind-aws, config: kind-aws.yml}
```

- The key under `fragments:` (`kafka`) is the **instance name**. It prefixes every service the
  fragment produces (`kafka-1`, `kafka-ui`), so two fragments never collide.
- A service defined both by a fragment and by the project's own compose files is an **error**, naming
  both. Changing a fragment's service is what `patches:` are for; a compose override that silently wins
  by file order is what fragments exist to replace.
- `features:` are toggles the fragment's owner publishes. `+sasl` turns one on, `-sasl` off.

## Fragments as artifacts

A fragment version is an OCI artifact in the plugin registry's format: signed with cosign keyless,
pinned by digest, listed in the index. It has no per-platform manifests; one manifest serves every
platform.

- **Address:** `[<registry>/]<namespace>/kind-compose/fragment/<name>`, in the registry's address
  scheme. Fragments are published by whoever owns the service, so the namespace is usually not
  `blairham`.
- **Config media type** `application/vnd.blairham.fragment.config.v1+json`. The config is everything
  the **host** needs, so the host never reads the fragment's body:

  ```json
  {
    "name": "kafka",
    "version": "2.1.0",
    "schema": 1,
    "requires": {
      "fragments": {"zookeeper": {"from": "acme/kind-compose/fragment/zookeeper", "version": "^3"}},
      "plugins": {"kind-compose/source/fragments": "^0.1"}
    }
  }
  ```

- **One layer**, a tar of the fragment's files: its manifest (`fragment.yml`: inputs, features,
  defaults, outputs), compose templates and any files those mount. Only the source plugin reads it.
- **Trust** is the registry's: the signer identity is recorded in the lock, and a change of signer is
  reported by `update` as prominently as a change of version.

## Resolution and the lock

The host resolves fragments with the plugin-registry module, as it resolves plugins:

- `init` and `update` resolve each fragment's constraint, then its config's `requires.fragments`,
  transitively. Everything is pinned in `kind-compose.lock` under `fragments:`, beside `plugins:`, in
  the same entry format (version, constraint, digest, signer).
- **One version per fragment address** across the whole graph. Two constraints that no single version
  satisfies is an error naming both requirers, not a choice made by order.
- **One set of inputs per instance.** A fragment required twice with different `with:` must be given
  two instance names.
- **Required plugins are checked, never added.** A fragment's `requires.plugins` (a target provider
  for its stand-ins, the source plugin version its schema needs) are compared with the project's
  `requires:`. A missing or incompatible one is an error at `init` naming the line to add, as a
  missing prerequisite is. The lock changes only through `init` and `update`, never as a side effect
  of loading a project.
- Frozen mode (`--locked`, or `CI` set) applies unchanged.

## The source plugin contract

hashicorp/go-plugin over gRPC, like every other plugin. The host passes paths to the verified,
cached fragment layers; the plugin never touches the network or the registry.

| Call | Does |
|---|---|
| `Inspect(fragment)` | Return its inputs (with types and defaults), features and outputs. Used to validate `with:` before rendering, and by `fragments show` |
| `Render(request)` | Given the instances, their fragments (by path), inputs, features, preset, patches and local file, return a compose model and its **provenance**: for every value, the layer that set it and each layer it overrode |

The plugin must be **deterministic**: no clock, no environment, no network, no randomness. The host
keeps each response under a hash of the plugin binary's digest and the request's deterministic
encoding, in `$XDG_CACHE_HOME/kind-compose/renders/<hash>/` (`compose.yml`, and the whole response,
provenance included, as `response.pb`). A command whose request is unchanged loads the cached model
and never starts the plugin. With `KIND_COMPOSE_RENDER_VERIFY` set, the host renders anyway and fails
if the answer differs from the cached one: that is how a plugin returning two answers to one request
is caught.
- A cached model is checked again on every load, since the cache is a file anyone can edit, and one
  that fails the check is never cached.
- The request carries the preset `--preset` names, else the one the local file selects, and the
  CLI layer as its own field (`cli`): each `--set` instance's inputs as one JSON object, each
  `--feature` in the order given. kind-compose checks that each names an instance and is well
  formed; whether the input or feature exists is the plugin's to say. Because the flags are in the
  request, they are in the render cache's key, and one command line never answers for another.
  The flags on a project without `fragments:` are an error, not ignored.
- A project renders through exactly one source plugin. A second one in `requires.sources` is an error
  until there is a reason to choose between them.

The render cache sits in the user's cache directory, not the project's state dir as first drafted.
The state dir is keyed by project name, which is only settled after the merged model is loaded, and a
cache keyed by the whole request is correct across projects anyway.

### What a fragment may not say

A fragment carries the service's contract, never its placement, because only the invocation knows
where it runs. The host refuses rendered output that sets:

- host port bindings (`ports:` with a published port) and bind mounts of host paths;
- `deploy.placement`, `x-kind-compose.tolerations` and `x-kind-compose.serviceAccount`;
- anything a target decides: cluster, context, namespace, registry.

As built (`internal/fragments/check.go`), that is:
- a published port, in the short or the long syntax;
- a bind mount, short or long;
- `deploy.placement`, or a service-level `x-kind-compose` with any key but `secretEnv` (#96: it
  places nothing, and it is how a requirer reads a secret, *Secrets* below);
- `network_mode`, `pid` or `ipc` set to `host`;
- a volume whose `driver_opts.device` names a host path;
- any top-level key other than `services`, `volumes`, `networks`, `configs` and `secrets` (so no
  `name:` and no top-level `x-` keys).

The project sets those, through `patches:` or its own compose files. The check is in the host, not
only the plugin, so a source plugin cannot widen it.

The rendered model is loaded first, then the project's own compose files, through compose-go as
before. Interpolation, `.env` and profiles therefore apply to the merged model. A service named in
both is an error naming the fragment instance and the file, and it suggests `patches:`.

## Configuration layers

The source plugin applies, in a fixed order, lowest first:

fragment defaults < required fragments < **features** < **preset** < **patches** < **local** < CLI

- **Features** are the owner's toggles, so the owner keeps the variable names a toggle sets.
- **Presets** are named selections of fragments, features and inputs (`presets:` in
  `kind-compose.yml`, chosen with `--preset`). The plugin-registry design called these profiles; that
  name is taken, by compose's own `profiles:` and `--profile`, which kind-compose already passes
  through.
- **Patches** are explicit `set`, `delete`, `append` and `remove` operations on the rendered model. A
  patch whose target is missing is an error. A patch that edits a fragment's service is flagged on
  every render, since it is a local fork of something another team owns.
- **Local** is `kind-compose.local.yml`, gitignored, holding one engineer's inputs, features and
  preset, never patches.
- **CLI:** `--set <instance>.<input>=<value>` and `--feature <instance>:+<name>`, for one run.

Their shapes, as kind-compose checks them when it loads the file (it checks shapes and names, never
meanings):

```yaml
presets:
  minimal:
    fragments: [kafka]                  # instances it runs; omitted means all
    features: {kafka: [-sasl]}          # by instance
    with: {kafka: {partitions: 1}}      # by instance
patches:                                # exactly one of set, delete, append, remove each
  - set: services.kafka-1.environment.KAFKA_LOG_RETENTION_HOURS
    value: "1"
  - delete: services.kafka-ui           # takes no value; the others need one
```

```yaml
# kind-compose.local.yml: no patches: key is accepted
preset: minimal
fragments:
  kafka: {with: {partitions: 2}, features: [+sasl]}
```

An instance name must be a DNS label, since it prefixes service names. Each feature is `+<name>` or
`-<name>`. Every instance a preset or the local file names must be under `fragments:`, and the local
file's preset under `presets:`. `fragments:` with no `requires.sources` is an error naming the line to
add. `presets:` or `patches:` without `fragments:` is an error too.

Compose's own mechanisms (`profiles:`, `.env`, interpolation, `extends`) apply afterwards, to the
merged model, exactly as they do today.

## Commands

| Command | Does |
|---|---|
| `kind-compose config` | Unchanged: prints the final model, now including rendered fragments |
| `kind-compose fragments list` | Instances, their fragments, locked versions and enabled features |
| `kind-compose fragments show <address>` | A fragment's inputs, features and outputs (`Inspect`) |
| `kind-compose fragments why <path>` | Every layer that touched one value, and which won |
| `kind-compose fragments diff <preset> <preset>` | The rendered models of two presets, compared (`none` for no preset) |

`show` takes an instance name too. `why` renders as `up` would, flags included, and takes a path
that holds several values (`services.events-1`) to show each. `diff` names its presets as
arguments, since `--preset` is a general option.

`init`, `update` and `providers list` (the registry's shared commands) cover fragments without
change: they are entries in the same lock.

## Lifecycle

- **Every command renders.** `ps`, `logs` and `down` need the service names, and those come from the
  model. A cached render (the request hash above) makes that free when nothing changed.
- **Teardown must not depend on the current render.** `down` already removes a project's Kubernetes
  objects by its label, so an `update` between `up` and `down` cannot make it miss a service the old
  version created. But the volume names `down -v` passes to the target and the images `down --rmi`
  removes are read from the model. So, as built:
  - `up` records those names (volumes, and images for `--rmi all` and `--rmi local`) in
    `<state dir>/<project>/fragments-model.json`. It writes them before it creates anything, so an
    `up` that fails partway still leaves `down` the names.
  - Each `up` adds to the record rather than replacing it, since what an earlier one created may
    still be there.
  - `down`, `down -v` and `down --rmi`, dry runs included, act on the record's names together with
    the current model's.
  - `down -v` removes the record once the volumes are gone.

  `down` still renders, so it needs a source plugin and a lock that still answer. What the record
  saves it from is the render having changed. Only projects with `fragments:` write a record.
- **Run records.** chaos-lab's run record already carries `kind-compose.lock`, which now names every
  fragment digest a run used.

## Plan

1. **Registry:** the fragment artifact type, its config, `publish` for fragments, transitive resolution
   with the one-version rule. In `blairham/plugin-registry`.
2. **kind-compose:** `fragments:`, `patches:` and `presets:` in the config; resolution and the
   required-plugins check; the source plugin kind and its contract; the placement check on output;
   the `fragments` commands.
3. **The `fragments` source plugin** in its own repository: the fragment manifest schema, templating,
   the layers, provenance.
4. **Two real fragments,** published by their owners, used by one project, before the schema is
   called stable.

Every step is done (see Status): 1 in plugin-registry #14 and #17; 2 in #59, #63, #65, #66 and
#69; 3 in blairham/kind-fragments; 4 in #42.

## Decided for the renderer (#41)

Proposed on #41 and accepted by the maintainer on 2026-12-20:

- **Templating:** Go `text/template` with `missingkey=error`, so a misspelled input fails the render.
  The function set is fixed: `default`, `required`, `quote`, `toYaml`, `indent`, `join`, `list`,
  `has`, `feature`. There is no sprig, whose `env`, `now` and `randAlpha` would break purity.
  Templates see `.Instance`, `.With` (inputs, defaults applied), `.Features` and `.Requires.<dep>`.
- **Outputs** are templates in `fragment.yml`, rendered with everything else:
  `outputs: {connect: "{{ .Instance }}-1:2181"}`. Service names are instance-prefixed and so known
  before anything runs, which keeps rendering pure.
  - A requiring fragment reads them as `.Requires.<dep>.Outputs.<name>`; requirements render first,
    and a cycle is a render error.
  - The project's compose files read them as `${FRAGMENT_<INSTANCE>_<OUTPUT>}`: upper case, `-` as
    `_`. They come through `RenderResponse.outputs`, keyed `<instance>.<output>`.
  - Built in kind-compose: the host turns the keys into variables (`fragments.Variables`) and
    interpolates them as it does a provider's outputs, below `.env` and the shell. A
    `${FRAGMENT_...}` that names no output fails the load with the closest name. Two keys that make
    one variable, or a malformed key, are the plugin's error, and that response is never cached.
- **Which instance satisfies a requirement:** the project's own instance of the same fragment address
  if it has one, so one zookeeper serves kafka and the project. Otherwise the plugin makes one, named
  `<requirer>-<dep>` (`events-zk`). One instance per address matches the lock's one-version rule.
- **Requiring a capability** (#85, decided and built in kind-fragments). A fragment declares
  `provides: {kafka: {outputs: [bootstrap]}}`: the capabilities it provides and, for each, the
  outputs it guarantees, every one of them its own output. There is no shared definition of a
  capability. A requirement with `provides: kafka` is filled by the project's one instance whose
  fragment provides it; two is an error. With none, `from` is the default, shared or made as above,
  and it must provide the capability too. The requirer's template sees only the guaranteed outputs.
  The choice is provenance at `fragments.<instance>.requires.<dep>` (`project` or `defaults`), so
  `fragments why` shows it. Nothing changes in the registry or the lock: the default is still the
  fragment the registry pins, and a project swaps providers by naming its own instance.

## Instances a target provides

Decided on #84. A project can name an instance its target provides in place of a fragment:

```yaml
fragments:
  events: {target: aws, service: msk/events}   # kind-aws's MSK stand-in
  ui: {from: acme/kind-compose/fragment/kafka-ui, version: "^0"}   # requires {provides: kafka, ...}
```

- **The project decides**, by naming the instance. A fragment never asks a target for anything:
  `events` provides `kafka`, so it fills `ui`'s requirement of that capability by the rule above.
  Drop `events` and `ui` makes its default instead. A requirement of a named fragment is never
  filled by a provided instance.
- **The provider declares its services** in `ConfigureResponse.provided`, by a name it chooses
  (`msk/events`): the capabilities each provides, the outputs it guarantees for each, and their
  values. Like the provider's compose outputs they come from its file alone, so `config` and
  `--dry-run` need no cluster. A guarantee naming an output the service lacks is the provider's
  error.
- **kind-compose asks first.** When an instance names a target, `engine.New` builds the selected
  target before rendering, for the project name read from the project's own files
  (`compose.ProjectName`), asks it once, and keeps it. The instance must name the selected
  target, and a service its provider declares; `fragments why` and `diff` ask the same way.
- **The request carries it** as an `Instance` whose `provided` holds the target, the service, the
  capabilities and the output values, with no address, inputs or features. So the render stays
  pure, and the cache keys on the values. There is nothing to pin: `init` and `update` skip it.
- **It renders nothing.** The instance adds no services to the model, so placement never sees it,
  and `down -v` owns nothing new: the service is the target's, removed by its `Uninstall` as
  before. Its outputs reach the project as any instance's do (`${FRAGMENT_EVENTS_BOOTSTRAP}`).
## Secrets

Decided on #92. Outputs are values, and `config` prints them, so a credential is never an output.
A provider guarantees **secrets** beside outputs, as references to a Secret's key, and a requirer
wires them into its services with `x-kind-compose.secretEnv`:

```yaml
# fragment.yml of a postgres fragment
provides:
  postgres: {outputs: [host, port, user], secrets: [password]}
secrets:
  password: {composeSecret: "{{ .Instance }}-password"}   # one of its own compose secrets
```

```yaml
# compose.yml.tmpl of a fragment that requires {provides: postgres}
services:
  {{ .Instance }}:
    x-kind-compose:
      secretEnv:
        DATA_SOURCE_PASS:
{{ toYaml .Requires.db.Secrets.password | indent 10 }}
```

- **A fragment's secret** names one of its own compose `secrets:` keys (`composeSecret`, a
  template like an output, and one of the instance's own names). kind-compose renders that compose
  secret as a Secret of its own naming; `secretEnv`'s `{composeSecret: <key>}` resolves to it, so no
  fragment knows how kind-compose names its objects.
- **A target's secret** is a `SecretRef` from `ConfigureResponse.provided`
  (`docs/design-target-providers.md`, *Provided services*): one key of a Secret in the project's
  namespace, which the provider's `Install` makes. The request carries it as `{secret, key}`.
- **`.Requires.<r>.Secrets.<name>`** is a map, `{composeSecret}` or `{secret, key}`, which is
  exactly what `secretEnv` takes, so a requirer writes it the same way for either provider. Only the
  guaranteed secrets are there, as for outputs.
- **`secretEnv` with `composeSecret`** renders the compose secret even when no service mounts it,
  refuses one the project does not define and an external one (an external secret is the user's
  own object, with keys of its own: name it with `secret` and `key`), and puts the secret's content
  in the reading pod's hash, so a changed password recreates the pod, as a mounted secret already
  does.
- **docker compose** ignores `x-kind-compose`, so a requirer run there gets no secret: fragments are
  rendered by kind-compose only.

## Open questions

None at present.
