package node_sensor

import (
	"context"
	"fmt"
	"maps"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/operator-framework/operator-lib/proxy"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/equality"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/client-go/util/retry"
)

// The install guard state ConfigMap volume, mounted only when the Cluster Guard Controller is enabled.
const (
	installGuardStateVolumeName = "clusterguard-state"
	installGuardStateMountPath  = "/opt/CrowdStrike/clusterguard-state"
)

// controllerTLSVolumeMounts mounts the mTLS client certificate and API CA the sensor uses to reach the
// Cluster Guard Controller API service. They are only added when the Cluster Guard Controller is enabled.
var controllerTLSVolumeMounts = []corev1.VolumeMount{
	{Name: pkgcommon.ClusterGuardNodeSensorTLSVolumeName, MountPath: "/run/secrets/tls", ReadOnly: true},
	{Name: "falcon-api-ca", MountPath: "/run/secrets/ca", ReadOnly: true},
}

// controllerTLSVolumes returns the Secret volumes backing controllerTLSVolumeMounts. In cert-manager mode the API CA
// is read from the ca.crt of the client certificate Secret, so the CA private key is never mounted.
func (n *NodeSensor) controllerTLSVolumes(defaultMode *int32) []corev1.Volume {
	ca := &corev1.SecretVolumeSource{SecretName: pkgcommon.ClusterGuardControllerAPICASecretName, DefaultMode: defaultMode}
	if n.cfg.UseCertManager() {
		ca = &corev1.SecretVolumeSource{
			SecretName:  pkgcommon.ClusterGuardNodeSensorTLSSecretName,
			Items:       []corev1.KeyToPath{{Key: "ca.crt", Path: "ca.crt"}},
			DefaultMode: defaultMode,
		}
	}
	return []corev1.Volume{
		{Name: pkgcommon.ClusterGuardNodeSensorTLSVolumeName, VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{SecretName: pkgcommon.ClusterGuardNodeSensorTLSSecretName, DefaultMode: defaultMode}}},
		{Name: "falcon-api-ca", VolumeSource: corev1.VolumeSource{Secret: ca}},
	}
}

// autopilot reports whether the node sensor runs on GKE Autopilot.
func (n *NodeSensor) autopilot() bool {
	return n.cfg.NodeSensor.GKE.Enabled != nil && *n.cfg.NodeSensor.GKE.Enabled
}

// sensorEnvFrom returns the envFrom sources of the sensor container.
//
//   - GKE Autopilot with falconSecret: the ConfigMap and the user's Secret, loaded whole. The WorkloadAllowlist matches
//     the secretRef name, so it is the user's Secret, whose keys are the sensor environment variables.
//   - GKE Autopilot without falconSecret: the ConfigMap only; an operator-owned Secret is not allowlisted.
//   - falconSecret elsewhere: the ConfigMap only; the provisioning token is read by falconSecretEnv.
//   - otherwise: the ConfigMap and the operator-owned Secret holding the keys split from it.
func (n *NodeSensor) sensorEnvFrom() []corev1.EnvFromSource {
	configMap := corev1.EnvFromSource{ConfigMapRef: &corev1.ConfigMapEnvSource{
		LocalObjectReference: corev1.LocalObjectReference{Name: pkgcommon.ClusterGuardNodeSensorConfigMapName}}}
	switch {
	case n.cfg.UsesFalconSecret() && n.autopilot():
		return []corev1.EnvFromSource{configMap, {SecretRef: &corev1.SecretEnvSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: n.cfg.FalconSecret.SecretName}}}}
	case n.cfg.UsesFalconSecret(), n.autopilot():
		return []corev1.EnvFromSource{configMap}
	}
	return []corev1.EnvFromSource{configMap, pkgcommon.SensitiveEnvFrom(pkgcommon.ClusterGuardNodeSensorConfigMapName)}
}

// falconSecretEnv returns the env that reads the provisioning token from the user's Secret. Autopilot loads that Secret
// whole instead, so it has none.
func (n *NodeSensor) falconSecretEnv() []corev1.EnvVar {
	if !n.cfg.UsesFalconSecret() || n.autopilot() {
		return nil
	}
	return []corev1.EnvVar{pkgcommon.FalconSecretEnv(pkgcommon.ProvisioningTokenEnvName, n.cfg.FalconSecret.SecretName,
		pkgcommon.FalconSecretProvisioningTokenKey, true)}
}

