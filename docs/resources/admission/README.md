# Falcon Admission Controller

> [!IMPORTANT]
> **Announcement:** In January 2027, the Falcon sensor for Linux (DaemonSet), Kubernetes Admission Controller (KAC), and Image Assessment at Runtime (IAR) will be consolidated into Falcon Cluster Guard. Read the [Falcon Cluster Guard Announcement](../../../FALCON_CLUSTER_GUARD.md) to prepare your environment.

> [!NOTE]
> For new deployments, [`FalconClusterGuard`](../clusterguard/README.md) is recommended. Its Cluster Guard Controller provides admission control and cluster visibility, and it deploys the node sensor and the Image Analyzer from the same resource. `FalconAdmission` remains supported. Do not run a `FalconAdmission` alongside a `FalconClusterGuard`, because the cluster would then run two Falcon admission controllers.

## About FalconAdmission Custom Resource (CR)
Falcon Operator introduces the FalconAdmission Custom Resource (CR) to the cluster. The resource is meant to install, configure, and uninstall the Falcon Admission Controller on the cluster.

### FalconAdmission CR Configuration using CrowdStrike API Keys
To start the FalconAdmission installation using CrowdStrike API Keys to allow the operator to determine your Falcon Customer ID (CID) as well as pull down the CrowdStrike Falcon Admission Controller image, please create the following FalconAdmission resource to your cluster.

> [!IMPORTANT]
> You will need to provide CrowdStrike API Keys and CrowdStrike cloud region for the installation. It is recommended to establish new API credentials for the installation at https://falcon.crowdstrike.com/support/api-clients-and-keys, required permissions are:
> * Falcon Images Download: **Read**
> * Sensor Download: **Read**

