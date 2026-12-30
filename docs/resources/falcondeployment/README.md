# FalconDeployment CRD

> [!IMPORTANT]
> **Announcement:** In January 2027, the Falcon sensor for Linux (DaemonSet), Kubernetes Admission Controller (KAC), and Image Assessment at Runtime (IAR) will be consolidated into Falcon Cluster Guard. Read the [Falcon Cluster Guard Announcement](../../../FALCON_CLUSTER_GUARD.md) to prepare your environment.


## Overview

The Falcon Operator introduces a Kubernetes custom resource definition (CRD) named FalconDeployment, which is used to deploy and manage other Falcon-specific custom resources. By using the single `FalconDeployment` manifest, you can control the deployment and configuration of multiple components across your Kubernetes environment.

Use `FalconDeployment` to deploy these Falcon components:

| Component | Resource Name | Status |
| :---- | :---- | :---- |
| Falcon Cluster Guard (Cluster Guard Controller + Node Sensor + Image Analyzer) | `FalconClusterGuard` | **Recommended** |
| Falcon Container sensor for Linux | `FalconContainer` | Active |
| Falcon Image Assessment at Runtime agent | `FalconImageAnalyzer` | Active |
| Falcon Sensor for Linux | `FalconNodeSensor` | Active |
| Falcon Kubernetes Admission Controller | `FalconAdmission` | Active |

