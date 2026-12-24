# Design: target providers

**Status:** built (kind-compose 0.6.0, 2026-12-18). Steps 1 to 3 of the Plan are done: kind-compose
runs `provider:` targets through the contract below (`proto/kindcompose/target/v1`,
`internal/target/provider.go`), and kind-aws serves it (kind-aws 0.18.0 is the current release). Since
then the contract has gained the install namespace and vcluster (0.8.0), provided services for
fragments, and their secrets (#84, #92). Step 4 is in progress in those repos, and the *Open
questions* are still open.
**Depends on:** the plugin registry (`blairham/plugin-registry`, `docs/design.md`), which this answers
the open question *the kind-aws target contract* for. Fragments (`docs/design-fragments.md`) are the
other plugin kind kind-compose hosts.
**First provider:** kind-aws.

## Summary

A **target provider** is a plugin that gives a target its cluster, and the services that run in it
beside the project. kind-compose keeps doing everything it already does on that cluster: building and
loading images, volumes, published ports, `ps`, `logs`, `exec`.

```yaml
# kind-compose.yml
requires:
  providers:
    kind-compose/provider/kind-aws: "^0.9"
targets:
  local:
    provider: kind-aws
    config: kind-aws.yml         # the provider's own file; kind-compose never reads it
    isolation: vcluster          # optional, as for a shared kind cluster
  dev:
    provider: kind-aws
    config: kind-aws.dev.yml     # names an existing cluster's context: services only
    registry: registry.example.dev/team
```

The provider answers five calls: `Ensure` the cluster, `Install` the services into the project's
namespace, `Describe` them, `Uninstall` them and `Delete` the cluster. `Ensure` returns a **cluster
handle** that says what kind of cluster it is. kind-compose then drives that cluster with the target
code it already has.

## The provider does not implement `Target`

kind-compose's `Target` interface (`internal/target/target.go`) has eleven methods: images, platform,
volumes, published ports, bindings, render options. Its kind implementation holds most of
kind-compose's hard-won behavior: the port proxy, image records keyed on docker's image ID, node
mounts and readiness after a restart. A provider that had to implement `Target` would copy all of it,
and every provider would copy it differently.

A provider's cluster is never new in kind. It is either a kind cluster someone else created or an
existing cluster reached by context, and kind-compose already runs projects on both: the first as a
**shared kind cluster** (`create: never`), the second as a **`context:` target**. So the handle picks
one of those, and the provider adds only what they lack: creating the cluster, and the services.

| Handle | kind-compose drives it as | Images | Published ports | Binds |
|---|---|---|---|---|
| `kind` | a shared kind cluster named by the handle, never created, stopped or deleted by kind-compose | loaded onto the nodes, or pushed to the target's `registry:` | the project's port proxy, or `publish: loadBalancer` | only under the handle's `mounts` |
| `remote` | a `context:` target with the handle's kubeconfig and context | pushed to the target's `registry:` | the forwarder, or `publish: loadBalancer` | refused |

The target entry keeps kind-compose's own keys for its half (`registry`, `volumeSize`,
`storageClass`, `publish`, `isolation`). A `remote` handle uses them as a `context:` target does. A `kind`
handle honors them too (#109), so a provider's kind cluster runs the project as the cluster it imitates
would (kind-aws: gp3 storage classes, an NLB-style load balancer controller, an ECR stand-in):

- `storageClass` or `volumeSize` makes named volumes claims of that class and size (default `1Gi`)
  instead of node directories, filled by the pods themselves (`fillClaims`), as on a `context:` target;
  `down` keeps the namespace that holds them and `down -v` deletes them.
- `publish: {type: loadBalancer}` renders the one LoadBalancer Service instead of the port proxy (an
  earlier up's proxy is removed), and `ps` shows the address the cluster's controller gives it.
- `registry` pushes built images there under the content tag (`<registry>/<name>:kc-<image id>`) instead
  of loading them, and the pods pull that reference. Docker pushes from this machine and the nodes pull
  from inside the cluster, so the name must reach the same registry from both. The handle's
  `registry_push` (#121) lets the two differ: it maps a registry host the nodes pull from to the address
  docker pushes it at from this machine. When the host of a built image's reference is one of its keys
  (compared without case), docker pushes to the mapped address under the same repository and tag, and
  the pods keep the original name, which the provider makes the nodes resolve to the same registry. So
  for kind-aws, `registry:` can keep the project's EKS value (`<account>.dkr.ecr.<region>.amazonaws.com/team`):
  kind-aws maps each `ecr.registries` name to its stand-in at `127.0.0.1:<ecr.port>`, and its nodes
  already mirror those names to the stand-in with no fallthrough to AWS. A host with no entry is pushed
  to as named, as before, so without a mapping an ECR name would push to real ECR. Images that are not
  built are still loaded.

Under `isolation: vcluster` a `kind` handle honors them as well (#120). The claims and the
LoadBalancer Service are created in the vcluster and synced to its host namespace under other names
(`pkg/vcluster.HostName`), where the host's provisioner binds the claims and its controller gives the
Service an address; the vcluster copies both back. So `ps` reads the address from the vcluster's own
Service, and the vcluster's resource quota allows one LoadBalancer Service when `publish` asks for it
(it allows none otherwise). The pods are synced unchanged, so they pull the content-tagged reference
from the host node's mirror. `down -v` deletes the claims in the vcluster, then uninstalls it and deletes its host namespace, so
no synced copy is left.
`isolation: vcluster` works with a `kind` handle only, because
kind-compose does not yet support it on a `context:` target. `kind:` or `context:` beside `provider:` is an error: the
provider decides the cluster.

## The plugin

hashicorp/go-plugin over gRPC, like chaos-lab's plugins.

- **Handshake:** protocol version `1`, cookie `KIND_COMPOSE_PLUGIN` = a fixed value in kind-compose's
  plugin package, dispense key `target`.
- **Artifact:** `kind-compose/provider/<name>` in the registry, whose config is
  `{"host": "kind-compose", "kind": "provider", ...}`.
- **Proto:** `proto/kindcompose/target/v1/target.proto` in this repository, under the registry
  design's `buf breaking` check.

```proto
service TargetProvider {
  rpc Configure(ConfigureRequest) returns (ConfigureResponse);
  rpc Ensure(EnsureRequest)       returns (stream Event);   // ends with an EnsureResult
  rpc Install(InstallRequest)     returns (stream Event);
  rpc Describe(DescribeRequest)   returns (DescribeResponse);
  rpc Uninstall(UninstallRequest) returns (stream Event);
  rpc Delete(DeleteRequest)       returns (stream Event);
}

message Event {
  oneof event {
    Progress progress = 1;   // one line for the user, e.g. "RDS orders  Ready"
    EnsureResult result = 2; // Ensure's last event; nothing else sends one
  }
}
```

Every request carries:

| Field | Is |
|---|---|
| `project` | the project's name |
| `target` | the target's name in `kind-compose.yml` (`local`) |
| `config` | the absolute path of the provider's file. kind-compose never parses it |
| `state_dir` | a directory kind-compose gives this project and target, which the provider may write |
| `dry_run` | report what would be done; change nothing |
| `namespace` | where `Install` puts the services: the target's `namespace:`, else the project's DNS name. Known before `Configure`, so an output may depend on it; `Install`'s `into.namespace` is the same value |

Errors are gRPC statuses whose messages are written for the user. `NotFound` from `Ensure` means
"there is no cluster and I was told not to create one", which kind-compose treats as its own
`ErrNotRunning`. `FailedPrecondition` is a refusal (a different major version on a shared cluster, a
`Delete` while another project uses the cluster), and kind-compose prints it as it is.

## The calls

### Configure

Validates the provider's file, with no cluster, and reports what the provider supports:

```proto
message ConfigureResponse {
  repeated string handles = 1;    // "kind", "remote": which handles this file can produce
  bool vcluster_install = 2;      // can Install into a vcluster
  repeated string warnings = 3;
  string output_prefix = 4;       // e.g. "KIND_AWS_"; every output name starts with it
  map<string, string> outputs = 5;
  map<string, ProvidedService> provided = 6; // services fragments may use (below)
}
```

`kind-compose config`, `--dry-run` and every `up` call it first. A target whose combination the
provider cannot do (`isolation: vcluster` without `vcluster_install`, say) is refused here, before
anything is created.

#### Outputs

The values a project's compose files may interpolate: endpoints, ports, bucket names.

```yaml
# docker-compose.yml
services:
  api:
    environment:
      DATABASE_HOST: ${KIND_AWS_RDS_ORDERS_ENDPOINT}
      KAFKA_BOOTSTRAP: ${KIND_AWS_MSK_EVENTS_BOOTSTRAP}
```

- **They come from `Configure`, not `Describe`**, so they are computed from the provider's file
  alone. `kind-compose config` and `--dry-run` resolve them with no cluster, and a project's model
  never depends on what a cluster happened to report. A provider that can only learn a value from a
  running cluster does not offer it as an output; that value belongs in `Describe`.
- **Lowest precedence.** kind-compose adds outputs to the environment compose interpolation reads,
  below `.env` and the shell. A user can always override one, as with any compose variable.
- **One prefix per provider.** `output_prefix` is uppercase and ends in `_`. An output name outside it
  is a provider error. A `${...}` that starts with the prefix but names no output is an error too,
  naming the closest output, so a typo fails at `config` instead of as an empty string at run time.
  Compose itself would substitute an empty string.
- **Checked against `Describe` after `Install`.** An output whose value is host-shaped (a host with a
  dot, `host:port`, or a comma list of them) must name a host that `Describe` reports for an endpoint,
  with that port when one is given, or the name of a service it reports (a bucket). A contradiction
  fails `up`. Other values (a bare port, a plain name) are not checked, and neither is a provider
  that does not implement `Describe`.
- **Values, never credentials.** A password is never an output, for the same reason it is never in
  `Describe`: compose prints the interpolated model (`kind-compose config`). Credentials stay
  `SecretRef`s (see *Open questions*).
- **Checked against reality.** After `Install`, kind-compose compares each output with what `Describe`
  reports for the same endpoint. A difference is a provider bug, and `up` reports it as an error
  rather than running services against the wrong address.

#### Provided services

The services the provider's file declares that a project's fragments may use in place of a fragment
(`docs/design-fragments.md`, *Instances a target provides*), by a name the provider chooses:

```proto
message ProvidedService {
  map<string, Capability> capabilities = 1; // "postgres" → the outputs and secrets it guarantees
  map<string, string> outputs = 2;          // "host" → "orders.abc123.us-east-1.rds.amazonaws.com"
  map<string, SecretRef> secrets = 3;       // "password" → {namespace, name: orders, keys: [POSTGRES_PASSWORD]}
}

message Capability {
  repeated string outputs = 1;
  repeated string secrets = 2;
}
```

Like outputs, they come from the file alone, so they are known with no cluster. Output names here
are a fragment's (`bootstrap`), not the prefixed compose names. **Credentials are secrets, never
outputs** (#92): each is a `SecretRef` to exactly one key of a Secret in the project's namespace
(the one the request's `Common.namespace` names; an empty namespace means that one), which
`Install` makes. The value never leaves the cluster. A fragment reads it through
`x-kind-compose.secretEnv`, so the rendered model, which `config` prints, holds only the
reference. kind-compose asks for them only when a project names one, and refuses a guarantee that
names an output or secret the service does not have, and a secret that is not one key in the
project's namespace.

### Ensure

Creates the cluster when it is missing, or adopts the existing one, idempotently, and returns its
handle:

```proto
message EnsureRequest {
  Common common = 1;
  Create create = 2;              // IF_MISSING (default) or NEVER, from up -create-cluster
}

message EnsureResult {
  Cluster cluster = 1;
}

message Cluster {
  string id = 1;                  // stable while the cluster exists; recorded in state
  string kubeconfig = 2;          // a file the provider owns, never the user's
  string context = 3;
  Ownership ownership = 4;        // OWNED or SHARED
  oneof handle {
    KindHandle kind = 5;
    RemoteHandle remote = 6;
  }
}

message KindHandle {
  string name = 1;                // the kind cluster's name
  repeated string mounts = 2;     // host paths mounted on every node at the same path
  map<string, string> registry_push = 3; // registry host the nodes pull → address docker pushes it at (#121)
}

message RemoteHandle {}
```

- `Ensure` also installs or upgrades the cluster's **cluster-wide** components. For kind-aws those are
  Pod Identity, the ECR, ALB and ACM stand-ins, and the load balancer controller: what
  `kind-aws create` does today.
- **Ownership** is the provider's to decide and report. `OWNED` means the provider made the cluster for
  projects and wants this project's `down -v` to call `Delete`, where the provider decides whether the
  cluster goes; `SHARED` means `down -v` never calls `Delete`. For kind-aws: every project on a
  cluster it made (or took over, kind-aws#127) for projects is `OWNED`, and its `Delete` deletes the
  cluster only for the last project out (kind-aws#123). A cluster `kind-aws create` made is `SHARED`.
- An adopted cluster (the provider's file names a context) is always `SHARED` and its handle is
  `remote`.

### Install

Installs the services the provider's file declares into one namespace, and waits until they are
ready:

```proto
message InstallRequest {
  Common common = 1;
  Cluster cluster = 2;            // the handle Ensure returned
  Kube into = 3;                  // kubeconfig, context, namespace to install into
  VCluster vcluster = 4;          // under isolation: vcluster: its host and name
}

message VCluster {
  Kube host = 1;                  // the host cluster, and the namespace the vcluster runs in
  string name = 2;                // the vcluster's name
}
```

`into` is usually the handle's own cluster and the project's namespace. Under `isolation: vcluster` it
is the vcluster's kubeconfig and context, so the services and their DNS names stay inside the
vcluster, never on the host. That is the decision chaos-lab's local mode is built on.

Under `isolation: vcluster`, `vcluster` (on `Install`, `Describe` and `Uninstall`) says where the
vcluster runs. kind-compose's vclusters sync ServiceAccounts to the host, so a pod in one runs as
its ServiceAccount's host copy, `pkg/vcluster.HostName(<sa>, into.namespace, vcluster.name)` in
`vcluster.host.namespace`. A provider grants Pod Identity to that one, on the host, as an EKS
association names a host ServiceAccount, and `Uninstall` removes it. The host's webhook and agent
need to know nothing about vclusters. The project's namespace in a vcluster is always its DNS name,
so `namespace:` does not move it, and `Common.namespace` says so.

For kind-aws, `Install` is `kind-aws services install` with the project's namespace, plus the
project's own Pod Identity associations (`podIdentity:` in the file). It is idempotent, and safe to
run while another project installs into another namespace of the same cluster: cluster-wide changes
go through a Lease, as associations already do.

### Describe

Reports what `Install` made, for `kind-compose describe` and anything that reads it (chaos-lab's
kind-compose-provider does):

```proto
message DescribeResponse {
  repeated Service services = 1;
  repeated Association associations = 2;
  SecretRef ca = 3;               // the CA the services' certificates chain to, if any
  map<string, string> attributes = 4;
}

message Service {
  string type = 1;                // "rds", "elasticache", "msk", "s3"
  string name = 2;                // the name in the provider's file
  bool ready = 3;
  repeated Endpoint endpoints = 4;
  repeated SecretRef credentials = 5;
}

message Endpoint {
  string role = 1;                // "primary", "reader", "broker", "bootstrap", ...
  string host = 2;                // the AWS name, e.g. orders.abc123.us-east-1.rds.amazonaws.com
  uint32 port = 3;
  bool tls = 4;
}

message SecretRef { string namespace = 1; string name = 2; repeated string keys = 3; }
```

**Credentials are references, never values.** `describe` output is printed, logged and kept in run
records; a password in it would leak everywhere that output goes.

`kind-compose describe` adds the result as a `provider` object under the target. Its existing fields
do not change.

### Uninstall

Removes what `Install` made in one namespace: the services, their data, their DNS names and the
project's associations. It is idempotent: a namespace with nothing installed is success.

### Delete

Takes the project off the cluster, and deletes the cluster when the provider decides it should go. On
a cluster several projects use, the provider may leave it running and succeed (kind-aws does, until
the last project leaves), or refuse with `FailedPrecondition`, naming who else uses it. The provider
re-checks ownership itself rather than trusting the handle kind-compose recorded, because another
project may have joined or left since.

## Commands

| Command | Calls |
|---|---|
| `up` | `Configure`, `Ensure`; kind-compose connects as the handle says (and creates the vcluster under `isolation: vcluster`); `Install`; then the project as today. Services are installed before the project, so their names resolve when it starts |
| `down` | Nothing on the provider. The project's objects go as today; the cluster and its services stay |
| `down -v` | The project's objects and volumes; `Uninstall`; then `Delete` if the cluster is `OWNED` |
| `describe` | `Describe` |
| `config` | `Configure`; the printed model has the outputs interpolated |
| `--dry-run` | `dry_run` on every call. With no cluster, `Ensure` returns `NotFound` and the plan is rendered only, as for a kind cluster that does not exist yet |
| `ps`, `logs`, `exec`, `run`, ... | Nothing: they read the recorded handle and connect |

`down` leaves even an `OWNED` cluster running. A kind cluster that kind-compose owns is stopped by
`down`, but a provider's cluster carries services that are slow to bring back, and the provider has no
`Stop` call yet (see *Open questions*).

## State and teardown

kind-compose records in the project's state dir, per target:

- the provider's address and the **digest** it ran (the registry design's *Teardown uses the version
  that set up*);
- the last `Cluster` handle `Ensure` returned, and the `into` it installed into.

Every command after `up` reads the recorded handle; only `up` calls `Ensure`. `down -v` therefore never
creates a cluster in order to delete it, and it runs the recorded digest, not whatever the lock says
now.

That only works while the binary is still on the machine. `kind-compose cache prune` keeps every digest
that a target's recorded state names, beside what the locks pin, so pruning after `update` never strands
a standing environment. A digest that is gone anyway (a new machine, a hand-deleted directory) makes
`down -v` fail and name the version to pin, as the registry design says.

The provider records its own state **in the cluster**, so a second machine or a lost state dir still
sees it. For kind-aws that is the `kind-aws-services` ConfigMap each instance already has, plus:

- the project and kind-compose target that installed each instance, which ownership is decided from;
- the kind-aws version that owns each cluster-wide component. A **different major** version is
  refused, naming both versions and the project holding the other. A **newer minor or patch** upgrades
  the component in place, and an **older** one uses it as it is (the registry design's *Shared
  clusters*).

## kind-aws as the first provider

What kind-aws needed, done in blairham/kind-aws#87 (closed 2026-12-18):

- **Serve the contract** from the same binary, when go-plugin's cookie is in its environment. The CLI
  is unchanged otherwise, and `kind-compose plugin exec kind-aws -- s3 sync ...` reaches it at the
  locked version.
- **Adopt a context:** a `context:` (and `kubeconfig:`) in `kind-aws.yml` means a services-only file,
  as `kind-aws services install -context` is today. `Ensure` returns a `remote` handle and creates
  nothing.
- **Mount the home directory** on clusters it creates **through `Ensure`**, and report it in `mounts`,
  so a project's binds work as on a shared kind cluster. Today kind-aws mounts nothing, so every bind
  would be refused. A cluster made by `kind-aws create` keeps mounting nothing: someone running the CLI
  by hand has not asked for their home directory to be visible to every pod on the node.
- **Record the in-cluster state** above.
- **Declare outputs** under `KIND_AWS_`: `RDS_<ID>_ENDPOINT` and `_PORT`,
  `ELASTICACHE_<ID>_PRIMARY_ENDPOINT` and `_READER_ENDPOINT`, `MSK_<NAME>_BOOTSTRAP`,
  `S3_ENDPOINT` and `S3_<BUCKET>_NAME`. `<ID>` is the resource's identifier, uppercased, with `-`
  turned into `_`. All of them qualify because kind-aws's file states the endpoint names, and kind-aws
  never derives AWS's generated parts.

What goes away (step 4 of the Plan, not finished: both repos still have an `internal/kindaws`):
kind-compose-provider's `internal/kindaws`, which runs the kind-aws CLI itself. A
scenario that wants AWS stand-ins names a kind-aws target in its `kind-compose.yml`. k3s-provider
reaches kind-aws the same way, through a target whose `kind-aws.yml` adopts its k3s cluster's context.

## Testing

- **The contract, without a cluster:** a fake provider in kind-compose's tests that records calls, so
  each command's sequence above is a table test, including `down -v` on `OWNED` and `SHARED` handles
  and a recorded digest that differs from the lock. Outputs too: `config` resolves them with no cluster,
  `.env` and the shell override them, a misspelled prefixed name fails, and an output that `Describe`
  contradicts fails `up`.
- **kind-aws's side:** its existing real-cluster checks, run through the plugin instead of the CLI.
  Also two projects on one cluster, where the first project's `down -v` uninstalls its own instance,
  leaves the other's and the cluster, and the second one's `down -v` deletes the cluster.
- **End to end:** `examples/` gains a kind-aws project, run with `KIND_COMPOSE_STATE_DIR` in scratch
  space and a scratch cluster name, never a shared cluster someone uses. Not done yet: `examples/` has
  only `basic`. Real kind-aws projects have been checked by hand, as each change's PR records.

## Plan

1. Done: the proto, the handshake, `Configure` and the fake provider; the `provider:` and `config:`
   target keys (kind-compose#39).
2. Done (0.6.0): handles to the existing kind and remote targets, recorded state, and the command
   sequences.
3. Done: kind-aws serves the contract (kind-aws#87).
4. In progress: kind-compose-provider and k3s-provider move to a kind-aws target (the registry
   design's step 6). kind-compose-provider#55 installs a run's services through one.

## Open questions

- **`Stop`.** Whether an `OWNED` cluster should stop on `down`, as an owned kind cluster does, and what
  the services need in order to come back.
- **Credentials in compose.** Outputs carry no secrets. A provided service's secrets reach a fragment
  through `x-kind-compose.secretEnv` (#92). Whether a provider's `SecretRef`s should also become compose
  `secrets:` with `external: true`, which kind-compose already mounts whole, is open.
- **More than one provider per target.** One for now. A second would need an order between their
  `Install`s and a rule for who owns the cluster.
- **Other local clusters** (k3d, minikube) as a third handle kind.
