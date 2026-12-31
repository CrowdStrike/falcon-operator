package clusterguard_controller

import (
	"context"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	arv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Cleanup removes the clusterguard controller resources owned by the FalconClusterGuard when the component is disabled,
// including the API mTLS secrets the node sensor only mounts while the controller is enabled.
// It is a no-op once the resources are gone.
func (a *ClusterGuardController) Cleanup(ctx context.Context) error {
	ns := a.cfg.InstallNamespace
	if err := components.DeleteOwned(ctx, a.r, a.cfg.Owner,
		// Remove the webhooks first so admission requests are not sent to a backend that is going away. Deleting the
		// InstallGuardOwner garbage-collects the install guard VWC that the clusterguard controller created.
		&arv1.ValidatingWebhookConfiguration{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerValidatingWebhookName}},
		&falconv1alpha1.InstallGuardOwner{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardInstallGuardOwnerName}},
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerDeploymentName, Namespace: ns}},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerWebhookServiceName, Namespace: ns}},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerAPIServiceName, Namespace: ns}},
	); err != nil {
		return err
	}
	// Removes the TLS, API TLS and node sensor TLS Secrets in both modes.
	if err := a.CleanupCertManager(ctx); err != nil {
		return err
	}
	if err := components.DeleteOwned(ctx, a.r, a.cfg.Owner,
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerAPICASecretName, Namespace: ns}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerConfigMapName, Namespace: ns}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardControllerConfigMapName), Namespace: ns}},
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.FalconAdmissionClusterNameConfigMapName, Namespace: ns}},
		&corev1.ResourceQuota{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerResourceQuotaName, Namespace: ns}},
		&rbacv1.RoleBinding{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerRoleBindingName, Namespace: ns}},
		&rbacv1.Role{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerNamespaceRoleName, Namespace: ns}},
		&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerClusterRoleBindingName}},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerServiceAccountName, Namespace: ns}},
	); err != nil {
		return err
	}
	return k8sutils.ConditionsRemove(a.r, ctx, a.cfg.Request, a.r.GetLog(), a.cfg.Owner, a.cfg.Status,
		falconv1alpha1.ConditionClusterGuardControllerReady)
}

// CleanupCertManager deletes the clusterguard controller's cert-manager Certificates and Issuers, then the
// certificate Secrets that the FalconClusterGuard controls or that cert-manager wrote for those Certificates. It
// touches no workload, so the FalconClusterGuard finalizer can call it while uninstall protection is armed.
func (a *ClusterGuardController) CleanupCertManager(ctx context.Context) error {
	if a.cfg.CertManagerInstalled {
		// Only read cert-manager kinds when the CRDs exist; Cleanup runs on every reconcile of a disabled
		// component. Certificates go before the Secrets, which cert-manager would otherwise write again.
		if err := components.DeleteOwned(ctx, a.r, a.cfg.Owner, a.CertManagerObjects()...); err != nil {
			return err
		}
	}
	return components.DeleteCertManagerSecrets(ctx, a.r, a.cfg.Owner, a.cfg.InstallNamespace,
		pkgcommon.ClusterGuardControllerTLSSecretName,
		pkgcommon.ClusterGuardControllerAPITLSSecretName,
		pkgcommon.ClusterGuardNodeSensorTLSSecretName,
		pkgcommon.ClusterGuardGRPCCACertificateName,
	)
}

// CertManagerObjects returns references to the clusterguard controller's cert-manager objects in deletion order:
// the Certificates, then the Issuers that sign them.
func (a *ClusterGuardController) CertManagerObjects() []client.Object {
	ns := a.cfg.InstallNamespace
	return []client.Object{
		&certv1.Certificate{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerTLSSecretName, Namespace: ns}},
		&certv1.Certificate{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerAPITLSSecretName, Namespace: ns}},
		&certv1.Certificate{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardNodeSensorTLSSecretName, Namespace: ns}},
		&certv1.Certificate{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardGRPCCACertificateName, Namespace: ns}},
		&certv1.Issuer{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardGRPCCAIssuerName, Namespace: ns}},
		&certv1.Issuer{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardGRPCSelfSignedIssuerName, Namespace: ns}},
	}
}
