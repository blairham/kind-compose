# kind-compose

[![CI](https://github.com/blairham/kind-compose/actions/workflows/ci.yml/badge.svg)](https://github.com/blairham/kind-compose/actions/workflows/ci.yml)
[![CodeQL](https://github.com/blairham/kind-compose/actions/workflows/codeql.yml/badge.svg)](https://github.com/blairham/kind-compose/actions/workflows/codeql.yml)
[![OpenSSF Scorecard](https://api.securityscorecards.dev/projects/github.com/blairham/kind-compose/badge)](https://scorecard.dev/viewer/?uri=github.com/blairham/kind-compose)
[![Go Reference](https://pkg.go.dev/badge/github.com/blairham/kind-compose.svg)](https://pkg.go.dev/github.com/blairham/kind-compose)
[![Go version](https://img.shields.io/github/go-mod/go-version/blairham/kind-compose)](go.mod)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue.svg)](LICENSE)

**kind-compose** (alias `kcompose`) runs an unchanged `docker-compose.yml` on Kubernetes, with docker
compose's commands and flags. By default each project gets its own [kind](https://kind.sigs.k8s.io)
cluster, created on the first `up`; an optional `kind-compose.yml` can point it at a shared kind cluster
or any existing cluster through an explicit kube context. It is a CLI and a Go library: the CLI uses
only the public API, so a program that embeds the library can do anything the CLI does.

```sh
kind-compose up -d        # or: kcompose up -d
kind-compose ps
kind-compose logs -f web
kind-compose exec db psql -U postgres
kind-compose down
```

## Why

A compose file is the shortest description of a multi-service development environment, and most
projects already have one. Running it on Kubernetes usually means translating it once and keeping two
descriptions in step. kind-compose reads the compose file itself, with `compose-go`, the loader docker
compose uses, so interpolation, `.env`, profiles, `extends` and overrides behave identically, and the
file keeps working with `docker compose` too.

Where Kubernetes and docker disagree, kind-compose follows docker: one pod per replica with the
service's own restart policy, `IfNotPresent` pulls, a 10s stop grace period, and a healthcheck that
gates readiness rather than restarting the container. A compose field Kubernetes cannot honor is
reported as a warning, never dropped silently.

And it **never touches what it did not create**: it never writes `~/.kube/config` unless asked (`up
-export-kubeconfig`, `kind-compose kubeconfig -export`), never changes your current kube context, and
never modifies or deletes a cluster, namespace or object another tool made.

## What works

| | |
|---|---|
| Commands | docker compose's: `up`, `down`, `ps`, `logs`, `exec`, `run`, `build`, `config`, `start`, `stop`, `restart`, `kill`, `rm`, `pull`, `push`, `images`, `port`, `ls`, plus `convert`, `describe` and `kubeconfig` |
| Compose | builds, bind mounts, named volumes filled from the image as docker fills them, `configs:` and `secrets:`, healthchecks, `depends_on` conditions, published ports, placement constraints, GPUs |
| Targets | a kind cluster per project, a shared kind cluster (optionally a vcluster per project on it), or an existing cluster through a named kube context, with images pushed to a registry |
| Backends | clusters from the [cluster-providers](https://github.com/blairham/cluster-providers) runtime (kind, k3s, eks, existing, kind-aws, docker; k3s, eks, vcluster and kind-aws as signed plugins), with add-ons such as chaosmesh, chosen by a `backends.yaml` and overridden with `-set`; a backend whose `engine:` is a plugin (k8s-rigging, docker-compose) runs the project's `stack.yaml` with it |
| Extras | `manifests:` for objects compose cannot spell, `x-kind-compose:` per service, `--dry-run` judged by the cluster's own admission |
| Plugins | [stack fragments](https://github.com/blairham/stack-fragments) (`use:`), and provider plugins of the [plugin registry](https://github.com/blairham/plugin-registry), pinned in `kind-compose.lock`, each signature checked against its namespace's entry: `blairham` is built in, and [other namespaces](docs/reference/kind-compose-yml.md#trusted-namespaces) are trusted in your config or kind-compose.yml |
| Library | the `kindcompose` package, and an engine for [stack-spec](https://github.com/blairham/stack-spec) stacks |

## Quick start

```sh
brew install blairham/tap/kind-compose   # kind-compose, plus kcompose as a link to it
make install                             # from a checkout, into $(go env GOPATH)/bin
```

Or download a signed archive from the [releases](https://github.com/blairham/kind-compose/releases).
It needs docker (colima, Docker Desktop, ...) and nothing else: kind is used as a library.

Then, in a directory with a `docker-compose.yml`:

```sh
kind-compose up -d        # create the project's kind cluster, build, load and start
kind-compose ps           # the containers, their health and published ports
kind-compose down         # stop and remove the containers; named volumes are kept
kind-compose down -v      # remove the volumes too, which deletes the project's cluster
```

[Getting started](docs/getting-started.md) walks through it with a built service, a bind mount, a
named volume and a published port.

## How it runs

`up` loads the compose files (and `kind-compose.yml`, if there is one), picks the target, and then:

1. **renders** the project into Kubernetes objects, a pure step that `convert` prints without a
   cluster: one Pod per replica named `<service>-<n>`, a headless Service per service name so names
   resolve as on a compose network, ConfigMaps and Secrets;
2. **creates or reuses** the cluster: for the default target, a kind cluster named
   `kind-compose-<project>` whose node mounts the bind mounts' directories at the same paths;
3. **builds and loads** images, keyed on a record of what it loaded last, so an unchanged image is not
   loaded twice, and **fills** empty named volumes from the image;
4. **applies** the objects and starts the services in `depends_on` order, each once its dependencies
   meet their condition, recreating only the pods whose configuration changed;
5. **publishes** ports through a small proxy container on the `kind` network, so a port change never
   recreates the cluster and docker does the host binding.

The project's kubeconfig is written to its state directory (`kind-compose kubeconfig` prints the
path), not to `~/.kube/config`. The whole mapping is in [Compose on
Kubernetes](docs/reference/compose-mapping.md), and every package in
[Packages](docs/architecture/packages.md).

## Documentation

| | |
|---|---|
| [Getting started](docs/getting-started.md) | a compose project up on its own kind cluster, used, and torn down |
| [kind-compose.yml reference](docs/reference/kind-compose-yml.md) | targets, shared clusters, vclusters, `context:` targets, `manifests:`, backends, stack fragments and plugins |
| [Compose on Kubernetes](docs/reference/compose-mapping.md) | what each compose field becomes, restarts, and what is reported and ignored |
| [Go API](docs/reference/go-api.md) | running a project from Go, and the stack-spec engine |
| [CLI reference](docs/cli.md) | every command and option, generated from the commands' help |
| [Packages](docs/architecture/packages.md) | what each package does, and the rule the tests enforce |
| [Docs index](docs/README.md) | everything above, by kind |

### Known gaps

- On a kind target every service runs as bare pods: a pod deleted by anything but kind-compose (a
  chaos tool, `kubectl delete`) is not recreated until the next `up`, and there is nothing for
  `kubectl scale` or `kubectl rollout` to act on. Controllers are used only on `context:` targets.
- `isolation: vcluster` works only on a shared kind cluster (or a backend's kind or kind-aws cluster),
  not on a `context:` target. A kind-aws file that adopts a vcluster runs in it, but with the vcluster
  plugin's default port-forward exposure its API is reachable only while a command runs, so published
  ports are not served between commands.
- A `context:` target refuses bind mounts, and its port forwarding is TCP only.
- Some compose fields have no Kubernetes equivalent and are reported and ignored: `ulimits`,
  `devices`, `security_opt`, `volumes_from`, `stop_signal`, `mac_address`, `external_links`, fixed
  IP addresses, placement `!=` constraints and preferences, `max_replicas_per_node`, and
  `exec --user`.
- Target provider plugins were removed in 0.18: a `provider:` target other than kind-aws is refused.
- As a stack-spec engine it refuses a `kubernetes:` block, builds, host ports, bind mounts and
  secrets mounted as files.

## Tests

```sh
go test -race ./...
```

No docker or cluster needed: rendering is pure and the command tests stop short of one.
`architecture_test.go` fails when a `command/` or `cmd/` file imports `internal/`, and the command
tests fail when an option is missing from its help or `docs/cli.md` is stale (`make docs` regenerates
it). CI also runs stack-spec's engine conformance suite and `examples/basic` on a backend on real kind
clusters.

## Contributing

Contributions are welcome: read [CONTRIBUTING.md](CONTRIBUTING.md) first. Contributions require a
signed [CLA](CLA.md), and this project follows a [Code of Conduct](CODE_OF_CONDUCT.md).

## Security

Report vulnerabilities privately, never in a public issue: see [SECURITY.md](SECURITY.md), which
also says what kind-compose can touch on your machine. Releases are signed with cosign; see
[Verifying a release](SECURITY.md#verifying-a-release).

## License

[Apache License 2.0](LICENSE). See [NOTICE](NOTICE).
