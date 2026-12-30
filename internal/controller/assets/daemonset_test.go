package assets

import (
	"fmt"
	"maps"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/google/go-cmp/cmp"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

func TestGetTermGracePeriod(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}
	falconNode.Spec.FalconAPI = nil

	want := int64(10)
	got := getTermGracePeriod(&falconNode)
	if diff := cmp.Diff(&want, got); diff != "" {
		t.Errorf("getTermGracePeriod() mismatch (-want +got): %s", diff)
	}

	falconNode.Spec.Node.TerminationGracePeriod = want
	got = getTermGracePeriod(&falconNode)
	if diff := cmp.Diff(&want, got); diff != "" {
		t.Errorf("getTermGracePeriod() mismatch (-want +got): %s", diff)
	}
}

func TestNodeAffinity(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}

	got := nodeAffinity(&falconNode)
	want := &corev1.Affinity{}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("nodeAffinity() mismatch (-want +got): %s", diff)
	}

	testAffinity := &corev1.NodeAffinity{
		RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
			NodeSelectorTerms: []corev1.NodeSelectorTerm{
				{
					MatchExpressions: []corev1.NodeSelectorRequirement{
						{
							Key:      "kubernetes.io/arch",
							Operator: corev1.NodeSelectorOpIn,
							Values:   []string{"amd64", "arm64"},
						},
					},
				},
			},
		},
	}

	falconNode.Spec.Node.NodeAffinity = *testAffinity
	want = &corev1.Affinity{NodeAffinity: testAffinity}

	got = nodeAffinity(&falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("nodeAffinity() mismatch (-want +got): %s", diff)
	}
}

func TestPullSecrets(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}

	want := []corev1.LocalObjectReference{
		{
			Name: common.FalconPullSecretName,
		},
	}

	got := pullSecrets(&falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("PullSecrets() mismatch (-want +got): %s", diff)
	}

	want = []corev1.LocalObjectReference{
		{
			Name: "testSecretName",
		},
	}

	falconNode.Spec.Node.Image = "testImageName"
	falconNode.Spec.Node.ImagePullSecrets = want

	got = pullSecrets(&falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("PullSecrets() mismatch (-want +got): %s", diff)
	}
}

func TestDsUpdateStrategy(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}

	// Test OnDelete return value
	falconNode.Spec.Node.DSUpdateStrategy.Type = "OnDelete"
	got := dsUpdateStrategy(&falconNode)
	want := appsv1.DaemonSetUpdateStrategy{Type: appsv1.OnDeleteDaemonSetStrategyType}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("dsUpdateStrategy() mismatch (-want +got): %s", diff)
	}

	// Test RollingUpdate return value
	want = appsv1.DaemonSetUpdateStrategy{
		Type: appsv1.RollingUpdateDaemonSetStrategyType,
		RollingUpdate: &appsv1.RollingUpdateDaemonSet{
			MaxSurge: &intstr.IntOrString{
				Type:   intstr.Int,
				IntVal: 1,
			},
			MaxUnavailable: &intstr.IntOrString{
				Type:   intstr.Int,
				IntVal: 1,
			},
		},
	}

	falconNode.Spec.Node.DSUpdateStrategy.Type = appsv1.RollingUpdateDaemonSetStrategyType
	falconNode.Spec.Node.DSUpdateStrategy.RollingUpdate.MaxUnavailable = &intstr.IntOrString{Type: intstr.Int, IntVal: 1}
	falconNode.Spec.Node.DSUpdateStrategy.RollingUpdate.MaxSurge = &intstr.IntOrString{Type: intstr.Int, IntVal: 1}

	got = dsUpdateStrategy(&falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("dsUpdateStrategy() mismatch (-want +got): %s", diff)
	}
}