// daemonSet builds the DaemonSet for the FalconClusterGuard node sensor.
func (n *NodeSensor) daemonSet() (*appsv1.DaemonSet, error) {
	namespace := n.cfg.InstallNamespace
	nodeSpec := n.cfg.NodeSensor

	dsLabels := n.withAppLabels(pkgcommon.CRLabels("daemonset", pkgcommon.ClusterGuardNodeSensorDaemonSetName, pkgcommon.ClusterGuardNodeSensorComponentName), pkgcommon.ClusterGuardNodeSensorAppName)
	dsLabels[pkgcommon.ClusterGuardInstallGuardTargetLabelKey] = pkgcommon.ClusterGuardNodeSensorInstallGuardTargetLabelValue
	podLabels := n.withAppLabels(n.dsManageAutoPilotLabels("daemonset", pkgcommon.ClusterGuardNodeSensorDaemonSetName, pkgcommon.ClusterGuardNodeSensorComponentName, n.dsAutoPilotDeployAllowlistLabel), pkgcommon.ClusterGuardNodeSensorAppName)
	podLabels[pkgcommon.ClusterGuardInstallGuardTargetLabelKey] = pkgcommon.ClusterGuardNodeSensorInstallGuardTargetLabelValue
	privileged := true
	runAsUser := int64(0)
	hostPathType := corev1.HostPathUnset

	imageUri := n.cfg.Image
	if imageUri == "" && n.cfg.FalconAPI != nil && n.cfg.FalconAPI.CID != nil {
		imageUri = *n.cfg.FalconAPI.CID
	}

	imagePullPolicy := n.cfg.ImagePullPolicy
	if imagePullPolicy == "" {
		imagePullPolicy = corev1.PullIfNotPresent
	}

	var terminationGracePeriod int64 = 60
	if nodeSpec.TerminationGracePeriod != nil {
		terminationGracePeriod = *nodeSpec.TerminationGracePeriod
	}

	tolerations := []corev1.Toleration{}
	if nodeSpec.Tolerations != nil {
		tolerations = *nodeSpec.Tolerations
	}

	var updateStrategy appsv1.DaemonSetUpdateStrategy
	switch nodeSpec.DSUpdateStrategy.Type {
	case appsv1.OnDeleteDaemonSetStrategyType:
		updateStrategy = appsv1.DaemonSetUpdateStrategy{Type: appsv1.OnDeleteDaemonSetStrategyType}
	default: // RollingUpdate or ""
		rollingUpdateSettings := appsv1.RollingUpdateDaemonSet{}
		if nodeSpec.DSUpdateStrategy.RollingUpdate.MaxSurge != nil {
			rollingUpdateSettings.MaxSurge = nodeSpec.DSUpdateStrategy.RollingUpdate.MaxSurge
		}
		if nodeSpec.DSUpdateStrategy.RollingUpdate.MaxUnavailable != nil {
			rollingUpdateSettings.MaxUnavailable = nodeSpec.DSUpdateStrategy.RollingUpdate.MaxUnavailable
		}
		updateStrategy = appsv1.DaemonSetUpdateStrategy{
			Type:          appsv1.RollingUpdateDaemonSetStrategyType,
			RollingUpdate: &rollingUpdateSettings,
		}
	}

	containerResources, err := n.dsResources()
	if err != nil {
		return nil, err
	}

	apiServiceName := pkgcommon.ClusterGuardAPIServiceName + "." + namespace + ".svc"

	secretDefaultMode := int32(420)
	podSpec := corev1.PodSpec{
		ServiceAccountName:            pkgcommon.ClusterGuardNodeSensorServiceAccountName,
		TerminationGracePeriodSeconds: &terminationGracePeriod,
		PriorityClassName:             n.priorityClassName(),
		HostNetwork:                   true,
		DNSPolicy:                     corev1.DNSClusterFirstWithHostNet,
		HostPID:                       true,
		HostIPC:                       true,
		NodeSelector: map[string]string{
			"kubernetes.io/os": "linux",
		},
		SecurityContext: &corev1.PodSecurityContext{
			FSGroup: func() *int64 { g := int64(65534); return &g }(),
		},
		Tolerations: tolerations,
		InitContainers: []corev1.Container{
			{
				Name:            "init-falconstore",
				Image:           imageUri,
				ImagePullPolicy: imagePullPolicy,
				Command:         []string{"/bin/bash"},
				Args:            pkgcommon.InitContainerArgs(),
				Resources:       n.initContainerResources(),
				SecurityContext: &corev1.SecurityContext{
					RunAsUser:                &runAsUser,
					Privileged:               &privileged,
					AllowPrivilegeEscalation: &privileged,
					ReadOnlyRootFilesystem:   n.isInitReadOnlyRootFilesystem(),
					Capabilities:             n.sensorCapabilities(true),
				},
				Env: []corev1.EnvVar{
					{Name: "POD_NODE_NAME", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "spec.nodeName"}}},
					{Name: "API_SERVICE_NAME", Value: apiServiceName},
				},
			},
		},
		Containers: []corev1.Container{
			{
				Name:            pkgcommon.ClusterGuardNodeSensorContainerName,
				Image:           imageUri,
				ImagePullPolicy: imagePullPolicy,
				SecurityContext: &corev1.SecurityContext{
					RunAsUser:                &runAsUser,
					Privileged:               &privileged,
					ReadOnlyRootFilesystem:   func() *bool { b := false; return &b }(),
					AllowPrivilegeEscalation: &privileged,
					Capabilities:             n.sensorCapabilities(false),
				},
				Resources: containerResources,
				Env: append(append([]corev1.EnvVar{
					{Name: "POD_NODE_NAME", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "spec.nodeName"}}},
					{Name: "HOST_IP", ValueFrom: &corev1.EnvVarSource{FieldRef: &corev1.ObjectFieldSelector{APIVersion: "v1", FieldPath: "status.hostIP"}}},
					{Name: "API_SERVICE_NAME", Value: apiServiceName},
				}, pkgcommon.OperatorMetaEnvVars()...), n.falconSecretEnv()...),
				EnvFrom: n.sensorEnvFrom(),
				VolumeMounts: []corev1.VolumeMount{
					{Name: "cs-config", MountPath: pkgcommon.FalconConfigDir},
					{Name: "falconstore", MountPath: pkgcommon.FalconStoreFile},
				},
			},
		},
		Volumes: []corev1.Volume{
			{Name: "cs-config", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: pkgcommon.FalconConfigDir, Type: &hostPathType}}},
			{Name: "falconstore", VolumeSource: corev1.VolumeSource{HostPath: &corev1.HostPathVolumeSource{Path: pkgcommon.FalconStoreFile, Type: &hostPathType}}},
		},
	}

	if n.cfg.ClusterGuardControllerEnabled {
		podSpec.Volumes = append(podSpec.Volumes, n.controllerTLSVolumes(&secretDefaultMode)...)
		podSpec.InitContainers[0].VolumeMounts = append(podSpec.InitContainers[0].VolumeMounts, controllerTLSVolumeMounts...)
		podSpec.Containers[0].VolumeMounts = append(podSpec.Containers[0].VolumeMounts, controllerTLSVolumeMounts...)

		// The clusterguard controller's install guard state ConfigMap, written at runtime in this namespace. Optional:
		// the sensor starts, with install guard disabled, before the controller has created it.
		optional := true
		podSpec.Volumes = append(podSpec.Volumes, corev1.Volume{
			Name: installGuardStateVolumeName,
			VolumeSource: corev1.VolumeSource{ConfigMap: &corev1.ConfigMapVolumeSource{
				LocalObjectReference: corev1.LocalObjectReference{Name: pkgcommon.ClusterGuardInstallGuardStateConfigMapName},
				DefaultMode:          &secretDefaultMode,
				Optional:             &optional,
			}},
		})
		podSpec.Containers[0].VolumeMounts = append(podSpec.Containers[0].VolumeMounts, corev1.VolumeMount{
			Name:      installGuardStateVolumeName,
			MountPath: installGuardStateMountPath,
			ReadOnly:  true,
		})
	}

	podSpec.Affinity = n.affinity()

	if nodeSpec.DNSConfig != nil {
		podSpec.DNSConfig = nodeSpec.DNSConfig
	}

	if nodeSpec.Guardian.Proxy.IsEnabled() {
		// Port is guaranteed by CRD validation when the proxy is enabled.
		proxyPort := *nodeSpec.Guardian.Proxy.Port
		tlsSecretName := nodeSpec.Guardian.Proxy.TLSSecretName
		if tlsSecretName == "" {
			tlsSecretName = pkgcommon.ClusterGuardProxyServiceName + "-tls"
		}
		optional := true
		proxyTLSMode := int32(0400)
		// The API server defaults hostPort to containerPort for hostNetwork pods, so it is set here to keep
		// the desired DaemonSet equal to the stored one and avoid an update on every reconcile.
		podSpec.Containers[0].Ports = append(podSpec.Containers[0].Ports, corev1.ContainerPort{
			Name:          pkgcommon.ClusterGuardProxyPortName,
			ContainerPort: proxyPort,
			HostPort:      proxyPort,
			Protocol:      corev1.ProtocolTCP,
		})
		podSpec.Volumes = append(podSpec.Volumes, corev1.Volume{
			Name: pkgcommon.ClusterGuardProxyTLSVolumeName,
			VolumeSource: corev1.VolumeSource{Secret: &corev1.SecretVolumeSource{
				SecretName:  tlsSecretName,
				DefaultMode: &proxyTLSMode,
				Optional:    &optional,
			}},
		})
		podSpec.Containers[0].VolumeMounts = append(podSpec.Containers[0].VolumeMounts, corev1.VolumeMount{
			Name:      pkgcommon.ClusterGuardProxyTLSVolumeName,
			MountPath: pkgcommon.ClusterGuardProxyMountPath,
			ReadOnly:  true,
		})
	}

	return &appsv1.DaemonSet{
		TypeMeta: metav1.TypeMeta{
			APIVersion: appsv1.SchemeGroupVersion.String(),
			Kind:       "DaemonSet",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      pkgcommon.ClusterGuardNodeSensorDaemonSetName,
			Namespace: namespace,
			Labels:    dsLabels,
		},
		Spec: appsv1.DaemonSetSpec{
			Selector:       &metav1.LabelSelector{MatchLabels: map[string]string{"app": pkgcommon.ClusterGuardNodeSensorDaemonSetName}},
			UpdateStrategy: updateStrategy,
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: podLabels,
					Annotations: map[string]string{
						pkgcommon.FalconContainerInjection: "disabled",
						"checksum/config":                  n.configChecksum(),
					},
				},
				Spec: podSpec,
			},
		},
	}, nil
}

