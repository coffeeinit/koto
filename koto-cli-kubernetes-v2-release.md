# Koto CLI: Kubernetes-Style Command List, Release 2 (v2)

**Target runtime:** Firecracker v1.18.0
**Status:** Planned. No command is implemented.

## Scope

This file keeps the Kubernetes-style commands that Koto needs.

| Area | Object | Why it is kept |
|---|---|---|
| Resources | apply, get, describe, delete, scale | Basic desired-state workflow |
| Workloads | `vmgroup` (replica group) | Keeps a set of identical VMs |
| Scaling | `autoscaler` | Changes replica count from load |
| Traffic | `gateway` (proxy and load balancer) | One entry point to a replica group |
| Limits | `quota` | Limits resources used by replica groups |
| Hosts | `node` | One host that runs VMs |
| Host groups | `cluster` | Groups nodes under one control view |

Removed on purpose:

- **Config and context:** Each VM is not a host and does not read host configuration.
- **Node labels and taints:** No scheduler or placement rules in this version.
- **Cluster upgrade, backup, and restore:** Not needed before the cluster works.
- **Node metrics:** Use `koto metrics node` in the Docker-style file.
- **Deployments, StatefulSets, DaemonSets, jobs, CronJobs:** Replica groups cover the same need.
- **Disruption budgets, scheduler, placement, ingress, endpoints, certificates, limit ranges, priorities, secrets, config maps, RBAC, security and audit, plugins, extensions, workflows, GitOps, tenancy, billing, containerd, terminal UI:** Not needed in this version.

Docker-style VM commands are in `koto-cli-docker-style-v3.md`.

---

## 1. Resource commands

```text
koto apply -f <file|dir>
koto diff -f <file>
koto get <resource>
koto describe <resource> <name>
koto delete -f <file>
koto delete <resource> <name>
koto scale <resource> <name> --replicas <n>
koto events
koto reconcile
koto reconcile <resource> <name>
koto api-resources
```

## 2. Clusters

A cluster groups nodes. It shows the health and capacity of its nodes as one unit.

```text
koto cluster create <name>
koto cluster ls
koto cluster inspect <name>
koto cluster status <name>
koto cluster add-node <name> <node>
koto cluster remove-node <name> <node>
koto cluster rm <name>
```

## 3. Nodes

A node is one host that runs Koto VMs.

```text
koto node add <name> <endpoint>
koto node ls
koto node inspect <name>
koto node status <name>
koto node capacity <name>
koto node cordon <name>
koto node uncordon <name>
koto node drain <name>
koto node logs <name>
koto node remove <name>
```

## 4. Replica groups (vmgroup)

A replica group keeps a set of identical VMs. It creates VMs from one image and keeps the count you set.

```text
koto vmgroup create <name>
koto vmgroup ls
koto vmgroup inspect <name>
koto vmgroup update <name>
koto vmgroup rm <name>
koto vmgroup scale <name>
koto vmgroup scale-up <name>
koto vmgroup scale-down <name>
koto vmgroup members <name>
koto vmgroup replace <name> <vm>
koto vmgroup restart <name>
koto vmgroup rollout <name>
koto vmgroup rollout status <name>
koto vmgroup rollback <name>
koto vmgroup logs <name>
```

### Shortcuts

```text
koto scale-up <name>
koto scale-down <name>
```

`koto scale-up` and `koto scale-down` call `koto vmgroup scale-up` and `koto vmgroup scale-down`.

## 5. Autoscalers

An autoscaler changes the replica count of a replica group based on load.

```text
koto autoscaler create <name>
koto autoscaler ls
koto autoscaler inspect <name>
koto autoscaler update <name>
koto autoscaler rm <name>
```

## 6. Gateways (proxy and load balancer)

A gateway is the entry point for traffic. It forwards each request to a VM in a replica group. It balances the load across the VMs.

```text
koto gateway create <name>
koto gateway ls
koto gateway inspect <name>
koto gateway update <name>
koto gateway rm <name>
koto gateway route add <name> <path>
koto gateway route ls <name>
koto gateway route rm <name> <path>
```

A route maps a path to one replica group. The members of the group are the backends. Use `koto vmgroup members` to see them.

Koto must run the proxy process. Creating a gateway record alone does not route traffic.

## 7. Quotas

A quota limits the resources that replica groups can use.

```text
koto quota create <name>
koto quota ls
koto quota inspect <name>
koto quota update <name>
koto quota rm <name>
```

Koto must enforce a quota when VMs are created or scaled. Showing a quota is not enough.

---

## Flags

Flags are not commands. Values are shown in the command text.

| Command | Flags |
|---|---|
| `koto apply` | `-f` |
| `koto diff` | `-f` |
| `koto delete` | `-f` |
| `koto scale` | `--replicas` |
| `koto cluster create` | `--node` |
| `koto node add` | `--cluster` |
| `koto node drain` | `--timeout` |
| `koto vmgroup create` | `--image`, `--replicas`, `--cpus`, `--memory`, `--network`, `--cluster` |
| `koto vmgroup update` | `--image` |
| `koto vmgroup scale` | `--replicas` |
| `koto vmgroup scale-up` | `--by` |
| `koto vmgroup scale-down` | `--by`, `--drain` |
| `koto vmgroup rollout` | `--image` |
| `koto autoscaler create` | `--group`, `--min`, `--max`, `--target-cpu` |
| `koto autoscaler update` | `--min`, `--max`, `--target-cpu` |
| `koto gateway create` | `--port`, `--cluster` |
| `koto gateway route add` | `--group`, `--weight` |
| `koto quota create` | `--group`, `--cpus`, `--memory`, `--vms` |
| `koto quota update` | `--cpus`, `--memory`, `--vms` |
| `koto scale-up` | `--by` |
| `koto scale-down` | `--by`, `--drain` |

---

## Example: replica group file

```yaml
apiVersion: koto.io/v1
kind: VMGroup

metadata:
  name: web

spec:
  cluster: prod
  replicas: 3
  image: web/nginx:v1.0.0
  resources:
    cpu: 2
    memory: 1024MiB
  network:
    name: default
```

Apply it with:

```text
koto apply -f web-group.yaml
```

---

## Appendix: Object model

| Object | Meaning | Owns VMs |
|---|---|---|
| VM (`koto vm`) | One Firecracker microVM | Yes |
| Replica group (`koto vmgroup`) | Desired count of identical VMs from one image | Yes |
| Autoscaler (`koto autoscaler`) | Changes a replica group's count | No |
| Gateway (`koto gateway`) | Proxy and load balancer for a replica group | No |
| Quota (`koto quota`) | Resource limit for replica groups | No |
| Node (`koto node`) | One host that runs VMs | No |
| Cluster (`koto cluster`) | Group of nodes | No |
