package assets

import (
	"context"
	"fmt"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/google/go-cmp/cmp"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/labels"
	"k8s.io/apimachinery/pkg/util/intstr"
	"sigs.k8s.io/controller-runtime/pkg/log"
)

// TestImageAnalyzerDeploymentFromConfig tests ImageAnalyzerDeploymentFromConfig
func TestImageAnalyzerDeploymentFromConfig_Basic(t *testing.T) {
	name := "falcon-image-analyzer"
	namespace := "falcon-clusterguard"
	component := "fcg-iar"
	imageUri := "quay.io/crowdstrike/falcon-iar:latest"
	imagePullPolicy := corev1.PullIfNotPresent

	dep, err := ImageAnalyzerDeploymentFromConfig(
		name, namespace, component, imageUri, imagePullPolicy,
		nil, "fcg-iar-sa", "fcg-iar-config", "fcg-iar-tls",
		falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{},
		falconv1alpha1.FalconSecret{},
	)
	if err != nil {
		t.Fatalf("ImageAnalyzerDeploymentFromConfig() error: %v", err)
	}

	if dep == nil {
		t.Fatal("expected non-nil Deployment")
	}
	if dep.Name != name {
		t.Errorf("expected name %q, got %q", name, dep.Name)
	}
	if dep.Namespace != namespace {
		t.Errorf("expected namespace %q, got %q", namespace, dep.Namespace)
	}
	if *dep.Spec.Replicas != 1 {
		t.Errorf("expected 1 replica, got %d", *dep.Spec.Replicas)
	}
	if len(dep.Spec.Template.Spec.Containers) != 1 {
		t.Errorf("expected 1 container, got %d", len(dep.Spec.Template.Spec.Containers))
	}
	if dep.Spec.Template.Spec.Containers[0].Image != imageUri {
		t.Errorf("expected image %q, got %q", imageUri, dep.Spec.Template.Spec.Containers[0].Image)
	}
	if dep.Spec.Template.Spec.ServiceAccountName != "fcg-iar-sa" {
		t.Errorf("expected serviceAccountName %q, got %q", "fcg-iar-sa", dep.Spec.Template.Spec.ServiceAccountName)
	}
	// The app label is left out of the selector, which is immutable, so existing Deployments keep matching their pods.
	if got := dep.Spec.Template.Spec.Containers[0].Name; got != "falcon-image-analyzer" {
		t.Errorf("expected container falcon-image-analyzer, got %q", got)
	}
	if got := dep.Spec.Template.Labels["app"]; got != "falcon-image-analyzer" {
		t.Errorf("expected pod label app=falcon-image-analyzer, got %q", got)
	}
	if _, ok := dep.Spec.Selector.MatchLabels["app"]; ok {
		t.Errorf("expected the selector to leave out the app label, got %v", dep.Spec.Selector.MatchLabels)
	}
	if !labels.SelectorFromSet(dep.Spec.Selector.MatchLabels).Matches(labels.Set(dep.Spec.Template.Labels)) {
		t.Errorf("selector %v does not match pod labels %v", dep.Spec.Selector.MatchLabels, dep.Spec.Template.Labels)
	}
}

func TestImageAnalyzerDeploymentFromConfig_DefaultVolumeSize(t *testing.T) {
	dep, err := ImageAnalyzerDeploymentFromConfig(
		"n", "ns", "c", "img", corev1.PullAlways,
		nil, "sa", "cm", "tls",
		falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{},
		falconv1alpha1.FalconSecret{},
	)
	if err != nil {
		t.Fatalf("ImageAnalyzerDeploymentFromConfig() error: %v", err)
	}

	var tmpVol *corev1.Volume
	for i := range dep.Spec.Template.Spec.Volumes {
		if dep.Spec.Template.Spec.Volumes[i].Name == "tmp-volume" {
			tmpVol = &dep.Spec.Template.Spec.Volumes[i]
			break
		}
	}
	if tmpVol == nil {
		t.Fatal("expected tmp-volume volume")
	}
	if tmpVol.EmptyDir == nil || tmpVol.EmptyDir.SizeLimit == nil {
		t.Fatal("expected tmp-volume to have a SizeLimit")
	}
	if tmpVol.EmptyDir.SizeLimit.String() != "20Gi" {
		t.Errorf("expected default SizeLimit=20Gi, got %q", tmpVol.EmptyDir.SizeLimit.String())
	}
}