func TestSensorCapabilities(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}
	enabled := true

	// Check default return value when GKE is not enabled
	got := sensorCapabilities(&falconNode, false)
	wantNil := (*corev1.Capabilities)(nil)
	if diff := cmp.Diff(wantNil, got); diff != "" {
		t.Errorf("sensorCapabilities() mismatch (-want +got): %s", diff)
	}

	// Check return value when GKE is enabled
	falconNode.Spec.Node.GKE.Enabled = &enabled
	got = sensorCapabilities(&falconNode, false)
	want := &corev1.Capabilities{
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

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("sensorCapabilities() mismatch (-want +got): %s", diff)
	}

	// check if initContainer is enabled
	got = sensorCapabilities(&falconNode, true)
	want = &corev1.Capabilities{
		Add: []corev1.Capability{
			"SYS_ADMIN",
			"SYS_PTRACE",
			"SYS_CHROOT",
			"DAC_READ_SEARCH",
		},
	}

	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("sensorCapabilities() mismatch (-want +got): %s", diff)
	}
}

func TestGKEManageAutoPilotLabels(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}
	gkeEnabled := true
	dsType := "testType"
	dsName := "testName"
	deployAllowlistVersion := "v1.0.0"
	cleanupAllowlistVersion := "v1.0.0"

	falconNode.Spec.Node.GKE.Enabled = &gkeEnabled
	falconNode.Spec.Node.GKE.DeployAllowListVersion = &deployAllowlistVersion
	falconNode.Spec.Node.GKE.CleanupAllowListVersion = &cleanupAllowlistVersion

	commonLabels := common.CRLabels(dsType, dsName, common.FalconKernelSensor)

	want := map[string]string{
		common.GKEAutoPilotAllowListLabelKey: fmt.Sprintf("%s-%s", common.GKEAutoPilotDeployDSAllowlistPrefix, deployAllowlistVersion),
	}

	maps.Copy(want, commonLabels)

	got := dsManageAutoPilotLabels(dsType, dsName, dsAutoPilotDeployAllowlistLabel, &falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("dsAutoPilotDeployAllowlistLabel() mismatch with Autopilot Enabled (-want +got): %s", diff)
	}

	want = map[string]string{
		common.GKEAutoPilotAllowListLabelKey: fmt.Sprintf("%s-%s", common.GKEAutoPilotCleanupAllowlistPrefix, cleanupAllowlistVersion),
	}

	maps.Copy(want, commonLabels)

	got = dsManageAutoPilotLabels(dsType, dsName, dsAutoPilotCleanupAllowlistLabel, &falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("dsAutoPilotCleanupAllowlistLabel() mismatch with Autopilot Enabled (-want +got): %s", diff)
	}

	gkeEnabled = false
	want = commonLabels

	got = dsManageAutoPilotLabels(dsType, dsName, dsAutoPilotDeployAllowlistLabel, &falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("dsAutoPilotDeployAllowlistLabel() mismatch with Autopilot Disabled (-want +got): %s", diff)
	}

	got = dsManageAutoPilotLabels(dsType, dsName, dsAutoPilotCleanupAllowlistLabel, &falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("dsAutoPilotCleanupAllowlistLabel() mismatch with Autopilot Disabled (-want +got): %s", diff)
	}
}

func TestDaemonsetConfigMapName(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}
	falconNode.Name = "test-name"
	autopilot := false
	falconNode.Spec.Node.GKE.Enabled = &autopilot

	want := falconNode.Name + "-config"
	got := DaemonsetConfigMapName(&falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("DaemonsetConfigMapName() mismatch with Autopilot Disabled (-want +got): %s", diff)
	}

	autopilot = true
	want = common.GKEAutoPilotConfigMapName
	got = DaemonsetConfigMapName(&falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("DaemonsetConfigMapName() mismatch with Autopilot Enabled (-want +got): %s", diff)
	}
}

func TestDaemonsetSecretName(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}
	falconNode.Name = "test-name"
	autopilot := false
	falconNode.Spec.Node.GKE.Enabled = &autopilot

	if got, want := DaemonsetSecretName(&falconNode), "test-name-config-secret"; got != want {
		t.Errorf("DaemonsetSecretName() with Autopilot disabled = %q, want %q", got, want)
	}

	// The GKE Autopilot WorkloadAllowlist lists the Secret the falcon-sensor Helm chart names, not one derived from the
	// ConfigMap.
	autopilot = true
	if got, want := DaemonsetSecretName(&falconNode), "falcon-node-sensor-secret"; got != want {
		t.Errorf("DaemonsetSecretName() with Autopilot enabled = %q, want %q", got, want)
	}
}

