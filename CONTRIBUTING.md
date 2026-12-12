# Contributing

Thank you for considering a contribution. Please read the two rules below before opening a pull
request -- both are non-negotiable.

## 1. Behave like docker compose, and never touch what kind-compose did not create

kind-compose's promise is that an unchanged compose file runs with docker compose's commands and
semantics. A change that makes a compose field mean something different from what docker compose
does with it needs a design discussion in an issue first; a field Kubernetes cannot honor is
reported as a warning, never dropped silently ([`AGENTS.md`](AGENTS.md) lists the design
decisions). And kind-compose must never modify `~/.kube/config`, change the current context, or
touch a cluster, container or volume it did not create. See [`SECURITY.md`](SECURITY.md).

## 2. The Contributor License Agreement

Contributions require a signed CLA; the text is in [`CLA.md`](CLA.md).

**Why.** The project may need to offer different licensing terms in future. That is only possible
if one party can license the whole work, and copyright in a contribution stays with its author
unless licensed onward.

The CLA does **not** take your copyright. You keep it; you grant a license broad enough to include
sublicensing, and you affirm the work is your own -- including that no employer holds rights to it.

## Practical

- Open an issue before a large change, so the design can be agreed first.
- Work on a branch and open a pull request against `main`. Pull requests are squash-merged, with
  the title as the commit subject.
- **The pull request title is a [Conventional Commit](https://www.conventionalcommits.org/en/v1.0.0/)**,
  and it is the changelog entry and the version bump: release-please reads the squash-merged
  subjects. The required **PR title** check fails one that is not.

  | Title | Bump | [`CHANGELOG.md`](CHANGELOG.md) |
  |---|---|---|
  | `feat!:` / `fix!:` (any type with `!`) | minor before 1.0, then major | ⚠ Breaking Changes |
  | `feat:` | minor | Added |
  | `fix:` (a compatible security fix too) | patch | Fixed |
  | `perf:` / `revert:` | patch | Performance / Reverted |
  | `docs:` `ci:` `build:` `refactor:` `test:` `chore:` `style:` | none | hidden |

  The text after the colon is the entry, so write it for someone upgrading.
- Commit messages explain the **why**, not a restatement of the diff.
- Commits must be signed.
- Every `.go` file carries the two-line SPDX header; the pre-commit hook fails without it.
- A new or changed command needs `make docs`: `docs/cli.md` is generated from the commands' help,
  and `TestCLIReferenceIsCurrent` fails while it is out of date.
- `pre-commit install` once per checkout. The hooks format, lint and scan for secrets on every
  commit; never bypass them with `--no-verify`.
- `go test -race ./...` must pass without docker or a cluster, and must never touch your real
  state folder, kubeconfig or clusters: point `KIND_COMPOSE_STATE_DIR` at `t.TempDir()`.
  **New functionality comes with tests in the same pull request.** A bug fix comes with the test
  that would have caught it. A new compose field is mapped in `internal/render`, with a test there.
  Anything that parses user input has a fuzz target.
- A change to how `up`, `down` or the kind target behave is also run against a real kind cluster
  with `examples/basic` (see `AGENTS.md`), and the pull request says what was checked.

## Releases

Releases are release-please's. Every merge to `main` updates one standing pull request,
`chore(main): release X.Y.Z`, with the next version and its `CHANGELOG.md` section. Merging it is
the release: it tags `vX.Y.Z`, and `release-please.yml` calls `release.yml`, which builds, signs and
attests the archives and updates the Homebrew formula. Never tag by hand. `Release-As: X.Y.Z` in a
PR body forces a version. A title that went wrong after the merge is fixed on the merged pull
request: add the messages it should have had between `BEGIN_COMMIT_OVERRIDE` and
`END_COMMIT_OVERRIDE` in its body, **separated by blank lines**. release-please starts at the first
`BEGIN_COMMIT_OVERRIDE` anywhere in the body, so never write that word elsewhere in a PR body.

Please also read the [Code of Conduct](CODE_OF_CONDUCT.md). Security issues go through
[SECURITY.md](SECURITY.md), never a public issue.
