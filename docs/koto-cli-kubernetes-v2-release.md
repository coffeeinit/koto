# Koto CLI: Kubernetes-Style Command List, Release 2 (v2)

**Target runtime:** Firecracker v1.18.0  
**Status:** Planned. No command is implemented.  
**Purpose:** MicroVM orchestration across one or more hosts.

## Scope

Koto v2 provides a Kubernetes-inspired orchestration layer for Firecracker microVMs.

Koto manages clusters, nodes, VM groups, deployments, images, networking, storage, scaling and resource limits.

Firecracker provides the microVM runtime. Koto provides the control plane, node management, scheduling, reconciliation and orchestration.

| Area | Object | Responsibility |
|---|---|---|
| Resources | apply, get, describe, delete, diff | Desired-state management |
| Clusters | `cluster` | Groups nodes under one control plane |
| Hosts | `node` | Hosts that run Firecracker microVMs |
| Scheduling | `scheduler`, `placement` | Selects nodes for VM creation |
| Workloads | `vmgroup` | Maintains a desired number of VM replicas |
| Deployment | `deployment`, `release` | Manages image versions and rollouts |
| Scaling | `autoscaler` | Changes VMGroup replica counts |
| Traffic | `gateway`, `service` | Routes traffic to VM groups |
| Networking | `network`, `network-policy` | Manages VM network connectivity |
| Images | `image`, `image-build` | Builds, imports and stores VM images |
| Storage | `volume`, `storageclass` | Manages persistent VM storage |
| Limits | `quota` | Enforces resource limits |
| Health | `health`, `recovery` | Detects failures and restores workloads |
| Observability | `metrics`, `events`, `logs` | Reports platform and workload state |

### Product boundaries

Koto is not a general-purpose container orchestrator or job platform.

The following are not part of this release:

- Queues and user-managed workers.
- Jobs and CronJobs.
- StatefulSets and DaemonSets.
- Containerd and Docker daemon management.
- General-purpose workflow engines.
- GitOps controllers.
- Billing and multi-tenant account management.
- A general application task-processing platform.
- Kubernetes-compatible API implementation.

Internal asynchronous operations are allowed for image builds, image imports, snapshots, deployments and other platform operations.

These operations are managed internally. Users do not create or manage queues or workers.

---

## 1. Resource commands

These commands provide the common desired-state interface.

```text
koto apply -f <file|dir>
koto diff -f <file>
koto get <resource>
koto get <resource> <name>
koto describe <resource> <name>
koto delete -f <file>
koto delete <resource> <name>
koto events
koto reconcile
koto reconcile <resource> <name>
koto api-resources
```

### Resource behavior

- `apply` creates or updates a resource from a YAML file.
- `diff` shows the changes before applying them.
- `get` lists resources or displays one resource.
- `describe` shows resource configuration and status.
- `delete` removes a resource and applies its deletion policy.
- `reconcile` compares desired state with actual state and corrects differences.
- `events` displays platform events.
- `api-resources` lists supported resource types.

Koto must store desired state and actual state separately.

A successful API request does not mean that the requested operation has completed. Resource status must show its actual state.

---

## 2. Clusters

A cluster groups nodes under one control plane.

A cluster provides a common view of node health, available capacity and running workloads.

```text
koto cluster create <name>
koto cluster ls
koto cluster inspect <name>
koto cluster status <name>
koto cluster capacity <name>
koto cluster add-node <name> <node>
koto cluster remove-node <name> <node>
koto cluster cordon <name>
koto cluster uncordon <name>
koto cluster rm <name>
```

### Responsibilities

- Register and manage cluster membership.
- Track node health.
- Report total and available CPU and memory.
- Track VM counts.
- Provide a scheduling boundary.
- Report unavailable or disconnected nodes.

Removing a cluster must not silently delete its VMs.

Koto must require an explicit deletion or migration policy before it removes a cluster that still contains workloads.

---

## 3. Nodes

A node is one Linux host that runs Koto and Firecracker microVMs.

Each managed node must run a Koto node agent.

The node agent communicates with the control plane and manages local VM operations.

