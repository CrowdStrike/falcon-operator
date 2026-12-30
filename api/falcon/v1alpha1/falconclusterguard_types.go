package v1alpha1

import (
	"time"

	arv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/util/intstr"
)

const (
	ClusterGuardAdmissionControlEnabledDefault = false
	ClusterGuardAdmissionControlTimeoutDefault = int32(10)
	ClusterGuardWatchEventsEnabledDefault      = true
	ClusterGuardSnapshotsEnabledDefault        = true
	ClusterGuardSnapshotIntervalDefault        = 22
	ClusterGuardWatcherPortDefault             = int32(4080)
	ClusterGuardNodeCleanupTimeoutDefault      = 5 * time.Minute

	DisableClusterGuardControllerAck = "I understand this disables K8s metadata collection and degrades node sensor visibility"
)

// FalconClusterGuardRegistryType specifies the type of registry used for Cluster Guard images
type FalconClusterGuardRegistryType string

const (
	// RegistryTypeFalconClusterGuardCrowdStrike uses the CrowdStrike registry (default)
	RegistryTypeFalconClusterGuardCrowdStrike FalconClusterGuardRegistryType = "crowdstrike"
	// RegistryTypeFalconClusterGuardPrivate uses a private registry configured via ImagePullSecrets or cloud-specific settings
	RegistryTypeFalconClusterGuardPrivate FalconClusterGuardRegistryType = "private"
)

// FalconClusterGuardRegistrySpec configures the registry source for Cluster Guard images
type FalconClusterGuardRegistrySpec struct {
	// Type specifies whether to use CrowdStrike's registry or a private registry
	// +kubebuilder:default=crowdstrike
	// +kubebuilder:validation:Enum=crowdstrike;private
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Registry Type",order=1
	Type FalconClusterGuardRegistryType `json:"type,omitempty"`
}

// FalconBuildStage specifies the CrowdStrike registry build stage to pull images from
// +kubebuilder:validation:Enum=release;stage
type FalconBuildStage string

const (
	// BuildStageRelease pulls images from the release build stage (default)
	BuildStageRelease FalconBuildStage = "release"
	// BuildStageStage pulls images from the stage build stage
	BuildStageStage FalconBuildStage = "stage"
)

// FalconClusterGuardInternal configures settings used for internal CrowdStrike testing only
type FalconClusterGuardInternal struct {
	// BuildStage selects the CrowdStrike registry build stage used when discovering the Cluster Guard image.
	// Only used when the image is discovered from the CrowdStrike registry: image is not set, registry.type is crowdstrike, and Falcon API credentials are configured.
	// +kubebuilder:default=release
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Build Stage",order=1
	// +optional
	BuildStage FalconBuildStage `json:"buildStage,omitempty"`
}

// GetBuildStage returns the configured build stage, defaulting to release.
func (i FalconClusterGuardInternal) GetBuildStage() FalconBuildStage {
	if i.BuildStage == "" {
		return BuildStageRelease
	}
	return i.BuildStage
}

// FalconClusterGuardNodeSpec defines configuration for the node sensor DaemonSet deployed by FalconClusterGuard.
// +kubebuilder:validation:XValidation:rule="!has(self.priorityClass) || !has(self.priorityClass.value) || (has(self.priorityClass.deploy) && self.priorityClass.deploy) || (!has(self.priorityClass.name) && has(self.gke) && has(self.gke.autopilot) && self.gke.autopilot)",message="priorityClass.value requires priorityClass.deploy to be true, or gke.autopilot without priorityClass.name"
type FalconClusterGuardNodeSpec struct {
	// Enabled controls whether the node sensor DaemonSet is deployed. Defaults to true.
	// +kubebuilder:default:=true
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Enable Node Sensor",order=1
	Enabled *bool `json:"enabled,omitempty"`

	// Falcon sensor settings for the node sensor that override the top-level falcon settings.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon CTL Option Overrides",order=2
	Falcon FalconClusterGuardFalconOverrides `json:"falcon,omitempty"`

	// Specifies tolerations for custom taints. Defaults to allowing scheduling on all nodes.
	// +optional
	// +kubebuilder:default:={{key: "node-role.kubernetes.io/master", operator: "Exists", effect: "NoSchedule"}, {key: "node-role.kubernetes.io/control-plane", operator: "Exists", effect: "NoSchedule"}, {key: "node-role.kubernetes.io/infra", operator: "Exists", effect: "NoSchedule"}, {key: "kubernetes.azure.com/scalesetpriority", operator: "Equal", value: "spot", effect: "NoSchedule"}}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,order=4
	Tolerations *[]corev1.Toleration `json:"tolerations"`

	// Specifies node affinity for scheduling the DaemonSet. Defaults to allowing scheduling on all nodes.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,order=5
	NodeAffinity corev1.NodeAffinity `json:"nodeAffinity,omitempty"`

	// Type of DaemonSet update. Can be "RollingUpdate" or "OnDelete". Default is RollingUpdate.
	// +kubebuilder:default={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="DaemonSet Update Strategy",order=6
	DSUpdateStrategy FalconClusterGuardUpdateStrategy `json:"updateStrategy,omitempty"`

	// Kills pod after a specificed amount of time (in seconds). Default is 60 seconds.
	// +kubebuilder:default:=60
	// +operator-sdk:csv:customresourcedefinitions:type=spec,order=7
	TerminationGracePeriod *int64 `json:"terminationGracePeriod,omitempty"`

	// Add metadata to the DaemonSet Service Account for IAM roles.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	ServiceAccount FalconClusterGuardNodeServiceAccount `json:"serviceAccount,omitempty"`

	// Disables the cleanup of the sensor through DaemonSet on the nodes. The nodes keep their Agent ID (AID), so a node
	// sensor deployed to them again reuses it.
	// Disabling might have unintended consequences for certain operations such as sensor downgrading.
	// +kubebuilder:default=false
	// +operator-sdk:csv:customresourcedefinitions:type=spec,order=8
	DisableCleanup *bool `json:"disableCleanup,omitempty"`

	// How long node cleanup waits without any node finishing before deletion proceeds without the remaining nodes.
	// The wait restarts whenever another node finishes, so large clusters that are still making progress are not cut
	// short. Nodes that have not finished keep /opt/CrowdStrike. Shortening it on a FalconClusterGuard
	// being deleted ends a stalled node cleanup on the next pass. Default is 5m.
	// +kubebuilder:default:="5m"
	// +kubebuilder:validation:Type:=string
	// +kubebuilder:validation:Format:=duration
	// +kubebuilder:validation:Pattern=`^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$`
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="cleanupTimeout must be greater than 0"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Node Cleanup Timeout",order=8
	CleanupTimeout *metav1.Duration `json:"cleanupTimeout,omitempty"`

	// Configure resource requests and limits for the DaemonSet Sensor.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Sensor Resources",order=9
	SensorResources FalconClusterGuardResources `json:"resources,omitempty"`

	// Enables the use of GKE Autopilot.
	// +kubebuilder:default={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="GKE Autopilot Settings",order=11
	GKE FalconClusterGuardAutoPilot `json:"gke,omitempty"`

	// Enable priority class for the DaemonSet. This is useful for GKE Autopilot clusters, but can be set for any cluster.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Priority Class",order=12
	PriorityClass FalconClusterGuardPriorityClassConfig `json:"priorityClass,omitempty"`

	// Guardian configures the Guardian Local Proxy on the node sensor.
	// +kubebuilder:default={}
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Guardian Proxy Configuration",order=13
	Guardian FalconClusterGuardGuardian `json:"guardian,omitempty"`

	// DNSConfig defines DNS parameters for the node sensor pods, applied to podSpec.dnsConfig.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="DNS Config",order=14
	DNSConfig *corev1.PodDNSConfig `json:"dnsConfig,omitempty"`
}