// affinity returns the node affinity of the sensor and cleanup DaemonSets, or nil when none is set.
func (n *NodeSensor) affinity() *corev1.Affinity {
	na := n.cfg.NodeSensor.NodeAffinity
	if na.RequiredDuringSchedulingIgnoredDuringExecution == nil && len(na.PreferredDuringSchedulingIgnoredDuringExecution) == 0 {
		return nil
	}
	return &corev1.Affinity{NodeAffinity: &na}
}

// cleanupDaemonSet builds the cleanup DaemonSet that removes
// /opt/CrowdStrike from each node during FalconClusterGuard finalization.
func (n *NodeSensor) cleanupDaemonSet() *appsv1.DaemonSet {
	namespace := n.cfg.InstallNamespace
	imageUri := n.cfg.Image
	imagePullPolicy := n.cfg.ImagePullPolicy

	dsLabels := n.withAppLabels(pkgcommon.CRLabels("daemonset", pkgcommon.ClusterGuardNodeSensorCleanupDaemonSetName, pkgcommon.ClusterGuardComponentName), pkgcommon.ClusterGuardNodeCleanupAppName)

	if imagePullPolicy == "" {
		imagePullPolicy = corev1.PullIfNotPresent
	}
	privileged := true
	runAsUser := int64(0)
	var terminationGracePeriod int64 = 60
	if n.cfg.NodeSensor.TerminationGracePeriod != nil {
		terminationGracePeriod = *n.cfg.NodeSensor.TerminationGracePeriod
	}
	readOnlyRootFilesystem := true
	allowPrivilegeEscalation := true
	disallowPrivilegeEscalation := false

	// Match the sensor DaemonSet so cleanup runs on every node the sensor ran on, and only there,
	// and can pull the image without relying on the cleanup ServiceAccount.
	tolerations := []corev1.Toleration{}
	if n.cfg.NodeSensor.Tolerations != nil {
		tolerations = *n.cfg.NodeSensor.Tolerations
	}

	return &appsv1.DaemonSet{
		TypeMeta: metav1.TypeMeta{
			APIVersion: appsv1.SchemeGroupVersion.String(),
			Kind:       "DaemonSet",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      pkgcommon.ClusterGuardNodeSensorCleanupDaemonSetName,
			Namespace: namespace,
			Labels:    dsLabels,
		},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: map[string]string{"app": pkgcommon.ClusterGuardNodeSensorCleanupDaemonSetName},
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: n.withAppLabels(n.dsManageAutoPilotLabels("daemonset", pkgcommon.ClusterGuardNodeSensorCleanupDaemonSetName, pkgcommon.ClusterGuardComponentName, n.dsAutoPilotCleanupAllowlistLabel), pkgcommon.ClusterGuardNodeCleanupAppName),
					Annotations: map[string]string{
						pkgcommon.FalconContainerInjection: "disabled",
					},
				},
				Spec: corev1.PodSpec{
					ServiceAccountName:            pkgcommon.ClusterGuardNodeSensorCleanupServiceAccountName,
					TerminationGracePeriodSeconds: &terminationGracePeriod,
					HostPID:                       true,
					Tolerations:                   tolerations,
					Affinity:                      n.affinity(),
					ImagePullSecrets:              n.cfg.ImagePullSecrets,
					NodeSelector: map[string]string{
						"kubernetes.io/os": "linux",
					},
					InitContainers: []corev1.Container{
						{
							Name:            "cleanup-opt-crowdstrike",
							Image:           imageUri,
							ImagePullPolicy: imagePullPolicy,
							Command:         []string{"/bin/bash"},
							Args:            pkgcommon.InitCleanupArgs(),
							SecurityContext: &corev1.SecurityContext{
								RunAsUser:                &runAsUser,
								Privileged:               &privileged,
								AllowPrivilegeEscalation: &allowPrivilegeEscalation,
								ReadOnlyRootFilesystem:   func() *bool { b := false; return &b }(),
							},
						},
					},
					Containers: []corev1.Container{
						{
							Name:            "cleanup-sleep",
							Image:           imageUri,
							ImagePullPolicy: imagePullPolicy,
							Command:         []string{"/bin/bash"},
							Args:            pkgcommon.CleanupSleep(),
							SecurityContext: &corev1.SecurityContext{
								Privileged:               &disallowPrivilegeEscalation,
								ReadOnlyRootFilesystem:   &readOnlyRootFilesystem,
								AllowPrivilegeEscalation: &allowPrivilegeEscalation,
							},
						},
					},
				},
			},
		},
	}
}

