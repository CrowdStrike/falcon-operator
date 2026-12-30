# Falcon Image Analyzer

> [!IMPORTANT]
> **Announcement:** In January 2027, the Falcon sensor for Linux (DaemonSet), Kubernetes Admission Controller (KAC), and Image Assessment at Runtime (IAR) will be consolidated into Falcon Cluster Guard. Read the [Falcon Cluster Guard Announcement](../../../FALCON_CLUSTER_GUARD.md) to prepare your environment.


## About FalconImageAnalyzer Custom Resource (CR)
Falcon Operator introduces the FalconImageAnalyzer Custom Resource (CR) to the cluster. The resource is meant to install, configure, and uninstall the Falcon Image Analyzer on the cluster.

### FalconImageAnalyzer CR Configuration using CrowdStrike API Keys
To start the FalconImageAnalyzer installation using CrowdStrike API Keys to allow the operator to determine your Falcon Customer ID (CID) as well as pull down the CrowdStrike Falcon Image Analyzer image, please create the following FalconImageAnalyzer resource to your cluster.

> [!IMPORTANT]
> You will need to provide CrowdStrike API Keys and CrowdStrike cloud region for the installation. It is recommended to establish new API credentials for the installation at https://falcon.crowdstrike.com/support/api-clients-and-keys, required permissions are:
> * Falcon Container CLI: **Write**
> * Falcon Container Image: **Read/Write**
> * Falcon Images Download: **Read**

