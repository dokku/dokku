# K3s Scheduler

> [!IMPORTANT]
> New as of 0.33.0

```
scheduler-k3s:annotations:clear <app|--global> [--process-type PROCESS_TYPE] [--resource-type RESOURCE_TYPE] # Clear all annotations for an app or a single process-type/resource-type scope
scheduler-k3s:annotations:set <app|--global> <property> (<value>) [--process-type PROCESS_TYPE] <--resource-type RESOURCE_TYPE> # Set or clear an annotation for a given app/process-type/resource-type combination
scheduler-k3s:annotations:set --replace <app|--global> <key=value> [<key=value> ...] [--process-type PROCESS_TYPE] <--resource-type RESOURCE_TYPE> # Replace the entire annotation map for a given app/process-type/resource-type combination
scheduler-k3s:annotations:report [<app>|--global] [--format stdout|json] [--process-type PROCESS_TYPE] [--resource-type RESOURCE_TYPE] # Displays a scheduler-k3s annotations report for one or more apps
scheduler-k3s:autoscaling-auth:set <app|--global> <trigger> [<--metadata key=value>...] # Set or clear a scheduler-k3s autoscaling keda trigger authentication resource for an app
scheduler-k3s:autoscaling-auth:set --replace <app|--global> <trigger> <--metadata key=value> [<--metadata key=value>...] # Replace the entire metadata map for a scheduler-k3s autoscaling keda trigger authentication resource
scheduler-k3s:autoscaling-auth:report [<app>|--global] [--format stdout|json] [--include-metadata] # Displays a scheduler-k3s autoscaling auth report for one or more apps
scheduler-k3s:charts:clear <chart> # Clear all chart-specific helm values for a chart
scheduler-k3s:charts:disable <chart> # Stop installing and upgrading an optional chart
scheduler-k3s:charts:enable <chart> # Install and upgrade an optional chart
scheduler-k3s:charts:report [<chart>] [--format stdout|json] # Displays a scheduler-k3s chart override report
scheduler-k3s:charts:set <chart-name.property> (<value>) # Set or clear a chart-specific helm value
scheduler-k3s:charts:set --replace <chart> <property=value> [<property=value> ...] # Replace the entire helm value override map for a chart
scheduler-k3s:cluster:add [--profile PROFILE] [--role ROLE] [--insecure-allow-unknown-hosts] [--server-ip SERVER_IP] [--taint-scheduling] [--kubelet-args KUBELET_ARGS] <ssh://user@host:port> # Adds a server node to a Dokku-managed cluster
scheduler-k3s:cluster:list [--format json|stdout] # Lists all nodes in a Dokku-managed cluster
scheduler-k3s:cluster:remove [--force] [--insecure-allow-unknown-hosts] [node-id] # Removes client node to a Dokku-managed cluster
scheduler-k3s:ensure-charts [--force] [--charts CHART_NAMES] [--allow-downgrade] # Ensures the k3s charts are installed
scheduler-k3s:initialize [--server-ip SERVER_IP] [--ingress-class INGRESS_CLASS] [--taint-scheduling] [--kubelet-args KUBELET_ARGS] [--k3s-version K3S_VERSION] [--skip-version-check] # Initializes a cluster
scheduler-k3s:labels:clear <app|--global> [--process-type PROCESS_TYPE] [--resource-type RESOURCE_TYPE] # Clear all labels for an app or a single process-type/resource-type scope
scheduler-k3s:labels:set <app|--global> <property> (<value>) [--process-type PROCESS_TYPE] <--resource-type RESOURCE_TYPE> # Set or clear a label for a given app/process-type/resource-type combination
scheduler-k3s:labels:set --replace <app|--global> <key=value> [<key=value> ...] [--process-type PROCESS_TYPE] <--resource-type RESOURCE_TYPE> # Replace the entire label map for a given app/process-type/resource-type combination
scheduler-k3s:labels:report [<app>|--global] [--format stdout|json] [--process-type PROCESS_TYPE] [--resource-type RESOURCE_TYPE] # Displays a scheduler-k3s labels report for one or more apps
scheduler-k3s:node-sysctls:clear [--global|--profile PROFILE] # Clear all node-level kernel sysctls for unprofiled nodes or a single node profile
scheduler-k3s:node-sysctls:set <sysctl> (<value>) [--global|--profile PROFILE] # Set or clear a node-level kernel sysctl for unprofiled nodes or a single node profile
scheduler-k3s:node-sysctls:set --replace <sysctl=value> [<sysctl=value> ...] [--global|--profile PROFILE] # Replace the entire node-level kernel sysctl map for unprofiled nodes or a single node profile
scheduler-k3s:node-sysctls:report [--format stdout|json] [--stored] [--global|--profile PROFILE] # Displays the node-level kernel sysctls for each scope
scheduler-k3s:preview <app> [--context N] [--show-secrets] [--show-secrets-decoded] # Displays a diff between the current and next deployment for an app
scheduler-k3s:profiles:add <profile> [--role ROLE] [--insecure-allow-unknown-hosts] [--taint-scheduling] [--kubelet-args KUBELET_ARGS] # Adds a node profile to the k3s cluster
scheduler-k3s:profiles:list [--format json|stdout] # Lists all node profiles in the k3s cluster
scheduler-k3s:profiles:remove <profile> # Removes a node profile from the k3s cluster
scheduler-k3s:report [<app>|--global] [--format stdout|json] [<flag>] # Displays a scheduler-k3s report for one or more apps
scheduler-k3s:set <app|--global> <property> (<value>) # Set or clear a scheduler-k3s property for an app or globally
scheduler-k3s:show-kubeconfig # Displays the kubeconfig for remote usage
scheduler-k3s:uninstall # Uninstalls k3s from the Dokku server
scheduler-k3s:upgrade [--k3s-version K3S_VERSION] [--no-wait] [--timeout DURATION] [--skip-version-check] # Upgrades k3s on every node of a Dokku-managed cluster
```

