package v1alpha1

import metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"

const (
	// Following strings are condition types

	ConditionUnknown                     string = "Unknown"
	ConditionSuccess                     string = "Success"
	ConditionFailed                      string = "Failed"
	ConditionPending                     string = "Pending"
	ConditionImageReady                  string = "ImageReady"
	ConditionConfigMapReady              string = "ConfigMapReady"
	ConditionDaemonSetReady              string = "DaemonSetReady"
	ConditionDeploymentReady             string = "DeploymentReady"
	ConditionServiceReady                string = "ServiceReady"
	ConditionRouteReady                  string = "RouteReady"
	ConditionSecretReady                 string = "SecretReady"
	ConditionWebhookReady                string = "WebhookReady"
	ConditionNodeSensorReady             string = "NodeSensorReady"
	ConditionClusterGuardControllerReady string = "ClusterGuardControllerReady"
	ConditionImageAnalyzerReady          string = "ImageAnalyzerReady"
	ConditionCertManagerReady            string = "CertManagerReady"

	// Following strings are condition reasons

	ReasonReqNotMet               string = "RequirementsNotMet"
	ReasonReqMet                  string = "RequirementsMet"
	ReasonInstallSucceeded        string = "InstallSucceeded"
	ReasonInstallFailed           string = "InstallFailed"
	ReasonProgressing             string = "Progressing"
	ReasonSucceeded               string = "Succeeded"
	ReasonUpdateSucceeded         string = "UpdateSucceeded"
	ReasonUpdateFailed            string = "UpdateFailed"
	ReasonDeleteSucceeded         string = "DeleteSucceeded"
	ReasonDeleteFailed            string = "DeleteFailed"
	ReasonFailed                  string = "Failed"
	ReasonDiscovered              string = "Discovered"
	ReasonConflict                string = "Conflict"
	ReasonCertManagerNotInstalled string = "CertManagerNotInstalled"

	// Reasons for a falconSecret that the workload cannot read.

	// ReasonFalconSecretNamespace means falconSecret.namespace is not the namespace the workload is installed in.
	ReasonFalconSecretNamespace string = "FalconSecretNamespace"
	// ReasonFalconSecretNotFound means the falconSecret Secret does not exist.
	ReasonFalconSecretNotFound string = "FalconSecretNotFound"
	// ReasonFalconSecretInvalid means the falconSecret Secret lacks a key, or is named in a way, the workload needs.
	ReasonFalconSecretInvalid string = "FalconSecretInvalid"
)

// FalconCRStatus defines the observed state common to all Falcon custom resources.
type FalconCRStatus struct {
	// INSERT ADDITIONAL STATUS FIELD - define observed state of cluster
	// Important: Run "make" to regenerate code after modifying this file

	// Version of the CrowdStrike Falcon Sensor
	Sensor *string `json:"sensor,omitempty"`

	// Version of the CrowdStrike Falcon Operator
	Version string `json:"version,omitempty"`

	// +optional
	Conditions []metav1.Condition `json:"conditions,omitempty"`
}