Create the Falcon secret in the namespace the FalconAdmission is installed in (`falcon-kac` by default) before you apply it. See [Falcon Secret Settings](#falcon-secret-settings) for all supported keys:

```bash
kubectl create namespace falcon-kac
kubectl create secret generic falcon-secret -n falcon-kac \
--from-literal=falcon-client-id=$FALCON_CLIENT_ID \
--from-literal=falcon-client-secret=$FALCON_CLIENT_SECRET
```

Example:

```yaml
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconAdmission
metadata:
  name: falcon-admission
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

> [!NOTE]
> Setting `falcon_api.client_id`, `falcon_api.client_secret`, and `falcon.provisioning_token` directly in the resource will be deprecated in an upcoming release. Use [`falconSecret`](#falcon-secret-settings) instead.

### FalconAdmission Reference Manual

#### Version Support Matrix

| Operator Version | Sensor Version | Notes                                                                                                 |
|------------------|----------------|-------------------------------------------------------------------------------------------------------|
| v1.15.0          | >= 7.33        | —                                                                                                     |
| v1.14.0          | >= 7.33        | Increased default KAC watcher resources. Increased startup and liveness probe times for KAC 7.40+.    |
| v1.13.0          | >= 7.33        | —                                                                                                     |
| v1.12.1          | >= 7.33        | —                                                                                                     |
| v1.11.0          | >= 7.33        | —                                                                                                     |
| v1.10.0          | >= 7.33        | Added KAC extended resource monitoring capabilities.<br/>Added unified falcon-kac image path support. |
| v1.9.0           | <= 7.32        | Added `falconImageAnalyzerNamespace` param to support communication with Falcon Image Analyzer.       |

> [!NOTE]
> Falcon KAC multi-arch images are available starting with version `7.26.x`. Operator versions >= 1.3.x are compatible with Falcon KAC v7.26+, but Falcon KAC can only be deployed to ARM64 clusters if using Operator versions 1.6.0+.

#### Falcon API Settings
| Spec                     | Description                                                                                                                                                                                                                          |
|:-------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falcon_api.client_id     | (optional) CrowdStrike API Client ID. Will be deprecated in an upcoming release; use [`falconSecret`](#falcon-secret-settings). |
| falcon_api.client_secret | (optional) CrowdStrike API Client Secret. Will be deprecated in an upcoming release; use [`falconSecret`](#falcon-secret-settings). |
| falcon_api.cloud_region  | (optional) CrowdStrike cloud region (allowed values: autodiscover, us-1, us-2, us-3, eu-1, us-gov-1, us-gov-2);<br> Falcon API credentials or [Falcon Secret with credentials](#falcon-secret-settings) are required if `cloud_region: autodiscover`;<br> `autodiscover` cannot be used for us-gov-1 or us-gov-2 |
| falcon_api.cid           | (optional) CrowdStrike Falcon CID API override; Required for us-gov-2                                                                                                                                                                                        |

#### Admission Controller Configuration Settings
| Spec                                      | Description                                                                                                                                                                                                             |
| :----------------------------------       | :----------------------------------------------------------------------------------------------------------------------------------------                                                                               |
| installNamespace                          | (optional) Override the default namespace of falcon-kac                                                                                                                                                                 |
| image                                     | (optional) Leverage a Falcon Admission Controller Sensor image that is not managed by the operator; typically used with custom repositories; overrides all registry settings; might require admissionConfig.imagePullSecrets to be set |
| version                                   | (optional) Enforce particular Falcon Admission Controller version to be installed (example: "6.31", "6.31.0", "6.31.0-1409")                                                                                            |
| clusterName                               | (optional) Custom cluster name to be used by the Falcon Admission Controller if automatic discovery fails. Note that this value cannot be changed after initial deployment and requires a full redeployment to modify.  |
| registry.type                             | Registry to mirror Falcon Admission Controller (allowed values: acr, ecr, crowdstrike, gcr, openshift)                                                                                                                  |
| registry.tls.insecure_skip_verify         | (optional) Skip TLS check when pushing Falcon Admission to target registry (only for demoing purposes on self-signed openshift clusters)                                                                                |
| registry.tls.caCertificate                | (optional) A string containing an optionally base64-encoded Certificate Authority Chain for self-signed TLS Registry Certificates                                                                                       |
| registry.tls.caCertificateConfigMap       | (optional) The name of a ConfigMap containing CA Certificate Authority Chains under keys ending in ".tls"  for self-signed TLS Registry Certificates (ignored when registry.tls.caCertificate is set)                   |
| registry.acr_name                         | (optional) Name of ACR for the Falcon Admission push. Only applicable to Azure cloud. (`registry.type="acr"`)                                                                                                           |
| resourcequota.pods                        | (optional) Configure the maximum number of pods that can be created in the falcon-kac namespace                                                                                                                         |
| admissionConfig.serviceAccount.annotations| (optional) Configure annotations for the falcon-kac service account (e.g. for IAM role association)                                                                                                                     |
| admissionConfig.servicePort               | (optional) Configure the port the Falcon Admission Controller Service listens on                                                                                                                                        |
| admissionConfig.containerPort             | (optional) Configure the port the Falcon Admission Controller container listens on                                                                                                                                      |
| admissionConfig.tls.validity              | (optional) Configure the validity of the TLS certificate used by the Falcon Admission Controller                                                                                                                        |
| admissionConfig.failurePolicy             | (optional) Configure the failure policy of the Falcon Admission Controller                                                                                                                                              |
| admissionConfig.disabledNamespaces.namespaces                | (optional) Additional namespaces the validating webhook should ignore. Always ignored: the install namespace, `kube-system`, `kube-public`, `falcon-system`, `falcon-kubernetes-protection`, OpenShift namespaces, and namespaces running Falcon pods                                                                                         |
| admissionConfig.deployWatcher             | (optional) Determines if the falcon-watcher container is added to the Falcon Admission Controller Pod                                                                                                                   |
| admissionConfig.watcherEnabled            | (optional) Determines if Kubernetes resources are watched for cluster visibility. Cannot be enabled when `admissionConfig.deployWatcher` is `false`.   |
| admissionConfig.snapshotsEnabled          | (optional) Determines if snapshots of Kubernetes resources are periodically taken for cluster visibility. Cannot be enabled when `admissionConfig.deployWatcher` is `false`.                                              |
| admissionConfig.snapshotsInterval         | (optional) Time interval between two snapshots of Kubernetes resources in the cluster                                                                                                                                   |
| admissionConfig.configMapWatcherEnabled   | (optional) Determines if the watcher for ConfigMap events is enabled. The watcher redacts sensitive information using regex pattern matching for known sensitive patterns before sending events to the CrowdStrike cloud. Cannot be enabled when `admissionConfig.deployWatcher` is `false`. |
| admissionConfig.replicas                  | (optional) Currently ignored and internally set to 1                                                                                                                                                                    |
| admissionConfig.admissionControlEnabled   | (optional) Enable the Admission Controller. Available for KAC versions >= 7.26.                                                                                                                                         |
| admissionConfig.resourcesClientNoWebhook  | (optional) Configure the default resources for the client container only when the admission webhoook is disabled. This will override any values set in admissionConfig.resourcesClient                                  |
| admissionConfig.imagePullPolicy           | (optional) Configure the image pull policy of the Falcon Admission Controller                                                                                                                                           |
| admissionConfig.imagePullSecrets          | (optional) Configure the image pull secrets of the Falcon Admission Controller                                                                                                                                          |
| admissionConfig.resourcesClient           | (optional) Configure the resources client of the Falcon Admission Controller                                                                                                                                            |
| admissionConfig.resourcesWatcher          | (optional) Configure the resources watcher of the Falcon Admission Controller                                                                                                                                           |
| admissionConfig.resources                 | (optional) Configure the resources of the Falcon Admission Controller                                                                                                                                                   |
| admissionConfig.updateStrategy            | (optional) Configure the deployment update strategy of the Falcon Admission Controller                                                                                                                                  |
| admissionConfig.nodeAffinity              | (optional) See https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/ for examples on configuring nodeAffinity. AMD64 and ARM64 architectures are supported by default.     |
| admissionConfig.tolerations               | (optional) Specify tolerations for scheduling the Falcon Admission Controller pods. See https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/ for examples on configuring tolerations. Note: Tolerations can be added or updated through the operator, but removing tolerations from the spec requires manual deletion from the deployment to distinguish user-defined tolerations from those automatically added by Kubernetes. |
| admissionConfig.falconImageAnalyzerNamespace  | (optional) This variable can be used to pass your Falcon Image Analyzer namespace to KAC. This is only required if your IAR namespace is not `falcon-image-analyzer`. |

> [!IMPORTANT] Always install the Falcon KAC to its own unique namespace. We recommend the namespace `falcon-kac`. If you choose a different one, make sure it's used exclusively for Falcon KAC. Not only is this a Kubernetes best practice, it's also a security best practice. The admission controller does not monitor its own namespace.

> [!NOTE]
> `admissionConfig.resourcesClient`, `admissionConfig.resourcesWatcher`, and `admissionConfig.resource` should all be updated appropriately based on the Kubernetes API usage within your cluster.

#### Watcher Dependency

The `falcon-watcher` container is the infrastructure that performs cluster visibility work — resource snapshots and
ConfigMap event watching. `admissionConfig.deployWatcher` is the prerequisite gate: when it is `false`, the container
is not deployed and `watcherEnabled`, `snapshotsEnabled`, and `configMapWatcherEnabled` cannot be enabled regardless
of their individual values.

When `deployWatcher` is `true` (the default), the `watcherEnabled` and `snapshotsEnabled` flags operate independently.
However, `configMapWatcherEnabled` cannot be enabled if both `watcherEnabled` and `snapshotsEnabled` are disabled.

| Setting                                   | Controls                                                         |
|:------------------------------------------|:-----------------------------------------------------------------|
| `admissionConfig.watcherEnabled`          | Whether the watcher actively monitors Kubernetes resource events |
| `admissionConfig.snapshotsEnabled`        | Whether the watcher periodically takes cluster snapshots         |
| `admissionConfig.configMapWatcherEnabled` | Whether the watcher monitors ConfigMap events                    |

#### Falcon Sensor Settings
| Spec                      | Description                                                                                                                                                                                        |
|:--------------------------|:---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falcon.cid                | (optional) CrowdStrike Falcon CID override;<br> [Falcon API credentials](#falcon-api-settings) or [Falcon Secret with credentials](#falcon-secret-settings) are required if this field is not set;<br> Required for us-gov-2 |
| falcon.apd                | (optional) Configure Falcon Sensor to leverage a proxy host                                                                                                                                        |
| falcon.aph                | (optional) Configure the host Falcon Sensor should leverage for proxying                                                                                                                           |
| falcon.app                | (optional) Configure the port Falcon Sensor should leverage for proxying                                                                                                                           |
| falcon.billing            | (optional) Configure Pay-as-You-Go (metered) billing rather than default billing                                                                                                                   |
| falcon.provisioning_token | (optional) Configure a Provisioning Token for CIDs with restricted AID provisioning enabled. Will be deprecated in an upcoming release; use [`falconSecret`](#falcon-secret-settings). |
| falcon.tags               | (optional) Configure Falcon Sensor Grouping Tags; comma-delimited                                                                                                                                  |
| falcon.trace              | (optional) Configure Falcon Sensor Trace Logging Level (none, err, warn, info, debug)                                                                                                              |

> [!IMPORTANT]
> All arguments are optional, but successful deployment requires either **Falcon API credentials (client ID and client secret, provided with `falconSecret`) or the Falcon cid and image**. When deploying using the CrowdStrike Falcon API, the container image and CID will be fetched from CrowdStrike Falcon API. While in the latter case, the CID and image location is explicitly specified by the user.

#### Falcon Secret Settings
| Spec                    | Description                                                                                    |
|:------------------------|:-----------------------------------------------------------------------------------------------|
| falconSecret.enabled    | Enable reading sensitive Falcon API and Falcon sensor values from k8s secret; Default: `false` |
| falconSecret.namespace  | Required if `enabled: true`; the namespace of the k8s secret. It must be the `installNamespace` of the FalconAdmission (`falcon-kac` by default), because pods can only read secrets in their own namespace. Otherwise the resource reports a `FalconSecretNamespace` condition and nothing is deployed. |
| falconSecret.secretName | Required if `enabled: true`; name of k8s secret with sensitive Falcon API and sensor values    |

Falcon secret settings are used to read the following sensitive Falcon API and sensor values from an existing k8s secret on your cluster.

> [!IMPORTANT]
> When Falcon Secret is enabled, ALL spec parameters in the list of [secret keys](#secret-keys) will be overwritten.
> If a key/value does not exist in your k8s secret, the value will be overwritten as an empty string.

The pods read the secret you create directly, so the operator does not copy its values into a ConfigMap or into a secret of its own. Every container reads `falcon-provisioning-token` from it as `FALCONCTL_OPT_PROVISIONING_TOKEN`; the client ID, client secret, and CID are read by the operator only, for its own Falcon API calls. The operator records the secret's `resourceVersion` on the pod template: when you update the secret, for example to rotate the provisioning token, the pods restart on their own and pick up the new value. Editing the secret before the resource exists, or creating it afterwards, is also picked up.

If the secret is missing, is in another namespace, or lacks a required key, the resource reports the reason in its `Failed` condition (`FalconSecretNotFound`, `FalconSecretNamespace`, or `FalconSecretInvalid`), names the secret and key but never a value, and nothing is deployed or restarted until you fix it.

##### Secret Keys
| Secret Key                | Description                                                                                   |
|:--------------------------|:----------------------------------------------------------------------------------------------|
| falcon-client-id          | Replaces [`falcon_api.client_id`](#falcon-api-settings)                                       |
| falcon-client-secret      | Replaces [`falcon_api.client_secret`](#falcon-api-settings)                                   |
| falcon-cid                | Replaces [`falcon_api.cid`](#falcon-api-settings) and [`falcon.cid`](#falcon-sensor-settings) |
| falcon-provisioning-token | Replaces [`falcon.provisioning_token`](#falcon-sensor-settings)                               |

Example of creating the k8s secret with the Falcon values, in the namespace the FalconAdmission is installed in:
```bash
kubectl create secret generic falcon-secret -n falcon-kac \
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

Falcon Admission Image is distributed by CrowdStrike through CrowdStrike Falcon registry. Operator supports two modes of deployment:

#### (Option 1) Use CrowdStrike registry directly

Does not require any advanced setup. Users are advised to use the following except in their FalconAdmission custom resource definition.

```yaml
registry:
  type: crowdstrike
```

Falcon Admission product will then be installed directly from CrowdStrike registry. Any new deployment to the cluster may contact CrowdStrike registry for the image download.

#### (Option 2) Let operator mirror Falcon Admission Controller image to your local registry

Requires advanced setup to grant the operator push access to your local registry. The operator will then mirror the Falcon Admission image from CrowdStrike registry to your local registry of choice.
Supported registries are: acr, ecr, gcr, and openshift. Each registry type requires advanced setup enable image push.

Consult specific deployment guides to learn about the steps needed for image mirroring.

 - [Deployment Guide for AKS/ACR](../../deployment/azure/README.md)
 - [Deployment Guide for EKS/ECR](../../deployment/eks/README.md)
 - [Deployment Guide for EKS Fargate](../../deployment/eks-fargate/README.md)
 - [Deployment Guide for GKE/GCR](../../deployment/gke/README.md)
 - [Deployment Guide for OpenShift](../../deployment/openshift/README.md)

#### (Option 3) Use a custom Image URI

Image must be available at the specified URI; setting the image attribute will cause registry settings to be ignored. No image mirroring will be leveraged.

Example:
```yaml
image: myprivateregistry.internal.lan/falcon-admission/falcon-sensor:6.47.0-3003.container.x86_64.Release.US-1
```

#### Image selection order

The operator chooses the FalconAdmission image in the following order:

1. **`image`**: if set, this image is always used.
2. **CrowdStrike API lookup**: if Falcon API credentials are configured, the operator uses the CrowdStrike API to find the image for `version` (or the latest image if no version is set).
3. **Operator bundled image**: if no Falcon API credentials are configured, the operator uses the image referenced by the `RELATED_IMAGE_ADMISSION_CONTROLLER` environment variable. Only the OpenShift certified operator installed through OLM sets this variable.
4. If none of the above apply, the operator reports an error and does not deploy FalconAdmission.

Falcon API credentials are considered configured when both `falcon_api.client_id` and `falcon_api.client_secret` are set, or when `falconSecret.enabled` is `true`. Setting only one of `client_id` or `client_secret` does not count as configured.

> [!NOTE]
> When Falcon API credentials are configured, the operator bundled image is never used, even if the CrowdStrike API lookup fails. In disconnected or `oc mirror` environments where the operator cannot pull the image returned by the CrowdStrike API, set `image` to your mirrored image.

### Install Steps
To install Falcon Admission Controller, run the following command to install the FalconAdmission CR:
```sh
kubectl create -f https://raw.githubusercontent.com/crowdstrike/falcon-operator/main/config/samples/falcon_v1alpha1_falconadmission.yaml --edit=true
```

### Uninstall Steps
To uninstall Falcon Admission Controller simply remove the FalconAdmission resource. The operator will uninstall the Falcon Admission Controller from the cluster.

```sh
kubectl delete falconadmission --all
```

### Sensor upgrades

To upgrade the sensor version, simply add and/or update the `version` field in the FalconAdmission resource and apply the change. Alternatively if the `image` field was used instead of using the Falcon API credentials, add and/or update the `image` field in the FalconAdmission resource and apply the change. The operator will detect the change and perform the upgrade.

### Troubleshooting

- Falcon Operator modifies the FalconAdmission CR based on what is happening in the cluster. You can get list the CR, Operator Version, and Sensor version by running the following:

  ```sh
  $ kubectl get falconadmission
  NAME                    OPERATOR VERSION   FALCON SENSOR
  falcon-admission        0.8.0              6.51.0-3401.container.x86_64.Release.US-1
  ```

  This is helpful information to use as a starting point for troubleshooting.
  You can get more insight by viewing the FalconAdmission CRD in full detail by running the following command:

  ```sh
  kubectl get falconadmission -o yaml
  ```

- To review the logs of Falcon Operator:
  ```sh
  kubectl -n falcon-operator logs -f deploy/falcon-operator-controller-manager -c manager
  ```

- To review the logs of Falcon Admission controller service:
  ```sh
  kubectl logs -n falcon-kac -l "crowdstrike.com/provider=crowdstrike"
  ```

- To review the currently deployed version of the operator:
  ```sh
  kubectl get falconadmission -A -o=jsonpath='{.items[].status.version}'
  ```


### Additional Documentation
End-to-end guide(s) to install Falcon-operator together with FalconAdmission resource.
 - [Deployment Guide for AKS/ACR](../../deployment/azure/README.md)
 - [Deployment Guide for EKS/ECR](../../deployment/eks/README.md)
 - [Deployment Guide for EKS Fargate](../../deployment/eks-fargate/README.md)
 - [Deployment Guide for GKE/GCR](../../deployment/gke/README.md)
 - [Deployment Guide for OpenShift](../../deployment/openshift/README.md)