// Catches: the Autopilot sensor container loading a Secret the WorkloadAllowlist does not list, or more envFrom
// sources than the ConfigMap and the Secret the falcon-sensor Helm chart loads.
func TestDaemonset_AutopilotLoadsTheAllowlistedConfigMapAndSecret(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}
	falconNode.Name = "test"
	autopilot := true
	falconNode.Spec.Node.GKE.Enabled = &autopilot

	ds := Daemonset("test-DaemonSet", "testImage", "sa", &falconNode)
	got := ds.Spec.Template.Spec.Containers[0].EnvFrom
	want := []corev1.EnvFromSource{
		{ConfigMapRef: &corev1.ConfigMapEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "falcon-node-sensor-config"}}},
		{SecretRef: &corev1.SecretEnvSource{LocalObjectReference: corev1.LocalObjectReference{Name: "falcon-node-sensor-secret"}}},
	}
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("sensor container envFrom mismatch (-want +got): %s", diff)
	}
}

func TestDaemonset(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}
	falconNode.Namespace = "falcon-system"
	falconNode.Name = "test"
	image := "testImage"
	dsName := "test-DaemonSet"
	falconNode.Spec.Node.Tolerations = &[]corev1.Toleration{
		{
			Key:      "node-role.kubernetes.io/master",
			Operator: "Exists",
			Effect:   "NoSchedule",
		},
		{
			Key:      "node-role.kubernetes.io/control-plane",
			Operator: "Exists",
			Effect:   "NoSchedule",
		},
		{
			Key:      "node-role.kubernetes.io/infra",
			Operator: "Exists",
			Effect:   "NoSchedule",
		},
	}
	autopilot := false
	falconNode.Spec.Node.GKE.Enabled = &autopilot
	dsType := "daemonset"
	privileged := true
	escalation := true
	readOnlyFSDisabled := false
	hostpid := true
	hostnetwork := true
	hostipc := true
	runAsRoot := int64(0)
	pathTypeUnset := corev1.HostPathUnset
	dnsPolicy := corev1.DNSClusterFirstWithHostNet
	fsGroup := int64(nobodyGroup)
	podSecuityContext := corev1.PodSecurityContext{
		FSGroup: &fsGroup,
	}

	want := &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dsName,
			Namespace: falconNode.Spec.InstallNamespace,
			Labels:    common.CRLabels(dsType, dsName, common.FalconKernelSensor),
		},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: common.CRLabels(dsType, dsName, common.FalconKernelSensor),
			},
			UpdateStrategy: dsUpdateStrategy(&falconNode),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      dsManageAutoPilotLabels(dsType, dsName, dsAutoPilotDeployAllowlistLabel, &falconNode),
					Annotations: map[string]string{"sensor.falcon-system.crowdstrike.com/injection": "disabled"},
				},
				Spec: corev1.PodSpec{
					// NodeSelector is set to linux until windows containers are supported for the Falcon sensor
					NodeSelector:                  common.NodeSelector,
					Affinity:                      nodeAffinity(&falconNode),
					Tolerations:                   *falconNode.Spec.Node.Tolerations,
					HostPID:                       hostpid,
					HostIPC:                       hostipc,
					HostNetwork:                   hostnetwork,
					DNSPolicy:                     dnsPolicy,
					SecurityContext:               &podSecuityContext,
					TerminationGracePeriodSeconds: getTermGracePeriod(&falconNode),
					ImagePullSecrets:              pullSecrets(&falconNode),
					InitContainers: []corev1.Container{
						{
							Name:      "init-falconstore",
							Image:     image,
							Command:   common.FalconShellCommand,
							Args:      common.InitContainerArgs(),
							Resources: initContainerResources(&falconNode),
							SecurityContext: &corev1.SecurityContext{
								Privileged:               &privileged,
								RunAsUser:                &runAsRoot,
								ReadOnlyRootFilesystem:   isInitReadOnlyRootFilesystem(&falconNode),
								AllowPrivilegeEscalation: &escalation,
							},
							Env: []corev1.EnvVar{
								{
									Name: "POD_NODE_NAME",
									ValueFrom: &corev1.EnvVarSource{
										FieldRef: &corev1.ObjectFieldSelector{
											APIVersion: "v1",
											FieldPath:  "spec.nodeName",
										},
									},
								},
							},
						},
					},
					ServiceAccountName: common.NodeServiceAccountName,
					Containers: []corev1.Container{
						{
							SecurityContext: &corev1.SecurityContext{
								Privileged:               &privileged,
								RunAsUser:                &runAsRoot,
								ReadOnlyRootFilesystem:   &readOnlyFSDisabled,
								AllowPrivilegeEscalation: &escalation,
							},
							Name:            "falcon-node-sensor",
							Image:           image,
							ImagePullPolicy: falconNode.Spec.Node.ImagePullPolicy,
							Env: []corev1.EnvVar{
								{
									Name: "POD_NODE_NAME",
									ValueFrom: &corev1.EnvVarSource{
										FieldRef: &corev1.ObjectFieldSelector{
											APIVersion: "v1",
											FieldPath:  "spec.nodeName",
										},
									},
								},
							},
							EnvFrom: []corev1.EnvFromSource{
								{
									ConfigMapRef: &corev1.ConfigMapEnvSource{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: DaemonsetConfigMapName(&falconNode),
										},
									},
								},
								{
									SecretRef: &corev1.SecretEnvSource{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: common.SensitiveSecretName(DaemonsetConfigMapName(&falconNode)),
										},
									},
								},
							},
							VolumeMounts: []corev1.VolumeMount{
								{
									Name:      "falconstore",
									MountPath: common.FalconStoreFile,
								},
								{
									Name:      "cs-config",
									MountPath: common.FalconConfigDir,
								},
							},
							Resources: dsResources(&falconNode),
						},
					},
					Volumes: []corev1.Volume{
						{
							Name: "falconstore",
							VolumeSource: corev1.VolumeSource{
								HostPath: &corev1.HostPathVolumeSource{
									Path: common.FalconStoreFile,
									Type: &pathTypeUnset,
								},
							},
						},
						{
							Name: "cs-config",
							VolumeSource: corev1.VolumeSource{
								HostPath: &corev1.HostPathVolumeSource{
									Path: common.FalconConfigDir,
									Type: &pathTypeUnset,
								},
							},
						},
					},
				},
			},
		},
	}

	got := Daemonset(dsName, image, common.NodeServiceAccountName, &falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Daemonset() mismatch (-want +got): %s", diff)
	}
}