Create the Falcon secret in the namespace the FalconImageAnalyzer is installed in (`falcon-iar` by default) before you apply it. See [Falcon Secret Settings](#falcon-secret-settings) for all supported keys:

```bash
kubectl create namespace falcon-iar
kubectl create secret generic falcon-secret -n falcon-iar \
--from-literal=falcon-client-id=$FALCON_CLIENT_ID \
--from-literal=falcon-client-secret=$FALCON_CLIENT_SECRET
```

Example:

```yaml
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconImageAnalyzer
metadata:
  name: falcon-image-analyzer
spec:
  falconSecret:
    enabled: true
    namespace: PLEASE_FILL_IN
    secretName: PLEASE_FILL_IN
  falcon_api:
    cloud_region: us-1
  registry:
    type: crowdstrike
```

> [!NOTE]
> Setting `falcon_api.client_id` and `falcon_api.client_secret` directly in the resource will be deprecated in an upcoming release. Use [`falconSecret`](#falcon-secret-settings) instead.

### Version Support Matrix

| Operator Version | Sensor Version       | Notes                                                                                |
|------------------|----------------------|--------------------------------------------------------------------------------------|
| v1.15.0          | >= 1.0.26            | Added IAR `log.verbosity` and deprecated `debug` option. Use `log.verbosity: debug`. |
| v1.14.0          | >= 1.0.24            | —                                                                                    |
| v1.13.0          | >= 1.0.24            | —                                                                                    |
| v1.12.1          | >= 1.0.24            | Added unified image support for IAR.                                                 |
| v1.11.0          | >= 1.0.21, <= 1.0.23 | —                                                                                    |
| v1.10.0          | >= 1.0.21, <= 1.0.23 | —                                                                                    |
| v1.9.0           | >= 1.0.21, <= 1.0.23 | Added Image Analyzer Agent service to allow Falcon KAC to request image scan data.   |

### FalconImageAnalyzer Reference Manual

#### Falcon API Settings
| Spec                     | Description                                                                                                                                                                                                                          |
|:-------------------------|:-------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| falcon_api.client_id     | (optional) CrowdStrike API Client ID. Will be deprecated in an upcoming release; use [`falconSecret`](#falcon-secret-settings). |
| falcon_api.client_secret | (optional) CrowdStrike API Client Secret. Will be deprecated in an upcoming release; use [`falconSecret`](#falcon-secret-settings). |
| falcon_api.cloud_region  | (optional) CrowdStrike cloud region (allowed values: autodiscover, us-1, us-2, us-3, eu-1, us-gov-1, us-gov-2);<br> Falcon API credentials or [Falcon Secret with credentials](#falcon-secret-settings) are required if `cloud_region: autodiscover`;<br> `autodiscover` cannot be used for us-gov-1 or us-gov-2 |
| falcon_api.cid           | (optional) CrowdStrike Falcon CID API override; Required for us-gov-2                                                                                                                                                                                       |

#### Falcon Image Analyzer Configuration Settings
| Spec                                      | Description                                                                                                                                                                                                             |
| :----------------------------------       | :----------------------------------------------------------------------------------------------------------------------------------------                                                                               |
| installNamespace                          | (optional) Override the default namespace of falcon-iar                                                                                                                                                                 |
| image                                     | (optional) Leverage a Falcon Image Analyzer Sensor image that is not managed by the operator; typically used with custom repositories; overrides all registry settings; might require imageAnalyzerConfig.imagePullSecrets to be set |
| version                                   | (optional) Enforce particular Falcon Image Analyzer version to be installed (example: "6.31", "6.31.0", "6.31.0-1409")                                                                                            |
| nodeAffinity                              | See https://kubernetes.io/docs/concepts/scheduling-eviction/assign-pod-node/ for examples on configuring nodeAffinity. AMD64 and ARM64 architectures are supported by default. |
| tolerations                               | (optional) Specify tolerations for scheduling the Falcon Image Analyzer pods. See https://kubernetes.io/docs/concepts/scheduling-eviction/taint-and-toleration/ for examples on configuring tolerations. Note: Tolerations can be added or updated through the operator, but removing tolerations from the spec requires manual deletion from the deployment to distinguish user-defined tolerations from those automatically added by Kubernetes. |
| registry.type                             | Registry to mirror Falcon Image Analyzer (allowed values: acr, ecr, crowdstrike, gcr, openshift)                                                                                                                  |
| registry.tls.insecure_skip_verify         | (optional) Skip TLS check when pushing Falcon Image Analyzer to target registry (only for demoing purposes on self-signed openshift clusters)                                                                           |
| registry.tls.caCertificate                | (optional) A string containing an optionally base64-encoded Certificate Authority Chain for self-signed TLS Registry Certificates                                                                                       |
| registry.tls.caCertificateConfigMap       | (optional) The name of a ConfigMap containing CA Certificate Authority Chains under keys ending in ".tls"  for self-signed TLS Registry Certificates (ignored when registry.tls.caCertificate is set)                   |
| registry.acr_name                         | (optional) Name of ACR for the Falcon Falcon Image Analyzer push. Only applicable to Azure cloud. (`registry.type="acr"`)                                                                                               |
| imageAnalyzerConfig.serviceAccount.annotations | (optional) Configure annotations for the falcon-iar service account (e.g. for IAM role association). Note: Annotations can be added or updated through the operator, but removing existing annotations requires manual intervention |
| imageAnalyzerConfig.azureConfigPath       | (optional) Azure  config file path                                                                                                                                        |
| imageAnalyzerConfig.sizeLimit             | (optional) Configure the size limit of the temp storage space for scanning. By Default, this is set to `20Gi`.                                                                                                          |
| imageAnalyzerConfig.mountPath             | (optional) Configure the location of the temp storage space for scanning. By Default, this is set to `/tmp`.                                                                                                            |
| imageAnalyzerConfig.clusterName           | (required) K8s cluster name                                                                                                                                            |
| imageAnalyzerConfig.debug                 | (optional) **Deprecated** as of IAR 1.0.26. Use `imageAnalyzerConfig.logVerbosity` instead. Set to `true` for debug level log      |
| imageAnalyzerConfig.logVerbosity          | (optional) Set the log verbosity level. Allowed values: `info`, `debug`, `warn`, `error`. Note: `imageAnalyzerConfig.debug` is deprecated as of IAR 1.0.26. Default: `info` |
| imageAnalyzerConfig.priorityClass.name        | (optional) Set to avoid pod evictions due to resource limits.                                                                                                                                           |
| imageAnalyzerConfig.exclusions.registries     | (optional) Set the value as a list of registries to be excluded. All images in that registry(s) will be excluded                                                                                                    |
| imageAnalyzerConfig.exclusions.namespaces     | (optional) Set the value as a list of namespaces to be excluded. All pods in that namespace(s) will be excluded                                                                                                     |
| imageAnalyzerConfig.exclusions.imageNames     | (optional) Set the value as a list of fully qualified image names to be excluded.                                                                                                    |
| imageAnalyzerConfig.imagePullPolicy           | (optional) Configure the image pull policy of the Falcon Image Analyzer                                                                                                                                           |
| imageAnalyzerConfig.imagePullSecrets          | (optional) Configure the image pull secrets of the Falcon Image Analyzer                                                                                                                                          |
| imageAnalyzerConfig.registryConfig.credentials | (optional) Use this to provide registry secrets in the form of a list of maps. e.g.<pre>- namespace: ns1<br>&nbsp;&nbsp;secretName: mysecretname</pre>To scan OpenShift control plane components, specify the cluster's pull secret: <pre>- namespace: openshift-config<br>&nbsp;&nbsp;secretName: pull-secret</pre>  |
| imageAnalyzerConfig.registryConfig.autoDiscoverCredentials | (optional) Enable auto-discovery of registry credentials from secrets in the cluster; Default: `true`                                                                                           |
| imageAnalyzerConfig.iarAgentService.port | (optional) HTTPS Port for the IAR Agent Service; Default: `8001`                                                                                                                                       |
| imageAnalyzerConfig.iarAgentService.certExpiration | (optional) Certificate validity duration in days; Default: `3650`                                                                                                                            |
| imageAnalyzerConfig.iarAgentService.domainName | (optional) Custom DNS domain for services when .svc requires a domain (e.g., if service.my-namespace.svc doesn't resolve and cluster uses service.my-namespace.svc.testing.io, add testing.io) |
| imageAnalyzerConfig.kac.namespace | (optional) Namespace where Falcon Admission Controller (KAC) is installed for inter-communication between IAR and KAC; Default: `falcon-kac`                                                   |
| imageAnalyzerConfig.resources                 | (optional) Configure the resources of the Falcon Image Analyzer                                                                                                                                                  |
| imageAnalyzerConfig.updateStrategy            | (optional) Configure the deployment update strategy of the Falcon Image Analyzer                                                                                                                                  |

#### Falcon Secret Settings
| Spec                    | Description                                                                                    |
|:------------------------|:-----------------------------------------------------------------------------------------------|
| falconSecret.enabled    | Enable reading sensitive Falcon API and Falcon sensor values from k8s secret; Default: `false` |
| falconSecret.namespace  | Required if `enabled: true`; the namespace of the k8s secret. It must be the `installNamespace` of the FalconImageAnalyzer (`falcon-iar` by default), because pods can only read secrets in their own namespace. Otherwise the resource reports a `FalconSecretNamespace` condition and nothing is deployed. |
| falconSecret.secretName | Required if `enabled: true`; name of k8s secret with sensitive Falcon API and sensor values    |

Falcon secret settings are used to read the following sensitive Falcon API and sensor values from an existing k8s secret on your cluster.

> [!IMPORTANT]
> When Falcon Secret is enabled, ALL spec parameters in the list of [secret keys](#secret-keys) will be overwritten.
> If a key/value does not exist in your k8s secret, the value will be overwritten as an empty string.

The pods read the secret you create directly, so the operator does not copy its values into a ConfigMap or into a secret of its own. The Image Analyzer reads `falcon-client-id` and `falcon-client-secret` from it, both required, as `AGENT_CLIENT_ID` and `AGENT_CLIENT_SECRET`; the CID is read by the operator only. The operator records the secret's `resourceVersion` on the pod template: when you update the secret, for example to rotate the client secret, the pods restart on their own and pick up the new value. Editing the secret before the resource exists, or creating it afterwards, is also picked up.

If the secret is missing, is in another namespace, or lacks a required key, the resource reports the reason in its `Failed` condition (`FalconSecretNotFound`, `FalconSecretNamespace`, or `FalconSecretInvalid`), names the secret and key but never a value, and nothing is deployed or restarted until you fix it.

##### Secret Keys
| Secret Key                | Description                                                 |
|:--------------------------|:------------------------------------------------------------|
| falcon-client-id          | Replaces [`falcon_api.client_id`](#falcon-api-settings)     |
| falcon-client-secret      | Replaces [`falcon_api.client_secret`](#falcon-api-settings) |
| falcon-cid                | Replaces [`falcon_api.cid`](#falcon-api-settings)           |

Example of creating the k8s secret with the Falcon values, in the namespace the FalconImageAnalyzer is installed in:
```bash
kubectl create secret generic falcon-secret -n falcon-iar \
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

The Falcon Image Analyzer Image is distributed by CrowdStrike through CrowdStrike Falcon registry. Operator supports two modes of deployment:

#### (Option 1) Use CrowdStrike registry directly

Does not require any advanced setup. Users are advised to use the following except in their FalconImageAnalyzer custom resource definition.

```yaml
registry:
  type: crowdstrike
```

The Falcon Image Analyzer product will then be installed directly from CrowdStrike registry. Any new deployment to the cluster may contact CrowdStrike registry for the image download.

#### (Option 2) Let operator mirror Falcon Image Analyzer image to your local registry

Requires advanced setup to grant the operator push access to your local registry. The operator will then mirror the Falcon Image Analyzer image from CrowdStrike registry to your local registry of choice.
Supported registries are: acr, ecr, gcr, and openshift. Each registry type requires advanced setup enable image push.

#### (Option 3) Use a custom Image URI

Image must be available at the specified URI; setting the image attribute will cause registry settings to be ignored. No image mirroring will be leveraged.

Example:
```yaml
image: myprivateregistry.internal.lan/falcon-image-analyzer/falcon-imageanalyzer:1.0.9
```

#### Image selection order

The operator chooses the FalconImageAnalyzer image in the following order:

1. **`image`**: if set, this image is always used.
2. **CrowdStrike API lookup**: if Falcon API credentials are configured, the operator uses the CrowdStrike API to find the image for `version` (or the latest image if no version is set).
3. **Operator bundled image**: if no Falcon API credentials are configured, the operator uses the image referenced by the `RELATED_IMAGE_IMAGE_ANALYZER` environment variable. Only the OpenShift certified operator installed through OLM sets this variable.
4. If none of the above apply, the operator reports an error and does not deploy FalconImageAnalyzer.

Falcon API credentials are considered configured when both `falcon_api.client_id` and `falcon_api.client_secret` are set, or when `falconSecret.enabled` is `true`. Setting only one of `client_id` or `client_secret` does not count as configured.

> [!NOTE]
> When Falcon API credentials are configured, the operator bundled image is never used, even if the CrowdStrike API lookup fails. In disconnected or `oc mirror` environments where the operator cannot pull the image returned by the CrowdStrike API, set `image` to your mirrored image.

> [!IMPORTANT]
> Falcon Image Analyzer always requires Falcon API credentials, so the operator bundled image is never used for FalconImageAnalyzer. In disconnected or `oc mirror` environments, you must set `image` to the Falcon Image Analyzer image in your mirror registry.

### Install Steps
To install Falcon Image Analyzer, run the following command to install the FalconImageAnalyzer CR:
```sh
kubectl create -f https://raw.githubusercontent.com/crowdstrike/falcon-operator/main/config/samples/falcon_v1alpha1_falconimageanalyzer.yaml --edit=true
```

### Uninstall Steps
To uninstall Falcon Image Analyzer simply remove the FalconImageAnalyzer resource. The operator will uninstall the Falcon Image Analyzer from the cluster.

```sh
kubectl delete falconimageanalyzer --all
```

### Sensor upgrades

To upgrade the sensor version, simply add and/or update the `version` field in the FalconImageAnalyzer resource and apply the change. Alternatively if the `image` field was used instead of using the Falcon API credentials, add and/or update the `image` field in the FalconImageAnalyzer resource and apply the change. The operator will detect the change and perform the upgrade.

### Troubleshooting

- Falcon Operator modifies the FalconImageAnalyzer CR based on what is happening in the cluster. You can get list the CR, Operator Version, and Sensor version by running the following:

  ```sh
  $ kubectl get falconimageanalyzer
  NAME                    OPERATOR VERSION   FALCON SENSOR
  falcon-image-analyzer   0.8.0              1.0.9
  ```

  This is helpful information to use as a starting point for troubleshooting.
  You can get more insight by viewing the FalconImageAnalyzer CRD in full detail by running the following command:

  ```sh
  kubectl get falconimageanalyzer -o yaml
  ```

- To review the logs of Falcon Operator:
  ```sh
  kubectl -n falcon-operator logs -f deploy/falcon-operator-controller-manager -c manager
  ```

- To review the logs of Falcon Image Analyzer service:
  ```sh
  kubectl logs -n falcon-iar -l "crowdstrike.com/provider=crowdstrike"
  ```

- To review the currently deployed version of the operator:
  ```sh
  kubectl get falconimageanalyzer -A -o=jsonpath='{.items[].status.version}'
  ```


### Additional Documentation
End-to-end guide(s) to install Falcon-operator together with FalconImageAnalyzer resource.
 - [Deployment Guide for AKS/ACR](../../deployment/azure/README.md)
 - [Deployment Guide for EKS/ECR](../../deployment/eks/README.md)
 - [Deployment Guide for EKS Fargate](../../deployment/eks-fargate/README.md)
 - [Deployment Guide for GKE/GCR](../../deployment/gke/README.md)
 - [Deployment Guide for OpenShift](../../deployment/openshift/README.md)