// FalconClusterGuardController defines configuration for the Cluster Guard Controller deployed by FalconClusterGuard.
type FalconClusterGuardController struct {
	// To prevent the Falcon Cluster Guard Controller from being deployed, set this field to:
	// "I understand this disables K8s metadata collection and degrades node sensor visibility"
	// WARNING: Disabling the controller removes Kubernetes metadata collection and degrades node sensor visibility.
	// +kubebuilder:validation:Enum="I understand this disables K8s metadata collection and degrades node sensor visibility"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Disable Falcon Cluster Guard Controller",order=1
	// +optional
	DisableClusterGuardController string `json:"disableClusterGuardController,omitempty"`

	// Falcon sensor settings for the Falcon Cluster Guard Controller that override the top-level falcon settings.
	// +optional
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon CTL Option Overrides",order=2
	Falcon FalconClusterGuardFalconOverrides `json:"falcon,omitempty"`

	// Define annotations that will be passed down to Falcon Cluster Guard Controller  service account. This is useful for passing along AWS IAM Role or GCP Workload Identity.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Service Account Configuration",order=7
	ServiceAccount FalconClusterGuardControllerServiceAccount `json:"serviceAccount,omitempty"`

	// Port on which the Falcon Cluster Guard Controller container will listen for requests.
	// +kubebuilder:default:=4443
	// +kubebuilder:validation:Minimum:=1024
	// +kubebuilder:validation:Maximum:=65535
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller Container Port",order=4,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:number"}
	ContainerPort *int32 `json:"containerPort,omitempty"`

	// Port on which the Falcon Cluster Guard Watcher container will listen for health probes.
	// +kubebuilder:default:=4080
	// +kubebuilder:validation:Minimum:=1024
	// +kubebuilder:validation:Maximum:=65535
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Watcher HTTP Port",order=5,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:number"}
	WatcherPort *int32 `json:"watcherPort,omitempty"`

	// Configure TLS settings for the Falcon Cluster Guard Controller Controller
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller TLS Configuration",order=8
	TLS FalconClusterGuardControllerTLS `json:"tls,omitempty"`

	// For custom DNS configurations when .svc requires a domain for services.
	// For example if service.my-namespace.svc doesn't resolve and the cluster uses
	// service.my-namespace.svc.testing.io, you would add testing.io as the value below.
	// When set, the admission webhook is called by URL at webhook.<installNamespace>.svc.<domainName>
	// instead of through its Service, and that name is added to the webhook certificate.
	// +kubebuilder:validation:Pattern=`^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$`
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Domain Name",order=24
	// +optional
	DomainName string `json:"domainName,omitempty"`

	// Configure the failure policy for the Falcon Cluster Guard Controller admission webhook.
	// +kubebuilder:default:=Ignore
	// +kubebuilder:validation:Enum=Ignore;Fail
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller Admission Webhook Failure Policy",order=6
	FailurePolicy arv1.FailurePolicyType `json:"failurePolicy,omitempty"`

	// Ignore admission control for a specific set of namespaces.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Ignore Namespace List",order=12
	DisabledNamespaces FalconClusterGuardControllerNamespace `json:"disabledNamespaces,omitempty"`

	// Determines if Kubernetes resources are watched for cluster visibility.
	// +kubebuilder:default:=true
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Enable Resource Watcher",order=14
	WatcherEnabled *bool `json:"watcherEnabled,omitempty"`

	// Determines if snapshots of Kubernetes resources are periodically taken for cluster visibility.
	// +kubebuilder:default:=true
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Enable Resource Snapshots",order=15
	SnapshotsEnabled *bool `json:"snapshotsEnabled,omitempty"`

	// Time interval between two snapshots of Kubernetes resources in the cluster.
	// +kubebuilder:default:="22h"
	// +kubebuilder:validation:Type:=string
	// +kubebuilder:validation:Format:=duration
	// +kubebuilder:validation:Pattern=`^([0-9]+(\.[0-9]+)?(ns|us|µs|ms|s|m|h))+$`
	// +kubebuilder:validation:XValidation:rule="duration(self) > duration('0s')",message="snapshotsInterval must be greater than 0"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Time Interval Between Two Snapshots",order=16
	SnapshotsInterval *metav1.Duration `json:"snapshotsInterval,omitempty"`

	// Determines if the Cluster Guard Controller admission webhook is enabled.
	// +kubebuilder:default:=false
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Enable Admission Control",order=18
	AdmissionControlEnabled *bool `json:"admissionControlEnabled,omitempty"`

	// How long, in seconds, the API server waits for the admission webhook before applying failurePolicy. Every
	// admission webhook entry uses the same value. With failurePolicy Fail, a longer timeout makes resource creation wait
	// longer when the webhook is slow to respond.
	// +kubebuilder:default:=10
	// +kubebuilder:validation:Minimum:=1
	// +kubebuilder:validation:Maximum:=30
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Admission Webhook Timeout Seconds",order=18,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:number"}
	AdmissionControlTimeoutSeconds *int32 `json:"admissionControlTimeoutSeconds,omitempty"`

	// Determines if the Cluster Guard Controller watches for configMap events.
	// +kubebuilder:default:=true
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Enable ConfigMap Event Watcher",order=17
	ConfigMapWatcherEnabled *bool `json:"configMapWatcherEnabled,omitempty"`

	// Currently ignored and internally set to 1.
	// +kubebuilder:default:=2
	// +kubebuilder:validation:Minimum:=0
	// +kubebuilder:validation:Maximum:=65535
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller Replica Count",order=5,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:number"}
	Replicas *int32 `json:"replicas,omitempty"`

	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller Client Resources",order=9,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:resourceRequirements"}
	// +kubebuilder:default:={"limits":{"memory":"384Mi"},"requests":{"cpu":"250m","memory":"384Mi"}}
	ResourcesClient *corev1.ResourceRequirements `json:"resourcesClient,omitempty"`

	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller Client Resources",order=9,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:resourceRequirements"}
	// +kubebuilder:default:={"limits":{"memory":"128Mi"},"requests":{"cpu":"100m","memory":"128Mi"}}
	ResourcesClientNoWebhook *corev1.ResourceRequirements `json:"resourcesClientNoWebhook,omitempty"`

	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller Watcher Resources",order=18,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:resourceRequirements"}
	// +kubebuilder:default:={"limits":{"memory":"512Mi"},"requests":{"cpu":"250m","memory":"512Mi"}}
	ResourcesWatcher *corev1.ResourceRequirements `json:"resourcesWatcher,omitempty"`

	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller falcon-ac Resources",order=10,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:resourceRequirements"}
	// +kubebuilder:default:={"limits":{"memory":"256Mi"},"requests":{"cpu":"100m","memory":"256Mi"}}
	ResourcesAC *corev1.ResourceRequirements `json:"resources,omitempty"`

	// Type of Deployment update. Can be "RollingUpdate" or "OnDelete". Default is RollingUpdate.
	// +kubebuilder:default:={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Deployment Update Strategy",order=11
	DepUpdateStrategy FalconClusterGuardControllerUpdateStrategy `json:"updateStrategy,omitempty"`

	// Specifies node affinity for scheduling the Falcon Cluster Guard Controller.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,order=19
	NodeAffinity *corev1.NodeAffinity `json:"nodeAffinity,omitempty"`

	// Specifies tolerations for scheduling the Falcon Cluster Guard Controller.
	// +kubebuilder:default:={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,order=20
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`

	// Minimum TLS version accepted by the webhook server. Valid values are "TLS1.2" and "TLS1.3".
	// When unset the server default is used.
	// +kubebuilder:validation:Enum=TLS1.2;TLS1.3
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Minimum TLS Version",order=22
	// +optional
	TLSVersionMinimum *string `json:"tlsVersionMinimum,omitempty"`

	// Maximum number of pods allowed with the system-cluster-critical priority class.
	// Controls the ResourceQuota for the Cluster Guard Controller namespace. Defaults to 2.
	// +kubebuilder:default:=2
	// +kubebuilder:validation:Minimum:=0
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Resource Quota Pods",order=23
	// +optional
	ResourceQuotaPods *int32 `json:"resourceQuotaPods,omitempty"`
}

func (s *FalconClusterGuardNodeSpec) IsEnabled() bool {
	return s.Enabled == nil || *s.Enabled
}

// GetCleanupTimeout returns how long node cleanup waits without any node finishing.
func (s *FalconClusterGuardNodeSpec) GetCleanupTimeout() time.Duration {
	if s.CleanupTimeout == nil {
		return ClusterGuardNodeCleanupTimeoutDefault
	}
	return s.CleanupTimeout.Duration
}

// DeploysPriorityClass reports whether the operator creates the node sensor PriorityClass. GKE Autopilot needs one,
// so it is deployed there unless the user names an existing class.
func (s *FalconClusterGuardNodeSpec) DeploysPriorityClass() bool {
	if s.PriorityClass.Deploy != nil && *s.PriorityClass.Deploy {
		return true
	}
	return s.PriorityClass.Name == "" && s.GKE.Enabled != nil && *s.GKE.Enabled
}

func (s *FalconClusterGuardController) IsEnabled() bool {
	return s.DisableClusterGuardController != DisableClusterGuardControllerAck
}

func (s *FalconClusterGuardController) GetAdmissionControlEnabled() bool {
	if s.AdmissionControlEnabled == nil {
		return ClusterGuardAdmissionControlEnabledDefault
	}
	return *s.AdmissionControlEnabled
}

func (s *FalconClusterGuardController) GetAdmissionControlTimeoutSeconds() int32 {
	if s.AdmissionControlTimeoutSeconds == nil {
		return ClusterGuardAdmissionControlTimeoutDefault
	}
	return *s.AdmissionControlTimeoutSeconds
}

func (s *FalconClusterGuardController) GetWatcherEnabled() bool {
	if s.WatcherEnabled == nil {
		return WatcherEnabledDefault
	}
	return *s.WatcherEnabled
}

func (s *FalconClusterGuardController) GetSnapshotsEnabled() bool {
	if s.SnapshotsEnabled == nil {
		return SnapshotsEnabledDefault
	}
	return *s.SnapshotsEnabled
}

func (s *FalconClusterGuardController) GetSnapshotsInterval() time.Duration {
	if s.SnapshotsInterval == nil {
		return SnapshotsIntervalDefault * time.Hour
	}
	return s.SnapshotsInterval.Duration
}

func (s *FalconClusterGuardController) GetWatcherPort() int32 {
	if s.WatcherPort == nil {
		return ClusterGuardWatcherPortDefault
	}
	return *s.WatcherPort
}

func (s *FalconClusterGuardController) GetConfigMapWatcherEnabled() bool {
	if s.ConfigMapWatcherEnabled == nil {
		return ConfigMapWatcherEnabledDefault
	}
	return *s.ConfigMapWatcherEnabled
}

// FalconClusterGuardFalconOverrides overrides the top-level falcon sensor settings for one component, for example to
// raise the trace level of the node sensor only. A field left unset uses the top-level value. The CID is only set at the
// top level, and the provisioning token only comes from the FalconSecret, so neither can be overridden per component.
type FalconClusterGuardFalconOverrides struct {
	// Disable the Falcon Sensor's use of a proxy.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Disable Falcon Proxy",order=1,xDescriptors="urn:alm:descriptor:com.tectonic.ui:booleanSwitch"
	APD *bool `json:"apd,omitempty"`

	// The application proxy host to use for Falcon sensor proxy configuration.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Proxy Host",order=2
	APH string `json:"aph,omitempty"`

	// The application proxy port to use for Falcon sensor proxy configuration.
	// +kubebuilder:validation:Minimum:=0
	// +kubebuilder:validation:Maximum:=65535
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Proxy Port",order=3,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:number"}
	APP *int `json:"app,omitempty"`

	// Utilize default or Pay-As-You-Go billing.
	// +kubebuilder:validation:Enum:=default;metered
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Billing",order=6
	Billing string `json:"billing,omitempty"`

	// Sensor grouping tags are optional, user-defined identifiers that can used to group and filter hosts. Allowed characters: all alphanumerics, '/', '-', and '_'.
	// Replaces the top-level tags rather than adding to them.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Sensor Grouping Tags",order=4
	Tags []string `json:"tags,omitempty"`

	// Set sensor trace level.
	// +kubebuilder:validation:Enum:=none;err;warn;info;debug
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Trace Level",order=5
	Trace string `json:"trace,omitempty"`
}

// ApplyTo returns base with the fields set in o replacing base's.
func (o FalconClusterGuardFalconOverrides) ApplyTo(base FalconSensor) FalconSensor {
	if o.APD != nil {
		base.APD = o.APD
	}
	if o.APH != "" {
		base.APH = o.APH
	}
	if o.APP != nil {
		base.APP = o.APP
	}
	if o.Billing != "" {
		base.Billing = o.Billing
	}
	if len(o.Tags) > 0 {
		base.Tags = o.Tags
	}
	if o.Trace != "" {
		base.Trace = o.Trace
	}
	return base
}

// FalconClusterGuardFalconSensor configures the Falcon sensor settings shared by every FalconClusterGuard component.
// It has no provisioning token: that, like the API credentials, only comes from the FalconSecret.
type FalconClusterGuardFalconSensor struct {
	// Falcon Customer ID (CID)
	// +kubebuilder:validation:Pattern:="^[0-9a-fA-F]{32}-[0-9a-fA-F]{2}$"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Customer ID (CID)",order=1
	CID *string `json:"cid,omitempty"`

	// Disable the Falcon Sensor's use of a proxy.
	// +kubebuilder:default:=false
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Disable Falcon Proxy",order=3,xDescriptors="urn:alm:descriptor:com.tectonic.ui:booleanSwitch"
	APD *bool `json:"apd,omitempty"`

	// The application proxy host to use for Falcon sensor proxy configuration.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Proxy Host",order=4
	APH string `json:"aph,omitempty"`

	// The application proxy port to use for Falcon sensor proxy configuration.
	// +kubebuilder:validation:Minimum:=0
	// +kubebuilder:validation:Maximum:=65535
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Proxy Port",order=5,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:number"}
	APP *int `json:"app,omitempty"`

	// Utilize default or Pay-As-You-Go billing.
	// +kubebuilder:validation:Enum:=default;metered
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Billing",order=8
	Billing string `json:"billing,omitempty"`

	// Sensor grouping tags are optional, user-defined identifiers that can used to group and filter hosts. Allowed characters: all alphanumerics, '/', '-', and '_'.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Sensor Grouping Tags",order=6
	Tags []string `json:"tags,omitempty"`

	// Set sensor trace level.
	// +kubebuilder:validation:Enum:=none;err;warn;info;debug
	// +kubebuilder:default:=none
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Trace Level",order=7
	Trace string `json:"trace,omitempty"`
}

// FalconClusterGuardFalconAPI configures how your local Falcon operator reaches the CrowdStrike Falcon platform.
// The API client ID and secret are not part of it: they only come from the FalconSecret.
type FalconClusterGuardFalconAPI struct {
	// Cloud Region defines CrowdStrike Falcon Cloud Region to which the operator will connect and register.
	// +kubebuilder:validation:Enum=autodiscover;us-1;us-2;us-3;eu-1;us-gov-1;us-gov-2
	// +kubebuilder:default=autodiscover
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="CrowdStrike Falcon Cloud Region",order=3
	CloudRegion string `json:"cloud_region,omitempty"`

	// Falcon Customer ID (CID) Override (optional, default is derived from the API Key pair)
	// +kubebuilder:validation:Pattern="^[0-9a-fA-F]{32}-[0-9a-fA-F]{2}$"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Customer ID (CID)",order=4
	CID *string `json:"cid,omitempty"`

	// Specifies the hostname of the API endpoint to use, for example api.crowdstrike.com. When set, cloud_region is
	// not used to select the API endpoint. If blank, the API endpoint of cloud_region is used.
	// +kubebuilder:validation:Pattern=`^[a-zA-Z0-9]([-a-zA-Z0-9]*[a-zA-Z0-9])?(\.[a-zA-Z0-9]([-a-zA-Z0-9]*[a-zA-Z0-9])?)*(:[0-9]+)?$`
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="API Host Override",order=5
	// +optional
	HostOverride string `json:"host_override,omitempty"`
}

// FalconClusterGuardSpec defines the desired state of FalconClusterGuard
type FalconClusterGuardSpec struct {
	// InstallNamespace is the namespace where the Falcon Cluster Guard resources will be deployed
	// +kubebuilder:default:=falcon-system
	// +optional
	InstallNamespace string `json:"installNamespace,omitempty"`

	// CrowdStrike Falcon sensor configuration
	// +kubebuilder:default:={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Sensor Configuration",order=1
	Falcon FalconClusterGuardFalconSensor `json:"falcon,omitempty"`

	// FalconAPI configures connection from your local Falcon operator to CrowdStrike Falcon platform.
	// The API client ID and secret are provided only through falconSecret.
	//
	// When falconSecret is enabled, it will pull the sensor from registry.crowdstrike.com and deploy the appropriate sensor to the cluster.
	//
	// If using the API is not desired, the sensor can be manually configured by setting the Image field.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Platform API Configuration",order=2
	// +optional
	FalconAPI *FalconClusterGuardFalconAPI `json:"falcon_api,omitempty"`

	// FalconSecret names an existing k8s secret that is the ONLY way to provide the Falcon API client ID and secret
	// and the provisioning token to FalconClusterGuard; none of them can be set in this resource.
	// It is required unless registry.type is private and imageAnalyzer is not enabled.
	// The following keys are read from the secret:
	//   falcon-client-id
	//   falcon-client-secret
	//   falcon-cid
	//   falcon-provisioning-token
	// +kubebuilder:default={"enabled": false}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Platform Secrets Configuration",order=2
	FalconSecret FalconSecret `json:"falconSecret,omitempty"`

	// PRERELASE - review if we need to rename this.
	// Registry configures the container image registry used for the Cluster Guard image.
	// +kubebuilder:default={"type":"crowdstrike"}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Registry Configuration",order=3
	// +optional
	Registry FalconClusterGuardRegistrySpec `json:"registry,omitempty"`

	// Location of the Falcon sensor image. Used for all deployed components. Use only when mirroring the image to a custom repository.
	// +kubebuilder:validation:Pattern="^.*:.*$"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,order=4
	Image string `json:"image,omitempty"`

	// +kubebuilder:default=IfNotPresent
	// +kubebuilder:validation:Enum=Always;IfNotPresent;Never
	// +operator-sdk:csv:customresourcedefinitions:type=spec,order=5
	ImagePullPolicy corev1.PullPolicy `json:"imagePullPolicy,omitempty"`

	// ImagePullSecrets is an optional list of references to secrets used for pulling images across all deployed components.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,order=6
	ImagePullSecrets []corev1.LocalObjectReference `json:"imagePullSecrets,omitempty"`

	// Version of the Falcon Cluster Guard image to install for all components (e.g. "7.33", "7.33.0", "7.33.0-1409").
	// When the image is discovered from the CrowdStrike registry, the newest tag in the internal.buildStage repository that
	// starts with this version is used; the newest tag is used when it is not set. Ignored when the image is not discovered.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Version",order=7
	// +optional
	Version *string `json:"version,omitempty"`

	// ClusterName is the cluster name reported by every deployed component. The cluster name is usually discovered on
	// managed Kubernetes (e.g. EKS, GKE, AKS). Set it when it cannot be discovered, for example on self-hosted clusters.
	// +kubebuilder:validation:Pattern="^[0-9a-zA-Z]{1}[0-9a-zA-Z_-]{1,99}$"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Cluster Name",order=7
	// +optional
	ClusterName *string `json:"clusterName,omitempty"`

	// ClusterGuardControllerConfig configures the controller deployed alongside FalconClusterGuard.
	// +kubebuilder:default={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller Configuration",order=8
	ClusterGuardControllerConfig FalconClusterGuardController `json:"controller,omitempty"`

	// NodeSensor configures the node sensor DaemonSet deployed alongside FalconClusterGuard.
	// +kubebuilder:default={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Node Sensor Configuration",order=9
	NodeSensor FalconClusterGuardNodeSpec `json:"nodeSensor,omitempty"`

	// ImageAnalyzer configures the Image Analyzer Deployment deployed alongside FalconClusterGuard.
	// +kubebuilder:default={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Image Analyzer Configuration",order=10
	ImageAnalyzer FalconClusterGuardImageAnalyzerSpec `json:"imageAnalyzer,omitempty"`

	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Configurations used for internal testing",order=11
	// +kubebuilder:default={}
	// +optional
	Internal FalconClusterGuardInternal `json:"internal,omitempty"`

	// CertManager has cert-manager issue the FalconClusterGuard certificates instead of the operator.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="cert-manager Configuration",order=12
	// +kubebuilder:default={}
	// +optional
	CertManager FalconClusterGuardCertManager `json:"certManager,omitempty"`
}

// +kubebuilder:object:root=true
// +kubebuilder:subresource:status
// +kubebuilder:resource:scope=Cluster,shortName=fcg,categories={falcon}
// The rules sit on the resource rather than on FalconClusterGuardSpec: FalconDeployment embeds that spec with its
// defaults applied even when deployClusterGuard is false, where the rules must not apply. "namespace" is a reserved
// CEL word, hence __namespace__.
// +kubebuilder:validation:XValidation:rule="(has(self.spec.registry) && has(self.spec.registry.type) && self.spec.registry.type == 'private' && !(has(self.spec.imageAnalyzer) && has(self.spec.imageAnalyzer.enabled) && self.spec.imageAnalyzer.enabled)) || (has(self.spec.falconSecret) && self.spec.falconSecret.enabled)",message="falconSecret.enabled must be true when registry.type is crowdstrike (the default) or imageAnalyzer.enabled is true: FalconClusterGuard reads the Falcon API credentials only from falconSecret"
// On GKE Autopilot the WorkloadAllowlist matches the node sensor container's secretRef, which is the user's falconSecret, so only the names it lists work. A disabled node sensor does not run there.
// +kubebuilder:validation:XValidation:rule="!has(self.spec.falconSecret) || !self.spec.falconSecret.enabled || !has(self.spec.nodeSensor) || !has(self.spec.nodeSensor.gke) || !has(self.spec.nodeSensor.gke.autopilot) || !self.spec.nodeSensor.gke.autopilot || (has(self.spec.nodeSensor.enabled) && !self.spec.nodeSensor.enabled) || (has(self.spec.falconSecret.secretName) && self.spec.falconSecret.secretName in ['falcon-clusterguard-secret', 'falcon-node-sensor-secret'])",message="falconSecret.secretName must be \"falcon-clusterguard-secret\" or \"falcon-node-sensor-secret\" when nodeSensor.gke.autopilot is true: the GKE Autopilot WorkloadAllowlist lists only those names"
// +kubebuilder:validation:XValidation:rule="!has(self.spec.falconSecret) || !self.spec.falconSecret.enabled || (has(self.spec.falconSecret.__namespace__) && self.spec.falconSecret.__namespace__ != '' && has(self.spec.falconSecret.secretName) && self.spec.falconSecret.secretName != '')",message="falconSecret.namespace and falconSecret.secretName are required when falconSecret.enabled is true"
// +kubebuilder:printcolumn:name="Sensor",type="string",JSONPath=".status.sensor",description="Version of the Falcon Sensor"
// +kubebuilder:printcolumn:name="Node Sensor",type="string",JSONPath=".spec.nodeSensor.enabled",description="Node sensor component enabled"
// +kubebuilder:printcolumn:name="Controller",type="string",JSONPath=".spec.controller.disableClusterGuardController",description="Cluster Guard Controller disabled when set"
// +kubebuilder:printcolumn:name="Status",type="string",JSONPath=".status.conditions[?(@.type=='Success')].reason",description="Deployment status"
// +kubebuilder:printcolumn:name="Operator Version",type="string",JSONPath=".status.version",description="Version of the operator",priority=1
// +kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp",description="Age of the resource"

// FalconClusterGuard is the Schema for the falconclusterguards API
type FalconClusterGuard struct {
	metav1.TypeMeta `json:",inline"`

	// metadata is a standard object metadata
	// +optional
	metav1.ObjectMeta `json:"metadata,omitzero"`

	// spec defines the desired state of FalconClusterGuard
	// +required
	Spec FalconClusterGuardSpec `json:"spec"`

	// status defines the observed state of FalconClusterGuard
	// +optional
	Status FalconCRStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// FalconClusterGuardList contains a list of FalconClusterGuard
type FalconClusterGuardList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitzero"`
	Items           []FalconClusterGuard `json:"items"`
}

