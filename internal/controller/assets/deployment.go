package assets

import (
	"fmt"
	"maps"
	"reflect"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/go-logr/logr"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

type EAdmissionContainer int

const (
	// These names are based on the container names used for AdmissionController deployment.
	FalconKac EAdmissionContainer = iota
	FalconClient
	FalconWatcher
)

var enforcedSingleReplica = int32(1)

// SideCarDeployment returns a Deployment object for the CrowdStrike Falcon sidecar
func SideCarDeployment(name string, namespace string, component string, imageUri string, falconContainer *falconv1alpha1.FalconContainer) *appsv1.Deployment {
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
			Labels:    labels,
		},
		Spec: appsv1.DeploymentSpec{
			Replicas: falconContainer.Spec.Injector.Replicas,
			Selector: &metav1.LabelSelector{
				MatchLabels: labels,
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
					Annotations: map[string]string{
						common.FalconContainerInjection: "disabled",
					},
				},
				Spec: corev1.PodSpec{
					Affinity: getNodeAffinity(falconContainer.Spec.NodeAffinity),
					TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
						{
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
							Env:             append(common.OperatorMetaEnvVars(), tokenEnv(falconContainer.Spec.FalconSecret)...),
							EnvFrom:         configEnvFrom(injectorConfigMapName, falconContainer.Spec.FalconSecret),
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

// ImageAnalyzerDeployment returns a Deployment object for the CrowdStrike Falcon IAR Controller
func ImageAnalyzerDeployment(name string, namespace string, component string, imageUri string, falconImageAnalyzer *falconv1alpha1.FalconImageAnalyzer) *appsv1.Deployment {
	labels := common.CRLabels("deployment", name, component)
	var replicaCount int32 = 1
	hostPathFile := corev1.HostPathFile
	var rootUid int64 = 0
	privileged := false
	allowPrivilegeEscalation := false
	resources := &corev1.ResourceRequirements{}
	if falconImageAnalyzer.Spec.ImageAnalyzerConfig.Resources != nil {
		resources = falconImageAnalyzer.Spec.ImageAnalyzerConfig.Resources
	}

	if falconImageAnalyzer.Spec.ImageAnalyzerConfig.VolumeSizeLimit == "" {
		falconImageAnalyzer.Spec.ImageAnalyzerConfig.VolumeSizeLimit = "20Gi"
	}

	if falconImageAnalyzer.Spec.ImageAnalyzerConfig.VolumeMountPath == "" {
		falconImageAnalyzer.Spec.ImageAnalyzerConfig.VolumeMountPath = "/tmp"
	}

	sizeLimit := resource.MustParse(falconImageAnalyzer.Spec.ImageAnalyzerConfig.VolumeSizeLimit)

	volumes := []corev1.Volume{
		{
			Name: "tmp-volume",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{
					SizeLimit: &sizeLimit,
				},
			},
		},
		{
			Name: name + "-tls-certs",
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName: name + "-tls",
				},
			},
		},
	}

	volumeMounts := []corev1.VolumeMount{
		{
			Name:      "tmp-volume",
			MountPath: falconImageAnalyzer.Spec.ImageAnalyzerConfig.VolumeMountPath,
		},
		{
			Name:      name + "-tls-certs",
			MountPath: "/run/secrets/tls",
			ReadOnly:  true,
		},
	}

	if falconImageAnalyzer.Spec.ImageAnalyzerConfig.AzureConfigPath != "" {
		volumes = append(volumes, corev1.Volume{
			Name: "azure-config",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: falconImageAnalyzer.Spec.ImageAnalyzerConfig.AzureConfigPath,
					Type: &hostPathFile,
				},
			},
		},
		)

		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "azure-config",
			MountPath: "/etc/kubernetes/azure.json",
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
			Replicas: &replicaCount,
			Selector: &metav1.LabelSelector{
				MatchLabels: labels,
			},
			Strategy: imageAnalyzerDepUpdateStrategy(falconImageAnalyzer),
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
					Annotations: map[string]string{
						common.FalconContainerInjection: "disabled",
					},
				},
				Spec: corev1.PodSpec{
					Affinity: getNodeAffinity(falconImageAnalyzer.Spec.NodeAffinity),
					Containers: []corev1.Container{
						{
							Name: "falcon-image-analyzer",
							SecurityContext: &corev1.SecurityContext{
								RunAsUser:                &rootUid,
								Privileged:               &privileged,
								AllowPrivilegeEscalation: &allowPrivilegeEscalation,
								Capabilities: &corev1.Capabilities{
									Drop: []corev1.Capability{
										"ALL",
									},
								},
								SeccompProfile: &corev1.SeccompProfile{
									Type: corev1.SeccompProfileTypeRuntimeDefault,
								},
							},
							Resources:       *resources,
							Image:           imageUri,
							ImagePullPolicy: falconImageAnalyzer.Spec.ImageAnalyzerConfig.ImagePullPolicy,
							Args:            []string{"-runmode", "watcher"},
							Ports: []corev1.ContainerPort{
								{
									ContainerPort: falconImageAnalyzer.Spec.ImageAnalyzerConfig.IARAgentService.Port,
									Name:          common.FalconImageAnalyzerAgentServicePortName,
									Protocol:      corev1.ProtocolTCP,
								},
							},
							Env:          append(common.OperatorMetaEnvVars(), apiCredentialEnv(falconImageAnalyzer.Spec.FalconSecret)...),
							EnvFrom:      configEnvFrom(name+"-config", falconImageAnalyzer.Spec.FalconSecret),
							VolumeMounts: volumeMounts,
						},
					},
					ServiceAccountName: common.ImageServiceAccountName,
					NodeSelector:       common.NodeSelector,
					Volumes:            volumes,
					PriorityClassName:  falconImageAnalyzer.Spec.ImageAnalyzerConfig.PriorityClass.Name,
					Tolerations:        falconImageAnalyzer.Spec.Tolerations,
				},
			},
		},
	}
}

