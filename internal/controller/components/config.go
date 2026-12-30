package components

import (
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// BaseConfig holds fields common to all sensor sub-reconcilers.
type BaseConfig struct {
	Request ctrl.Request
	Owner   client.Object
	// Generation is the Owner generation the config was built from, recorded as the ObservedGeneration of every
	// condition. Status writes re-fetch Owner, so Owner.GetGeneration() can belong to a spec this reconcile never saw.
	Generation           int64
	Status               *falconv1alpha1.FalconCRStatus
	InstallNamespace     string
	Image                string
	ImagePullPolicy      corev1.PullPolicy
	ImagePullSecrets     []corev1.LocalObjectReference
	Cid                  string
	ClusterName          *string
	Falcon               falconv1alpha1.FalconSensor
	OpenShift            bool
	CertManager          falconv1alpha1.FalconClusterGuardCertManager
	CertManagerInstalled bool
	// FalconSecret is the user's falconSecret. When enabled, the workloads read credentials from that Secret, which is
	// in InstallNamespace, instead of an operator-owned copy.
	FalconSecret falconv1alpha1.FalconSecret
	// FalconSecretVersion is the resourceVersion of the user's Secret, recorded on the pod templates so a rotation
	// rolls the pods.
	FalconSecretVersion string
}

// UsesFalconSecret reports whether the workloads read their credentials from the user's falconSecret Secret.
func (b BaseConfig) UsesFalconSecret() bool {
	return b.FalconSecret.Enabled
}

// UseCertManager reports whether cert-manager issues the certificates: it is enabled in the spec and installed.
func (b BaseConfig) UseCertManager() bool {
	return b.CertManagerInstalled && b.CertManager.IsEnabled()
}