```text
koto node add <name> <endpoint>
koto node ls
koto node inspect <name>
koto node status <name>
koto node capacity <name>
koto node metrics <name>
koto node cordon <name>
koto node uncordon <name>
koto node drain <name>
koto node logs <name>
koto node agent status <name>
koto node remove <name>
```

### Node responsibilities

- Report CPU, memory and storage capacity.
- Report Firecracker runtime health.
- Create and remove local VMs.
- Manage local image storage.
- Attach and detach volumes.
- Configure VM networking.
- Report VM health and resource usage.
- Execute control-plane operations.
- Report node failures.

### Node maintenance

`cordon` prevents new VM placement on a node.

`drain` moves or removes managed workloads according to the selected policy.

`uncordon` allows new VM placement.

Koto must not assume that a VM can migrate live between hosts. Initial drain behavior should use VM replacement or controlled shutdown and restart.

---

## 4. Scheduling and placement

A multi-node orchestration engine needs a scheduler.

The scheduler selects a node when Koto creates a VM.

```text
koto scheduler status
koto scheduler inspect
koto scheduler config
koto scheduler set <key> <value>
koto placement inspect <vm>
koto placement list
```

### Initial scheduling rules

- Node must be healthy.
- Node must have enough available CPU.
- Node must have enough available memory.
- Node must belong to the requested cluster.
- Node must not be cordoned.
- Node must have access to the required image.
- Node must support the requested VM configuration.

### Placement behavior

Koto should support:

- Automatic placement.
- Explicit node selection.
- Cluster selection.
- Resource-aware placement.
- Basic distribution across healthy nodes.

Advanced affinity, anti-affinity, taints and custom scheduling plugins are outside the initial release.

---

## 5. Replica groups (vmgroup)

A VMGroup maintains a desired number of identical VMs.