func TestRemoveNodeDirDaemonset(t *testing.T) {
	falconNode := falconv1alpha1.FalconNodeSensor{}
	falconNode.Namespace = "falcon-system"
	falconNode.Name = "test"
	image := "testImage"
	dsName := "test-DaemonSet"
	falconNode.Spec.Node.Tolerations = &[]corev1.Toleration{
		{
			Key:      "node-role.kubernetes.io/master",
			Operator: "Exists",
			Effect:   "NoSchedule",
		},
		{
			Key:      "node-role.kubernetes.io/control-plane",
			Operator: "Exists",
			Effect:   "NoSchedule",
		},
		{
			Key:      "node-role.kubernetes.io/infra",
			Operator: "Exists",
			Effect:   "NoSchedule",
		},
	}

	dsType := "cleanup"
	privileged := true
	nonPrivileged := false
	escalation := true
	allowEscalation := false
	readOnlyFSEnabled := true
	hostpid := true
	runAsRoot := int64(0)
	autopilot := false
	falconNode.Spec.Node.GKE.Enabled = &autopilot

	want := &appsv1.DaemonSet{
		ObjectMeta: metav1.ObjectMeta{
			Name:      dsName,
			Namespace: falconNode.Spec.InstallNamespace,
			Labels:    common.CRLabels(dsType, dsName, common.FalconKernelSensor),
		},
		Spec: appsv1.DaemonSetSpec{
			Selector: &metav1.LabelSelector{
				MatchLabels: common.CRLabels(dsType, dsName, common.FalconKernelSensor),
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels:      dsManageAutoPilotLabels(dsType, dsName, dsAutoPilotCleanupAllowlistLabel, &falconNode),
					Annotations: map[string]string{common.FalconContainerInjection: "disabled"},
				},
				Spec: corev1.PodSpec{
					// NodeSelector is set to linux until windows containers are supported for the Falcon sensor
					NodeSelector:                  common.NodeSelector,
					Affinity:                      nodeAffinity(&falconNode),
					Tolerations:                   *falconNode.Spec.Node.Tolerations,
					HostPID:                       hostpid,
					TerminationGracePeriodSeconds: getTermGracePeriod(&falconNode),
					ImagePullSecrets:              pullSecrets(&falconNode),
					InitContainers: []corev1.Container{
						{
							Name:      "cleanup-opt-crowdstrike",
							Image:     image,
							Command:   common.FalconShellCommand,
							Args:      common.InitCleanupArgs(),
							Resources: initContainerResources(&falconNode),
							SecurityContext: &corev1.SecurityContext{
								Privileged:               &privileged,
								RunAsUser:                &runAsRoot,
								ReadOnlyRootFilesystem:   isInitReadOnlyRootFilesystem(&falconNode),
								AllowPrivilegeEscalation: &escalation,
							},
						},
					},
					ServiceAccountName: common.NodeServiceAccountName,
					Containers: []corev1.Container{
						{
							Name:      "cleanup-sleep",
							Image:     image,
							Command:   common.FalconShellCommand,
							Args:      common.CleanupSleep(),
							Resources: initContainerResources(&falconNode),
							SecurityContext: &corev1.SecurityContext{
								Privileged:               &nonPrivileged,
								ReadOnlyRootFilesystem:   &readOnlyFSEnabled,
								AllowPrivilegeEscalation: &allowEscalation,
							},
						},
					},
				},
			},
		},
	}

	got := RemoveNodeDirDaemonset(dsName, image, common.NodeServiceAccountName, &falconNode)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Daemonset() mismatch (-want +got): %s", diff)
	}
}

