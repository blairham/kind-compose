# kind-compose.yml

`kind-compose.yml` is optional. It names the compose files and the clusters the project can run on:

```yaml
compose: docker-compose.yml   # or a list, layered like repeated -f
targets:
  local:
    kind: {}                  # a kind cluster kind-compose creates and owns
```

Without it, kind-compose reads `compose.yaml` / `docker-compose.yml` and uses a local kind cluster.
kind-compose finds the first `kind-compose.yml` or `kind-compose.yaml` from the current directory
upward; `-config` names another. The file is decoded strictly: an unknown key is an error.

- [requires.kindCompose](#requireskindcompose)
- [Targets](#targets): [an owned kind cluster](#an-owned-kind-cluster),
  [a shared kind cluster](#a-shared-kind-cluster), [a vcluster per project](#a-vcluster-per-project),
  [an existing cluster](#an-existing-cluster-context-targets), [kind-aws](#kind-aws)
- [Extra Kubernetes objects](#extra-kubernetes-objects-manifests)
- [Backends](#backends)
- [Stack fragments](#stack-fragments-use), and [moving from fragments:](#moving-from-fragments-removed)
- [Plugins](#plugins), and [trusted namespaces](#trusted-namespaces)

## requires.kindCompose

When the machines and CI runners that deploy a project may have different kind-compose releases, the
file can name the releases it needs, as a version range:

```yaml
requires:
  kindCompose: ">= 0.15"
```

It is checked before anything else in the file, so an older release refuses with the installed and the
required versions rather than stumbling on a key it does not know. A development build (`dev`, or a
`make build` that is not exactly a tag) skips the check. Releases from before `requires.kindCompose`
existed cannot honor it: to them it is just an unknown key.

## Targets

`targets:` names where the project can run. `default:` picks one; otherwise the target named
`local`, else the only target. `-target` selects another, and is deprecated in favor of
[backends](#backends): every target runs as the backend it translates to, so nothing in
kind-compose.yml has to change.

### An owned kind cluster

`kind: {}` is a kind cluster the project owns, `kind-compose-<project>`. The first `up` creates it,
`down` leaves it running, and `down -v` deletes it. Its node mounts the bind mounts' directories at the
same paths; a bind outside them recreates the cluster, carrying the named volumes across. A cluster of
that name with no kind-compose state is refused, never deleted or recreated.

### A shared kind cluster

To run on a cluster you share with other projects and tools, such as `kind-k8s`, name it and mark it
shared. The first `up` creates it if it does not exist and mounts your home directory for bind mounts;
every later `up`, from any project, uses it as it is. `down` never stops or deletes a shared cluster.
Its context is added to your kubeconfig only when you ask, with `up -export-kubeconfig` or `kind-compose
kubeconfig -export` (never switching your current context); earlier releases' first `up` added it
unasked.

```yaml
targets:
  local:
    kind:
      name: k8s          # kind context kind-k8s
      shared: true
      # create: never    # fail instead of creating it (or: up -create-cluster=never)
      # isolation: vcluster
```

On a shared cluster each project gets its own namespace and its own port proxy. `down -v` removes only
the project's volumes, and `down --rmi` removes the project's images from the node by tag, so another
project's image of the same content stays.

### A vcluster per project

With `isolation: vcluster` a project on a shared cluster gets its own virtual cluster
([vcluster](https://www.vcluster.com), OSS, pinned) in its namespace instead: its own CRDs,
cluster-scoped objects and operators (two projects can each install Chaos Mesh), with network policy
keeping other projects' pods out of it. `up` installs it (about 45s the first time, and about 300 MiB
while it runs), and `kubectl`, `describe` and every command after that talk to the vcluster. Images,
named volumes, bind mounts and published ports work as on any shared cluster. `down` keeps the
vcluster; `down -v` removes it with the namespace. A pod the host cluster refuses (over the vcluster's
quota, or against a pod security level) is reported by `up --wait` with the host's reason.
`context:` targets cannot use it yet.

### An existing cluster: context targets

Any existing cluster (EKS, GKE, a colleague's kind) is a `context:` target. kind-compose uses the
context you name, never your current one, and never creates or deletes the cluster:

```yaml
default: local
targets:
  local:
    kind: {}
  dev:
    context: arn:aws:eks:us-east-1:123456789012:cluster/dev   # as `kubectl config get-contexts` shows it
    namespace: my-app                  # default: the project name
    registry: 123456789012.dkr.ecr.us-east-1.amazonaws.com    # where built images are pushed
    # volumeSize: 5Gi                  # named volumes become PVCs (default 1Gi)
    # storageClass: gp3
    # publish:                         # serve published ports from a cloud load balancer instead
    #   type: loadBalancer             # of forwarding them to this machine
    #   loadBalancerClass: service.k8s.aws/nlb
    #   annotations: {service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing}
```

`kind-compose -target dev up -d` builds images for the cluster's architecture, pushes them under a
content tag, and starts the project there; published ports are forwarded to this machine (TCP only)
until `down`. Bind mounts cannot reach a remote cluster, so they are refused. `down` keeps the
namespace that holds the volumes; `down -v` deletes them. For EKS, log in first (`aws sso login`),
and log docker in to ECR (`aws ecr get-login-password | docker login …`); ECR repositories must exist
before the first push. Without `kubeconfig:`, the target reads the KUBECONFIG file holding its
context.

With `publish: {type: loadBalancer}`, every service's published ports go through one Service of type
LoadBalancer (`publish.name`, default `<project>-published`) instead of the forwarder, and `ps` shows
its address. A host port range onto one container port, a container port published twice, and two
services on one port are refused.

`kind-compose -target dev --dry-run up -d` is the same run with nothing changed: it reports what would
be built, pushed, created, recreated, kept and removed, and sends every object and pod to the cluster as
a server-side dry run, so the cluster's validation, admission (Pod Security, policy webhooks) and RBAC
judge exactly what `up` would apply. Problems are collected and reported together, with exit status 1.
`down --dry-run` lists what `down` would stop and remove.

### kind-aws

A kind-aws target runs on the kind-aws provider, localcloud-io's plugin
`localcloud-io/cluster/provider/kind-aws` (from localcloud-aws). kind-compose resolves `provider:
kind-aws` to it, fetches and pins it on first use (or at `kind-compose init`), and trusts the
`localcloud-io` namespace by default (see [trusted namespaces](#trusted-namespaces)):

```yaml
targets:
  local:
    provider: kind-aws
    config: kind-aws.yml   # the provider's own file
    isolation: vcluster    # optional
```

A kind-aws target's cluster and the services beside the project come from its file; kind-compose
runs the project on that cluster as it would on a shared kind cluster or a `context:` target. When the
provider gives a kind cluster (kind-aws does), `registry`, `volumeSize`, `storageClass` and
`publish: {type: loadBalancer}` work as on a `context:` target: volumes become claims of that class,
ports are published through one LoadBalancer Service the cluster's controller serves, and built images
are pushed to `registry` (for kind-aws, its ECR stand-in at `localhost:<ecr.port>`) instead of loaded.
Without them it loads images, keeps volumes on its node and publishes through the port proxy. Under
`isolation: vcluster` they work the same way: the claims and the Service are the vcluster's, synced to
the host, where the provider's storage and load balancer controller serve them. `down` leaves the
cluster and services alone; `down -v` removes the project's data services and volumes, and never
deletes the cluster.

The file's data services (`rds`, `elasticache`, `msk`, `s3`) are installed into the project's
namespace by localcloud-io's eks add-on (`localcloud-io/cluster/addon/eks`, with `servicesOnly`),
after the project is up, and their `KIND_AWS_...` outputs reach the compose file. The add-on touches
only that namespace's services: the cluster's own add-ons are the provider's, and `down -v` leaves
them for the other projects on the cluster. kind-compose pins both plugins to the same localcloud-aws
release range (`>= 0.3.0, < 0.4.0`); `requires.providers` may name another.

The eks add-on installs only the data services, never anything cluster-wide. A data service that
serves TLS (RDS for PostgreSQL, IAM database authentication, ElastiCache transit encryption, an MSK
TLS listener) needs cert-manager on the cluster. The kind-aws provider installs it on every cluster it
makes from localcloud-aws 0.3.0 on. A cluster or vcluster a kind-aws file adopts, and a kind-aws cluster
made before that without an ALB, need it installed by you (or the cluster recreated). Without it `up`
refuses, naming what is missing, before the add-on changes anything.

A kind-aws file that adopts a cluster by its context runs on the existing provider with the file's
data services. One that adopts a vcluster runs the project and its data services in the project's
namespace inside that vcluster:

```yaml
# kind-aws.yml
context: vcluster-shop
vcluster:
  name: shop                    # the vcluster, adopted when kind-compose did not make it
  hostContext: kind-k8s         # its host, through the existing provider
  hostKubeconfig: host.kubeconfig   # optional: against this file's directory; default kubectl's files
  hostNamespace: team-shop      # where it runs on the host
```

kind-compose opens the vcluster plugin (`cluster/provider/vcluster`) on the host with `namespace:
<hostNamespace>`. `up` adopts the vcluster by its name, which relabels it as kind-compose's and
reinstalls it with the plugin's exposure, and creates it when it is missing. Every other command finds
it without changing it. The project runs there as on a `context:` target, through the vcluster's
session. `down -v` removes the project and its data services and never deletes the vcluster or its
host. The plugin's default exposure is a port-forward, which lives only while a command runs, so
published ports are not served between commands.

Other `provider:` targets are refused: target
provider plugins were removed in 0.18. A kind-aws target whose plugin set up what the project runs on
is refused until it is torn down with kind-compose 0.17 (`kind-compose down -v`).

## Extra Kubernetes objects: manifests

Some objects have no compose spelling: a Role and RoleBinding for a service account, an Ingress, a
NetworkPolicy. List them under `manifests:`, as files or directories relative to kind-compose.yml:

```yaml
manifests:
  - k8s/rbac.yaml     # YAML or JSON documents (a `kind: List` is expanded)
  - k8s/policies/     # every *.yaml, *.yml and *.json directly inside, by name
  - k8s/ingress/      # a directory with a kustomization.yaml is built, as `kubectl kustomize` does
```

`up` applies them into the project's namespace, with the project's labels, after the Services,
ConfigMaps and Secrets the pods rely on and before any pod, so a pod's `x-kind-compose.serviceAccount`
can name a ServiceAccount from them. An object dropped from the list is deleted by the next `up`, and
`down` deletes them all. `convert` prints them and `--dry-run` checks them with the API server. They
must belong in the namespace: a cluster-scoped object (ClusterRole, a CRD, a Namespace, ...), one in
another namespace, and one compose also renders are refused, and so is an object of that name that
already exists in the namespace without being this project's: kind-compose never takes over, or
deletes, what it did not create.

## Backends

A project can instead run on a cluster from [cluster-providers](https://github.com/blairham/cluster-providers)
(kind, k3s, eks, existing, kind-aws or docker), chosen by a `backends.yaml` beside kind-compose.yml,
by `kind-compose/backends.yaml` in your config directory, or by flags. The file is
[stack-spec](https://github.com/blairham/stack-spec)'s, shared with the other tools that read it:

```yaml
default: aws
backends:
  aws:
    cluster:
      provider: kind-aws
      options: {config: kind-aws.yml}
    vcluster: true                 # a vcluster per project, on a kind or kind-aws cluster
    engine: kind-compose
    engineOptions: {volumeSize: 5Gi}
    addons:
      - name: chaosmesh            # installed on the environment's cluster by up, removed by down -v
    blocks:
      kind-compose:
        cluster: shared            # the cluster's name; default kind-compose-<project>
        # create: never
        # namespace, registry, publish: as on a context: target
```

Clusters come from the cluster-providers runtime. kind, existing and docker are built in; **k3s,
eks, kind-aws and the vcluster layer are plugins** (`cluster/provider/k3s`, `/eks`, `/vcluster`, and
`localcloud-io/cluster/provider/kind-aws`), as are add-ons other than the built-in `prometheus` and
`standins` (`cluster/addon/chaosmesh`). kind-compose pins a default range for each of these, so a
project that never names them still resolves them: they are fetched, signature-checked and pinned in
`kind-compose.lock` on first use, like any plugin (see [Plugins](#plugins)). Only the plugins the
chosen backend needs are launched. **Run `kind-compose init` once before working offline**: it pins
and downloads every default plugin, and kind-aws's provider and eks add-on when the project names a
kind-aws cluster.

The vcluster layer is the vcluster plugin with its node-port exposure: kind-compose chooses the API
Service's node port, fronts it with its own proxy container and points the vcluster's kubeconfig at
it, so a backend's `vcluster:` options may set `namespace` (an exact host namespace),
`namespacePrefix`, `values` (merged over kind-compose's own) and `timeout`, but not `exposure`.

`-set path=value` (repeatable) and `KIND_COMPOSE_SET` (`;`-separated assignments) override the
resolved backend's options, the flag over the variable over the files: `cluster.<key>` is the
provider's options, `engine.<key>` the engine's, `vcluster.<key>` the vcluster layer's,
`addons.<name>.<key>` an enabled add-on's and `blocks.kind-compose.<key>` kind-compose's block. Values
are YAML (`-set cluster.nodeImage=kindest/node:v1.33.0`, `-set 'blocks.kind-compose.namespace=dev'`).
They never choose the provider, engine or vcluster, and apply to a kind-compose.yml target too.

With a backend flag (`-backend`, `-cluster`, `-vcluster`, `-no-vcluster`), or a `backends.yaml` and no
`-target`, the project runs on the backend; `-target` with a backend flag is an error. The provider
makes the cluster when it is missing. A kind or kind-aws cluster runs the project as a shared kind
cluster does (images loaded, volumes on the node, the port proxy); any other is reached through the
kubeconfig its provider gives, as a `context:` target is. A kind-aws file's data services are installed
into the project's namespace, and their `KIND_AWS_...` outputs reach the compose file. `down` never
stops or deletes the cluster; `down -v` removes the project's volumes, its add-ons and its data
services.

### Another engine: stack.yaml

A backend's `engine:` is `kind-compose` by default, which runs the compose project. Any other engine
is a plugin (`stack/engine/<name>`; `k8s-rigging` and `docker-compose` have default ranges, like the
providers above) and runs the project's [stack-spec](https://github.com/blairham/stack-spec)
`stack.yaml` beside `backends.yaml` instead of its compose files, on the backend's cluster (or the
vcluster layered on it):

```yaml
# backends.yaml
default: rig
backends:
  rig:
    cluster: {provider: kind}
    engine: k8s-rigging
  local:
    cluster: {provider: docker}    # the Docker daemon: no Kubernetes cluster at all
    engine: docker-compose
```

```yaml
# stack.yaml
apiVersion: v1alpha1
name: shop
services:
  web:
    image: nginx:alpine
    ports: [{container: 80}]
```

Only `up`, `down` and `ps` work with such a backend: `up` makes the cluster when it is missing (unless
`create: never`) and has the engine bring the whole stack up, then installs the backend's add-ons;
`ps` prints the engine's status of each service; `down` has the engine remove the stack, and
`down -v` also removes its volumes and add-ons, the vcluster kind-compose layered, and the cluster
itself only under a block with `own: true`. The environment is named for `-p`, else the stack's
`name:`. Every other command, and every compose option of those three that a stack engine cannot
honor (service names, `--build`, `--rmi`, `--format json`, ...), is refused naming the engine.

**Building images.** A stack service with `build:` is built by the engine when it supports builds
(k8s-rigging does; docker-compose builds with compose). k8s-rigging tags each image by its build
context's content, builds only a tag its registry lacks, and pushes it to the cluster's registry, so
`--build` is not needed: an unchanged context is never rebuilt. kind-compose gives the plugin the
stack's directory as `projectDir`, so build contexts are relative to `stack.yaml` wherever
kind-compose runs. A kind cluster gets a local registry with the kind provider's `registry: true`
option, chosen when the cluster is made (a cluster made without it is refused, not changed):

```yaml
# backends.yaml
backends:
  rig:
    cluster: {provider: kind, options: {registry: true}}
    engine: k8s-rigging
```

Any OCI registry works too, with docker's own credentials: `engineOptions: {registry: {push:
registry.example.com/team}}`, or `inClusterRegistry: true` to run one in the cluster.

kind-compose.yml targets run the same way: a `kind:` target on the kind provider, a `context:` target
on the existing provider, and a kind-aws target on the kind-aws provider. One behavior changed with
it: `down` no longer stops a project's own kind cluster. Its volumes survive as before, and `down -v`
still deletes it. A cluster an earlier release made is adopted on the next `up`.

## Stack fragments: use

`use:` and `registries:` are [stack-fragments](https://github.com/blairham/stack-fragments)' consumer
keys, with its meaning: reusable, versioned pieces of a stack, from git, an OCI registry or this
repository (`self`). kind-compose resolves them through stack-fragments' resolver plugin,
`blairham/stack/fragment-resolver/default`, which `init` pins in `kind-compose.lock` like any plugin
(`requires.fragmentResolver` narrows its range; the default is any 0.x release). The resolver pins
the fragments themselves in `stack-fragments.lock` beside kind-compose.yml, and every command that
loads the project resolves them, merges the overlays, maps the stack onto compose and loads it
ahead of the project's own compose files. A service both define is an error.

```yaml
registries:
  kind-fragments:
    template: oci://ghcr.io/blairham/fragments/{name}
    issuer: https://token.actions.githubusercontent.com
    identity: https://github.com/blairham/kind-fragments/.github/workflows/publish-stack-fragment.yml@refs/tags/stack/{name}/v{version}
use:
  - source: kind-fragments/kafka
    version: ^0.1
    with: {topics: [orders]}
```

Registry credentials come from `STACK_FRAGMENTS_REGISTRY_USERNAME` and
`STACK_FRAGMENTS_REGISTRY_PASSWORD`, or docker's `config.json`. What kind-compose cannot run is
refused, as for any stack: a host port, a bind mount, a secret as a file.

### Moving from fragments: (removed)

The earlier fragments, rendered by a source plugin, were removed. A kind-compose.yml that still has
`fragments:`, `presets:`, `patches:` or `requires.sources`, and a project with a
`kind-compose.local.yml`, is refused with an error naming the key or file; nothing is ignored. The
general options `-preset` and `-feature`, the fragment meaning of `-set` (it now overrides a
backend's options), the `FRAGMENT_<INSTANCE>_<OUTPUT>` variables and
`kind-compose fragments list|show|why|diff` went with them. To move a project:

- Replace each `fragments:` instance with a `use:` entry for the same fragment's stack fragment,
  moving its `with:` inputs onto the entry, and add a `registries:` entry for where it is published
  (above).
- Delete `requires.sources`, `presets:`, `patches:` and `kind-compose.local.yml`. A stack fragment
  takes its inputs from `with:` on its `use:` entry.
- Run `kind-compose init` to pin the resolver plugin, then any command to pin the fragments in
  `stack-fragments.lock`. Commit both locks.

Before (refused now):

```yaml
requires:
  sources:
    kind-compose/source/fragments: "~> 0.6"
fragments:
  kafka:
    from: kind-compose/fragment/kafka
    version: "~> 0.3"
    with: {partitions: 3}
```

After:

```yaml
registries:
  kind-fragments:
    template: oci://ghcr.io/blairham/fragments/{name}
use:
  - source: kind-fragments/kafka
    version: ^0.1
    with: {partitions: 3}
```

## Plugins

kind-compose is a host for plugins from the [plugin registry](https://github.com/blairham/plugin-registry):

- **Cluster providers, add-ons and stack engines** (`cluster/provider/<name>`,
  `cluster/addon/<name>`, `stack/engine/<name>`) are launched by the cluster-providers runtime for a
  backend that names one that is not built in. kind-compose requires k3s, eks, vcluster, chaosmesh,
  k8s-rigging and docker-compose by default, each with a pinned range; `requires.providers` (or a
  `backends.yaml`'s `plugins:`) may name any of these addresses to narrow or replace a range, and
  more.
- **kind-compose provider plugins** (`kind-compose/provider/<name>`) are run with
  `kind-compose plugin exec <name>`.
- **The stack fragment resolver** resolves `use:` (above). kind-compose requires it only when the
  file has `use:`.

`kind-compose init` resolves each plugin to the newest version the range allows, verifies its
signature, downloads it and pins it in `kind-compose.lock` beside `kind-compose.yml`. Commit the lock.
Then every run uses exactly the pinned build, and in CI (`CI` set) a provider the lock lacks is an
error, not a download. Downloads live in `~/.local/share/plugin-registry/plugins/`, the store every
plugin-registry tool shares (`$XDG_DATA_HOME` moves it), each at a path that names it, such as
`blairham/kind-compose-provider/kind-aws/0.18.0/kind-aws-provider`.

- `kind-compose update` moves pins to the newest versions their ranges allow.
- `kind-compose providers list|search|path|mirror` shows, finds, locates and mirrors them.
- `kind-compose plugin exec kind-aws -- s3 sync ...` runs a provider's own command line at its locked
  version.
- `kind-compose dev link <address> <path>` runs a local build instead; `cache prune` removes downloads
  no lock on this machine pins.

### Trusted namespaces

Every plugin address has a namespace: `cluster/addon/chaosmesh` is short for
`blairham/cluster/addon/chaosmesh`, read from `ghcr.io/blairham/cluster/addon/chaosmesh`. Another
namespace is written out: `localcloud-io/cluster/addon/localaws`. kind-compose checks each plugin's
keyless signature against its namespace's trust entry. It reads the namespace's plugin index (yanks,
deprecations, a second digest check) and verifies that index against the same entry. A plugin from a
namespace with no entry is refused before anything is fetched, and the error names the two places to
add one.

Two namespaces are trusted by default: `blairham` and `localcloud-io`. blairham's plugins must come
from a `blairham` repository's `publish-plugin.yml` at a tag, and its index from
`blairham/plugin-registry`'s `index.yml` on `main`. localcloud-io's entry is the one
[below](#localcloud-io). You can trust more namespaces, or replace either built-in entry, in two
places:

- **For every project**, in the `trust:` list of `kind-compose/config.yaml` in your config
  directory, beside your own `backends.yaml`: `~/.config/kind-compose/config.yaml` on Linux
  (`$XDG_CONFIG_HOME` moves it), `~/Library/Application Support/kind-compose/config.yaml` on macOS.
  `trust:` is the only key it has so far, and it is decoded strictly.
- **For one project**, in kind-compose.yml's `trust:`.

An entry replaces the entry for the same namespace from a lower layer: kind-compose.yml's beats the
user file's, which beats the built-in one. Every other namespace stays as it was. So a `blairham`
entry replaces blairham's built-in identity, and an entry for another namespace leaves both built-in
namespaces trusted. A namespace may appear only once in each list.

| Key | |
| --- | --- |
| `namespace` | The namespace, as it appears in addresses. Required. |
| `issuer` | The OIDC issuer of the signing certificates, for plugins and the index: `https://token.actions.githubusercontent.com` for GitHub Actions. Required. |
| `identity` | A regular expression the certificate identity of a plugin's signature must match. It ends at `@refs/tags/`, because the registry checks the tag itself. Required. |
| `fragmentIdentity` | Matched instead of `identity` for a fragment. Empty means `identity`. |
| `index` | The namespace's index, an OCI reference. The plugin registry reads it from `ghcr.io/<namespace>/registry-index:latest` and nowhere else, so that is the only value accepted (the registry and the tag may be left out). Empty means that. To read a namespace from another registry, mirror it with `mirrors:`, which moves its plugins and its index together. |
| `indexIdentity` | A regular expression the index signature's certificate identity must match. Empty means the plugin registry's default: `<namespace>/plugin-registry`'s `.github/workflows/index.yml` on `main`. |

#### localcloud-io

localcloud-io publishes the kind-aws provider and the eks add-on that
[kind-aws targets](#kind-aws) run through, so kind-compose trusts it by default. Its plugins are
published by each `localcloud-io` repository's `.github/workflows/publish-plugin.yml` at a tag,
signed keyless with GitHub's OIDC token. Its index, `ghcr.io/localcloud-io/registry-index:latest`,
is built by `localcloud-io/localcloud`'s `.github/workflows/index.yml` on `main`, not by a
plugin-registry repository, so the entry has `indexIdentity`. This is the built-in entry; an entry
of your own for `localcloud-io` replaces it:

```yaml
# built in; the same in ~/.config/kind-compose/config.yaml or kind-compose.yml replaces it
trust:
  - namespace: localcloud-io
    issuer: https://token.actions.githubusercontent.com
    identity: ^https://github\.com/localcloud-io/[^/]+/\.github/workflows/publish-plugin\.yml@refs/tags/
    index: ghcr.io/localcloud-io/registry-index:latest
    indexIdentity: ^https://github\.com/localcloud-io/localcloud/\.github/workflows/index\.yml@refs/heads/main$
```

`kind-compose providers search -namespace=localcloud-io <text>` reads and verifies that index.
A backend uses one of the namespace's add-ons by requiring it with its namespace and naming it under
`addons:`. The runtime asks for `cluster/addon/<name>`, and kind-compose finds it among the plugins
required from another namespace:

```yaml
# backends.yaml
plugins:
  localcloud-io/cluster/addon/localaws: ">= 0.1, < 0.2"
backends:
  local:
    cluster: {provider: kind}
    addons:
      - name: localaws
```

A backends file's `plugins:` holds version ranges only: stack-spec's schema has no room for a trust
entry, so trust goes in one of the two files above.
