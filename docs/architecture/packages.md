# Packages

kind-compose is one module. The CLI is a thin layer over the public package at the module root, and
everything else is `internal/`.

## The rule the tests enforce

**The CLI uses only the public API** (the module root and `pkg/`). `architecture_test.go` fails on a
`command/` or `cmd/` file that imports `internal/`. A command that needs something the API lacks adds
it to the API, so a program embedding the library can do anything the CLI does.

The command tests also fail when an option is missing from its command's help, and when
[`docs/cli.md`](../cli.md), generated from that help by `make docs`, is stale.

## Public

| Package | What it does |
| --- | --- |
| `kindcompose` (module root) | The engine API: `Open` a project with `Options`, then `Up`, `Down`, `Describe`, ...; the plugin registry host; `ServeForwarder` |
| `kindcompose` (`stackengine.go`) | kind-compose as a stack-spec engine (`Driver`, `Entry`, `StackEngine`) |
| `cmd/kind-compose` | `main`, one line: `os.Exit(command.Run(os.Args[1:]))` |
| `command` | The CLI, laid out as HashiCorp Nomad's: one type and one file per command, with hand-written help |

## Internal

| Package | What it does |
| --- | --- |
| `internal/compose` | Loads compose files with `compose-go`, the loader docker compose uses |
| `internal/config` | kind-compose.yml: compose files, targets, `requires:`, `use:`, `manifests:`, and the refusal of the removed fragment keys |
| `internal/render` | A compose project to Kubernetes objects. Pure: everything target-specific comes in through `render.Options`, and it is tested without a cluster |
| `internal/engine` | The compose commands against a target: `up` (build, load, apply, converge in `depends_on` order), `down`, `ps`, `logs`, `exec`, `run`, ... |
| `internal/target` | Where a project runs: `Target` is the seam; `Kind` and `Remote` implement it, and `Backend` runs every target |
| `internal/clusters` | The cluster-providers runtime (kind, existing and docker built in; k3s, eks, vcluster, kind-aws (localcloud-io's, with its eks add-on for data services), add-ons and engines other than kind-compose's as plugins, with their default ranges), `backends.yaml` and `-set` |
| `internal/stackrun` | A project's `stack.yaml` run by a backend's engine plugin (k8s-rigging, docker-compose) when that engine is not kind-compose: `up`, `down` and `ps` |
| `internal/manifests` | Reads `manifests:` (files, directories, kustomizations) into the project's namespaced objects |
| `internal/plugins` | kind-compose as a plugin registry host: the lock, the shared plugin store, the registry's commands, the plugin source the runtime launches providers, add-ons and engines from, the trusted namespaces (built-in `blairham`, the user's config file, kind-compose.yml), and the stack fragment resolver |
| `internal/stackmap` | Maps a stack-spec stack onto a compose document |
| `internal/forward` | The background port-forwarder for `context:` targets |
| `internal/docker` | The docker CLI: builds, image lookup and export, the port proxy |
| `internal/output` | What commands print |
| `internal/interrupt` | Ends kind-compose on Ctrl-C or SIGTERM after stopping the plugin processes it started |

The design decisions behind these (one pod per replica, the port proxy, volumes on the node, never
touching what kind-compose did not create) are in [AGENTS.md](../../AGENTS.md#design-decisions-read-before-changing-behavior).