// sensorCapabilities returns the capabilities for the sensor containers based on GKE configuration.
func (n *NodeSensor) sensorCapabilities(initContainer bool) *corev1.Capabilities {
	if n.cfg.NodeSensor.GKE.Enabled != nil && *n.cfg.NodeSensor.GKE.Enabled {
		if initContainer {
			return &corev1.Capabilities{
				Add: []corev1.Capability{
					"SYS_ADMIN",
					"SYS_PTRACE",
					"SYS_CHROOT",
					"DAC_READ_SEARCH",
				},
			}
		}
		return &corev1.Capabilities{
			Add: []corev1.Capability{
				"SYS_ADMIN",
				"SETGID",
				"SETUID",
				"SYS_PTRACE",
				"SYS_CHROOT",
				"DAC_OVERRIDE",
				"SETPCAP",
				"DAC_READ_SEARCH",
				"BPF",
				"PERFMON",
				"SYS_RESOURCE",
				"NET_RAW",
				"CHOWN",
				"NET_ADMIN",
			},
		}
	}
	return nil
}

// dsAutoPilotDeployAllowlistLabel returns GKE Autopilot allowlist labels for deployment DaemonSet
func (n *NodeSensor) dsAutoPilotDeployAllowlistLabel() map[string]string {
	if n.cfg.NodeSensor.GKE.Enabled != nil && *n.cfg.NodeSensor.GKE.Enabled && n.cfg.NodeSensor.GKE.DeployAllowListVersion != nil {
		return map[string]string{
			pkgcommon.GKEAutoPilotAllowListLabelKey: fmt.Sprintf("%s-%s", pkgcommon.GKEAutoPilotDeployDSAllowlistPrefix, *n.cfg.NodeSensor.GKE.DeployAllowListVersion),
		}
	}
	return nil
}

