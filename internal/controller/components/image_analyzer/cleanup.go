package image_analyzer

import (
	"context"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// Cleanup removes the Image Analyzer resources owned by the FalconClusterGuard when the component is disabled.
// It is a no-op once the resources are gone.
func (ia *ImageAnalyzer) Cleanup(ctx context.Context) error {
	ns := ia.cfg.InstallNamespace
	if err := components.DeleteOwned(ctx, ia.r, ia.cfg.Owner,
		&appsv1.Deployment{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.FCGImageAnalyzerDeploymentName, Namespace: ns}},
		&corev1.Service{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.FalconImageAnalyzerAgentService, Namespace: ns}},
	); err != nil {
		return err
	}
	if err := ia.CleanupCertManager(ctx); err != nil {
		return err
	}
	if err := components.DeleteOwned(ctx, ia.r, ia.cfg.Owner,
		&corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.FCGImageAnalyzerConfigMapName, Namespace: ns}},
		&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.SensitiveSecretName(pkgcommon.FCGImageAnalyzerConfigMapName), Namespace: ns}},
		&rbacv1.ClusterRoleBinding{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.FCGImageAnalyzerCRBName}},
		&corev1.ServiceAccount{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.FCGImageAnalyzerServiceAccountName, Namespace: ns}},
	); err != nil {
		return err
	}
	return k8sutils.ConditionsRemove(ia.r, ctx, ia.cfg.Request, ia.r.GetLog(), ia.cfg.Owner, ia.cfg.Status,
		falconv1alpha1.ConditionImageAnalyzerReady)
}

// CleanupCertManager deletes the Image Analyzer Certificate, then its TLS Secret if the FalconClusterGuard controls
// it or cert-manager wrote it. It touches no workload, so the FalconClusterGuard finalizer can call it.
func (ia *ImageAnalyzer) CleanupCertManager(ctx context.Context) error {
	if ia.cfg.CertManagerInstalled {
		if err := components.DeleteOwned(ctx, ia.r, ia.cfg.Owner, ia.CertManagerObjects()...); err != nil {
			return err
		}
	}
	return components.DeleteCertManagerSecrets(ctx, ia.r, ia.cfg.Owner, ia.cfg.InstallNamespace, pkgcommon.FCGImageAnalyzerTLSSecretName)
}

// CertManagerObjects returns a reference to the Image Analyzer Certificate.
func (ia *ImageAnalyzer) CertManagerObjects() []client.Object {
	return []client.Object{
		&certv1.Certificate{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.FCGImageAnalyzerTLSSecretName, Namespace: ia.cfg.InstallNamespace}},
	}
}