func init() {
	SchemeBuilder.Register(&FalconClusterGuard{}, &FalconClusterGuardList{})
}

// GetClusterName returns the cluster name shared by all components.
func (f *FalconClusterGuard) GetClusterName() *string {
	return f.Spec.ClusterName
}

// GetConditions returns a pointer to the Conditions slice for status updates
func (f *FalconClusterGuard) GetConditions() *[]metav1.Condition {
	return &f.Status.Conditions
}

// --- Node sensor types ---

// FalconClusterGuardUpdateStrategy defines the update strategy for the node sensor DaemonSet.
type FalconClusterGuardUpdateStrategy struct {
	// +kubebuilder:default=RollingUpdate
	// +kubebuilder:validation:Enum=RollingUpdate;OnDelete
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Type appsv1.DaemonSetUpdateStrategyType `json:"type,omitempty"`
	// +kubebuilder:default={"maxUnavailable": 1, "maxSurge": 0}
	RollingUpdate appsv1.RollingUpdateDaemonSet `json:"rollingUpdate,omitempty"`
}

// FalconClusterGuardNodeServiceAccount defines service account metadata for the node sensor.
type FalconClusterGuardNodeServiceAccount struct {
	// Define annotations that will be passed down to the Service Account. This is useful for passing along AWS IAM Role or GCP Workload Identity.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Annotations map[string]string `json:"annotations,omitempty"`
}

