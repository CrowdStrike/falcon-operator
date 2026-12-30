# Falcon Node Sensor

> [!IMPORTANT]
> **Announcement:** In January 2027, the Falcon sensor for Linux (DaemonSet), Kubernetes Admission Controller (KAC), and Image Assessment at Runtime (IAR) will be consolidated into Falcon Cluster Guard. Read the [Falcon Cluster Guard Announcement](../../../FALCON_CLUSTER_GUARD.md) to prepare your environment.

> [!NOTE]
> For new deployments, [`FalconClusterGuard`](../clusterguard/README.md) is recommended. It deploys the node sensor, the Cluster Guard Controller, and the Image Analyzer from a single resource. `FalconNodeSensor` remains supported. Do not run a `FalconNodeSensor` alongside a `FalconClusterGuard` with the node sensor enabled, because both deploy a sensor DaemonSet to every node.

## About Falcon Cloud Workload Protection

Learn more at [product page](https://www.crowdstrike.com/cloud-security-products/falcon-cloud-workload-protection/) and [Linux sensor blog](https://www.crowdstrike.com/blog/tech-center/linux-protection/).

## About FalconNodeSensor Custom Resource (CR)
Falcon Operator introduces the FalconNodeSensor Custom Resource (CR) to the cluster. The resource is meant to install, configure, and uninstall the Falcon Linux Sensor on the cluster nodes. This resource deploys a kernel module to the Kubernetes nodes which runs as _privileged_.

### Version Support Matrix

| Operator Version | Sensor Version  | Notes                                                                                |
|------------------|-----------------|--------------------------------------------------------------------------------------|
| v1.15.0          | >= 7.40         | —                                                                                    |
| v1.14.0          | >= 7.40         | Deprecated node backend option. Added new CrowdStrike config volume.                 |
| v1.13.0          | >= 7.35, < 7.40 | —                                                                                    |
| v1.12.1          | >= 7.35, < 7.40 | Added Falcon Data Protection for Cloud support for self-managed Kubernetes clusters. |
| v1.11.0          | >= 7.31, < 7.40 | —                                                                                    |
| v1.10.0          | >= 7.31, < 7.40 | —                                                                                    |
| v1.9.0           | >= 7.31, < 7.40 | Added unified falcon-sensor image path support (non-regionalized).                   |

### FalconNodeSensor CR Configuration using CrowdStrike API Keys

> [!IMPORTANT]
> To start the FalconNodeSensor installation using CrowdStrike API Keys to allow the operator to determine your Falcon Customer ID (CID) as well as pull down the CrowdStrike Falcon Sensor container image, please create the following FalconNodeSensor resource to your cluster. You will need to provide CrowdStrike API Keys and CrowdStrike cloud region for the installation. It is recommended to establish new API credentials for the installation at https://falcon.crowdstrike.com/support/api-clients-and-keys, required permissions are:
> * Falcon Images Download: **Read**
> * Sensor Download: **Read**

Create the Falcon secret in the namespace the FalconNodeSensor is installed in (`falcon-system` by default) before you apply it. See [Falcon Secret Settings](#falcon-secret-settings) for all supported keys:

```bash
kubectl create namespace falcon-system
kubectl create secret generic falcon-secret -n falcon-system \
--from-literal=falcon-client-id=$FALCON_CLIENT_ID \
--from-literal=falcon-client-secret=$FALCON_CLIENT_SECRET
```

Example:
```yaml
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconNodeSensor
metadata:
  name: falcon-node-sensor
spec:
  falconSecret:
    enabled: true
    namespace: PLEASE_FILL_IN
    secretName: PLEASE_FILL_IN
  falcon_api:
    cloud_region: autodiscover
  node: {}
  falcon: {}
```

> [!NOTE]
> Setting `falcon_api.client_id`, `falcon_api.client_secret`, and `falcon.provisioning_token` directly in the resource will be deprecated in an upcoming release. Use [`falconSecret`](#falcon-secret-settings) instead.

### FalconNodeSensor CR Configuration with Falcon Customer ID (CID) and non-CrowdStrike Registry

Example:
```yaml
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconNodeSensor
metadata:
  name: falcon-node-sensor
spec:
  falcon:
    cid: PLEASE_FILL_IN
  node:
    image: myregistry/project/image:version
```

### FalconNodeSensor Reference Manual

#### Falcon API Settings
| Spec                     | Description                                                                                                                                                                                                                          |
|:-------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falcon_api.client_id     | (optional) CrowdStrike API Client ID. Will be deprecated in an upcoming release; use [`falconSecret`](#falcon-secret-settings). |
| falcon_api.client_secret | (optional) CrowdStrike API Client Secret. Will be deprecated in an upcoming release; use [`falconSecret`](#falcon-secret-settings). |
| falcon_api.cloud_region  | (optional) CrowdStrike cloud region (allowed values: autodiscover, us-1, us-2, us-3, eu-1, us-gov-1, us-gov-2);<br> Falcon API credentials or [Falcon Secret with credentials](#falcon-secret-settings) are required if `cloud_region: autodiscover`;<br> `autodiscover` cannot be used for us-gov-1 or us-gov-2                                                                                                                                                                      |
| falcon_api.cid           | (optional) CrowdStrike Falcon CID API override; Required for us-gov-2                                                                                                                                                                                           |

#### Node Configuration Settings
| Spec                                | Description                                                                                                                                                                               |
| :---------------------------------- | :---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| installNamespace                    | (optional) Override the default namespace of falcon-system                                                                                                                                |
| node.tolerations                    | (optional) See https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/ for examples on configuring tolerations                                                      |
| node.nodeAffinity                   | (optional) See https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/ for examples on configuring nodeAffinity                                                          |
| node.image                          | (optional) Location of the Falcon Sensor Image. Use this field only when pulling from non-CrowdStrike registries (e.g., when you mirror the original image to your own image repository). For CrowdStrike registries, use `node.version` instead. |
| node.imagePullPolicy                | (optional) Override the default Falcon Container image pull policy of Always                                                                                                              |
| node.imagePullSecrets               | (optional) list of references to secrets to use for pulling image from image_override location.                                                                                           |
| node.terminationGracePeriod         | (optional) Kills pod after a specified amount of time (in seconds). Default is 60 seconds.                                                                                                |
| node.serviceAccount.annotations     | (optional) Annotations that should be added to the Service Account (e.g. for IAM role association)                                                                                        |
| node.backend                        | **(Deprecated)** This field is ignored. It may be removed in a future sensor release.                                                    |
| node.disableCleanup                 | (optional) Cleans up `/opt/CrowdStrike` on the nodes by deleting the files and directory.                                                                                                 |
| node.resources.limits.cpu           | (optional) CPU limit for the sensor DaemonSet. Minimum: `250m`.                                                                                                                           |
| node.resources.limits.memory        | (optional) Memory limit for the sensor DaemonSet. Minimum: `500Mi`.                                                                                                                       |
| node.resources.limits.ephemeral-storage | (optional) Ephemeral storage limit for the sensor DaemonSet.                                                                                                                          |
| node.resources.requests.cpu         | (optional) CPU request for the sensor DaemonSet. Minimum: `250m`.                                                                                                                         |
| node.resources.requests.memory      | (optional) Memory request for the sensor DaemonSet. Minimum: `500Mi`.                                                                                                                     |
| node.resources.requests.ephemeral-storage | (optional) Ephemeral storage request for the sensor DaemonSet.                                                                                                                      |
| node.clusterName                    | (optional) When running on an unmanaged K8S cluster, set a cluster name. When running on managed K8S (e.g. EKS, GKE, AKS), cluster name is resolved cloud-side                            |
| node.version                        | (optional) Enforce particular Falcon Sensor version to be installed (example: "6.35", "6.35.0-13207"). Use this field when pulling from CrowdStrike registries (when using Falcon API credentials). For non-CrowdStrike registries, use `node.image` instead. |
| node.gke.autopilot                  | (optional) Enable GKE Autopilot support for FalconNodeSensor.                                                                                                                             |
| node.gke.deployAllowListVersion     | (optional) WorkloadAllowlist version for the sensor daemonset when using GKE AutoPilot. (example: "v1.0.3" for crowdstrike-falconsensor-deploy-allowlist-v1.0.3)  |
| node.gke.cleanupAllowListVersion    | (optional) WorkloadAllowlist version for the cleanup daemonset when using GKE AutoPilot (example: "v1.0.2" for crowdstrike-falconsensor-cleanup-allowlist-v1.0.2)  |

> [!NOTE]
> **Resource limits and kernel mode:** Configuring resource limits (`node.resources.*`) is not recommended if the sensor is running in kernel mode. To check which mode the sensor is using, run `ps aux | grep falcon` on a node: `falcon-sensor` indicates kernel mode, `falcon-sensor-bpf` indicates eBPF mode.

> [!IMPORTANT]
> node.tolerations will be appended to the existing tolerations for the daemonset due to GKE Autopilot allowing users to manage Tolerations directly in the console. See documentation here: https://cloud.google.com/kubernetes-engine/docs/how-to/workload-separation. Removing Tolerations from an existing daemonset requires a redeploy of the FalconNodeSensor manifest.

#### Falcon Sensor Settings
| Spec                      | Description                                                                                                                                                                                                                  |
|:--------------------------|:-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falcon.cid                | (optional) CrowdStrike Falcon CID override;<br> [Falcon API credentials](#falcon-api-settings) or [Falcon Secret with credentials](#falcon-secret-settings) are required if this field is not set;<br> Required for us-gov-2 |
| falcon.apd                | (optional) Disable the Falcon Sensor's use of a proxy.                                                                                                                                                                       |
| falcon.aph                | (optional)  The application proxy host to use for Falcon sensor proxy configuration.                                                                                                                                         |
| falcon.app                | (optional)  The application proxy port to use for Falcon sensor proxy configuration.                                                                                                                                         |
| falcon.billing            | (optional)  Utilize default or Pay-As-You-Go billing.                                                                                                                                                                        |
| falcon.provisioning_token | (optional) Installation token that prevents unauthorized hosts from being accidentally or maliciously added to your customer ID (CID). Will be deprecated in an upcoming release; use [`falconSecret`](#falcon-secret-settings). |
| falcon.tags               | (optional)  Sensor grouping tags are optional, user-defined identifiers that can used to group and filter hosts. Allowed characters: all alphanumerics, '/', '-', and '_'.                                                   |
| falcon.trace              | (optional)  Set sensor trace level.                                                                                                                                                                                          |
| falcon.cloud              | (optional)  CrowdStrike cloud region to specify where the CID resides (`us-1`, `us-2`, `us-3`, `eu-1`, `us-gov-1`, `us-gov-2`)<br><br>**NOTE:** This option is supported by Falcon sensor version 7.28 and above                      |

#### Falcon Internal Settings
| Spec                                         | Description                                                                                                                                |
|:-------------------------------------------- |:-------------------------------------------------------------------------------------------------------------------------------------------|
| internal.crowdstrikeRegistryRepoOverride     | (optional) Specify a custom repository path within registry.crowdstrike.com for the sensor image when using Falcon API credentials.        |

#### Falcon Secret Settings
| Spec                    | Description                                                                                                                                                                                    |
|:------------------------|:-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falconSecret.enabled    | Enable reading sensitive Falcon API and Falcon sensor values from k8s secret; Default: `false`                                                                                                 |
| falconSecret.namespace  | Required if `enabled: true`; the namespace of the k8s secret. It must be the `installNamespace` of the FalconNodeSensor (`falcon-system` by default), because pods can only read secrets in their own namespace. Otherwise the resource reports a `FalconSecretNamespace` condition and nothing is deployed. |
| falconSecret.secretName | Required if `enabled: true`; name of k8s secret with the Falcon API and sensor values<br><br> Secret name must be `"falcon-node-sensor-secret"` if deploying on a GKE Autopilot cluster; see [GKE Autopilot](#gke-autopilot-configuration). |

Falcon secret settings are used to read the following sensitive Falcon API and sensor values from an existing k8s secret on your cluster.

> [!IMPORTANT]
> When Falcon Secret is enabled, ALL spec parameters in the list of [secret keys](#secret-keys) will be overwritten.
> If a key/value does not exist in your k8s secret, the value will be overwritten as an empty string.

The pods read the secret you create directly, so the operator does not copy its values into a ConfigMap or into a secret of its own. The sensor reads `falcon-provisioning-token` from it as `FALCONCTL_OPT_PROVISIONING_TOKEN`; the client ID, client secret, and CID are read by the operator only, for its own Falcon API calls. The operator records the secret's `resourceVersion` on the pod template: when you update the secret, for example to rotate the provisioning token, the pods restart on their own and pick up the new value. Editing the secret before the resource exists, or creating it afterwards, is also picked up.

If the secret is missing, is in another namespace, or lacks a required key, the resource reports the reason in its `Failed` condition (`FalconSecretNotFound`, `FalconSecretNamespace`, or `FalconSecretInvalid`), names the secret and key but never a value, and nothing is deployed or restarted until you fix it.

##### Secret Keys
| Secret Key                | Description                                                                                   |
|:--------------------------|:----------------------------------------------------------------------------------------------|
| falcon-client-id          | Replaces [`falcon_api.client_id`](#falcon-api-settings)                                       |
| falcon-client-secret      | Replaces [`falcon_api.client_secret`](#falcon-api-settings)                                   |
| falcon-cid                | Replaces [`falcon_api.cid`](#falcon-api-settings) and [`falcon.cid`](#falcon-sensor-settings) |
| falcon-provisioning-token | Replaces [`falcon.provisioning_token`](#falcon-sensor-settings)                               |

Example of creating the k8s secret with the Falcon values, in the namespace the FalconNodeSensor is installed in:
```bash
kubectl create secret generic falcon-secret -n falcon-system \
--from-literal=falcon-client-id=$FALCON_CLIENT_ID \
--from-literal=falcon-client-secret=$FALCON_CLIENT_SECRET \
--from-literal=falcon-cid=$FALCON_CID \
--from-literal=falcon-provisioning-token=$FALCON_PROVISIONING_TOKEN
```

#### Advanced Settings
The following settings provide an alternative means to select which version of Falcon sensor is deployed. Their use is not recommended. Instead, an explicit SHA256 hash should be configured using the `node.image` property above.

See `docs/ADVANCED.md` for more details.

| Spec | Default Value | Description |
| :- | :- | :- |
| node.advanced.autoUpdate | `off` | Automatically updates a deployed Falcon sensor as new versions are released. This has no effect if a specific image or version has been requested. Valid settings are:<ul><li>`force` -- Reconciles the resource after every check for a new version</li><li>`normal` -- Reconciles the resource whenever a new version is detected</li><li>`off` -- No automatic updates</li></ul>
| node.advanced.updatePolicy | _none_ | If set, applies the named Linux sensor update policy, configured in Falcon UI, to select which version of Falcon sensor to install. The policy must be enabled and must match the CPU architecture of the cluster (AMD64 or ARM64). |

> [!NOTE]
> DaemonSet deployments of sensor versions 7.33 and earlier of the Falcon sensor for Linux are blocked from updates and
> uninstallation if their sensor update policy has the **Uninstall and maintenance protection** setting enabled. Before
> upgrading or uninstalling these versions of the sensor, move the sensors to a new sensor update policy with this
> policy setting turned off. For more info, see [Sensor update and uninstallation for DaemonSet sensor versions 7.33
> and lower](https://falcon.crowdstrike.com/documentation/anchor/sc632f2e).

##### Automatic Update Frequency
The operator checks for new releases of Falcon sensor once every 24 hours by default. This can be adjusted by setting the `--sensor-auto-update-interval` command-line flag to any value acceptable by [Golang's ParseDuration](https://pkg.go.dev/time#ParseDuration) function. However, it is strongly recommended that this be left at the default, as each cycle involves queries to the Falcon API and too many could result in throttling.

> [!IMPORTANT]
> All arguments are optional, but successful deployment requires either **Falcon API credentials (client ID and client secret, provided with `falconSecret`) or the Falcon cid and image**. When deploying using the CrowdStrike Falcon API, the container image and CID will be fetched from CrowdStrike Falcon API. While in the latter case, the CID and image location is explicitly specified by the user.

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

#### Image selection order

The operator chooses the FalconNodeSensor image in the following order:

1. **`node.image`**: if set, this image is always used.
2. **CrowdStrike API lookup**: if Falcon API credentials are configured, the operator uses the CrowdStrike API to find the image for `node.version` (or the latest image if no version is set).
3. **Operator bundled image**: if no Falcon API credentials are configured, the operator uses the image referenced by the `RELATED_IMAGE_NODE_SENSOR` environment variable. Only the OpenShift certified operator installed through OLM sets this variable.
4. If none of the above apply, the operator reports an error and does not deploy FalconNodeSensor.

Falcon API credentials are considered configured when both `falcon_api.client_id` and `falcon_api.client_secret` are set, or when `falconSecret.enabled` is `true`. Setting only one of `client_id` or `client_secret` does not count as configured.

> [!NOTE]
> When Falcon API credentials are configured, the operator bundled image is never used, even if the CrowdStrike API lookup fails. In disconnected or `oc mirror` environments where the operator cannot pull the image returned by the CrowdStrike API, set `node.image` to your mirrored image.

When the operator bundled image is used, the operator does not call the CrowdStrike API, so you must also set `falcon.cid`.

### Install Steps
With Falcon Operator installed, run the following command to install the FalconNodeSensor CR:
```sh
kubectl create -f https://raw.githubusercontent.com/crowdstrike/falcon-operator/main/config/samples/falcon_v1alpha1_falconnodesensor.yaml --edit=true
```
The above command uses an example `yaml` file from the Falcon Operator GitHub repository that allows you to easily configure the FalconNodeSensor CR using the Falcon API method.

### Uninstall Steps
To uninstall the FalconNodeSensor CR, simply remove the FalconNodeSensor resource. The operator will uninstall the Falcon Sensor from the cluster.

```sh
kubectl delete falconnodesensors --all
```

### Sensor upgrades

To upgrade the sensor version:

- **For CrowdStrike registries** (when using Falcon API credentials): Add and/or update the `version` field in the FalconNodeSensor resource and apply the change.
- **For non-CrowdStrike registries**: Add and/or update the `image` field in the FalconNodeSensor resource and apply the change.

The operator will detect the change and perform the upgrade by restarting the daemonset pods one by one.

> [!NOTE]
> DaemonSet deployments of sensor versions 7.33 and earlier of the Falcon sensor for Linux are blocked from updates and
> uninstallation if their sensor update policy has the **Uninstall and maintenance protection** setting enabled. Before
> upgrading or uninstalling these versions of the sensor, move the sensors to a new sensor update policy with this
> policy setting turned off. For more info, see [Sensor update and uninstallation for DaemonSet sensor versions 7.33
> and lower](https://falcon.crowdstrike.com/documentation/anchor/sc632f2e).

### Troubleshooting

- To see the FalconNodeSensor resource on the cluster which includes the operator and sensor versions:
  ```sh
  kubectl get falconnodesensors -A
  ```

- To verify the existence of the daemonset object:
  ```sh
  kubectl get daemonsets.apps -n mynamespace
  ```
  where `mynamespace` is the installed namespace of FalconNodeSensor.

- To verify the existence of the sensor objects:
  ```sh
  kubectl get pods -n mynamespace
  ```
  where `mynamespace` is the installed namespace of FalconNodeSensor.

- To review the logs of Falcon Operator:
  ```sh
  kubectl -n falcon-operator logs -f deploy/falcon-operator-controller-manager -c manager
  ```

- To review the currently deployed version of the operator:
  ```sh
  kubectl get falconnodesensors -A -o=jsonpath='{.items[].status.version}'
  ```

- There are some instances where you may see Pods crashlooping when uninstalling the node sensor. An example from the operator logs:
  ```
  2025-06-10T15:43:00Z    INFO    /opt/CrowdStrike may have not been removed on node colima-arm64 due to the cleanup pod crashlooping. See the troubleshooting section of the node sensor documentation for more information.    {"controller": "falconnodesensor", "controllerGroup": ││  "falcon.crowdstrike.com", "controllerKind": "FalconNodeSensor", "FalconNodeSensor": {"name":"falcon-node-sensor"}, "namespace": "", "name": "falcon-node-sensor", "reconcileID": "b19a4bb0-bfb7-4ac0-99b4-15f93713fc04", "DaemonSet": {"name":"falcon-node-sensor"}}
  ```
  In the event of an incomplete uninstallation, manually remove the /opt/CrowdStrike directory on affected nodes identified in the logs to prevent these potential issues:
  1. The /opt/CrowdStrike directory will consume unnecessary disk space
  2. Subsequent sensor reinstallations will reuse the previous Agent ID (AID) found in /opt/CrowdStrike/falconstore
