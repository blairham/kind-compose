# kind-compose docs

## Using it

| Doc | What it covers |
|---|---|
| [getting-started.md](getting-started.md) | **Start here.** A compose project up on its own kind cluster, used, brought back with its data, and torn down |

## Reference

| Doc | What it covers |
|---|---|
| [reference/kind-compose-yml.md](reference/kind-compose-yml.md) | kind-compose.yml: targets, shared clusters, vclusters, `context:` targets, `manifests:`, backends, plugins and fragments |
| [reference/compose-mapping.md](reference/compose-mapping.md) | What each compose field becomes on Kubernetes, `x-kind-compose:`, restarts, and what is reported and ignored |
| [reference/go-api.md](reference/go-api.md) | Running a project from Go, and the stack-spec engine |
| [cli.md](cli.md) | Every command and option, generated from the commands' help by `make docs` |

## Design

| Doc | What it covers |
|---|---|
| [architecture/packages.md](architecture/packages.md) | What each package does, and the import rule the tests enforce |
| [design-fragments.md](design-fragments.md) | Fragments and the source plugin contract |

`architecture/` is cross-cutting "how it all fits"; per-subsystem design notes and decision records
go in `design/` and `rfcs/` as they are written. `design-fragments.md` predates that layout and stays
where the code and AGENTS.md link to it.
