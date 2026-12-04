# Falcon Cluster Guard

## About FalconClusterGuard Custom Resource (CR)
Falcon Operator introduces the FalconClusterGuard Custom Resource (CR) to the cluster. The resource is meant to install, configure, and uninstall Falcon Cluster Guard on the cluster. FalconClusterGuard combines the Falcon Cluster Guard Controller, the Falcon Linux Node Sensor, and the Falcon Image Analyzer into a single resource, deploying a Cluster Guard Controller Deployment (for admission control and cluster visibility), a DaemonSet (for node-level protection), and optionally an Image Analyzer Deployment (for image assessment at runtime) from a single manifest.

> [!IMPORTANT]
> `FalconClusterGuard` is recommended for new deployments. `FalconNodeSensor`, `FalconAdmission`, and `FalconImageAnalyzer` remain supported, and existing resources can be deleted and replaced with a `FalconClusterGuard` resource. Do not run them alongside a `FalconClusterGuard` that deploys the same component.
>
> Only one FalconClusterGuard can run per cluster.

### FalconClusterGuard CR Configuration using CrowdStrike API Keys
To start the FalconClusterGuard installation using CrowdStrike API Keys to allow the operator to determine your Falcon Customer ID (CID) as well as pull down the CrowdStrike Falcon Cluster Guard image, please create the following FalconClusterGuard resource to your cluster.

> [!IMPORTANT]
> You will need to provide CrowdStrike API Keys and CrowdStrike cloud region for the installation. It is recommended to establish new API credentials for the installation at https://falcon.crowdstrike.com/support/api-clients-and-keys, required permissions are:
> * Falcon Images Download: **Read**
> * Sensor Download: **Read**
>
> When the Image Analyzer is enabled (`imageAnalyzer.enabled: true`), the following permissions are also required:
> * Falcon Container CLI: **Write**
> * Falcon Container Image: **Read/Write**

Example:

```yaml
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconClusterGuard
metadata:
  name: falcon-clusterguard
spec:
  falcon:
    tags:
      - test-cluster
      - dev
  falcon_api:
    client_id: PLEASE_FILL_IN
    client_secret: PLEASE_FILL_IN
    cloud_region: autodiscover
  registry:
    type: crowdstrike
```

To also deploy the Falcon Image Analyzer, enable it under `imageAnalyzer`:

```yaml
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconClusterGuard
metadata:
  name: falcon-clusterguard
spec:
  falcon_api:
    client_id: PLEASE_FILL_IN
    client_secret: PLEASE_FILL_IN
    cloud_region: autodiscover
  registry:
    type: crowdstrike
  imageAnalyzer:
    enabled: true
    clusterName: PLEASE_FILL_IN
```

### FalconClusterGuard Reference Manual

