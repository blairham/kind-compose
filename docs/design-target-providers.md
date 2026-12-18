# Design: target providers

**Status:** DRAFT, for review. Nothing here is implemented.
**Depends on:** the plugin registry (`blairham/plugin-registry`, `docs/design.md`), which leaves
"the kind-aws target contract" open as Phase 1, step 4. This document is that step.

## Summary

A **target provider** is a plugin that owns a cluster and what runs in it beside a compose project.
kind-compose already has targets (a kind cluster it owns, an existing cluster through a kube context,
a vcluster); a provider is one more kind of target, whose cluster and services come from a plugin
instead of from kind-compose's own code. kind-aws is the first.

```
kind-compose.yml                         kind-compose (host)
  requires:                                │ resolves, verifies, pins (plugin-registry host)
    providers: kind-aws ~> 0.5             │
  targets:                                 ├──► kind-aws (plugin)   Ensure  ─► cluster handle
    local: {provider: kind-aws,            │                        Install ─► services in the namespace
            config: kind-aws.yml}          │                        Describe ─► outputs for interpolation
                                           │
                                           └──► the existing Remote target, over the handle:
                                                apply, images, publish, bindings, down
```

- **kind-compose keeps everything it does today.** A provider hands back a cluster; from there the
  project is applied, its images delivered and its ports published by the code that already does
  that for `context:` targets.
- **The plugin owns only what is its own:** the cluster's existence, the cluster-wide components it
  installs, and the per-project services it puts beside the project.
- **One binary, two roles.** kind-aws serves the contract when kind-compose launches it, and is the
  normal CLI otherwise.

## Configuration

```yaml
# kind-compose.yml
requires:
  providers:
    kind-compose/provider/kind-aws: "~> 0.5"

targets:
  local:
    provider: kind-aws        # the name, resolved against requires.providers
    config: kind-aws.yml      # handed to the plugin; relative to kind-compose.yml
    namespace: shop           # as for any target; default: the project's name
    shared: true              # several projects use the cluster; down never deletes it
default: local
```

- `provider` and `kind` are exclusive; `provider` and `context` are exclusive. `isolation: vcluster`
  is allowed with a shared provider target (see *vcluster*).
- The plugin's version is pinned in `kind-compose.lock` like any plugin. `kind-compose init` and
  `update` resolve it; frozen mode (`--locked`, or `CI` set) refuses a provider the lock lacks.
- `registry`, `storageClass`, `volumeSize` and `publish` keep their meanings. When the handle names
  a registry or a storage class and the target sets none, the handle's is used.

## The contract

### Transport

hashicorp/go-plugin over gRPC, as chaos-lab's providers use. The Go package that holds the protobuf
service, its generated code and the go-plugin glue is public, `github.com/blairham/kind-compose/pkg/targetplugin`,
so a provider imports it without importing kind-compose's internals. Handshake:

```go
var Handshake = goplugin.HandshakeConfig{
    ProtocolVersion:  1,
    MagicCookieKey:   "KIND_COMPOSE_TARGET_PLUGIN",
    MagicCookieValue: "kind-compose-target",
}
```

`ProtocolVersion` changes only for a change an older host or plugin cannot read. New optional fields
and new capabilities do not change it.

### Calls

| Call | Does | Streams |
|---|---|---|
| `Info` | Name, plugin version, contract version, capabilities | no |
| `Validate` | Parse and check the target's config; return every problem with its file and line | no |
| `Ensure` | Create or adopt the cluster, idempotently, and return its handle | progress |
| `Install` | Install the services the config declares into the project's namespace | progress |
| `Describe` | Return the project's outputs: endpoints and anything else its services need | no |
| `LoadImages` | Make images available to the cluster (only with the `images.load` capability) | progress |
| `Uninstall` | Remove what `Install` made in the namespace, and its data | progress |
| `Delete` | Delete the cluster, when the plugin owns it | progress |

Every call that changes something takes `dry_run`. A dry run changes nothing and streams what it would
do, line by line, in the same words the real call would use.