// dsAutoPilotCleanupAllowlistLabel returns GKE Autopilot allowlist labels for cleanup DaemonSet
func (n *NodeSensor) dsAutoPilotCleanupAllowlistLabel() map[string]string {
	if n.cfg.NodeSensor.GKE.Enabled != nil && *n.cfg.NodeSensor.GKE.Enabled && n.cfg.NodeSensor.GKE.CleanupAllowListVersion != nil {
		return map[string]string{
			pkgcommon.GKEAutoPilotAllowListLabelKey: fmt.Sprintf("%s-%s", pkgcommon.GKEAutoPilotCleanupAllowlistPrefix, *n.cfg.NodeSensor.GKE.CleanupAllowListVersion),
		}
	}
	return nil
}

// dsManageAutoPilotLabels merges autopilot labels with CR labels
func (n *NodeSensor) dsManageAutoPilotLabels(dsType string, dsName string, componentName string, labelFunc func() map[string]string) map[string]string {
	dsLabels := pkgcommon.CRLabels(dsType, dsName, componentName)
	// Add the "app" label for DaemonSet selector matching
	dsLabels["app"] = dsName
	autoPilotLabel := labelFunc()
	if autoPilotLabel != nil {
		maps.Copy(dsLabels, autoPilotLabel)
	}
	return dsLabels
}

// initContainerResources returns resource requirements for init containers
func (n *NodeSensor) initContainerResources() corev1.ResourceRequirements {
	if n.cfg.NodeSensor.SensorResources != (falconv1alpha1.FalconClusterGuardResources{}) || (n.cfg.NodeSensor.GKE.Enabled != nil && *n.cfg.NodeSensor.GKE.Enabled) {
		return corev1.ResourceRequirements{
			Limits: corev1.ResourceList{
				corev1.ResourceCPU:              resource.MustParse("10m"),
				corev1.ResourceEphemeralStorage: resource.MustParse("100Mi"),
				corev1.ResourceMemory:           resource.MustParse("50Mi"),
			},
			Requests: corev1.ResourceList{
				corev1.ResourceCPU:              resource.MustParse("10m"),
				corev1.ResourceEphemeralStorage: resource.MustParse("100Mi"),
				corev1.ResourceMemory:           resource.MustParse("50Mi"),
			},
		}
	}
	return corev1.ResourceRequirements{}
}

// dsResources returns resource requirements for the main container
func (n *NodeSensor) dsResources() (corev1.ResourceRequirements, error) {
	nodeSpec := n.cfg.NodeSensor
	limitResources := corev1.ResourceList{}
	requestsResources := corev1.ResourceList{}

	// Set GKE defaults if enabled
	if nodeSpec.GKE.Enabled != nil && *nodeSpec.GKE.Enabled {
		limitResources = corev1.ResourceList{
			corev1.ResourceCPU:              resource.MustParse("750m"),
			corev1.ResourceMemory:           resource.MustParse("1.5Gi"),
			corev1.ResourceEphemeralStorage: resource.MustParse("100Mi"),
		}
		requestsResources = corev1.ResourceList{
			corev1.ResourceCPU:              resource.MustParse("750m"),
			corev1.ResourceMemory:           resource.MustParse("1.5Gi"),
			corev1.ResourceEphemeralStorage: resource.MustParse("100Mi"),
		}
	}

	// Override with user-specified values
	if err := setQuantities(limitResources, "nodeSensor.resources.limits", nodeSpec.SensorResources.Limits); err != nil {
		return corev1.ResourceRequirements{}, err
	}
	if err := setQuantities(requestsResources, "nodeSensor.resources.requests", nodeSpec.SensorResources.Requests); err != nil {
		return corev1.ResourceRequirements{}, err
	}

	return corev1.ResourceRequirements{
		Limits:   limitResources,
		Requests: requestsResources,
	}, nil
}

// setQuantities parses each value set in values into list, naming the field under path in any error.
func setQuantities(list corev1.ResourceList, path string, values falconv1alpha1.FalconClusterGuardResourceList) error {
	for _, v := range []struct {
		name  corev1.ResourceName
		value string
	}{
		{corev1.ResourceCPU, values.CPU},
		{corev1.ResourceMemory, values.Memory},
		{corev1.ResourceEphemeralStorage, values.EphemeralStorage},
	} {
		if v.value == "" {
			continue
		}
		quantity, err := resource.ParseQuantity(v.value)
		if err != nil {
			return fmt.Errorf("invalid %s.%s %q: %w", path, v.name, v.value, err)
		}
		list[v.name] = quantity
	}
	return nil
}

// isInitReadOnlyRootFilesystem returns whether init container should have read-only root filesystem
func (n *NodeSensor) isInitReadOnlyRootFilesystem() *bool {
	readOnly := false
	return &readOnly
}