> [!NOTE]
> The k3s plugin replaces the external [scheduler-kubernetes](https://github.com/dokku/dokku-scheduler-kubernetes) plugin. Users can continue to use the external plugin as necessary, but all future development will occur on the official core k3s plugin.

For multi-server support, Dokku provides the ability for users to setup a K3s cluster. As with all schedulers, it is set on a per-app basis. The scheduler can currently be overridden by running the following command:

```shell
dokku scheduler:set node-js-app selected k3s
```

As it is the default, unsetting the `selected` scheduler property is also a valid way to reset the scheduler.

```shell
dokku scheduler:set node-js-app k3s
```

## Usage

> [!IMPORTANT]
> The k3s plugin requires usage of a docker registry to store deployed image artifacts. See the [registry documentation](/docs/advanced-usage/registry-management.md) for more details on how to configure a registry.

### Initializing a cluster

> [!WARNING]
> This command must be run as root

Clusters can be initialized via the `scheduler-k3s:initialize` command. This will start a k3s cluster on the Dokku node itself.

```shell
dokku scheduler-k3s:initialize
```

Dokku pins the k3s release that is installed, so every new cluster starts from a version that the bundled helm charts have been checked against. The pinned version is tracked in [`plugins/scheduler-k3s/dependencies.json`](https://github.com/dokku/dokku/blob/master/plugins/scheduler-k3s/dependencies.json) and is bumped as new k3s releases come out. A different k3s release can be installed by passing its release tag to the `--k3s-version` flag:

```shell
dokku scheduler-k3s:initialize --k3s-version v1.35.11+k3s1 --ingress-class nginx
```

The k3s version must be a k3s release tag, such as `v1.35.11+k3s1`. Before anything is installed, `scheduler-k3s:initialize` checks that the release exists by requesting its `sha256sum-<arch>.txt` file from the k3s GitHub releases, the first file the k3s installer downloads. When GitHub cannot be reached, such as on servers that install k3s from a mirror, pass `--skip-version-check` to skip this check. The format of the version is still checked.

```shell
dokku scheduler-k3s:initialize --k3s-version v1.35.11+k3s1 --ingress-class nginx --skip-version-check
```

Nodes added later via `scheduler-k3s:cluster:add` join at the lowest Kubernetes version running on a Ready server node, so a cluster stays on a single k3s release until it is upgraded with `scheduler-k3s:upgrade`. See [Upgrading k3s](#upgrading-k3s) for details.

The default ingress class requires Kubernetes 1.37 or newer, so `--ingress-class nginx` or `--ingress-class traefik` must be passed when installing an older k3s release.

Installing an older k3s release may cause some charts to be installed at an older version that supports it. If a chart has no version that supports the requested release, `scheduler-k3s:initialize` fails before installing k3s, naming each such chart and the Kubernetes versions it requires. Only the charts that would be installed are checked, so a chart disabled with `scheduler-k3s:charts:disable`, an optional chart that is not enabled, and the ingress chart that `--ingress-class` does not select do not fail the command. The command also fails before installing k3s when a chart that would be installed requires a chart that is disabled, such as `keda-add-ons-http` enabled while `keda` is disabled, or when the chart overrides of a chart that would be installed cannot be applied, such as two overrides where one sets a parent of the other. See [Customizing Helm Chart Properties](#customizing-helm-chart-properties) for how chart versions are selected.

Initializing a cluster downloads and installs a number of components, many of which are served from GitHub releases. To ride out transient download errors, the apt package installs, the k3s installer download and run, the system manifests, the helm chart downloads, and the helper command downloads are each retried up to 5 times with exponential backoff before the command fails.

By default, the k3s installation can run both app and system workloads. For clusters where app workloads are run on distinct worker nodes, initialize the cluster with the `--taint-scheduling` flag, which will allow _only_ Critical cluster components on the k3s control-plane nodes.

```shell
dokku scheduler-k3s:initialize --taint-scheduling
```

By default, Dokku will attempt to auto-detect the IP address of the server. In cases where the auto-detected IP address is incorrect, an override may be specified via the `--server-ip` flag:

```shell
dokku scheduler-k3s:initialize --server-ip 192.168.20.15
```

By default, traffic is routed by Traefik through the [Gateway API](https://gateway-api.sigs.k8s.io/). To use a different ingress controller, set the `--ingress-class` flag. See [Choosing an ingress class](#choosing-an-ingress-class) for the supported values.

```shell
dokku scheduler-k3s:initialize --ingress-class nginx
```

Kubelet flags for the initial server node can be supplied by passing `--kubelet-args` with a comma-separated `key=value` list. This is the only way to configure the kubelet on the node created by `scheduler-k3s:initialize`, as that node never passes through `scheduler-k3s:cluster:add`. Some arguments must be [removed before upgrading to Kubernetes 1.37](#removing-unsupported-kubelet-arguments).

```shell
dokku scheduler-k3s:initialize \
  --kubelet-args allowed-unsafe-sysctls=net.ipv6.conf.all.disable_ipv6
```

Multiple kubelet arguments can be specified in the same call by separating them with commas.

```shell
dokku scheduler-k3s:initialize \
  --kubelet-args allowed-unsafe-sysctls=net.ipv6.conf.all.disable_ipv6,max-pods=150
```

### Choosing an ingress class

The global `ingress-class` property selects the ingress controller that routes traffic to apps, and the Kubernetes resources that Dokku creates for an app's domains.

| Ingress class | Controller | Resources |
| --- | --- | --- |
| `traefik-gateway` (default) | [Traefik](https://doc.traefik.io/traefik/) | Gateway API |
| `nginx-gateway` | [NGINX Gateway Fabric](https://docs.nginx.com/nginx-gateway-fabric/) | Gateway API |
| `envoy-gateway` | [Envoy Gateway](https://gateway.envoyproxy.io/) | Gateway API |
| `traefik` | [Traefik](https://doc.traefik.io/traefik/providers/kubernetes-crd/) | `IngressRoute` |
| `nginx` | [ingress-nginx](https://github.com/kubernetes/ingress-nginx) | `Ingress` |

The `traefik-gateway`, `nginx-gateway` and `envoy-gateway` classes are new as of 0.39.0. They route traffic through a `Gateway` named `dokku` in the namespace of the controller, which Dokku installs as the `dokku-gateway` helm release. Each app gets `ListenerSet` and `HTTPRoute` resources in its own namespace.

On the `nginx` ingress class, properties set by the `nginx` plugin are respected, either by turning them into annotations or creating a custom server/location snippet that the `ingress-nginx` project can use. A `ps:restart` is required after changing nginx properties in order to have them apply to running resources. Every other ingress class ignores these properties, including `nginx-gateway`, and the `nginx:access-logs`, `nginx:error-logs` and `nginx:show-config` commands do not support them.

#### Gateway API requirements

On a Dokku-managed k3s cluster, the Gateway API ingress classes require Kubernetes 1.37 or newer, as k3s bundles the [Gateway API CRDs](#gateway-api-crds) from that version on. Every node must run Kubernetes 1.37 or newer, and the CRDs must be installed. `scheduler-k3s:initialize`, `scheduler-k3s:ensure-charts` and `scheduler-k3s:upgrade` fail when the requirements are not met, before any chart is changed.

See [Interacting with an external Kubernetes cluster](#interacting-with-an-external-kubernetes-cluster) for the requirements on external clusters.

#### Switching the ingress class

To switch an existing cluster to another ingress class, set the property, install the new controller, and then redeploy every app:

```shell
dokku scheduler-k3s:set --global ingress-class traefik-gateway
dokku scheduler-k3s:ensure-charts
dokku ps:rebuild --all
```

When the cluster runs a Kubernetes version older than 1.37, run `scheduler-k3s:upgrade` before setting a Gateway API ingress class, as the upgrade does not start while one is set.

> [!WARNING]
> Apps are not reachable from the moment `scheduler-k3s:ensure-charts` removes the old ingress controller until they are redeployed. Apps stay reachable when switching from `traefik` to `traefik-gateway`, as both use the same Traefik installation.

Deploying an app after setting the property but before running `scheduler-k3s:ensure-charts` fails, as the new controller is not installed yet.

Route paths set with `proxy:route:set` are validated more strictly by the Gateway API. A deploy fails before the build when a path contains a `.` or `..` segment, an encoded slash (`%2F`), or a `%` that is not followed by two hexadecimal digits.

### Adding nodes to the cluster

> [!WARNING]
> The `dokku` user _must_ be able to ssh onto the server in order to connect nodes to the cluster. The remote user must be root or have sudo enabled, or the install will fail.

When adding a node, the remote apt package installs, the k3s installer download, and the k3s installer run are each retried up to 5 times with exponential backoff before the command fails.

The command refuses to add a node while a [k3s upgrade](#upgrading-k3s) is in progress, which is the case while the `dokku-k3s-server` or `dokku-k3s-agent` upgrade Plan exists, as the upgrade would not upgrade the new node. Finish the upgrade by re-running `scheduler-k3s:upgrade` first. It also checks over ssh whether `/usr/local/bin/k3s` already exists on the host, and refuses to install k3s again, as that would register the host a second time under a new node name. Remove the existing node with `scheduler-k3s:cluster:remove`, or uninstall k3s from the host with `/usr/local/bin/k3s-uninstall.sh` or `/usr/local/bin/k3s-agent-uninstall.sh`, before adding it again.

The node joins as a worker unless the `--role` flag or the role of the node profile passed with `--profile` says otherwise. The `--role` flag takes precedence over the profile's role.

#### Adding a worker node

Nodes that run app workloads can be added via the `scheduler-k3s:cluster:add` command. This will ssh onto the specified server, install k3s, and join it to the current Dokku node in worker mode. Workers are typically used to run app workloads.

```shell
dokku scheduler-k3s:cluster:add  ssh://root@worker-1.example.com
```

Per-node kubelet flags can be supplied by passing `--kubelet-args` with a comma-separated `key=value` list. This is useful for tuning scheduler capacity or enforcing cluster-wide defaults at the node level. Some arguments must be [removed before upgrading to Kubernetes 1.37](#removing-unsupported-kubelet-arguments).

```shell
dokku scheduler-k3s:cluster:add \
  --kubelet-args allowed-unsafe-sysctls=net.ipv6.conf.all.disable_ipv6 \
  ssh://root@worker-1.example.com
```

Multiple kubelet arguments can be specified in the same call by separating them with commas. The following example enables IPv4 forwarding while also increasing the pod density on the worker.

```shell
dokku scheduler-k3s:cluster:add \
  --kubelet-args allowed-unsafe-sysctls=net.ipv6.conf.all.disable_ipv6,max-pods=150 \
  ssh://root@worker-2.example.com
```

If the server isn't in the `known_hosts` file, the connection will fail. This can be bypassed by setting the `--insecure-allow-unknown-hosts` flag:

```shell
dokku scheduler-k3s:cluster:add --insecure-allow-unknown-hosts ssh://root@worker-1.example.com
```

By default, Dokku will attempt to auto-detect the IP address of the Dokku server for the remote server to connect to. In cases where the auto-detected IP address is incorrect, an override may be specified via the `--server-ip` flag:

```shell
dokku scheduler-k3s:cluster:add --server-ip 192.168.20.15 ssh://root@worker-1.example.com
```

#### Adding a server node

> [!NOTE]
> Only the initial Dokku server will be properly configured for push deployment, and should be considered your git remote. Additional server nodes are for ensuring high-availability of the K3s etcd state. Ensure this server is properly backed up and restorable or deployments will not work.

Server nodes are typically used to replicate the cluster state, and it is recommended to have an odd number of nodes spread across several availability zones (datacenters in close proximity within a region). This allows for higher availability in the event of a cluster failure. Server nodes run control-plane services such as the traefik load balancer and the etcd backing store.

Server nodes can also be added with the `scheduler-k3s:cluster:add` command by specifying `--role server`. This will ssh onto the specified server, install k3s, and join it to the current Dokku node in server mode.

```shell
dokku scheduler-k3s:cluster:add  --role server ssh://root@server-1.example.com
```

Server nodes allow any workloads to be scheduled on them by default, in addition to the control-plane, etcd, and the scheduler itself. To avoid app workloads being scheduled on your control-plane, use the `--taint-scheduling` flag:

```shell
dokku scheduler-k3s:cluster:add --role server --taint-scheduling ssh://root@server-1.example.com
```

If the server isn't in the `known_hosts` file, the connection will fail. This can be bypassed by setting the `--insecure-allow-unknown-hosts` flag:

```shell
dokku scheduler-k3s:cluster:add --role server --insecure-allow-unknown-hosts ssh://root@server-1.example.com
```

By default, Dokku will attempt to auto-detect the IP address of the Dokku server for the remote server to connect to. In cases where the auto-detected IP address is incorrect, an override may be specified via the `--server-ip` flag:

```shell
dokku scheduler-k3s:cluster:add --role server --server-ip 192.168.20.15 ssh://root@server-1.example.com
```

#### Changing the network interface

When attaching an worker or server node, the K3s plugin will look at the IP associated with the `eth0` interface and use that to connect the new node to the cluster. To change this, set the `network-interface` property to the appropriate value.

```shell
dokku scheduler-k3s:set --global network-interface eth1
```

#### Removing a node

Nodes added via `scheduler-k3s:cluster:add` can be removed with the `scheduler-k3s:cluster:remove` command, which takes the node name shown by `scheduler-k3s:cluster:list`.

```shell
dokku scheduler-k3s:cluster:remove ip-10-0-0-2-abcdef1234
```

The command is refused while an upgrade Job of [`scheduler-k3s:upgrade`](#upgrading-k3s) is running. Otherwise, the node is removed in the following order:

1. The command checks over ssh, with the same host key and sudo settings as the uninstall, that `/usr/local/bin/k3s-uninstall.sh` can be run on the node. When the check fails, such as when the host is unreachable, its host key is unknown or sudo asks for a password, the command fails before the node is changed.
2. The command checks that no pod on the node mounts a hostPath PersistentVolume that is not pinned to a node, as the drain would start such a pod on another node with an empty directory. When one does, the command fails before the node is changed, naming each pod and PersistentVolume. Redeploy the app first, so that its volume is pinned to the node, or pass `--force` to remove the node anyway. The command also fails before the node is changed while a hostPath PersistentVolume bound to a claim is pinned to the node alone, by a required node affinity whose every term has the same single-value `kubernetes.io/hostname` label or `metadata.name` field requirement naming that node, whether or not a pod mounts it, as pods using it could not start on another node and its data would stay on the removed host. A bound hostPath PersistentVolume that is not `ReadWriteMany` or `ReadOnlyMany` and whose node affinity selects the node among others, by listing its `kubernetes.io/hostname` label or its name in any term, fails the command the same way, whether or not a pod mounts it, as its data may be on the removed host. Move the data to another node and recreate the storage entry first, or pass `--force` to remove the node anyway. A pod on the node that mounts a bound hostPath PersistentVolume whose node affinity does not name a single node, such as one selecting a custom node label, fails the command the same way, as the drain could start the pod on another node that the affinity selects, with an empty directory. `ReadWriteMany` and `ReadOnlyMany` volumes are not checked for this, as their path is expected to be shared between nodes. See [persistent storage](/docs/advanced-usage/persistent-storage.md) for how hostPath volumes are pinned.
3. The node is cordoned, so no new pods are scheduled on it.
4. The node is drained: its pods are evicted, ignoring DaemonSet pods and deleting `emptyDir` data. The drain gives up after 5 minutes.
5. The node is deleted from the cluster.
6. k3s is uninstalled on the node over ssh.
7. The node is deleted again, as a running k3s re-registers it until it is stopped.

If the drain fails, such as when a PodDisruptionBudget does not allow a pod to be evicted or a pod has no controller, the node is uncordoned and the command fails, leaving the cluster as it was. A node that was already cordoned before the command stays cordoned. If the ssh uninstall fails, the command fails after the node was deleted. Clean up the host by hand, as the node may re-register itself, schedulable, until k3s is stopped there.

The command refuses to remove a node whose `dokku.com/remote-host` annotation is shared with another node, as uninstalling k3s from the host would also remove the other node. It also refuses a node without the annotation, such as one left behind by a `scheduler-k3s:cluster:add` that failed or was interrupted after the node registered itself. With `--force`, both are removed from the cluster without the ssh uninstall, and k3s must be removed from the host by hand. The node of the Dokku host itself is never removed.

A host that is no longer reachable, or whose pods cannot be drained, can be removed with the `--force` flag. This skips the ssh check, only warns about running `scheduler-k3s:upgrade` Jobs, about pods mounting hostPath PersistentVolumes that are not pinned to a node or whose node affinity does not name a single node, and about hostPath PersistentVolumes pinned to the node or whose node affinity selects it among others, deletes pods rather than evicting them, including pods without a controller, so that a PodDisruptionBudget does not hold the drain, does not wait for pods that are already terminating, such as those on a `NotReady` node, continues when the drain fails, and skips the ssh uninstall. Stop k3s on the host if it is still running, as the node may otherwise re-register itself.

```shell
dokku scheduler-k3s:cluster:remove --force ip-10-0-0-2-abcdef1234
```

The ssh connection checks the host key of the node in the following order:

1. When the `--insecure-allow-unknown-hosts` flag is passed, host key checking is skipped.
2. Otherwise, the `dokku.com/insecure-allow-unknown-hosts` annotation that `scheduler-k3s:cluster:add` records on the node decides, based on whether the node was added with `--insecure-allow-unknown-hosts` (directly or via its profile).
3. Otherwise, host key checking is skipped, as it was for every node before the annotation existed. The node profile of such a node is not consulted, as `scheduler-k3s:cluster:add` may have overridden its setting.

```shell
dokku scheduler-k3s:cluster:remove --insecure-allow-unknown-hosts ip-10-0-0-2-abcdef1234
```

A node holding the data of a [hostPath-backed storage entry](#persistent-storage) pinned to it cannot be replaced by another node, and `scheduler-k3s:cluster:remove` refuses to remove it without `--force`. Move the data to another node and recreate the storage entry before removing the node.

#### Removing the bundled traefik from server nodes

Server nodes added via `scheduler-k3s:cluster:add --role server` before Dokku 0.39.0 were joined without disabling the traefik bundled with k3s. Each such server re-applies the bundled `traefik` and `traefik-crd` HelmCharts in the `kube-system` namespace every time k3s starts. When the `ingress-class` is `traefik`, the bundled charts fail to install, and when it is `nginx`, the bundled traefik is installed and contends with ingress-nginx for ports 80 and 443. Check whether the cluster has them with:

```shell
kubectl -n kube-system get helmcharts.helm.cattle.io traefik traefik-crd
```

First, check which helm release owns the `traefik.io` CRDs:

```shell
kubectl get crd ingressroutes.traefik.io -o jsonpath='{.metadata.annotations.meta\.helm\.sh/release-name}'
```

If the output is `traefik-crd` and IngressRoutes or Middlewares are in use, detach the CRDs from the bundled release first, as deleting that release would otherwise delete the CRDs along with every IngressRoute and Middleware:

```shell
kubectl -n kube-system annotate helmcharts.helm.cattle.io traefik-crd helmcharts.helm.cattle.io/unmanaged=true
kubectl -n kube-system delete helmcharts.helm.cattle.io traefik-crd --wait=false
kubectl -n kube-system patch helmcharts.helm.cattle.io traefik-crd --type=merge -p '{"metadata":{"finalizers":null}}'
kubectl -n kube-system delete secret -l owner=helm,name=traefik-crd
```

Then, on each server node added via `scheduler-k3s:cluster:add`, one at a time, add `'--disable' 'traefik'` to the `ExecStart` arguments in `/etc/systemd/system/k3s.service` and restart k3s. k3s deletes the bundled charts once no server applies them.

```shell
systemctl daemon-reload
systemctl restart k3s
```

Server nodes added by this release of Dokku or later are joined with `--disable traefik` and need no cleanup.

#### Changing access to the kubeconfig

The kubeconfig in `/etc/rancher/k3s/k3s.yaml` gives full access to the cluster. On the Dokku server, only root and the `dokku` group can read it, and on server nodes added via `scheduler-k3s:cluster:add --role server`, only root can. On server nodes set up before Dokku 0.39.0, every local user can read it. Upgrading Dokku or k3s does not change this. To change it, first run the following on the Dokku server:

```shell
chown root:dokku /etc/rancher/k3s /etc/rancher/k3s/k3s.yaml
chmod 2755 /etc/rancher/k3s
chmod 0640 /etc/rancher/k3s/k3s.yaml
```

On every other server node, run the following instead:

```shell
chmod 0600 /etc/rancher/k3s/k3s.yaml
```

k3s sets the mode again each time it starts. On each server node, change the `'0644'` value that follows `'--write-kubeconfig-mode'` in `/etc/systemd/system/k3s.service` to `'0640'` on the Dokku server and to `'0600'` on the others. Then reload systemd, so that the new mode is used the next time k3s starts:

```shell
systemctl daemon-reload
```

This does not undo earlier use of the file. If someone else may have read it, see [Replacing a cluster someone else had access to](#replacing-a-cluster-someone-else-had-access-to).

#### Changing the cluster token

Nodes join the cluster with the token stored in the `token` property. k3s reads it from `K3S_TOKEN` in `/etc/systemd/system/k3s.service.env`, which only root can read. On nodes set up before Dokku 0.39.0, the Dokku server included, the token is a `--token` argument in `/etc/systemd/system/k3s.service` instead. Upgrading Dokku or k3s does not change this, so follow the steps below on such a cluster, which also replace the token.

> [!WARNING]
> Finish all steps in one go. Until a node has the new token, k3s cannot start again on it, for example after a reboot or during `scheduler-k3s:upgrade`. When this leaves too few running server nodes, such as one of two, the whole cluster stops responding until the remaining nodes have the new token. Do not add nodes until all steps are done.

First, make sure that every node is `Ready`, and note the current token:

```shell
dokku scheduler-k3s:report --global --scheduler-k3s-global-token
```

Then create a new token without backslashes or whitespace, change it in the cluster from the Dokku server, and store it in Dokku. Keep a record of the old token, as restoring an etcd snapshot taken before the change needs it. The commands show the tokens in the process list while they run, so run them while no untrusted user is logged in.

```shell
openssl rand -hex 32
k3s token rotate --token OLD_TOKEN --new-token NEW_TOKEN
dokku scheduler-k3s:set --global token NEW_TOKEN
```

Next, on every node, workers included, starting with the Dokku server and one node at a time:

1. In `/etc/systemd/system/k3s.service`, remove the `'--token'` argument and the value that follows it, if they are there.
2. In `/etc/systemd/system/k3s.service.env`, set `K3S_TOKEN='NEW_TOKEN'`, replacing an existing `K3S_TOKEN` line. Keep the mode of the file at `0600`.
3. Restart k3s, and wait until the node is `Ready` before going on to the next one:

```shell
systemctl daemon-reload
systemctl restart k3s
```

A server accepts the old token until it is restarted.

Changing the token stops new nodes from joining with the old one, but does not undo earlier use of it. The token gives access to the private keys of the cluster's certificate authorities, and changing it does not replace those keys. If someone else may have had the old token, see [Replacing a cluster someone else had access to](#replacing-a-cluster-someone-else-had-access-to).

#### Replacing a cluster someone else had access to

The kubeconfig and the cluster token both give full access to the cluster. This includes running privileged pods on any node, which can change everything on that server. If someone you do not trust may have had either of them, do not trust any server of the cluster, the Dokku server included:

1. Set up new servers, install Dokku on them, and create a new cluster with `scheduler-k3s:initialize`. It generates a new token unless the `token` property is set, so do not set it to the old one. Do not reuse the old servers without reinstalling them.
2. Move the apps to the new cluster. Deploy them from a source you trust, set their configuration again, and check any data you copy for changes. Do not use [`backup:import`](/docs/advanced-usage/backup-recovery.md) with an archive from the old Dokku server. Even with `--app`, it also restores the old cluster token and the ssh keys that can run Dokku commands, and by default installs the plugins recorded in the archive.
3. Replace every credential that was on the old servers or in the old cluster, such as those of apps, registries and databases, and the ssh key that Dokku uses for `scheduler-k3s:cluster:add`. Remove the old key from every server that accepts it.

Changing the token or the access to the kubeconfig, or removing an unknown node, is not enough. Certificates that were issued earlier keep working, and a removed node can register itself again with the one it has. The default procedure for [replacing the certificate authorities](https://docs.k3s.io/cli/certificate) does not help either, as the cluster keeps trusting the old ones.

### Node Profiles

Node profiles capture repeatable `scheduler-k3s:cluster:add` options so you can join multiple nodes with identical settings. A profile name can be specified for the `scheduler-k3s:cluster:add` command via the  `--profile <name>` flag. Any flags passed directly to `scheduler-k3s:cluster:add` override the stored values for that run.

#### Listing profiles

Display stored profiles to understand which roles and behaviors will be used.

```shell
dokku scheduler-k3s:profiles:list
```

```
name            role
awesome-profile worker
```

This command also takes an optional `--format` flag to specify a format for the output. Options include `json` and `stdout`

#### Adding profiles

Create or update a profile that defines how new nodes should be prepared before joining the cluster.

```shell
dokku scheduler-k3s:profiles:add edge-workers \
  --role worker \
  --insecure-allow-unknown-hosts \
  --kubelet-args 'protect-kernel-defaults=true,eviction-hard=memory.available<200Mi'
```

Profile names must be lowercase alphanumeric, may include internal dashes, cannot start/end with a dash, and must be ≤26 characters. The limit is not arbitrary: the name becomes part of the helm release backing that profile's [non-namespaced sysctls](#non-namespaced-sysctls), and helm caps a release name at 53 characters. Other than the `--server-ip` flag, all flags used for `scheduler-k3s:cluster:add` are valid for the `scheduler-k3s:profiles:add` command.

#### scheduler-k3s:profiles:remove

Delete a profile once it’s no longer required.

```shell
dokku scheduler-k3s:profiles:remove edge-workers
```

Removal deletes the stored definition and the profile's stored [non-namespaced sysctls](#non-namespaced-sysctls), and uninstalls the helm release of the profile's sysctls DaemonSet. The command refuses to remove a profile while any node carries its `dokku.com/node-profile` label, listing those nodes, as they would otherwise be excluded from the global [non-namespaced sysctls](#non-namespaced-sysctls) without being covered by any profile. Remove those nodes with `scheduler-k3s:cluster:remove` first. The command holds the same lock as `scheduler-k3s:cluster:add` while it checks and removes the profile, so a node cannot join with the profile in between, and when the cluster can be reached, it is refused while an [upgrade Job](#upgrading-k3s) is running. The node label check is skipped when no kubeconfig exists, such as before `scheduler-k3s:initialize` runs, and the command fails before anything is removed when a kubeconfig exists but the Kubernetes API cannot be reached.

#### The node profile label

When a node joins via `scheduler-k3s:cluster:add --profile <name>`, Dokku labels it with `dokku.com/node-profile=<name>`. This makes a profile selectable after the fact, whether via `kubectl`, a `nodeSelector`, or a node affinity rule.

```shell
kubectl get nodes -L dokku.com/node-profile
```

Nodes added without `--profile` are not labeled, as an empty label value would be indistinguishable from a profile literally named the empty string.

Two limits are worth knowing before relying on this label:

- The server node never carries it. That node is created by `scheduler-k3s:initialize` and never passes through `scheduler-k3s:cluster:add`, so no profile is ever associated with it.
- Nodes that joined before this label existed are not backfilled. Use `kubectl label node <node> dokku.com/node-profile=<name>` to set it on an existing node.

### Upgrading k3s

The `scheduler-k3s:upgrade` command upgrades k3s on every node of a Dokku-managed k3s cluster to the k3s release pinned by Dokku, the same release `scheduler-k3s:initialize` installs.

```shell
dokku scheduler-k3s:upgrade
```

A different release can be selected by passing its release tag to the `--k3s-version` flag. k3s cannot be downgraded, so the command fails when any node already runs a newer release than the selected one.

```shell
dokku scheduler-k3s:upgrade --k3s-version v1.36.7+k3s1
```

Nodes are upgraded by the [system-upgrade-controller](https://github.com/rancher/system-upgrade-controller) that Dokku installs on every k3s cluster, through two upgrade Plans in the `system-upgrade` namespace, `dokku-k3s-server` and `dokku-k3s-agent`. Kubernetes only supports upgrading one minor version at a time, so a cluster more than one minor version behind is upgraded in steps, one minor version at a time, through the newest non-prerelease release of each minor version in between that was published no later than the month of the step after it. Each step upgrades the server nodes one at a time, then the agent nodes. Before each step, the helm charts are upgraded to the newest version the running Kubernetes version supports, and after the last step, the upgrade Plans are deleted and the charts are upgraded to the newest version the new Kubernetes version supports, so they come off any fallback versions. The node sysctls DaemonSets are also re-rendered at the end of the upgrade.

The command refuses to run, before anything is changed, when:

- The cluster is not a Dokku-managed k3s cluster, such as when `kubeconfig-path` points at another cluster. Upgrade such clusters with their own tooling.
- The `system-upgrade` namespace holds upgrade Plans not managed by Dokku, such as Plans created by Rancher or by hand, as two controllers would fight over the node versions.
- A node is `NotReady` or being deleted. Fix the node, or remove a dead host with `scheduler-k3s:cluster:remove --force`. The only exception is a node restarting because of an upgrade Dokku started earlier.
- A node runs a newer release than the selected one, or an earlier, interrupted upgrade targeted a newer release. In the latter case, re-run the command with `--k3s-version` set to the release the error names.
- A step, or a release running on a node, was published in a later month than the release it moves to. The k3s upgrade image refuses to move to a binary built in an earlier month than the running one, so pass a newer release with `--k3s-version`.
- Any helm chart cannot be carried from its installed version to the selected version. The chart preflight described in [Customizing Helm Chart Properties](#customizing-helm-chart-properties) runs once for every Kubernetes version the upgrade passes through, starting from the chart versions the previous step leaves behind. A chart that is not installed and has no version supporting an intermediate Kubernetes version is installed once a step supports it, and only fails the command when the selected release cannot install it. Every enabled chart whose release is left in a pending state fails the command, even when the chart is only upgraded at a later step. The ingress chart that the `ingress-class` property does not select is not checked.
- The `ingress-class` property is set to a [Gateway API ingress class](#gateway-api-requirements) while a node runs a Kubernetes version older than 1.37. Set it to `nginx` or `traefik`, upgrade, and then switch.
- The helm release of a [node sysctls](#non-namespaced-sysctls) scope that still has sysctls is left in a pending state, as the node sysctls DaemonSets are re-rendered at the end of the upgrade. The error names the `helm rollback` or `helm uninstall` command that clears it.

The build month check approximates the build date of each release with the month its GitHub release was published, while the k3s upgrade image compares the build dates of the binaries. A target release built at the end of one month and published early in the next can pass the check and still be refused by the upgrade image when the running release was built in that next month. An upgrade Job then fails, and the error notes that k3s-upgrade refuses a binary built in an earlier month than the running one. Re-run the command with `--k3s-version` set to a release published in a later month.

Before anything is changed, the command also checks that the `rancher/k3s-upgrade` image of every step exists on Docker Hub and reads the GitHub release of every step and running release. GitHub limits unauthenticated API requests to 60 an hour, so set `GITHUB_TOKEN` to a GitHub token when the command hits that limit. As Dokku only forwards some environment variables to the `dokku` user, the variable must be preserved with `DOKKU_PRESERVE_ENV`:

```shell
DOKKU_PRESERVE_ENV=GITHUB_TOKEN GITHUB_TOKEN=ghp_example dokku scheduler-k3s:upgrade
```

On servers that cannot reach GitHub or Docker Hub, such as air-gapped clusters using a mirrored registry, pass `--skip-version-check` to skip every check that needs network access. Intermediate minor versions are then taken from the `latest` release of each k3s release channel, so an air-gapped cluster more than one minor version behind should be upgraded one minor version at a time with `--k3s-version`. The version format and ordering checks still run. Every chart and bundled manifest the upgrade needs is downloaded while the upgrade is validated, so a network failure cannot stop the upgrade between two k3s versions, unless the charts to install change during the upgrade, such as after `scheduler-k3s:charts:enable`. Each node still pulls the `rancher/k3s-upgrade` image and the container images of the upgraded charts.

By default, the command waits for every phase of the upgrade to finish, allowing each phase 30 minutes. The time allowed for each phase can be changed with the `--timeout` flag:

```shell
dokku scheduler-k3s:upgrade --timeout 1h
```

With the `--no-wait` flag, the command returns once the upgrade Plans are applied, and does not upgrade the helm charts at the end. It is only supported when the cluster is at most one minor version behind the selected release. Re-run `scheduler-k3s:upgrade` once the nodes are upgraded to finish the upgrade. When both server and agent nodes are upgraded, the agent upgrade Jobs wait for the server nodes to finish, so each agent Job is allowed to run for the `--timeout` duration, with a minimum of 15 minutes, the system-upgrade-controller default.

```shell
dokku scheduler-k3s:upgrade --no-wait
```

Deploys, `scheduler-k3s:ensure-charts`, `scheduler-k3s:cluster:remove`, `scheduler-k3s:node-sysctls:set`, `scheduler-k3s:node-sysctls:clear` and `scheduler-k3s:profiles:remove` are refused while an upgrade Job is running, as the Kubernetes API server restarts while k3s is upgraded and would interrupt them, such as leaving a helm release in a pending state. Wait for the upgrade Jobs to finish, or re-run `scheduler-k3s:upgrade` to complete the upgrade. `scheduler-k3s:cluster:remove --force` only warns, so that a node whose upgrade Job cannot finish can still be removed. When the upgrade Jobs cannot be listed, a warning is logged and the command continues.

#### Removing unsupported kubelet arguments

The kubelet runs inside k3s, so k3s does not start when a node sets a kubelet argument that the new Kubernetes version no longer accepts. Upgrading k3s does not change the arguments of existing nodes, so remove these arguments before upgrading to Kubernetes 1.37:

- The [cAdvisor flags removed from the kubelet](https://github.com/kubernetes/kubernetes/pull/139870), such as `global-housekeeping-interval` and `containerd`.
- Feature gates in `feature-gates` that were removed, such as `SidecarContainers`.
- Feature gates in `feature-gates` set to a value other than the one they are now locked to, such as `HostnameOverride=false`.

The gates that Kubernetes 1.37 accepts, and the ones it locks, are listed in the [kubelet](https://github.com/kubernetes/kubernetes/blob/v1.37.4/pkg/features/kube_features.go) and [apiserver](https://github.com/kubernetes/kubernetes/blob/v1.37.4/staging/src/k8s.io/apiserver/pkg/features/kube_features.go) source files.

On every node that sets such an argument, workers included, edit the `ExecStart` arguments in `/etc/systemd/system/k3s.service`. Remove both the `'--kubelet-arg'` argument and the value that follows it. For `feature-gates`, remove only the affected gates from the value and keep the rest. Then reload systemd, so that the new arguments are used when the upgrade restarts k3s:

```shell
systemctl daemon-reload
```

Nodes added later use the arguments stored in their [node profile](#node-profiles). Re-run `scheduler-k3s:profiles:add` for each profile that stores such an argument. This replaces the whole profile, so pass every flag that should be kept.

#### Gateway API CRDs

Starting with Kubernetes 1.37, k3s installs the [Gateway API](https://docs.k3s.io/networking/networking-services#gateway-api) CRDs through its packaged `gateway-api-crd` component, and takes over any Gateway API CRDs that are already in the cluster. The component also installs the `safe-upgrades.gateway.networking.k8s.io` policy, which denies applying Gateway API CRDs older than `v1.7.0`, or experimental CRDs over standard ones. Dokku uses these CRDs for the [Gateway API ingress classes](#choosing-an-ingress-class).

On Kubernetes 1.37 or newer, `scheduler-k3s:initialize` and `scheduler-k3s:upgrade` wait up to 5 minutes for the CRDs, whichever ingress class is set and whoever installs them, and fail if they are missing or still being installed after that. k3s itself is installed or upgraded at that point. Follow the error message, and then run the `scheduler-k3s:upgrade` command it shows, which also finishes an incomplete `scheduler-k3s:initialize`. With a Gateway API ingress class, the charts are only installed once the CRDs are ready, and `scheduler-k3s:ensure-charts` waits for them as well while k3s is still installing them.

To manage the Gateway API CRDs yourself, install `v1.7.0` or newer first, as `scheduler-k3s:upgrade` fails without them, and disable the component on every server node before upgrading, by adding it to the `disable` list in `/etc/rancher/k3s/config.yaml`:

```yaml
disable:
  - gateway-api-crd
```

k3s does not need to be restarted before the upgrade, as earlier releases ignore the name and the upgrade restarts k3s. The components Dokku disables stay disabled, as k3s combines this list with the `--disable` flags Dokku sets.

On a cluster that already runs Kubernetes 1.37, restart k3s on each server node after changing the file. k3s then removes the policy and leaves the CRDs in place.

```shell
systemctl restart k3s
```

##### Gateway API CRDs on tainted servers

k3s installs the component with a job in the `kube-system` namespace, which stays pending when every node is tainted with `--taint-scheduling`. When `scheduler-k3s:initialize` and `scheduler-k3s:cluster:add` install a server with Kubernetes 1.37 or newer, they set a k3s argument that lets such jobs run on tainted nodes.

Upgrading k3s does not change the arguments of existing servers. If every node is tainted and the servers were installed with an older Kubernetes version, or by a Dokku version before 0.39.0, add the argument to `/etc/rancher/k3s/config.yaml` on every server node before upgrading to Kubernetes 1.37:

```yaml
helm-controller-arg:
  - 'job-tolerations=[{"key":"CriticalAddonsOnly","operator":"Exists"}]'
```

k3s does not need to be restarted before the upgrade. On a cluster that already runs Kubernetes 1.37, restart k3s on each server node after changing the file.

If the file sets `job-tolerations`, that value replaces the one Dokku sets, so it has to include this toleration as well. Other `helm-controller-arg` values are combined with it.

#### Upgrade settings

Nodes are cordoned while they are upgraded, which stops new pods from being scheduled on them without evicting the pods already running. Set the global `upgrade-drain` property to `true` to drain each node before upgrading it instead:

```shell
dokku scheduler-k3s:set --global upgrade-drain true
```

The system-upgrade-controller uncordons each node once its upgrade Job succeeds, including a node that was already cordoned before the upgrade, such as one an operator cordoned for maintenance. The command logs a warning naming such nodes while it validates the upgrade, and again right before it starts upgrading them. Cordon them again once the upgrade finishes to keep them unschedulable.

Draining a node evicts its pods, so in drain mode the command refuses to start when a PodDisruptionBudget allows no disruptions of a pod on a node that will be upgraded, other than a DaemonSet pod, which a drain leaves in place, a terminating pod, or a pending pod that cannot start, such as one whose image cannot be pulled or whose init container keeps crashing, which eviction removes regardless of the budget, when such a node runs a pod without a controller, which a drain cannot evict, or when a pod mounts a hostPath-backed storage entry that is not yet pinned to a node, as the evicted pod would mount an empty directory on another node. Redeploy the app to pin its hostPath storage, or keep the default cordon mode. The command also refuses to start in drain mode when a pod on a node that will be upgraded mounts a hostPath-backed storage entry whose node affinity does not name a single node, such as one that selects a custom node label or lists several nodes, as a drain may move the pod to another node that the affinity selects, without its data. Keep the default cordon mode for such a cluster. Storage entries pinned to a single node by its `kubernetes.io/hostname` label or its `metadata.name` field, with the same single value of the same key in every term of the affinity, are not affected, as the evicted pod can only return to its node, and `ReadWriteMany` and `ReadOnlyMany` entries are not checked, as their path is expected to be shared between nodes. The command also logs a warning in drain mode, as draining a node that runs the single-replica ingress controller or the keda HTTP add-on interceptor or scaler interrupts HTTP traffic until the pod is rescheduled. Cordon mode evicts nothing.

Agent nodes are upgraded one at a time by default. The `upgrade-concurrency` property sets how many agent nodes are upgraded at once:

```shell
dokku scheduler-k3s:set --global upgrade-concurrency 2
```

Upgrades can be limited to a maintenance window with the `upgrade-window-days`, `upgrade-window-start-time` and `upgrade-window-end-time` properties, which must be set together, and the optional `upgrade-window-time-zone` property, which defaults to UTC and takes an IANA time zone name such as `Europe/Paris`. `Local` is rejected, as the system-upgrade-controller does not run in the host's time zone. Day names are stored lowercased. A node outside the window waits for the window to open, which can push a phase past `--timeout`.

```shell
dokku scheduler-k3s:set --global upgrade-window-days mon,tue,wed,thu
dokku scheduler-k3s:set --global upgrade-window-start-time 01:00
dokku scheduler-k3s:set --global upgrade-window-end-time 04:00
dokku scheduler-k3s:set --global upgrade-window-time-zone Europe/Paris
```

#### Resuming and recovering an upgrade

An upgrade that was interrupted, timed out, or stopped because an upgrade Job failed can be resumed by fixing the cause, if any, and re-running `scheduler-k3s:upgrade`, with the same `--k3s-version` if one was given. A dropped interactive ssh session, such as one opened with `ssh -t`, cancels a running `scheduler-k3s:upgrade`, which can be resumed the same way. Running the command inside `tmux` or `screen` avoids that. With `--no-wait`, for single-step upgrades, a dropped session does not affect the nodes once the command has applied the upgrade Plans and returned, but the command itself and the re-run that finishes the upgrade both run attached, so run them inside `tmux` or `screen` as well. A failed Job error names the Job, and its log can be read with `kubectl -n system-upgrade logs job/<name>`. A timeout error lists the nodes that are still unschedulable, and the Plans and Jobs can be inspected with `kubectl -n system-upgrade get plans,jobs`.

A re-run first waits for any upgrade Job that is still running. It then briefly scales the system-upgrade-controller to 0 replicas while it cleans up: it uncordons the nodes a failed or deleted Job left cordoned, deletes the failed Jobs and the old upgrade Plans, and scales the controller back to 1. Waiting for the running upgrade Jobs is bounded by `--timeout`, while each cleanup wait that follows is allowed at least 2 minutes, even when the Jobs used up the rest of the timeout. The nodes that are still below the selected release are then upgraded again. A node labelled for an upgrade and cordoned by an operator before its upgrade Job started is uncordoned by a re-run. When the system-upgrade-controller starts again, it can also uncordon a node that an operator cordoned after its upgrade finished.

If a re-run is interrupted while the system-upgrade-controller is scaled to 0, re-run `scheduler-k3s:upgrade`: the next re-run that gets past validation scales it back to 1. `scheduler-k3s:ensure-charts` only scales it back to 1, once it has installed every chart, when no upgrade Job is unfinished, as it is refused otherwise, and an upgrade Job paused while the controller is stopped stays unfinished until the controller runs again. When the re-run cannot get that far, such as when a release is left pending or a chart upgrade fails, scale it back by hand:

```shell
kubectl -n system-upgrade scale deploy/system-upgrade-controller --replicas=1
```

Only one of `scheduler-k3s:initialize`, `scheduler-k3s:upgrade`, `scheduler-k3s:ensure-charts`, `scheduler-k3s:cluster:add`, `scheduler-k3s:cluster:remove`, `scheduler-k3s:profiles:remove`, `scheduler-k3s:node-sysctls:set` and `scheduler-k3s:node-sysctls:clear` runs at a time on a Dokku server. Each holds a lock on the `/var/lib/dokku/data/scheduler-k3s/.cluster.lock` file while it runs, and fails right away, without changing anything, when another of them holds it, such as when two upgrades would otherwise delete each other's upgrade Plans and leave nodes cordoned, or when `scheduler-k3s:ensure-charts` would restart the system-upgrade-controller while an upgrade is cleaning up. Wait for the other command to finish, then re-run the command. The lock is only held while `scheduler-k3s:upgrade` runs, so after `scheduler-k3s:upgrade --no-wait` returns, `scheduler-k3s:ensure-charts`, `scheduler-k3s:cluster:remove` and the `scheduler-k3s:node-sysctls` commands check for running upgrade Jobs instead, as [described above](#upgrading-k3s). The lock is released when the command exits, including when it is interrupted, so a stale lock file does not need to be removed by hand. Commands run on another Dokku server pointed at the same cluster are not serialized.

The upgrade uses the following node metadata:

- The `dokku.com/k3s-upgrade=true` label marks the nodes the upgrade Plans may upgrade. It is only set on nodes below the release of the current step, and is removed from every node when the upgrade finishes or is cleaned up.
- The `dokku.com/k3s-upgrade-uncordon=true` annotation marks a node that a re-run is about to uncordon, so that an interrupted re-run still uncordons it.

To abandon an upgrade instead of resuming it:

1. Make sure the system-upgrade-controller runs, with `kubectl -n system-upgrade scale deploy/system-upgrade-controller --replicas=1`.
2. Wait until `kubectl -n system-upgrade get jobs` shows no unfinished `dokku-k3s-*` Job. Deleting a Plan does not stop a running Job, and removing the label while a Job runs makes the controller delete it without uncordoning the node.
3. Remove the label from every node, with `kubectl label nodes --all dokku.com/k3s-upgrade-`.
4. Delete the upgrade Plans, with `kubectl -n system-upgrade delete plans dokku-k3s-server dokku-k3s-agent --ignore-not-found`.
5. Run `kubectl uncordon <node>` for every node that is still unschedulable from the upgrade, not only the nodes an error listed, and remove the annotation with `kubectl annotate nodes --all dokku.com/k3s-upgrade-uncordon-`.

When a cluster still runs k3s's bundled traefik chart on server nodes joined by an earlier Dokku release, the command logs a warning pointing at [Removing the bundled traefik from server nodes](#removing-the-bundled-traefik-from-server-nodes).

### Changing deployment settings

The k3s plugin provides a number of settings that can be used to managed deployments on a per-app basis. The following table outlines ones not covered elsewhere:

| Name                  | Description                                       | Global Default     |
|-----------------------|---------------------------------------------------|--------------------|
| `deploy-timeout`      | Controls when app deploys will timeout in seconds | `300s`             |
| `kustomize-root-path` | Controls the folder context from the deployed repository used for Kustomize | `config/kustomize` |
| `image-pull-secrets`  | Name of a kubernetes secret used to auth against a registry | Contents of `~/.docker/config.json` from Dokku server |
| `namespace`           | Controls the namespace used for resource creation | `default`          |
| `rollback-on-failure` | Whether to rollback failed deploys                | `false`            |
| `shm-size`            | Default shared memory size for pods               | Kubernetes default |

> [!WARNING]
> Set the `namespace` property with care. Every app uses the `default` namespace unless the property is set, and apps in the same namespace can reach each other's Kubernetes objects, such as Services, Secrets and ConfigMaps. When apps are managed by different users, give each set of apps its own namespace, and only let trusted users change the `namespace` property, since an app moved into another app's namespace shares that namespace's objects.

All settings can be set via the `scheduler-k3s:set` command. Using `deploy-timeout` as an example:

```shell
dokku scheduler-k3s:set node-js-app deploy-timeout 60s
```

The default value may be set by passing an empty value for the option in question:

```shell
dokku scheduler-k3s:set node-js-app deploy-timeout
```

Properties can also be set globally. If not set for an app, the global value will apply.

```shell
dokku scheduler-k3s:set --global deploy-timeout 60s
```

The global default value may be set by passing an empty value for the option.

```shell
dokku scheduler-k3s:set --global deploy-timeout
```

### Procfile command lookups

The command for each process type is looked up in the app's `Procfile` when the deployment is generated, and `run` looks up its argument in the `Procfile` as well. If a lookup fails - for example, because the app config cannot be exported - the deploy or `run` fails with the reason for the failure instead of falling back to the image's default command or to running the argument as a command.

### Restarting apps

A `ps:restart` re-renders the app's Helm chart from its current configuration and upgrades the release, which is how configuration changes are picked up. Pods cycle because each Deployment's pod template carries an `app.kubernetes.io/version` annotation that changes on restart.

A single process type may be targeted, in which case only that process type's pods are replaced. The rest of the release is still upgraded so configuration converges everywhere, but the untargeted Deployments keep their existing annotation and are left running:

```shell
dokku ps:restart node-js-app web
```

The app image does not need to be present on the Dokku host. Kubernetes pulls it from the registry, so a host that has reaped its local copy - as the `registry` plugin does on its own once an app has been deployed a number of times - can still restart, scale, and run one-off commands against the app. The builder type and working directory needed to render the chart are read back from the app's current Helm release when the image is unavailable locally. The working directory must be an absolute path without control characters, or the deploy fails.

There is one exception. An `app.json` with a `scripts.dokku.postdeploy` task runs that task in a container on the Dokku host rather than in the cluster, and so does require the image locally. Apps without a postdeploy task are unaffected.

### Displaying the scheduler report

Configured properties can be inspected with the `scheduler-k3s:report` command. Without arguments, it iterates every app. Passing an app name scopes the report to that app, while `--global` reports the scheduler-wide properties on their own:

```shell
dokku scheduler-k3s:report
dokku scheduler-k3s:report node-js-app
dokku scheduler-k3s:report --global
```

The output can be emitted as JSON for programmatic consumption:

```shell
dokku scheduler-k3s:report --global --format json
```

A single value can also be read directly by passing its report flag, as listed in the [settable properties](#settable-properties) table:

```shell
dokku scheduler-k3s:report node-js-app --scheduler-k3s-computed-deploy-timeout
```

### Previewing deployment changes

Before triggering a deploy, the `scheduler-k3s:preview` command can be used to display a unified diff between the manifests currently stored in the live Helm release for an app and the manifests that the next deploy would roll out:

```shell
dokku scheduler-k3s:preview node-js-app
```

A clean redeploy with no property changes produces no output. After modifying a property that affects the main app chart (for example `dokku resource:limit --memory 256m node-js-app`), the command shows the unified diff for each changed resource. For an app that has never been deployed, the entire proposed manifest is rendered as added lines.

By default each change is shown with 3 lines of surrounding context, git-diff style. The `--context` flag overrides this; pass `-1` to render the full resource around every change:

```shell
dokku scheduler-k3s:preview node-js-app --context 0
dokku scheduler-k3s:preview node-js-app --context -1
```

By default any `kind: Secret` resources have their `data` values redacted so secret bytes never appear in terminal scrollback or CI logs. Two flags adjust this behavior:

```shell
dokku scheduler-k3s:preview node-js-app --show-secrets
dokku scheduler-k3s:preview node-js-app --show-secrets-decoded
```

`--show-secrets` keeps the raw base64-encoded values, and `--show-secrets-decoded` renders them base64-decoded. In current dokku, the only Secret objects in the main app chart come from KEDA autoscaling auth resources configured via [`scheduler-k3s:autoscaling-auth:set`](#workload-autoscaling-authentication); for apps without autoscaling auth, these flags are no-ops.

> [!IMPORTANT]
> The preview only covers the main app helm release (the release named after the app). Dokku installs three auxiliary helm releases per app for config-var storage, image-pull credentials, and TLS certificates, and changes to those releases do **not** appear in this preview. In particular, a `dokku config:set` change followed by `scheduler-k3s:preview` will show no diff because the new config-var value lives in the separate `config-<app>` helm release.

> [!NOTE]
> Helm renders the proposed manifest using a client-side dry-run. The `lookup` template function returns empty values in this mode, so charts overridden via `scheduler-k3s:charts:set` that depend on `lookup` may render differently here than at actual deploy time. Dokku's bundled chart templates do not use `lookup`.

### Exposing services on the network

Dokku will automatically expose the `web` process as a Kubernetes Service, with all others being treated as background processes. In some cases, it may be useful to have other processes exposed as Kubernetes Service objects so as to segregate internal http endpoints from public http endpoints. This can be done by modifying the `app.json` Formation entry for your process type.

```json
{
  "formation": {  
    "internal-web": {
      "service": {
        "exposed": true
      }
    }
  }
}
```

In the above example, the `internal-web` process is exposed as a service. The `PORT` variable for the process will be set to `5000`, and a kubernetes `Service` object will be created pointing at your processes.

> [!NOTE]
> It is not possible to modify the port mapping, nor is it possible to assign domains or SSL to a non-web process.

### Wildcard domains

Every ingress class routes wildcard domains. Add the wildcard as a domain on the app:

```shell
dokku domains:add node-js-app '*.node-js-app.com'
```

On the `nginx` and `traefik` ingress classes, a wildcard matches exactly one label, so `*.node-js-app.com` covers `api.node-js-app.com` but not `node-js-app.com` or `api.staging.node-js-app.com`. Add the apex as a separate domain if it should also be served.

On the Gateway API ingress classes, a wildcard matches one or more labels, so `*.node-js-app.com` also covers `api.staging.node-js-app.com`. A wildcard certificate is still only valid for a single label.

An exact domain always takes precedence over a wildcard, including across apps. If one app serves `*.node-js-app.com` and another serves `api.node-js-app.com`, requests for `api.node-js-app.com` are routed to the second app. This also holds for routes added via `proxy:route:set` on the `traefik` ingress class: a wildcard app's path routes are given a priority below that of any exact domain, while a longer path still takes precedence over a shorter path that is a prefix of it, for prefix chains up to seven paths deep. The priorities are applied on the wildcard app's next deploy.

Only the leading label may be wildcarded. A domain such as `api.*.node-js-app.com` is treated as a literal hostname and will not match anything.

Traefik changed the syntax of its wildcard host rules in Traefik v3. Dokku renders the rule for the Traefik version installed on the cluster, using a `{subdomain:[^.]+}` named group on Traefik v2 and a plain regular expression on Traefik v3. Routes added via `proxy:route:set` follow the same rule for wildcard domains.

### Domain redirects

> [!IMPORTANT]
> New as of 0.39.0

Every ingress class renders domain redirects declared via `proxy:redirect:set`. See the [proxy management documentation](/docs/networking/proxy-management.md#domain-redirects) for usage.

```shell
dokku proxy:redirect:set node-js-app www.node-js-app.com node-js-app.com
```

Each redirect gets its own ingress resources for the source domain, and the source is removed from the app's web `Ingress`, `IngressRoute` or `HTTPRoute` hosts. When TLS is enabled for the app, redirects target `https` on the destination, the source is served with the app's TLS secret, and a source that is not covered by an imported certificate is added to the app's cert-manager `Certificate` so it is issued along with the app's other domains.

- `nginx`: each redirect is an `Ingress` with an `nginx.ingress.kubernetes.io/configuration-snippet` annotation that returns the redirect, keeping the request path and query string. This relies on `allowSnippetAnnotations` and an `annotations-risk-level` of `Critical`, which Dokku sets when it installs ingress-nginx. Clusters that disable snippet annotations will reject the redirect `Ingress`.
- `traefik`: each redirect is a `redirectRegex` `Middleware` plus an `IngressRoute` per entrypoint. `301` and `308` render as a permanent redirect, and every other code renders as a temporary redirect, which traefik answers with a `302` for `GET` requests.
- `traefik-gateway`, `nginx-gateway` and `envoy-gateway`: each redirect is an `HTTPRoute` with a `RequestRedirect` filter, and responds with the configured code.

Redirect changes take effect on the next deploy. Run `dokku ps:rebuild node-js-app` to apply them to an already deployed app.

### SSL Certificates

#### Enabling letsencrypt integration

By default, letsencrypt is disabled and https port mappings are ignored. To enable, set the `letsencrypt-email-prod` or `letsencrypt-email-stag` property with the `--global` flag:

```shell
# set the value for prod
dokku scheduler-k3s:set --global letsencrypt-email-prod automated@dokku.sh

# set the value for stag
dokku scheduler-k3s:set --global letsencrypt-email-stag automated@dokku.sh
```

After enabling and rebuilding, all apps with an `http:80` port mapping will have a corresponding `https:443` added and ssl will be automatically enabled. All http requests will then be redirected to https.

#### Customizing the letsencrypt email per app

The `letsencrypt-email-prod` and `letsencrypt-email-stag` properties can also be set per app, overriding the global value for that app. This is useful when different apps should register their certificates under different contact emails.

```shell
dokku scheduler-k3s:set node-js-app letsencrypt-email-prod team@node-js-app.com
```

The value resolves in two steps: the app's `letsencrypt-server` selects which server (`prod` or `staging`) is used, and the matching `letsencrypt-email-<server>` property is then resolved as the app-level value, falling back to the global value. Because the two emails are per-server, an app-level `letsencrypt-email-stag` only takes effect once the app's `letsencrypt-server` is set to `staging`.

When an app sets its own email for the selected server, Dokku renders a namespaced cert-manager `Issuer` into the app's own release using that email instead of pointing the app at the shared global `ClusterIssuer`. Apps without an app-level email continue to use the shared `ClusterIssuer` with the global email.

The default value may be set by passing an empty value for the option, which falls the app back to the global value:

```shell
dokku scheduler-k3s:set node-js-app letsencrypt-email-prod
```

The computed value in effect for an app can be inspected via the report command:

```shell
dokku scheduler-k3s:report node-js-app --scheduler-k3s-computed-letsencrypt-email-prod
```

#### Customizing the letsencrypt server

The letsencrypt integration is set to the production letsencrypt server by default. This can be changed on an app-level by setting the `letsencrypt-server` property with the `scheduler-k3s:set` command

```shell
dokku scheduler-k3s:set node-js-app letsencrypt-server staging
```

The default value may be set by passing an empty value for the option:

```shell
dokku scheduler-k3s:set node-js-app letsencrypt-server
```

The `letsencrypt-server` property can also be set globally. The global default is `production`.

```shell
dokku scheduler-k3s:set --global letsencrypt-server staging
```

The default value may be set by passing an empty value for the option.

```shell
dokku scheduler-k3s:set --global letsencrypt-server staging
```

Automatic certificate issuance can be completely disabled for a given app by setting the `letsencrypt-server` to `false`. This is the single off switch for the app, and also disables a [manually managed issuer](#using-a-manually-managed-cert-manager-issuer).

```shell
dokku scheduler-k3s:set node-js-app letsencrypt-server false
```

The server can also be disabled globally, and then conditionally enabled on a per-app basis:

```shell
dokku scheduler-k3s:set --global letsencrypt-server false
```

Values are validated when the property is set, so a typo fails immediately rather than breaking the next deploy. The valid values are `prod`, `production`, `stag`, `staging`, and `false`.

#### Using a manually managed cert-manager issuer

Dokku's built-in letsencrypt integration uses an `http01` solver, which cannot issue wildcard certificates and cannot satisfy providers that require `dns01`. For those cases, create a cert-manager `Issuer` or `ClusterIssuer` yourself and point an app at it with the `cert-issuer-name` property.

```shell
dokku scheduler-k3s:set node-js-app cert-issuer-name acme-dns
```

Dokku does not create, modify, or delete the issuer - it only references it from the app's generated `Certificate`. Any cert-manager issuer works, including non-ACME ones such as `selfSigned`, `ca`, or `vault`.

The issuer kind defaults to `ClusterIssuer`. To reference a namespaced `Issuer`, set the `cert-issuer-kind` property:

```shell
dokku scheduler-k3s:set node-js-app cert-issuer-kind Issuer
```

> [!WARNING]
> A namespaced `Issuer` must exist in the same namespace as the app, as configured by the `namespace` property. cert-manager cannot reference an `Issuer` across namespaces.

Unlike the letsencrypt integration, no email property is required - setting `cert-issuer-name` is itself what enables https for the app. Certificates are requested for every domain attached to the app, and a domain that is listed more than once is only requested once.

Both properties can also be set globally, which enables https for every app that has domains, no imported certificate, and no `letsencrypt-server false`:

```shell
dokku scheduler-k3s:set --global cert-issuer-name acme-dns
```

> [!IMPORTANT]
> On the [Gateway API ingress classes](#choosing-an-ingress-class), an ACME issuer that uses an `http01` solver must use the `gatewayHTTPRoute` solver instead of the `ingress` solver. Dokku does not change issuers it does not manage, so update the issuer when switching. Dokku sets the `acme.cert-manager.io/http01-parentrefkind` and `acme.cert-manager.io/http01-parentrefname` annotations on each `Certificate`, so the solver does not need any `parentRefs`:
>
> ```yaml
> solvers:
>   - http01:
>       gatewayHTTPRoute: {}
> ```

Certificate sources are resolved in the following order:

1. A certificate imported via the `certs` plugin.
2. `letsencrypt-server` set to `false`, which disables issuance entirely.
3. `cert-issuer-name`, resolved app-first and then globally.
4. The built-in letsencrypt integration.

Because an empty app-level property falls back to the global value, an app cannot return to the built-in letsencrypt integration by unsetting `cert-issuer-name` while a global value is configured. Set the app's `cert-issuer-name` to the reserved value `false` instead:

```shell
dokku scheduler-k3s:set node-js-app cert-issuer-name false
```

As a consequence, an issuer literally named `false` cannot be referenced.

The default value may be set by passing an empty value for the option, which falls the app back to the global value:

```shell
dokku scheduler-k3s:set node-js-app cert-issuer-name
```

If the named issuer does not exist in the cluster, Dokku emits a warning before the build starts. The warning never blocks a deploy, since the issuer may be managed independently and applied later. When a certificate fails to issue, inspect it directly:

```shell
kubectl describe certificate node-js-app-web -n default
```

##### Wildcard certificates

A `dns01` issuer can issue wildcard certificates. Add the wildcard as a domain on the app, and it will be included in the generated `Certificate`:

```shell
dokku domains:add node-js-app '*.node-js-app.com'
```

See [wildcard domains](#wildcard-domains) for how a wildcard is matched against incoming requests.

#### Certificates on the Gateway API ingress classes

A `ListenerSet` holds up to 64 hostnames. On the Gateway API ingress classes, an app with more than 64 domains and redirect sources is split into blocks of 64, each with its own `ListenerSet` resources and `Certificate`. The first block keeps the certificate that the other ingress classes use, and a domain stays in its block when other domains are added or removed. An imported certificate is used for every block.

The letsencrypt issuers that Dokku manages are updated to match the ingress class. The global issuers are updated by `scheduler-k3s:ensure-charts`, and the issuer of an app with its own letsencrypt email is updated when the app is deployed.

#### Using imported SSL certificates

SSL certificates imported via the `certs` plugin can be used with the k3s scheduler. When a certificate is imported, it is automatically synced to Kubernetes as a TLS secret and will be used for the app's ingress configuration.

To import a certificate:

```shell
dokku certs:add node-js-app server.crt server.key
```

When a certificate is imported:

- A Kubernetes TLS secret named `tls-<app-name>` is created in the app's namespace
- The ingress configuration is updated to use the imported certificate
- Automatic certificate generation is disabled for the app

Imported certificates take precedence over both Let's Encrypt and a [manually managed issuer](#using-a-manually-managed-cert-manager-issuer). If you have an imported certificate alongside either of those, the imported certificate will be used.

On the `traefik` and `traefik-gateway` ingress classes, an imported certificate is only served for the domains it covers. Traefik answers requests for any other domain of the app with its own self-signed certificate.

To remove an imported certificate:

```shell
dokku certs:remove node-js-app
```

When a certificate is removed:

- The TLS secret is deleted from Kubernetes
- The app is automatically redeployed to update the ingress configuration
- If Let's Encrypt is configured, automatic certificate generation will resume

When an app is destroyed, any associated TLS secret is automatically cleaned up.

### Customizing Annotations and Labels

> [!NOTE]
> Scheduled cron tasks use the annotations and labels of the whole app, then those set for the process type `cron`, then those set for the cron ID of the task as the process type. The most specific value of each key wins. The `scheduler-k3s:annotations:report` and `scheduler-k3s:labels:report` commands show the values stored for each of them, without merging them.

#### Setting Annotations

Dokku injects certain annotations into each created resource by default, but it may be necessary to inject others for tighter integration with third-party tools. The `scheduler-k3s:annotations:set` command can be used to perform this task. The command takes an app name and a required `--resource-type` flag.

```shell
dokku scheduler-k3s:annotations:set node-js-app annotation.key annotation.value --resource-type deployment
```

If not specified, the annotation will be applied to all processes within an app, though it may be further scoped to a specific process type via the `--process-type` flag.

```shell
dokku scheduler-k3s:annotations:set node-js-app annotation.key annotation.value --resource-type deployment --process-type web
```

The following resource types are supported:

- `certificate`
- `cronjob`
- `deployment`
- `httproute`
- `ingress`
- `job`
- `listenerset`
- `pod`
- `secret`
- `service`
- `serviceaccount`
- `traefik_ingressroute`
- `traefik_middleware`

Annotation keys may contain `/` (e.g. Kubernetes-style keys such as `prometheus.io/scrape`) and values may span multiple lines; both are preserved verbatim. Keys must be valid Kubernetes annotation names.

Annotations that Dokku sets itself cannot be overridden. This covers every key under `dokku.com/`, `app.kubernetes.io/version`, `kubectl.kubernetes.io/default-container`, `httpscaledobject.keda.sh/skip-scaledobject-creation`, the `acme.cert-manager.io/http01-parentrefkind`, `acme.cert-manager.io/http01-parentrefname` and `acme.cert-manager.io/http01-parentrefnamespace` annotations, and the `nginx.ingress.kubernetes.io/*` annotations Dokku generates from `nginx:set` properties and routing (`force-ssl-redirect`, `proxy-body-size`, `proxy-buffer-size`, `proxy-buffering`, `proxy-buffers-number`, `proxy-buffers-size`, `proxy-connect-timeout`, `proxy-http-version`, `proxy-read-timeout`, `proxy-send-timeout` and `rewrite-target`). Use the matching `nginx:set` property to change those values instead.

Snippet annotations (any `nginx.ingress.kubernetes.io/*-snippet` key, such as `server-snippet` or `configuration-snippet`) are refused by default. They can be enabled for all apps by setting the global `allow-snippet-annotations` property, in which case a custom snippet also replaces the snippet Dokku generates from `nginx:set` properties:

```shell
dokku scheduler-k3s:set --global allow-snippet-annotations true
```

A deploy fails before the build starts if a stored annotation is not allowed, for example one set before these checks existed. Remove the key with `scheduler-k3s:annotations:set` and an empty value, or with `scheduler-k3s:annotations:clear`.

A `ps:restart` is required after setting annotations in order to have them apply to running resources.

#### Removing an annotation

To unset an annotation, pass an empty value:

```shell
dokku scheduler-k3s:annotations:set node-js-app annotation.key --resource-type deployment
dokku scheduler-k3s:annotations:set node-js-app annotation.key --resource-type deployment --process-type web
```

A `ps:restart` is required after removing annotations in order to remove them from running resources.

#### Replacing the entire annotation set

The per-key form above changes one annotation at a time, so matching the stored annotations to a declared set means computing the difference and issuing one command per added, changed and removed key. The `--replace` flag writes the whole map for a scope in a single call, taking `key=value` pairs instead of a single key and value.

```shell
dokku scheduler-k3s:annotations:set --replace node-js-app --resource-type deployment annotation.key=annotation.value other.key=other.value
```

Anything previously stored for that scope and not named in the call is removed. `--resource-type` is still required, and `--process-type` scopes the replacement the same way it scopes a single key.

```shell
dokku scheduler-k3s:annotations:set --replace node-js-app --resource-type deployment --process-type web annotation.key=annotation.value
```

Every pair is parsed before anything is written, so a rejected pair leaves the stored annotations untouched. A pair without a `=`, a pair with an empty key, and a key named more than once are all rejected.

A pair ending in `=` stores an empty value, which the per-key form cannot express - there, an empty value deletes the key instead.

```shell
dokku scheduler-k3s:annotations:set --replace node-js-app --resource-type deployment annotation.key=
```

> [!NOTE]
> An empty pair list is rejected rather than treated as a request to remove everything, so a generated list that expands to nothing cannot silently drop an app's annotations. Use `scheduler-k3s:annotations:clear` for that.

#### Clearing annotations

The `scheduler-k3s:annotations:clear` command removes every annotation configured for an app.

```shell
dokku scheduler-k3s:annotations:clear node-js-app
```

The `--process-type` and `--resource-type` flags narrow what is cleared, and filter the same way they do for `scheduler-k3s:annotations:report`. Omitting both clears every scope.

```shell
dokku scheduler-k3s:annotations:clear node-js-app --resource-type deployment
dokku scheduler-k3s:annotations:clear node-js-app --process-type web --resource-type deployment
dokku scheduler-k3s:annotations:clear --global --resource-type deployment
```

A `ps:restart` is required after clearing annotations in order to remove them from running resources.

#### Displaying annotations

Configured annotations can be inspected with the `scheduler-k3s:annotations:report` command. Without arguments, it iterates every app and prints all annotations. Passing an app name (or `--global`) scopes the report:

```shell
dokku scheduler-k3s:annotations:report
dokku scheduler-k3s:annotations:report node-js-app
dokku scheduler-k3s:annotations:report --global
```

`--process-type` and `--resource-type` flags narrow the output to a specific scope, matching the flags accepted by `scheduler-k3s:annotations:set`:

```shell
dokku scheduler-k3s:annotations:report node-js-app --resource-type deployment
dokku scheduler-k3s:annotations:report node-js-app --process-type web --resource-type deployment
```

JSON output emits flat keys of the form `{process_type}.{resource_type}.{annotation_key}`. The literal `--global` process type is rendered as `global` to keep keys free of leading dashes:

```shell
dokku scheduler-k3s:annotations:report node-js-app --format json
```

A single value can also be read directly with a flag of the form `--scheduler-k3s-annotations.{process_type}.{resource_type}.{annotation_key}`:

```shell
dokku scheduler-k3s:annotations:report node-js-app --scheduler-k3s-annotations.global.deployment.annotation.key
```

#### Setting Labels

Dokku injects certain labels into each created resource by default, but it may be necessary to inject others for tighter integration with third-party tools. The `scheduler-k3s:labels:set` command can be used to perform this task. The command takes an app name and a required `--resource-type` flag.

```shell
dokku scheduler-k3s:labels:set node-js-app label.key label.value --resource-type deployment
```

If not specified, the label will be applied to all processes within an app, though it may be further scoped to a specific process type via the `--process-type` flag.

```shell
dokku scheduler-k3s:labels:set node-js-app label.key label.value --resource-type deployment --process-type web
```

The following resource types are supported:

- `certificate`
- `cronjob`
- `deployment`
- `httproute`
- `ingress`
- `job`
- `listenerset`
- `pod`
- `secret`
- `service`
- `serviceaccount`
- `traefik_ingressroute`
- `traefik_middleware`

Label keys may contain `/` (e.g. Kubernetes-style keys such as `example.com/team`). Keys must be valid Kubernetes label names and values must be valid Kubernetes label values.

Labels that Dokku uses to identify an app's resources cannot be overridden. This covers `app.kubernetes.io/instance`, `app.kubernetes.io/managed-by`, `app.kubernetes.io/name`, `app.kubernetes.io/part-of`, `app.kubernetes.io/version`, and every key under `dokku.com/`.

A deploy fails before the build starts if a stored label is not allowed, for example one set before these checks existed. Remove the key with `scheduler-k3s:labels:set` and an empty value, or with `scheduler-k3s:labels:clear`.

A `ps:restart` is required after setting labels in order to have them apply to running resources.

#### Removing a label

To unset a label, pass an empty value:

```shell
dokku scheduler-k3s:labels:set node-js-app label.key --resource-type deployment
dokku scheduler-k3s:labels:set node-js-app label.key --resource-type deployment --process-type web
```

A `ps:restart` is required after removing labels in order to remove them from running resources.

#### Replacing the entire label set

As with annotations, the `--replace` flag writes the whole map for a scope in a single call, taking `key=value` pairs instead of a single key and value.

```shell
dokku scheduler-k3s:labels:set --replace node-js-app --resource-type deployment label.key=label.value other.key=other.value
```

Anything previously stored for that scope and not named in the call is removed. `--resource-type` is still required, `--process-type` scopes the replacement, every pair is parsed before anything is written, and a pair ending in `=` stores an empty value. An empty pair list is rejected; use `scheduler-k3s:labels:clear` to remove everything.

#### Clearing labels

The `scheduler-k3s:labels:clear` command removes every label configured for an app, with the same optional `--process-type` and `--resource-type` filters as `scheduler-k3s:labels:report`.

```shell
dokku scheduler-k3s:labels:clear node-js-app
dokku scheduler-k3s:labels:clear node-js-app --resource-type deployment
dokku scheduler-k3s:labels:clear node-js-app --process-type web --resource-type deployment
dokku scheduler-k3s:labels:clear --global --resource-type deployment
```

A `ps:restart` is required after clearing labels in order to remove them from running resources.

#### Displaying labels

Configured labels can be inspected with the `scheduler-k3s:labels:report` command. The surface mirrors `scheduler-k3s:annotations:report`:

```shell
dokku scheduler-k3s:labels:report
dokku scheduler-k3s:labels:report node-js-app
dokku scheduler-k3s:labels:report --global
dokku scheduler-k3s:labels:report node-js-app --resource-type deployment
dokku scheduler-k3s:labels:report node-js-app --process-type web --resource-type deployment
dokku scheduler-k3s:labels:report node-js-app --format json
dokku scheduler-k3s:labels:report node-js-app --scheduler-k3s-labels.global.deployment.label.key
```

### Autoscaling

#### Workload Autoscaling

> [!IMPORTANT]
> New as of 0.33.8
> Users with older installations will need to manually install Keda.

Autoscaling in k3s is managed by [Keda](https://keda.sh/), which integrates with a variety of external metric providers to allow for autoscaling application workloads.

To enable autoscaling, use the `app.json` `formation.$PROCESS_TYPE.autoscaling` key to manage rules. In addition to the existing configuration used for process management, each process type in the `formation.$PROCESS_TYPE.autoscaling` key can have the following keys:

- `min_quantity`: The minimum number of instances the application can run. If not specified, the `quantity` specified for the app is used.
- `max_quantity`: The maximum number of instances the application can run. If not specified, the higher value of `quantity` and the `min_quantity` is used.
- `polling_interval_seconds`: (default: 30) The interval to wait for polling each of the configured triggers
- `cooldown_seconds`: (default: 300) The number of seconds to wait in between each scaling event
- `triggers`: A list of autoscaling triggers.

Autoscaling triggers are passed as is to Keda, and should match the configuration keda uses for a given [scaler](https://keda.sh/docs/2.21/scalers/). Below is an example for [datadog](https://keda.sh/docs/2.21/scalers/datadog/#example-2---driving-scale-directly):

```json
{
    "formation": {
        "web": {
            "autoscaling": {
                "min_quantity": 1,
                "max_quantity": 10,
                "triggers": [
                    {
                        "name": "name-for-trigger",
                        "type": "datadog",
                        "metadata": {
                            "query": "per_second(sum:http.requests{service:myservice1}).rollup(max, 300))/180,per_second(sum:http.backlog{service:myservice1}).rollup(max, 300)/30",
                            "queryValue": "1",
                            "queryAggregator": "max"
                        }
                    }
                ]
            }
        }
    }
}
```

Each value in the `metadata` stanza can use the following interpolated strings:

- `DOKKU_DEPLOYMENT_NAME`: The name of the deployment being scaled
- `DOKKU_PROCESS_TYPE`: The name of the process being scaled
- `DOKKU_APP_NAME`: The name of the app being scaled

For the `cpu` and `memory` scalers, a `type` key in `metadata` is passed to Keda as the trigger's `metricType`, as Keda 2.18 and later no longer read the metric type from `metadata`.

The maximum replica count passed to Keda is raised to the minimum replica count when it is lower, as newer Keda versions reject a `ScaledObject` with a maximum below its minimum. A maximum of `0` is not passed to Keda, which then uses its default maximum of `100`, unless the minimum is above `100`, in which case the minimum is passed as the maximum. Keda names the `HorizontalPodAutoscaler` it creates `keda-hpa-<app>-<process-type>`. When that name would exceed the 63 character Kubernetes limit, Dokku sets a shorter name that ends in a hash of the full name.

Dokku configures a Keda `fallback` (with a failure threshold of `3` and the configured replica count) on the generated `ScaledObject` so that scaling falls back to the configured replica count when a scaler's metric source becomes unavailable. Keda only allows `fallback` when at least one trigger is something other than `cpu` or `memory`, so Dokku omits the `fallback` block when every configured trigger is a `cpu` or `memory` scaler.

##### HTTP Autoscaling

In addition to the built-in scalers that Keda provides, Dokku also supports Keda's HTTP Add On. This requires that the addon be properly installed and configured. For existing k3s clusters, this can be performed by the `scheduler-k3s:ensure-charts` command:

```shell
dokku scheduler-k3s:ensure-charts
```

> [!NOTE]
> Users who wish to use this functionality on a cluster not managed by Dokku will need to manually install the `keda-http-add-on` into the `keda` namespace. Please consult the `keda-http-add-on` [install documentation](https://kedacore.github.io/http-add-on/install.html) for further details.

> [!WARNING]
> If the cluster does not serve the Keda HTTP add-on's `http.keda.sh/v1alpha1` API, such as when the `keda-add-ons-http` chart is not installed, deploying an app with this trigger fails before anything is installed. See [Compatibility with installed system charts](#compatibility-with-installed-system-charts).

Once the chart is configured, an `http` trigger can be specified like so:

```json
{
    "formation": {
        "web": {
            "autoscaling": {
                "min_quantity": 1,
                "max_quantity": 10,
                "triggers": [
                    {
                        "type": "http",
                        "metadata": {
                            "scaledown_period_seconds": "150",
                            "request_rate_target_value": "50"
                        }
                    }
                ]
            }
        }
    }
}
```

The following metadata properties are supported with the http autoscaler:

- `scale_by`: (default: `request_rate`) whether to scale by `concurrency` or `request_rate`.
- `scaledown_period_seconds`: (default: `300`) period to wait after the last reported active before scaling the resource back to 0.
- `request_rate_granularity_seconds`: (default: `1`) granualarity of the aggregated requests for the request rate calculation.
- `request_rate_target_value`: (default: `100`) target value for the request rate.
- `request_rate_window_seconds`: (default: `60`) aggregation window for the request rate calculation.
- `concurrency_target_value`: (default: `100`) target value for the request concurrency.

The `scaledown_period_seconds` value must be a whole number of at least `0`, and the other numeric values must be whole numbers of at least `1`. A deploy fails when any of them is not.

Note that due to Keda limitations, scaling is done by _either_ `concurrency` or `request_rate`.

#### Workload Autoscaling Authentication

Most Keda triggers require some form of authentication to query for data. In the Kubernetes API, they are represented by `TriggerAuthentication` and `ClusterTriggerAuthentication` resources. Dokku can manage these via the `scheduler-k3s:autoscaling-auth` commands, and includes generated resources with each helm release generated by a deploy.

If no app-specific authentication is provided for a given trigger type, Dokku will fallback to any globally defined `ClusterTriggerAuthentication` resources. Autoscaling triggers within an app all share the same `TriggerAuthentication` resources, while `ClusterTriggerAuthentication` resources can be shared across all apps deployed by Dokku within a given cluster.

##### Creating Authentication Resources

Users can specify custom authentication resources directly via the Kubernetes api _or_ use the `scheduler-k3s:autoscaling-auth:set` command to create the resources in the Kubernetes cluster.

```shell
dokku scheduler-k3s:autoscaling-auth:set $APP $TRIGGER --metadata apiKey=some-api-key --metadata appKey=some-app-key
```

For example, the following will configure the authentication for all datadog triggers on the specified app:

```shell
dokku scheduler-k3s:autoscaling-auth:set node-js-app datadog --metadata apiKey=1234567890 --metadata appKey=asdfghjkl --metadata datadogSite=us5.datadoghq.com
```

After execution, Dokku will include the following resources for each specified trigger with the helm release generated on subsequent app deploys:

- `Secret`: an Opaque `Secret` resource storing the authentication credentials
- `TriggerAuthentication`: A `TriggerAuthentication` resource that references the secret for use by triggers

If the `--global` flag is specified instead of an app name, a custom helm chart is created on the fly with the above resources.

The trigger type must be a valid Kubernetes name made of lowercase letters, digits and `-`. Metadata keys must start with a letter or digit and may only contain letters, digits, `-`, `_` and `.`.

##### Replacing Authentication Metadata

Without `--replace`, the metadata supplied is merged into whatever is already stored for the trigger, so a key that is no longer named stays behind. The `--replace` flag drops the trigger's existing metadata before writing, making the stored set exactly what was specified.

```shell
dokku scheduler-k3s:autoscaling-auth:set --replace node-js-app datadog --metadata apiKey=1234567890 --metadata appKey=asdfghjkl
```

In the example above, a `datadogSite` key configured earlier is removed rather than left in place. At least one `--metadata` flag is required with `--replace`; omit the flag entirely to remove everything, as below.

##### Removing Authentication Resources

To remove a configured authentication resource, run the `scheduler-k3s:autoscaling-auth:set` command with no metadata specified. Subsequent deploys will not include these resources.

```shell
dokku scheduler-k3s:autoscaling-auth:set $APP $TRIGGER_TYPE
```

##### Displaying an Authentication Resource report

To see a list of authentication resources managed by Dokku, run the `scheduler-k3s:autoscaling-auth:report` command. Without arguments, the report iterates every app; passing an app name (or `--global`) scopes the report:

```shell
dokku scheduler-k3s:autoscaling-auth:report
dokku scheduler-k3s:autoscaling-auth:report node-js-app
dokku scheduler-k3s:autoscaling-auth:report --global
```

```
====> node-js-app autoscaling-auth information
      Datadog:                       configured
```

By default, the report will not display configured metadata - making it safe to include in Dokku report output. To include metadata and their values, add the `--include-metadata` flag:

```shell
dokku scheduler-k3s:autoscaling-auth:report node-js-app --include-metadata
```

```
====> node-js-app autoscaling-auth information
      Datadog:                       configured
      Datadog apiKey:                1234567890
      Datadog appKey:                asdfghjkl
      Datadog datadogSite:           us5.datadoghq.com
```

JSON output emits flat keys of the form `{trigger}.{metadata_key}` and includes the actual metadata values so export tools can reconstruct the configured state:

```shell
dokku scheduler-k3s:autoscaling-auth:report node-js-app --format json
```

A single configured metadata key can also be queried with a flag of the form `--scheduler-k3s-autoscaling-auth.{trigger}.{metadata_key}`. The returned value is masked in the same way as stdout output; use `--format json` to read the actual value:

```shell
dokku scheduler-k3s:autoscaling-auth:report node-js-app --scheduler-k3s-autoscaling-auth.datadog.apiKey
```

### Setting kernel sysctls

Kernel sysctls fall into two categories, and which one a sysctl belongs to determines how it must be set.

The kernel maintains a per-namespace copy of `net.*` (network namespace) as well as `kernel.shm*`, `kernel.msg*`, `kernel.sem`, and `fs.mqueue.*` (IPC namespace). These can be set on a single app's pods. Every other sysctl - including all of `vm.*`, and therefore `vm.max_map_count` - holds a single value shared by the entire machine, so it cannot be scoped to a pod and must be applied to the node itself.

#### Namespaced sysctls

Namespaced sysctls are set with the `docker-options` plugin, and are translated into the pod's `securityContext.sysctls`. A `ps:restart` is required to apply them. Pass `--process` to `docker-options:add` to set a sysctl on a single process type.

```shell
dokku docker-options:add node-js-app deploy "--sysctl net.ipv4.ip_unprivileged_port_start=1024"
```

Passing a non-namespaced sysctl this way fails the deploy rather than silently dropping the value, since it provably cannot take effect within a pod. Note this differs from the `docker-local` scheduler, where such an option is passed straight through to `docker run`.

Kubernetes further splits namespaced sysctls into a _safe_ list that any pod may set, and everything else. A sysctl outside the safe list - `net.core.somaxconn`, for example - is rejected at pod admission unless the node's kubelet was started with a matching `allowed-unsafe-sysctls` value, which can be supplied at cluster initialization or when joining a node.

```shell
dokku scheduler-k3s:initialize --kubelet-args allowed-unsafe-sysctls=net.core.somaxconn
```

Dokku does not enforce the safe list itself, as its membership changes between Kubernetes releases. Only the namespaced/non-namespaced distinction, which is a property of the kernel, is validated.

#### Non-namespaced sysctls

Non-namespaced sysctls are a property of the node, not of any app, and are managed with the `node-sysctls:set` command. Dokku applies them via a privileged DaemonSet, so they reach every node without being told which nodes exist, cover nodes joined later, and are reapplied after a node reboots. The DaemonSet also re-applies them every 60 seconds, as the kubelet and kube-proxy reset some sysctls, such as `vm.overcommit_memory` or the conntrack limits, whenever k3s restarts. `scheduler-k3s:ensure-charts` re-renders the DaemonSets, so existing clusters pick up changes to them.

```shell
dokku scheduler-k3s:node-sysctls:set --global vm.max_map_count 262144
```

Omitting the value clears it.

```shell
dokku scheduler-k3s:node-sysctls:set --global vm.max_map_count
```

Clearing a sysctl stops Dokku managing it, but does not restore whatever the node had before. The last value written stays in place until that node reboots, which is how `sysctl -w` behaves everywhere else.

Sysctls can also be scoped to a [node profile](#node-profiles) with `--profile`, which applies them only to nodes joined with that profile.

```shell
dokku scheduler-k3s:node-sysctls:set --profile edge-workers vm.max_map_count 524288
```

A profile scope inherits everything set globally and overrides it on conflict, so each node is covered by exactly one DaemonSet and no two ever write the same value. Note that the server node created by `scheduler-k3s:initialize` never carries a profile label, so only globally-scoped sysctls reach it. When `scheduler-k3s:cluster:add` joins a node with a profile, it applies that profile's sysctls, including the ones it inherits, so a node joined with a profile created after the last sysctl change still receives them. If applying them fails, the node is still added and a warning suggests running `scheduler-k3s:ensure-charts`, which applies every scope's sysctls.

A profile created by an older Dokku may carry a name outside the [current rules](#adding-profiles), such as one containing uppercase or longer than 26 characters. Dokku cannot name a helm release after such a profile, so it is skipped with a warning and `node-sysctls:set --profile` refuses it. Recreate the profile under a valid name to give it sysctls; `scheduler-k3s:profiles:remove` still removes the old one.

The `--replace` flag writes the whole set for a scope in one call, taking `sysctl=value` pairs instead of a single name and value. Anything previously set for that scope and not named in the call is cleared, with the same caveat about the value staying on affected nodes until they reboot.

```shell
dokku scheduler-k3s:node-sysctls:set --replace --global vm.max_map_count=262144 vm.swappiness=10
```

Every pair is parsed before anything is written, so a rejected pair leaves the stored sysctls untouched. A pair without a `=`, a pair with an empty key, and a key named more than once are all rejected. An empty pair list is rejected rather than treated as a request to remove everything.

To remove every sysctl for a scope, use `scheduler-k3s:node-sysctls:clear`.

```shell
dokku scheduler-k3s:node-sysctls:clear --global
dokku scheduler-k3s:node-sysctls:clear --profile edge-workers
```

`node-sysctls:set` and `node-sysctls:clear` hold the [cluster lock](#resuming-and-recovering-an-upgrade) and, when the cluster can be reached, are refused while an [upgrade Job](#upgrading-k3s) is running, in both cases before the stored sysctls are changed. When the cluster cannot be reached, such as before `scheduler-k3s:initialize` runs, only the stored sysctls are changed, and the sysctls helm releases are left as they are for the rest of the command even if the cluster becomes reachable. When a kubeconfig exists, the command then logs a warning, and the change is applied by re-running the command or running `scheduler-k3s:ensure-charts` once the cluster can be reached. A sysctls helm release left in a `pending-install`, `pending-upgrade`, `pending-rollback` or `uninstalling` state, such as by an interrupted command, fails the command with the `helm rollback` or `helm uninstall` command that clears it when its scope still has sysctls. A scope left with no sysctls, such as after `node-sysctls:clear` or after `node-sysctls:set` unsets its last sysctl, has its release uninstalled instead, which clears the pending state, so the command succeeds. `scheduler-k3s:ensure-charts` and `scheduler-k3s:upgrade` check the releases of every scope that has sysctls before they change anything, and fail with the same command.

Clearing a scope removes its DaemonSet. As with clearing a single sysctl, the values it last wrote stay in place on affected nodes until they reboot.

Use `node-sysctls:report` to see the resolved set every scope's DaemonSet applies. A profile's entry therefore includes everything it inherits from the global scope.

```shell
dokku scheduler-k3s:node-sysctls:report
```

```
scope         sysctl                value
--global      vm.overcommit_memory  1
--global      vm.swappiness         20
edge-workers  vm.overcommit_memory  1
edge-workers  vm.swappiness         60
```

```shell
dokku scheduler-k3s:node-sysctls:report --format json
```

Because that report resolves each scope, a profile's entry does not distinguish a sysctl the profile sets itself from one it inherits. To report only the map each scope stores - the map its own `node-sysctls:set` and `node-sysctls:clear` calls write - add the `--stored` flag:

```shell
dokku scheduler-k3s:node-sysctls:report --stored
```

```
scope         sysctl                value
--global      vm.overcommit_memory  1
--global      vm.swappiness         20
edge-workers  vm.swappiness         60
```

The global scope stores exactly what it applies, so `--stored` reports the same thing for `--global` either way.

A configuration tool holding a declared map for a scope should compare it against `--stored`. Comparing against the resolved set never converges a profile, since a profile that stores nothing of its own still reports every globally-set sysctl.

The report covers every scope unless `--global` or `--profile` narrows it to one, the same way those flags scope `node-sysctls:set` and `node-sysctls:clear`. Only one of the two may be given.

```shell
dokku scheduler-k3s:node-sysctls:report --stored --profile edge-workers --format json
```

```json
{"edge-workers":{"vm.swappiness":"60"}}
```

The DaemonSet pulls `busybox` by default. On an air-gapped cluster or one behind a registry mirror, point it elsewhere:

```shell
dokku scheduler-k3s:set --global node-sysctls-image registry.internal/busybox:1.36
```

The `node-sysctls-pause-image` property is deprecated and ignored, as the DaemonSet no longer runs a pause container.

### Integrating Kustomize

Dokku supports integration with [Kustomize](https://kustomize.io/) to further customize the generated helm charts for app deployments. For example, a `config/kustomize/kustomization.yaml` file with the following contents will override the scale for each process deployed to `3`:

```yaml
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
resources:
- rendered.yaml
patches:
- patch: |-
    - op: replace
      path: /spec/replicas
      value: 3
  target:
      group: apps
      version: v1
      kind: Deployment
```

When using Kustomize with Dokku, all Kustomize-files _must_ be placed in the `config/kustomize` folder, with a `kustomization.yaml` file being the entrypoint to Kustomize. Dokku will render the helm chart to a `rendered.yaml` file, and then execute Kustomize with the `config/kustomize` folder as the context.

The folder can be changed with the `kustomize-root-path` property. The value must be a relative path within the app's source, and cannot be an absolute path or contain `..`.

For apps deployed from an image via `git:from-image` or `git:load-image`, the folder and its subfolders are read from the image's `WORKDIR`. The folder must not be a symlink in the image, or the deploy will fail. Symlinks within the folder that point outside of it are removed.

Every file a kustomization uses must be within the folder. Remote bases are not supported: entries in `resources`, `bases`, `components`, `generators`, `transformers` or `validators` that point at a git repository (such as `https://github.com/org/repo//deploy?ref=v1.0.0`, `github.com/org/repo`, `git@github.com:org/repo` or a `file://` url), and file paths elsewhere in a kustomization that are `http` or `https` urls, fail the deploy and `scheduler-k3s:preview`. This also applies to any kustomization in a subfolder that the kustomization includes. To use a remote base, copy its files into the folder and reference them by their relative path. The `allow-unrestricted-kustomize` property does not change this.

#### Kustomize output rules

Dokku checks the Kustomize output before it is applied. Resources Dokku rendered may be patched, with the following limits:

- The namespace cannot be changed.
- Labels and annotations that Dokku manages (see [Customizing Annotations and Labels](#customizing-annotations-and-labels)) cannot be added, removed or changed, including the labels on pod templates. Snippet annotations follow the `allow-snippet-annotations` property.
- Service selectors, types, `externalIPs` and `externalName`, Deployment selectors, Ingress hosts, Traefik IngressRoute match rules, HTTPRoute hostnames, parents and matches, ListenerSet listeners and parents, ReferenceGrants, BackendTrafficPolicy targets, Certificate `dnsNames`, and KEDA scale targets and hosts cannot be changed.
- Pod templates keep the pod and container `securityContext`, `hostNetwork`, `hostPID`, `hostIPC` and service account that Dokku rendered. Added volumes may use `configMap`, `secret`, `emptyDir`, `projected` or `persistentVolumeClaim` sources, and any other volume must match one Dokku rendered.
- Secrets, ConfigMaps and PersistentVolumeClaims referenced from a pod template, including `imagePullSecrets`, must be ones Dokku already references for the app or ones added by the kustomization.

Resources Dokku rendered may also be removed. New resources may be added if they are one of the following kinds: `ConfigMap`, `Secret`, `PodDisruptionBudget`, `HorizontalPodAutoscaler`, `NetworkPolicy` or `ServiceMonitor`. Added resources are placed in the app's namespace and labelled with `app.kubernetes.io/part-of: <app>`, and:

- `PodDisruptionBudget`, `NetworkPolicy` and `ServiceMonitor` selectors must include `app.kubernetes.io/part-of: <app>`.
- A `ServiceMonitor` may only select the app's namespace.
- A `HorizontalPodAutoscaler` must target one of the app's Deployments.

A deploy fails if the output breaks any of these rules. The checks can be disabled for every app by setting the global `allow-unrestricted-kustomize` property:

```shell
dokku scheduler-k3s:set --global allow-unrestricted-kustomize true
```

See the [Kustomize](https://kustomize.io/) website for more details on how to use Kustomize.

### Using kubectl remotely

> [!WARNING]
> Certain ports must be open for interacting with the remote kubernetes api. Refer to the [K3s networking documentation](https://docs.k3s.io/installation/requirements?os=debian#networking) for the required open ports between servers prior to running the command.

By default, Dokku assumes that all it controls all actions on the cluster, and thus does not expose the `kubectl` binary for administrators. To interact with kubectl, you will need to retrieve the `kubeconfig` for the cluster and configure your client to use that configuration.

```shell
dokku scheduler-k3s:show-kubeconfig
```

### Interacting with an external Kubernetes cluster

While the k3s scheduler plugin is designed to work with a Dokku-managed k3s cluster, Dokku can be configured to interact with any Kubernetes cluster by setting the global `kubeconfig-path` to a path to a custom kubeconfig on the Dokku server. This property is only available at a global level.

```shell
dokku scheduler-k3s:set --global kubeconfig-path /path/to/custom/kubeconfig
```

To set the default value, omit the value from the `scheduler-k3s:set` call:

```shell
dokku scheduler-k3s:set --global kubeconfig-path
```

The default value for the `kubeconfig-path` is the k3s kubeconfig located at `/etc/rancher/k3s/k3s.yaml`.

The system-upgrade-controller manifests are only applied by `scheduler-k3s:initialize`, `scheduler-k3s:ensure-charts` and `scheduler-k3s:upgrade` when every node in the cluster runs k3s, so it is not installed on external clusters such as EKS or GKE. A system-upgrade-controller installed on an external cluster by an earlier Dokku release is left in place. It can be removed by deleting its manifests:

```shell
kubectl delete -f https://github.com/rancher/system-upgrade-controller/releases/download/v0.21.1/system-upgrade-controller.yaml
kubectl delete -f https://github.com/rancher/system-upgrade-controller/releases/download/v0.21.1/crd.yaml
```

`scheduler-k3s:upgrade` refuses to run against an external cluster, whether it runs k3s or not, as Dokku does not manage its nodes. Upgrade external clusters with their own tooling, then run `scheduler-k3s:ensure-charts` to move the charts to the newest versions the cluster supports.

The default [ingress class](#choosing-an-ingress-class) uses the Gateway API, which many external clusters do not provide. `scheduler-k3s:ensure-charts` checks the kinds the cluster serves rather than its Kubernetes version:

- The `traefik-gateway`, `nginx-gateway` and `envoy-gateway` ingress classes need the `ListenerSet` kind in `gateway.networking.k8s.io/v1`.
- The `traefik-gateway` ingress class also needs the `TCPRoute` kind in `gateway.networking.k8s.io/v1`, as Traefik does not serve any route without it.
- The cluster must run a Kubernetes version that supports Traefik chart `43.0.0` when `traefik-gateway` is used, and cert-manager `v1.21.0` when the `cert-manager` chart is enabled.

Installing the Gateway API `v1.7.0` CRDs provides these kinds. To use an ingress class without the Gateway API instead, set the `ingress-class` property before running `scheduler-k3s:ensure-charts`:

```shell
dokku scheduler-k3s:set --global ingress-class nginx
```

### Customizing the Kubernetes context

When interacting with a custom Kubeconfig, the `kube-context` property can be set to specify a specific context within the kubeconfig to use. This property is available only at the global leve.

```shell
dokku scheduler-k3s:set --global kube-context lollipop
```

To set the default value, omit the value from the `scheduler-k3s:set` call:

```shell
dokku scheduler-k3s:set --global kube-context
```

The default value for the `kube-context` is an empty string, and will result in Dokku using the current context within the kubeconfig.

### Customizing Helm Chart Properties

Dokku includes a number of helm charts by default with settings that are optimized for Dokku. That said, it may be useful to further customize the charts for a given environment. Chart overrides are managed via the `scheduler-k3s:charts:set` command, which takes a `<chart-name>.<property>` argument and a value. Chart overrides are always global because helm charts are not managed on a per-app basis.

```shell
dokku scheduler-k3s:charts:set cert-manager.replicaCount 2
```

> [!NOTE]
> Property names follow dot-notation, as with `helm install --set`: each `.` separates a level of the chart's values, `\.` escapes a dot that is part of a key (such as `podAnnotations.example\.com/key`), and a key may end in a list index such as `tolerations[0].key`. Values are not parsed with Helm's `--set` syntax. The values `true`, `false` and `null` (in any case), `0` and integers that do not start with `0` are typed, a value wrapped entirely in double quotes is unquoted and kept a string (so `"9090"` stays a string), and every other value is kept verbatim as a string, including commas, braces, backslashes, JSON and decimal numbers such as `1.10`. Overrides are applied in sorted order, and setting both a key and one of its children, such as `controller` and `controller.replicas`, fails the command, as does setting the same key as both a map and a list, such as `tolerations.key` and `tolerations[0]`.

Chart overrides are values passed to a chart, not the version of the chart itself. Dokku pins the version of every chart it manages, and those versions are not user-configurable. The pinned versions are tracked in [`plugins/scheduler-k3s/dependencies.json`](https://github.com/dokku/dokku/blob/master/plugins/scheduler-k3s/dependencies.json), along with the Kubernetes versions each one is installed on.

Each chart is installed at the newest version that supports the lowest Kubernetes version running on any node in the cluster. When the pinned version requires a newer Kubernetes release than the cluster runs, Dokku installs an older version of the chart from the list of fallbacks in `dependencies.json` and logs a warning naming the Kubernetes version the pinned version requires. Running [`scheduler-k3s:upgrade`](#upgrading-k3s), which upgrades k3s on every node and then the charts, moves the chart to the pinned version.

When no known version of a chart supports the cluster's Kubernetes version:

- A chart that is already installed is left at its installed version, and a warning is logged.
- A chart that is not installed, or that is named via `--force` or `--charts`, fails the command before any chart is installed or upgraded.

Some chart upgrades step through intermediate versions (see [Chart upgrade callbacks](#chart-upgrade-callbacks)). Each intermediate version must also support the cluster's Kubernetes version, and the command fails before changing the cluster when one does not.

The `scheduler-k3s:ensure-charts` command upgrades an installed release that is older than the selected version. A release that is newer than the selected version, such as one installed by hand, is left in place unless the chart is forced with `--force` or `--charts`. A forced chart whose installed version is newer than the selected version is reinstalled at its installed version when that version supports the cluster's Kubernetes version, and fails the command before any chart is changed when it does not. Pass `--allow-downgrade` along with `--force` or `--charts` to reinstall such a chart at the selected version instead. Every chart named with `--charts` must be a chart Dokku manages, and an unknown name fails the command before anything is changed:

```shell
dokku scheduler-k3s:ensure-charts --charts traefik --allow-downgrade
```

A release counts as installed only when it has a deployed revision. When the newest revision of a release failed, such as after a timed out upgrade, the chart is upgraded from its last deployed version and reinstalled even when that version is the selected version, so re-running `scheduler-k3s:ensure-charts` resumes a run that stopped partway through. A failed `helm rollback` leaves no deployed revision, as it marks the last working revision `superseded` and the rollback itself `failed`. When the newest revision failed and none is deployed, the newest `superseded` revision counts as the deployed one, so the chart stays installed and is upgraded from that version.

An enabled chart whose deployed revision has no stored chart metadata, so that its installed chart version is unknown, stops the command before any chart is changed, as the upgrade hooks the chart needs depend on the version it is upgraded from. Passing `--force` or `--charts` does not get past this. The error names the release and namespace. Roll the release back to a revision whose chart version is known with `helm -n <namespace> history <release>` and `helm -n <namespace> rollback <release> <revision>`, or, if no revision has one, uninstall the release with `helm -n <namespace> uninstall <release>`, which removes its resources, and re-run the command.

Before any chart is changed, the command also loads every chart version it will install and checks the merged chart values, including chart overrides, against the schema the chart ships, so a value the chart rejects fails the command before anything is installed.

A release left in a `pending-install`, `pending-upgrade`, `pending-rollback` or `uninstalling` state, for example by a helm operation that was interrupted, stops the command before any chart is changed when the chart is to be installed or upgraded, as helm refuses to upgrade it. The error names the command that clears it: `helm -n <namespace> rollback <release>` for a pending upgrade or rollback, and `helm -n <namespace> uninstall <release>` for a pending install or an interrupted uninstall. Only run it when no other helm operation is running against the release. When an enabled chart left pending is not installed in this run, such as one already at its selected version, the command logs a warning naming the same command and continues. The ingress chart that the `ingress-class` property does not select is not checked, as it is never upgraded. The helm release of a [node sysctls](#non-namespaced-sysctls) scope that still has sysctls, left in one of these states, also stops the command before any chart is changed, as the command applies the node sysctls after the charts. The `scheduler-k3s:charts:report` command shows the status of each chart's newest release revision, which can be used to find a stuck release.

Property names may contain `/` (e.g. for Kubernetes-style annotation keys such as `service.annotations.prometheus\.io/scrape`, where the dot in the annotation key is escaped) and values may span multiple lines; both are preserved verbatim.

To unset a chart property, omit the value from the `scheduler-k3s:charts:set` call:

```shell
dokku scheduler-k3s:charts:set cert-manager.replicaCount
```

Configured chart overrides can be inspected with the `scheduler-k3s:charts:report` command. Without an argument, it lists every chart known to Dokku along with any configured overrides; passing a chart name scopes the report to that chart:

```shell
dokku scheduler-k3s:charts:report
dokku scheduler-k3s:charts:report cert-manager
dokku scheduler-k3s:charts:report --format json
```

> [!NOTE]
> The legacy form `dokku scheduler-k3s:set --global chart.<chart>.<property> <value>` continues to work but is deprecated and will be removed in a future major release. Migrate to `scheduler-k3s:charts:set` instead.

A `scheduler-k3s:ensure-charts` command with the `--force` flag is required after changing any chart properties in order to have them apply. This will install all charts, not just the ones that have changed.

```shell
dokku scheduler-k3s:ensure-charts --force
```

Alternatively, a comma separated list of chart names can be specified to only force install the specified charts:

```shell
dokku scheduler-k3s:ensure-charts --charts cert-manager
```

Chart downloads and the system manifests applied by `scheduler-k3s:ensure-charts` are retried up to 5 times with exponential backoff before the command fails.

#### Optional charts

Not every chart Dokku manages is needed by every cluster. Longhorn is only used by storage entries created with `--storage-class-name longhorn`, so it is not installed on new clusters. To install it, enable the chart and then run `scheduler-k3s:ensure-charts`:

```shell
dokku scheduler-k3s:charts:enable longhorn
dokku scheduler-k3s:ensure-charts
```

Any other chart that Dokku manages can be disabled with `scheduler-k3s:charts:disable`, after which `scheduler-k3s:initialize` and `scheduler-k3s:ensure-charts` skip it, even when `--force` or `--charts` is passed:

```shell
dokku scheduler-k3s:charts:disable longhorn
```

The `traefik`, `ingress-nginx`, `nginx-gateway-fabric` and `envoy-gateway` charts cannot be enabled or disabled, as the [ingress class](#choosing-an-ingress-class) decides which of them is installed. When the `ingress-class` property is changed on an existing cluster, `scheduler-k3s:ensure-charts` uninstalls the controller that is no longer selected right before it installs the selected one, and waits until the old controller's `LoadBalancer` services are gone so the two do not contend for ports 80 and 443. The `dokku-gateway` release is removed before its controller, and installed after the new one. Switching between `traefik` and `traefik-gateway` reinstalls the `traefik` chart with different values instead of uninstalling it. When the selected controller is already installed at its selected version, such as after a run that stopped partway through, the controller that is no longer selected is still uninstalled. Apps must then be redeployed to pick up the new ingress class.

The `keda-add-ons-http` chart requires the `keda` chart. When `keda-add-ons-http` would be installed or upgraded while `keda` is disabled, or while `keda` is neither installed nor being installed in the same run, `scheduler-k3s:ensure-charts` fails before any chart is changed. The error says whether `keda` is disabled or is enabled but not installed in this run, and is left out when `keda` itself fails to be planned, as that error is already shown. Disabling `keda` with `scheduler-k3s:charts:disable` logs a warning naming the charts that require it, which should be disabled as well.

A chart that has not been explicitly enabled or disabled is managed when it is already installed on the cluster. Clusters created before Longhorn became optional therefore continue to receive Longhorn upgrades. A chart that is neither explicitly configured nor installed uses its default, which is enabled for every chart except `longhorn`.

Disabling a chart does not uninstall it. Dokku stops upgrading the release and leaves it in place. To remove it, uninstall the helm release with `helm uninstall` after disabling the chart.

> [!WARNING]
> Uninstalling Longhorn deletes the volumes it manages, along with any data stored in them.

The `scheduler-k3s:charts:report` command shows whether each chart is enabled and where that state comes from: `property` when it was explicitly set, `installed` when the release already exists, and `default` otherwise. The ingress chart that the `ingress-class` property does not select is shown as disabled, with the source `ingress-class`. The `Chart release status` field shows the status of the newest revision of the chart's helm release, such as `deployed`, `failed` or `pending-upgrade`, and is empty when the release does not exist or the cluster cannot be reached. The explicitly set value is also exposed as the `--scheduler-k3s-global-chart-enabled.<chart-name>` key of `scheduler-k3s:report --global`.

#### Replacing the entire chart override set

The per-property form above changes one chart override at a time, so matching the stored overrides for a chart to a declared set means computing the difference and issuing one command per added, changed and removed property. The `--replace` flag writes the whole override map for a chart in a single call, taking the chart name followed by `property=value` pairs instead of a single `<chart-name>.<property>` argument and value.

```shell
dokku scheduler-k3s:charts:set --replace cert-manager replicaCount=2 webhook.replicaCount=2
```

Anything previously stored for that chart and not named in the call is removed. Overrides for other charts are left untouched.

Every pair is parsed before anything is written, so a rejected pair leaves the stored overrides untouched. A pair without a `=`, a pair with an empty property, and a property named more than once are all rejected. Only the first `=` in a pair separates the property from the value, so values may themselves contain `=`.

A pair ending in `=` stores an empty value, which the per-property form cannot express - there, an empty value deletes the property instead.

```shell
dokku scheduler-k3s:charts:set --replace cert-manager podLabels.team=
```

> [!NOTE]
> An empty pair list is rejected rather than treated as a request to remove everything, so a generated list that expands to nothing cannot silently drop a chart's overrides. Use `scheduler-k3s:charts:clear` for that.

#### Clearing chart overrides

The `scheduler-k3s:charts:clear` command removes every override configured for a chart.

```shell
dokku scheduler-k3s:charts:clear cert-manager
```

As with any other chart property change, a `scheduler-k3s:ensure-charts --force` or `scheduler-k3s:ensure-charts --charts <chart>` call is required after replacing or clearing chart overrides in order to have them apply.

### Persistent storage

K3s apps mount persistent volumes through the Dokku storage plugin. A `storage:create --scheduler k3s` call provisions a PersistentVolumeClaim through a small per-entry helm release; `storage:mount <app> <name> --container-dir <path>` then attaches it to an app. Because storage entries are global, the same PVC can be mounted into multiple apps (for `ReadWriteMany` workloads) or into the same app at multiple subpaths.

Longhorn is not installed by default. Enable it with `dokku scheduler-k3s:charts:enable longhorn` followed by `dokku scheduler-k3s:ensure-charts` before creating storage entries that use the `longhorn` storage class. See [Optional charts](#optional-charts) for more details.

```shell
# dynamically-provisioned PVC backed by Longhorn
dokku storage:create demo-data \
  --scheduler k3s \
  --size 2Gi \
  --access-mode ReadWriteOnce \
  --storage-class-name longhorn

dokku storage:mount demo demo-data --container-dir /data
dokku storage:wait demo-data
git push dokku master
```

For a hostPath-backed PV (no StorageClass), pass `<path>` as the second positional argument and omit `--storage-class-name`. A `<path>` that is not a directory directly inside `/var/lib/dokku/data/storage` can only be used by `root` on the Dokku server, see [Host paths outside the storage directory](/docs/advanced-usage/persistent-storage.md#host-paths-outside-the-storage-directory). The plugin renders both the PV and the PVC into the entry's helm release. The `--reclaim-policy` flag (`Retain` or `Delete`) controls whether the underlying PV survives `storage:destroy`. When the entry's helm release is left in a `pending-install`, `pending-upgrade`, `pending-rollback` or `uninstalling` state, such as by an interrupted command, the storage command fails with the `helm rollback` or `helm uninstall` command that clears it. Annotations and labels set via `storage:annotations:set` and `storage:labels:set` propagate to both the PVC and the PV so backup tools (Velero, Longhorn snapshots) can find them.

A hostPath directory only exists on one node, so after a successful deploy Dokku pins each unpinned `ReadWriteOnce` or `ReadWriteOncePod` hostPath PV the app mounts to the node its running pods use, by adding a required node affinity on `kubernetes.io/hostname`. Later pods mounting the PV, such as those moved by a node drain, are then scheduled on that node only. Pods that are terminating, such as those replaced by the deploy, and pods started by `storage:exec` are not counted. When the pods mounting the PV run on several nodes, the data is already split between them, and when no pod mounting it is running, the PV is left unpinned with a warning. The node affinity of a PV cannot be changed once set: to move the data to another node, copy it there and recreate the storage entry. A `ReadWriteMany` or `ReadOnlyMany` hostPath PV is never pinned, as its path is expected to be shared between nodes, such as a network mount present on every node.

`storage:exec` runs its command in a temporary pod that mounts the PVC, and deletes the pod when the command exits or Dokku receives `SIGINT`, `SIGTERM` or `SIGHUP`. Sessions are limited to 24 hours, after which Kubernetes stops the pod, so a pod left behind by a killed Dokku process does not hold the PVC forever. The stopped pod is kept until Kubernetes garbage collects it or the next `storage:exec` of the same entry deletes it.

`storage:mount --process-type <proc>` scopes a volume to a single process type, so only that deployment's pods mount the PVC; a mount left in the default `_default_` scope is mounted by every deployment. Cron jobs are keyed by a generated cron ID rather than a Procfile process type, so they mount default-scoped volumes only. Only deploy-phase attachments are mounted on k3s - `--phase run` has no effect here.

The legacy `storage:mount <app> <host>:<container>` colon form is rejected on k3s apps; create a named entry instead. See [Persistent Storage](/docs/advanced-usage/persistent-storage.md) for the full command reference.

### Compatibility with installed system charts

App deploys are rendered for the system charts installed on the cluster, so an app deploys correctly on a cluster whose charts were capped to an older version, were installed by hand, or have not yet been upgraded by `scheduler-k3s:ensure-charts`:

- Wildcard domains use the Traefik rule syntax of the installed Traefik version.
- Traefik resources use the `traefik.io/v1alpha1` API, or `traefik.containo.us/v1alpha1` on Traefik releases older than 2.10 that only serve the older API.
- Routes added via `proxy:route:set` whose path contains characters that ingress-nginx 1.12 and later reject for `Prefix` paths are rendered with the `ImplementationSpecific` path type, which ingress-nginx also matches as a prefix.
- Certificates set the private key rotation policy and the number of retained certificate requests explicitly, so they behave the same on every cert-manager version.

Before a deploy installs anything, Dokku checks that the cluster serves every component the app needs, and fails with a message naming each missing component and how to install it:

- Apps with domains on the `traefik` ingress class need the Traefik CRDs.
- Apps with domains on the `nginx` ingress class need the `nginx` `IngressClass`.
- Apps with domains on a Gateway API ingress class need the [Gateway API kinds](#interacting-with-an-external-kubernetes-cluster) of that class, and the `dokku` `Gateway` in the namespace of its controller, which `scheduler-k3s:ensure-charts` installs.
- Apps with letsencrypt certificates need cert-manager.
- Apps with Keda autoscaling need Keda, and apps with an `http` autoscaling trigger also need the Keda HTTP add-on.
- Apps with mounted storage need the storage class of each storage entry. The `longhorn` storage class requires the [optional Longhorn chart](#optional-charts).

These checks look at what the cluster serves rather than at the charts Dokku installed, so components installed by other means also satisfy them.

A deploy also fails before anything is installed when the app's helm release is left in a `pending-install`, `pending-upgrade`, `pending-rollback` or `uninstalling` state, such as by a deploy that was interrupted. The error names the command that clears it: `helm -n <namespace> rollback <app>` for a pending upgrade or rollback, and `helm -n <namespace> uninstall <app>` for a pending install or an interrupted uninstall. Only run it when no other deploy of the app is running.

A deploy also fails while [`scheduler-k3s:upgrade`](#upgrading-k3s) has an upgrade Job that has not finished, as the Kubernetes API server restarts while k3s is upgraded. Deploy after the upgrade finishes.

### Chart upgrade callbacks

Some chart version transitions require side-effects that a plain `helm upgrade` cannot perform. For example, the upgrade of `keda-add-ons-http` to `0.12.2` introduces breaking changes to deployment selectors, which are immutable in Kubernetes; the chart-managed deployments must be deleted before the upgrade can proceed.

Dokku handles these cases internally by registering version-targeted pre-upgrade and post-upgrade callbacks against affected charts. When `scheduler-k3s:ensure-charts` runs, the deployed chart version is compared against the registered callbacks: any whose target version is greater than the currently deployed version and at most the selected chart version are executed in ascending semver order, each bracketed around an upgrade to that intermediate version. A final upgrade to the selected chart version then completes the run.

Dokku uses callbacks for the following upgrades:

- `cert-manager` is upgraded one minor release at a time, as cert-manager does not support skipping minor releases. Releases before `v1.15` are installed with the `installCRDs` value in place of `crds.enabled`. The `installCRDs` value follows a `crds.enabled` chart override when one is set, an explicit `installCRDs` chart override is kept, and it otherwise defaults to `true`.
- `longhorn` is upgraded one minor release at a time, as Longhorn does not support skipping minor releases. After each upgrade, Dokku waits up to 15 minutes for Longhorn to report that it runs the new version. Before the upgrade to `1.10`, which removes the `v1beta1` Longhorn API, Dokku checks that every Longhorn CRD stores `v1beta2` objects only, and stops with a link to the Longhorn migration steps when one does not. When the installed Longhorn is already at `1.9.2` or later, this check runs before any chart is changed. After the upgrade to `1.12`, Dokku recreates the Longhorn admission webhooks when their certificate authority uses an elliptic curve key, which Longhorn `1.12` cannot load. Longhorn `1.13` requires Kubernetes 1.34, so older clusters stay on Longhorn `1.12`.
- `traefik` is upgraded from Traefik v2 to Traefik v3 in a single step. Its CRDs are applied before every upgrade, and the wildcard rules of existing Dokku-managed `IngressRoute` resources are rewritten to the Traefik v3 syntax after the upgrade.
- `system-upgrade-controller` releases after `v0.13` no longer grant their service account `cluster-admin`. As the role of a `ClusterRoleBinding` cannot be changed, Dokku deletes the `system-upgrade` binding before applying the new manifest when it still grants `cluster-admin`.

A callback may also:

- Mark a version boundary without stopping at that version. Its pre-upgrade callback then runs before the next upgrade, and its post-upgrade callback runs after it.
- Change the helm values used for its intermediate upgrade only, for charts whose values changed shape between versions.

Helm creates the CRDs shipped with a chart when the chart is first installed, but never updates them. For charts whose CRDs change between versions, Dokku applies the CRDs of each version with server-side apply before upgrading to that version.

The manifests applied by `scheduler-k3s:initialize` and `scheduler-k3s:ensure-charts` may also have callbacks that run before they are applied, for changes `kubectl apply` cannot make, such as replacing a resource whose fields are immutable.

These callbacks are not user-configurable. Failures during a callback or its surrounding upgrade abort the run, and a subsequent `scheduler-k3s:ensure-charts` resumes from the current state. Post-upgrade callbacks are recorded before the upgrade they follow, and a callback that did not succeed, such as one that failed after its upgrade completed, is retried by the next `scheduler-k3s:ensure-charts` run before any chart is installed. Checks that would otherwise run before any chart is changed, such as the Longhorn CRD check, run right after that retry for a chart that has one, as the retried callback may be what they depend on. The callbacks of a chart that is disabled, or that the `ingress-class` property does not select, are kept without being retried, and a warning names them on every run. They are retried once the chart is enabled again. Pass `--charts <chart>` to `scheduler-k3s:ensure-charts` to drop the recorded callbacks of that chart, such as one that keeps failing, without running them. `--force` drops the recorded callbacks of disabled and unselected charts, and still retries those of every other chart.

## Scheduler Interface

The following sections describe implemented and unimplemented scheduler functionality for the `k3s` scheduler.

### Implemented Commands and Triggers

This plugin implements various functionality through `plugn` triggers to integrate with Docker for running apps on a single server. The following functionality is supported by the `scheduler-k3s` plugin.

- `apps:clone`
- `apps:destroy`
- `apps:rename`
- `docker-options`:
    - The following docker options are translated into their kubernetes equivalents:
        - `--cap-add`
        - `--cap-drop`
        - `--privileged`
        - `--sysctl` (namespaced sysctls only, see [Setting kernel sysctls](#setting-kernel-sysctls))
    - `--cap-add` and `--privileged` can only be added by `root` on the Dokku server. See [Options that require root](/docs/advanced-usage/docker-options.md#options-that-require-root).
    - Options added with `--process` are combined with the app-wide `deploy` options for the deployment of that process type. Capabilities from both are applied. When both set `--privileged` or the same sysctl, the value scoped to the process type is used.
    - Cron tasks and `dokku run` use the app-wide options of the `run` phase, and do not use the `deploy` options.
- `cron`
    - A cron task pod evicted or preempted, such as during a node drain, is replaced instead of failing the run. A run that cannot start within 5 minutes of its schedule, such as while the controller manager restarts, is skipped.
- `enter`
- `deploy`
- healthchecks
    - Due to Kubernetes limitations, only a single healthcheck is supported for each of the `liveness`, `readiness`, and `startup` healthchecks
    - Due to Kubernetes limitations, content checks are not supported
    - Ports specified in the `app.json` are ignored in favor of the container port on the port mapping detected
- `logs`
- `nginx`
    - These are only supported on the `nginx` ingress class
    - Properties set by the `nginx` plugin will be respected, either by turning them into annotations or creating a custom server/location snippet that the `ingress-nginx` project can use. A `ps:restart` after changing any nginx properties is required in order to have them apply.
    - The `nginx:access-logs` and `nginx:error-logs` commands will fetch logs from one running `ingress-nginx` pod.
    - The `nginx:show-config` command will retrieve any `server` blocks associated with a domain attached to the app from one running `ingress-nginx` pod.
- `ps:restart`
    - Supports targeting a single process type, see [Restarting apps](#restarting-apps)
- `ps:stop`
    - Cron tasks are suspended until the app is started again. Until then, `cron:resume` and `cron:set` only save the setting
    - If autoscaling starts the processes of a stopped app again, `ps:report` shows `mixed` as its running state, and `ps:start` deploys the app
- `run`
    - The `scheduler-post-run` trigger is not always triggered
- `run:detached`
    - A pod evicted or preempted, such as during a node drain, is replaced, running the command again. Attached runs are not retried.
- `run:list`

### Unimplemented command functionality

- `run:logs`
- `ps:inspect`

The following Dokku functionality is not implemented at this time.

- `vector` log integration
- persistent storage

### Logging support

App logs for the `logs` command are fetched by Dokku from running containers via the Kubernetes api. While the `k3s` scheduler does not integrate with the `logs:vector-*` subcommands, it does respect the global `vector-sink` logs property. When that property is set, the `scheduler-k3s:ensure-charts` command can be utilized to reconfigure vector to ship kubernetes logs to the provided sink.

To setup log shipping, configure the global `vector-sink` property for the `logs` plugin.. Note that this can be run before _or_ after the `scheduler-k3s:ensure-charts` command - if run before, the `scheduler-k3s:ensure-charts` subcommand will pick up the value.

```shell
dokku logs:set --global vector-sink "console://?encoding[codec]=json"
```

Next, run the `scheduler-k3s:ensure-charts` command with the `vector` chart to force the `k3s` scheduler to reconfigure vector with the specified sink:

```shell
dokku scheduler-k3s:ensure-charts --charts vector
```

Please see the [vector logs documentation](/docs/deployment/logs.md#configuring-a-log-sink) for more information on specifying vector sinks.

Sinks set through `vector.customConfig` chart overrides are passed to Vector as written. Vector `0.64` and later reject a boolean for options such as `healthcheck`, so set `vector.customConfig.sinks.<sink>.healthcheck.enabled` instead of `vector.customConfig.sinks.<sink>.healthcheck`. See the [log sink DSN format](/docs/deployment/logs.md#log-sink-dsn-format) for the affected options.

#### Shipping cron task logs

The global `vector-cron-sink` property is also respected. When set, logs from cron task pods are routed to that sink instead of the sink configured for everything else, matching the behavior described in the [cron task log sink documentation](/docs/deployment/logs.md#configuring-a-cron-task-log-sink).

```shell
dokku logs:set --global vector-cron-sink "console://?encoding[codec]=text"
dokku scheduler-k3s:ensure-charts --charts vector
```

As with `vector-sink`, only the global property is respected - a per-app `vector-cron-sink` has no effect on the `k3s` scheduler.

Cron events carry the same `dokku_app` and `dokku_cron_id` fields as they do on the `docker-local` scheduler, so sink configuration referencing them is portable between the two.

Two differences are worth noting:

- Templated values must be base64 encoded. Sink values containing `{{ }}` are interpreted by Helm at chart install time rather than by Vector, so the `base64enc:` form documented under [log sink DSN format](/docs/deployment/logs.md#log-sink-dsn-format) is required.
- The `file` sink is not useful here. Vector runs as a DaemonSet agent, so a file path resolves to whichever node the agent is running on rather than to durable shared storage. Use a network sink and reference `dokku_cron_id` as a field instead of as a path component.

### Supported Resource Management Properties

The `k3s` scheduler supports a minimal list of resource _limits_ and _reservations_:

- cpu: is specified in number of CPUs a process can access.
- memory: should be specified with a suffix of `b` (bytes), `k` (kilobytes), `m` (megabytes), `g` (gigabytes), `t` (terabytes) or `p` (petabytes). Suffixes are case-insensitive and may be followed by `i` and/or `b`, such as `512Mi`, `1G`, or `1GiB`. Units are binary, so `1G` and `1Gi` are equivalent. Default unit is `Mi` (megabytes).

If unspecified for any task, the default reservation will be `.1` CPU and `128Mi` RAM, with no limit set for either CPU or RAM. This is to avoid issues with overscheduling pods on a cluster. To avoid issues, set more specific values for at least resource reservations. If unbounded utilization is desired, set CPU and Memory to `0m` and `0Mi`, respectively.

> [!NOTE]
> Scheduled cron tasks use the resource limits and reservations of the whole app, then those set for the process type `cron`, then those set for the cron ID of the task. The most specific value of each resource wins. See [Settings for cron tasks](/docs/processes/scheduled-cron-tasks.md#settings-for-cron-tasks).

## Properties

### Settable properties

> [!NOTE]
> The `Report flags` column lists the CLI argument names accepted by `scheduler-k3s:report`. The JSON keys emitted by `scheduler-k3s:report --format json` are the same names with the leading `--scheduler-k3s-` stripped (e.g. `deploy-timeout`, `global-deploy-timeout`, `computed-deploy-timeout`). Legacy keys with the `scheduler-k3s-` prefix are also emitted during the 0.38.x deprecation window and will be removed in a future major release.

| Property | Scope | Default | Report flags | Description |
| --- | --- | --- | --- | --- |
| `allow-snippet-annotations` | global only | `false` | `--scheduler-k3s-global-allow-snippet-annotations`, `--scheduler-k3s-computed-allow-snippet-annotations` | When `true`, `nginx.ingress.kubernetes.io/*-snippet` annotations may be set with `scheduler-k3s:annotations:set` |
| `allow-unrestricted-kustomize` | global only | `false` | `--scheduler-k3s-global-allow-unrestricted-kustomize`, `--scheduler-k3s-computed-allow-unrestricted-kustomize` | When `true`, Kustomize output is applied without the [Kustomize output rules](#kustomize-output-rules) checks |
| `cert-issuer-kind` | app + global | `ClusterIssuer` | `--scheduler-k3s-cert-issuer-kind`, `--scheduler-k3s-global-cert-issuer-kind`, `--scheduler-k3s-computed-cert-issuer-kind` | Kind of the manually managed cert-manager issuer referenced by `cert-issuer-name`, either `Issuer` or `ClusterIssuer` |
| `cert-issuer-name` | app + global | none | `--scheduler-k3s-cert-issuer-name`, `--scheduler-k3s-global-cert-issuer-name`, `--scheduler-k3s-computed-cert-issuer-name` | Name of a manually managed cert-manager issuer to request certificates from, taking precedence over the letsencrypt integration. Set to `false` to opt an app out of a global value |
| `deploy-timeout` | app + global | `300s` | `--scheduler-k3s-deploy-timeout`, `--scheduler-k3s-global-deploy-timeout`, `--scheduler-k3s-computed-deploy-timeout` | Timeout for a single helm install/upgrade cycle |
| `image-pull-secrets` | app + global | none | `--scheduler-k3s-image-pull-secrets`, `--scheduler-k3s-global-image-pull-secrets`, `--scheduler-k3s-computed-image-pull-secrets` | Name of the Kubernetes secret used to pull private images. Must be a valid Kubernetes object name |
| `ingress-class` | global only | `traefik-gateway` | `--scheduler-k3s-global-ingress-class`, `--scheduler-k3s-computed-ingress-class` | [Ingress class](#choosing-an-ingress-class) used for app ingresses: `traefik-gateway`, `nginx-gateway`, `envoy-gateway`, `traefik` or `nginx`. Must be a valid Kubernetes object name |
| `kube-context` | global only | none | `--scheduler-k3s-global-kube-context`, `--scheduler-k3s-computed-kube-context` | Kube context name used by helm and kubectl invocations |
| `kubeconfig-path` | global only | `/etc/rancher/k3s/k3s.yaml` | `--scheduler-k3s-global-kubeconfig-path`, `--scheduler-k3s-computed-kubeconfig-path` | Filesystem path to the kubeconfig used to talk to the cluster |
| `kustomize-root-path` | app + global | `config/kustomize` | `--scheduler-k3s-kustomize-root-path`, `--scheduler-k3s-global-kustomize-root-path`, `--scheduler-k3s-computed-kustomize-root-path` | Relative path within the app to a kustomize root applied after the helm install |
| `letsencrypt-email-prod` | app + global | none | `--scheduler-k3s-letsencrypt-email-prod`, `--scheduler-k3s-global-letsencrypt-email-prod`, `--scheduler-k3s-computed-letsencrypt-email-prod` | Contact email for production certificates. App-level values render a per-app namespaced Issuer; otherwise the shared production ClusterIssuer is used. Must be a plain email address |
| `letsencrypt-email-stag` | app + global | none | `--scheduler-k3s-letsencrypt-email-stag`, `--scheduler-k3s-global-letsencrypt-email-stag`, `--scheduler-k3s-computed-letsencrypt-email-stag` | Contact email for staging certificates. App-level values render a per-app namespaced Issuer; otherwise the shared staging ClusterIssuer is used. Must be a plain email address |
| `letsencrypt-server` | app + global | `prod` | `--scheduler-k3s-letsencrypt-server`, `--scheduler-k3s-global-letsencrypt-server`, `--scheduler-k3s-computed-letsencrypt-server` | ACME directory (`prod` or `staging`) used for app certificates, or `false` to disable all automatic certificate issuance |
| `namespace` | app + global | `default` | `--scheduler-k3s-namespace`, `--scheduler-k3s-global-namespace`, `--scheduler-k3s-computed-namespace` | Kubernetes namespace into which the app's resources are installed. Must be a valid Kubernetes namespace name. See the warning in [Changing deployment settings](#changing-deployment-settings) before changing it |
| `network-interface` | global only | `eth0` | `--scheduler-k3s-global-network-interface`, `--scheduler-k3s-computed-network-interface` | Host network interface used by k3s |
| `node-sysctls-image` | global only | `busybox:1.36` | `--scheduler-k3s-global-node-sysctls-image`, `--scheduler-k3s-computed-node-sysctls-image` | Image used to apply node-level sysctls, override for air-gapped clusters |
| `node-sysctls-pause-image` | global only | `registry.k8s.io/pause:3.9` | `--scheduler-k3s-global-node-sysctls-pause-image`, `--scheduler-k3s-computed-node-sysctls-pause-image` | Deprecated and ignored, the node sysctls daemonset no longer runs a pause container |
| `rollback-on-failure` | app + global | `false` | `--scheduler-k3s-rollback-on-failure`, `--scheduler-k3s-global-rollback-on-failure`, `--scheduler-k3s-computed-rollback-on-failure` | When `true`, helm rolls back the release if a deploy fails |
| `shm-size` | app + global | none | `--scheduler-k3s-shm-size`, `--scheduler-k3s-global-shm-size`, `--scheduler-k3s-computed-shm-size` | `/dev/shm` size override applied to app containers, as a Kubernetes quantity such as `256Mi` |
| `upgrade-concurrency` | global only | `1` | `--scheduler-k3s-global-upgrade-concurrency`, `--scheduler-k3s-computed-upgrade-concurrency` | Number of agent nodes `scheduler-k3s:upgrade` upgrades at once. Server nodes are always upgraded one at a time |
| `upgrade-drain` | global only | `false` | `--scheduler-k3s-global-upgrade-drain`, `--scheduler-k3s-computed-upgrade-drain` | When `true`, `scheduler-k3s:upgrade` drains each node before upgrading it, rather than only cordoning it |
| `upgrade-window-days` | global only | none | `--scheduler-k3s-global-upgrade-window-days`, `--scheduler-k3s-computed-upgrade-window-days` | Comma-separated days on which `scheduler-k3s:upgrade` may upgrade nodes, as `0`-`6` or day names such as `mon` or `monday` |
| `upgrade-window-end-time` | global only | none | `--scheduler-k3s-global-upgrade-window-end-time`, `--scheduler-k3s-computed-upgrade-window-end-time` | End of the upgrade window, in `HH:MM` format |
| `upgrade-window-start-time` | global only | none | `--scheduler-k3s-global-upgrade-window-start-time`, `--scheduler-k3s-computed-upgrade-window-start-time` | Start of the upgrade window, in `HH:MM` format |
| `upgrade-window-time-zone` | global only | none (UTC) | `--scheduler-k3s-global-upgrade-window-time-zone`, `--scheduler-k3s-computed-upgrade-window-time-zone` | Time zone of the upgrade window, such as `Europe/Paris` |
| `token` | global only | none | `--scheduler-k3s-global-token` (masked as `*******` in default stdout output; the raw value is returned when queried via `--format json` or when this flag is requested explicitly) | Cluster join token used by `scheduler-k3s:cluster-add`. See [Changing the cluster token](#changing-the-cluster-token) before changing it on an existing cluster |
| `chart-enabled.<chart-name>` | global only | none | `--scheduler-k3s-global-chart-enabled.<chart-name>` (dynamic per chart) | Whether the chart named `<chart-name>` is installed and upgraded. Manage this via the `scheduler-k3s:charts:enable` and `scheduler-k3s:charts:disable` commands. |
| `chart.<chart-name>.<property>` | global only | none | `--scheduler-k3s-global-chart.<chart-name>.<property>` (dynamic per chart/property) | Override a value injected into the helm chart named `<chart-name>` (one row per chart/property pair). Manage these via the dedicated `scheduler-k3s:charts:set` / `scheduler-k3s:charts:report` commands; the `scheduler-k3s:set`/`scheduler-k3s:report` form is deprecated. |