func TestInitContainerResources(t *testing.T) {
	gkeEnabled := true
	gkeDisabled := false

	fixedResources := corev1.ResourceRequirements{
		Limits: corev1.ResourceList{
			"cpu":               resource.MustParse("10m"),
			"ephemeral-storage": resource.MustParse("100Mi"),
			"memory":            resource.MustParse("50Mi"),
		},
		Requests: corev1.ResourceList{
			"cpu":               resource.MustParse("10m"),
			"ephemeral-storage": resource.MustParse("100Mi"),
			"memory":            resource.MustParse("50Mi"),
		},
		Claims: []corev1.ResourceClaim{},
	}

	tests := []struct {
		name string
		node falconv1alpha1.FalconNodeSensor
		want corev1.ResourceRequirements
	}{
		{
			name: "no resources and no GKE returns empty",
			node: falconv1alpha1.FalconNodeSensor{},
			want: corev1.ResourceRequirements{},
		},
		{
			name: "GKE disabled returns empty",
			node: falconv1alpha1.FalconNodeSensor{
				Spec: falconv1alpha1.FalconNodeSensorSpec{
					Node: falconv1alpha1.FalconNodeSensorConfig{
						GKE: falconv1alpha1.AutoPilot{Enabled: &gkeDisabled},
					},
				},
			},
			want: corev1.ResourceRequirements{},
		},
		{
			name: "GKE enabled returns fixed resources",
			node: falconv1alpha1.FalconNodeSensor{
				Spec: falconv1alpha1.FalconNodeSensorSpec{
					Node: falconv1alpha1.FalconNodeSensorConfig{
						GKE: falconv1alpha1.AutoPilot{Enabled: &gkeEnabled},
					},
				},
			},
			want: fixedResources,
		},
		{
			name: "SensorResources configured returns fixed resources",
			node: falconv1alpha1.FalconNodeSensor{
				Spec: falconv1alpha1.FalconNodeSensorSpec{
					Node: falconv1alpha1.FalconNodeSensorConfig{
						GKE: falconv1alpha1.AutoPilot{Enabled: &gkeDisabled},
						SensorResources: falconv1alpha1.Resources{
							Limits: falconv1alpha1.ResourceList{CPU: "1000m"},
						},
					},
				},
			},
			want: fixedResources,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := initContainerResources(&tt.node)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("initContainerResources() mismatch (-want +got): %s", diff)
			}
		})
	}
}

