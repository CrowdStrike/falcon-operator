package common

const (
	FalconContainerInjection                = "sensor.falcon-system.crowdstrike.com/injection"
	FalconContainerInjectorTLSName          = "injector-tls"
	FalconHostInstallDir                    = "/opt"
	FalconInitHostInstallDir                = "/host_opt"
	FalconDataDir                           = "/opt/CrowdStrike"
	FalconInitDataDir                       = "/host_opt/CrowdStrike/"
	FalconConfigDir                         = "/opt/CrowdStrike/config"
	FalconStoreFile                         = "/opt/CrowdStrike/falconstore"
	FalconInitStoreFile                     = "/host_opt/CrowdStrike/falconstore"
	FalconDaemonsetInitBinary               = "/opt/CrowdStrike/falcon-daemonset-init -i"
	FalconDaemonsetConfigureClusterIdBinary = "/opt/CrowdStrike/configure-cluster-id"
	FalconDaemonsetCleanupBinary            = "/opt/CrowdStrike/falcon-daemonset-init -u"
	FalconDaemonsetBinary                   = "/opt/CrowdStrike/falcon-daemonset-init"
	FalconContainerProbePath                = "/live"
	FalconAdmissionClientStartupProbePath   = "/startz"
	FalconAdmissionClientLivenessProbePath  = "/livez"
	FalconAdmissionStartupProbePath         = "/startz-kac"
	FalconAdmissionLivenessProbePath        = "/livez-kac"
	FalconAdmissionServiceHTTPSName         = "webhook-port"
	FalconServiceHTTPSName                  = "https"
	FalconServiceHTTPSPort                  = 443
	FalconAdmissionWatcherPortName          = "watcher-health"
	FalconAdmissionWatcherPort              = int32(4080)
	FalconAdmissionValidatingWebhookName    = "validating.admission.falcon.crowdstrike.com"
	FalconAdmissionClusterNameConfigMapName = "falcon-kac-meta"
	FalconAdmissionComponentName            = "kac"
	FalconAdmissionServiceApp               = "falcon-kac"
	FalconImageAnalyzerComponentName        = "iar"
	FalconImageAnalyzerAgentService         = "iar-agent-service"
	FalconImageAnalyzerAgentServiceApp      = "falcon-image-analyzer"
	FalconImageAnalyzerAgentServicePort     = 443
	FalconImageAnalyzerAgentServicePortName = "service-port"

	AppLabelKey              = "app"
	KubernetesComponentKey   = "app.kubernetes.io/component"
	KubernetesNameKey        = "app.kubernetes.io/name"
	KubernetesInstanceKey    = "app.kubernetes.io/instance"
	KubernetesManagedByKey   = "app.kubernetes.io/managed-by"
	FalconInstanceNameKey    = "crowdstrike.com/name"
	FalconInstanceKey        = "crowdstrike.com/instance"
	FalconComponentKey       = "crowdstrike.com/component"
	FalconManagedByKey       = "crowdstrike.com/managed-by"
	FalconPartOfKey          = "crowdstrike.com/part-of"
	FalconProviderKey        = "crowdstrike.com/provider"
	FalconCreatedKey         = "crowdstrike.com/created-by"
	FalconAdmissionReviewKey = "falcon.crowdstrike.com/admission-review"

	FalconOperatorVersionKey = "crowdstrike.com/operator-version"

	FalconKernelSensor        = "kernel_sensor"
	FalconSidecarSensor       = "container_sensor"
	FalconAdmissionController = "admission_controller"
	FalconImageAnalyzer       = "falcon-imageanalyzer"
	FalconClusterGuard        = "falcon-clusterguard"
	FalconFinalizer           = "falcon.crowdstrike.com/finalizer"
	FalconProviderValue       = "crowdstrike"
	FalconPartOfValue         = "Falcon"
	FalconCreatedValue        = "falcon-operator"
	FalconManagedByValue      = "controller-manager"
	FalconPriorityClassName   = "system-cluster-critical"

	SidecarServiceAccountName   = "falcon-operator-sidecar-sensor"
	FalconPullSecretName        = "crowdstrike-falcon-pull-secret"
	NodeServiceAccountName      = "falcon-operator-node-sensor"
	AdmissionServiceAccountName = "falcon-operator-admission-controller"
	NodeClusterRoleBindingName  = "falcon-operator-node-sensor-rolebinding"
	ImageServiceAccountName     = "falcon-operator-image-analyzer"

	// ClusterGuard Controller Module Vars
	ClusterGuardControllerNamespaceRoleName      = "falcon-clusterguard-namespace-role"
	ClusterGuardControllerServiceAccountName     = "falcon-cg-controller-sa"
	ClusterGuardControllerDeploymentName         = "falcon-clusterguard-controller"
	ClusterGuardControllerConfigMapName          = "falcon-clusterguard-config"
	ClusterGuardControllerClusterRoleBindingName = "falcon-clusterguard-security-crb"
	ClusterGuardControllerRoleName               = "falcon-clusterguard-role"
	ClusterGuardControllerRoleBindingName        = "falcon-clusterguard-rolebinding"
	ClusterGuardControllerResourceQuotaName      = "falcon-clusterguard-quota"
	ClusterGuardServiceApp                       = "falcon-clusterguard"
	ClusterGuardControllerWebhookServiceName     = "webhook"
	ClusterGuardControllerAPIServiceName         = "api"
	ClusterGuardControllerWebhookPort            = int32(4443)
	ClusterGuardControllerWebhookPortStr         = "4443"
	ClusterGuardControllerGRPCPort               = int32(50051)
	ClusterGuardControllerGRPCPortStr            = "50051"
	ClusterGuardControllerTLSSecretName          = "falcon-cg-controller-tls"
	ClusterGuardControllerTLSVolumeName          = "falcon-cg-controller-tls-certs"
	ClusterGuardControllerAPITLSSecretName       = "falcon-api-tls"
	ClusterGuardControllerAPICASecretName        = "falcon-api-ca"
	ClusterGuardControllerValidatingWebhookName  = "validating.falcon-kac.crowdstrike.com"
	ClusterGuardControllerReviewLabelKey         = "falcon-kac.crowdstrike.com/admission-review"
	ClusterGuardControllerComponentName          = "kac"
	ClusterGuardControllerRunAsUser              = int64(1234)
	// The clusterguard controller creates the install guard ValidatingWebhookConfiguration and its state Secret and
	// ConfigMap at runtime while uninstall protection is enabled. The VWC is owned by the InstallGuardOwner, which the
	// controller looks up by name.
	ClusterGuardInstallGuardOwnerName          = "falcon-clusterguard"
	ClusterGuardInstallGuardSecretName         = "falcon-fcg-install-guard"
	ClusterGuardInstallGuardStateConfigMapName = "falcon-fcg-install-guard-state"
	// Label the install guard webhook selects the workloads it protects by, with one value per workload.
	ClusterGuardInstallGuardTargetLabelKey                = "crowdstrike.com/install-guard-target"
	ClusterGuardControllerInstallGuardTargetLabelValue    = "fcg-controller"
	ClusterGuardNodeSensorInstallGuardTargetLabelValue    = "node-sensor"
	ClusterGuardImageAnalyzerInstallGuardTargetLabelValue = "iar"

	// Node Sensor Module Vars
	ClusterGuardNodeSensorDaemonSetName             = "falcon-sensor"
	ClusterGuardNodeSensorCleanupDaemonSetName      = "falcon-sensor-cleanup"
	ClusterGuardNodeSensorContainerName             = "falcon-node-sensor"
	ClusterGuardNodeSensorTLSVolumeName             = "falcon-node-sensor-tls-certs"
	ClusterGuardNodeSensorServiceAccountName        = "falcon-node-sensor-sa"
	ClusterGuardNodeSensorConfigMapName             = "falcon-sensor-config"
	ClusterGuardNodeSensorPriorityClassName         = "falcon-clusterguard-node-security-critical"
	ClusterGuardNodeSensorClusterRoleBindingName    = "falcon-clusterguard-node-crb"
	ClusterGuardNodeSensorCleanupServiceAccountName = "falcon-node-sensor-sa-node-cleanup"
	ClusterGuardNodeSensorTLSSecretName             = "falcon-node-sensor-tls"
	ClusterGuardProxyServiceName                    = "falcon-proxy"
	ClusterGuardProxyPortName                       = "proxy"
	ClusterGuardProxyTLSVolumeName                  = "proxy-tls"
	ClusterGuardProxyServicePort                    = int32(80)
	ClusterGuardProxyMountPath                      = "/opt/CrowdStrike/certs"

	// Operator-owned cert-manager objects that issue the API mTLS certificates. The leaf Certificates are named
	// after their Secrets.
	ClusterGuardGRPCSelfSignedIssuerName = "falcon-grpc-selfsigned"
	ClusterGuardGRPCCACertificateName    = "falcon-grpc-ca"
	ClusterGuardGRPCCAIssuerName         = "falcon-grpc-ca-issuer"

	// Shared between Cluster Guard Controller and Node Sensor modules
	ClusterGuardComponentName           = "falcon-clusterguard"
	ClusterGuardNodeSensorComponentName = "node_sensor"
	ClusterGuardAPIServiceName          = "api"

	// app.kubernetes.io name/component values
	ClusterGuardNodeSensorAppName      = "falcon-sensor"
	ClusterGuardNodeCleanupAppName     = "falcon-clusterguard-node-cleanup"
	ClusterGuardControllerAppComponent = "fcg-controller"

	// FCG component ClusterRole names (installed by kustomize, referenced by component CRBs)
	ClusterGuardControllerClusterRoleName = "falcon-operator-falcon-clusterguard-resource-reader"
	ClusterGuardNodeSensorClusterRoleName = "falcon-operator-falcon-sensor-access-role"

	// FCG-owned Image Analyzer module constants
	FCGImageAnalyzerServiceAccountName = "falcon-fcg-iar-sa"
	FCGImageAnalyzerConfigMapName      = "falcon-fcg-iar-config"
	FCGImageAnalyzerDeploymentName     = "falcon-image-analyzer"
	FCGImageAnalyzerTLSSecretName      = "falcon-fcg-iar-tls"
	FCGImageAnalyzerCRBName            = "falcon-fcg-iar-crb"
	// "falcon-operator-" namePrefix from config/default/kustomization.yaml is applied at deploy time
	FCGImageAnalyzerClusterRoleName = "falcon-operator-falcon-image-analyzer-role"
	FCGImageAnalyzerComponentName   = "fcg-iar"

	// GKE Autopilot requires names to have an exact match for WorkloadAllowlists
	GKEAutoPilotConfigMapName = "falcon-node-sensor-config"
	// GKEAutoPilotSecretName is the Secret the FalconNodeSensor WorkloadAllowlist lists for the sensor container's
	// envFrom, as the falcon-sensor Helm chart names it. The operator names its copy of the sensitive values after it.
	GKEAutoPilotSecretName = "falcon-node-sensor-secret"
	// ClusterGuardGKEAutoPilotSecretName is the Secret the FalconClusterGuard node sensor WorkloadAllowlist lists for
	// the sensor container's envFrom, as the falcon-clusterguard Helm chart names it.
	ClusterGuardGKEAutoPilotSecretName  = "falcon-clusterguard-secret"
	GKEAutoPilotAllowListLabelKey       = "cloud.google.com/matching-allowlist"
	GKEAutoPilotDeployDSAllowlistPrefix = "crowdstrike-falconsensor-deploy-allowlist"
	GKEAutoPilotCleanupAllowlistPrefix  = "crowdstrike-falconsensor-cleanup-allowlist"
)