// FalconClusterGuardResourceList defines CPU, memory, and ephemeral-storage resource quantities.
type FalconClusterGuardResourceList struct {
	// Recommended minimum is 250m.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	// +kubebuilder:validation:Pattern=`^(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))(([KMGTPE]i)|[numkMGTPE]|([eE](\+|-)?(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))))?$`
	CPU string `json:"cpu,omitempty"`

	// Recommended minimum is 500Mi.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	// +kubebuilder:validation:Pattern=`^(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))(([KMGTPE]i)|[numkMGTPE]|([eE](\+|-)?(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))))?$`
	Memory string `json:"memory,omitempty"`

	// +operator-sdk:csv:customresourcedefinitions:type=spec
	// +kubebuilder:validation:Pattern=`^(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))(([KMGTPE]i)|[numkMGTPE]|([eE](\+|-)?(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))))?$`
	EphemeralStorage string `json:"ephemeral-storage,omitempty"`
}

// FalconClusterGuardResources defines resource requests and limits for the node sensor.
type FalconClusterGuardResources struct {
	// Sets the resource limits for the DaemonSet Sensor.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Limits FalconClusterGuardResourceList `json:"limits,omitempty"`

	// Sets the resource requests for the DaemonSet Sensor.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Requests FalconClusterGuardResourceList `json:"requests,omitempty"`
}