It creates VMs from one image and keeps the actual replica count close to the desired count.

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
koto vmgroup events <name>
```

### VMGroup responsibilities

- Maintain the desired replica count.
- Create VMs from the configured image.
- Replace failed VMs.
- Track VM health.
- Coordinate VM lifecycle operations.
- Report replica status.
- Support controlled scaling.
- Support image-based rollouts.

### Shortcuts

```text
koto scale <resource> <name> --replicas <n>
koto scale-up <name>
koto scale-down <name>
```

`koto scale-up` and `koto scale-down` are shortcuts for VMGroup scaling.

The VMGroup owns its VMs. The autoscaler changes its desired replica count but does not own the VMs.

---

## 6. Deployments and releases

A deployment manages application versions and VMGroup updates.

A release identifies one deployment version and its image configuration.

```text
koto deployment create <name>
koto deployment ls
koto deployment inspect <name>
koto deployment update <name>
koto deployment status <name>
koto deployment history <name>
koto deployment deploy <name>
koto deployment rollback <name>
koto deployment pause <name>
koto deployment resume <name>
koto deployment rm <name>
```

### Releases

```text
koto release ls <deployment>
koto release inspect <deployment> <version>
koto release status <deployment> <version>
koto release create <deployment>
koto release rollback <deployment> <version>
```

### Deployment responsibilities

- Select an image version.
- Configure VMGroup replicas.
- Configure CPU and memory.
- Configure networking and volumes.
- Create a release record.
- Coordinate VM replacement.
- Track rollout progress.
- Keep deployment history.
- Support rollback to a previous image version.

### Rollout strategies

Initial support:

- `replace`: Replace existing VMs with new VMs.
- `rolling`: Replace VMs in controlled batches.

A rolling rollout must respect the available capacity and configured health checks.

Koto must not report a release as successful until its required VMs pass health checks.

---

## 7. Autoscalers

An autoscaler changes the desired replica count of a VMGroup based on measured load.

```text
koto autoscaler create <name>
koto autoscaler ls
koto autoscaler inspect <name>
koto autoscaler update <name>
koto autoscaler status <name>
koto autoscaler history <name>
koto autoscaler pause <name>
koto autoscaler resume <name>
koto autoscaler rm <name>
```

### Initial scaling metrics

- CPU usage.
- Memory usage.
- Average VM resource usage.
- Minimum and maximum replica count.

Koto must support scaling limits and cooldown periods.

The autoscaler must not exceed the applicable cluster or resource quota.

---

## 8. Gateways and services

A gateway provides an entry point for external traffic.

A service provides a stable internal endpoint for one or more VMGroups.

### Gateways

```text
koto gateway create <name>
koto gateway ls
koto gateway inspect <name>
koto gateway status <name>
koto gateway update <name>
koto gateway rm <name>
koto gateway route add <name> <path>
koto gateway route ls <name>
koto gateway route inspect <name> <path>
koto gateway route update <name> <path>
koto gateway route rm <name> <path>
```

### Services

```text
koto service create <name>
koto service ls
koto service inspect <name>
koto service status <name>
koto service update <name>
koto service backends <name>
koto service rm <name>
```

### Responsibilities

- Provide stable service addresses.
- Discover healthy VMGroup members.
- Forward traffic to available backends.
- Balance traffic across healthy VMs.
- Remove unhealthy backends.
- Support route-based traffic forwarding.
- Report backend health.

Koto must run or manage an actual proxy process.

Creating a gateway or service record alone does not route traffic.

Initial gateway support should focus on HTTP and TCP forwarding. Advanced TLS certificate automation and service mesh features are outside this release.

---

## 9. Networking

A network defines connectivity for VMs.

Koto manages the host-side network resources and attaches virtual network devices to Firecracker VMs.

```text
koto network create <name>
koto network ls
koto network inspect <name>
koto network status <name>
koto network update <name>
koto network rm <name>
koto network attach <network> <vm>
koto network detach <network> <vm>
koto network endpoints <name>
```

### Network policies

```text
koto network-policy create <name>
koto network-policy ls
koto network-policy inspect <name>
koto network-policy update <name>
koto network-policy rm <name>
```

### Initial networking capabilities

- VM network interfaces.
- TAP device management.
- Private network ranges.
- VM IP allocation.
- Host-side routing.
- NAT and forwarding.
- Port mappings.
- Network isolation.
- Basic ingress and egress rules.

Koto owns IP allocation and host network configuration. Firecracker provides the virtual network devices.

---

## 10. Images and image storage

Images are reusable VM boot artifacts.

Koto manages image creation, import, export, storage and distribution.

```text
koto image build <name>
koto image ls
koto image inspect <name>
koto image history <name>
koto image tag <source> <target>
koto image pull <image>
koto image push <image>
koto image import <file>
koto image export <image>
koto image remove <image>
koto image prune
koto image sync <image> --cluster <cluster>
```

### Image builds

```text
koto image-build create <name>
koto image-build ls
koto image-build inspect <name>
koto image-build status <name>
koto image-build logs <name>
koto image-build cancel <name>
```

### Image storage responsibilities

- Store image metadata.
- Store kernel and root filesystem artifacts.
- Track image versions.
- Calculate image checksums.
- Validate image compatibility.
- Avoid duplicate image storage.
- Cache images on nodes.
- Distribute images to nodes.
- Track image usage.
- Remove unused image versions safely.

### Internal image operations

Image builds, pulls, imports, exports and distribution can take time.

Koto must manage these as internal asynchronous operations.

Users can inspect their status:

```text
koto operation ls
koto operation inspect <id>
koto operation logs <id>
koto operation cancel <id>
```

These are platform operations, not user-managed queues or workers.

Events must report operation state changes.

---

## 11. Storage and volumes

Volumes provide persistent storage for microVMs.

```text
koto volume create <name>
koto volume ls
koto volume inspect <name>
koto volume status <name>
koto volume attach <name> <vm>
koto volume detach <name> <vm>
koto volume snapshot <name>
koto volume restore <name> <snapshot>
koto volume backup <name>
koto volume rm <name>
```

### Storage classes

```text
koto storageclass create <name>
koto storageclass ls
koto storageclass inspect <name>
koto storageclass update <name>
koto storageclass rm <name>
```

### Storage responsibilities

- Provision VM data volumes.
- Attach and detach block devices.
- Track volume ownership.
- Track volume capacity.
- Support volume snapshots.
- Support volume backups.
- Define storage provisioning policies.
- Prevent unsafe concurrent attachment.

Initial storage should support local host storage.

Shared or distributed storage can be added later.

A local volume must not be treated as available on another node unless Koto has a valid transfer or shared-storage mechanism.

---

## 12. Quotas and resource limits

A quota limits the resources available to a workload or group.

```text
koto quota create <name>
koto quota ls
koto quota inspect <name>
koto quota update <name>
koto quota status <name>
koto quota rm <name>
```

### Supported limits

- Total vCPU allocation.
- Total memory allocation.
- Maximum VM count.
- Maximum VMGroup replica count.
- Optional storage allocation.

Koto must enforce quotas during:

- VM creation.
- VMGroup creation.
- Scaling.
- Deployment rollout.
- Volume provisioning.

Showing a quota is not enough. Koto must reject operations that exceed the configured limits.

---

## 13. Health and recovery

Koto must detect failed VMs, unavailable nodes and unhealthy workloads.

```text
koto health
koto health cluster <name>
koto health node <name>
koto health vm <name>
koto health vmgroup <name>
koto recovery status
koto recovery history
koto recovery retry <id>
```

### Recovery behavior

- Detect VM process exits.
- Detect node disconnections.
- Detect failed health checks.
- Replace failed VMGroup members.
- Reconcile replica counts.
- Report recovery actions.
- Prevent repeated uncontrolled restart attempts.

A node failure must not cause Koto to assume that all VMs on that node have been safely stopped.

Koto must track uncertain VM states before creating replacements.

---

## 14. Observability

Observability provides platform and workload status.

```text
koto metrics
koto metrics cluster <name>
koto metrics node <name>
koto metrics vm <name>
koto metrics vmgroup <name>
koto events
koto events --resource <name>
koto logs
koto logs cluster <name>
koto logs node <name>
koto logs vm <name>
koto logs vmgroup <name>
koto activity
```

### Metrics

- CPU usage.
- Memory usage.
- VM counts.
- Node capacity.
- Cluster capacity.
- Image storage usage.
- Volume usage.
- Network traffic.
- Deployment status.
- Scaling activity.

### Events

Events report important state changes.

Examples:

- VM created.
- VM started.
- VM stopped.
- VM failed.
- Node disconnected.
- Node recovered.
- Image build completed.
- Image import failed.
- Deployment started.
- Deployment completed.
- Rollback completed.
- VMGroup scaled.
- Autoscaler triggered.
- Quota exceeded.
- Volume attached.

### Activity

Activity provides a history of platform operations.

It can include:

- Image operations.
- VM lifecycle operations.
- Deployment operations.
- Node maintenance.
- Scaling operations.
- Volume operations.
- Recovery operations.

Metrics, events and activity are not queues or task workers.

---

## Flags

Flags are not commands. Values are shown in the command text.

| Command | Flags |
|---|---|
| `koto apply` | `-f` |
| `koto diff` | `-f` |
| `koto delete` | `-f` |
| `koto cluster create` | `--node` |
| `koto node add` | `--cluster` |
| `koto node drain` | `--timeout`, `--force` |
| `koto vmgroup create` | `--image`, `--replicas`, `--cpus`, `--memory`, `--network`, `--cluster`, `--node` |
| `koto vmgroup update` | `--image`, `--cpus`, `--memory` |
| `koto vmgroup scale` | `--replicas` |
| `koto vmgroup scale-up` | `--by` |
| `koto vmgroup scale-down` | `--by`, `--drain` |
| `koto vmgroup rollout` | `--image`, `--strategy`, `--batch-size` |
| `koto deployment create` | `--image`, `--group`, `--replicas`, `--cluster` |
| `koto deployment deploy` | `--image`, `--strategy` |
| `koto autoscaler create` | `--group`, `--min`, `--max`, `--target-cpu`, `--target-memory`, `--cooldown` |
| `koto autoscaler update` | `--min`, `--max`, `--target-cpu`, `--target-memory`, `--cooldown` |
| `koto gateway create` | `--port`, `--cluster`, `--protocol` |
| `koto gateway route add` | `--service`, `--group`, `--weight` |
| `koto service create` | `--group`, `--port`, `--protocol` |
| `koto network create` | `--subnet`, `--gateway`, `--driver` |
| `koto image build` | `--file`, `--tag`, `--platform` |
| `koto image pull` | `--platform`, `--verify` |
| `koto image sync` | `--cluster`, `--node` |
| `koto volume create` | `--size`, `--storageclass` |
| `koto volume attach` | `--mount`, `--read-only` |
| `koto quota create` | `--group`, `--cpus`, `--memory`, `--vms`, `--storage` |
| `koto quota update` | `--cpus`, `--memory`, `--vms`, `--storage` |
| `koto operation cancel` | `--force` |
| `koto scale` | `--replicas` |
| `koto scale-up` | `--by` |
| `koto scale-down` | `--by`, `--drain` |

---

## Example: VMGroup resource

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

Apply it:

```text
koto apply -f web-group.yaml
```

Koto creates three VMs and tracks their actual state.

---

## Example: Deployment resource

```yaml
apiVersion: koto.io/v1
kind: Deployment

