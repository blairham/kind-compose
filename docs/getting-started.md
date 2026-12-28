# Getting started

This runs a two-service compose project on its own local [kind](https://kind.sigs.k8s.io) cluster:
a Redis with a named volume and a healthcheck, and an nginx built from a Dockerfile, serving a bind
mount on a published port. Then it uses the project, takes it down, brings it back with its data,
and deletes the cluster. Nothing in the compose file is specific to kind-compose: `docker compose up`
runs the same file.

## 1. Install

```sh
brew install blairham/tap/kind-compose
```

Or download a signed archive from the [releases](https://github.com/blairham/kind-compose/releases)
and [verify it](../SECURITY.md#verifying-a-release), or run `make install` from a checkout. The
formula and `make install` also install `kcompose`, a link to the same binary.

kind-compose needs a running docker (colima, Docker Desktop, ...). It does not need the `kind` or
`kubectl` commands: kind is used as a library.

## 2. A project

In an empty directory, `docker-compose.yml`:

```yaml
name: gs
services:
  db:
    image: redis:7.0
    volumes: [data:/data]
    healthcheck:
      test: ["CMD", "redis-cli", "ping"]
      interval: 2s
      retries: 10
  web:
    build: ./web
    ports: ["127.0.0.1:18080:80"]
    volumes: ["./site:/usr/share/nginx/html:ro"]
    depends_on:
      db: {condition: service_healthy}
volumes:
  data: {}
```

and the two things it refers to:

```sh
mkdir web site
printf 'FROM nginx:1.27-alpine\n' > web/Dockerfile
printf '<h1>hello from kind-compose</h1>\n' > site/index.html
```

No `kind-compose.yml` is needed: without one, kind-compose reads `compose.yaml` or
`docker-compose.yml` and runs the project on a kind cluster of its own.

## 3. Look before you run

```sh
kind-compose config      # the compose file, resolved, as docker compose config prints it
kind-compose convert     # the Kubernetes objects up would apply
```

Neither needs a cluster. `convert` prints a headless Service for each of `db` and `web`, a NodePort
Service `web-published` for the published port, and the pods `db-1` and `web-1`. A compose field
Kubernetes cannot honor would be reported here as a warning.

## 4. Bring it up

```sh
kind-compose up -d
```

The first `up` creates the cluster `kind-compose-gs` (the project's name, `gs`, prefixed), builds
`web`, loads both images into the cluster's node, fills the empty `data` volume from the Redis image
as docker does, and starts `web` only once `db` is healthy:

```text
Creating kind cluster kind-compose-gs
[+] Building web
...
Loading image redis:7.0 into kind cluster kind-compose-gs
Loading image gs-web into kind cluster kind-compose-gs
Filling volume gs_data from redis:7.0 at /data
 ✔ Container db-1  Created
 ✔ Container db-1  Started
 ✔ Container db-1  Waiting
 ✔ Container db-1  Healthy
 ✔ Container web-1  Created
 ✔ Container web-1  Started
```

## 5. Use it

The commands are docker compose's:

```sh
kind-compose ps
```

```text
NAME    IMAGE       COMMAND   SERVICE   CREATED         STATUS                   PORTS
db-1    redis:7.0   ""        db        6 seconds ago   Up 5 seconds (healthy)
web-1   gs-web      ""        web       4 seconds ago   Up 4 seconds             127.0.0.1:18080->80/tcp
```

```sh
curl http://127.0.0.1:18080/          # <h1>hello from kind-compose</h1>
kind-compose logs db
kind-compose exec db redis-cli ping   # PONG
kind-compose ls                       # gs  running  kind-compose-gs
```

The bind mount is live: edit `site/index.html` and `curl` serves the new page at once.

Your `~/.kube/config` and current context are untouched. To point `kubectl` (or k9s) at the
project's cluster, use the kubeconfig kind-compose keeps in its state directory:

```sh
export KUBECONFIG=$(kind-compose kubeconfig)
kubectl get pods -n gs
```

Or, to have the context in your own kubeconfig, ask for it: `kind-compose kubeconfig -export` (or
`up -export-kubeconfig`) adds it to the file kubectl writes to, without changing your current
context.

The project runs in the namespace `gs`.

## 6. Down, and back up

Write something into Redis, then take the project down:

```sh
kind-compose exec db redis-cli set greeting hi
kind-compose down
```

`down` stops and removes the containers and leaves the cluster running. The named volume lives on the
cluster's node, so, as with docker compose, it survives:

```sh
kind-compose up -d
kind-compose exec db redis-cli get greeting   # hi
```

This `up` takes a few seconds: the cluster is already there and the images are already loaded.

## 7. Tear it down

```sh
kind-compose down -v
```

```text
 ✔ Container web-1  Stopped
 ✔ Container db-1  Stopped
 ✔ Volume gs_data  Removed
Deleting kind cluster kind-compose-gs
```

`-v` removes the named volumes, and since they live on the project's own node, that deletes the
cluster. Only the image docker built, `gs-web`, is left: `docker rmi gs-web` removes it.

## Next

- [kind-compose.yml reference](reference/kind-compose-yml.md): a shared cluster, a vcluster per
  project, an existing cluster through a `context:` target, extra Kubernetes objects, backends and
  stack fragments.
- [Compose on Kubernetes](reference/compose-mapping.md): what each compose field becomes.
- [CLI reference](cli.md): every command and option, including the global `--dry-run`.
