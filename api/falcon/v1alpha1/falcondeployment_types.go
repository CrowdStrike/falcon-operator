package v1alpha1

import (
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

// EDIT THIS FILE!  THIS IS SCAFFOLDING FOR YOU TO OWN!
// NOTE: json tags are required.  Any new fields you add must have json tags for the fields to be serialized.

// FalconDeploymentFalconAPI configures how your local Falcon operator reaches the CrowdStrike Falcon platform for every
// component the FalconDeployment creates. The API client ID and secret are provided through falconSecret.
//
// It has the fields of FalconAPI in the same order, so API can convert between them: the components share one value,
// as they did when the field was a FalconAPI.
type FalconDeploymentFalconAPI struct {
	// Cloud Region defines CrowdStrike Falcon Cloud Region to which the operator will connect and register.
	// +kubebuilder:validation:Enum=autodiscover;us-1;us-2;us-3;eu-1;us-gov-1;us-gov-2
	// +kubebuilder:default=autodiscover
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="CrowdStrike Falcon Cloud Region",order=3
	CloudRegion string `json:"cloud_region,omitempty"`

	// Will be deprecated in an upcoming release; use falconSecret (falcon-client-id) instead.
	ClientId string `json:"client_id,omitempty"`

	// Will be deprecated in an upcoming release; use falconSecret (falcon-client-secret) instead.
	ClientSecret string `json:"client_secret,omitempty"`

	// Falcon Customer ID (CID) Override (optional, default is derived from the API Key pair)
	// +kubebuilder:validation:Pattern="^[0-9a-fA-F]{32}-[0-9a-fA-F]{2}$"
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Customer ID (CID)",order=4
	CID *string `json:"cid,omitempty"`

	// Intentionally not exported as a resource property.
	HostOverride string `json:"-"`
}

// API returns fa as the FalconAPI the components read, sharing its memory, or nil when fa is nil.
func (fa *FalconDeploymentFalconAPI) API() *FalconAPI {
	return (*FalconAPI)(fa)
}

// FalconDeploymentSpec defines the desired state of FalconDeployment
// +k8s:openapi-gen=true
// +kubebuilder:validation:XValidation:rule="!(has(self.deployClusterGuard) && self.deployClusterGuard) || ((has(self.deployNodeSensor) && !self.deployNodeSensor) && (has(self.deployAdmissionController) && !self.deployAdmissionController) && (has(self.deployImageAnalyzer) && !self.deployImageAnalyzer))",message="deployClusterGuard requires deployNodeSensor, deployAdmissionController, and deployImageAnalyzer to be false; use falconClusterGuard.imageAnalyzer.enabled for the image analyzer"
type FalconDeploymentSpec struct {
	// INSERT ADDITIONAL SPEC FIELDS - desired state of cluster
	// Important: Run "make" to regenerate code after modifying this file

	// FalconAPI configures connection from your local Falcon operator to CrowdStrike Falcon platform.
	// The API client ID and secret are provided through falconSecret.
	//
	// When falconSecret provides them, it will pull the sensor from registry.crowdstrike.com and deploy the appropriate sensor to the cluster.
	//
	// If using the API is not desired, the sensor can be manually configured.
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Platform API Configuration",order=1
	FalconAPI *FalconDeploymentFalconAPI `json:"falcon_api,omitempty"`

	// Registry configures container image registry to which registry image will be pushed.
	// +kubebuilder:default:={"type": "crowdstrike"}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Registry Configuration for FalconAdmission, FalconImageanalyzer, and FalconContainer",order=2
	Registry RegistrySpec `json:"registry,omitempty"`

	// FalconSecret config is used to inject k8s secrets with sensitive data for the FalconSensor and the FalconAPI.
	// The following Falcon values are supported by k8s secret injection:
	//   falcon-cid
	//   falcon-provisioning-token
	//   falcon-client-id
	//   falcon-client-secret
	// +kubebuilder:default={"enabled": false}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Platform Secrets Configuration",order=3
	FalconSecret FalconSecret `json:"falconSecret,omitempty"`

	// Determines if Falcon Admission Controller is deployed
	// +kubebuilder:default:=true
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Deploy Falcon Admission Controller",order=4
	DeployAdmissionController *bool `json:"deployAdmissionController,omitempty"`

	// Determines if Falcon Node Sensor is deployed
	// +kubebuilder:default:=true
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Deploy Falcon Node Sensor",order=5
	DeployNodeSensor *bool `json:"deployNodeSensor,omitempty"`

	// Determines if Falcon Image Analyzer is deployed
	// +kubebuilder:default:=true
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Deploy Falcon Image Analyzer",order=6
	DeployImageAnalyzer *bool `json:"deployImageAnalyzer,omitempty"`

	// Determines if Falcon Container Sensor is deployed
	// +kubebuilder:default:=false
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Deploy Falcon Container Sensor",order=7
	DeployContainerSensor *bool `json:"deployContainerSensor,omitempty"`

	// Determines if Falcon Cluster Guard is deployed
	// +kubebuilder:default:=false
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Deploy Falcon Cluster Guard",order=8
	DeployClusterGuard *bool `json:"deployClusterGuard,omitempty"`

	// Falcon Admission Controller Configuration
	// +kubebuilder:default:={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Admission Controller Configuration",order=9
	FalconAdmission FalconAdmissionSpec `json:"falconAdmission,omitempty"`

	// Falcon Node Sensor Controller Configuration
	// +kubebuilder:default:={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Node Sensor Configuration",order=10
	FalconNodeSensor FalconNodeSensorSpec `json:"falconNodeSensor,omitempty"`

	// Falcon Image Analyzer Configuration
	// +kubebuilder:default:={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Image Analyzer Configuration",order=11
	FalconImageAnalyzer FalconImageAnalyzerSpec `json:"falconImageAnalyzer,omitempty"`

	// Falcon Container Sensor Configuration
	// +kubebuilder:default:={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Container Sensor Configuration",order=12
	FalconContainerSensor FalconContainerSpec `json:"falconContainerSensor,omitempty"`

	// Falcon Cluster Guard Configuration
	// +kubebuilder:default:={}
	// +operator-sdk:csv:customresourcedefinitions:type=spec,displayName="Falcon Cluster Guard Configuration",order=13
	FalconClusterGuard FalconClusterGuardSpec `json:"falconClusterGuard,omitempty"`
}

// FalconDeploymentStatus defines the observed state of FalconDeployment
type FalconDeploymentStatus struct {
	// INSERT ADDITIONAL STATUS FIELD - define observed state of cluster
	// Important: Run "make" to regenerate code after modifying this file

	// Version of the CrowdStrike Falcon Sensor
	Sensor *string `json:"sensor,omitempty"`

	// Version of the CrowdStrike Falcon Operator
	Version string `json:"version,omitempty"`

	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}

//+kubebuilder:object:root=true
//+kubebuilder:subresource:status
//+kubebuilder:resource:scope=Cluster,categories={falcon}
//+kubebuilder:printcolumn:name="Cluster Guard",type="string",JSONPath=".spec.deployClusterGuard",description="Cluster Guard enabled"
//+kubebuilder:printcolumn:name="Image Analyzer",type="string",JSONPath=".spec.deployImageAnalyzer",description="Image Analyzer enabled"
//+kubebuilder:printcolumn:name="Container",type="string",JSONPath=".spec.deployContainerSensor",description="Container Sensor enabled"
//+kubebuilder:printcolumn:name="Node Sensor",type="string",JSONPath=".spec.deployNodeSensor",description="Node Sensor enabled"
//+kubebuilder:printcolumn:name="Admission",type="string",JSONPath=".spec.deployAdmissionController",description="Admission Controller enabled"
//+kubebuilder:printcolumn:name="Status",type="string",JSONPath=".status.conditions[?(@.type=='Success')].reason",description="Deployment status"
//+kubebuilder:printcolumn:name="Age",type="date",JSONPath=".metadata.creationTimestamp",description="Age of the resource"

// FalconDeployment is the Schema for the falcondeployments API
type FalconDeployment struct {
	metav1.TypeMeta   `json:",inline"`
	metav1.ObjectMeta `json:"metadata,omitempty"`

	Spec   FalconDeploymentSpec   `json:"spec,omitempty"`
	Status FalconDeploymentStatus `json:"status,omitempty"`
}

// +kubebuilder:object:root=true

// FalconDeploymentList contains a list of FalconDeployment
type FalconDeploymentList struct {
	metav1.TypeMeta `json:",inline"`
	metav1.ListMeta `json:"metadata,omitempty"`
	Items           []FalconDeployment `json:"items"`
}

func init() {
	SchemeBuilder.Register(&FalconDeployment{}, &FalconDeploymentList{})
}