func TestImageAnalyzerDeploymentFromConfig_CustomVolumeSize(t *testing.T) {
	dep, err := ImageAnalyzerDeploymentFromConfig(
		"n", "ns", "c", "img", corev1.PullAlways,
		nil, "sa", "cm", "tls",
		falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{VolumeSizeLimit: "50Gi"},
		falconv1alpha1.FalconSecret{},
	)
	if err != nil {
		t.Fatalf("ImageAnalyzerDeploymentFromConfig() error: %v", err)
	}

	for _, vol := range dep.Spec.Template.Spec.Volumes {
		if vol.Name == "tmp-volume" {
			if vol.EmptyDir.SizeLimit.String() != "50Gi" {
				t.Errorf("expected SizeLimit=50Gi, got %q", vol.EmptyDir.SizeLimit.String())
			}
			return
		}
	}
	t.Fatal("tmp-volume not found")
}

func TestImageAnalyzerDeploymentFromConfig_InvalidVolumeSize(t *testing.T) {
	_, err := ImageAnalyzerDeploymentFromConfig(
		"n", "ns", "c", "img", corev1.PullAlways,
		nil, "sa", "cm", "tls",
		falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{VolumeSizeLimit: "big"},
		falconv1alpha1.FalconSecret{},
	)
	if err == nil {
		t.Fatal("expected error for invalid sizeLimit, got nil")
	}
	if !strings.Contains(err.Error(), "imageAnalyzer.sizeLimit") {
		t.Errorf("error should name the field, got %q", err)
	}
}

func TestImageAnalyzerDeploymentFromConfig_AzureConfigVolume(t *testing.T) {
	dep, err := ImageAnalyzerDeploymentFromConfig(
		"n", "ns", "c", "img", corev1.PullAlways,
		nil, "sa", "cm", "tls",
		falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{AzureConfigPath: "/etc/kubernetes/azure.json"},
		falconv1alpha1.FalconSecret{},
	)
	if err != nil {
		t.Fatalf("ImageAnalyzerDeploymentFromConfig() error: %v", err)
	}

	foundVol := false
	for _, vol := range dep.Spec.Template.Spec.Volumes {
		if vol.Name == "azure-config" {
			foundVol = true
			if vol.HostPath == nil || vol.HostPath.Path != "/etc/kubernetes/azure.json" {
				t.Errorf("expected azure-config HostPath=/etc/kubernetes/azure.json, got %v", vol.HostPath)
			}
			break
		}
	}
	if !foundVol {
		t.Error("expected azure-config volume when AzureConfigPath is set")
	}

	foundMount := false
	for _, vm := range dep.Spec.Template.Spec.Containers[0].VolumeMounts {
		if vm.Name == "azure-config" {
			foundMount = true
			break
		}
	}
	if !foundMount {
		t.Error("expected azure-config VolumeMount when AzureConfigPath is set")
	}
}

func TestImageAnalyzerDeploymentFromConfig_NoAzureVolumeWhenPathEmpty(t *testing.T) {
	dep, err := ImageAnalyzerDeploymentFromConfig(
		"n", "ns", "c", "img", corev1.PullAlways,
		nil, "sa", "cm", "tls",
		falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{},
		falconv1alpha1.FalconSecret{},
	)
	if err != nil {
		t.Fatalf("ImageAnalyzerDeploymentFromConfig() error: %v", err)
	}

	for _, vol := range dep.Spec.Template.Spec.Volumes {
		if vol.Name == "azure-config" {
			t.Error("expected no azure-config volume when AzureConfigPath is empty")
		}
	}
}

func TestImageAnalyzerDeploymentFromConfig_RollingUpdateStrategy(t *testing.T) {
	maxSurge := intstr.FromInt(2)
	maxUnavailable := intstr.FromInt(1)
	dep, err := ImageAnalyzerDeploymentFromConfig(
		"n", "ns", "c", "img", corev1.PullAlways,
		nil, "sa", "cm", "tls",
		falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{
			DepUpdateStrategy: falconv1alpha1.FalconImageAnalyzerUpdateStrategy{
				RollingUpdate: falconv1alpha1.FalconImageAnalyzerRollingUpdate{
					MaxSurge:       &maxSurge,
					MaxUnavailable: &maxUnavailable,
				},
			},
		},
		falconv1alpha1.FalconSecret{},
	)
	if err != nil {
		t.Fatalf("ImageAnalyzerDeploymentFromConfig() error: %v", err)
	}

	strategy := dep.Spec.Strategy
	if strategy.Type != appsv1.RollingUpdateDeploymentStrategyType {
		t.Errorf("expected RollingUpdate strategy, got %q", strategy.Type)
	}
	if strategy.RollingUpdate == nil {
		t.Fatal("expected non-nil RollingUpdate settings")
	}
	if strategy.RollingUpdate.MaxSurge == nil || strategy.RollingUpdate.MaxSurge.IntVal != 2 {
		t.Errorf("expected MaxSurge=2, got %v", strategy.RollingUpdate.MaxSurge)
	}
	if strategy.RollingUpdate.MaxUnavailable == nil || strategy.RollingUpdate.MaxUnavailable.IntVal != 1 {
		t.Errorf("expected MaxUnavailable=1, got %v", strategy.RollingUpdate.MaxUnavailable)
	}
}