// IsConfigured returns true if any resource value has been set.
func (r FalconClusterGuardResources) IsConfigured() bool {
	return r.Limits != (FalconClusterGuardResourceList{}) || r.Requests != (FalconClusterGuardResourceList{})
}

// FalconClusterGuardAutoPilot defines GKE Autopilot settings for the node sensor.
type FalconClusterGuardAutoPilot struct {
	// Enables the use of GKE Autopilot.
	// +kubebuilder:default=false
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	Enabled *bool `json:"autopilot,omitempty"`

	// Version of the GKE AutoPilot DaemonSet for allow list troubleshooting purposes.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	// +kubebuilder:validation:Pattern="^v[0-9]+\\.[0-9]+\\.[0-9]+$"
	DeployAllowListVersion *string `json:"deployAllowListVersion,omitempty"`

	// Version of the GKE AutoPilot Cleanup DaemonSet for allow list troubleshooting purposes.
	// +operator-sdk:csv:customresourcedefinitions:type=spec
	// +kubebuilder:validation:Pattern="^v[0-9]+\\.[0-9]+\\.[0-9]+$"
	CleanupAllowListVersion *string `json:"cleanupAllowListVersion,omitempty"`
}

// FalconClusterGuardPriorityClassConfig defines priority class settings for the node sensor DaemonSet.
type FalconClusterGuardPriorityClassConfig struct {
	// Enables the operator to deploy a PriorityClass instead of rolling your own. Default is false.
	// With GKE Autopilot enabled and no Name set, the operator deploys one regardless.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Deploy Priority Class to cluster",order=2
	Deploy *bool `json:"deploy,omitempty"`

	// Name of the priority class to use for the DaemonSet.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Name of the Priority Class to use",order=2
	Name string `json:"name,omitempty"`

	// Value of the priority class to use for the DaemonSet. Requires the operator to deploy the priority class:
	// Deploy is true, or GKE Autopilot is enabled and Name is not set.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Priority Class Value",order=3
	Value *int32 `json:"value,omitempty"`
}

