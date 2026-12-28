# Compose on Kubernetes

What each part of a compose file becomes. `kind-compose convert` prints the objects for a project
without touching a cluster.

| compose | Kubernetes |
| --- | --- |
| a service's container | one Pod per replica, `<service>-<n>`, restart policy from `restart:` |
| `restart: always`/`unless-stopped` on a remote target | a StatefulSet running those same pods, so a lost node's pods come back |
| `deploy.mode: global` on a remote target | a DaemonSet (`OnDelete`), one pod per node; kind-compose shows them as `<service>-<n>`, numbered by node name (on a kind cluster, one node: one pod, and a warning) |
| service name on the network | a headless Service of that name (plus one per alias) |
| `ports:` | a NodePort Service, published on the host by a small proxy container |
| `build:` | `docker build`, then loaded into the kind node. `build.secrets` are passed as `--secret` from their top-level `secrets:` entry's `environment:` or `file:`; an undeclared secret or an unset variable is an error, not an empty mount |
| bind mounts | kind `extraMounts` at the same path, then `hostPath` |
| named volumes | directories on the kind node, filled from the image as docker fills them; kept by `down`, removed by `down -v` |
| `configs:` / `secrets:` | ConfigMaps / Secrets, mounted at compose's paths |
| `external: true` volumes, configs, secrets | the existing claim / ConfigMap / Secret of that name, never created or deleted |
| `deploy.placement.constraints` | a nodeSelector (`node.labels.<k> == <v>`, hostname, os/arch) |
| `gpus:` / GPU device reservations | the device plugin's resource (`nvidia.com/gpu`, `amd.com/gpu`) |
| `healthcheck:` | a readiness probe (also read from the image's `HEALTHCHECK`) |
| `depends_on:` conditions | `up` starts each service once its dependencies meet them |

On a `context:` target, and on a kind-aws cluster with `volumeSize` or `storageClass`, named volumes
are PersistentVolumeClaims instead, filled by an init container. Long-running services that share a
claim are placed on one node, since a block-storage claim attaches to only one.

## x-kind-compose

What compose cannot say at all goes in a service's `x-kind-compose:` block, which docker compose
ignores like any `x-` key. It is decoded strictly: an unknown key is an error.

| Key | What it sets |
| --- | --- |
| `serviceAccount` | the pod's service account |
| `tolerations` | the pod's tolerations (a GPU node group is usually tainted) |
| `secretEnv` | environment variables from a Secret's keys in the project's namespace: `{NAME: {secret: <name>, key: <key>}}`, or `{composeSecret: <key>}` for one of the project's own compose secrets, which kind-compose renders and puts in the pod's hash. A name also in `environment:` is an error |
| `readinessHTTP` | an httpGet readiness probe, `{path: /ready, port: 8080, scheme: HTTP}` (HTTP or HTTPS), for an image with no shell or HTTP client for a `healthcheck:` to run. It replaces the probe a healthcheck would give |
| `readinessTCP` | a tcpSocket readiness probe, `{port: 5432}`: ready while the port accepts a connection. Give one of the two |

## Restarts and lost pods

| `restart:` (or `deploy.restart_policy.condition`) | pod `restartPolicy` | a killed container |
| --- | --- | --- |
| unset or `"no"` (compose's default) | `Never` | stays dead |
| `on-failure[:N]` (`on-failure`) | `OnFailure` | restarts after a non-zero exit, which includes a SIGKILL |
| `always`, `unless-stopped` (`any`) | `Always` | restarts |

A container killed by a chaos tool, the OOM killer or a crash comes back only under `on-failure` or
`always`/`unless-stopped`. A service whose recovery you test needs one of those; the default leaves it
down.

On a **kind** target every service runs as bare pods with no controller behind them. A pod deleted
by anything other than kind-compose (`kubectl delete`, a chaos tool, a lost node) is not recreated
until the next `kind-compose up`. There is nothing for `kubectl scale` or `kubectl rollout` to act
on, so tools that scale a workload or stop it gracefully through its controller need a remote
(`context:`) target, where `always`/`unless-stopped` services run under a StatefulSet.

## Defaults that follow docker

- Every image is pulled `IfNotPresent`, compose's `missing`, whatever its tag.
- The stop grace period is 10s unless `stop_grace_period` says otherwise.
- A healthcheck gates readiness and never restarts the container, as docker never restarts an
  unhealthy one.
- Pods get no `<SVC>_PORT=tcp://...` variables (`enableServiceLinks: false`): compose injects none.

## Reported and ignored

Compose features with no Kubernetes equivalent are reported as warnings, never silently dropped:

- `ulimits`, `devices`, `security_opt`, `volumes_from`, `stop_signal`, `mac_address`,
  `external_links`, and a fixed `ipv4_address`/`ipv6_address`;
- `network_mode` (the pod gets its own network on the cluster), and `extra_hosts` with `host-gateway` on a target
  that cannot honor it;
- placement constraints other than `==` on `node.labels`, `node.hostname` and `node.platform`,
  placement preferences, and `max_replicas_per_node`;
- `exec --user`, which runs as the container's user.