func TestImageAnalyzerDeploymentFromConfig_Resources(t *testing.T) {
	res := corev1.ResourceRequirements{
		Requests: corev1.ResourceList{
			corev1.ResourceCPU: resource.MustParse("100m"),
		},
	}
	dep, err := ImageAnalyzerDeploymentFromConfig(
		"n", "ns", "c", "img", corev1.PullAlways,
		nil, "sa", "cm", "tls",
		falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{Resources: &res},
		falconv1alpha1.FalconSecret{},
	)
	if err != nil {
		t.Fatalf("ImageAnalyzerDeploymentFromConfig() error: %v", err)
	}

	got := dep.Spec.Template.Spec.Containers[0].Resources
	if got.Requests[corev1.ResourceCPU] != res.Requests[corev1.ResourceCPU] {
		t.Errorf("expected CPU request %v, got %v", res.Requests[corev1.ResourceCPU], got.Requests[corev1.ResourceCPU])
	}
}

// TestDeployment tests the Deployment function
func TestSideCarDeployment(t *testing.T) {
	falconContainer := &falconv1alpha1.FalconContainer{}
	falconContainer.Spec.Injector.Resources = &corev1.ResourceRequirements{}
	falconContainer.Spec.Injector.AzureConfigPath = "/test"
	falconContainer.Spec.Registry.TLS.CACertificateConfigMap = "test"
	falconContainer.Spec.Registry.TLS.CACertificate = "test"
	port := int32(123)
	falconContainer.Spec.Injector.ListenPort = &port
	falconContainer.Spec.Injector.Replicas = &port
	want := testSideCarDeployment("test", "test", "test", "test", falconContainer)

	got := SideCarDeployment("test", "test", "test", "test", falconContainer)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Deployment() mismatch (-want +got): %s", diff)
	}
}

// TestAdmissionDeployment tests the Admission Controller Deployment function
func TestAdmissionDeployment(t *testing.T) {
	falconAdmission := &falconv1alpha1.FalconAdmission{}
	falconAdmission.Spec.AdmissionConfig.ResourcesClient = &corev1.ResourceRequirements{}
	falconAdmission.Spec.AdmissionConfig.ResourcesAC = &corev1.ResourceRequirements{}

	port := int32(1)
	falconAdmission.Spec.AdmissionConfig.Port = &port
	falconAdmission.Spec.AdmissionConfig.Replicas = &port
	falconAdmission.Spec.AdmissionConfig.ContainerPort = &port

	var deployWatcher *bool = new(bool)
	*deployWatcher = false
	falconAdmission.Spec.AdmissionConfig.DeployWatcher = deployWatcher
	want := testAdmissionDeployment("test", "test", "test", "test", falconAdmission)

	logger := log.FromContext(context.Background())
	got := AdmissionDeployment("test", "test", "test", "test", falconAdmission, logger)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Deployment() mismatch (-want +got): %s", diff)
	}

	*deployWatcher = true
	falconAdmission.Spec.AdmissionConfig.DeployWatcher = deployWatcher

	want = testAdmissionDeployment("test", "test", "test", "test", falconAdmission)
	got = AdmissionDeployment("test", "test", "test", "test", falconAdmission, logger)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("Deployment() mismatch (-want +got): %s", diff)
	}
}