// AdmissionDeployment returns a Deployment object for the CrowdStrike Falcon Admission Controller
func AdmissionDeployment(name string, namespace string, component string, imageUri string, falconAdmission *falconv1alpha1.FalconAdmission, log logr.Logger) *appsv1.Deployment {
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
	registryCAConfigMapName := ""
	registryCABundleConfigMapName := name + "-registry-certs"

	if falconAdmission.Spec.AdmissionConfig.ResourcesClient != nil {
		resourcesClient = falconAdmission.Spec.AdmissionConfig.ResourcesClient
	}

	if !falconAdmission.GetAdmissionControlEnabled() {
		resourcesClient = falconAdmission.Spec.AdmissionConfig.ResourcesClientNoWebhook
	}

	if falconAdmission.Spec.AdmissionConfig.ResourcesWatcher != nil {
		resourcesWatcher = falconAdmission.Spec.AdmissionConfig.ResourcesWatcher
	}

	if falconAdmission.Spec.AdmissionConfig.ResourcesAC != nil {
		resourcesAC = falconAdmission.Spec.AdmissionConfig.ResourcesAC
	}

	volumes := []corev1.Volume{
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
	}

	if falconAdmission.Spec.Registry.TLS.CACertificateConfigMap != "" {
		registryCAConfigMapName = falconAdmission.Spec.Registry.TLS.CACertificateConfigMap
	}

	if falconAdmission.Spec.Registry.TLS.CACertificate != "" {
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
	}

	if falconAdmission.Spec.AdmissionConfig.Replicas == nil || *falconAdmission.Spec.AdmissionConfig.Replicas != 1 {
		log.V(1).Info("ignoring Replicas setting as only one is currently supported")
	}

	falconClientEnv := []corev1.EnvVar{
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
	}

	if falconAdmission.Spec.AdmissionConfig.FalconImageAnalyzerNamespace != "" {
		falconClientEnv = append(falconClientEnv, corev1.EnvVar{
			Name:  "__CS_IAR_NAMESPACE",
			Value: falconAdmission.Spec.AdmissionConfig.FalconImageAnalyzerNamespace,
		})
	}
	falconClientEnv = common.AppendUniqueEnvVars(falconClientEnv, common.OperatorMetaEnvVars())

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
			Env:     append(falconClientEnv, tokenEnv(falconAdmission.Spec.FalconSecret)...),
			EnvFrom: configEnvFrom(name+"-config", falconAdmission.Spec.FalconSecret),
			Ports: []corev1.ContainerPort{
				{
					ContainerPort: *falconAdmission.Spec.AdmissionConfig.ContainerPort,
					Name:          common.FalconServiceHTTPSName,
					Protocol:      corev1.ProtocolTCP,
				},
			},
			VolumeMounts: admissionDepVolumeMounts(name, registryCAConfigMapName, FalconClient),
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
			Env:          append(common.OperatorMetaEnvVars(), tokenEnv(falconAdmission.Spec.FalconSecret)...),
			EnvFrom:      configEnvFrom(name+"-config", falconAdmission.Spec.FalconSecret),
			VolumeMounts: admissionDepVolumeMounts(name, registryCAConfigMapName, FalconKac),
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

	if falconAdmission.Spec.AdmissionConfig.DeployWatcherContainer() {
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
			Env:     append(admissionDepWatcherEnvVars(), tokenEnv(falconAdmission.Spec.FalconSecret)...),
			EnvFrom: configEnvFrom(name+"-config", falconAdmission.Spec.FalconSecret),
			Ports: []corev1.ContainerPort{
				{
					ContainerPort: common.FalconAdmissionWatcherPort,
					Name:          common.FalconAdmissionWatcherPortName,
					Protocol:      corev1.ProtocolTCP,
				},
			},
			VolumeMounts: admissionDepVolumeMounts(name, registryCAConfigMapName, FalconWatcher),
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
			Replicas: &enforcedSingleReplica,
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
					Affinity: getNodeAffinity(falconAdmission.Spec.AdmissionConfig.NodeAffinity),
					TopologySpreadConstraints: []corev1.TopologySpreadConstraint{
						{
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
					Volumes:            volumes,
					Tolerations:        falconAdmission.Spec.AdmissionConfig.Tolerations,
				},
			},
		},
	}
}

