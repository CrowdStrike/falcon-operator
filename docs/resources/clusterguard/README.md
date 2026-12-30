 The nodes keep their Agent ID (AID), so a node sensor deployed to them again reuses it. |# Falcon Cluster Guard

## About FalconClusterGuard Custom Resource (CR)
Falcon Operator introduces the FalconClusterGuard Custom Resource (CR) to the cluster. The resource is meant to install, configure, and uninstall Falcon Cluster Guard on the cluster.

Falcon Cluster Guard (FCG) is a unified Kubernetes security service built around a single container image. FalconClusterGuard provides:

- **Node-level protection**: eBPF/kernel-based sensor deployed as a DaemonSet on each cluster node
- **Cluster Guard Controller**: central gRPC metadata service that supplies Kubernetes context to node sensors, eliminating the scalability bottleneck of each sensor querying the API server directly
- **Admission control**: optional ValidatingWebhookConfiguration, served by the Cluster Guard Controller, that inspects Kubernetes API requests. Disabled by default; see `controller.admissionControlEnabled`
- **Resource visibility**: periodic snapshots and live event watchers in the Cluster Guard Controller for cluster-wide resource discovery
- **Image assessment** (optional): a Falcon Image Analyzer Deployment that assesses the container images running in the cluster. Disabled by default; see [Image Analyzer Configuration Settings](#image-analyzer-configuration-settings)

> [!NOTE]
> Falcon Cluster Guard does not support container sidecar injection. To run the Falcon Container sensor, use the [FalconContainer](../container/README.md) resource.

> [!IMPORTANT]
> `FalconClusterGuard` is recommended for new deployments. `FalconNodeSensor`, `FalconAdmission`, and `FalconImageAnalyzer` remain supported, but FalconClusterGuard does not install while any of them exist in the cluster. To move to FalconClusterGuard, delete them first; see [Install Steps](#install-steps).

### FalconClusterGuard CR Configuration using CrowdStrike API Keys
FalconClusterGuard reads the CrowdStrike API Keys, and the provisioning token, **only from a k8s secret** named by [`falconSecret`](#falcon-secret-settings). They cannot be set in the FalconClusterGuard resource. When you provide them, the operator fetches your Falcon Customer ID (CID) and pulls the Falcon Cluster Guard image from the CrowdStrike registry for you.

`falconSecret` is required, and the API server rejects the resource without it, unless `registry.type` is `private` and the Image Analyzer is not enabled. In that case, set `falcon.cid` and `image`; see [Image and Registry](#image-and-registry).

#### Creating the Falcon secret
Create the secret in the namespace the FalconClusterGuard is installed in (`installNamespace`, `falcon-system` by default) before you apply it:

```bash
kubectl create namespace falcon-system
kubectl create secret generic falcon-secret -n falcon-system \
--from-literal=falcon-client-id=$FALCON_CLIENT_ID \
--from-literal=falcon-client-secret=$FALCON_CLIENT_SECRET
```

Add `--from-literal=falcon-cid=$FALCON_CID` and `--from-literal=falcon-provisioning-token=$FALCON_PROVISIONING_TOKEN` if you use them. See [Secret Keys](#secret-keys).

> [!IMPORTANT]
> It is recommended to establish new API credentials for the installation at https://falcon.crowdstrike.com/support/api-clients-and-keys. Required permissions are:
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
  falconSecret:
    enabled: true
    namespace: PLEASE_FILL_IN
    secretName: PLEASE_FILL_IN
  falcon_api:
    cloud_region: autodiscover
  registry:
    type: crowdstrike
```

### FalconClusterGuard Reference Manual

#### Falcon API Settings
| Spec                     | Description                                                                                                                                                                                                                          |
|:-------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falcon_api.cloud_region  | (optional) CrowdStrike cloud region (allowed values: autodiscover, us-1, us-2, us-3, eu-1, us-gov-1, us-gov-2);<br> A [Falcon Secret with credentials](#falcon-secret-settings) is required if `cloud_region: autodiscover`;<br> `autodiscover` cannot be used for us-gov-1 or us-gov-2 |
| falcon_api.cid           | (optional) CrowdStrike Falcon CID API override; Required for us-gov-2                                                                                                                                                                |
| falcon_api.host_override | (optional) Hostname of the CrowdStrike API endpoint to use, for example `api.crowdstrike.com`. When set, `cloud_region` is not used to select the API endpoint                                                                     |

> [!NOTE]
> FalconClusterGuard has no `falcon_api.client_id` or `falcon_api.client_secret`. Provide them with `falconSecret`. A FalconClusterGuard that sets them is rejected by strict validation (the `kubectl apply` default), and otherwise the fields are dropped.

#### FalconClusterGuard Configuration Settings
| Spec                      | Description                                                                                                                                                                                     |
|:--------------------------|:------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| installNamespace          | (optional) Override the default namespace of `falcon-system`                                                                                                                                    |
| image                     | (optional) The Falcon Cluster Guard image to use for all components. See [Image and Registry](#image-and-registry). |
| version                   | (optional) Falcon Cluster Guard version to install for all components (example: "7.33", "7.33.0", "7.33.0-1409"). Only used when the image is discovered from the CrowdStrike registry; see [Image and Registry](#image-and-registry). The discovered tag is kept until `version` changes, so newer tags are not picked up automatically. |
| imagePullPolicy           | (optional) Override the default image pull policy of IfNotPresent                                                                                                                               |
| imagePullSecrets          | (optional) List of references to secrets to use for pulling the image                                                                                                                           |
| clusterName               | (optional) Cluster name reported by every Falcon Cluster Guard component. The cluster name is usually discovered on managed Kubernetes (EKS, GKE, AKS). Set `clusterName` when it can't be discovered, for example on self-hosted clusters such as MicroK8s. |
| registry.type                       | (optional) Source registry for the Falcon Cluster Guard image: `crowdstrike` (default) or `private`. See [Image and Registry](#image-and-registry). |
| certManager.enabled                | (optional) Have cert-manager issue the Falcon Cluster Guard certificates instead of the operator. cert-manager must be installed before the operator starts. Default is `false`. See [Using cert-manager](#using-cert-manager). |
| certManager.issuerRef.name          | The cert-manager Issuer or ClusterIssuer that issues the admission webhook and Image Analyzer certificates. Required when `certManager.enabled` is `true`. |
| certManager.issuerRef.kind          | (optional) `Issuer` or `ClusterIssuer`. An `Issuer` must be in the install namespace. Default is `Issuer`. |
| certManager.issuerRef.group         | (optional) API group of the issuer, for external issuers. Default is `cert-manager.io`. |

#### Image and Registry
A deployment requires one of the following:
- **Falcon API credentials** in a [Falcon Secret](#falcon-secret-settings) (`falcon-client-id` and `falcon-client-secret`). The CID is fetched from the Falcon API.
- **`falcon.cid`, `image`, and `registry.type: private`** when Falcon API credentials are not available. The Image Analyzer needs the credentials, so it cannot be enabled this way.

`registry.type` sets where the image is pulled from:
- `crowdstrike` (default): the operator creates an image pull secret for the CrowdStrike registry. Requires Falcon API credentials from the Falcon Secret.
- `private`: the operator creates no pull secret, so the image must be pullable with `imagePullSecrets`, the cluster's global pull secret, or a registry mirror (for example, an `ImageDigestMirrorSet` in disconnected OpenShift clusters).

All components, including the Image Analyzer, use one Falcon Cluster Guard image, chosen in the following order:

1. `image`, when set.
2. With `registry.type: crowdstrike` and Falcon API credentials, the newest tag starting with `version` is discovered from the `internal.buildStage` repository (`release` by default). When `version` is not set, the newest tag is used.
3. Otherwise, the image bundled with the operator. This is intended for OpenShift clusters that install the operator through OLM and mirror images with [`oc mirror`](../../deployment/openshift/oc-mirror.md): the operator bundle sets the `RELATED_IMAGE_CLUSTER_GUARD` environment variable on the operator Deployment, so the image is mirrored with the operator. If it is not set, `image` is required.

To pull from a private registry:

```yaml
spec:
  registry:
    type: private
  image: myprivateregistry.internal.lan/falcon-clusterguard:7.40.0-1234
  imagePullSecrets:
    - name: my-pull-secret
```

To use the bundled image in a mirrored OpenShift cluster, set `registry.type: private` and leave `image` unset. Falcon API credentials alone do not enable discovery, so they can stay configured, for example for the Image Analyzer.

#### Internal Settings
These settings are for internal CrowdStrike testing only.

| Spec                      | Description                                                                                                                                                                                     |
|:--------------------------|:------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| internal.buildStage       | (optional) CrowdStrike registry build stage (`release` or `stage`). Default is `release`. Only used when the image is discovered; see [Image and Registry](#image-and-registry). |

#### Cluster Guard Controller Configuration Settings
| Spec                                              | Description                                                                                                                                                                                                  |
|:--------------------------------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| controller.disableClusterGuardController   | (optional) To disable the Falcon Cluster Guard Controller, set this field to the acknowledgment string: `"I understand this disables K8s metadata collection and degrades node sensor visibility"`. Omit this field (default) to keep the controller enabled. Disabling the controller on an existing resource removes its resources from the cluster. |
| controller.falcon                          | (optional) Falcon CTL overrides for the controller. See [Falcon CTL Option Overrides](#falcon-ctl-option-overrides). |
| controller.serviceAccount.annotations     | (optional) Configure annotations for the controller service account (e.g. for IAM role association)                                                                                                |
| controller.containerPort                   | (optional) Configure the port the controller container listens on (1024-65535). Default is `4443`.                                                                                                 |
| controller.watcherPort                     | (optional) Configure the port the falcon-watcher container listens on (1024-65535). Default is `4080`.                                                                                             |
| controller.tls.validity                    | (optional) Validity of the controller's TLS certificate in days. Default is `3650`. In cert-manager mode it sets the duration of the webhook Certificate.                                             |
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
| controller.nodeAffinity                    | (optional) [Node affinity](https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/) for the controller pods. AMD64 and ARM64 architectures are supported by default. |
| controller.tolerations                     | (optional) [Tolerations](https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/) for the controller pods. See the note on [removing tolerations](#removing-tolerations). |

> [!IMPORTANT]
> Always install Falcon Cluster Guard to its own unique namespace. We recommend the namespace `falcon-system`. The controller does not monitor its own namespace.

#### Node Sensor Configuration Settings
| Spec                                        | Description                                                                                                                                                                                      |
|:--------------------------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| nodeSensor.enabled                          | (optional) Controls whether the node sensor DaemonSet is deployed. Default is `true`. Setting it to `false` on an existing resource runs node cleanup (unless `disableCleanup` is set) and removes the node sensor resources. |
| nodeSensor.falcon                           | (optional) Falcon CTL overrides for the node sensor. See [Falcon CTL Option Overrides](#falcon-ctl-option-overrides). |
| nodeSensor.tolerations                      | (optional) [Tolerations](https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/) for the node sensor pods. See the note on [removing tolerations](#removing-tolerations). |
| nodeSensor.nodeAffinity                     | (optional) [Node affinity](https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/) for the node sensor pods. AMD64, ARM64, and s390x architectures are supported. By default, the sensor runs on all Linux nodes. |
| nodeSensor.updateStrategy                   | (optional) Configure the DaemonSet update strategy (RollingUpdate or OnDelete). Default is RollingUpdate.                                                                                        |
| nodeSensor.terminationGracePeriod           | (optional) Kills pod after a specified amount of time (in seconds). Default is 60 seconds.                                                                                                       |
| nodeSensor.serviceAccount.annotations      | (optional) Annotations that should be added to the node sensor Service Account (e.g. for IAM role association)                                                                                   |
| nodeSensor.disableCleanup                   | (optional) Disables the cleanup of `/opt/CrowdStrike` on nodes when the resource is deleted or the node sensor is disabled. The nodes keep their Agent ID (AID), so a node sensor deployed to them again reuses it. |
| nodeSensor.cleanupTimeout                   | (optional) How long node cleanup waits without any node finishing before it proceeds without the remaining nodes, as a duration such as `10m`. The wait restarts each time a node finishes. Must be greater than `0`. Default is `5m`. |
| nodeSensor.resources                        | (optional) Resources for the sensor DaemonSet, including `ephemeral-storage`. Recommended minimum for requests and limits: `250m` CPU and `500Mi` memory. |
| nodeSensor.gke.autopilot                    | (optional) Enable GKE Autopilot support for the node sensor DaemonSet.                                                                                                                           |
| nodeSensor.gke.deployAllowListVersion       | (optional) WorkloadAllowlist version for the sensor daemonset when using GKE AutoPilot (example: "v1.0.3").                                                                                      |
| nodeSensor.gke.cleanupAllowListVersion      | (optional) WorkloadAllowlist version for the cleanup daemonset when using GKE AutoPilot (example: "v1.0.2").                                                                                     |
| nodeSensor.priorityClass.deploy             | (optional) Deploy a PriorityClass for the node sensor DaemonSet. Default is false. With `gke.autopilot` and no `priorityClass.name`, one is deployed regardless. |
| nodeSensor.priorityClass.name               | (optional) Name of the PriorityClass to use for the node sensor DaemonSet. When the operator deploys the PriorityClass and no name is set, defaults to `falcon-clusterguard-node-security-critical`. |
| nodeSensor.priorityClass.value              | (optional) Value of the PriorityClass. Requires the operator to deploy the PriorityClass: `priorityClass.deploy` is `true`, or `gke.autopilot` is `true` without `priorityClass.name`. |
| nodeSensor.guardian.proxy.enabled           | (optional) Enable the Guardian Local Proxy (`falcon-proxy` Service). See [Guardian Local Proxy](#guardian-local-proxy). Default is `false`.                                                     |
| nodeSensor.guardian.proxy.port              | (required when `nodeSensor.guardian.proxy.enabled` is `true`) Container port for the proxy (40000–49512).                                                                                      |
| nodeSensor.guardian.proxy.tlsSecretName     | (optional) Name of an optional Secret with CA certificate(s) for upstream TLS verification. Default is `falcon-proxy-tls`.                                                                      |
| nodeSensor.dnsConfig                        | (optional) `dnsConfig` fields appended to the node sensor pod spec. See [Custom DNS for the Node Sensor](#custom-dns-for-the-node-sensor).                                                      |

#### Guardian Local Proxy
When `nodeSensor.guardian.proxy.enabled` is `true`, the operator exposes a `proxy` port on the sensor container and creates a `falcon-proxy` Service on port `80`. The Service uses `internalTrafficPolicy: Local`, so traffic always goes to the proxy on the same node.

```yaml
spec:
  nodeSensor:
    guardian:
      proxy:
        enabled: true
        port: 48080
```

##### Verifying upstream endpoints (TLS)
To have the proxy verify upstream TLS certificates, create a Secret with the CA bundle under the `ca.crt` key in `installNamespace`. The default name is `falcon-proxy-tls`; set `nodeSensor.guardian.proxy.tlsSecretName` to use a different one. The Secret is optional; without it, the proxy runs without a custom CA bundle.

```bash
kubectl create secret generic falcon-proxy-tls -n falcon-system --from-file=ca.crt=/path/to/ca.crt
```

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

#### Image Analyzer Configuration Settings
| Spec                                                  | Description                                                                                                                                                                                      |
|:------------------------------------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| imageAnalyzer.enabled                                 | (optional) Controls whether the Image Analyzer Deployment is deployed. Default is `false`. Setting it to `false` on an existing resource removes the Image Analyzer resources.                  |
| imageAnalyzer.nodeAffinity                            | (optional) [Node affinity](https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/) for the Image Analyzer pods. AMD64 and ARM64 architectures are supported by default. |
| imageAnalyzer.tolerations                             | (optional) [Tolerations](https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/) for the Image Analyzer pods. See the note on [removing tolerations](#removing-tolerations). |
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

#### Removing tolerations
Tolerations can be added or updated through the operator, but removing a toleration from the spec does not remove it from the Deployment or DaemonSet, since the operator cannot tell it apart from tolerations Kubernetes adds automatically. Delete it from the workload manually.

#### Falcon Sensor Settings
| Spec                      | Description                                                                                                                                                                                                                  |
|:--------------------------|:-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falcon.cid                | (optional) CrowdStrike Falcon CID override;<br> A [Falcon Secret with credentials](#falcon-secret-settings) is required if this field is not set;<br> Required for us-gov-2 |
| falcon.apd                | (optional) Disable the Falcon Sensor's use of a proxy.                                                                                                                                                                       |
| falcon.aph                | (optional) The application proxy host to use for Falcon sensor proxy configuration.                                                                                                                                          |
| falcon.app                | (optional) The application proxy port to use for Falcon sensor proxy configuration.                                                                                                                                          |
| falcon.billing            | (optional) Utilize default or Pay-As-You-Go billing.                                                                                                                                                                         |
| falcon.tags               | (optional) Sensor grouping tags are optional, user-defined identifiers that can be used to group and filter hosts. Allowed characters: all alphanumerics, '/', '-', and '_'.                                                  |
| falcon.trace              | (optional) Set sensor trace level (none, err, warn, info, debug).                                                                                                                                                            |

#### Falcon CTL Option Overrides
`controller.falcon` and `nodeSensor.falcon` override the top-level `falcon` settings `apd`, `aph`, `app`, `billing`, `tags`, and `trace` for one component. A setting left unset uses the top-level value, and a set one replaces it; `tags` replaces the top-level list rather than adding to it. `cid` is only set at the top level.

There is no per-component provisioning token: the `falcon-provisioning-token` key of the [Falcon Secret](#falcon-secret-settings) is the one token every component uses. The `provisioning_token` override of earlier previews was removed; strict validation rejects it, and otherwise the field is dropped.

For example, to collect debug logs from the node sensor only:

```yaml
spec:
  falcon:
    trace: warn
  nodeSensor:
    falcon:
      trace: debug
```

#### Falcon Secret Settings
`falconSecret` is the only way to provide the Falcon API client ID and secret and the provisioning token. The operator reads the client ID, client secret, and CID into memory for its own Falcon API calls, and never copies them into the FalconClusterGuard, a ConfigMap, or a secret of its own. The pods read `falcon-provisioning-token` (optional) from your secret as `FALCONCTL_OPT_PROVISIONING_TOKEN`, and the Image Analyzer reads `falcon-client-id` and `falcon-client-secret` (both required) as `AGENT_CLIENT_ID` and `AGENT_CLIENT_SECRET`.

| Spec                    | Description                                                                                                                                                               |
|:------------------------|:--------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falconSecret.enabled    | Required `true` unless `registry.type` is `private` and the Image Analyzer is not enabled; the API server rejects the resource otherwise. Default: `false`                 |
| falconSecret.namespace  | Required if `enabled: true`; the namespace of the k8s secret. It must be `installNamespace`, because pods can only read secrets in their own namespace. Otherwise the `Failed` condition reports `FalconSecretNamespace` and nothing is deployed. |
| falconSecret.secretName | Required if `enabled: true`; name of k8s secret with sensitive Falcon API and sensor values                                                                               |

##### Secret Keys
| Secret Key                | Description                                                                                                       |
|:--------------------------|:------------------------------------------------------------------------------------------------------------------|
| falcon-client-id          | CrowdStrike API Client ID                                                                                         |
| falcon-client-secret      | CrowdStrike API Client Secret                                                                                     |
| falcon-cid                | (optional) CrowdStrike Falcon CID; when present it takes precedence over [`falcon.cid`](#falcon-sensor-settings) and [`falcon_api.cid`](#falcon-api-settings) |
| falcon-provisioning-token | (optional) Installation token that prevents unauthorized hosts from being accidentally or maliciously added to your customer ID (CID); used by every component |

Example of creating the k8s secret with the Falcon values, in `installNamespace`:
```bash
kubectl create secret generic falcon-secret -n falcon-system \
--from-literal=falcon-client-id=$FALCON_CLIENT_ID \
--from-literal=falcon-client-secret=$FALCON_CLIENT_SECRET \
--from-literal=falcon-cid=$FALCON_CID \
--from-literal=falcon-provisioning-token=$FALCON_PROVISIONING_TOKEN
```

##### Rotating the secret
The operator watches the secret you name, so you do not label it or restart anything. It records the secret's `resourceVersion` on each workload's pod template: when you update the secret, for example to rotate the provisioning token or the client secret, the affected pods restart on their own and pick up the new values.

If the secret is missing, is in another namespace, or lacks a required key, the `Failed` condition reports `FalconSecretNotFound`, `FalconSecretNamespace`, or `FalconSecretInvalid`, names the secret and key but never a value, and nothing is deployed or restarted until you fix it.

##### GKE Autopilot
The GKE Autopilot WorkloadAllowlist matches the node sensor container's `envFrom`, so on Autopilot the sensor loads your secret whole and not key by key, as the Falcon Cluster Guard Helm chart does. With `nodeSensor.gke.autopilot: true`:

* `falconSecret.secretName` must be `falcon-clusterguard-secret` (recommended) or `falcon-node-sensor-secret` (for an existing secret you migrate from the node sensor). The API server rejects any other name.
* The secret's keys are the sensor environment variable names: `FALCONCTL_OPT_CID` and `FALCONCTL_OPT_PROVISIONING_TOKEN` (optional), together with the `falcon-client-id` and `falcon-client-secret` keys the operator reads for its own API calls. Because the secret is loaded whole, the sensor container also sees `falcon-client-id` and `falcon-client-secret` as environment variables with those names, which the sensor ignores.

```bash
kubectl create secret generic falcon-clusterguard-secret -n falcon-system \
--from-literal=falcon-client-id=$FALCON_CLIENT_ID \
--from-literal=falcon-client-secret=$FALCON_CLIENT_SECRET \
--from-literal=FALCONCTL_OPT_CID=$FALCON_CID \
--from-literal=FALCONCTL_OPT_PROVISIONING_TOKEN=$FALCON_PROVISIONING_TOKEN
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


### Network Requirements

If your cluster enforces NetworkPolicy, allow the connections below. The operator does not create NetworkPolicies.

#### Ingress

| Destination pod | Port | From | Purpose |
|:---|:---|:---|:---|
| Cluster Guard Controller | `50051` | Node sensor on every node | Kubernetes metadata over gRPC with mutual TLS |
| Cluster Guard Controller | `4443` | kube-apiserver, Image Analyzer, kubelet | Admission webhook, install guard, scan results, probes |
| Cluster Guard Controller | `4080` | kubelet | Watcher probes |
| Image Analyzer | `8001` | Cluster Guard Controller | Image scan requests |

These are pod ports, not Service ports. The node sensor uses `hostNetwork: true`, so allow it by node address rather than by pod or namespace selector. kube-apiserver calls the admission webhook from the control plane, so allow `4443` from any source.

#### Egress

| Source | Destination | Port |
|:---|:---|:---|
| Cluster Guard Controller, Image Analyzer | Cluster DNS | `53` TCP/UDP |
| Cluster Guard Controller, Image Analyzer | kube-apiserver | Usually `443` or `6443` |
| Cluster Guard Controller | CrowdStrike cloud, or your proxy | `443`, or the proxy port |
| Image Analyzer | [CrowdStrike API and upload servers](https://github.com/CrowdStrike/falcon-helm/blob/main/helm-charts/falcon-image-analyzer/README.md#allow-traffic-to-crowdstrike-servers) for your region, or your proxy | `443`, or the proxy port |
| Image Analyzer | Every registry that hosts an image running in the cluster | `443`, or the registry's port |
| Image Analyzer | Cluster Guard Controller pod | `4443` |
| Cluster Guard Controller | Image Analyzer pod | `8001` |

The node sensor uses the node's network, so it is not subject to NetworkPolicy. The node must reach the CrowdStrike cloud, or your proxy.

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
- **Deleting the FalconClusterGuard** removes the Certificates, the Issuers and the Secrets cert-manager wrote for them; Secrets cert-manager wrote for other Certificates are not touched. The FalconClusterGuard keeps its finalizer while cert-manager mode is on, so the Secrets are removed before it is gone.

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

The controller creates the install guard ValidatingWebhookConfiguration `install-guard.falcon-clusterguard.crowdstrike.com` itself and sets the cluster-scoped `InstallGuardOwner` resource `falcon-clusterguard` as its owner. The operator creates the `InstallGuardOwner`. It is deleted when the FalconClusterGuard is deleted or the Cluster Guard Controller is disabled, which removes the webhook configuration.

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
> Only one FalconClusterGuard can run per cluster.
>
> After you delete any FalconNodeSensor, FalconAdmission, and FalconImageAnalyzer resources, FalconClusterGuard installs on its own once they and the resources they created are gone. While it waits, the `Success` condition is `False` and names what it is waiting for. If `installNamespace` belongs to a FalconContainer, set `installNamespace` to a different namespace.

### Uninstall Steps
To uninstall Falcon Cluster Guard simply remove the FalconClusterGuard resource. The operator will uninstall Falcon Cluster Guard from the cluster.

```sh
kubectl delete falconclusterguard --all
```

> [!NOTE]
> During uninstallation, the operator deletes the node sensor DaemonSet and then runs a cleanup DaemonSet to remove `/opt/CrowdStrike` from each node the node sensor ran on. A node counts as finished once its cleanup pod is running or has failed to start (for example `ErrImageNeverPull`, `ImagePullBackOff`, or `CrashLoopBackOff`). Uninstallation proceeds without the remaining nodes once no node has finished for `nodeSensor.cleanupTimeout` (default `5m`); the wait restarts each time a node finishes. To find the nodes that have not been cleaned up while uninstallation is waiting, run `kubectl get pods -n <installNamespace> -l app=falcon-sensor-cleanup -o wide`: a node with no cleanup pod, or one that is not `Running`, still has `/opt/CrowdStrike`. Remove the directory on those nodes manually to prevent stale Agent IDs from being reused on reinstallation. See [Troubleshooting](#troubleshooting) for stalled cleanups.

### Sensor upgrades
All components use one image, so the Cluster Guard Controller, node sensor, and Image Analyzer are upgraded together.

- **CrowdStrike registry:** set or update `version` and apply the change. The discovered tag is kept until `version` changes, so newer tags are not picked up while `version` is unchanged or unset.
- **Private registry:** update `image` and apply the change.

The operator rolls out the new image, following each workload's `updateStrategy`.

> [!IMPORTANT]
> If uninstall protection is enabled, the install guard denies the rollout. Disable uninstall protection or use a maintenance token first. See [Uninstall Protection](#uninstall-protection).

### Troubleshooting

- Falcon Operator modifies the FalconClusterGuard CR based on what is happening in the cluster. You can list the CR, Operator Version, and Sensor version by running the following:

  ```sh
  $ kubectl get falconclusterguard -o wide
  NAME                  SENSOR                                      NODE SENSOR   CONTROLLER   STATUS             OPERATOR VERSION   AGE
  falcon-clusterguard   7.33.0-1234.container.x86_64.Release.US-1   true                       InstallSucceeded   1.13.0             5m
  ```

  `CONTROLLER` is empty unless the Cluster Guard Controller is disabled. `OPERATOR VERSION` is shown only with `-o wide`. You can get more insight by viewing the FalconClusterGuard CRD in full detail:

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

- Each enabled component reports its readiness as a status condition on the FalconClusterGuard resource: `ClusterGuardControllerReady`, `NodeSensorReady`, and `ImageAnalyzerReady`. A condition is `True` once the component's pods are available, `False` with reason `Progressing` while it rolls out, and `False` with reason `Failed` when a pod is stuck (for example `ImagePullBackOff` or `CrashLoopBackOff`), with a message naming the pod and container. The `Success` condition stays `False` until every enabled component is ready:
  ```sh
  kubectl get falconclusterguard -o jsonpath='{range .items[].status.conditions[*]}{.type}={.status} {.reason}: {.message}{"\n"}{end}'
  ```

  When the node sensor DaemonSet has no pods, the API server may be rejecting them, for example because a security context constraint, pod security admission, or a policy engine denies privileged pods. The DaemonSet's `FailedCreate` events show the reason:
  ```sh
  kubectl describe daemonset falcon-sensor -n <installNamespace>
  ```

- While a FalconClusterGuard resource is being deleted, `NodeSensorReady` reports node cleanup progress, for example `Running node cleanup: 2 of 3 nodes finished, waiting up to 5m0s for the next node`. Cleanup pods that are never created, for example because a security context constraint, pod security admission, or a policy engine rejects privileged pods, delay uninstallation by the full `cleanupTimeout`; `kubectl describe daemonset falcon-sensor-cleanup -n <installNamespace>` shows why. To end a stalled node cleanup on the next pass, shorten `cleanupTimeout` on the resource being deleted; nodes that have not finished keep `/opt/CrowdStrike`:
  ```sh
  kubectl patch falconclusterguard <name> --type merge -p '{"spec":{"nodeSensor":{"cleanupTimeout":"1s"}}}'
  ```
  To skip the rest of node cleanup instead, set `disableCleanup`. The cleanup DaemonSet is deleted and `/opt/CrowdStrike` is left on every node that has not finished:
  ```sh
  kubectl patch falconclusterguard <name> --type merge -p '{"spec":{"nodeSensor":{"disableCleanup":true}}}'
  ```
  While a FalconDeployment that manages the FalconClusterGuard still exists, it may revert changes made to the FalconClusterGuard. In that case, set either field under `spec.falconClusterGuard.nodeSensor` of the FalconDeployment instead.

  If the operator is not running, the deletion cannot finish until its finalizer is removed. Removing it skips node cleanup and leaves the cleanup DaemonSet, if any, to be garbage collected:
  ```sh
  kubectl patch falconclusterguard <name> --type json -p '[{"op":"remove","path":"/metadata/finalizers"}]'
  ```

- The Cluster Guard Controller creates the following ConfigMaps at runtime (not managed by the operator):
  - `falcon-kac-aid` — stores the sensor AID (agent ID) after registration
  - `falcon-kac-meta` — stores cluster metadata (e.g. cluster name discovered by the sensor)
  - `falcon-kac-pol` — stores policy data pulled from the Falcon platform
  - `falcon-kac-state` — stores internal sensor state
