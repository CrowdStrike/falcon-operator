package image_analyzer

import (
	"context"
	"fmt"
	"time"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/crowdstrike/falcon-operator/pkg/tls"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"maps"
)

func (ia *ImageAnalyzer) reconcileTLSSecret(ctx context.Context) error {
	existing := &corev1.Secret{}
	err := pkgcommon.GetNamespacedObject(ctx, ia.r, ia.r.GetK8sReader(),
		types.NamespacedName{Name: pkgcommon.FCGImageAnalyzerTLSSecretName, Namespace: ia.cfg.InstallNamespace}, existing)
	if err != nil && !apierrors.IsNotFound(err) {
		ia.r.GetLog().Error(err, "Failed to get FCG Image Analyzer TLS Secret")
		return err
	}
	found := err == nil
	if found && !components.IssuedByCertManager(existing) {
		// A self-signed Secret is reused; cert rotation is not handled here.
		return nil
	}

	namespace := ia.cfg.InstallNamespace
	validity := ia.cfg.ImageAnalyzerSpec.IARAgentService.CertExpiration
	dnsNames := ia.iarDNSNames()

	certInfo := tls.CertInfo{
		CommonName: dnsNames[0],
		DNSNames:   dnsNames,
	}

	c, k, b, err := tls.CertSetup(namespace, validity, certInfo)
	if err != nil {
		ia.r.GetLog().Error(err, "Failed to generate FCG Image Analyzer TLS certificates")
		return err
	}

	secretData := map[string][]byte{
		"tls.crt": c,
		"tls.key": k,
		"ca.crt":  b,
	}

	labels := ia.tlsSecretLabels()
	if found {
		// cert-manager mode was turned off; the Secret it wrote is replaced in place.
		// RELEASE-CHECK: nothing rolls the IAR Deployment here or on renewal; it must reload its certificate from the
		// mount. The 8.14.0-1301 IAR kept serving the old certificate after the mount updated. If the shipped IAR
		// does not reload, add a pod template annotation that changes with the certificate mode.
		ia.r.GetLog().Info("Regenerating the FCG Image Analyzer TLS Secret: it was written by cert-manager")
		existing.Data = secretData
		if existing.Labels == nil {
			existing.Labels = map[string]string{}
		}
		maps.Copy(existing.Labels, labels)
		if err := components.AdoptCertManagerSecret(ia.r.GetScheme(), ia.cfg.Owner, existing); err != nil {
			return err
		}
		existing.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Secret"))
		return k8sutils.Update(ia.r, ctx, ia.cfg.Request, ia.r.GetLog(), ia.cfg.Owner, ia.cfg.Status, existing)
	}
	secret := assets.SecretWithCustomLabels(pkgcommon.FCGImageAnalyzerTLSSecretName, namespace, secretData, corev1.SecretTypeTLS, labels)
	return k8sutils.Create(ia.r, ia.r.GetScheme(), ctx, ia.cfg.Request, ia.r.GetLog(), ia.cfg.Owner, ia.cfg.Status, secret)
}

// iarDNSNames returns the DNS names of the IAR agent service certificate. The first one is its common name.
func (ia *ImageAnalyzer) iarDNSNames() []string {
	namespace := ia.cfg.InstallNamespace
	fullName := fmt.Sprintf("%s.%s.svc", pkgcommon.FalconImageAnalyzerAgentService, namespace)
	if domainName := ia.cfg.ImageAnalyzerSpec.IARAgentService.DomainName; domainName != "" {
		fullName += "." + domainName
	}
	return []string{fullName, fullName + ".cluster.local", fullName + "." + namespace}
}

// tlsSecretLabels returns the labels of the IAR TLS Secret in both modes. They are required for clusterguard
// controller -> IAR communication, so the values must match the standalone FalconImageAnalyzer.
func (ia *ImageAnalyzer) tlsSecretLabels() map[string]string {
	labels := ia.withAppLabels(pkgcommon.CRLabels("secret", pkgcommon.FCGImageAnalyzerTLSSecretName, pkgcommon.FCGImageAnalyzerComponentName))
	labels[pkgcommon.AppLabelKey] = pkgcommon.FalconImageAnalyzerAgentServiceApp
	labels[pkgcommon.KubernetesComponentKey] = pkgcommon.FalconImageAnalyzerComponentName
	return labels
}

// TLSCertificate returns the cert-manager Certificate for the IAR agent service, issued by spec.certManager.issuerRef
// into the same Secret the self-signed mode writes.
func (ia *ImageAnalyzer) TLSCertificate() *certv1.Certificate {
	dnsNames := ia.iarDNSNames()
	// The CRD defaults certExpiration to 3650; a zero Duration would make cert-manager use its own 90-day default.
	days := ia.cfg.ImageAnalyzerSpec.IARAgentService.CertExpiration
	if days <= 0 {
		days = 3650
	}
	name := pkgcommon.FCGImageAnalyzerTLSSecretName
	// RELEASE-CHECK: KAC-to-IAR in cert-manager mode is untested. KAC may read ca.crt from this Secret, which
	// cert-manager writes only when the issuer exposes its CA. Confirm with the KAC and IAR team what KAC reads.
	return &certv1.Certificate{
		TypeMeta: metav1.TypeMeta{APIVersion: certv1.SchemeGroupVersion.String(), Kind: certv1.CertificateKind},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: ia.cfg.InstallNamespace,
			Labels:    ia.withAppLabels(pkgcommon.CRLabels("certificate", name, pkgcommon.FCGImageAnalyzerComponentName)),
		},
		Spec: certv1.CertificateSpec{
			// cert-manager rejects a CommonName longer than 64 characters [RFC 5280 §4.1.2.6, ub-common-name].
			CommonName: dnsNames[0],
			DNSNames:   dnsNames, // [RFC 5280 §4.2.1.6]
			Duration:   &metav1.Duration{Duration: time.Duration(days) * 24 * time.Hour},
			SecretName: name,
			// Keeps the Secret in the manager cache and the KAC lookup labels it has in self-signed mode.
			SecretTemplate: &certv1.CertificateSecretTemplate{Labels: ia.tlsSecretLabels()},
			IssuerRef:      components.IssuerRef(ia.cfg.CertManager),
			// keyUsage [RFC 5280 §4.2.1.3] and extKeyUsage serverAuth [RFC 5280 §4.2.1.12], as in self-signed mode.
			Usages: []certv1.KeyUsage{certv1.UsageDigitalSignature, certv1.UsageKeyEncipherment, certv1.UsageServerAuth},
		},
	}
}