**Progress.** A streaming call sends `Event`s: `log` (a line for the user, with a level), `step` (a
named phase starting or finishing) and, last, exactly one `result` carrying the call's reply or its
error. kind-compose prints log lines under the target's name, as it prints its own. A stream that ends
without a `result` is an error naming the call.

**Errors.** A plugin returns gRPC status codes with a message meant for the user. `FAILED_PRECONDITION`
with the detail `not_running` maps to kind-compose's `ErrNotRunning`; `INVALID_ARGUMENT` is a config
problem and is printed with its file and line.

### What every call receives

- `project`: the compose project's name, and `namespace`, the target's namespace.
- `config`: the provider config's bytes and its absolute directory, so relative paths in it resolve.
  kind-compose reads the file; the plugin does not need to read the project's files to start.
- `state`: the opaque bytes the plugin returned in its last handle for this target (empty on first
  use). The plugin keeps whatever it needs to find its cluster again here, not in files of its own.

### The cluster handle

`Ensure` returns:

| Field | Meaning |
|---|---|
| `kubeconfig` | A kubeconfig for the cluster. kind-compose writes it to the target's state directory, mode `0600`, and never merges it into the user's |
| `context` | The context in it to use |
| `created` | The cluster did not exist before this call |
| `owned` | The plugin may delete this cluster (`Delete` is meaningful) |
| `registry` | Where to push built images, if the cluster has a registry of its own (kind-aws's ECR stand-in) |
| `storage_class` | The default storage class for volumes, if the target sets none |
| `load_balancer_class` | The class a `LoadBalancer` Service needs for its address to reach this machine |
| `state` | Opaque bytes kind-compose stores and returns on every later call |

### Outputs

`Describe` returns named string values: `KIND_AWS_RDS_ORDERS_ENDPOINT=orders.shop.svc:5432`, for
example. kind-compose adds them to the environment compose interpolation reads, below the shell's
environment and `.env`, so a project's file can say `${KIND_AWS_RDS_ORDERS_ENDPOINT}` and a user can
still override it.

- Each output name must start with a prefix the plugin declares in `Info`, so two providers cannot
  collide and a typo is caught by name.
- Outputs are computed from the config alone, without the cluster, so `kind-compose config` and
  `--dry-run` resolve them. kind-aws's stand-in endpoints are in-cluster DNS names, which qualify.
- Phase 1 has values only. Credentials are an open question.

## Where it plugs in

A new `Provider` target in `internal/target` wraps the existing `Remote`:

| Target method | Provider does |
|---|---|
| `Describe` | `"<name> (provider kind-aws 0.5.2)"` |
| `Up` | `Ensure` (honoring `create:`); writes the handle; `Install` into the namespace; then `Remote` over the handle |
| `Connect` | Reads the stored handle and connects through it; `ErrNotRunning` when there is none or the cluster is gone |
| `Namespace`, `Platform`, `NamespaceHoldsVolumes` | `Remote`'s |
| `RenderOptions` | `Remote`'s, plus the handle's load balancer class and storage class |
| `LoadImages` | The plugin's `LoadImages` with `images.load`; otherwise `Remote`'s push to the handle's or the target's registry |
| `Publish`, `Bindings` | `Remote`'s: the project's `LoadBalancer` Service, given the handle's class |
| `Down` | `Remote`'s; then `Uninstall` with `-v`; then `Delete` with `-v` when the handle is owned and the target is not `shared` |

`down` without `-v` keeps the services `Install` made, as it keeps named volumes: they hold the
project's data. `down -v` removes both. A provider cluster is never stopped, only deleted: the
contract has no `Stop`, and kind-aws has nothing to stop that `Delete` does not also cover.

### vcluster

With `isolation: vcluster` on a shared provider target, `Ensure` runs against the provider's cluster,
the vcluster is installed into it as it is today into a shared kind cluster, and `Install` runs with
the vcluster's handle, so the project's services live in its own virtual cluster. This is what
kind-compose-provider does by hand today. `NewVCluster` takes any target whose handle is shared, not
only a shared kind cluster.

### --dry-run

`Up` with `DryRun` calls `Ensure` and `Install` with `dry_run`. When the cluster does not exist yet,
`Ensure` returns `not_running` after streaming what it would create, and `Up` returns
`ErrNotRunning`, as a kind target does for a cluster it would create.

## Ownership, shared clusters and teardown

### Cluster-wide components

kind-aws installs components every project on the cluster shares: CoreDNS's managed block, the Pod
Identity webhook and agent, the load balancer controller, metrics-server, storage classes. Today
nothing records which version installed them. Under this contract:

- Each cluster-wide component carries `kind-aws.blairham.github.io/version` (an annotation on its
  Deployment, DaemonSet or ConfigMap; a marker line in CoreDNS's block).
- `Ensure` reads it before changing anything:
  - a **different major** version is refused, naming both versions and the projects that use the
    cluster;
  - a **newer minor or patch** upgrades the component in place;
  - an **older** version uses the component as it is and changes nothing.
- Each per-namespace services instance records its version too, in its `kind-aws-services`
  ConfigMap, and the same rules hold for `Install` and `Uninstall`.

### Teardown uses the version that set up

kind-compose records, in the target's state directory (`$XDG_DATA_HOME/kind-compose/<project>/<target>/provider.json`),
the plugin's address, version and digest, the handle, and the plugin state. `down` runs **that
digest**, not whatever the lock names now, so a project set up by 0.5.2 is torn down by 0.5.2 after
the lock has moved to 0.6.0. If the host's plugin directory no longer has that digest, `down` fails
and names the version to fetch. `cache prune` keeps any digest a target's state still records.

## One binary, two roles

kind-aws's `main` checks for `KIND_COMPOSE_TARGET_PLUGIN` in its environment. With it, it serves the
contract and nothing else; without it, it is the CLI it is today. User commands that are not part of
the contract (`s3 sync`, `pod-identity create`, `trust`, `push`) are reached through the pinned
binary with `kind-compose plugin exec kind-aws -- s3 sync ...`, which runs the locked digest with the
target's kubeconfig and context in its environment.

## What changes elsewhere

These follow from the contract but are not part of it:

- **kind-aws** (blairham/kind-aws#87): serve the contract; record component versions; publish to
  GHCR as `kind-compose/provider/kind-aws` with `publish-plugin.yml`.
- **kind-compose** (#39): `requires.providers`, `kind-compose.lock` and the shared host commands
  through the plugin-registry `host` and `hostcmd` packages; the `Provider` target; `plugin exec`.
- **kind-compose-provider**: its `internal/kindaws` wrapper goes. It runs kind-compose with a
  provider target instead of driving kind-aws itself.
- **k3s-provider**: its one `kind-aws services install` call becomes a kind-compose `context:` target
  plus the provider's `Install`, or stays a direct call until that exists.

## Plan

1. `pkg/targetplugin`: the protobuf service, generated code, handshake, and a test harness that runs
   a fake provider in-process. In kind-compose.
2. The `Provider` target and its config, tested against the fake provider, `--dry-run` and
   `isolation: vcluster` included. In kind-compose, with #39's host commands.
3. kind-aws serves the contract and records component versions (kind-aws#87).
4. kind-aws is published as a plugin; an end-to-end test brings a project up on a kind-aws target
   from a lock, and tears it down after the lock has moved.

## Open questions

- **Credentials.** Outputs are values. A stand-in that needs a password (RDS without IAM auth) needs
  a way to hand a Secret reference to a service. Whether that is an output kind of its own, or kind-aws
  keeps relying on Pod Identity and IAM auth so that no project holds a static credential.
- **Homebrew for kind-aws.** The plugins dropped their formulas. kind-aws is also a CLI people run on
  its own, so its formula may stay; `plugin exec` covers only users who reach it through kind-compose.
- **Several provider targets in one project.** Nothing here forbids two targets naming different
  providers, but only one target is active per run. Whether a project can ever span two is out of
  scope.