metadata:
  name: web

spec:
  cluster: prod

  image: web/nginx:v1.0.0

  replicas: 3

  strategy:
    type: rolling
    batchSize: 1

  resources:
    cpu: 2
    memory: 1024MiB

  network:
    name: default

  health:
    enabled: true
```

Apply it:

```text
koto apply -f web-deployment.yaml
```

The deployment controller coordinates the image version, VMGroup state and rollout.

---

## Example: Gateway resource

```yaml
apiVersion: koto.io/v1
kind: Gateway

metadata:
  name: web-gateway

spec:
  cluster: prod

  listeners:
    - port: 80
      protocol: http

  routes:
    - path: /
      service: web
      weight: 100
```

The gateway forwards traffic to the service.

The service discovers healthy VMGroup members and provides a stable backend endpoint.

---

## Example: Autoscaler resource

```yaml
apiVersion: koto.io/v1
kind: Autoscaler

metadata:
  name: web-autoscaler

spec:
  group: web

  minReplicas: 2
  maxReplicas: 10

  metrics:
    cpu:
      target: 70

  cooldown: 60s
```

Apply it:

```text
koto apply -f web-autoscaler.yaml
```

The autoscaler updates the VMGroup desired replica count.

---

## Appendix A: Object model

| Object | Meaning | Owns VMs |
|---|---|---|
| VM (`koto vm`) | One Firecracker microVM | Yes |
| VMGroup (`koto vmgroup`) | Desired count of identical VMs | Yes |
| Deployment | Manages releases and VMGroup updates | No |
| Release | One deployment version | No |
| Autoscaler | Changes VMGroup replica count | No |
| Gateway | External traffic entry point | No |
| Service | Stable endpoint for VMGroup members | No |
| Network | VM network configuration | No |
| NetworkPolicy | Network traffic rules | No |
| Image | Reusable VM boot artifacts | No |
| ImageBuild | Image build operation | No |
| Volume | Persistent VM storage | No |
| StorageClass | Storage provisioning configuration | No |
| Quota | Resource limits | No |
| Node | One host that runs VMs | No |
| Cluster | Group of nodes | No |
| Scheduler | Selects nodes for VM placement | No |
| Operation | Internal asynchronous platform operation | No |

---

## Appendix B: Architecture and ownership

```text
                    Koto CLI / API
                          |
                    Koto Control Plane
                          |
          +---------------+---------------+
          |               |               |
      API Server     Controllers       State Store
                          |
              +-----------+-----------+
              |           |           |
          VMGroup     Deployment   Autoscaler
          Controller  Controller   Controller
              |           |           |
              +-----------+-----------+
                          |
                      Scheduler
                          |
                    Node Selection
                          |
                 +--------+--------+
                 |                 |
              Node A            Node B
                 |                 |
             Node Agent        Node Agent
                 |                 |
             Koto Runtime      Koto Runtime
                 |                 |
             Firecracker       Firecracker
                 |                 |
                KVM               KVM
