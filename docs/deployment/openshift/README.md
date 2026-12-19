# Deployment Guide for OpenShift

This document will guide you through the installation of the Falcon Operator and deployment of the following custom resources provided by the Falcon Operator:
- [FalconClusterGuard](resources/clusterguard/README.md) **(Recommended)** with the node sensor, Cluster Guard Controller, and optional Image Analyzer deployed from a single Falcon Cluster Guard image.
- [FalconAdmission](resources/admission/README.md) with the Falcon Admission Controller image being mirrored from CrowdStrike container registry to OpenShift ImageStreams (on cluster registry).
- [FalconImageAnalyzer](resources/imageanalyzer/README.md) with the Falcon Image Analyzer image being pulled from CrowdStrike container registry.
- [FalconNodeSensor](resources/node/README.md) custom resource to the cluster.

> [!IMPORTANT]
> FalconClusterGuard does not install while any FalconNodeSensor, FalconAdmission, or FalconImageAnalyzer exists in the cluster. Deploy either FalconClusterGuard or the individual custom resources.

You can choose to install the operator and custom resources through the [web console (GUI)](#installing-the-operator-through-the-web-console-gui) or through the [CLI](#installing-the-operator-through-the-cli).
If you want to automate the deployment of the operator, the CLI method is recommended.

> [!WARNING]
> Previous versions of this guide discussed deployment of the [FalconContainer](resources/container/README.md) resource, but this is no longer recommended for OpenShift. Instead, OpenShift users should only use FalconClusterGuard or FalconNodeSensor for runtime protection. FalconContainer is designed for other Kubernetes environments and is not intended for OpenShift.

## Prerequisites

> [!IMPORTANT]
> OpenShift can be deployed in many different form factors. Please review _all_ prerequisite sections below before proceeding.

### Falcon Platform Requirements

- The correct CrowdStrike Cloud (not Endpoint) subscription
- CrowdStrike API Key Pair (*if installing the CrowdStrike Sensor via the CrowdStrike API*)
  - If you need help creating a new API key pair, review our docs: [CrowdStrike Falcon](https://falcon.crowdstrike.com/support/api-clients-and-keys).
- Make sure to assign the following permissions to the key pair:
  - Falcon Images Download: **Read**
  - Sensor Download: **Read**

### Managed OpenShift Considerations

On managed OpenShift services (e.g. ROSA Classic, ARO, RHOIC, OSD), Red Hat does not support running any workloads on control plane and infrastructure nodes (including OpenShift-certified operators like this one). For managed OpenShift services that provide access to control plane nodes _only_, you must choose one of these deployment options:

1. **Deploy the Falcon sensor only to worker nodes.** This introduces risk by not having visibility and protection on control plane and infrastructure nodes, but maintains full support from Red Hat Site Reliability Engineering (SRE). To do so, set `spec.nodeSensor.tolerations: []` on `FalconClusterGuard` or `spec.node.tolerations: []` on `FalconNodeSensor`.

2. **Deploy the Falcon sensor to all nodes.** This provides full protection for the cluster, but may prevent Red Hat SRE from maintaining your service level agreement (SLA) for availability. We recommend working with your Red Hat account team to submit a support exception in this case. This is the default behavior of the operator, so no configuration is required. For more information, see the Red Hat support article [Running custom workloads in OSD/ROSA control plane or infra nodes](https://access.redhat.com/solutions/6972101).

These constraints are specific to managed OpenShift services. ROSA with Hosted Control Planes (HCP) is not affected because it does not provide access to the control plane. The Falcon sensor is _always_ supported on _all_ node types for self-managed OpenShift clusters, regardless of whether they are running on-premises or in the cloud.

### Installing on Disconnected Clusters

While the Falcon sensor requires a connection to the CrowdStrike Cloud, customers installing semi-disconnected clusters with `oc mirror` can still deploy the Falcon operator. The destination cluster must support an outbound connection the CrowdStrike Cloud, i.e. the cluster cannot be fully air-gapped. Refer to [Installing with `oc mirror`](oc-mirror.md). Because the Falcon Image Analyzer always requires Falcon API credentials, you must set `spec.image` on `FalconImageAnalyzer` to your mirrored image. For `FalconClusterGuard`, set `spec.registry.type: private` and either set `spec.image` to your mirrored image or leave it unset to use the image bundled with the operator. Without Falcon API credentials, also set `spec.falcon.cid`.

## Installing the operator through the Web Console (GUI)

<details>
  <summary>Click to expand</summary>

- Authenticate to your OpenShift cluster

   ![OpenShift Web Console Login](images/ocp-login.png)

- Click on the `Operators` dropdown. Then, click on `OperatorHub`

   ![OpenShift OperatorHub](images/ocp-ophub.png)

- Enter `crowdstrike` into the search bar, and click on the `CrowdStrike Falcon Platform - Operator` tile.

   ![OpenShift Search](images/ocp-optile.png)

- In the side menu, click the `Install` button.

   ![OpenShift CrowdStrike Operator Install](images/ocp-opinstall.png)

- Make any necessary changes as desired to the `InstallPlan` before installing the operator. You can set the update approval to `Automatic` which is the default or `Manual`. If you set to `Manual`, updates require approval before an operator will update.
  You can also set the desired update channel for OpenShift to check for updates. Click the `Install` button to begin the install.
   > [!NOTE]
   > Installation versions are tied to channels, and versions may not exist in every channel.

   ![OpenShift CrowdStrike Operator Install](images/ocp-opinstall2.png)

- Once the operator has completed installation, you can now deploy the custom resources the operator provides.

   ![OpenShift CrowdStrike Operator](images/ocp-opresources.png)

### Deploy the Falcon Cluster Guard (Recommended)

<details>
  <summary>Click to expand</summary>

- To deploy Falcon Cluster Guard, click `Create Instance` for the `Falcon Cluster Guard` Kind under the `Provided APIs` for the Falcon Operator.

- If using the CrowdStrike API method which connects to the CrowdStrike cloud and will attempt to discover your Falcon Customer ID as well as download the Falcon Cluster Guard container image, make sure that you have a new [CrowdStrike API key pair](#prerequisites) before continuing.
  On the `Create FalconClusterGuard` page, under `Falcon Platform API Configuration`, make sure to:

   1. Replace the `Client ID` with your CrowdStrike API Client ID value
   2. Replace the `Client Secret` with your CrowdStrike API Client Secret value
   3. Click `Create` to deploy the FalconClusterGuard Kind

- If more configuration is needed for your organization or deployment, see the [FalconClusterGuard reference](resources/clusterguard/README.md) for the node sensor, Cluster Guard Controller, and Image Analyzer settings, including how to deploy without the CrowdStrike API.

</details>

### Deploy the Node Sensor

<details>
  <summary>Click to expand</summary>

- To deploy the Falcon Node Sensor, click `Create Instance` for the `Falcon Node Sensor` Kind under the `Provided APIs` for the Falcon Operator.

   ![OpenShift CrowdStrike Falcon Node Sensor](images/ocp-fns.png)

- If using the CrowdStrike API method which connects to the CrowdStrike cloud and will attempt to discover your Falcon Customer ID as well as download the Falcon Sensor container image, make sure that you have a new [CrowdStrike API key pair](#prerequisites) before continuing.

   ![OpenShift CrowdStrike Falcon Node Sensor](images/ocp-fnsinstall.png)

   1. Replace with your CrowdStrike API Client ID value
   2. Replace with your CrowdStrike API Client Secret value
   3. Click `Create` to deploy the FalconNodeSensor Kind

- If more configuration is needed for your organization or deployment, `Falcon Sensor Configuration` will provide additional ways to configure the CrowdStrike Falcon Sensor. `DaemonSet Configuration` provides more ways to configure deployment and behavior of the DaemonSet including the ability to deploy the sensor without having to use the CrowdStrike API.

</details>

### Deploy the Admission Controller

<details>
  <summary>Click to expand</summary>

- To deploy the Falcon Admission Controller, click `Create Instance` for the `Falcon Admission` Kind under the `Provided APIs` for the Falcon Operator.

   ![OpenShift CrowdStrike Falcon Admission Controller](images/ocp-fkac.png)

- If using the CrowdStrike API method which connects to the CrowdStrike cloud and will attempt to discover your Falcon Customer ID as well as download the Falcon Admission container image, make sure that you have a new [CrowdStrike API key pair](#prerequisites) before continuing.

   ![OpenShift CrowdStrike Falcon Admission Controller](images/ocp-fkacinstall.png)

   1. Replace with your CrowdStrike API Client ID value
   2. Replace with your CrowdStrike API Client Secret value
   3. Click `Create` to deploy the FalconAdmission Kind

- If more configuration is needed for your organization or deployment, `Falcon Sensor Configuration` will provide additional ways to configure the CrowdStrike Admission Controller. `Falcon Admission Controller Configuration` provides more ways to configure deployment and behavior of the admission controller.

</details>

### Deploy the Image Analyzer

<details>
  <summary>Click to expand</summary>

- To deploy the Falcon Image Analyzer, click `Create Instance` for the `Falcon Image Analyzer` Kind under the `Provided APIs` for the Falcon Operator.

   ![OpenShift CrowdStrike Falcon Image Analyzer](images/ocp-iarinstall.png)

- If using the CrowdStrike API method which connects to the CrowdStrike cloud and will attempt to discover your Falcon Customer ID as well as download the Falcon Admission container image, make sure that you have a new [CrowdStrike API key pair](#prerequisites) before continuing.
  On the `Create FalconImageAnalyzer` page, make sure to:

   1. Replace the `Client ID` with your CrowdStrike API Client ID value
   2. Replace the `Client Secret` with your CrowdStrike API Client Secret value
   3. Replace the `CrowdStrike Falcon Cloud Region` with your Falcon cloud region e.g. `us-1`
   4. Click `Create` to deploy the FalconImageAnalyzer Kind

- If more configuration is needed for your organization or deployment, `Falcon Image Analyzer Configuration` provides more ways to configure the deployment and behavior of the image assessment tool.

</details>

</details>

## Installing the operator through the CLI

<details>
  <summary>Click to expand</summary>

### Install using the Subscription/CSV method

<details>
  <summary>Click to expand</summary>

- Authenticate to your OpenShift cluster
  ```
  oc login --token=sha256~abcde-ABCDE-1 --server=https://openshift.example.com
  ```

- If you are not installing the Falcon Operator in the `openshift-operators` namespace, create either the `falcon-operator` namespace or a desired custom namespace:
  ```
  oc new-project falcon-operator
  ```

- Verify that the Falcon Operator exists in the cluster's OperatorHub
  ```
  oc get packagemanifests -n openshift-marketplace | grep falcon
  ```

- You can view the package manifest by running the following command:
  ```
  oc describe packagemanifests falcon-operator -n openshift-certified
  ```
  or to get the package manifest in yaml form:
  ```
  oc get packagemanifests -n openshift-marketplace falcon-operator -o yaml
  ```
  Important information from the package manifest output such as the `defaultChannel`, `catalogSource`, `catalogSourceNamespace`, and `currentCSV` are used to create a `Subscription` Kind in a yaml file (next steps) to have OpenShift install the operator from the cluster's marketplace.
  You can now install the official [Red Hat certified version of the operator](#installing-the-red-hat-certified-operator-from-the-console-operatorhub).

#### Installing the Red Hat Certified Operator from the Console OperatorHub
##### Creating an OperatorGroup

- If using a custom namespace or the `falcon-operator` namespace, you will need to create an `OperatorGroup`:
  ```
  cat << EOF >> operatorgroup.yaml
  apiVersion: operators.coreos.com/v1
  kind: OperatorGroup
  metadata:
    name: falcon-operator
    namespace: falcon-operator
  EOF
  ```
  Then, deploy the newly created `OperatorGroup`:
  ```
  oc create -f operatorgroup.yaml -n falcon-operator
  ```
  An [example OperatorGroup for you to modify is available](https://raw.githubusercontent.com/CrowdStrike/falcon-operator/main/docs/deployment/openshift/operatorgroup.yaml)

##### Installing the Red Hat Operator from the Console OperatorHub

- Create a subscription `yaml` file to install the official Red Hat certified operator (`certified-operators`). In this example, the certified operator will be installed via the `Subscription` Kind:
  ```
  cat << EOF >> subscription.yaml
  apiVersion: operators.coreos.com/v1alpha1
  kind: Subscription
  metadata:
    name: falcon-operator
  spec:
    channel: certified-1.0
    name: falcon-operator
    source: certified-operators
    sourceNamespace: openshift-marketplace
  EOF
  ```
  Replace the `channel` in the above spec to the desired deployment channel e.g. `certified-X` (where X is the version), or `stable`, etc. An [example subscription of the official Red Hat certified operator is available](redhat-subscription.yaml) to use and modify as appropriate for your cluster. If a specific operator version is desired, add `startingCSV` with the desired operator version e.g. `startingCSV: falcon-operator.v0.1.2`.

  Red Hat docs for operator subscription spec options: https://docs.redhat.com/en/documentation/openshift_container_platform/4.19/html/operatorhub_apis/subscription-operators-coreos-com-v1alpha1

#### Deploy the operator

Deploy the `subscription.yaml` that you create to the cluster for the operator to install.

- Deploy the operator using the `subscription.yaml`
  ```
  oc create -f subscription.yaml -n falcon-operator
  ```

</details>

### Deploy the Falcon Cluster Guard (Recommended)

<details>
  <summary>Click to expand</summary>

Once the operator has deployed, you can now deploy the FalconClusterGuard.

- Deploy FalconClusterGuard through the cli using the `oc` command:
  ```
  oc create -f https://raw.githubusercontent.com/CrowdStrike/falcon-operator/main/config/samples/falcon_v1alpha1_falconclusterguard.yaml --edit=true
  ```

- To deploy with the Image Analyzer enabled, use the following sample instead:
  ```
  oc create -f https://raw.githubusercontent.com/CrowdStrike/falcon-operator/main/config/samples/falcon_v1alpha1_falconclusterguard-with-image-analyzer.yaml --edit=true
  ```

</details>

### Deploy the Node Sensor

<details>
  <summary>Click to expand</summary>

Once the operator has deployed, you can now deploy the FalconNodeSensor.

- Deploy FalconNodeSensor through the cli using the `oc` command:
  ```
  oc create -n falcon-operator -f https://raw.githubusercontent.com/CrowdStrike/falcon-operator/main/config/samples/falcon_v1alpha1_falconnodesensor.yaml --edit=true
  ```

</details>

### Deploy the Admission Controller

<details>
  <summary>Click to expand</summary>

- Deploy FalconAdmission through the cli using the `oc` command:
  ```
  oc create -f https://raw.githubusercontent.com/CrowdStrike/falcon-operator/main/docs/deployment/openshift/falconadmission.yaml --edit=true
  ```

</details>

### Deploy the Image Analyzer

<details>
  <summary>Click to expand</summary>

- Deploy FalconImageAnalyzer through the cli using the `oc` command:
  ```
  oc create -f https://raw.githubusercontent.com/CrowdStrike/falcon-operator/main/config/samples/falcon_v1alpha1_falconimageanalyzer.yaml --edit=true
  ```

</details>

</details>

</details>

## Upgrading

<details>
  <summary>Click to expand</summary>

When the operator was installed in OpenShift, the choice was given to use either an `Automatic` approval strategy or a `Manual` approval strategy.
If an `Automatic` approval strategy was chosen, the operator will update itself when OpenShift detects a new version in the update channel.
If a `Manual` approval strategy was chosen, the update must be approved for the operator to update. See [https://docs.openshift.com/container-platform/4.14/operators/admin/olm-upgrading-operators.html#olm-approving-pending-upgrade_olm-upgrading-operators](https://docs.openshift.com/container-platform/4.14/operators/admin/olm-upgrading-operators.html#olm-approving-pending-upgrade_olm-upgrading-operators).

</details>

## Uninstalling

> [!WARNING]
> It is essential to uninstall ALL of the deployed custom resources before uninstalling the Falcon Operator to ensure proper cleanup.

### Uninstall using the Web Console (GUI)

<details>
  <summary>Click to expand</summary>

- To uninstall in the OpenShift Web Console (GUI), expand the `Operators` menu and click on `Installed Operators`.

   ![OpenShift CrowdStrike Operator Uninstall](images/ocp-uninstall.png)

#### Uninstall the Falcon Cluster Guard

- Click on the `CrowdStrike Falcon Platform - Operator` listing, followed by clicking on the `Falcon Cluster Guard` tab.

- On the deployed `FalconClusterGuard` Kind, click the 3 vertical dot action menu on the far right, and click `Delete FalconClusterGuard`.

> [!NOTE]
> During uninstallation, the operator runs a cleanup DaemonSet to remove `/opt/CrowdStrike` from each node the node sensor ran on. It stops waiting once no node has finished for `nodeSensor.cleanupTimeout` (default `5m`), and nodes that did not finish keep `/opt/CrowdStrike`. See [Uninstall Steps](resources/clusterguard/README.md#uninstall-steps) to find those nodes and clean them up.

#### Uninstall the Node Sensor

- Click on the `CrowdStrike Falcon Platform - Operator` listing, followed by clicking on the `Falcon Node Sensor` tab.

   ![OpenShift CrowdStrike Node Sensor Uninstall](images/ocp-nodetab.png)

- On the deployed `FalconNodeSensor` Kind, click the 3 vertical dot action menu on the far right, and click `Delete FalconNodeSensor`.

   ![OpenShift CrowdStrike Node Sensor Uninstall](images/ocp-nodedel.png)

#### Uninstall the Sidecar Sensor

The sidecar sensor is not intended for OpenShift. If you installed it by mistake, follow these steps:

- Click on the `CrowdStrike Falcon Platform - Operator` listing, followed by clicking on the `Falcon Container` tab.

   ![OpenShift CrowdStrike Sidecar Uninstall](images/ocp-containertab.png)

- On the deployed `FalconContainer` Kind, click the 3 vertical dot action menu on the far right, and click `Delete FalconContainer`.

   ![OpenShift CrowdStrike Sidecar Uninstall](images/ocp-containerdel.png)

#### Uninstall the Admission Controller

- Click on the `CrowdStrike Falcon Platform - Operator` listing, followed by clicking on the `Falcon Admission` tab.

   ![OpenShift CrowdStrike Admission Controller Uninstall](images/ocp-fkactab.png)

- On the deployed `FalconAdmission` Kind, click the 3 vertical dot action menu on the far right, and click `Delete FalconAdmission`.

   ![OpenShift CrowdStrike Admission Controller Uninstall](images/ocp-fkacdel.png)

#### Uninstall the Image Analyzer

- Click on the `CrowdStrike Falcon Platform - Operator` listing, followed by clicking on the `Falcon Image Analyzer` tab.

   ![OpenShift CrowdStrikeImage Analyzer Uninstall](images/ocp-iaruninstall.png)

- On the deployed `FalconImageAnalyzer` Kind, click the 3 vertical dot action menu on the far right, and click `Delete FalconImageAnalyzer`.

   ![OpenShift CrowdStrike Image Analyzer Uninstall](images/ocp-iaruninstall2.png)

#### Uninstall the Operator

- In the list of `Installed Operators`, click the 3 vertical dot action menu on the far right of the `CrowdStrike Falcon Platform - Operator` listing, and click `Uninstall Operator`.

   ![OpenShift CrowdStrike Operator Uninstall](images/ocp-uninstall2.png)

  This will open an uninstall confirmation box, click `Uninstall` to complete the uninstall.

#### Clean up remaining resources

You must remove several resources manually that OpenShift's Operator Lifecycle Manager (OLM) does not
remove automatically when the operator is uninstalled.

- Navigate to the Administrator perspective, Home, Search. Select `CustomResourceDefinition` from the `Resources` dropdown, ensure the filter dropdown is set to `Label`, and enter `operators.coreos.com/falcon-operator.falcon-operator`. Delete the Falcon CRD's displayed.

  ![OpenShift CrowdStrike CRD cleanup](images/ocp-delete-crd.png)

- Navigate to the Administrator perspective, Home, Search. Select `ClusterRole` and `ClusterRoleBinding` from the `Resources` dropdown, ensure the filter dropdown is set to `Label`, and enter `crowdstrike.com/created-by=falcon-operator`. Delete the Falcon CR's and CRB's displayed.

  ![OpenShift CrowdStrike CR and CRB cleanup](images/ocp-delete-cr-crb.png)

- Navigate to the Administrator perspective, Home, Projects. Type `falcon` in the search box. Delete the Falcon project displayed.

  ![OpenShift CrowdStrike project cleanup](images/ocp-delete-project.png)

</details>

### Uninstall using the CLI

<details>
  <summary>Click to expand</summary>

#### Uninstall using the Subscription/CSV method

<details>
  <summary>Click to expand</summary>

##### Uninstall the Falcon Cluster Guard

- To uninstall Falcon Cluster Guard, simply remove the FalconClusterGuard resource. The operator will uninstall Falcon Cluster Guard from the cluster:
  ```
  oc delete falconclusterguard --all
  ```

> [!NOTE]
> During uninstallation, the operator runs a cleanup DaemonSet to remove `/opt/CrowdStrike` from each node the node sensor ran on. It stops waiting once no node has finished for `nodeSensor.cleanupTimeout` (default `5m`), and nodes that did not finish keep `/opt/CrowdStrike`. See [Uninstall Steps](resources/clusterguard/README.md#uninstall-steps) to find those nodes and clean them up.

##### Uninstall the Node Sensor

- To uninstall the node sensor, simply remove the FalconNodeSensor resource.
  ```
  oc delete falconnodesensor falcon-node-sensor
  ```

##### Uninstall the Sidecar Sensor

The sidecar sensor is not intended for OpenShift. If you installed it by mistake, follow these steps:

- To uninstall Falcon Container simply remove FalconContainer resource. The operator will uninstall Falcon Container product from the cluster.
  ```
  oc delete falconcontainers falcon-sidecar-sensor
  ```

##### Uninstall the Admission Controller

- To uninstall Falcon Container simply remove FalconAdmission resource. The operator will then uninstall the Falcon Admission Controller from the cluster:
  ```
  oc delete falconadmissions falcon-admission
  ```

##### Uninstall the Falcon Image Analyzer

- To uninstall Falcon Container simply remove FalconImageAnalyzer resource. The operator will then uninstall the Falcon Image Analyzer from the cluster:
  ```
  oc delete falconimageanalyzers falcon-iar
  ```

##### Uninstall the Operator

- To uninstall Falcon Operator, get the name of the subscription that the operator was installed with:
  ```
  oc get sub -n falcon-operator
  ```

- Remove the subscription for the operator:
  ```
  oc delete sub falcon-operator -n falcon-operator
  ```

- Get the name of the ClusterServiceVersion for the operator:
  ```
  oc get csv -n falcon-operator
  ```

- Remove the ClusterServiceVersion for the operator. In this example, version 0.8.0 will be removed:
  ```
  oc delete csv falcon-operator.v0.8.0 -n falcon-operator
  ```

- Delete the Custom Resource Definitions (CRDs):
  ```
  oc delete $(oc get crd -l operators.coreos.com/falcon-operator.falcon-operator -o name)
  ```

- Delete ClusterRoles and ClusterRoleBindings created by the operator:
  ```
  oc delete $(oc get clusterrole,clusterrolebinding -l crowdstrike.com/created-by=falcon-operator -o name)
  ```

- Delete the operator namespace:
  ```
  oc delete project falcon-operator
  ```

</details>
</details>
