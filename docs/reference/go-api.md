# Go API

The engine behind the command line is the `github.com/blairham/kind-compose` package
([pkg.go.dev](https://pkg.go.dev/github.com/blairham/kind-compose)), and the command line uses nothing
else (`architecture_test.go` enforces it), so a program can run a project in process. The API is
pre-1.0 and may change between minor releases.

## Running a project

`Open` a project with `Options`, docker compose's global options, then call the operation a command
would:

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

`Project` has a method per command (`Up`, `Down`, `Start`, `Stop`, `Restart`, `Kill`, `Rm`, `Ps`,
`Logs`, `Describe`, ...), and `Fragments`, `InspectFragment` and `RenderFragments` read a project's
fragments.

A program that runs projects on `context:` targets calls
`kindcompose.ServeForwarder(os.Args[1:], os.Stderr)` first in `main`: `up` starts the background
port-forwarder by running the program again.

## As a stack-spec engine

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

Each environment's record is the `kind-compose-stack` ConfigMap in its namespace, so `Status`,
`Scale` and the rest work without the stack. CI runs stack-spec's engine conformance suite against a
real kind cluster.