// TestAdmissionDepUpdateStrategy tests the Admission Controller Deployment Update Strategy function
func TestAdmissionDepUpdateStrategy(t *testing.T) {
	falconAdmission := falconv1alpha1.FalconAdmission{}

	// Test RollingUpdate return value
	want := appsv1.DeploymentStrategy{
		Type: appsv1.RollingUpdateDeploymentStrategyType,
		RollingUpdate: &appsv1.RollingUpdateDeployment{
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

	falconAdmission.Spec.AdmissionConfig.DepUpdateStrategy.RollingUpdate.MaxUnavailable = &intstr.IntOrString{Type: intstr.Int, IntVal: 1}
	falconAdmission.Spec.AdmissionConfig.DepUpdateStrategy.RollingUpdate.MaxSurge = &intstr.IntOrString{Type: intstr.Int, IntVal: 1}

	got := admissionDepUpdateStrategy(&falconAdmission)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("admissionDepUpdateStrategy() mismatch (-want +got): %s", diff)
	}
}

// TestImageAnalyzerDepUpdateStrategy tests the Image Analyzer Deployment Update Strategy function
func TestImageAnalyzerDepUpdateStrategy(t *testing.T) {
	falconImageAnalyzer := falconv1alpha1.FalconImageAnalyzer{}

	// Test RollingUpdate return value
	want := appsv1.DeploymentStrategy{
		Type: appsv1.RollingUpdateDeploymentStrategyType,
		RollingUpdate: &appsv1.RollingUpdateDeployment{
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

	falconImageAnalyzer.Spec.ImageAnalyzerConfig.DepUpdateStrategy.RollingUpdate.MaxUnavailable = &intstr.IntOrString{Type: intstr.Int, IntVal: 1}
	falconImageAnalyzer.Spec.ImageAnalyzerConfig.DepUpdateStrategy.RollingUpdate.MaxSurge = &intstr.IntOrString{Type: intstr.Int, IntVal: 1}

	got := imageAnalyzerDepUpdateStrategy(&falconImageAnalyzer)
	if diff := cmp.Diff(want, got); diff != "" {
		t.Errorf("imageAnalyzerDepUpdateStrategy() mismatch (-want +got): %s", diff)
	}
}

// testSideCarDeployment is a helper function to create a Deployment object for testing
func testSideCarDeployment(name string, namespace string, component string, imageUri string, falconContainer *falconv1alpha1.FalconContainer) *appsv1.Deployment {
	replicas := int32(123)
	initContainerName := "crowdstrike-falcon-init-container"
	injectorConfigMapName := "falcon-sidecar-injector-config"
	registryCABundleConfigMapName := "falcon-sidecar-registry-certs"
	injectorTLSSecretName := "falcon-sidecar-injector-tls"
	falconVolumeName := "crowdstrike-falcon-volume"
	falconVolumePath := "/tmp/CrowdStrike"
	azureVolumeName := "azure-config"
	azureVolumePath := "/run/azure.json"
	certPath := "/etc/docker/certs.d/falcon-system-certs"
	hostPathFile := corev1.HostPathFile
	resources := &corev1.ResourceRequirements{}
	allowPrivilegeEscalation := false
	var rootUid int64 = 0
	var readMode int32 = 420
	runNonRoot := true
	initRunAsNonRoot := false
	initContainers := []corev1.Container{}
	var registryCAConfigMapName string = ""
	labels := common.CRLabels("deployment", name, component)

	if falconContainer.Spec.Injector.Resources != nil {
		resources = falconContainer.Spec.Injector.Resources
	}

	volumes := []corev1.Volume{
		{
			Name: injectorTLSSecretName,
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName:  injectorTLSSecretName,
					DefaultMode: &readMode,
				},
			},
		},
		{
			Name: falconVolumeName,
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{},
			},
		},
	}

	volumeMounts := []corev1.VolumeMount{
		{
			Name:      injectorTLSSecretName,
			MountPath: "/run/secrets/tls",
			ReadOnly:  true,
		},
		{
			Name:      falconVolumeName,
			MountPath: falconVolumePath,
			ReadOnly:  true,
		},
	}

	if falconContainer.Spec.Injector.AzureConfigPath != "" {
		initContainers = append(initContainers, corev1.Container{
			Name:            initContainerName,
			ImagePullPolicy: falconContainer.Spec.Injector.ImagePullPolicy,
			Image:           imageUri,
			Command: []string{
				"bash",
				"-c",
				"cp /run/azure.json /tmp/CrowdStrike/; chmod a+r /tmp/CrowdStrike/azure.json",
			},
			SecurityContext: &corev1.SecurityContext{
				RunAsUser:    &rootUid,
				RunAsNonRoot: &initRunAsNonRoot,
				Privileged:   &initRunAsNonRoot,
			},
			VolumeMounts: []corev1.VolumeMount{{
				Name:      falconVolumeName,
				MountPath: falconVolumePath,
			}, {
				Name:      azureVolumeName,
				MountPath: azureVolumePath,
				ReadOnly:  true,
			}},
		})

		volumes = append(volumes, corev1.Volume{
			Name: azureVolumeName,
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: falconContainer.Spec.Injector.AzureConfigPath,
					Type: &hostPathFile,
				},
			}})
	}

	if falconContainer.Spec.Registry.TLS.CACertificateConfigMap != "" {
		registryCAConfigMapName = falconContainer.Spec.Registry.TLS.CACertificateConfigMap
	}

	if falconContainer.Spec.Registry.TLS.CACertificate != "" {
		registryCAConfigMapName = registryCABundleConfigMapName
	}

	if registryCAConfigMapName != "" {
		volumes = append(volumes, corev1.Volume{
			Name: registryCAConfigMapName,
			VolumeSource: corev1.VolumeSource{
				ConfigMap: &corev1.ConfigMapVolumeSource{
					LocalObjectReference: corev1.LocalObjectReference{
						Name: registryCAConfigMapName,
					},
				},
			},
		})
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      registryCAConfigMapName,
			ReadOnly:  true,
			MountPath: certPath,
		})

	}

	return &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{
			APIVersion: appsv1.SchemeGroupVersion.String(),
			Kind:       "Deployment",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    common.CRLabels("deployment", "test", "test"),
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: &replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: common.CRLabels("deployment", "test", "test"),
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
					Annotations: map[string]string{
						common.FalconContainerInjection: "disabled",
					},
				},
				Spec: corev1.PodSpec{
					Affinity: &corev1.Affinity{
						NodeAffinity: &corev1.NodeAffinity{
							RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
								NodeSelectorTerms: []corev1.NodeSelectorTerm{
									{
										MatchExpressions: []corev1.NodeSelectorRequirement{
											{
												Key:      "kubernetes.io/os",
												Operator: corev1.NodeSelectorOpIn,
												Values:   []string{"linux"},
											},
											{
												Key:      "kubernetes.io/arch",
												Operator: corev1.NodeSelectorOpIn,
												Values:   []string{"amd64", "arm64"},
											},
										},
									},
								},
							},
						},
					},
					TopologySpreadConstraints: []corev1.TopologySpreadConstraint{{
						MaxSkew:           1,
						TopologyKey:       "kubernetes.io/hostname",
						WhenUnsatisfiable: corev1.ScheduleAnyway,
						LabelSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{common.FalconInstanceKey: name},
						},
					},
					},
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: &runNonRoot,
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
					InitContainers:     initContainers,
					ServiceAccountName: common.SidecarServiceAccountName,
					Containers: []corev1.Container{
						{
							Name:            "falcon-sensor",
							Image:           imageUri,
							ImagePullPolicy: falconContainer.Spec.Injector.ImagePullPolicy,
							Command:         common.FalconInjectorCommand,
							Env:             common.OperatorMetaEnvVars(),
							EnvFrom: []corev1.EnvFromSource{
								{
									ConfigMapRef: &corev1.ConfigMapEnvSource{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: injectorConfigMapName,
										},
									},
								},
								{
									SecretRef: &corev1.SecretEnvSource{
										LocalObjectReference: corev1.LocalObjectReference{
											Name: injectorConfigMapName + "-secret",
										},
									},
								},
							},
							Ports: []corev1.ContainerPort{
								{
									ContainerPort: *falconContainer.Spec.Injector.ListenPort,
									Name:          common.FalconServiceHTTPSName,
									Protocol:      corev1.ProtocolTCP,
								},
							},
							VolumeMounts: volumeMounts,
							ReadinessProbe: &corev1.Probe{
								ProbeHandler: corev1.ProbeHandler{
									HTTPGet: &corev1.HTTPGetAction{
										Path:   common.FalconContainerProbePath,
										Port:   intstr.IntOrString{IntVal: *falconContainer.Spec.Injector.ListenPort},
										Scheme: corev1.URISchemeHTTPS,
									},
								},
								InitialDelaySeconds: 5,
								TimeoutSeconds:      1,
								PeriodSeconds:       10,
								SuccessThreshold:    1,
								FailureThreshold:    3,
							},
							LivenessProbe: &corev1.Probe{
								ProbeHandler: corev1.ProbeHandler{
									HTTPGet: &corev1.HTTPGetAction{
										Path:   common.FalconContainerProbePath,
										Port:   intstr.IntOrString{IntVal: *falconContainer.Spec.Injector.ListenPort},
										Scheme: corev1.URISchemeHTTPS,
									},
								},
								InitialDelaySeconds: 5,
								TimeoutSeconds:      1,
								PeriodSeconds:       10,
								SuccessThreshold:    1,
								FailureThreshold:    3,
							},
							Resources: *resources,
							SecurityContext: &corev1.SecurityContext{
								AllowPrivilegeEscalation: &allowPrivilegeEscalation,
							},
						},
					},
					Volumes: volumes,
				},
			},
		},
	}
}