// --- Cluster Guard controller types ---

// FalconClusterGuardControllerServiceAccount defines service account metadata for the Cluster Guard Controller.
type FalconClusterGuardControllerServiceAccount struct {
	// Define annotations that will be passed down to the Service Account. This is useful for passing along AWS IAM Role or GCP Workload Identity.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Service Account Annotations",order=1
	Annotations map[string]string `json:"annotations,omitempty"`
}

// FalconClusterGuardControllerRollingUpdate defines rolling update parameters for the Cluster Guard Controller Deployment.
type FalconClusterGuardControllerRollingUpdate struct {
	// The maximum number of pods that can be unavailable during the update.
	// +kubebuilder:default:=0
	// +optional
	MaxUnavailable *intstr.IntOrString `json:"maxUnavailable,omitempty"`

	// The maximum number of pods that can be scheduled above the desired number of pods.
	// +kubebuilder:default:=1
	// +optional
	MaxSurge *intstr.IntOrString `json:"maxSurge,omitempty"`
}

// FalconClusterGuardControllerUpdateStrategy defines the update strategy for the Cluster Guard Controller Deployment.
type FalconClusterGuardControllerUpdateStrategy struct {
	// RollingUpdate is used to specify the strategy used to roll out a deployment.
	// +kubebuilder:default:={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller deployment update configuration",order=1,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:updateStrategy"}
	RollingUpdate FalconClusterGuardControllerRollingUpdate `json:"rollingUpdate,omitempty"`
}

