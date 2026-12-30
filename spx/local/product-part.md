---
visibility: public
---

## This repository

This checkout is `silvarbor/portree`, Product `portree`: a CLI that runs development servers per Git worktree and routes them through a subdomain proxy. It is a public fork of `fairy-pitta/portree`; the Go module keeps that path.

### Boundaries

- Pass `-R silvarbor/portree` on every `gh` command that writes: `gh` can default to the upstream parent.
- Publish nothing, create no tag, and start no release without the Operator.
- `spx/portree.product.md` is the tree root. Its Nodes use `.enabler` directories.

### Code

- `cmd/root.go` finds the repository root and loads the configuration. Annotate a subcommand with `skipRepoDetection: "true"` to bypass that.
- Return a non-nil error from `RunE` on every failure. `SilenceErrors` is set, and `main.go` exits 1 only on an error.
- `internal/port` assigns ports, `internal/state` locks and stores `.portree/state.json`, `internal/process` runs services, `internal/proxy` routes, and `internal/tui` draws the dashboard.

### Tests

- Name spec tests `{subject}_{evidence}_l{1,2,3}_test.go` and link each from its assertion.
- Tests in `cmd/cmd_test.go` share Cobra globals and the working directory: call `resetRootCmd()` first, and never `t.Parallel()` with `setupGitRepo` or `setupTestRepo`.
- L2 tests build the binary in `TestMain`, after walking up to `go.mod`.

### Gate

- Gate: `make vet lint test build`
- One test: `go test ./cmd/... -run TestUpDownCommand -race -count=1 -v`
- `make setup-hooks` activates the pre-commit checks and the pre-push privacy guard.

### Merge path

A change reaches `main` through a pull request with a merge commit, once its checks pass and the overseeing Director approves its head.