func (n *NodeSensor) reconcileDaemonSet(ctx context.Context) error {
	ds, err := n.daemonSet()
	if err != nil {
		return err
	}

	// Apply Kubernetes-equivalent defaults for RollingUpdate fields that are left nil
	// when the user does not configure them, so the desired spec matches the live object.
	if ds.Spec.UpdateStrategy.RollingUpdate != nil {
		ru := ds.Spec.UpdateStrategy.RollingUpdate
		if ru.MaxUnavailable == nil {
			v := intstr.FromInt32(1)
			ru.MaxUnavailable = &v
		}
		if ru.MaxSurge == nil {
			v := intstr.FromInt32(0)
			ru.MaxSurge = &v
		}
	}

	// Inject operator proxy env vars into the desired spec containers before create/update.
	if len(proxy.ReadProxyVarsFromEnv()) > 0 {
		for i, container := range ds.Spec.Template.Spec.Containers {
			ds.Spec.Template.Spec.Containers[i].Env = append(container.Env, proxy.ReadProxyVarsFromEnv()...)
		}
	}

	existing := &appsv1.DaemonSet{}
	found, err := k8sutils.GetOrCreate(ctx, n.r, n.cfg.Request, n.cfg.Owner, n.cfg.Status, ds, existing,
		types.NamespacedName{Name: pkgcommon.ClusterGuardNodeSensorDaemonSetName, Namespace: n.cfg.InstallNamespace},
		"Failed to get FalconClusterGuard sensor DaemonSet")
	if !found || err != nil {
		return err
	}

	err = retry.RetryOnConflict(retry.DefaultRetry, func() error {
		if err := pkgcommon.GetNamespacedObject(ctx, n.r, n.r.GetK8sReader(),
			types.NamespacedName{Name: pkgcommon.ClusterGuardNodeSensorDaemonSetName, Namespace: n.cfg.InstallNamespace},
			existing); err != nil {
			return err
		}

		updated := false

		// UpdateStrategy
		if !equality.Semantic.DeepEqual(ds.Spec.UpdateStrategy, existing.Spec.UpdateStrategy) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: UpdateStrategy changed",
				"old", existing.Spec.UpdateStrategy,
				"new", ds.Spec.UpdateStrategy)
			existing.Spec.UpdateStrategy = ds.Spec.UpdateStrategy
			updated = true
		}

		// Volumes
		if !equality.Semantic.DeepEqual(ds.Spec.Template.Spec.Volumes, existing.Spec.Template.Spec.Volumes) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Volumes changed")
			existing.Spec.Template.Spec.Volumes = ds.Spec.Template.Spec.Volumes
			updated = true
		}

		// NodeAffinity
		if ds.Spec.Template.Spec.Affinity != nil {
			if existing.Spec.Template.Spec.Affinity == nil {
				existing.Spec.Template.Spec.Affinity = &corev1.Affinity{}
			}
			if !equality.Semantic.DeepEqual(ds.Spec.Template.Spec.Affinity.NodeAffinity, existing.Spec.Template.Spec.Affinity.NodeAffinity) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: NodeAffinity changed",
					"old", existing.Spec.Template.Spec.Affinity.NodeAffinity,
					"new", ds.Spec.Template.Spec.Affinity.NodeAffinity)
				existing.Spec.Template.Spec.Affinity.NodeAffinity = ds.Spec.Template.Spec.Affinity.NodeAffinity
				updated = true
			}
		}

		// Tolerations (merge: spec is authoritative; preserve existing tolerations not in spec)
		mergedTolerations := ds.Spec.Template.Spec.Tolerations
		for _, existingTol := range existing.Spec.Template.Spec.Tolerations {
			found := false
			for _, specTol := range ds.Spec.Template.Spec.Tolerations {
				if existingTol.Key == specTol.Key && existingTol.Effect == specTol.Effect {
					found = true
					break
				}
			}
			if !found {
				mergedTolerations = append(mergedTolerations, existingTol)
			}
		}
		if !equality.Semantic.DeepEqual(existing.Spec.Template.Spec.Tolerations, mergedTolerations) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Tolerations changed",
				"old", existing.Spec.Template.Spec.Tolerations,
				"new", mergedTolerations)
			existing.Spec.Template.Spec.Tolerations = mergedTolerations
			updated = true
		}

		// TerminationGracePeriodSeconds
		if !equality.Semantic.DeepEqual(ds.Spec.Template.Spec.TerminationGracePeriodSeconds, existing.Spec.Template.Spec.TerminationGracePeriodSeconds) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: TerminationGracePeriodSeconds changed",
				"old", existing.Spec.Template.Spec.TerminationGracePeriodSeconds,
				"new", ds.Spec.Template.Spec.TerminationGracePeriodSeconds)
			existing.Spec.Template.Spec.TerminationGracePeriodSeconds = ds.Spec.Template.Spec.TerminationGracePeriodSeconds
			updated = true
		}

		// PriorityClassName
		if ds.Spec.Template.Spec.PriorityClassName != existing.Spec.Template.Spec.PriorityClassName {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: PriorityClassName changed",
				"old", existing.Spec.Template.Spec.PriorityClassName,
				"new", ds.Spec.Template.Spec.PriorityClassName)
			existing.Spec.Template.Spec.PriorityClassName = ds.Spec.Template.Spec.PriorityClassName
			updated = true
		}

		// DNSConfig
		if !equality.Semantic.DeepEqual(ds.Spec.Template.Spec.DNSConfig, existing.Spec.Template.Spec.DNSConfig) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: DNSConfig changed",
				"old", existing.Spec.Template.Spec.DNSConfig,
				"new", ds.Spec.Template.Spec.DNSConfig)
			existing.Spec.Template.Spec.DNSConfig = ds.Spec.Template.Spec.DNSConfig
			updated = true
		}

		// Pod template labels (GKE Autopilot allowlist labels and standard CR labels)
		if !equality.Semantic.DeepEqual(ds.Spec.Template.Labels, existing.Spec.Template.Labels) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: pod template labels changed")
			existing.Spec.Template.Labels = ds.Spec.Template.Labels
			updated = true
		}

		// Pod template annotations (includes checksum/config for ConfigMap-triggered rerollout)
		if !equality.Semantic.DeepEqual(ds.Spec.Template.Annotations, existing.Spec.Template.Annotations) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: pod template annotations changed")
			existing.Spec.Template.Annotations = ds.Spec.Template.Annotations
			updated = true
		}

		// InitContainers: per-field checks
		if len(ds.Spec.Template.Spec.InitContainers) > 0 && len(existing.Spec.Template.Spec.InitContainers) > 0 {
			specInit := ds.Spec.Template.Spec.InitContainers[0]
			existingInit := &existing.Spec.Template.Spec.InitContainers[0]
			if existingInit.Image != specInit.Image {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: InitContainer image changed",
					"old", existingInit.Image, "new", specInit.Image)
				existingInit.Image = specInit.Image
				updated = true
			}
			if !equality.Semantic.DeepEqual(existingInit.VolumeMounts, specInit.VolumeMounts) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: InitContainer VolumeMounts changed")
				existingInit.VolumeMounts = specInit.VolumeMounts
				updated = true
			}
			if !equality.Semantic.DeepEqual(existingInit.Env, specInit.Env) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: InitContainer Env changed")
				existingInit.Env = specInit.Env
				updated = true
			}
			if !equality.Semantic.DeepEqual(existingInit.Args, specInit.Args) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: InitContainer Args changed")
				existingInit.Args = specInit.Args
				updated = true
			}
			if existingInit.SecurityContext != nil && specInit.SecurityContext != nil &&
				!equality.Semantic.DeepEqual(existingInit.SecurityContext.Capabilities, specInit.SecurityContext.Capabilities) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: InitContainer Capabilities changed")
				existingInit.SecurityContext.Capabilities = specInit.SecurityContext.Capabilities
				updated = true
			}
			if !equality.Semantic.DeepEqual(existingInit.Resources, specInit.Resources) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: InitContainer Resources changed",
					"old", existingInit.Resources, "new", specInit.Resources)
				existingInit.Resources = specInit.Resources
				updated = true
			}
		} else if !equality.Semantic.DeepEqual(ds.Spec.Template.Spec.InitContainers, existing.Spec.Template.Spec.InitContainers) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: InitContainers changed")
			existing.Spec.Template.Spec.InitContainers = ds.Spec.Template.Spec.InitContainers
			updated = true
		}

		// Containers: per-field checks
		if len(ds.Spec.Template.Spec.Containers) > 0 && len(existing.Spec.Template.Spec.Containers) > 0 {
			specC := ds.Spec.Template.Spec.Containers[0]
			existingC := &existing.Spec.Template.Spec.Containers[0]
			if existingC.Image != specC.Image {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Container image changed",
					"old", existingC.Image, "new", specC.Image)
				existingC.Image = specC.Image
				updated = true
			}
			if !equality.Semantic.DeepEqual(existingC.VolumeMounts, specC.VolumeMounts) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Container VolumeMounts changed")
				existingC.VolumeMounts = specC.VolumeMounts
				updated = true
			}
			if !equality.Semantic.DeepEqual(existingC.Ports, specC.Ports) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Container Ports changed",
					"old", existingC.Ports, "new", specC.Ports)
				existingC.Ports = specC.Ports
				updated = true
			}
			if !equality.Semantic.DeepEqual(existingC.Resources, specC.Resources) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Container Resources changed",
					"old", existingC.Resources, "new", specC.Resources)
				existingC.Resources = specC.Resources
				updated = true
			}
			if !equality.Semantic.DeepEqual(existingC.Env, specC.Env) {
				// Merge existing proxy env vars from the cluster into the spec env before comparing,
				// to avoid overwriting proxy vars that were injected by the operator environment.
				mergedEnv := pkgcommon.MergeEnvVars(specC.Env, existingC.Env, pkgcommon.ProxyEnvNamesWithLowerCase())
				if !equality.Semantic.DeepEqual(existingC.Env, mergedEnv) {
					n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Container Env changed")
					existingC.Env = mergedEnv
					updated = true
				}
			}
			if existingC.SecurityContext != nil && specC.SecurityContext != nil &&
				!equality.Semantic.DeepEqual(existingC.SecurityContext.Capabilities, specC.SecurityContext.Capabilities) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Container Capabilities changed")
				existingC.SecurityContext.Capabilities = specC.SecurityContext.Capabilities
				updated = true
			}
			if !equality.Semantic.DeepEqual(existingC.EnvFrom, specC.EnvFrom) {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Container EnvFrom changed")
				existingC.EnvFrom = specC.EnvFrom
				updated = true
			}
		} else if !equality.Semantic.DeepEqual(ds.Spec.Template.Spec.Containers, existing.Spec.Template.Spec.Containers) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Containers changed")
			existing.Spec.Template.Spec.Containers = ds.Spec.Template.Spec.Containers
			updated = true
		}

		// Reconcile proxy env vars: append any new proxy vars from the operator environment,
		// and update the values of any existing proxy vars that have changed.
		if len(proxy.ReadProxyVarsFromEnv()) > 0 {
			for i, container := range existing.Spec.Template.Spec.Containers {
				newEnv := pkgcommon.AppendUniqueEnvVars(container.Env, proxy.ReadProxyVarsFromEnv())
				updatedEnv := pkgcommon.UpdateEnvVars(container.Env, proxy.ReadProxyVarsFromEnv())
				if !equality.Semantic.DeepEqual(existing.Spec.Template.Spec.Containers[i].Env, newEnv) {
					existing.Spec.Template.Spec.Containers[i].Env = newEnv
					updated = true
				}
				if !equality.Semantic.DeepEqual(existing.Spec.Template.Spec.Containers[i].Env, updatedEnv) {
					existing.Spec.Template.Spec.Containers[i].Env = updatedEnv
					updated = true
				}
			}
			if updated {
				n.r.GetLog().V(1).Info("Updating FalconClusterGuard sensor DaemonSet: Proxy env vars changed")
			}
		}

		if updated {
			existing.SetGroupVersionKind(appsv1.SchemeGroupVersion.WithKind("DaemonSet"))
			return k8sutils.Update(n.r, ctx, n.cfg.Request, n.r.GetLog(), n.cfg.Owner, n.cfg.Status, existing)
		}
		return nil
	})
	if err != nil {
		n.r.GetLog().Error(err, "Failed to update FalconClusterGuard sensor DaemonSet after retries")
		return err
	}
	return nil
}