// configEnvFrom loads the sensor ConfigMap and, unless the user's falconSecret supplies the credentials, the
// operator-owned Secret holding the credentials set inline in the resource. The user's Secret is read per key by
// tokenEnv and apiCredentialEnv, so it is never loaded whole and no copy of it is made.
func configEnvFrom(configMapName string, fs falconv1alpha1.FalconSecret) []corev1.EnvFromSource {
	from := []corev1.EnvFromSource{{
		ConfigMapRef: &corev1.ConfigMapEnvSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: configMapName},
		},
	}}
	if !fs.Enabled {
		from = append(from, common.SensitiveEnvFrom(configMapName))
	}
	return from
}

// tokenEnv reads the provisioning token from the user's falconSecret Secret. The token is optional.
func tokenEnv(fs falconv1alpha1.FalconSecret) []corev1.EnvVar {
	if !fs.Enabled {
		return nil
	}
	return []corev1.EnvVar{common.FalconSecretEnv(common.ProvisioningTokenEnvName, fs.SecretName, common.FalconSecretProvisioningTokenKey, true)}
}

// apiCredentialEnv reads the Falcon API client ID and secret from the user's falconSecret Secret.
func apiCredentialEnv(fs falconv1alpha1.FalconSecret) []corev1.EnvVar {
	if !fs.Enabled {
		return nil
	}
	return []corev1.EnvVar{
		common.FalconSecretEnv(common.AgentClientIDEnvName, fs.SecretName, common.FalconSecretClientIDKey, false),
		common.FalconSecretEnv(common.AgentClientSecretEnvName, fs.SecretName, common.FalconSecretClientSecretKey, false),
	}
}

func admissionDepVolumeMounts(name string, registryCAConfigMapName string, container EAdmissionContainer) []corev1.VolumeMount {
	certPath := "/etc/docker/certs.d/falcon-admission-certs"

	volumeMounts := []corev1.VolumeMount{
		{
			Name:      "crowdstrike-falcon-vol0",
			MountPath: "/tmp",
		},
		{
			Name:      "crowdstrike-falcon-vol1",
			MountPath: "/var/private",
		},
	}

	if container == FalconClient {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      name + "-tls-certs",
			MountPath: "/run/secrets/tls",
			ReadOnly:  true,
		})
	}

	if container == FalconKac || container == FalconWatcher {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "crowdstrike-falcon-vol2",
			MountPath: "/var/falcon-watcher",
		})
	}

	if registryCAConfigMapName != "" {
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      registryCAConfigMapName,
			ReadOnly:  true,
			MountPath: certPath,
		})
	}

	return volumeMounts
}