// FalconClusterGuardControllerTLS defines TLS settings for the Cluster Guard Controller.
type FalconClusterGuardControllerTLS struct {
	// Validity of the TLS certificate in days. Default is 3650 days.
	// +kubebuilder:validation:Minimum:=0
	// +kubebuilder:validation:Maximum:=9999
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Controller TLS Validity Length (days)",order=1,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:number"}
	Validity *int `json:"validity,omitempty"`
}

// FalconClusterGuardControllerNamespace defines the namespace ignore list for the Cluster Guard Controller admission webhook.
type FalconClusterGuardControllerNamespace struct {
	// Configure a list of namespaces to ignore admission control.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Ignore Namespace List",order=1
	Namespaces []string `json:"namespaces,omitempty"`
}

// FalconClusterGuardImageAnalyzerSpec configures the Image Analyzer Deployment managed by FalconClusterGuard.
// Image, InstallNamespace, ImagePullPolicy, and ImagePullSecrets are inherited from FalconClusterGuardSpec.
type FalconClusterGuardImageAnalyzerSpec struct {
	// Enabled controls whether the Image Analyzer Deployment is deployed.
	// +kubebuilder:default:=false
	Enabled *bool `json:"enabled,omitempty"`

	// Specifies node affinity for scheduling the Image Analyzer Deployment.
	// +optional
	NodeAffinity *corev1.NodeAffinity `json:"nodeAffinity,omitempty"`

	// Specifies tolerations for scheduling the Image Analyzer Deployment.
	// +kubebuilder:default:={}
	Tolerations []corev1.Toleration `json:"tolerations,omitempty"`

	// Define annotations for the Image Analyzer service account.
	ServiceAccount FalconImageAnalyzerServiceAccount `json:"serviceAccount,omitempty"`

	// Configure resource requests and limits for the Image Analyzer container.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:resourceRequirements"}
	Resources *corev1.ResourceRequirements `json:"resources,omitempty"`

	// Path to the Azure config file on the node. Set only when running on AKS.
	AzureConfigPath string `json:"azureConfigPath,omitempty"`

	// Enable priority class for the Image Analyzer Deployment.
	PriorityClass FalconImageAnalyzerPriorityClass `json:"priorityClass,omitempty"`

	// Type of Deployment update strategy.
	// +kubebuilder:default:={}
	DepUpdateStrategy FalconImageAnalyzerUpdateStrategy `json:"updateStrategy,omitempty"`

	// Set the Image Analyzer volume size limit.
	// +kubebuilder:default:="20Gi"
	// +kubebuilder:validation:Pattern=`^(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))(([KMGTPE]i)|[numkMGTPE]|([eE](\+|-)?(([0-9]+(\.[0-9]*)?)|(\.[0-9]+))))?$`
	VolumeSizeLimit string `json:"sizeLimit,omitempty"`

	// Set the Image Analyzer volume mount path.
	// +kubebuilder:default:="/tmp"
	VolumeMountPath string `json:"mountPath,omitempty"`

	// Exclusions for the Image Analyzer.
	// +kubebuilder:default:={}
	Exclusions Exclusions `json:"exclusions,omitempty"`

	// RegistryConfig for the Image Analyzer.
	// +kubebuilder:default:={}
	RegistryConfig RegistryConfig `json:"registryConfig,omitempty"`

	// Enable debugging for the Image Analyzer.
	// +kubebuilder:default:=false
	EnableDebug bool `json:"debug,omitempty"`

	// Set the log verbosity for the Image Analyzer.
	// +kubebuilder:default:=info
	// +kubebuilder:validation:Enum=info;debug;warn;error
	LogVerbosity string `json:"logVerbosity,omitempty"`

	// IAR Agent Service configuration.
	// +kubebuilder:default:={}
	IARAgentService FalconImageAnalyzerAgentServiceSpec `json:"iarAgentService,omitempty"`
}

