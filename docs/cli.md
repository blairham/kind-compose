# Command reference

<!-- Generated from the commands' own help by `make docs`. Do not edit by hand. -->

```
kind-compose [global options] <command> [options] [args]
```

The commands and options are docker compose's. Options take one dash or two
(`-detach`, `--detach`), and single letters work as in docker compose (`-d`).
Errors go to standard error and the exit code is 1; `exec` and `run` exit with
the container's own status.

| Command | What it does |
| --- | --- |
| [`up`](#up) | Create and start containers |
| [`down`](#down) | Stop and remove containers; the cluster keeps running |
| [`ps`](#ps) | List containers |
| [`logs`](#logs) | View output from containers |
| [`exec`](#exec) | Execute a command in a running container |
| [`run`](#run) | Run a one-off command on a service |
| [`build`](#build) | Build or rebuild services |
| [`cache`](#cache) | Manage kind-compose's downloaded plugins |
| [`cache prune`](#cache prune) | Remove cached plugins no lock on this machine pins |
| [`config`](#config) | Parse, resolve and render the compose file in canonical format |
| [`convert`](#convert) | Print the Kubernetes objects up would apply |
| [`describe`](#describe) | Print where the running project is and how to find its pods, as JSON |
| [`dev`](#dev) | Run local builds in place of plugins |
| [`dev link`](#dev link) | Run a local build in place of a plugin |
| [`dev list`](#dev list) | List dev overrides and trusted dev keys |
| [`dev trust`](#dev trust) | Trust a dev signing key for local layouts |
| [`dev unlink`](#dev unlink) | Stop overriding a plugin |
| [`fragments`](#fragments) | Inspect the fragments kind-compose.yml composes and what they render |
| [`fragments diff`](#fragments diff) | Compare the models two presets render |
| [`fragments list`](#fragments list) | List the fragment instances, their locked versions and features |
| [`fragments show`](#fragments show) | Show a fragment's inputs, features and outputs |
| [`fragments why`](#fragments why) | Show every layer that set a rendered value, and which won |
| [`images`](#images) | List images used by the services |
| [`init`](#init) | Pin, verify and fetch every required plugin |
| [`kill`](#kill) | Force stop service containers |
| [`kubeconfig`](#kubeconfig) | Print the path of the project's kubeconfig (for kubectl, k9s, ...) |
| [`ls`](#ls) | List running projects |
| [`plugin`](#plugin) | Run a plugin's own command line |
| [`plugin exec`](#plugin exec) | Run a required provider's own command line at its locked version |
| [`port`](#port) | Print the public port for a port binding |
| [`providers`](#providers) | Search, list and locate the provider plugins kind-compose.yml requires |
| [`providers list`](#providers list) | Show required, locked, cached and overridden plugins |
| [`providers mirror`](#providers mirror) | Copy everything the lock pins to a directory |
| [`providers path`](#providers path) | Print the binary a plugin runs from |
| [`providers search`](#providers search) | Search the plugin index |
| [`pull`](#pull) | Pull service images |
| [`push`](#push) | Push service images |
| [`restart`](#restart) | Restart service containers |
| [`rm`](#rm) | Remove stopped service containers |
| [`start`](#start) | Start services |
| [`stop`](#stop) | Stop services |
| [`update`](#update) | Move pins to the newest versions their constraints allow |
| [`version`](#version) | Print the version |

## up

Create and start containers.

```text
Usage: kind-compose up [options] [SERVICE...]

  Build what is missing, create (or start) the project's kind cluster, and
  start the services in depends_on order, each once its dependencies meet
  their condition. Containers whose configuration changed are recreated;
  the rest are left running.

  Without -detach, up follows every container's output until they have all
  exited, and Ctrl-C stops them, as docker compose does.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Up Options:

  -d, -detach
    Run containers in the background.

  -build
    Build images before starting containers.

  -no-build
    Don't build an image, even if it's missing.

  -force-recreate
    Recreate containers even if their configuration hasn't changed.

  -no-recreate
    If containers already exist, don't recreate them.

  -no-deps
    Don't start the services the named ones depend on.

  -remove-orphans
    Remove containers for services no longer in the compose file.

  -wait
    Wait for services to be running, or healthy when they have a
    healthcheck. Implies -detach.

  -wait-timeout=<seconds>
    The longest -wait waits.

  -no-log-prefix
    Don't prefix log lines with the container name.

  -timestamps
    Show timestamps in the log output.

  -create-cluster=<if-missing|never>
    Whether up may create the target's kind cluster when it does not exist,
    overriding create: in kind-compose.yml (default if-missing). never fails
    instead, for CI or a cluster that must already be there.

  -scale=<SERVICE=NUM>
    Run NUM containers of SERVICE, overriding scale: in the compose file.
    Repeatable.
```

## down

Stop and remove containers; the cluster keeps running.

```text
Usage: kind-compose down [options]

  Stop and remove the project's containers and Kubernetes objects. The
  cluster keeps running: named volumes live on a kind cluster's node and are
  kept, as docker compose keeps them, and the next up uses them again.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Down Options:

  -v, -volumes
    Remove named volumes too: on the project's own kind cluster this
    deletes the cluster; on a shared one it removes only the project's
    volumes.

  -rmi=<local|all>
    Remove images used by services: local removes only those built from a
    build: section without an image: name; all removes every one. On a
    shared kind cluster they are removed from its node too (by tag, so
    another project's image of the same content stays).

  -remove-orphans
    Remove containers for services no longer in the compose file (down
    always removes every container of the project).

  -t, -timeout=<seconds>
    The shutdown grace period, overriding each service's stop_grace_period.
```

## ps

List containers.

```text
Usage: kind-compose ps [options] [SERVICE...]

  List the project's containers (pods) with docker's columns: name, image,
  command, service, age, status (with health when the service has a
  healthcheck) and ports, published ones as host:port->port/proto.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Ps Options:

  -a, -all
    Show exited containers too.

  -q, -quiet
    Only display names.

  -format=<table|json>
    Output format. json prints one object per line, as docker compose does.

  -services
    Display service names only.

  -status=<state>
    Only containers in this state: running, restarting, created, exited.
    Repeatable.
```

## logs

View output from containers.

```text
Usage: kind-compose logs [options] [SERVICE...]

  Print the containers' output, each line prefixed with its container's name
  in a color per service. With -follow, containers that start later (a
  recreate, a scale-up, a restart) are picked up as they appear.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Logs Options:

  -f, -follow
    Follow log output.

  -n, -tail=<lines|all>
    Number of lines to show from the end of each container's log.

  -t, -timestamps
    Show timestamps.

  -no-log-prefix
    Don't prefix lines with the container name.

  -no-color
    Produce monochrome output.

  -since=<duration>
    Only lines newer than this, e.g. 42m.

  -index=<n>
    Only this replica of each service. A deploy.mode: global service's
    pods are numbered by node name, from 1.
```

## exec

Execute a command in a running container.

```text
Usage: kind-compose exec [options] SERVICE COMMAND [ARGS...]

  Run a command in a running container of SERVICE, with a terminal when
  this one is a terminal. The command's exit status becomes kind-compose's.
  Options after SERVICE belong to COMMAND.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Exec Options:

  -T, -no-TTY
    Disable pseudo-TTY allocation.

  -d, -detach
    Run the command in the background.

  -e, -env=<KEY=VAL>
    Set an environment variable. Repeatable.

  -u, -user=<user>
    Accepted for compatibility; Kubernetes exec runs as the container's
    user, and a warning says so.

  -w, -workdir=<path>
    Run the command in this directory.

  -index=<n>
    Which replica of the service. Defaults to 1. A deploy.mode: global
    service's pods are numbered by node name, from 1.

  -i, -interactive
    Accepted for compatibility: standard input is always attached.
```

## run

Run a one-off command on a service.

```text
Usage: kind-compose run [options] SERVICE [COMMAND] [ARGS...]

  Start SERVICE's dependencies, then run a one-off container from SERVICE's
  configuration, replacing its command when one is given, attached to this
  terminal. It never restarts, and its exit status becomes kind-compose's.
  Options after SERVICE belong to COMMAND.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Run Options:

  -rm
    Remove the container when it exits.

  -T, -no-TTY
    Disable pseudo-TTY allocation.

  -d, -detach
    Run the container in the background and print its name.

  -no-interactive
    Don't attach standard input.

  -e, -env=<KEY[=VAL]>
    Set an environment variable; without a value, take it from this
    environment. Repeatable.

  -no-deps
    Don't start the services SERVICE depends on.

  -name=<name>
    Name the container.

  -build
    Build the image before starting the container.

  -i, -interactive
    Accepted for compatibility: standard input is attached by default.
```

## build

Build or rebuild services.

```text
Usage: kind-compose build [options] [SERVICE...]

  Build the images of services with a build: section, with docker build as
  docker compose does. An image with no image: name is called
  <project>-<service>. up loads built images into the cluster.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Build Options:

  -no-cache
    Do not use the build cache.

  -pull
    Always attempt to pull a newer version of the base images.
```

## cache

Manage kind-compose's downloaded plugins.

```text
Usage: kind-compose cache <subcommand> [args]

  Manage kind-compose's downloaded plugins.
```

## cache prune

Remove cached plugins no lock on this machine pins.

```text
Usage: kind-compose cache prune

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## config

Parse, resolve and render the compose file in canonical format.

```text
Usage: kind-compose config [options]

  Print the compose model after interpolation, .env files, profiles,
  extends and overrides have been applied, exactly as docker compose
  resolves it. 'kind-compose convert' prints what it becomes in Kubernetes.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Config Options:

  -format=<yaml|json>
    Output format. Defaults to yaml.

  -services
    Print the service names, one per line.

  -volumes
    Print the volume names, one per line.

  -q, -quiet
    Only validate the configuration; print nothing.
```

## convert

Print the Kubernetes objects up would apply.

```text
Usage: kind-compose convert [options]

  Print, as YAML, the Kubernetes objects up would apply for the target:
  each service's headless Service, NodePort Service for published ports,
  ConfigMaps and Secrets for configs and secrets, and one Pod per replica.
  Compose features that have no Kubernetes equivalent are reported as
  warnings on standard error. Needs no cluster.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## describe

Print where the running project is and how to find its pods, as JSON.

```text
Usage: kind-compose describe [options]

  Print the running project as one JSON object, for tools that drive it
  through Kubernetes rather than through kind-compose: the kubeconfig, the
  context, the namespace and the target's type (kind for a kind cluster
  kind-compose manages, context for an existing cluster), and for each
  service the labels that select its pods, its container's name and ports,
  the ports published on this machine, and the StatefulSet or DaemonSet
  that runs it when one does.

  Under isolation: vcluster the kubeconfig and context are the vcluster's,
  and host names the real cluster under it: its kubeconfig, its context and
  the namespace that holds the vcluster.

  matchLabels also selects the service's one-off containers (run);
  labelSelector, in kubectl's -l syntax, leaves them out.

  The project must be running: run kind-compose up first.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## dev

Run local builds in place of plugins.

```text
Usage: kind-compose dev <subcommand> [args]

  Run local builds in place of plugins.
```

## dev link

Run a local build in place of a plugin.

```text
Usage: kind-compose dev link [-host-only] <address> <path>

  <path> is a binary, or a Go module directory that is built when its
  sources change. The lock is never touched; a frozen run (CI) refuses
  to start with an override set.

  The override goes in the dev file every host reads, so every CLI that
  runs the plugin runs this build. With -host-only it goes in kind-compose's
  own, which wins over the shared one.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## dev list

List dev overrides and trusted dev keys.

```text
Usage: kind-compose dev list

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## dev trust

Trust a dev signing key for local layouts.

```text
Usage: kind-compose dev trust [-host-only] <namespace> <public-key.pem>

  Trusts signatures made with this key on plugins and indexes read from a
  local OCI layout, never from a registry. plugin-registry dev keygen
  makes the key. Every host trusts it, or with -host-only kind-compose alone.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## dev unlink

Stop overriding a plugin.

```text
Usage: kind-compose dev unlink <address>

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## fragments

Inspect the fragments kind-compose.yml composes and what they render.

```text
Usage: kind-compose fragments <subcommand> [args]

  Inspect the fragments kind-compose.yml composes and what they render.
```

## fragments diff

Compare the models two presets render.

```text
Usage: kind-compose fragments diff [options] <preset> <preset>

  Render the fragments once with each preset from kind-compose.yml's
  presets:, and show how the two models differ, as a unified diff. Name
  none for the render with no preset. --set and --feature apply to both.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## fragments list

List the fragment instances, their locked versions and features.

```text
Usage: kind-compose fragments list [options]

  List each instance under kind-compose.yml's fragments:, the fragment it
  runs, the version kind-compose.lock pins, and the features kind-compose.yml
  and kind-compose.local.yml turn on or off for it.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## fragments show

Show a fragment's inputs, features and outputs.

```text
Usage: kind-compose fragments show [options] <instance|address>

  Show the inputs (type, default, whether required), features (on or off
  unless turned) and outputs of a fragment at the version kind-compose.lock
  pins, as the source plugin reads it. Name an instance from fragments:, or
  any fragment address the lock pins, one a fragment requires included.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## fragments why

Show every layer that set a rendered value, and which won.

```text
Usage: kind-compose fragments why [options] <path>

  Render the fragments as up would, with the same --preset, --set and
  --feature, and show every layer that set the value at path, lowest first;
  the last one won. A path names a value in the rendered model:

    kind-compose fragments why services.events-1.environment.KAFKA_HEAP

  A path that holds more than one value (services.events-1) shows each of
  them.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## images

List images used by the services.

```text
Usage: kind-compose images [options] [SERVICE...]

  List each service's image and its ID in the local docker (blank when
  docker does not have it).

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## init

Pin, verify and fetch every required plugin.

```text
Usage: kind-compose init [-locked]

  Resolves every required plugin the lock does not pin yet, verifies its
  signature, fetches it for this machine, and writes the lock. Then names
  any pinned version that has since been yanked.

  -locked
    Change nothing: fail if the lock does not already answer every
    requirement. The default when CI is set.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## kill

Force stop service containers.

```text
Usage: kind-compose kill [options] [SERVICE...]

  Stop services' containers immediately, with no grace period.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## kubeconfig

Print the path of the project's kubeconfig (for kubectl, k9s, ...).

```text
Usage: kind-compose kubeconfig [options]

  Print the path of the kubeconfig for the project's cluster. kind-compose
  never writes to ~/.kube/config or changes your current context; point
  tools at this file instead:

    export KUBECONFIG=$(kind-compose kubeconfig)

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## ls

List running projects.

```text
Usage: kind-compose ls [options]

  List the projects kind-compose has a kind cluster for, with the cluster's
  state.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Ls Options:

  -a, -all
    Show stopped projects too.
```

## plugin

Run a plugin's own command line.

```text
Usage: kind-compose plugin <subcommand> [args]

  Run a plugin's own command line.
```

## plugin exec

Run a required provider's own command line at its locked version.

```text
Usage: kind-compose plugin exec [-c <path>] <provider> [--] [args...]

  Runs the provider kind-compose.yml requires (kind-compose/provider/<provider>)
  at the version kind-compose.lock pins, with args, as its own command line:

    kind-compose plugin exec kind-aws -- s3 sync ./data s3://bucket

  The binary is fetched and verified first when this machine lacks it, and a
  dev override (kind-compose dev link) runs in its place. The exit code is the
  plugin's own.

General Options:

  -c, -config=<path>
    The kind-compose.yml whose requires: and lock to use, given before the
    provider's name. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward.
```

## port

Print the public port for a port binding.

```text
Usage: kind-compose port [options] SERVICE PRIVATE_PORT

  Print the host address a service's published port is reachable on.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Port Options:

  -protocol=<tcp|udp>
    The port's protocol. Defaults to tcp.

  -index=<n>
    Accepted for compatibility: a published port reaches every replica.
```

## providers

Search, list and locate the provider plugins kind-compose.yml requires.

```text
Usage: kind-compose providers <subcommand> [args]

  Search, list and locate the provider plugins kind-compose.yml requires.
```

## providers list

Show required, locked, cached and overridden plugins.

```text
Usage: kind-compose providers list

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## providers mirror

Copy everything the lock pins to a directory.

```text
Usage: kind-compose providers mirror <dir>

  Writes every pinned version, for every platform the lock covers, with
  its signatures and the plugin index, to an OCI layout at <dir>. Point a
  mirror at oci-layout://<dir> to resolve from it with no network.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## providers path

Print the binary a plugin runs from.

```text
Usage: kind-compose providers path <address>

  Installs the pinned version first if the cache lacks it.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## providers search

Search the plugin index.

```text
Usage: kind-compose providers search [-namespace=<ns>] <text>

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## pull

Pull service images.

```text
Usage: kind-compose pull [options] [SERVICE...]

  Pull the services' images into the local docker, with docker's registry
  credentials. up loads images docker has into the cluster; an image docker
  lacks is pulled by the cluster's node itself.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Pull Options:

  -ignore-buildable
    Skip services that have a build: section.
```

## push

Push service images.

```text
Usage: kind-compose push [options] [SERVICE...]

  Push the images of services that have both build: and image:, with
  docker push.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## restart

Restart service containers.

```text
Usage: kind-compose restart [options] [SERVICE...]

  Stop and start services' containers.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Restart Options:

  -t, -timeout=<seconds>
    The shutdown grace period, overriding each service's stop_grace_period.
```

## rm

Remove stopped service containers.

```text
Usage: kind-compose rm [options] [SERVICE...]

  Remove services' exited containers, one-off run containers included.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Rm Options:

  -s, -stop
    Stop running containers first, and remove them too.

  -f, -force
    Accepted for compatibility: kind-compose never asks for confirmation.

  -v, -volumes
    Accepted for compatibility: anonymous volumes always go with their
    container.
```

## start

Start services.

```text
Usage: kind-compose start [options] [SERVICE...]

  Create the containers of services that have none (after a stop), without
  building or recreating anything, starting the cluster first if it is
  stopped.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.
```

## stop

Stop services.

```text
Usage: kind-compose stop [options] [SERVICE...]

  Stop services, dependents before what they depend on. A Kubernetes pod
  cannot be stopped and kept, so stopping removes the container; start or up
  creates it again. Named volumes are untouched.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward; without one,
    compose.yaml or docker-compose.yml runs on a local kind cluster.

  -f, -file=<path>
    A compose file, overriding kind-compose.yml's compose: list. Repeat it
    to layer files, as with docker compose.

  -p, -project-name=<name>
    The project name. Defaults to kind-compose.yml's name:, the compose
    file's name:, or the directory's name.

  -project-directory=<path>
    The directory relative paths in the compose files resolve against.

  -target=<name>
    The target from kind-compose.yml to run on. Defaults to its default:,
    else the target named local, else the only target. Deprecated: use
    -backend with backends.yaml.

  -backend=<name>
    The backend to run on, from backends.yaml beside kind-compose.yml or
    kind-compose/backends.yaml in the user's config directory. With a
    backend flag, or a backends.yaml and no -target, the project runs on a
    cluster from cluster-providers instead of a kind-compose.yml target.

  -cluster=<provider>
    The cluster provider: kind, k3s, kind-aws, eks or existing. Its
    options come from backends.yaml.

  -vcluster, -no-vcluster
    Layer a vcluster on the cluster, or not. Needs a kind or kind-aws
    cluster.

  -profile=<name>
    A compose profile to enable. Repeatable.

  -env-file=<path>
    An environment file to read instead of .env. Repeatable.

  -preset=<name>
    The preset from kind-compose.yml's presets: to render fragments with,
    in place of the one kind-compose.local.yml selects.

  -set=<instance>.<input>=<value>
    Set one fragment input for this run, above every other layer. The
    value is read as YAML: 3 is a number, [a, b] a list. Repeatable.

  -feature=<instance>:+<name>
    Turn a fragment's feature on (+) or off (-) for this run. Repeatable.

  -dry-run
    Say what the command would do, and change nothing. up and down make
    every decision they would make, and send each object and pod to the
    cluster as a server-side dry run, so its validation, admission and
    RBAC judge them; nothing is built, pushed, created or deleted. Lines
    are marked DRY-RUN MODE, as docker compose marks them. Commands that
    cannot honor it (build, pull, push, run, exec, rm, restart) refuse it.

Stop Options:

  -t, -timeout=<seconds>
    The shutdown grace period, overriding each service's stop_grace_period.
```

## update

Move pins to the newest versions their constraints allow.

```text
Usage: kind-compose update [<address>...]

  Moves each pin (or only the named ones) to the newest version its
  constraint allows, verifies it, and writes the lock. A version whose tag
  now names different content is refused, not followed.

General Options:

  -c, -config=<path>
    The kind-compose.yml to use. Defaults to the first kind-compose.yml or
    kind-compose.yaml found from the current directory upward. The lock is
    kind-compose.lock beside it.
```

## version

Print the version.

```text
Usage: kind-compose version
```
