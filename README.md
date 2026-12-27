# kind-compose

[![CI](https://github.com/blairham/kind-compose/actions/workflows/ci.yml/badge.svg)](https://github.com/blairham/kind-compose/actions/workflows/ci.yml)
[![Release](https://img.shields.io/github/v/release/blairham/kind-compose?sort=semver)](https://github.com/blairham/kind-compose/releases/latest)
[![CodeQL](https://github.com/blairham/kind-compose/actions/workflows/codeql.yml/badge.svg)](https://github.com/blairham/kind-compose/actions/workflows/codeql.yml)
[![OpenSSF Scorecard](https://api.scorecard.dev/projects/github.com/blairham/kind-compose/badge)](https://scorecard.dev/viewer/?uri=github.com/blairham/kind-compose)
[![Go version](https://img.shields.io/github/go-mod/go-version/blairham/kind-compose)](go.mod)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

Run an unchanged `docker-compose.yml` on Kubernetes, with docker compose's commands.

```sh
kind-compose up -d        # or: kcompose up -d
kind-compose ps
kind-compose logs -f web
kind-compose exec db psql -U postgres
kind-compose down
```

By default each project gets its own [kind](https://kind.sigs.k8s.io) cluster, created on the first
`up`. Your compose file keeps working with `docker compose` too.

## kind-compose.yml

Optional. It names the compose files and the clusters the project can run on:

```yaml
compose: docker-compose.yml   # or a list, layered like repeated -f
targets:
  local:
    kind: {}                  # a kind cluster kind-compose creates and owns
```

Without it, kind-compose reads `compose.yaml` / `docker-compose.yml` and uses a local kind cluster.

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

To run on a cluster you share with other projects and tools, such as `kind-k8s`, name it and mark it
shared. The first `up` creates it if it does not exist, adds its context to your kubeconfig (without
switching your current context), and mounts your home directory for bind mounts; every later `up`, from
any project, uses it as it is. `down` never stops or deletes a shared cluster.

```yaml
targets:
  local:
    kind:
      name: k8s          # kind context kind-k8s
      shared: true
      # create: never    # fail instead of creating it (or: up -create-cluster=never)
      # isolation: vcluster
```

On a shared cluster each project gets its own namespace. With `isolation: vcluster` it gets its own
virtual cluster ([vcluster](https://www.vcluster.com), OSS, pinned) in that namespace instead: its own
CRDs, cluster-scoped objects and operators (two projects can each install Chaos Mesh), with network
policy keeping other projects' pods out of it. `up` installs it (about 45s the first time, and about
300 MiB while it runs), and `kubectl`, `describe` and every command after that talk to the vcluster.
Images, named volumes, bind mounts and published ports work as on any shared cluster. `down` keeps the
vcluster; `down -v` removes it with the namespace. A pod the host cluster refuses (over the vcluster's
quota, or against a pod security level) is reported by `up --wait` with the host's reason.

Any existing cluster — EKS, GKE, a colleague's kind — is a `context:` target. kind-compose uses the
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

`kind-compose -target dev up -d` builds images for the cluster's architecture, pushes them, and starts
the project there; published ports are forwarded to this machine until `down`. Bind mounts cannot reach
a remote cluster, so they are refused. For EKS, log in first (`aws sso login`), and log docker in to ECR
(`aws ecr get-login-password | docker login …`); ECR repositories must exist before the first push.

`kind-compose -target dev --dry-run up -d` is the same run with nothing changed: it reports what would
be built, pushed, created, recreated, kept and removed, and sends every object and pod to the cluster as
a server-side dry run, so the cluster's validation, admission (Pod Security, policy webhooks) and RBAC
judge exactly what `up` would apply. Problems are collected and reported together, with exit status 1.
`down --dry-run` lists what `down` would stop and remove.

### Extra Kubernetes objects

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

### Plugins

kind-compose is a host for plugins from the [plugin registry](https://github.com/blairham/plugin-registry),
of two kinds:

- **Target providers** give a target its cluster and the services beside the project.
  [kind-aws](https://github.com/blairham/kind-aws) (`kind-compose/provider/kind-aws`) is one: a kind
  cluster with AWS stand-ins (RDS, ElastiCache, MSK, S3, ...). The contract is
  [docs/design-target-providers.md](docs/design-target-providers.md).

### Backends

A project can instead run on a cluster from [cluster-providers](https://github.com/blairham/cluster-providers)
(kind, k3s, kind-aws, eks, or an existing cluster), chosen by a `backends.yaml` beside kind-compose.yml, by
`kind-compose/backends.yaml` in your config directory, or by flags. The file is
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
    blocks:
      kind-compose:
        cluster: shared            # the cluster's name; default kind-compose-<project>
        # create: never
        # namespace, registry, publish: as on a context: target
```

With a backend flag (`--backend`, `--cluster`, `--vcluster`, `--no-vcluster`), or a `backends.yaml` and no
`--target`, the project runs on the backend; `--target` with a backend flag is an error. The provider
makes the cluster when it is missing. A kind or kind-aws cluster runs the project as a shared kind cluster
does (images loaded, volumes on the node, the port proxy); any other is reached through the kubeconfig its
provider gives, as a `context:` target is. A kind-aws file's data services are installed into the project's
namespace, and their `KIND_AWS_...` outputs reach the compose file as a provider target's do. `down` never
stops or deletes the cluster; `down -v` removes the project's volumes and its data services.

kind-compose.yml targets run the same way: each runs as the backend it translates to (a `kind:` target on the
kind provider, a `context:` target on the existing provider, a kind-aws provider target on the kind-aws
provider), so nothing in kind-compose.yml has to change. One behavior changed with it: `down` no longer stops
a project's own kind cluster. Its volumes survive as before, and `down -v` still deletes it. A cluster an
earlier release made is adopted on the next `up`. `-target` still works and prints a deprecation notice;
name the backend in `backends.yaml` and use `-backend` instead. Other provider plugins, and a kind-aws
target whose plugin set up what the project runs on, keep running through their plugin.
- **Source plugins** render reusable, versioned pieces of compose into the project, called fragments.
  [kind-fragments](https://github.com/blairham/kind-fragments) (`kind-compose/source/fragments`) is one,
  and publishes fragments for kafka, zookeeper, kafka-ui, postgres and postgres-exporter. The contract is
  [docs/design-fragments.md](docs/design-fragments.md).

A project names the ones it needs:

```yaml
requires:
  providers:
    kind-compose/provider/kind-aws: "~> 0.18"
targets:
  local:
    provider: kind-aws
    config: kind-aws.yml   # the provider's own file
    isolation: vcluster    # optional
```

A `provider:` target's cluster and the services beside the project come from the provider; kind-compose
runs the project on that cluster as it would on a shared kind cluster or a `context:` target. When the
provider gives a kind cluster (kind-aws does), `registry`, `volumeSize`, `storageClass` and
`publish: {type: loadBalancer}` work as on a `context:` target: volumes become claims of that class, ports
are published through one LoadBalancer Service the cluster's controller serves, and built images are pushed
to `registry` (for kind-aws, its ECR stand-in at `localhost:<ecr.port>`) instead of loaded. Without them it
loads images, keeps volumes on its node and publishes through the port proxy. Under `isolation: vcluster`
they work the same way: the claims and the Service are the vcluster's, synced to the host, where the
provider's storage and load balancer controller serve them. `down`
leaves the provider's cluster and services alone; `down -v` uninstalls the services and deletes the
cluster if the provider made it for this project, using the exact provider build that set it up. See
[docs/design-target-providers.md](docs/design-target-providers.md).

Fragments are named under `fragments:`, each from a source plugin the project requires:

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

Every command that loads the project renders them ahead of its own compose files; a fragment's outputs
reach those files as `${FRAGMENT_<INSTANCE>_<OUTPUT>}`. `--preset`, `--set` and `--feature` change the
inputs for one run, and `kind-compose fragments list|show|why|diff` shows what was rendered and why. A
fragment instance can also name a service the target provides instead (`target:`, `service:`), such as
kind-aws's MSK. See [docs/design-fragments.md](docs/design-fragments.md).

`kind-compose init` resolves each to the newest version the range allows, verifies its signature,
downloads it and pins it in `kind-compose.lock` beside `kind-compose.yml`. Commit the lock. Then every
run uses exactly the pinned build, and in CI (`CI` set) a provider the lock lacks is an error, not a
download. Downloads live in `~/.local/share/kind-compose/plugins/registry/` (`$XDG_DATA_HOME` moves
it), each at a path that names it, such as `blairham/provider/kind-aws/0.18.0/kind-aws-provider`.

- `kind-compose update` moves pins to the newest versions their ranges allow.
- `kind-compose providers list|search|path|mirror` shows, finds, locates and mirrors them.
- `kind-compose plugin exec kind-aws -- s3 sync ...` runs a provider's own command line at its locked
  version.
- `kind-compose dev link <address> <path>` runs a local build instead; `cache prune` removes downloads
  no lock on this machine pins.

## How compose maps onto Kubernetes

| compose | Kubernetes |
| --- | --- |
| a service's container | one Pod per replica, `<service>-<n>`, restart policy from `restart:` |
| `restart: always`/`unless-stopped` on a remote target | a StatefulSet running those same pods, so a lost node's pods come back |
| `deploy.mode: global` on a remote target | a DaemonSet (`OnDelete`), one pod per node; kind-compose shows them as `<service>-<n>`, numbered by node name (on a kind cluster, one node: one pod, and a warning) |
| service name on the network | a headless Service of that name (plus one per alias) |
| `ports:` | a NodePort Service, published on the host by a small proxy container |
| `build:` | `docker build`, then loaded into the kind node. `build.secrets` are passed as `--secret` from their top-level `secrets:` entry's `environment:` or `file:`; an undeclared secret or an unset variable is an error, not an empty mount |
| bind mounts | kind `extraMounts` at the same path, then `hostPath` |
| named volumes | directories on the kind node; kept by `down`, removed by `down -v` |
| `configs:` / `secrets:` | ConfigMaps / Secrets, mounted at compose's paths |
| `external: true` volumes, configs, secrets | the existing claim / ConfigMap / Secret of that name, never created or deleted |
| `deploy.placement.constraints` | a nodeSelector (`node.labels.<k> == <v>`, hostname, os/arch) |
| `gpus:` / GPU device reservations | the device plugin's resource (`nvidia.com/gpu`, `amd.com/gpu`) |
| `x-kind-compose: {serviceAccount, tolerations, secretEnv, readinessHTTP, readinessTCP}` | the pod's service account and tolerations; environment variables from a Secret's keys in the project's namespace (`secretEnv: {NAME: {secret: <name>, key: <key>}}`, or `{composeSecret: <key>}` for one of the project's own compose secrets, which kind-compose renders and puts in the pod's hash; a name also in `environment:` is an error); and an httpGet readiness probe (`readinessHTTP: {path: /ready, port: 8080, scheme: HTTP}`, scheme HTTP or HTTPS), for an image with no shell or HTTP client for a `healthcheck:` to run, which replaces the probe a healthcheck would give; or a tcpSocket one (`readinessTCP: {port: 5432}`), ready while the port accepts a connection (give one of the two). docker compose ignores it |
| `healthcheck:` | a readiness probe (also read from the image's `HEALTHCHECK`) |
| `depends_on:` conditions | `up` starts each service once its dependencies meet them |

### Restarts and lost pods

| `restart:` (or `deploy.restart_policy.condition`) | pod `restartPolicy` | a killed container |
| --- | --- | --- |
| unset or `"no"` (compose's default) | `Never` | stays dead |
| `on-failure[:N]` (`on-failure`) | `OnFailure` | restarts after a non-zero exit, which includes a SIGKILL |
| `always`, `unless-stopped` (`any`) | `Always` | restarts |

A container killed by a chaos tool, the OOM killer or a crash comes back only under `on-failure` or
`always`/`unless-stopped`. A service whose recovery you test needs one of those; the default leaves it down.

On a **kind** target every service runs as bare pods with no controller behind them. A pod deleted
by anything other than kind-compose (`kubectl delete`, a chaos tool, a lost node) is not recreated
until the next `kind-compose up`. There is nothing for `kubectl scale` or `kubectl rollout` to act
on, so tools that scale a workload or stop it gracefully through its controller need a remote
(`context:`) target, where `always`/`unless-stopped` services run under a StatefulSet.

`kind-compose convert` prints the objects without touching a cluster. Compose features with no
Kubernetes equivalent (`ulimits`, `devices`, ...) are reported as warnings, never silently dropped.

kind-compose never writes to `~/.kube/config` or changes your current context. Point kubectl at
the project's cluster with `export KUBECONFIG=$(kind-compose kubeconfig)`.

## Install

```sh
brew install blairham/tap/kind-compose   # kind-compose, plus kcompose as a link to it
make install                             # from a checkout, into $(go env GOPATH)/bin
```

Needs docker (colima, Docker Desktop, ...) and nothing else: kind is used as a library.

## Use it from Go

The engine behind the command line is the `github.com/blairham/kind-compose` package, and the
command line uses nothing else, so a program can run a project in process:

```go
p, err := kindcompose.Open(ctx, kindcompose.Options{ProjectDir: dir, Stderr: os.Stderr})
if err != nil {
	return err
}
if err := p.Up(ctx, kindcompose.UpOptions{Detach: true, Wait: true}); err != nil {
	return err
}
d, err := p.Describe(ctx) // the cluster, namespace and each service's pod selector
```

A program that runs projects on `context:` targets calls `kindcompose.ServeForwarder(os.Args[1:], os.Stderr)`
first in `main`: `up` starts the background port-forwarder by running the program again. The API is
pre-1.0 and may change between minor releases.

### As a stack-spec engine

kind-compose is also an engine for [stack-spec](https://github.com/blairham/stack-spec) stacks,
registered as `kind-compose`. It maps a stack's services onto compose (ports become `expose`,
readiness a healthcheck or a native probe, secrets a key of a Secret in the environment's namespace)
and runs them on the cluster a session opens, keeping nothing on this machine:

```go
reg := engine.NewRegistry()
if err := reg.Register(kindcompose.Driver()); err != nil {
	return err
}
eng, err := reg.Open(kindcompose.EngineName, &kindcompose.EngineOptions{VolumeSize: "2Gi"})
```

A stack's `compose:` block carries what the neutral model has no spelling for (`project`, and per
service `restart`, `user`, `workingDir`, `hostname`, `stopGracePeriod`, `labels`, `serviceAccount`).
A `kubernetes:` block is refused before anything runs, as are a build, a host port, a bind mount and a
secret mounted as a file: the engine's capabilities say it offers none of them. Services are reached
by name inside the cluster; `Endpoints` gives each port's `tcp://<service>.<namespace>.svc:<port>`.

See [docs/cli.md](docs/cli.md) for every command and option, [CONTRIBUTING.md](CONTRIBUTING.md)
before opening a pull request, and [SECURITY.md](SECURITY.md) for what kind-compose can touch and
how to verify a release.