func (n *NodeSensor) reconcileCleanupServiceAccount(ctx context.Context) error {
	sa := n.cleanupServiceAccount()
	_, err := k8sutils.GetOrCreate(ctx, n.r, n.cfg.Request, n.cfg.Owner, n.cfg.Status, sa, &corev1.ServiceAccount{},
		types.NamespacedName{Name: pkgcommon.ClusterGuardNodeSensorCleanupServiceAccountName, Namespace: n.cfg.InstallNamespace},
		"Failed to get FalconClusterGuard sensor cleanup ServiceAccount")
	return err
}

func (n *NodeSensor) reconcileCleanupDaemonSet(ctx context.Context) error {
	ds := n.cleanupDaemonSet()
	existing := &appsv1.DaemonSet{}
	found, err := k8sutils.GetOrCreate(ctx, n.r, n.cfg.Request, n.cfg.Owner, n.cfg.Status, ds, existing,
		types.NamespacedName{Name: pkgcommon.ClusterGuardNodeSensorCleanupDaemonSetName, Namespace: n.cfg.InstallNamespace},
		"Failed to get FalconClusterGuard sensor cleanup DaemonSet")
	if !found || err != nil {
		return err
	}

	updated := false

	// InitContainers: per-field checks
	if len(ds.Spec.Template.Spec.InitContainers) > 0 && len(existing.Spec.Template.Spec.InitContainers) > 0 {
		specInit := ds.Spec.Template.Spec.InitContainers[0]
		existingInit := &existing.Spec.Template.Spec.InitContainers[0]
		if existingInit.Image != specInit.Image {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard cleanup DaemonSet: InitContainer image changed",
				"old", existingInit.Image, "new", specInit.Image)
			existingInit.Image = specInit.Image
			updated = true
		}
		if !equality.Semantic.DeepEqual(existingInit.Args, specInit.Args) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard cleanup DaemonSet: InitContainer Args changed")
			existingInit.Args = specInit.Args
			updated = true
		}
		if existingInit.SecurityContext != nil && specInit.SecurityContext != nil &&
			!equality.Semantic.DeepEqual(existingInit.SecurityContext.Capabilities, specInit.SecurityContext.Capabilities) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard cleanup DaemonSet: InitContainer Capabilities changed")
			existingInit.SecurityContext.Capabilities = specInit.SecurityContext.Capabilities
			updated = true
		}
	} else if !equality.Semantic.DeepEqual(ds.Spec.Template.Spec.InitContainers, existing.Spec.Template.Spec.InitContainers) {
		n.r.GetLog().V(1).Info("Updating FalconClusterGuard cleanup DaemonSet: InitContainers changed")
		existing.Spec.Template.Spec.InitContainers = ds.Spec.Template.Spec.InitContainers
		updated = true
	}

	// Containers: per-field checks
	if len(ds.Spec.Template.Spec.Containers) > 0 && len(existing.Spec.Template.Spec.Containers) > 0 {
		specC := ds.Spec.Template.Spec.Containers[0]
		existingC := &existing.Spec.Template.Spec.Containers[0]
		if existingC.Image != specC.Image {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard cleanup DaemonSet: Container image changed",
				"old", existingC.Image, "new", specC.Image)
			existingC.Image = specC.Image
			updated = true
		}
		if existingC.SecurityContext != nil && specC.SecurityContext != nil &&
			!equality.Semantic.DeepEqual(existingC.SecurityContext.Capabilities, specC.SecurityContext.Capabilities) {
			n.r.GetLog().V(1).Info("Updating FalconClusterGuard cleanup DaemonSet: Container Capabilities changed")
			existingC.SecurityContext.Capabilities = specC.SecurityContext.Capabilities
			updated = true
		}
	} else if !equality.Semantic.DeepEqual(ds.Spec.Template.Spec.Containers, existing.Spec.Template.Spec.Containers) {
		n.r.GetLog().V(1).Info("Updating FalconClusterGuard cleanup DaemonSet: Containers changed")
		existing.Spec.Template.Spec.Containers = ds.Spec.Template.Spec.Containers
		updated = true
	}

	if updated {
		existing.SetGroupVersionKind(appsv1.SchemeGroupVersion.WithKind("DaemonSet"))
		return k8sutils.Update(n.r, ctx, n.cfg.Request, n.r.GetLog(), n.cfg.Owner, n.cfg.Status, existing)
	}
	return nil
}