```

### Component responsibilities

**Control plane**
- Stores desired state.
- Provides the API.
- Runs reconciliation controllers.
- Tracks cluster and node state.
- Coordinates platform operations.

**Scheduler**
- Selects suitable nodes.
- Checks available resources.
- Enforces basic placement rules.

**Node agent**
- Manages local Firecracker processes.
- Manages VM lifecycle.
- Configures local networking.
- Attaches storage.
- Reports local resource usage.

**Image store**
- Stores image artifacts and metadata.
- Manages versions and checksums.
- Provides image distribution to nodes.

**Gateway**
- Runs the proxy and load-balancing processes.
- Discovers service backends.
- Routes external traffic.

**State store**
- Stores desired state, actual state, resource metadata and operation history.
- Supports reliable reconciliation.

---

## Appendix C: Firecracker and Koto responsibility

| Feature | Koto responsibility | Firecracker responsibility |
|---|---|---|
| VM creation | Manage VM lifecycle | Create and run microVM |
| Machine configuration | Select and apply configuration | Configure vCPU and memory |
| Kernel | Manage kernel artifacts | Load guest kernel |
| Root filesystem | Build and manage images | Attach virtual block device |
| Networking | Manage IPs, TAP and routing | Provide virtual network device |
| Storage | Provision and manage volumes | Attach virtual block devices |
| Snapshots | Manage snapshot lifecycle and metadata | Create and restore VM snapshots |
| VMGroup | Maintain replicas | No native VMGroup |
| Cluster | Manage nodes | No cluster management |
| Scheduler | Select nodes | No scheduler |
| Deployment | Manage image releases and rollouts | No deployment controller |
| Autoscaler | Change replica counts | No autoscaler |
| Gateway | Manage proxy and traffic routing | No application gateway |
| Quota | Enforce platform resource limits | No Koto quota system |
| Metrics | Collect and expose platform metrics | Expose runtime information through supported interfaces |

Koto must use the Firecracker API for runtime operations.

Koto must not treat Firecracker API endpoints as orchestration endpoints.

---

## Appendix D: Implementation order

### Phase 1 — Control plane foundation
- API server.
- State store.
- Resource model.
- Apply, get, describe and delete.
- Events.
- Reconciliation.

### Phase 2 — Multi-node foundation
- Cluster management.
- Node registration.
- Node agent.
- Node health.
- Node capacity.
- Scheduler.
- Basic placement.

### Phase 3 — VM orchestration
- VMGroup controller.
- Replica management.
- VM replacement.
- Scaling.
- Recovery.

### Phase 4 — Images and deployments
- Image store.
- Image build operations.
- Image import and export.
- Image distribution.
- Deployment controller.
- Release history.
- Rolling rollout and rollback.

### Phase 5 — Networking and storage
- Networks.
- IP allocation.
- Services.
- Gateways.
- Routing.
- Volumes.
- Storage classes.

### Phase 6 — Platform controls
- Autoscaler.
- Quotas.
- Health checks.
- Recovery controls.
- Metrics.
- Logs.
- Activity history.

### Phase 7 — Web UI integration
- Cluster dashboard.
- Node management.
- VM and VMGroup management.
- Deployment and release management.
- Image management.
- Networking and storage management.
- Metrics and event views.
- Resource settings.

---

## Appendix E: Release boundaries

The following features are required for the initial orchestration engine:

- Cluster and node management.
- Node agent.
- VMGroup controller.
- Basic scheduler.
- Image store.
- Deployment and rollout management.
- Gateway and service routing.
- Basic volume management.
- Resource quotas.
- Metrics, events and logs.
- Desired-state reconciliation.

The following can be added after the initial engine works:

- Advanced placement policies.
- Cross-node volume migration.
- Distributed storage.
- Advanced autoscaling policies.
- Automatic TLS certificate management.
- Advanced network policies.
- Multi-cluster management.
- High availability for the control plane.

**Final design principle:** Koto manages microVMs and their infrastructure. It does not become a general-purpose job, queue or container orchestration platform.
