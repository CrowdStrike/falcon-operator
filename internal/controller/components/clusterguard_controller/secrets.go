package clusterguard_controller

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"slices"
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
)

// webhookHost returns the hostname the API server uses to reach the admission webhook: the Service DNS name, with
// spec.controller.domainName appended when it is set.
func (a *ClusterGuardController) webhookHost() string {
	host := fmt.Sprintf("%s.%s.svc", pkgcommon.ClusterGuardControllerWebhookServiceName, a.cfg.InstallNamespace)
	if a.cfg.ClusterGuardControllerConfig.DomainName != "" {
		host = fmt.Sprintf("%s.%s", host, a.cfg.ClusterGuardControllerConfig.DomainName)
	}
	return host
}

// webhookDNSNames returns the admission webhook certificate's DNS names. The first entry is the certificate's common
// name.
func (a *ClusterGuardController) webhookDNSNames() []string {
	host := a.webhookHost()
	return []string{
		host,
		fmt.Sprintf("%s.cluster.local", host),
		fmt.Sprintf("%s.%s", pkgcommon.ClusterGuardControllerWebhookServiceName, a.cfg.InstallNamespace),
		pkgcommon.ClusterGuardControllerWebhookServiceName,
	}
}

// reconcileTLSSecret reconciles the TLS secret for the admission webhook. The secret is regenerated when its
// certificate does not carry the desired DNS names, e.g. after spec.controller.domainName changes.
func (a *ClusterGuardController) reconcileTLSSecret(ctx context.Context) (*corev1.Secret, error) {
	existing := &corev1.Secret{}
	namespace := a.cfg.InstallNamespace
	err := pkgcommon.GetNamespacedObject(ctx, a.r, a.r.GetK8sReader(), types.NamespacedName{Name: pkgcommon.ClusterGuardControllerTLSSecretName, Namespace: namespace}, existing)
	if err != nil && !apierrors.IsNotFound(err) {
		a.r.GetLog().Error(err, "Failed to get FalconClusterGuard TLS Secret")
		return &corev1.Secret{}, err
	}
	found := err == nil

	dnsNames := a.webhookDNSNames()
	var reason string
	if found {
		switch {
		case components.IssuedByCertManager(existing):
			reason = "the Secret was written by cert-manager"
		case len(existing.Data["ca.crt"]) == 0:
			// cert-manager leaves out ca.crt when the issuer publishes no CA, and the VWC caBundle comes from it.
			reason = "the Secret has no ca.crt"
		case !certHasDNSNames(existing.Data["tls.crt"], dnsNames):
			reason = "certificate DNS names changed"
		default:
			return existing, nil
		}
	}

	cert, key, ca, err := tls.CertSetup(namespace, a.tlsValidityDays(), tls.CertInfo{CommonName: dnsNames[0], DNSNames: dnsNames})
	if err != nil {
		a.r.GetLog().Error(err, "Failed to generate FalconClusterGuard TLS certificates")
		return &corev1.Secret{}, err
	}
	data := map[string][]byte{"tls.crt": cert, "tls.key": key, "ca.crt": ca}

	if found {
		a.r.GetLog().Info("Regenerating the FalconClusterGuard webhook TLS Secret", "reason", reason)
		existing.Data = data
		if err := components.AdoptCertManagerSecret(a.r.GetScheme(), a.cfg.Owner, existing); err != nil {
			return &corev1.Secret{}, err
		}
		existing.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Secret"))
		if err := k8sutils.Update(a.r, ctx, a.cfg.Request, a.r.GetLog(), a.cfg.Owner, a.cfg.Status, existing); err != nil {
			return &corev1.Secret{}, err
		}
		return existing, nil
	}

	tlsSecret := assets.SecretWithCustomLabels(pkgcommon.ClusterGuardControllerTLSSecretName, namespace, data, corev1.SecretTypeTLS, a.tlsSecretLabels())
	if err := k8sutils.Create(a.r, a.r.GetScheme(), ctx, a.cfg.Request, a.r.GetLog(), a.cfg.Owner, a.cfg.Status, tlsSecret); err != nil {
		return &corev1.Secret{}, err
	}
	return tlsSecret, nil
}

// tlsSecretLabels returns the labels of the admission webhook TLS Secret, in both self-signed and cert-manager mode.
// IAR finds the KAC CA by app=falcon-kac, the same selector it uses for the webhook Service.
func (a *ClusterGuardController) tlsSecretLabels() map[string]string {
	l := pkgcommon.CRLabels("secret", pkgcommon.ClusterGuardControllerTLSSecretName, pkgcommon.ClusterGuardControllerComponentName)
	l["app"] = pkgcommon.FalconAdmissionServiceApp
	return a.withAppLabels(l)
}

// tlsValidityDays returns the admission webhook certificate validity, spec.controller.tls.validity or 3650 days.
func (a *ClusterGuardController) tlsValidityDays() int {
	if v := a.cfg.ClusterGuardControllerConfig.TLS.Validity; v != nil {
		return *v
	}
	return 3650
}

// WebhookCertificate returns the cert-manager Certificate for the admission webhook, issued by spec.certManager.issuerRef
// into the same Secret the self-signed mode writes.
func (a *ClusterGuardController) WebhookCertificate() *certv1.Certificate {
	dnsNames := a.webhookDNSNames()
	name := pkgcommon.ClusterGuardControllerTLSSecretName
	return &certv1.Certificate{
		TypeMeta: metav1.TypeMeta{APIVersion: certv1.SchemeGroupVersion.String(), Kind: certv1.CertificateKind},
		ObjectMeta: metav1.ObjectMeta{
			Name:      name,
			Namespace: a.cfg.InstallNamespace,
			Labels:    a.withAppLabels(pkgcommon.CRLabels("certificate", name, pkgcommon.ClusterGuardControllerComponentName)),
		},
		Spec: certv1.CertificateSpec{
			// cert-manager rejects a CommonName longer than 64 characters [RFC 5280 §4.1.2.6, ub-common-name].
			CommonName: dnsNames[0],
			DNSNames:   dnsNames, // [RFC 5280 §4.2.1.6]
			Duration:   &metav1.Duration{Duration: time.Duration(a.tlsValidityDays()) * 24 * time.Hour},
			SecretName: name,
			// Keeps the Secret in the manager cache and findable by IAR, as in self-signed mode.
			SecretTemplate: &certv1.CertificateSecretTemplate{Labels: a.tlsSecretLabels()},
			IssuerRef:      components.IssuerRef(a.cfg.CertManager),
			// keyUsage [RFC 5280 §4.2.1.3] and extKeyUsage serverAuth [RFC 5280 §4.2.1.12], as in self-signed mode.
			Usages: []certv1.KeyUsage{certv1.UsageDigitalSignature, certv1.UsageKeyEncipherment, certv1.UsageServerAuth},
		},
	}
}

// certHasDNSNames reports whether the PEM-encoded certificate carries exactly dnsNames, in order.
func certHasDNSNames(certPEM []byte, dnsNames []string) bool {
	block, _ := pem.Decode(certPEM)
	if block == nil {
		return false
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return false
	}
	return slices.Equal(cert.DNSNames, dnsNames)
}