> [!IMPORTANT]
> New deployments should use `deployClusterGuard: true` and set `deployNodeSensor`, `deployAdmissionController`, and `deployImageAnalyzer` to `false`. `FalconNodeSensor` and `FalconAdmission` remain supported, and existing FalconDeployment manifests can be migrated using the [migration script](#migrate-to-falconclusterguard).

### Version Support Matrix

The following table shows the minimum supported sensor version for each component per Operator release. For the full per-component matrix, see the individual resource documentation linked below.

| Operator Version | Node Sensor | Container Sensor | KAC (Admission) | IAR (Image Analyzer) | Notes |
|------------------|-------------|------------------|-----------------|----------------------|-------|
| v1.15.0          | >= 7.40     | >= 7.37          | >= 7.33         | >= 1.0.26            | Added IAR log.verbosity. |
| v1.14.0          | >= 7.40     | >= 7.37          | >= 7.33         | >= 1.0.24            | Deprecated node backend option. Added new CrowdStrike config volume.<br/>KAC 7.40+ requires additional resources and increased startup time. |
| v1.13.0          | >= 7.35     | >= 7.37          | >= 7.33         | >= 1.0.24            | Added AI-DR support for container sensor (requires >= 7.37). |
| v1.12.1          | >= 7.35     | >= 7.33          | >= 7.33         | >= 1.0.24            | Added Falcon Data Protection for Cloud support for node sensor.<br/>Added unified image support for IAR. |
| v1.11.0          | >= 7.31     | >= 7.33          | >= 7.33         | >= 1.0.21, <= 1.0.23 | Added IAR image exclusion support. |
| v1.10.0          | >= 7.31     | >= 7.33          | >= 7.33         | >= 1.0.21, <= 1.0.23 | Added unified image path support for container and KAC sensors<br/>KAC added extended resource monitoring capabilities. |
| v1.9.0           | >= 7.31     | <= 7.32          | <= 7.32         | >= 1.0.21, <= 1.0.23 | Added unified image path support for node sensor<br/>KAC added `falconImageAnalyzerNamespace` param.<br/>IAR added Image Analyzer Agent service support. |

### Required permissions

The Falcon Operator retrieves the component images from the CrowdStrike registry. If you need to create a new API key, see [API clients and keys](https://falcon.crowdstrike.com/api-clients-and-keys). To access the registry, you must have a CrowdStrike API client and key with the necessary scopes for the components you want to deploy.

| Component | Required Permission Scopes |
| :---- | :---- |
| Falcon Image Assessment at Runtime agent | Falcon Container CLI: Write Falcon Container Image: Read/Write Falcon Images Download: Read |
| Falcon Sensor for Linux Falcon Container sensor for Linux Falcon Kubernetes Admission Controller | Falcon Images Download: Read Sensor Download: Read |
| Falcon Cluster Guard | Falcon Container CLI: Write Falcon Container Image: Read/Write Falcon Images Download: Read Sensor Download: Read |

**Note:** To use the [Advanced autoupdate setting](https://falcon.crowdstrike.com/documentation/page/fd8c8097/falcon-operator---general-deployment#i24900dc), your API key must include this permission scope: Sensor Update Policies: Read

## How the FalconDeployment CRD works

The FalconDeployment acts as a parent resource that manages the deployment and configuration of Falcon component Custom Resources (CRs). It uses a single manifest to simplify and streamline the deployment process across your Kubernetes environment.
![Falcon-Operator](../images/falcon-operator.png)

This streamlined process allows for easier management, updates, and scaling of your Falcon components within your Kubernetes clusters.

### Configure Falcon components in the single manifest

The FalconDeployment Spec contains fields that are shared by all child components, such as `falcon_api` for configuring Falcon API credentials, as well as fields that enable and optionally configure individual child component settings. For example, when `deployNodeSensor` is `true`, the Falcon Operator deploys the FalconNodeSensor resource using its default settings merged with the settings under falconNodeSensor. The value of falconNodeSensor matches the FalconNodeSensor Spec.

> [!NOTE]
> Setting `falcon_api.client_id`, `falcon_api.client_secret`, and `falcon.provisioning_token` (including in the `falconNodeSensor`, `falconAdmission`, `falconContainerSensor`, and `falconImageAnalyzer` sections) directly in the resource will be deprecated in an upcoming release. Use [`falconSecret`](#falcon-secret-settings) instead.

| CRD attributes | Description |
| :---- | :---- |
| falcon\_api.client\_id | CrowdStrike API Client ID. Will be deprecated in an upcoming release; use [`falconSecret`](#falcon-secret-settings). Not used by `deployClusterGuard`, which reads credentials only from `falconSecret` |
| falcon\_api.client\_secret | CrowdStrike API Client Secret. Will be deprecated in an upcoming release; use [`falconSecret`](#falcon-secret-settings). Not used by `deployClusterGuard`, which reads credentials only from `falconSecret` |
| falcon\_api.cloud\_region | CrowdStrike cloud region (allowed values: autodiscover, us-1, us-2, us-3, eu-1, us-gov-1, us-gov-2); `autodiscover` cannot be used for us-gov-1 or us-gov-2 |
| falcon\_api.cid | (Optional) CrowdStrike Falcon CID API override;<br> Required for us-gov-2 |
| registry.type | (Optional) Type of container registry to be used. Options: acr, ecr, gcr, crowdstrike, openshift. The `registry` settings are passed to the admission controller, image analyzer, and container sensor. FalconClusterGuard does not use them; set `falconClusterGuard.registry` instead. |
| registry.acr\_name | (Optional) (Azure only) Name of the Azure Container Registry for Falcon Container push |
| registry.tls.caCertificate | (Optional) CA Certificate bundle as a string or base64 encoded string |
| registry.tls.caCertificateConfigMap | (Optional) Name of ConfigMap containing CA Certificate bundle |
| registry.tls.insecure\_skip\_verify | (Optional) Boolean to allow pushing to docker registries over HTTPS with failed TLS verification |
| deployClusterGuard | (Optional) Boolean to deploy Falcon Cluster Guard (combines the Cluster Guard Controller, node sensor, and optional Image Analyzer). Default: False. Requires `falconSecret.enabled: true`: FalconClusterGuard only reads the Falcon API credentials and provisioning token from `falconSecret`, never from `falcon_api` or `falcon`. **Recommended over deployNodeSensor and deployAdmissionController.** |
| deployImageAnalyzer | (Optional) Boolean to deploy the Image Analyzer. Set to `false` with `deployClusterGuard`, and use `falconClusterGuard.imageAnalyzer.enabled` instead. Default: True |
| deployAdmissionController | (Optional) Boolean to deploy the Admission Controller. Set to `false` with `deployClusterGuard`. Default: True |
| deployNodeSensor | (Optional) Boolean to deploy Falcon Node Sensor. Set to `false` with `deployClusterGuard`. Default: True |
| deployContainerSensor | (Optional) Boolean to deploy Falcon Container. Do not deploy the container sensor alongside the Node Sensor. Default: False |
| falconClusterGuard | (Optional) Additional configurations that map to FalconClusterGuardSpec. See the [FalconClusterGuard reference](https://github.com/CrowdStrike/falcon-operator/tree/main/docs/resources/clusterguard/README.md) for details. |
| falconNodeSensor | (Optional) Additional configurations that map to FalconNodeSensorSpec. All values within the custom resource spec can be overridden here. |
| falconImageAnalyzer | (Optional) Additional configurations that map to FalconImageAnalyzerSpec. All values within the custom resource spec can be overridden here. |
| falconContainerSensor | (Optional) Additional configurations that map to FalconContainerSpec. All values within the custom resource spec can be overridden here. |
| falconAdmission | (Optional) Additional configurations that map to FalconAdmissionBaseConfig. All values within the custom resource spec can be overridden here. |

The additional configurations for each component are mapped to the Spec for each of the custom resource definitions (CRDs). For specific configuration info, see:

* [Falcon Cluster Guard Custom Resource](https://github.com/CrowdStrike/falcon-operator/tree/main/docs/resources/clusterguard/README.md) **(Recommended)**
* [Falcon Container sensor for Linux Custom Resource](https://github.com/CrowdStrike/falcon-operator/tree/main/docs/resources/container/README.md)
* [Falcon Image Assessment at Runtime Agent Custom Resource](https://github.com/CrowdStrike/falcon-operator/tree/main/docs/resources/imageanalyzer/README.md)
* [Falcon Sensor for Linux Custom Resource](https://github.com/CrowdStrike/falcon-operator/tree/main/docs/resources/node/README.md)
* [Falcon Kubernetes Admission Controller Custom Resource](https://github.com/CrowdStrike/falcon-operator/tree/main/docs/resources/admission/README.md)

Each component chooses its image in the order described in the "Image selection order" section of its custom resource documentation. In disconnected or `oc mirror` environments, set the `image` in the CR spec to your mirrored sensor image. Falcon Image Analyzer is unique because it always requires Falcon API credentials and never uses the operator bundled image.

#### Falcon Secret Settings
| Spec                    | Description                                                                                    |
|:------------------------|:-----------------------------------------------------------------------------------------------|
| falconSecret.enabled    | Enable reading sensitive Falcon API and Falcon sensor values from k8s secret; Default: `false` |
| falconSecret.namespace  | Required if `enabled: true`; k8s namespace with relevant k8s secret. Pods can only read secrets in their own namespace, so each deployed component needs a secret with this name in its own install namespace; see [Where the secret lives](#where-the-secret-lives) |
| falconSecret.secretName | Required if `enabled: true`; name of k8s secret with sensitive Falcon API and sensor values    |

Falcon secret settings are used to read the following sensitive Falcon API and sensor values from an existing k8s secret on your cluster.

> [!IMPORTANT]
> `deployClusterGuard: true` requires `falconSecret.enabled: true`, and the API server rejects the FalconDeployment otherwise. FalconClusterGuard has no fields for the client ID, client secret, or provisioning token, so the FalconDeployment passes it only the non-secret `falcon_api` settings (`cloud_region` and `cid`) and the `falconSecret`.

> [!IMPORTANT]
> When Falcon Secret is enabled, ALL spec parameters in the list of [secret keys](#secret-keys) will be overwritten.
> If a key/value does not exist in your k8s secret, the value will be overwritten as an empty string.

##### Secret Keys
| Secret Key                | Description                                |
|:--------------------------|:-------------------------------------------|
| falcon-client-id          | Replaces `falcon_api.client_id`            |
| falcon-client-secret      | Replaces `falcon_api.client_secret`        |
| falcon-cid                | Replaces `falcon_api.cid` and `falcon.cid` |
| falcon-provisioning-token | Replaces `falcon.provisioning_token`       |

Example of creating k8s secret with sensitive Falcon values:
```bash
kubectl create secret generic falcon-secret -n $COMPONENT_INSTALL_NAMESPACE \
--from-literal=falcon-client-id=$FALCON_CLIENT_ID \
--from-literal=falcon-client-secret=$FALCON_CLIENT_SECRET \
--from-literal=falcon-cid=$FALCON_CID \
--from-literal=falcon-provisioning-token=$FALCON_PROVISIONING_TOKEN
```

##### Where the secret lives
The FalconDeployment passes `falconSecret` unchanged to every resource it creates, and each of them reads the secret from its own install namespace, because pods can only read secrets in their own namespace. Create one secret of the same name in each install namespace of the components you deploy. The top-level `falconSecret.namespace` names the namespace for every component that installs there; a component installed elsewhere sets its own `falconSecret.namespace` in its section (for example `falconContainerSensor.falconSecret.namespace`), which replaces the top-level value for that component only:

| Component | Install namespace |
|:----------|:------------------|
| `deployClusterGuard` | `falconClusterGuard.installNamespace` (`falcon-system`) |
| `deployNodeSensor` | `falconNodeSensor.installNamespace` (`falcon-system`) |
| `deployAdmissionController` | `falconAdmission.installNamespace` (`falcon-kac`) |
| `deployImageAnalyzer` | `falconImageAnalyzer.installNamespace` (`falcon-iar`) |
| `deployContainerSensor` | `falconContainerSensor.installNamespace` (`falcon-system`) |

A component whose secret is missing, is in another namespace, or lacks a key it needs reports the reason in its own `Failed` condition (`FalconSecretNotFound`, `FalconSecretNamespace`, or `FalconSecretInvalid`) and is not deployed until you fix it. When you update a secret, for example to rotate the provisioning token, the components that read it restart on their own and pick up the new value.

### Example Configurations

Here are some examples of how to use the single manifest to deploy Falcon components:

#### Deploy multiple Falcon components with default configurations

This example shows the recommended configuration for `FalconDeployment`. It deploys `FalconClusterGuard` (which combines the Cluster Guard Controller, node sensor, and image analyzer into a single resource) and does not deploy the FalconContainer.

```
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconDeployment
metadata:
  name: falcon-deployment
spec:
  falconSecret:
    enabled: true
    namespace: PLEASE_FILL_IN
    secretName: PLEASE_FILL_IN
  falcon_api:
    cloud_region: PLEASE_FILL_IN
  deployClusterGuard: true
  deployNodeSensor: false
  deployAdmissionController: false
  deployImageAnalyzer: false
  falconClusterGuard:
    imageAnalyzer:
      enabled: true
```

**Important**: In most scenarios, you deploy either the FalconClusterGuard (which includes the node sensor) or the FalconContainer. However, in some mixed node clusters, for example, when your cluster has both EC2 and Fargate nodes, you can set `deployContainerSensor` to `true`. In this situation, you should deploy the `FalconContainer` to a custom namespace to avoid potential issues with 2 sensor workloads running in the same namespace.

#### Deploy multiple Falcon components with specific image tags

This example demonstrates deploying the `FalconNodeSensor` and `FalconImageAnalyzer` with custom configurations, while not deploying the `FalconAdmissionController` and `FalconContainerSensor`. It highlights how to specify custom images, pull policies, and other configuration options for the enabled components.

```
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconDeployment
metadata:
  name: falcon-deployment
spec:
  falconSecret:
    enabled: true
    namespace: PLEASE_FILL_IN
    secretName: PLEASE_FILL_IN
  falcon_api:
    cloud_region: PLEASE_FILL_IN
  deployAdmissionController: false
  deployNodeSensor: true
  nodeNamespace: falcon-node
  falconNodeSensor:
    node:
      image: registry.example.com/node-sensor:v1.2
      imagePullPolicy: IfNotPresent
    falcon:
      trace: warn
  deployImageAnalyzer: true
  falconImageAnalyzer:
    image: registry.example.com/image-analyzer:v2.0
    imageAnalyzerConfig:
      imagePullPolicy: Always
  deployContainerSensor: false

```

#### Deploy multiple Falcon components with custom registry configurations

This example demonstrates deploying the `FalconAdmissionController` and `FalconContainerSensor` with custom registry configurations, while not deploying the `FalconNodeSensor` and `FalconImageAnalyzer`. It highlights how to specify different registry types (ACR and ECR) for the overall deployment and individual components.

```
apiVersion: falcon.crowdstrike.com/v1alpha1
kind: FalconDeployment
metadata:
  name: falcon-deployment
spec:
  falconSecret:
    enabled: true
    namespace: PLEASE_FILL_IN
    secretName: PLEASE_FILL_IN
  falcon_api:
    cloud_region: PLEASE_FILL_IN
  registry:
    type: acr
    acr_name: my-acr
  deployAdmissionController: true
  deployNodeSensor: false
  deployImageAnalyzer: false
  deployContainerSensor: true
  falconContainerSensor:
    registry:
      type: ecr
      ecr_name: my-ecr
```

## Install the Falcon Operator

You install the Falcon Operator by deploying the operator resource to the cluster. These steps differ if your cluster is using Operator Lifecycle Manager (OLM).

Determine if your cluster is using OLM by running:

`kubectl get crd catalogsources.operators.coreos.com`

If your cluster has OLM, you'll see:

`NAME CREATED AT`
clusterserviceversions.operators.coreos.com `YYYY-MM-DDTHH:MM:SSZ`

If your cluster does not have OLM, you'll see:

`Error from server (NotFound): customresourcedefinitions.apiextensions.k8s.io "catalogsources.operators.coreos.com" not found`

If your cluster is not using OLM, install the Operator with `kubectl`:

`kubectl apply -f https://github.com/crowdstrike/falcon-operator/releases/latest/download/falcon-operator.yaml`

If your cluster is using OLM and your cluster is not Red Hat OpenShift, you can install the Operator with either: CrowdStrike Falcon Platform \- Operator on OperatorHub.io or Falcon Operator on ArtifactHUB

When the Falcon Operator is installed, [retrieve your sensor images](https://falcon.crowdstrike.com/documentation/page/eb6c645d/retrieve-the-falcon-sensor-image-for-your-deployment) and then [deploy the Falcon components](#deploy-falcon-components).

**Note**: ArtifactHUB provides an alternative method for OLM-style installations.

## Deploy Falcon components {#deploy-falcon-components}

This command creates and applies the FalconDeployment manifest file for the Falcon Operator, allowing you to edit it before applying, which enables you to deploy and manage CrowdStrike Falcon resources in your Kubernetes cluster.

To install Falcon Operator:

1. Create and open the FalconDeployment manifest file for editing. Make sure to replace `[version_number]` with the correct version tag.
   `kubectl create -f https://raw.githubusercontent.com/crowdstrike/falcon-operator/refs/tags/[version_number]/config/samples/falcon_v1alpha1_falcondeployment.yaml --edit=true`
2. Set the individual resources in the Spec section of the manifest to `true` or `false`. To see basic deployment examples, see [Falcon Operator Spec examples](?tab=t.0#heading=h.d6esf7ainssd).
3. Optional. Provide your custom configuration within the manifest file for each resource.
4. Save the new manifest configuration and exit the editor.
5. The Falcon Operator will automatically detect the changes and initiate the reconciliation process.
6. The Operator will work to bring the actual state of the cluster in line with the desired state specified in your configuration.

**Note:** When deploying the Kubernetes Admission Controller, the Falcon Operator can trigger multiple restarts for the Falcon Admission Controller Pods when deploying alongside other resources. Falcon KAC is designed to ignore namespaces managed by CrowdStrike, so, as new resources are added, such as falconContainer or falconNodeSensor, the KAC pod will redeploy to ignore the new namespaces.

> [!NOTE]
> DaemonSet deployments of sensor versions 7.33 and earlier of the Falcon sensor for Linux are blocked from updates and
> uninstallation if their sensor update policy has the **Uninstall and maintenance protection** setting enabled. Before
> upgrading or uninstalling these versions of the sensor, move the sensors to a new sensor update policy with this
> policy setting turned off. For more info, see [Sensor update and uninstallation for DaemonSet sensor versions 7.33
> and lower](https://falcon.crowdstrike.com/documentation/anchor/sc632f2e).

### Cloud platform-specific deployments

Some cloud platforms have additional configuration requirements. For details, see the appropriate deployment guide:

* AKS
* EKS
* Fargate
* Cloudformation
* GKE
* OpenShift

## Modify Falcon components

To add or remove individual resources without a complete uninstallation:

1. Open the current manifest configuration:
   `kubectl edit falcondeployments`
2. In the opened editor, modify the Spec field for the desired resources to `true` or `false`.
3. Set any other individual resources in the Spec as needed.
4. Provide any custom configuration required.
5. Save the new manifest configuration and exit the editor.

The Falcon Operator will automatically detect these changes and reconcile them, bringing the actual state of the cluster in line with the newly specified desired state.

## Upgrade Falcon components

Each component deployed with the Falcon Operator can be individually upgraded. Follow these steps to upgrade a component:

1. Open the current manifest configuration for editing:
   `kubectl edit falcondeployments`
2. In the opened editor, locate the specific component you want to upgrade.
3. Update the component version using one of these methods:
- If using Falcon API credentials: Add or update the `version` field for the component.
- If using a custom image: Add or update the `image` field for the component.
4. Save the new manifest configuration and exit the editor.

The Falcon Operator will automatically detect these changes and initiate the upgrade process, reconciling the actual state of the cluster with the newly specified desired state.

**Note**: This process works for all components that can be deployed with the Falcon Operator. The operator handles the implementation details of the upgrade based on your changes.

> [!NOTE]
> DaemonSet deployments of sensor versions 7.33 and earlier of the Falcon sensor for Linux are blocked from updates and
> uninstallation if their sensor update policy has the **Uninstall and maintenance protection** setting enabled. Before
> upgrading or uninstalling these versions of the sensor, move the sensors to a new sensor update policy with this
> policy setting turned off. For more info, see [Sensor update and uninstallation for DaemonSet sensor versions 7.33
> and lower](https://falcon.crowdstrike.com/documentation/anchor/sc632f2e).

## Migrate to FalconClusterGuard

FalconClusterGuard replaces `deployNodeSensor`, `deployAdmissionController`, and `deployImageAnalyzer` with one resource that runs the node sensor, the Cluster Guard Controller (which replaces the admission controller), and the image analyzer. A migration script converts your existing manifests.

> [!IMPORTANT]
> - No Falcon node sensor runs between the removal of the FalconNodeSensor and the start of the FalconClusterGuard node sensor.
> - Change all four deploy flags in the same apply. The API server rejects a FalconDeployment that sets `deployClusterGuard: true` while a legacy deploy flag is still `true`.
> - To keep the existing Agent IDs (AIDs), set `falconNodeSensor.node.disableCleanup: true`. Otherwise deleting the FalconNodeSensor removes `/opt/CrowdStrike` from each node and the sensors register with new AIDs. The script always sets it, and the operator applies it before deleting the FalconNodeSensor.

### Before you begin

- Upgrade the Falcon Operator to a release that supports FalconClusterGuard. See [Install the Falcon Operator](#install-the-falcon-operator).
- FalconClusterGuard does not mirror images. It supports only two registry types:

  | Registry type | Description |
  |:---|:---|
  | `crowdstrike` (default) | Pulls from the CrowdStrike registry. The operator creates the image pull secret. |
  | `private` | Pulls from your registry. Set `falconClusterGuard.image` and `falconClusterGuard.imagePullSecrets`. |

  If you used `acr`, `ecr`, `gcr`, or `openshift`, mirror the Cluster Guard image yourself first, for example with [falcon-container-sensor-pull](https://github.com/CrowdStrike/falcon-scripts/tree/main/bash/containers/falcon-container-sensor-pull).
- If you keep `deployContainerSensor: true`, the FalconContainer must not use the FalconClusterGuard install namespace. Otherwise FalconClusterGuard does not install.
- If your cluster enforces NetworkPolicy, allow the node sensor to reach the Cluster Guard Controller. See [Network Requirements](https://github.com/CrowdStrike/falcon-operator/tree/main/docs/resources/clusterguard/README.md#network-requirements).
- Create a Python virtual environment for the script:

  ```sh
  python3 -m venv scripts/.venv
  scripts/.venv/bin/pip install ruamel.yaml
  ```

### Migrate with the script

1. Get your current manifests: the FalconDeployment, and any FalconNodeSensor, FalconAdmission, FalconImageAnalyzer, or FalconContainer you created on its own. For example:

   ```sh
   kubectl get falcondeployment falcon -o yaml > fd.yaml
   ```

2. Run the script. Without files, it starts a guided wizard.

   ```sh
   # Guided wizard
   scripts/.venv/bin/python3 scripts/migration/migrate_to_clusterguard.py

   # One or more manifests, in any mix of kinds
   scripts/.venv/bin/python3 scripts/migration/migrate_to_clusterguard.py fd.yaml -o migrated.yaml
   ```

   When you pass a FalconDeployment with standalone CRs, a standalone CR fills in only a component that the FalconDeployment does not deploy.

   | Flag | Effect |
   |:---|:---|
   | `-o, --output PATH` | Output file. Default: `falcon-deployment.yaml` |
   | `--name NAME` | `metadata.name` of the output. Default: `falcon`. Ignored when the input has a FalconDeployment |
   | `--fcg-image-override URI` | Sets `falconClusterGuard.image` and `registry.type: private` |
   | `--fcg-image-pull-policy POLICY` | Sets `falconClusterGuard.imagePullPolicy` |
   | `--admission-control BOOL` | Sets `falconClusterGuard.controller.admissionControlEnabled` |
   | `--image-analyzer BOOL` | Sets `falconClusterGuard.imageAnalyzer.enabled` |
   | `--secret-name NAME` | Name of the Secret generated for inline credentials. Default: `falcon-secret` |
   | `--secret-namespace NS` | Namespace of the generated Secret. Default: `falcon-secrets`. It must exist before the Secret is applied |
   | `--secret-output PATH` | Generated Secret manifest. Default: `<output>-secret.yaml` |
   | `-i, --interactive` | Starts the wizard |

3. Review the warnings and the output. Each warning names a field that needs your attention; see [Field mapping](#field-mapping).

4. If the script wrote a Secret manifest, apply it first; see [Credentials](#credentials). Then apply the migrated FalconDeployment:

   ```sh
   kubectl apply -f migrated.yaml
   ```

   The operator deletes the FalconNodeSensor, FalconAdmission, and FalconImageAnalyzer it created. Delete any that you created yourself. FalconClusterGuard installs once none of them, or the resources they created, remain.

5. Until then, the FalconClusterGuard `Success` condition is `False` and names what it is waiting for:

   ```sh
   kubectl get falconclusterguard -o jsonpath='{.items[*].status.conditions[?(@.type=="Success")].message}'
   ```

### Field mapping

The script sets `deployClusterGuard: true` and the legacy deploy flags to `false`, and maps each deployed component:

| From | To |
|:---|:---|
| Most `falconNodeSensor.node.*` fields | `falconClusterGuard.nodeSensor.*` |
| Most `falconAdmission.admissionConfig.*` fields | `falconClusterGuard.controller.*` |
| `falconAdmission.resourcequota.pods` | `falconClusterGuard.controller.resourceQuotaPods` |
| `falconImageAnalyzer.imageAnalyzerConfig.*`, `nodeAffinity`, `tolerations` | `falconClusterGuard.imageAnalyzer.*` |
| Each component's `installNamespace`, `falcon`, cluster name, image pull policy, and image pull secrets | `falconClusterGuard.*` |
| `falcon_api`, `falconSecret` | The FalconDeployment's top-level `falcon_api` and `falconSecret`. Inline `client_id`, `client_secret`, and `provisioning_token` values move to a separate Secret; see [Credentials](#credentials) |
| `falconAdmission.registry`, `falconImageAnalyzer.registry`, or the FalconDeployment `registry` | `falconClusterGuard.registry`. `acr`, `ecr`, `gcr`, and `openshift` become `private`. The FalconDeployment `registry` is kept for the container sensor |
| `deployNodeSensor: false` | `falconClusterGuard.nodeSensor.enabled: false` |
| `deployAdmissionController: true` | `falconClusterGuard.controller.admissionControlEnabled: true`, unless set. FalconAdmission enables admission control by default; FalconClusterGuard does not |
| `deployImageAnalyzer: true` | `falconClusterGuard.imageAnalyzer.enabled: true` |

A component's `falcon_api` or `falconSecret` value replaces the FalconDeployment's. When components set different values for a shared field, the node sensor's value wins, then the admission controller's, then the image analyzer's. A deploy flag missing from the input takes its CRD default: `deployContainerSensor` is `false`, the others are `true`. The configuration of a component that is not deployed is dropped.

These fields have no direct equivalent:

| Field | What to do |
|:---|:---|
| `image` and `version` of any component | Every component runs from one Cluster Guard image. Set `falconClusterGuard.image` (or pass `--fcg-image-override`) or `falconClusterGuard.version` |
| `falconNodeSensor.falcon.cloud` | Set the FalconDeployment's `falcon_api.cloud_region` |
| `registry.tls`, `registry.acr_name` | Configure registry CAs in each node's container runtime, which pulls the Cluster Guard image |
| `falconAdmission.admissionConfig.deployWatcher: false` | The watcher container always runs. The script sets `controller.watcherEnabled`, `snapshotsEnabled`, and `configMapWatcherEnabled` to `false` instead |
| `falconNodeSensor.node.backend` | The sensor always uses eBPF |
| `falconNodeSensor.node.advanced`, `falconNodeSensor.internal`, `falconImageAnalyzer.imageAnalyzerConfig.kac` | None |

### Credentials

FalconClusterGuard reads the API client ID and secret and the provisioning token only from `falconSecret`. When the input has inline `falcon_api.client_id`, `falcon_api.client_secret`, or `falcon.provisioning_token` and does not already enable `falconSecret`, the script:

- removes them from the migrated manifest, so it holds no credentials;
- writes them to a separate Secret manifest (`<output>-secret.yaml`, or `--secret-output`) with the keys `falcon-client-id`, `falcon-client-secret`, and `falcon-provisioning-token`, as present, in the namespace `falcon-secrets` (`--secret-namespace`) and named `falcon-secret` (`--secret-name`);
- sets `falconSecret` in the migrated manifest to that Secret.

> [!WARNING]
> The Secret manifest contains the credentials, and the script writes it readable by your user only. Do not commit it to source control, and delete it once it is applied. The namespace must exist before you apply it, and the Secret must be applied before the migrated FalconDeployment. The script does not put the Secret in the install namespace, because the namespace of a legacy resource is deleted along with it.

> [!IMPORTANT]
> The FalconClusterGuard pods can only read secrets in their own namespace, so once the legacy resources are gone and the FalconClusterGuard `installNamespace` exists, create the same Secret there and set `falconSecret.namespace` in the migrated manifest to that `installNamespace`. Until you do, the FalconClusterGuard reports `FalconSecretNamespace` in its `Failed` condition and is not deployed. Copy the Secret after the legacy resources are deleted, since the namespace of a legacy resource is deleted along with it.

When the input already enables `falconSecret`, the script keeps it and copies nothing secret; add the keys FalconClusterGuard needs to that Secret. FalconClusterGuard supports one provisioning token for every component, so the script drops a per-component `provisioning_token` that differs from the top-level one and warns.

### Migrate manually

Apply the [field mapping](#field-mapping) yourself. For example:

```yaml
# Before
spec:
  deployNodeSensor: true
  deployAdmissionController: true
  falconNodeSensor:
    installNamespace: falcon-system
    node:
      tolerations:
        - key: node-role.kubernetes.io/master
          operator: Exists
          effect: NoSchedule
  falconAdmission:
    admissionConfig:
      failurePolicy: Ignore

# After
spec:
  deployClusterGuard: true
  deployNodeSensor: false
  deployAdmissionController: false
  deployImageAnalyzer: false
  falconNodeSensor:
    node:
      disableCleanup: true
  falconClusterGuard:
    installNamespace: falcon-system
    nodeSensor:
      tolerations:
        - key: node-role.kubernetes.io/master
          operator: Exists
          effect: NoSchedule
    controller:
      admissionControlEnabled: true
      failurePolicy: Ignore
```

For every FalconClusterGuard option, see the [FalconClusterGuard reference](https://github.com/CrowdStrike/falcon-operator/tree/main/docs/resources/clusterguard/README.md).

## Uninstall all Falcon components

To uninstall the Falcon Operator, remove the falcon-operator resource. The operator uninstalls the falcon-operator resource and any CRs deployed from the cluster.

`kubectl delete falcondeployment --all`

> [!NOTE]
> DaemonSet deployments of sensor versions 7.33 and earlier of the Falcon sensor for Linux are blocked from updates and
> uninstallation if their sensor update policy has the **Uninstall and maintenance protection** setting enabled. Before
> upgrading or uninstalling these versions of the sensor, move the sensors to a new sensor update policy with this
> policy setting turned off. For more info, see [Sensor update and uninstallation for DaemonSet sensor versions 7.33
> and lower](https://falcon.crowdstrike.com/documentation/anchor/sc632f2e).