// ImageAnalyzerDeploymentFromConfig returns a Deployment for the FCG-managed Image Analyzer component.
// It accepts flat fields instead of a full FalconImageAnalyzer CR so it can be used by the FCG component.
func ImageAnalyzerDeploymentFromConfig(
	name string,
	namespace string,
	component string,
	imageUri string,
	imagePullPolicy corev1.PullPolicy,
	imagePullSecrets []corev1.LocalObjectReference,
	serviceAccountName string,
	configMapName string,
	tlsSecretName string,
	spec falconv1alpha1.FalconClusterGuardImageAnalyzerSpec,
	falconSecret falconv1alpha1.FalconSecret,
) (*appsv1.Deployment, error) {
	selectorLabels := common.CRLabels("deployment", name, component)
	labels := maps.Clone(selectorLabels)
	labels[common.AppLabelKey] = common.FalconImageAnalyzerAgentServiceApp
	var replicaCount int32 = 1
	hostPathFile := corev1.HostPathFile
	var rootUid int64 = 0
	privileged := false
	allowPrivilegeEscalation := false
	resources := &corev1.ResourceRequirements{}
	if spec.Resources != nil {
		resources = spec.Resources
	}

	volumeSizeLimit := spec.VolumeSizeLimit
	if volumeSizeLimit == "" {
		volumeSizeLimit = "20Gi"
	}
	volumeMountPath := spec.VolumeMountPath
	if volumeMountPath == "" {
		volumeMountPath = "/tmp"
	}
	sizeLimit, err := resource.ParseQuantity(volumeSizeLimit)
	if err != nil {
		return nil, fmt.Errorf("invalid imageAnalyzer.sizeLimit %q: %w", volumeSizeLimit, err)
	}

	volumes := []corev1.Volume{
		{
			Name: "tmp-volume",
			VolumeSource: corev1.VolumeSource{
				EmptyDir: &corev1.EmptyDirVolumeSource{
					SizeLimit: &sizeLimit,
				},
			},
		},
		{
			Name: tlsSecretName + "-certs",
			VolumeSource: corev1.VolumeSource{
				Secret: &corev1.SecretVolumeSource{
					SecretName: tlsSecretName,
				},
			},
		},
	}

	volumeMounts := []corev1.VolumeMount{
		{
			Name:      "tmp-volume",
			MountPath: volumeMountPath,
		},
		{
			Name:      tlsSecretName + "-certs",
			MountPath: "/run/secrets/tls",
			ReadOnly:  true,
		},
	}

	if spec.AzureConfigPath != "" {
		volumes = append(volumes, corev1.Volume{
			Name: "azure-config",
			VolumeSource: corev1.VolumeSource{
				HostPath: &corev1.HostPathVolumeSource{
					Path: spec.AzureConfigPath,
					Type: &hostPathFile,
				},
			},
		})
		volumeMounts = append(volumeMounts, corev1.VolumeMount{
			Name:      "azure-config",
			MountPath: "/etc/kubernetes/azure.json",
		})
	}

	rollingUpdate := appsv1.RollingUpdateDeployment{}
	if spec.DepUpdateStrategy.RollingUpdate.MaxSurge != nil {
		rollingUpdate.MaxSurge = spec.DepUpdateStrategy.RollingUpdate.MaxSurge
	}
	if spec.DepUpdateStrategy.RollingUpdate.MaxUnavailable != nil {
		rollingUpdate.MaxUnavailable = spec.DepUpdateStrategy.RollingUpdate.MaxUnavailable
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
			Replicas: &replicaCount,
			Selector: &metav1.LabelSelector{
				MatchLabels: selectorLabels,
			},
			Strategy: appsv1.DeploymentStrategy{
				Type:          appsv1.RollingUpdateDeploymentStrategyType,
				RollingUpdate: &rollingUpdate,
			},
			Template: corev1.PodTemplateSpec{
				ObjectMeta: metav1.ObjectMeta{
					Labels: labels,
					Annotations: map[string]string{
						common.FalconContainerInjection: "disabled",
					},
				},
				Spec: corev1.PodSpec{
					Affinity:           getNodeAffinity(spec.NodeAffinity),
					ServiceAccountName: serviceAccountName,
					NodeSelector:       common.NodeSelector,
					PriorityClassName:  spec.PriorityClass.Name,
					Tolerations:        spec.Tolerations,
					ImagePullSecrets:   imagePullSecrets,
					Volumes:            volumes,
					Containers: []corev1.Container{
						{
							Name:            "falcon-image-analyzer",
							Image:           imageUri,
							ImagePullPolicy: imagePullPolicy,
							Args:            []string{"-runmode", "watcher"},
							SecurityContext: &corev1.SecurityContext{
								RunAsUser:                &rootUid,
								Privileged:               &privileged,
								AllowPrivilegeEscalation: &allowPrivilegeEscalation,
								Capabilities: &corev1.Capabilities{
									Drop: []corev1.Capability{"ALL"},
								},
								SeccompProfile: &corev1.SeccompProfile{
									Type: corev1.SeccompProfileTypeRuntimeDefault,
								},
							},
							Resources: *resources,
							Ports: []corev1.ContainerPort{
								{
									ContainerPort: spec.IARAgentService.Port,
									Name:          common.FalconImageAnalyzerAgentServicePortName,
									Protocol:      corev1.ProtocolTCP,
								},
							},
							Env:          append(common.OperatorMetaEnvVars(), apiCredentialEnv(falconSecret)...),
							EnvFrom:      configEnvFrom(configMapName, falconSecret),
							VolumeMounts: volumeMounts,
						},
					},
				},
			},
		},
	}, nil
}

