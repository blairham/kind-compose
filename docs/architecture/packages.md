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
| `kindcompose` (module root) | The engine API: `Open` a project with `Options`, then `Up`, `Down`, `Describe`, ...; fragments; the plugin registry host; `ServeForwarder` |
| `kindcompose` (`stackengine.go`) | kind-compose as a stack-spec engine (`Driver`, `Entry`, `StackEngine`) |
| `cmd/kind-compose` | `main`, one line: `os.Exit(command.Run(os.Args[1:]))` |
| `command` | The CLI, laid out as HashiCorp Nomad's: one type and one file per command, with hand-written help |
| `pkg/plugin` | What a source plugin imports: its protocol family, `ServeSource` for the plugin's side, `OpenSource` for kind-compose's, and the gRPC stubs in `sourcev1` |

## Internal

| Package | What it does |
| --- | --- |
| `internal/compose` | Loads compose files with `compose-go`, the loader docker compose uses |
| `internal/config` | kind-compose.yml: compose files, targets, `requires:`, fragments, `manifests:` |
| `internal/render` | A compose project to Kubernetes objects. Pure: everything target-specific comes in through `render.Options`, and it is tested without a cluster |
| `internal/engine` | The compose commands against a target: `up` (build, load, apply, converge in `depends_on` order), `down`, `ps`, `logs`, `exec`, `run`, ... |
| `internal/target` | Where a project runs: `Target` is the seam; `Kind` and `Remote` implement it, and `Backend` runs every target |
| `internal/clusters` | The cluster providers (kind, existing, k3s, eks, kind-aws) and `backends.yaml` |
| `internal/manifests` | Reads `manifests:` (files, directories, kustomizations) into the project's namespaced objects |
| `internal/plugins` | kind-compose as a plugin registry host: the lock, the shared plugin store, the registry's commands |
| `internal/fragments` | kind-compose's side of the source contract: requests, the render cache, the placement check |
| `internal/stackmap` | Maps a stack-spec stack onto a compose document |
| `internal/forward` | The background port-forwarder for `context:` targets |
| `internal/docker` | The docker CLI: builds, image lookup and export, the port proxy |
| `internal/output` | What commands print |
| `internal/interrupt` | Ends kind-compose on Ctrl-C or SIGTERM after stopping the plugin processes it started |

The design decisions behind these (one pod per replica, the port proxy, volumes on the node, never
touching what kind-compose did not create) are in [AGENTS.md](../../AGENTS.md#design-decisions-read-before-changing-behavior),
and the source plugin contract in [design-fragments.md](../design-fragments.md).