// testAdmissionDeployment is a helper function to create a Deployment object for testing
func testAdmissionDeployment(name string, namespace string, component string, imageUri string, falconAdmission *falconv1alpha1.FalconAdmission) *appsv1.Deployment {
	runNonRoot := true
	readOnlyRootFilesystem := true
	allowPrivilegeEscalation := false
	shareProcessNamespace := true
	resourcesClient := &corev1.ResourceRequirements{}
	resourcesWatcher := &corev1.ResourceRequirements{}
	resourcesAC := &corev1.ResourceRequirements{}
	sizeLimitTmp := resource.MustParse("256Mi")
	sizeLimitPrivate := resource.MustParse("4Ki")
	sizeLimitWatcher := resource.MustParse("64Mi")
	labels := common.CRLabels("deployment", name, component)

	if falconAdmission.Spec.AdmissionConfig.ResourcesClient != nil {
		resourcesClient = falconAdmission.Spec.AdmissionConfig.ResourcesClient
	}

	if falconAdmission.Spec.AdmissionConfig.ResourcesWatcher != nil {
		resourcesWatcher = falconAdmission.Spec.AdmissionConfig.ResourcesWatcher
	}

	if falconAdmission.Spec.AdmissionConfig.ResourcesAC != nil {
		resourcesAC = falconAdmission.Spec.AdmissionConfig.ResourcesAC
	}

	kacContainers := &[]corev1.Container{
		{
			Name:            "falcon-client",
			Image:           imageUri,
			ImagePullPolicy: falconAdmission.Spec.AdmissionConfig.ImagePullPolicy,
			Args: []string{
				"client",
				fmt.Sprintf("-port=%d", *falconAdmission.Spec.AdmissionConfig.ContainerPort),
			},
			SecurityContext: &corev1.SecurityContext{
				ReadOnlyRootFilesystem:   &readOnlyRootFilesystem,
				AllowPrivilegeEscalation: &allowPrivilegeEscalation,
				RunAsNonRoot:             &runNonRoot,
				Capabilities: &corev1.Capabilities{
					Drop: []corev1.Capability{
						"ALL",
					},
				},
			},
			Env: common.AppendUniqueEnvVars([]corev1.EnvVar{
				{
					Name: "__CS_POD_NAMESPACE",
					ValueFrom: &corev1.EnvVarSource{
						FieldRef: &corev1.ObjectFieldSelector{
							APIVersion: "v1",
							FieldPath:  "metadata.namespace",
						},
					},
				},
				{
					Name: "__CS_POD_NAME",
					ValueFrom: &corev1.EnvVarSource{
						FieldRef: &corev1.ObjectFieldSelector{
							APIVersion: "v1",
							FieldPath:  "metadata.name",
						},
					},
				},
				{
					Name: "__CS_POD_NODENAME",
					ValueFrom: &corev1.EnvVarSource{
						FieldRef: &corev1.ObjectFieldSelector{
							APIVersion: "v1",
							FieldPath:  "spec.nodeName",
						},
					},
				},
			}, common.OperatorMetaEnvVars()),
			EnvFrom: []corev1.EnvFromSource{
				{
					ConfigMapRef: &corev1.ConfigMapEnvSource{
						LocalObjectReference: corev1.LocalObjectReference{
							Name: name + "-config",
						},
					},
				},
				{
					SecretRef: &corev1.SecretEnvSource{
						LocalObjectReference: corev1.LocalObjectReference{
							Name: name + "-config-secret",
						},
					},
				},
			},
			Ports: []corev1.ContainerPort{
				{
					ContainerPort: *falconAdmission.Spec.AdmissionConfig.ContainerPort,
					Name:          common.FalconServiceHTTPSName,
					Protocol:      corev1.ProtocolTCP,
				},
			},
			VolumeMounts: []corev1.VolumeMount{
				{
					Name:      "crowdstrike-falcon-vol0",
					MountPath: "/tmp",
				},
				{
					Name:      "crowdstrike-falcon-vol1",
					MountPath: "/var/private",
				},
				{
					Name:      name + "-tls-certs",
					MountPath: "/run/secrets/tls",
					ReadOnly:  true,
				},
			},
			StartupProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path:   common.FalconAdmissionClientStartupProbePath,
						Port:   intstr.IntOrString{IntVal: *falconAdmission.Spec.AdmissionConfig.ContainerPort},
						Scheme: corev1.URISchemeHTTPS,
					},
				},
				InitialDelaySeconds: 5,
				TimeoutSeconds:      1,
				PeriodSeconds:       2,
				SuccessThreshold:    1,
				FailureThreshold:    30,
			},
			LivenessProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path:   common.FalconAdmissionClientLivenessProbePath,
						Port:   intstr.IntOrString{IntVal: *falconAdmission.Spec.AdmissionConfig.ContainerPort},
						Scheme: corev1.URISchemeHTTPS,
					},
				},
				InitialDelaySeconds: 5,
				TimeoutSeconds:      1,
				PeriodSeconds:       10,
				SuccessThreshold:    1,
				FailureThreshold:    3,
			},
			Resources: *resourcesClient,
		},
		{
			Name:            "falcon-kac",
			Image:           imageUri,
			ImagePullPolicy: falconAdmission.Spec.AdmissionConfig.ImagePullPolicy,

			SecurityContext: &corev1.SecurityContext{
				ReadOnlyRootFilesystem:   &readOnlyRootFilesystem,
				AllowPrivilegeEscalation: &allowPrivilegeEscalation,
				RunAsNonRoot:             &runNonRoot,
				Capabilities: &corev1.Capabilities{
					Drop: []corev1.Capability{
						"ALL",
					},
				},
			},
			Env: common.OperatorMetaEnvVars(),
			EnvFrom: []corev1.EnvFromSource{
				{
					ConfigMapRef: &corev1.ConfigMapEnvSource{
						LocalObjectReference: corev1.LocalObjectReference{
							Name: name + "-config",
						},
					},
				},
				{
					SecretRef: &corev1.SecretEnvSource{
						LocalObjectReference: corev1.LocalObjectReference{
							Name: name + "-config-secret",
						},
					},
				},
			},
			VolumeMounts: []corev1.VolumeMount{
				{
					Name:      "crowdstrike-falcon-vol0",
					MountPath: "/tmp",
				},
				{
					Name:      "crowdstrike-falcon-vol1",
					MountPath: "/var/private",
				},
				{
					Name:      "crowdstrike-falcon-vol2",
					MountPath: "/var/falcon-watcher",
				},
			},
			StartupProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path:   common.FalconAdmissionStartupProbePath,
						Port:   intstr.IntOrString{IntVal: *falconAdmission.Spec.AdmissionConfig.ContainerPort},
						Scheme: corev1.URISchemeHTTPS,
					},
				},
				InitialDelaySeconds: 5,
				TimeoutSeconds:      1,
				PeriodSeconds:       2,
				SuccessThreshold:    1,
				FailureThreshold:    30,
			},
			LivenessProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path:   common.FalconAdmissionLivenessProbePath,
						Port:   intstr.IntOrString{IntVal: *falconAdmission.Spec.AdmissionConfig.ContainerPort},
						Scheme: corev1.URISchemeHTTPS,
					},
				},
				InitialDelaySeconds: 5,
				TimeoutSeconds:      1,
				PeriodSeconds:       10,
				SuccessThreshold:    1,
				FailureThreshold:    3,
			},
			Resources: *resourcesAC,
		},
	}

	if *falconAdmission.Spec.AdmissionConfig.DeployWatcher {
		*kacContainers = append(*kacContainers, corev1.Container{
			Name:            "falcon-watcher",
			Image:           imageUri,
			ImagePullPolicy: falconAdmission.Spec.AdmissionConfig.ImagePullPolicy,
			Args: []string{
				"client",
				"-app=watcher",
			},
			SecurityContext: &corev1.SecurityContext{
				ReadOnlyRootFilesystem:   &readOnlyRootFilesystem,
				AllowPrivilegeEscalation: &allowPrivilegeEscalation,
				RunAsNonRoot:             &runNonRoot,
				Capabilities: &corev1.Capabilities{
					Drop: []corev1.Capability{
						"ALL",
					},
				},
			},
			Env: common.AppendUniqueEnvVars([]corev1.EnvVar{
				{
					Name: "__CS_POD_NAMESPACE",
					ValueFrom: &corev1.EnvVarSource{
						FieldRef: &corev1.ObjectFieldSelector{
							APIVersion: "v1",
							FieldPath:  "metadata.namespace",
						},
					},
				},
				{
					Name: "__CS_POD_NAME",
					ValueFrom: &corev1.EnvVarSource{
						FieldRef: &corev1.ObjectFieldSelector{
							APIVersion: "v1",
							FieldPath:  "metadata.name",
						},
					},
				},
				{
					Name: "__CS_POD_NODENAME",
					ValueFrom: &corev1.EnvVarSource{
						FieldRef: &corev1.ObjectFieldSelector{
							APIVersion: "v1",
							FieldPath:  "spec.nodeName",
						},
					},
				},
			}, common.OperatorMetaEnvVars()),
			EnvFrom: []corev1.EnvFromSource{
				{
					ConfigMapRef: &corev1.ConfigMapEnvSource{
						LocalObjectReference: corev1.LocalObjectReference{
							Name: name + "-config",
						},
					},
				},
				{
					SecretRef: &corev1.SecretEnvSource{
						LocalObjectReference: corev1.LocalObjectReference{
							Name: name + "-config-secret",
						},
					},
				},
			},
			Ports: []corev1.ContainerPort{
				{
					ContainerPort: common.FalconAdmissionWatcherPort,
					Name:          common.FalconAdmissionWatcherPortName,
					Protocol:      corev1.ProtocolTCP,
				},
			},
			VolumeMounts: []corev1.VolumeMount{
				{
					Name:      "crowdstrike-falcon-vol0",
					MountPath: "/tmp",
				},
				{
					Name:      "crowdstrike-falcon-vol1",
					MountPath: "/var/private",
				},
				{
					Name:      "crowdstrike-falcon-vol2",
					MountPath: "/var/falcon-watcher",
				},
			},
			StartupProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path: common.FalconAdmissionClientStartupProbePath,
						Port: intstr.IntOrString{
							Type:   intstr.Int,
							IntVal: common.FalconAdmissionWatcherPort,
						},
						Scheme: corev1.URISchemeHTTP,
					},
				},
				InitialDelaySeconds: 15,
				TimeoutSeconds:      2,
				PeriodSeconds:       10,
				SuccessThreshold:    1,
				FailureThreshold:    30,
			},
			LivenessProbe: &corev1.Probe{
				ProbeHandler: corev1.ProbeHandler{
					HTTPGet: &corev1.HTTPGetAction{
						Path: common.FalconAdmissionClientLivenessProbePath,
						Port: intstr.IntOrString{
							Type:   intstr.Int,
							IntVal: common.FalconAdmissionWatcherPort,
						},
						Scheme: corev1.URISchemeHTTP,
					},
				},
				InitialDelaySeconds: 5,
				TimeoutSeconds:      2,
				PeriodSeconds:       30,
				SuccessThreshold:    1,
				FailureThreshold:    5,
			},
			Resources: *resourcesWatcher,
		})
	}

	return &appsv1.Deployment{
		TypeMeta: metav1.TypeMeta{
			APIVersion: appsv1.SchemeGroupVersion.String(),
			Kind:       "Deployment",
		},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: namespace,
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: falconAdmission.Spec.AdmissionConfig.Replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: labels,
			},
			Strategy: admissionDepUpdateStrategy(falconAdmission),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
					Annotations: map[string]string{
						common.FalconContainerInjection: "disabled",
					},
				},
				Spec: corev1.PodSpec{
					Affinity: &corev1.Affinity{
						NodeAffinity: &corev1.NodeAffinity{
							RequiredDuringSchedulingIgnoredDuringExecution: &corev1.NodeSelector{
								NodeSelectorTerms: []corev1.NodeSelectorTerm{
									{
										MatchExpressions: []corev1.NodeSelectorRequirement{
											{
												Key:      "kubernetes.io/os",
												Operator: corev1.NodeSelectorOpIn,
												Values:   []string{"linux"},
											},
											{
												Key:      "kubernetes.io/arch",
												Operator: corev1.NodeSelectorOpIn,
												Values:   []string{"amd64", "arm64"},
											},
										},
									},
								},
							},
						},
					},
					TopologySpreadConstraints: []corev1.TopologySpreadConstraint{{
						MaxSkew:           1,
						TopologyKey:       "kubernetes.io/hostname",
						WhenUnsatisfiable: corev1.ScheduleAnyway,
						LabelSelector: &metav1.LabelSelector{
							MatchLabels: map[string]string{common.FalconInstanceKey: name},
						},
					},
					},
					ShareProcessNamespace: &shareProcessNamespace,
					SecurityContext: &corev1.PodSecurityContext{
						RunAsNonRoot: &runNonRoot,
						SeccompProfile: &corev1.SeccompProfile{
							Type: corev1.SeccompProfileTypeRuntimeDefault,
						},
					},
					ServiceAccountName: common.AdmissionServiceAccountName,
					NodeSelector:       common.NodeSelector,
					PriorityClassName:  common.FalconPriorityClassName,
					Containers:         *kacContainers,
					Volumes: []corev1.Volume{
						{
							Name: name + "-tls-certs",
							VolumeSource: corev1.VolumeSource{
								Secret: &corev1.SecretVolumeSource{
									SecretName: name + "-tls",
								},
							},
						},
						{
							Name: "crowdstrike-falcon-vol0",
							VolumeSource: corev1.VolumeSource{
								EmptyDir: &corev1.EmptyDirVolumeSource{
									SizeLimit: &sizeLimitTmp,
								},
							},
						},
						{
							Name: "crowdstrike-falcon-vol1",
							VolumeSource: corev1.VolumeSource{
								EmptyDir: &corev1.EmptyDirVolumeSource{
									SizeLimit: &sizeLimitPrivate,
								},
							},
						},
						{
							Name: "crowdstrike-falcon-vol2",
							VolumeSource: corev1.VolumeSource{
								EmptyDir: &corev1.EmptyDirVolumeSource{
									SizeLimit: &sizeLimitWatcher,
								},
							},
						},
					},
				},
			},
		},
	}
}