func imageAnalyzerDepUpdateStrategy(imageAnalyzer *falconv1alpha1.FalconImageAnalyzer) appsv1.DeploymentStrategy {
	rollingUpdateSettings := appsv1.RollingUpdateDeployment{}

	if imageAnalyzer.Spec.ImageAnalyzerConfig.DepUpdateStrategy.RollingUpdate.MaxSurge != nil {
		rollingUpdateSettings.MaxSurge = imageAnalyzer.Spec.ImageAnalyzerConfig.DepUpdateStrategy.RollingUpdate.MaxSurge
	}

	if imageAnalyzer.Spec.ImageAnalyzerConfig.DepUpdateStrategy.RollingUpdate.MaxUnavailable != nil {
		rollingUpdateSettings.MaxUnavailable = imageAnalyzer.Spec.ImageAnalyzerConfig.DepUpdateStrategy.RollingUpdate.MaxUnavailable
	}

	return appsv1.DeploymentStrategy{
		Type:          appsv1.RollingUpdateDeploymentStrategyType,
		RollingUpdate: &rollingUpdateSettings,
	}
}

func admissionDepUpdateStrategy(admission *falconv1alpha1.FalconAdmission) appsv1.DeploymentStrategy {
	rollingUpdateSettings := appsv1.RollingUpdateDeployment{}

	if admission.Spec.AdmissionConfig.DepUpdateStrategy.RollingUpdate.MaxSurge != nil {
		rollingUpdateSettings.MaxSurge = admission.Spec.AdmissionConfig.DepUpdateStrategy.RollingUpdate.MaxSurge
	}

	if admission.Spec.AdmissionConfig.DepUpdateStrategy.RollingUpdate.MaxUnavailable != nil {
		rollingUpdateSettings.MaxUnavailable = admission.Spec.AdmissionConfig.DepUpdateStrategy.RollingUpdate.MaxUnavailable
	}

	return appsv1.DeploymentStrategy{
		Type:          appsv1.RollingUpdateDeploymentStrategyType,
		RollingUpdate: &rollingUpdateSettings,
	}
}

func admissionDepWatcherEnvVars() []corev1.EnvVar {
	envVars := []corev1.EnvVar{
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
	}

	return common.AppendUniqueEnvVars(envVars, common.OperatorMetaEnvVars())
}

func getNodeAffinity(nodeAffinity *corev1.NodeAffinity) *corev1.Affinity {
	if nodeAffinity != nil && !reflect.DeepEqual(nodeAffinity, corev1.NodeAffinity{}) {
		return &corev1.Affinity{NodeAffinity: nodeAffinity}
	}

	return &corev1.Affinity{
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
								Values: []string{
									"amd64",
									"arm64",
								},
							},
						},
					},
				},
			},
		},
	}
}