#### Falcon API Settings
| Spec                     | Description                                                                                                                                                                                                                          |
|:-------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falcon_api.client_id     | (optional) CrowdStrike API Client ID                                                                                                                                                                                                 |
| falcon_api.client_secret | (optional) CrowdStrike API Client Secret                                                                                                                                                                                             |
| falcon_api.cloud_region  | (optional) CrowdStrike cloud region (allowed values: autodiscover, us-1, us-2, eu-1, us-gov-1, us-gov-2);<br> Falcon API credentials or [Falcon Secret with credentials](#falcon-secret-settings) are required if `cloud_region: autodiscover`;<br> `autodiscover` cannot be used for us-gov-1 or us-gov-2 |
| falcon_api.cid           | (optional) CrowdStrike Falcon CID API override; Required for us-gov-2                                                                                                                                                                |
| falcon_api.host_override | (optional) Hostname of the CrowdStrike API endpoint to use, for example `api.crowdstrike.com`. When set, `cloud_region` is not used to select the API endpoint                                                                     |

#### FalconClusterGuard Configuration Settings
| Spec                      | Description                                                                                                                                                                                     |
|:--------------------------|:------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| installNamespace          | (optional) Override the default namespace of `falcon-system`                                                                                                                                    |
| image                     | (optional) Leverage a Falcon Cluster Guard image that is not managed by the operator; typically used with custom repositories; overrides all registry settings; might require imagePullSecrets to be set |
| version                   | (optional) Enforce particular Falcon Cluster Guard version to be installed (example: "7.33", "7.33.0", "7.33.0-1409")                                                                          |
| imagePullPolicy           | (optional) Override the default image pull policy of IfNotPresent                                                                                                                               |
| imagePullSecrets          | (optional) List of references to secrets to use for pulling the image                                                                                                                           |
| registry.type                       | Specifies the source registry for the Falcon Cluster Guard image. Use `crowdstrike` to have the operator create an image pull secret for the CrowdStrike registry and, when `image` is not set and Falcon API credentials are configured, discover the image (default). Use `private` when the image is hosted in a private registry and image pull credentials are managed separately via `imagePullSecrets`. |
| registry.tls.insecure_skip_verify   | (optional) Skip TLS verification when connecting to the container image registry                                                                                                              |
| registry.tls.caCertificate          | (optional) A string containing an optionally base64-encoded Certificate Authority Chain for connecting to a registry with a self-signed TLS certificate                                       |
| registry.tls.caCertificateConfigMap | (optional) The name of a ConfigMap containing CA Certificate Authority Chains under keys ending in ".tls" for connecting to a registry with a self-signed TLS certificate (ignored when registry.tls.caCertificate is set) |
| certManager.enabled                 | (optional) Have cert-manager issue the Falcon Cluster Guard certificates instead of the operator. cert-manager must be installed before the operator starts. Default is `false`. See [Using cert-manager](#using-cert-manager). |
| certManager.issuerRef.name          | The cert-manager Issuer or ClusterIssuer that issues the admission webhook and Image Analyzer certificates. Required when `certManager.enabled` is `true`. |
| certManager.issuerRef.kind          | (optional) `Issuer` or `ClusterIssuer`. An `Issuer` must be in the install namespace. Default is `Issuer`. |
| certManager.issuerRef.group         | (optional) API group of the issuer, for external issuers. Default is `cert-manager.io`. |

#### Image selection order
The Falcon Cluster Guard image used by all components is chosen in the following order:

1. `image`, when set.
2. When `registry.type` is `crowdstrike` and Falcon API credentials (`falcon_api.client_id` and `falcon_api.client_secret`, or `falconSecret`) are configured, the newest tag in the CrowdStrike registry matching `version` is discovered. When `version` is not set, the newest tag is used.
3. Otherwise, the operator bundled image (`RELATED_IMAGE_CLUSTER_GUARD`) is used when set. If it is not set, `image` is required.

Falcon API credentials alone do not enable discovery, since they are also required at runtime (for example by the Image Analyzer) when the image is hosted in a private registry. With `registry.type: private`, set `image` to the image in your registry.

Once a tag is discovered, it is kept until `version` changes, so newer tags are not picked up automatically. Changing `internal.buildStage` discovers the tag again from the new repository. Switching from a discovered image to `image` or the operator bundled image discards the discovered tag, so it is discovered again if discovery is enabled later.

#### Using the operator bundled image
To use the operator bundled image while keeping Falcon API credentials configured (for example, when the Image Analyzer is enabled), set `registry.type` to `private` and leave `image` unset:

```yaml
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconClusterGuard
metadata:
  name: falcon-clusterguard
spec:
  falcon_api:
    client_id: PLEASE_FILL_IN
    client_secret: PLEASE_FILL_IN
    cloud_region: autodiscover
  registry:
    type: private
  imageAnalyzer:
    enabled: true
```

- The `RELATED_IMAGE_CLUSTER_GUARD` environment variable must be set on the operator Deployment; otherwise `image` is required.
- All components, including the Image Analyzer, use this image. `RELATED_IMAGE_IMAGE_ANALYZER` is only used by the standalone `FalconImageAnalyzer` resource.
- The operator does not create a CrowdStrike registry pull secret, so the image must be pullable with `imagePullSecrets`, the cluster's global pull secret, or a registry mirror (for example, an `ImageDigestMirrorSet` in disconnected OpenShift clusters).
- `version` and `internal.buildStage` are ignored, since they only apply to discovery.

#### Internal Settings
These settings are for internal CrowdStrike testing only.

| Spec                      | Description                                                                                                                                                                                     |
|:--------------------------|:------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| internal.buildStage       | (optional) CrowdStrike registry build stage used to discover the Falcon Cluster Guard image (`release` or `stage`). Default is `release`. Only used when the image is discovered from the CrowdStrike registry: `image` is not set, `registry.type` is `crowdstrike`, and Falcon API credentials are configured. |

#### Cluster Guard Controller Configuration Settings
| Spec                                              | Description                                                                                                                                                                                                  |
|:--------------------------------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| controller.disableClusterGuardController   | (optional) To disable the Falcon Cluster Guard Controller, set this field to the acknowledgment string: `"I understand this disables K8s metadata collection and degrades node sensor visibility"`. Omit this field (default) to keep the controller enabled. Disabling the controller on an existing resource removes its resources from the cluster. |
| controller.clusterName                     | (optional) Custom cluster name to be used by the controller if automatic discovery fails. Note that this value cannot be changed after initial deployment and requires a full redeployment to modify. |
| controller.serviceAccount.annotations     | (optional) Configure annotations for the controller service account (e.g. for IAM role association)                                                                                                |
| controller.servicePort                     | (optional) Configure the port the controller Service listens on. Default is `443`.                                                                                                                 |
| controller.containerPort                   | (optional) Configure the port the controller container listens on. Default is `4443`.                                                                                                              |
| controller.watcherPort                     | (optional) Configure the port the falcon-watcher container listens on. Default is `4080`.                                                                                                          |
| controller.tls.validity                    | (optional) Configure the validity of the TLS certificate used by the controller. In cert-manager mode it sets the duration of the webhook Certificate.                                             |
| controller.tlsVersionMinimum               | (optional) Minimum TLS version accepted by the webhook server. Valid values: `TLS1.2`, `TLS1.3`. When unset the server default is used.                                                            |
| controller.domainName                      | (optional) Custom DNS domain suffix for clusters where `<service>.<namespace>.svc` does not resolve (e.g. `testing.io` if `svc.testing.io` is required). When set, the admission webhook is called by URL at `webhook.<installNamespace>.svc.<domainName>` instead of through its Service, and that name is added to the webhook certificate. |
| controller.resourceQuotaPods               | (optional) Maximum number of pods allowed with the `system-cluster-critical` priority class. Controls the ResourceQuota for the Cluster Guard Controller namespace. Default is `2`.             |
| controller.failurePolicy                   | (optional) Configure the failure policy of the admission webhook (`Ignore` or `Fail`). Default is `Ignore`.                                                                                        |
| controller.disabledNamespaces.namespaces   | (optional) Configure the list of namespaces the admission webhook should ignore.                                                                                                                   |
| controller.watcherEnabled                  | (optional) Determines if Kubernetes resources are watched for cluster visibility. Default is `true`.                                                                                               |
| controller.snapshotsEnabled                | (optional) Determines if snapshots of Kubernetes resources are periodically taken for cluster visibility. Default is `true`.                                                                       |
| controller.snapshotsInterval               | (optional) Time interval between two snapshots of Kubernetes resources in the cluster. Default is `22h`.                                                                                           |
| controller.configMapWatcherEnabled         | (optional) Determines if the watcher for ConfigMap events is enabled. Default is `true`.                                                                                                           |
| controller.admissionControlEnabled         | (optional) Enable the admission webhook. Default is `false`.                                                                                                                                       |
| controller.admissionControlTimeoutSeconds  | (optional) How long, in seconds, the API server waits for the admission webhook before applying `failurePolicy`, from `1` to `30`. Default is `10`.                                                |
| controller.replicas                        | (optional) Ignored — the controller always runs as a single replica.                                                                                                                               |
| controller.resourcesClient                 | (optional) Configure the resources for the falcon-client container.                                                                                                                                |
| controller.resourcesClientNoWebhook        | (optional) Configure the resources for the falcon-client container only when the admission webhook is disabled. Overrides `controller.resourcesClient`.                                      |
| controller.resourcesWatcher                | (optional) Configure the resources for the falcon-watcher container.                                                                                                                               |
| controller.resources                       | (optional) Configure the resources for the falcon-ac container.                                                                                                                                    |
| controller.updateStrategy                  | (optional) Configure the Deployment update strategy for the controller.                                                                                                                            |
| controller.nodeAffinity                    | (optional) See https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/ for examples on configuring nodeAffinity. AMD64 and ARM64 architectures are supported by default.          |
| controller.tolerations                     | (optional) Specify tolerations for scheduling the controller pods. See https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/ for examples. Note: Tolerations can be added or updated through the operator, but removing tolerations from the spec requires manual deletion from the deployment to distinguish user-defined tolerations from those automatically added by Kubernetes. |

> [!IMPORTANT]
> Always install Falcon Cluster Guard to its own unique namespace. We recommend the namespace `falcon-system`. The controller does not monitor its own namespace.

#### Node Sensor Configuration Settings
| Spec                                        | Description                                                                                                                                                                                      |
|:--------------------------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| nodeSensor.enabled                          | (optional) Controls whether the node sensor DaemonSet is deployed. Default is `true`. Setting it to `false` on an existing resource runs node cleanup (unless `disableCleanup` is set) and removes the node sensor resources. |
| nodeSensor.tolerations                      | (optional) See https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/ for examples on configuring tolerations. Note: Tolerations can be added or updated through the operator, but removing tolerations from the spec requires manual deletion from the daemonset to distinguish user-defined tolerations from those automatically added by Kubernetes. |
| nodeSensor.nodeAffinity                     | (optional) See https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/ for examples on configuring nodeAffinity                                                                 |
| nodeSensor.updateStrategy                   | (optional) Configure the DaemonSet update strategy (RollingUpdate or OnDelete). Default is RollingUpdate.                                                                                        |
| nodeSensor.terminationGracePeriod           | (optional) Kills pod after a specified amount of time (in seconds). Default is 60 seconds.                                                                                                       |
| nodeSensor.serviceAccount.annotations      | (optional) Annotations that should be added to the node sensor Service Account (e.g. for IAM role association)                                                                                   |
| nodeSensor.disableCleanup                   | (optional) Disables the cleanup of `/opt/CrowdStrike` on nodes when the resource is deleted or the node sensor is disabled.                                                                      |
| nodeSensor.cleanupTimeout                   | (optional) How long node cleanup waits without any node finishing before it proceeds without the remaining nodes, as a duration such as `10m`. The wait restarts each time a node finishes. Must be greater than `0`. Default is `5m`. |
| nodeSensor.resources.limits.cpu             | (optional) CPU limit for the sensor DaemonSet. Recommended minimum: `250m`. Only applies when using the eBPF backend.                                                                            |
| nodeSensor.resources.limits.memory          | (optional) Memory limit for the sensor DaemonSet. Recommended minimum: `500Mi`. Only applies when using the eBPF backend.                                                                        |
| nodeSensor.resources.limits.ephemeral-storage | (optional) Ephemeral storage limit for the sensor DaemonSet. Only applies when using the eBPF backend.                                                                                         |
| nodeSensor.resources.requests.cpu           | (optional) CPU request for the sensor DaemonSet. Recommended minimum: `250m`. Only applies when using the eBPF backend.                                                                          |
| nodeSensor.resources.requests.memory        | (optional) Memory request for the sensor DaemonSet. Recommended minimum: `500Mi`. Only applies when using the eBPF backend.                                                                      |
| nodeSensor.resources.requests.ephemeral-storage | (optional) Ephemeral storage request for the sensor DaemonSet. Only applies when using the eBPF backend.                                                                                    |
| nodeSensor.backend                          | **(Deprecated)** This field is ignored. The sensor uses eBPF by default, but falls back to kernel mode on unsupported kernel versions.                                                           |
| nodeSensor.gke.autopilot                    | (optional) Enable GKE Autopilot support for the node sensor DaemonSet.                                                                                                                           |
| nodeSensor.gke.deployAllowListVersion       | (optional) WorkloadAllowlist version for the sensor daemonset when using GKE AutoPilot (example: "v1.0.3").                                                                                      |
| nodeSensor.gke.cleanupAllowListVersion      | (optional) WorkloadAllowlist version for the cleanup daemonset when using GKE AutoPilot (example: "v1.0.2").                                                                                     |
| nodeSensor.priorityClass.deploy             | (optional) Deploy a PriorityClass for the node sensor DaemonSet. Default is false.                                                                                                               |
| nodeSensor.priorityClass.name               | (optional) Name of the PriorityClass to use for the node sensor DaemonSet.                                                                                                                       |
| nodeSensor.priorityClass.value              | (optional) Value of the PriorityClass. Requires `priorityClass.deploy` to be `true`.                                                                                                             |
| nodeSensor.clusterName                      | (optional) When running on an unmanaged K8S cluster, set a cluster name. When running on managed K8S (e.g. EKS, GKE, AKS), cluster name is resolved cloud-side.                                 |
| nodeSensor.version                          | (optional) Reserved for future use. In FalconClusterGuard, sensor version is controlled by the top-level `version` field which applies to both components. This field has no effect.            |
| nodeSensor.advanced.autoUpdate              | (optional) Reserved for future use. Automatic sensor update tracking is not yet implemented for FalconClusterGuard. Use the top-level `version` field to pin a specific sensor version.         |
| nodeSensor.advanced.updatePolicy            | (optional) Reserved for future use. Sensor update policies are not yet implemented for FalconClusterGuard. Use the top-level `version` field to pin a specific sensor version.                  |
| nodeSensor.guardian.proxy.enabled           | (optional) Enable the Guardian Local Proxy sidecar on the node sensor DaemonSet. When enabled, creates a `falcon-proxy` Service with `internalTrafficPolicy: Local`. Default is `false`.       |
| nodeSensor.guardian.proxy.port              | (required when `nodeSensor.guardian.proxy.enabled` is `true`) Container port the guardian proxy listens on. Must be in range 40000–49512.                                                      |
| nodeSensor.guardian.proxy.tlsSecretName     | (optional) Name of a Secret containing CA certificate(s) for upstream TLS verification. Mounted as `optional: true` — the pod starts even if the Secret does not exist. Default is `falcon-proxy-tls`. |
| nodeSensor.dnsConfig                        | (optional) Additional DNS parameters appended to the node sensor pod spec (`podSpec.dnsConfig`). Useful for adding custom nameservers or search domains when `hostNetwork: true` forces `dnsPolicy: ClusterFirstWithHostNet`. |

> [!IMPORTANT]
> nodeSensor.tolerations will be appended to the existing tolerations for the daemonset. Removing tolerations from an existing daemonset requires a redeploy of the FalconClusterGuard manifest.

#### Image Analyzer Configuration Settings
The Image Analyzer runs in `installNamespace` and uses the top-level `image`, `version`, `registry`, `imagePullPolicy`, and `imagePullSecrets` settings shared by all Falcon Cluster Guard components.

| Spec                                                  | Description                                                                                                                                                                                      |
|:------------------------------------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| imageAnalyzer.enabled                                 | (optional) Controls whether the Image Analyzer Deployment is deployed. Default is `false`. Setting it to `false` on an existing resource removes the Image Analyzer resources.                  |
| imageAnalyzer.clusterName                             | (optional) Name of the cluster as it will appear in the Falcon console.                                                                                                                         |
| imageAnalyzer.nodeAffinity                            | (optional) See https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/ for examples on configuring nodeAffinity. AMD64 and ARM64 architectures are supported by default.        |
| imageAnalyzer.tolerations                             | (optional) Specify tolerations for scheduling the Image Analyzer pods. See https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/ for examples. Note: Tolerations can be added or updated through the operator, but removing tolerations from the spec requires manual deletion from the deployment to distinguish user-defined tolerations from those automatically added by Kubernetes. |
| imageAnalyzer.serviceAccount.annotations             | (optional) Configure annotations for the Image Analyzer service account (e.g. for IAM role association). Note: Annotations can be added or updated through the operator, but removing existing annotations requires manual intervention. |
| imageAnalyzer.resources                               | (optional) Configure the resources of the Image Analyzer container.                                                                                                                             |
| imageAnalyzer.updateStrategy                          | (optional) Configure the Deployment update strategy of the Image Analyzer.                                                                                                                      |
| imageAnalyzer.priorityClass.name                      | (optional) Name of an existing PriorityClass to use for the Image Analyzer pods; set to avoid pod evictions due to resource limits.                                                             |
| imageAnalyzer.azureConfigPath                         | (optional) Path to the Azure config file on the node. Required only on AKS.                                                                                                                     |
| imageAnalyzer.sizeLimit                               | (optional) Configure the size limit of the temp storage space for scanning. Default is `20Gi`.                                                                                                  |
| imageAnalyzer.mountPath                               | (optional) Configure the location of the temp storage space for scanning. Default is `/tmp`.                                                                                                    |
| imageAnalyzer.logVerbosity                            | (optional) Set the log verbosity level. Allowed values: `info`, `debug`, `warn`, `error`. Default is `info`.                                                                                    |
| imageAnalyzer.debug                                   | (optional) **Deprecated** as of IAR 1.0.26. Use `imageAnalyzer.logVerbosity` instead. Set to `true` for debug level log.                                                                       |
| imageAnalyzer.exclusions.registries                   | (optional) List of registries to exclude. All images in the listed registries will be excluded.                                                                                                 |
| imageAnalyzer.exclusions.namespaces                   | (optional) List of namespaces to exclude. All pods in the listed namespaces will be excluded.                                                                                                   |
| imageAnalyzer.exclusions.imageNames                   | (optional) List of fully qualified image names to exclude.                                                                                                                                       |
| imageAnalyzer.registryConfig.credentials              | (optional) Registry secrets in the form of a list of maps. e.g.<pre>- namespace: ns1<br>&nbsp;&nbsp;secretName: mysecretname</pre>To scan OpenShift control plane components, specify the cluster's pull secret: <pre>- namespace: openshift-config<br>&nbsp;&nbsp;secretName: pull-secret</pre> |
| imageAnalyzer.registryConfig.autoDiscoverCredentials | (optional) Enable auto-discovery of registry credentials from secrets in the cluster. Default is `true`.                                                                                        |
| imageAnalyzer.iarAgentService.port                    | (optional) HTTPS port for the IAR Agent Service. Default is `8001`.                                                                                                                             |
| imageAnalyzer.iarAgentService.certExpiration          | (optional) Certificate validity duration in days. Default is `3650`. In cert-manager mode it sets the duration of the Image Analyzer Certificate.                                               |
| imageAnalyzer.iarAgentService.domainName              | (optional) Custom DNS domain for services when .svc requires a domain (e.g., if service.my-namespace.svc doesn't resolve and the cluster uses service.my-namespace.svc.testing.io, add testing.io). |

> [!NOTE]
> When `imageAnalyzer.enabled` is `true`, do not run a standalone `FalconImageAnalyzer` alongside the Image Analyzer managed by FalconClusterGuard.
#### Guardian Local Proxy

When `nodeSensor.guardian.proxy.enabled: true`, the operator:

1. Exposes a named `proxy` port (set by the required `nodeSensor.guardian.proxy.port` field) on the sensor container.
2. Creates a `falcon-proxy` Service with `internalTrafficPolicy: Local` so traffic is always routed to the proxy pod on the **same node** — no cross-node hops.

```yaml
spec:
  nodeSensor:
    guardian:
      proxy:
        enabled: true
        port: 48080
```

If the proxy needs to verify TLS certificates for upstream endpoints, create a Secret containing the CA bundle and reference it via `nodeSensor.guardian.proxy.tlsSecretName`:

```bash
kubectl create secret generic falcon-proxy-tls \
  -n falcon-system \
  --from-file=ca.crt=/path/to/ca.crt
```

```yaml
spec:
  nodeSensor:
    guardian:
      proxy:
        enabled: true
        tlsSecretName: falcon-proxy-tls
```

The Secret is declared `optional: true`, so the pod will start even if the Secret does not exist — the proxy simply runs without a custom CA bundle.

#### Custom DNS for the Node Sensor

The node sensor pod runs with `hostNetwork: true`, which forces `dnsPolicy: ClusterFirstWithHostNet`. This is not configurable. If you need additional DNS search domains or custom nameservers for the sensor pod, use `nodeSensor.dnsConfig`:

```yaml
spec:
  nodeSensor:
    dnsConfig:
      nameservers:
        - "10.0.0.53"
      searches:
        - "corp.internal"
      options:
        - name: ndots
          value: "2"
```

#### Falcon Sensor Settings
| Spec                      | Description                                                                                                                                                                                                                  |
|:--------------------------|:-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falcon.cid                | (optional) CrowdStrike Falcon CID override;<br> [Falcon API credentials](#falcon-api-settings) or [Falcon Secret with credentials](#falcon-secret-settings) are required if this field is not set;<br> Required for us-gov-2 |
| falcon.apd                | (optional) Disable the Falcon Sensor's use of a proxy.                                                                                                                                                                       |
| falcon.aph                | (optional) The application proxy host to use for Falcon sensor proxy configuration.                                                                                                                                          |
| falcon.app                | (optional) The application proxy port to use for Falcon sensor proxy configuration.                                                                                                                                          |
| falcon.billing            | (optional) Utilize default or Pay-As-You-Go billing.                                                                                                                                                                         |
| falcon.provisioning_token | (optional) Installation token that prevents unauthorized hosts from being accidentally or maliciously added to your customer ID (CID).                                                                                       |
| falcon.tags               | (optional) Sensor grouping tags are optional, user-defined identifiers that can be used to group and filter hosts. Allowed characters: all alphanumerics, '/', '-', and '_'.                                                  |
| falcon.trace              | (optional) Set sensor trace level (none, err, warn, info, debug).                                                                                                                                                            |

> [!IMPORTANT]
> All arguments are optional, but successful deployment requires either **client_id and client_secret or the Falcon cid and image**. When deploying using the CrowdStrike Falcon API, the container image and CID will be fetched from CrowdStrike Falcon API. While in the latter case, the CID and image location is explicitly specified by the user.

#### Falcon Secret Settings
| Spec                    | Description                                                                                    |
|:------------------------|:-----------------------------------------------------------------------------------------------|
| falconSecret.enabled    | Enable reading sensitive Falcon API and Falcon sensor values from k8s secret; Default: `false` |
| falconSecret.namespace  | Required if `enabled: true`; k8s namespace with relevant k8s secret                            |
| falconSecret.secretName | Required if `enabled: true`; name of k8s secret with sensitive Falcon API and sensor values    |

Falcon secret settings are used to read the following sensitive Falcon API and sensor values from an existing k8s secret on your cluster.

> [!IMPORTANT]
> When Falcon Secret is enabled, ALL spec parameters in the list of [secret keys](#secret-keys) will be overwritten.
> If a key/value does not exist in your k8s secret, the value will be overwritten as an empty string.

##### Secret Keys
| Secret Key                | Description                                                                                   |
|:--------------------------|:----------------------------------------------------------------------------------------------|
| falcon-client-id          | Replaces [`falcon_api.client_id`](#falcon-api-settings)                                       |
| falcon-client-secret      | Replaces [`falcon_api.client_secret`](#falcon-api-settings)                                   |
| falcon-cid                | Replaces [`falcon_api.cid`](#falcon-api-settings) and [`falcon.cid`](#falcon-sensor-settings) |
| falcon-provisioning-token | Replaces [`falcon.provisioning_token`](#falcon-sensor-settings)                               |

Example of creating k8s secret with sensitive Falcon values:
```bash
kubectl create secret generic falcon-secrets -n $FALCON_SECRET_NAMESPACE \
--from-literal=falcon-client-id=$FALCON_CLIENT_ID \
--from-literal=falcon-client-secret=$FALCON_CLIENT_SECRET \
--from-literal=falcon-cid=$FALCON_CID \
--from-literal=falcon-provisioning-token=$FALCON_PROVISIONING_TOKEN
```

### Auto Proxy Configuration

The operator will automatically configure the sensor's proxy configuration when the cluster proxy is configured on OpenShift via OLM. See the following documentation for more information:
* [Configuring cluster-wide proxy](https://docs.openshift.com/container-platform/latest/networking/enable-cluster-wide-proxy.html)
* [Overriding proxy settings of an Operator](https://docs.openshift.com/container-platform/4.13/operators/admin/olm-configuring-proxy-support.html#olm-overriding-proxy-settings_olm-configuring-proxy-support)

When not running on OpenShift, adding the proxy configuration via environment variables will also configure the sensor's proxy information.
```yaml
- args:
  - --leader-elect
  command:
  - /manager
  env:
  - name: OPERATOR_NAME
    value: falcon-operator
  - name: HTTP_PROXY
    value: http://proxy.example.com:8080
  - name: HTTPS_PROXY
    value: http://proxy.example.com:8080
  image: quay.io/crowdstrike/falcon-operator:latest
```
These settings can be overridden by configuring the [sensor's proxy settings](#falcon-sensor-settings) which will only change the sensor's proxy settings **not** the operator's proxy settings.

>[!IMPORTANT]
> 1. If using the CrowdStrike API with the **client_id and client_secret** authentication method, the operator must be able to reach the CrowdStrike API through the proxy via the Kubernetes cluster networking configuration.
>    If the proxy is not configured correctly, the operator will not be able to authenticate with the CrowdStrike API and will not be able to create the sensor.
> 2. If the CrowdStrike API is not used, configure the [sensor's proxy settings](#falcon-sensor-settings).
> 3. Ensure that the host node can reach the CrowdStrike Falcon Cloud through the proxy.


### Image Registry considerations

Falcon Cluster Guard image is pulled directly from the CrowdStrike Falcon registry or a private registry. The operator supports two modes:

#### (Option 1) Use CrowdStrike registry directly

The operator creates an image pull secret to authenticate with the CrowdStrike registry on your behalf. Use this when Falcon API credentials are provided.

```yaml
registry:
  type: crowdstrike
```

#### (Option 2) Use a private registry

Set `registry.type: private` and supply image pull credentials via `imagePullSecrets`. The operator will not create any pull secret. Use `image` to specify the full image URI.

```yaml
registry:
  type: private
image: myprivateregistry.internal.lan/falcon-clusterguard/falcon-sensor:7.33.0-1234.container.x86_64.Release.US-1
imagePullSecrets:
  - name: my-pull-secret
```

### Using cert-manager

By default the operator creates and signs the Falcon Cluster Guard certificates itself. To have [cert-manager](https://cert-manager.io) issue them instead, set `certManager.enabled` and point `certManager.issuerRef` at an Issuer or ClusterIssuer:

```yaml
spec:
  certManager:
    enabled: true
    issuerRef:
      name: my-ca-issuer
      kind: ClusterIssuer
```

cert-manager then issues these certificates into the Secrets the operator would otherwise write:

| Certificate and Secret | Used by | Issued by |
|---|---|---|
| `falcon-cg-controller-tls` | Admission webhook | `certManager.issuerRef` |
| `falcon-fcg-iar-tls` | Image Analyzer agent service | `certManager.issuerRef` |
| `falcon-grpc-ca` | CA for the node sensor connection | Issuer `falcon-grpc-selfsigned` |
| `falcon-api-tls` | Cluster Guard Controller API server | Issuer `falcon-grpc-ca-issuer` |
| `falcon-node-sensor-tls` | Node sensor client | Issuer `falcon-grpc-ca-issuer` |

The operator creates the Issuers `falcon-grpc-selfsigned` and `falcon-grpc-ca-issuer` in the install namespace. The node sensor connection always uses this private CA, whatever `issuerRef` names.

Requirements and behavior:
- **Install cert-manager before the operator starts.** The operator looks for cert-manager once, at startup. If `certManager.enabled` is `true` and cert-manager was not found, the `CertManagerReady` condition is `False` with reason `CertManagerNotInstalled` and nothing is deployed. Install cert-manager, then restart the operator:
  ```sh
  kubectl rollout restart deploy/falcon-operator-controller-manager -n falcon-operator
  ```
- **Use an issuer that publishes its CA.** cert-manager writes `ca.crt` only when the issuer provides one, as CA and self-signed issuers do. The admission webhook's CA bundle is filled in by the cert-manager CA injector from that `ca.crt`.
- **Keep the service names under 64 characters.** cert-manager rejects a common name longer than 64 characters. The webhook and Image Analyzer certificates use `<service>.<installNamespace>.svc`, plus `.<domainName>` when `controller.domainName` or `imageAnalyzer.iarAgentService.domainName` is set.
- **Nothing is deployed until every certificate is issued.** `CertManagerReady` reports the first Certificate that is not Ready and its message. Check them with `kubectl get certificates -n <installNamespace>`.
- **Renewal needs no restart.** The pods pick up renewed certificates from their mounted Secrets.
- **Deleting the FalconClusterGuard** removes the Certificates, the Issuers and the Secrets cert-manager wrote. The FalconClusterGuard keeps its finalizer while cert-manager mode is on, so the Secrets are removed before it is gone.

You can turn `certManager.enabled` on or off on a running FalconClusterGuard. Turning it on replaces the operator's certificates with cert-manager's, and turning it off deletes the Certificates and Issuers and goes back to operator-signed certificates. Either way the Cluster Guard Controller and node sensor pods restart once. The Image Analyzer pod does not restart; it picks up the new certificate from its mounted Secret.

### Uninstall Protection

When uninstall protection is enabled in the Falcon console, the Cluster Guard Controller protects the Falcon workloads in its namespace against deletion and modification. It selects them by the label `crowdstrike.com/install-guard-target`:

| Workload | Label value | Where |
|---|---|---|
| Node sensor DaemonSet | `node-sensor` | DaemonSet metadata and pod template |
| Cluster Guard Controller Deployment | `fcg-controller` | pod template |
| Image Analyzer Deployment | `iar` | Deployment metadata and pod template |

The operator sets these labels. Do not remove them from these workloads or add them to other workloads: a workload without its label is not protected.

While protection is active, changes to these workloads (image, command, environment, volumes, scheduling, labels, update strategy, reduced resources) and their deletion are denied. `kubectl rollout restart`, resource increases and scaling the controller or the Image Analyzer Deployment to a non-zero replica count are allowed. Controller and Image Analyzer pods can still be deleted; their Deployment replaces them. This also applies to the operator: before you upgrade the sensor, change the FalconClusterGuard resource in a way that updates these workloads, or uninstall Falcon Cluster Guard, disable uninstall protection or use a maintenance token.

The controller creates the install guard ValidatingWebhookConfiguration `install-guard.falcon-clusterguard.crowdstrike.com` itself and sets the cluster-scoped `InstallGuardOwner` resource `falcon-clusterguard` as its owner. The operator creates the `InstallGuardOwner` and deletes it on uninstall, which removes the webhook configuration.

### Install Steps
To install Falcon Cluster Guard, run the following command to install the FalconClusterGuard CR:
```sh
kubectl create -f https://raw.githubusercontent.com/crowdstrike/falcon-operator/main/config/samples/falcon_v1alpha1_falconclusterguard.yaml --edit=true
```

To install Falcon Cluster Guard with the Image Analyzer enabled, use the following sample instead:
```sh
kubectl create -f https://raw.githubusercontent.com/crowdstrike/falcon-operator/main/config/samples/falcon_v1alpha1_falconclusterguard-with-image-analyzer.yaml --edit=true
```

> [!NOTE]
> FalconClusterGuard replaces FalconNodeSensor, FalconAdmission, and FalconImageAnalyzer, and does not install while any of them exist in the cluster. Delete them; FalconClusterGuard installs on its own once they and the resources they created are gone. While it waits, the `Success` condition is `False` and names what it is waiting for. If `installNamespace` belongs to a FalconContainer, set `installNamespace` to a different namespace.

### Uninstall Steps
To uninstall Falcon Cluster Guard simply remove the FalconClusterGuard resource. The operator will uninstall Falcon Cluster Guard from the cluster.

In cert-manager mode, the operator also deletes the Certificates and Issuers it created and the Secrets cert-manager wrote for them. Secrets cert-manager wrote for other Certificates are not touched.

```sh
kubectl delete falconclusterguard --all
```

> [!NOTE]
> During uninstallation, the operator deletes the node sensor DaemonSet and then runs a cleanup DaemonSet to remove `/opt/CrowdStrike` from each node. A node counts as finished once its cleanup pod is running or has failed to start (for example `ErrImageNeverPull`, `ImagePullBackOff`, or `CrashLoopBackOff`). Uninstallation proceeds without the remaining nodes once no node has finished for `nodeSensor.cleanupTimeout` (default `5m`). The wait restarts each time a node finishes, so large clusters are not cut short while cleanup is still making progress. Cleanup pods that are never created, for example because a security context constraint, pod security admission, or a policy engine rejects privileged pods, delay uninstallation by the full `cleanupTimeout`. The operator logs the nodes whose cleanup pods failed and, when it stops waiting, how many nodes finished. To see which nodes have not been cleaned up while uninstallation is waiting, run `kubectl get pods -n <installNamespace> -l app=falcon-sensor-cleanup -o wide`: a node with no cleanup pod, or one that is not `Running`, still has `/opt/CrowdStrike`. On those nodes, manually remove the `/opt/CrowdStrike` directory to prevent stale Agent IDs from being reused on reinstallation. See [Troubleshooting](#troubleshooting) to end a node cleanup early.

### Sensor upgrades

To upgrade the sensor version, simply add and/or update the `version` field in the FalconClusterGuard resource and apply the change. Alternatively if the `image` field was used instead of using the Falcon API credentials, add and/or update the `image` field in the FalconClusterGuard resource and apply the change. The operator will detect the change and perform the upgrade.

### Troubleshooting

- Falcon Operator modifies the FalconClusterGuard CR based on what is happening in the cluster. You can list the CR, Operator Version, and Sensor version by running the following:

  ```sh
  $ kubectl get falconclusterguard
  NAME                    OPERATOR VERSION   FALCON SENSOR
  falcon-clusterguard     0.8.0              7.33.0-1234.container.x86_64.Release.US-1
  ```

  You can get more insight by viewing the FalconClusterGuard CRD in full detail:

  ```sh
  kubectl get falconclusterguard -o yaml
  ```

- To review the logs of Falcon Operator:
  ```sh
  kubectl -n falcon-operator logs -f deploy/falcon-operator-controller-manager -c manager
  ```

- To review the logs of the Cluster Guard Controller (replace `falcon-system` with your `installNamespace`):
  ```sh
  kubectl logs -n falcon-system -l "app=falcon-clusterguard" --all-containers
  ```

- To review the logs of the node sensor DaemonSet:
  ```sh
  kubectl logs -n falcon-system -l "app=falcon-sensor"
  ```

- To review the logs of the Image Analyzer:
  ```sh
  kubectl logs -n falcon-system -l "app=falcon-image-analyzer"
  ```

- Each enabled component reports its readiness as a status condition on the FalconClusterGuard resource (`ClusterGuardControllerReady` for the Cluster Guard Controller, `NodeSensorReady`, and `ImageAnalyzerReady`). The condition is removed when its component is disabled. A condition is `True` only once the component's Deployment or DaemonSet has rolled out and its pods are available. Until then it is `False` with reason `Progressing`, or `Failed` when a pod is stuck (for example `ImagePullBackOff` or `CrashLoopBackOff`), and the message names the pod and container at fault. The `Success` condition stays `False` until every enabled component is ready:
  ```sh
  kubectl get falconclusterguard -o jsonpath='{range .items[].status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}'
  ```

  When the node sensor DaemonSet has no pods, the API server may be rejecting them, for example because a security context constraint, pod security admission, or a policy engine denies privileged pods. The DaemonSet's `FailedCreate` events show the reason:
  ```sh
  kubectl describe daemonset falcon-sensor -n <installNamespace>
  ```

- While a FalconClusterGuard resource is being deleted, `NodeSensorReady` reports the progress of node cleanup, for example `Running node cleanup: 2 of 3 nodes finished, waiting up to 5m0s for the next node`. The resource is removed once node cleanup ends (see the note under [Uninstall Steps](#uninstall-steps)). For the same reasons, `kubectl describe daemonset falcon-sensor-cleanup -n <installNamespace>` shows why cleanup pods are not being created. To end a stalled node cleanup on the next pass, shorten `cleanupTimeout` on the resource being deleted; nodes that have not finished keep `/opt/CrowdStrike`:
  ```sh
  kubectl patch falconclusterguard <name> --type merge -p '{"spec":{"nodeSensor":{"cleanupTimeout":"1s"}}}'
  ```
  To skip the rest of node cleanup instead, set `disableCleanup`. The cleanup DaemonSet is deleted and `/opt/CrowdStrike` is left on every node that has not finished:
  ```sh
  kubectl patch falconclusterguard <name> --type merge -p '{"spec":{"nodeSensor":{"disableCleanup":true}}}'
  ```
  While a FalconDeployment that manages the FalconClusterGuard still exists, it may revert changes made to the FalconClusterGuard. In that case, set either field under `spec.falconClusterGuard.nodeSensor` of the FalconDeployment instead.

  If the operator is not running, the deletion cannot finish until its finalizer is removed. Removing it skips node cleanup and leaves the cleanup DaemonSet, if any, to be garbage collected:
  kubectl patch falconclusterguard <name> --type json -p '[{"op":"remove","path":"/metadata/finalizers"}]'
  ```

- To review the currently deployed version of the operator:
  ```sh
  kubectl get falconclusterguard -A -o=jsonpath='{.items[].status.version}'
  ```

- The Cluster Guard Controller creates the following ConfigMaps at runtime (not managed by the operator):
  - `falcon-kac-aid` — stores the sensor AID (agent ID) after registration
  - `falcon-kac-meta` — stores cluster metadata (e.g. cluster name discovered by the sensor)
  - `falcon-kac-pol` — stores policy data pulled from the Falcon platform
  - `falcon-kac-state` — stores internal sensor state