// IsEnabled returns true when the Image Analyzer component should be reconciled.
func (s *FalconClusterGuardImageAnalyzerSpec) IsEnabled() bool {
	return s.Enabled != nil && *s.Enabled
}

// FalconClusterGuardCertManager configures cert-manager to issue the FalconClusterGuard certificates. The admission
// webhook and image analyzer certificates come from IssuerRef; the node sensor mTLS certificates come from a CA the
// operator creates in the install namespace. cert-manager must be installed before the operator starts.
// +kubebuilder:validation:XValidation:rule="!has(self.enabled) || !self.enabled || has(self.issuerRef)",message="issuerRef is required when cert-manager is enabled"
type FalconClusterGuardCertManager struct {
	// Enables cert-manager issued certificates.
	// +kubebuilder:default=false
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Enable cert-manager",order=1
	Enabled *bool `json:"enabled,omitempty"`

	// IssuerRef is the cert-manager Issuer or ClusterIssuer that issues the admission webhook and image analyzer
	// certificates. Required when cert-manager is enabled.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="cert-manager Issuer Reference",order=2
	IssuerRef *FalconClusterGuardIssuerRef `json:"issuerRef,omitempty"`
}

// IsEnabled returns true when cert-manager issues the FalconClusterGuard certificates.
func (s *FalconClusterGuardCertManager) IsEnabled() bool {
	return s != nil && s.Enabled != nil && *s.Enabled
}

// FalconClusterGuardIssuerRef references a cert-manager Issuer or ClusterIssuer. An Issuer must be in the install
// namespace.
type FalconClusterGuardIssuerRef struct {
	// Name of the Issuer or ClusterIssuer.
	// +kubebuilder:validation:MinLength=1
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Issuer Name",order=1
	Name string `json:"name"`

	// Kind of the issuer.
	// +kubebuilder:validation:Enum=Issuer;ClusterIssuer
	// +kubebuilder:default=Issuer
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Issuer Kind",order=2
	Kind string `json:"kind,omitempty"`

	// API group of the issuer. Set it for external issuers.
	// +kubebuilder:default=cert-manager.io
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Issuer Group",order=3
	Group string `json:"group,omitempty"`
}

// FalconClusterGuardGuardianProxy defines configuration for the Guardian Local Proxy on the node sensor.
// +kubebuilder:validation:XValidation:rule="!has(self.enabled) || !self.enabled || has(self.port)",message="port is required when the guardian proxy is enabled"
type FalconClusterGuardGuardianProxy struct {
	// Enables the Guardian Local Proxy. Exposes the proxy port on the node sensor container and creates the
	// node-local falcon-proxy Service.
	// +kubebuilder:default=false
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Enable Guardian Proxy",order=1
	Enabled *bool `json:"enabled,omitempty"`

	// Container port for the proxy. Required when the Guardian Local Proxy is enabled.
	// Must be in the range 40000-49512, matching the port range accepted by the Falcon console.
	// +kubebuilder:validation:Minimum=40000
	// +kubebuilder:validation:Maximum=49512
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Guardian Proxy Port",order=2,xDescriptors={"urn:alm:descriptor:com.tectonic.ui:number"}
	Port *int32 `json:"port,omitempty"`

	// Name of an optional Secret with CA certificate(s) for upstream TLS verification. The proxy runs without a
	// custom CA bundle when the Secret does not exist.
	// +kubebuilder:default=falcon-proxy-tls
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Guardian Proxy TLS Secret Name",order=3
	TLSSecretName string `json:"tlsSecretName,omitempty"`
}

// IsEnabled returns true if the guardian proxy is enabled.
func (p *FalconClusterGuardGuardianProxy) IsEnabled() bool {
	return p.Enabled != nil && *p.Enabled
}

// FalconClusterGuardGuardian groups guardian-related configuration for the node sensor.
type FalconClusterGuardGuardian struct {
	// Proxy configures the Guardian Local Proxy.
	// +kubebuilder:default={}
	// +optional
	Proxy FalconClusterGuardGuardianProxy `json:"proxy,omitempty"`
}