func TestDsResources(t *testing.T) {
	gkeEnabled := true
	gkeDisabled := false

	tests := []struct {
		name string
		node falconv1alpha1.FalconNodeSensor
		want corev1.ResourceRequirements
	}{
		{
			name: "no resources and no GKE returns empty",
			node: falconv1alpha1.FalconNodeSensor{},
			want: corev1.ResourceRequirements{},
		},
		{
			name: "GKE disabled returns empty",
			node: falconv1alpha1.FalconNodeSensor{
				Spec: falconv1alpha1.FalconNodeSensorSpec{
					Node: falconv1alpha1.FalconNodeSensorConfig{
						GKE: falconv1alpha1.AutoPilot{Enabled: &gkeDisabled},
					},
				},
			},
			want: corev1.ResourceRequirements{},
		},
		{
			name: "GKE enabled returns GKE defaults",
			node: falconv1alpha1.FalconNodeSensor{
				Spec: falconv1alpha1.FalconNodeSensorSpec{
					Node: falconv1alpha1.FalconNodeSensorConfig{
						GKE: falconv1alpha1.AutoPilot{Enabled: &gkeEnabled},
					},
				},
			},
			want: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					"cpu":               resource.MustParse("750m"),
					"memory":            resource.MustParse("1.5Gi"),
					"ephemeral-storage": resource.MustParse("100Mi"),
				},
				Requests: corev1.ResourceList{
					"cpu":               resource.MustParse("750m"),
					"memory":            resource.MustParse("1.5Gi"),
					"ephemeral-storage": resource.MustParse("100Mi"),
				},
				Claims: []corev1.ResourceClaim{},
			},
		},
		{
			name: "SensorResources configured without GKE",
			node: falconv1alpha1.FalconNodeSensor{
				Spec: falconv1alpha1.FalconNodeSensorSpec{
					Node: falconv1alpha1.FalconNodeSensorConfig{
						GKE: falconv1alpha1.AutoPilot{Enabled: &gkeDisabled},
						SensorResources: falconv1alpha1.Resources{
							Limits:   falconv1alpha1.ResourceList{CPU: "1000m", Memory: "512Mi", EphemeralStorage: "1Gi"},
							Requests: falconv1alpha1.ResourceList{CPU: "500m", Memory: "256Mi", EphemeralStorage: "512Mi"},
						},
					},
				},
			},
			want: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					"cpu":               resource.MustParse("1000m"),
					"memory":            resource.MustParse("512Mi"),
					"ephemeral-storage": resource.MustParse("1Gi"),
				},
				Requests: corev1.ResourceList{
					"cpu":               resource.MustParse("500m"),
					"memory":            resource.MustParse("256Mi"),
					"ephemeral-storage": resource.MustParse("512Mi"),
				},
				Claims: []corev1.ResourceClaim{},
			},
		},
		{
			name: "SensorResources override GKE defaults",
			node: falconv1alpha1.FalconNodeSensor{
				Spec: falconv1alpha1.FalconNodeSensorSpec{
					Node: falconv1alpha1.FalconNodeSensorConfig{
						GKE: falconv1alpha1.AutoPilot{Enabled: &gkeEnabled},
						SensorResources: falconv1alpha1.Resources{
							Limits:   falconv1alpha1.ResourceList{CPU: "1000m", Memory: "2Gi"},
							Requests: falconv1alpha1.ResourceList{CPU: "500m"},
						},
					},
				},
			},
			want: corev1.ResourceRequirements{
				Limits: corev1.ResourceList{
					"cpu":               resource.MustParse("1000m"),
					"memory":            resource.MustParse("2Gi"),
					"ephemeral-storage": resource.MustParse("100Mi"),
				},
				Requests: corev1.ResourceList{
					"cpu":               resource.MustParse("500m"),
					"memory":            resource.MustParse("1.5Gi"),
					"ephemeral-storage": resource.MustParse("100Mi"),
				},
				Claims: []corev1.ResourceClaim{},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := dsResources(&tt.node)
			if diff := cmp.Diff(tt.want, got); diff != "" {
				t.Errorf("dsResources() mismatch (-want +got): %s", diff)
			}
		})
	}
}
