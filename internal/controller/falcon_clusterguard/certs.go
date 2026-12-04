package controllers

import (
	"context"
	"crypto/x509"
	"fmt"
	"maps"
	"net/url"
	"time"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/crowdstrike/falcon-operator/pkg/tls"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// apiTLSValidityDays is the validity of the API mTLS CA and the certificates it signs. The CA and
// its leaves share it so that no leaf outlives the CA that signed it.
const apiTLSValidityDays = 3650

// sensorClientCommonName is the common name of the node sensor client certificate.
const sensorClientCommonName = "falcon-sensor-client"

// selfSignedSecretNames lists every Secret the self-signed mode writes. falcon-api-ca is the only one no
// Certificate writes.
var selfSignedSecretNames = []string{
	pkgcommon.ClusterGuardControllerTLSSecretName,
	pkgcommon.ClusterGuardControllerAPICASecretName,
	pkgcommon.ClusterGuardControllerAPITLSSecretName,
	pkgcommon.ClusterGuardNodeSensorTLSSecretName,
	pkgcommon.FCGImageAnalyzerTLSSecretName,
}

// apiCACommonName returns the common name of the API mTLS CA.
func apiCACommonName(namespace string) string { return fmt.Sprintf("falcon-sensor-ca-%s", namespace) }

// apiServerDNSNames returns the DNS names of the API server certificate. The first one is its common name.
func apiServerDNSNames(namespace string) []string {
	svc := fmt.Sprintf("%s.%s.svc", pkgcommon.ClusterGuardControllerAPIServiceName, namespace)
	return []string{
		svc,
		svc + ".cluster.local",
		fmt.Sprintf("%s.%s", pkgcommon.ClusterGuardControllerAPIServiceName, namespace),
		pkgcommon.ClusterGuardControllerAPIServiceName,
	}
}

// sensorClientURI returns the SPIFFE ID in the node sensor client certificate [RFC 5280 §4.2.1.6, URI SAN].
func sensorClientURI(namespace string) string {
	return fmt.Sprintf("spiffe://cluster.local/ns/%s/sa/falcon-sensor", namespace)
}

// apiSecretLabels returns the labels of an API mTLS Secret in both modes.
func apiSecretLabels(name, fcgName string) map[string]string {
	l := pkgcommon.CRLabels("secret", name, pkgcommon.ClusterGuardControllerComponentName)
	maps.Copy(l, pkgcommon.AppLabels(pkgcommon.ClusterGuardComponentName, fcgName, pkgcommon.ClusterGuardControllerAppComponent))
	return l
}

// reconcileAPITLSSecrets ensures the PKI secrets for mTLS between the Cluster Guard Controller
// API service and the node sensor exist. They are only needed while the Cluster Guard Controller
// is enabled, and are removed by its Cleanup when it is disabled.
//
// The CA private key is not kept, so a missing or mismatched secret cannot be re-signed on its own.
// The three secrets are reused together or all regenerated from a new CA.
func (r *FalconClusterGuardReconciler) reconcileAPITLSSecrets(
	ctx context.Context,
	req ctrl.Request,
	fcg *falconv1alpha1.FalconClusterGuard,
) error {
	namespace := fcg.Spec.InstallNamespace

	existing := map[string]*corev1.Secret{}
	for _, name := range []string{
		pkgcommon.ClusterGuardControllerAPITLSSecretName,
		pkgcommon.ClusterGuardControllerAPICASecretName,
		pkgcommon.ClusterGuardNodeSensorTLSSecretName,
	} {
		s := &corev1.Secret{}
		err := pkgcommon.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: name, Namespace: namespace}, s)
		if err == nil {
			existing[name] = s
		} else if !apierrors.IsNotFound(err) {
			r.log.Error(err, "Failed to get FalconClusterGuard API mTLS Secret", "name", name)
			return err
		}
	}
	if err := apiTLSSecretsConsistent(existing); err == nil {
		return nil
	} else if len(existing) > 0 {
		r.log.Info("Regenerating the FalconClusterGuard API mTLS secrets", "reason", err.Error())
	}

	// Generate a single CA shared by both the server and client certificates so
	// that mTLS between the API service and the node sensor can be established.
	ca, caKey, err := tls.FCGGenerateCA(apiCACommonName(namespace), apiTLSValidityDays)
	if err != nil {
		r.log.Error(err, "Failed to generate FalconClusterGuard API CA")
		return err
	}

	dns := apiServerDNSNames(namespace)
	serverCert, serverKey, err := tls.FCGSignCert(ca, caKey, apiTLSValidityDays, tls.FCGCertInfo{
		CommonName:  dns[0],
		DNSNames:    dns,
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	})
	if err != nil {
		r.log.Error(err, "Failed to generate FalconClusterGuard API server TLS certificate")
		return err
	}

	spiffeURI, _ := url.Parse(sensorClientURI(namespace))
	clientCert, clientKey, err := tls.FCGSignCert(ca, caKey, apiTLSValidityDays, tls.FCGCertInfo{
		CommonName:  sensorClientCommonName,
		URIs:        []*url.URL{spiffeURI},
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
	})
	if err != nil {
		r.log.Error(err, "Failed to generate FalconClusterGuard sensor client TLS certificate")
		return err
	}

	// The CA is written first: if a later write fails, the leaves no longer verify against it and
	// the next reconcile regenerates all three again.
	desired := []*corev1.Secret{
		assets.Secret(pkgcommon.ClusterGuardControllerAPICASecretName, namespace, pkgcommon.ClusterGuardControllerComponentName,
			map[string][]byte{"ca.crt": ca}, corev1.SecretTypeOpaque),
		assets.Secret(pkgcommon.ClusterGuardControllerAPITLSSecretName, namespace, pkgcommon.ClusterGuardControllerComponentName,
			map[string][]byte{"tls.crt": serverCert, "tls.key": serverKey}, corev1.SecretTypeTLS),
		assets.Secret(pkgcommon.ClusterGuardNodeSensorTLSSecretName, namespace, pkgcommon.ClusterGuardControllerComponentName,
			map[string][]byte{"tls.crt": clientCert, "tls.key": clientKey}, corev1.SecretTypeTLS),
	}
	status := &fcg.Status
	for _, s := range desired {
		if e, ok := existing[s.Name]; ok {
			e.Data = s.Data
			if err := components.AdoptCertManagerSecret(r.RuntimeScheme, fcg, e); err != nil {
				return err
			}
			e.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Secret"))
			if err := k8sutils.Update(r.Client, ctx, req, r.log, fcg, status, e); err != nil {
				return err
			}
			continue
		}
		maps.Copy(s.Labels, apiSecretLabels(s.Name, fcg.Name))
		if err := k8sutils.Create(r, r.RuntimeScheme, ctx, req, r.log, fcg, status, s); err != nil {
			return err
		}
	}

	return nil
}

// apiCertManagerObjects returns the Issuers and Certificates that issue the API mTLS certificates in cert-manager
// mode, in creation order: each Issuer precedes the Certificates it signs.
//
// RELEASE-CHECK: renewal assumes falcon-watcher and the node sensor reload the renewed gRPC certificates from their
// mounts, as the webhook and the IAR are confirmed to. If they do not, renewal breaks the connection until the pods
// restart.
func apiCertManagerObjects(base components.BaseConfig) ([]*certv1.Issuer, []*certv1.Certificate) {
	ns := base.InstallNamespace
	objectMeta := func(kind, name string) metav1.ObjectMeta {
		l := pkgcommon.CRLabels(kind, name, pkgcommon.ClusterGuardControllerComponentName)
		maps.Copy(l, pkgcommon.AppLabels(pkgcommon.ClusterGuardComponentName, base.Request.Name, pkgcommon.ClusterGuardControllerAppComponent))
		return metav1.ObjectMeta{Name: name, Namespace: ns, Labels: l}
	}
	issuer := func(name string, cfg certv1.IssuerConfig) *certv1.Issuer {
		return &certv1.Issuer{
			TypeMeta:   metav1.TypeMeta{APIVersion: certv1.SchemeGroupVersion.String(), Kind: certv1.IssuerKind},
			ObjectMeta: objectMeta("issuer", name),
			Spec:       certv1.IssuerSpec{IssuerConfig: cfg},
		}
	}
	cert := func(name, issuerName string, spec certv1.CertificateSpec) *certv1.Certificate {
		spec.SecretName = name
		spec.Duration = &metav1.Duration{Duration: apiTLSValidityDays * 24 * time.Hour}
		spec.IssuerRef = cmmeta.ObjectReference{Name: issuerName, Kind: certv1.IssuerKind, Group: "cert-manager.io"}
		spec.SecretTemplate = &certv1.CertificateSecretTemplate{Labels: apiSecretLabels(name, base.Request.Name)}
		return &certv1.Certificate{
			TypeMeta:   metav1.TypeMeta{APIVersion: certv1.SchemeGroupVersion.String(), Kind: certv1.CertificateKind},
			ObjectMeta: objectMeta("certificate", name),
			Spec:       spec,
		}
	}
	dns := apiServerDNSNames(ns)
	issuers := []*certv1.Issuer{
		issuer(pkgcommon.ClusterGuardGRPCSelfSignedIssuerName, certv1.IssuerConfig{SelfSigned: &certv1.SelfSignedIssuer{}}),
		issuer(pkgcommon.ClusterGuardGRPCCAIssuerName, certv1.IssuerConfig{CA: &certv1.CAIssuer{SecretName: pkgcommon.ClusterGuardGRPCCACertificateName}}),
	}
	certs := []*certv1.Certificate{
		// basicConstraints cA=TRUE [RFC 5280 §4.2.1.9] and keyCertSign/cRLSign [RFC 5280 §4.2.1.3].
		cert(pkgcommon.ClusterGuardGRPCCACertificateName, pkgcommon.ClusterGuardGRPCSelfSignedIssuerName, certv1.CertificateSpec{
			CommonName: apiCACommonName(ns), IsCA: true,
			Usages: []certv1.KeyUsage{certv1.UsageCertSign, certv1.UsageCRLSign, certv1.UsageDigitalSignature},
		}),
		// extKeyUsage serverAuth only [RFC 5280 §4.2.1.12], as the self-signed server certificate.
		cert(pkgcommon.ClusterGuardControllerAPITLSSecretName, pkgcommon.ClusterGuardGRPCCAIssuerName, certv1.CertificateSpec{
			CommonName: dns[0], DNSNames: dns,
			Usages: []certv1.KeyUsage{certv1.UsageDigitalSignature, certv1.UsageKeyEncipherment, certv1.UsageServerAuth},
		}),
		// extKeyUsage clientAuth only; the identity is the SPIFFE URI SAN.
		cert(pkgcommon.ClusterGuardNodeSensorTLSSecretName, pkgcommon.ClusterGuardGRPCCAIssuerName, certv1.CertificateSpec{
			CommonName: sensorClientCommonName, URIs: []string{sensorClientURI(ns)},
			Usages: []certv1.KeyUsage{certv1.UsageDigitalSignature, certv1.UsageKeyEncipherment, certv1.UsageClientAuth},
		}),
	}
	return issuers, certs
}

// reconcileAPICertManagerObjects syncs the cert-manager objects that issue the API mTLS certificates. It runs in
// place of reconcileAPITLSSecrets in cert-manager mode.
func (r *FalconClusterGuardReconciler) reconcileAPICertManagerObjects(ctx context.Context, base components.BaseConfig) error {
	issuers, certs := apiCertManagerObjects(base)
	for _, iss := range issuers {
		if err := components.SyncIssuer(ctx, r, base, iss); err != nil {
			return err
		}
	}
	for _, cert := range certs {
		if err := components.SyncCertificate(ctx, r, base, cert); err != nil {
			return err
		}
	}
	return nil
}

// reconcileCertManager syncs the cert-manager objects of the enabled components and sets ConditionCertManagerReady.
// It returns ready=false while cert-manager mode is requested but its certificates cannot be used yet; Reconcile then
// builds no component and returns result. Outside cert-manager mode it only removes the condition.
//
// certs are the component Certificates issued by spec.certManager.issuerRef, synced after the API mTLS chain.
func (r *FalconClusterGuardReconciler) reconcileCertManager(ctx context.Context, req ctrl.Request, fcg *falconv1alpha1.FalconClusterGuard,
	base components.BaseConfig, controllerEnabled bool, certs ...*certv1.Certificate) (ready bool, result ctrl.Result, err error) {
	setCondition := func(status metav1.ConditionStatus, reason, message string) error {
		return k8sutils.ConditionsSet(r, ctx, req, r.log, fcg, &fcg.Status, metav1.Condition{
			Type: falconv1alpha1.ConditionCertManagerReady, Status: status, Reason: reason, Message: message,
			ObservedGeneration: fcg.GetGeneration(),
		})
	}

	if !fcg.Spec.CertManager.IsEnabled() {
		return true, ctrl.Result{}, k8sutils.ConditionsRemove(r, ctx, req, r.log, fcg, &fcg.Status, falconv1alpha1.ConditionCertManagerReady)
	}
	if !base.CertManagerInstalled {
		// The cert-manager watches and cache entries are set up at start only, so a requeue cannot help.
		const message = "spec.certManager.enabled is true but cert-manager is not installed; install cert-manager, then restart the operator"
		r.log.Info("FalconClusterGuard is waiting for cert-manager", "reason", falconv1alpha1.ReasonCertManagerNotInstalled)
		if err := setCondition(metav1.ConditionFalse, falconv1alpha1.ReasonCertManagerNotInstalled, message); err != nil {
			return false, ctrl.Result{}, err
		}
		return false, ctrl.Result{}, k8sutils.StatusUpdate(ctx, r.Client, r.Status(), req, r.log, fcg,
			falconv1alpha1.ConditionSuccess, metav1.ConditionFalse, falconv1alpha1.ReasonCertManagerNotInstalled, message)
	}

	// Entering cert-manager mode: no condition yet, or the last pass found cert-manager missing. The condition is
	// set before any Certificate is synced, so once it exists the mode-off path in Reconcile finds the objects.
	entering := true
	if c := meta.FindStatusCondition(fcg.Status.Conditions, falconv1alpha1.ConditionCertManagerReady); c != nil {
		entering = c.Reason == falconv1alpha1.ReasonCertManagerNotInstalled
	}
	if entering {
		if err := components.DeleteSelfSignedSecrets(ctx, r, fcg, base.InstallNamespace, selfSignedSecretNames...); err != nil {
			return false, ctrl.Result{}, err
		}
		if err := setCondition(metav1.ConditionFalse, falconv1alpha1.ReasonProgressing, "syncing the cert-manager certificates"); err != nil {
			return false, ctrl.Result{}, err
		}
	}

	var names []string
	if controllerEnabled {
		if err := r.reconcileAPICertManagerObjects(ctx, base); err != nil {
			return false, ctrl.Result{}, err
		}
		_, chain := apiCertManagerObjects(base)
		for _, c := range chain {
			names = append(names, c.Name)
		}
	}
	for _, cert := range certs {
		if err := components.SyncCertificate(ctx, r, base, cert); err != nil {
			return false, ctrl.Result{}, err
		}
		names = append(names, cert.Name)
	}

	for _, name := range names {
		issued, reason, message, err := components.CertificateReady(ctx, r, base.InstallNamespace, name)
		if err != nil {
			return false, ctrl.Result{}, err
		}
		if issued {
			continue
		}
		if reason == "" {
			reason = falconv1alpha1.ReasonProgressing // metav1.Condition rejects an empty reason.
		}
		r.log.Info("FalconClusterGuard is waiting for a cert-manager Certificate", "certificate", name, "reason", reason,
			"message", message, "requeueAfter", k8sutils.WorkloadNotReadyRequeue)
		if err := setCondition(metav1.ConditionFalse, reason, message); err != nil {
			return false, ctrl.Result{}, err
		}
		// The Owns watch on Certificates is the main trigger; the requeue is a backstop.
		return false, ctrl.Result{RequeueAfter: k8sutils.WorkloadNotReadyRequeue}, nil
	}
	return true, ctrl.Result{}, setCondition(metav1.ConditionTrue, falconv1alpha1.ReasonSucceeded, "cert-manager has issued every certificate")
}

// leaveCertManager deletes the cert-manager objects, then the gRPC CA Secret cert-manager wrote, once cert-manager
// mode is turned off. objs are the components' CertManagerObjects, Certificates before Issuers. The other Secrets
// cert-manager wrote are kept; the self-signed paths replace them in place, so the pods never lose their mounts.
// A Certificate left in place would make cert-manager overwrite the self-signed Secrets.
func (r *FalconClusterGuardReconciler) leaveCertManager(ctx context.Context, fcg *falconv1alpha1.FalconClusterGuard, objs ...client.Object) error {
	r.log.Info("cert-manager mode was turned off, removing the FalconClusterGuard cert-manager objects")
	if err := components.DeleteOwned(ctx, r, fcg, objs...); err != nil {
		return err
	}
	// falcon-grpc-ca holds the CA private key and no self-signed path writes it.
	return components.DeleteCertManagerSecrets(ctx, r, fcg, fcg.Spec.InstallNamespace, pkgcommon.ClusterGuardGRPCCACertificateName)
}

// apiTLSSecretsConsistent returns an error unless all three API mTLS secrets exist with their keys
// and both leaf certificates are signed by the CA.
func apiTLSSecretsConsistent(existing map[string]*corev1.Secret) error {
	for name, s := range existing {
		if components.IssuedByCertManager(s) {
			// cert-manager mode was turned off. Its leaves are signed by the falcon-grpc-ca chain, not by
			// falcon-api-ca, and must be replaced even when a falcon-api-ca happens to verify them.
			return fmt.Errorf("%s was issued by cert-manager", name)
		}
	}
	caSecret, ok := existing[pkgcommon.ClusterGuardControllerAPICASecretName]
	if !ok || len(caSecret.Data["ca.crt"]) == 0 {
		return fmt.Errorf("%s is missing or has no ca.crt", pkgcommon.ClusterGuardControllerAPICASecretName)
	}
	for _, name := range []string{pkgcommon.ClusterGuardControllerAPITLSSecretName, pkgcommon.ClusterGuardNodeSensorTLSSecretName} {
		s, ok := existing[name]
		if !ok || len(s.Data["tls.crt"]) == 0 || len(s.Data["tls.key"]) == 0 {
			return fmt.Errorf("%s is missing or has no tls.crt or tls.key", name)
		}
		if err := tls.FCGCheckSignedBy(s.Data["tls.crt"], caSecret.Data["ca.crt"]); err != nil {
			return fmt.Errorf("%s is not signed by the CA in %s: %w", name, pkgcommon.ClusterGuardControllerAPICASecretName, err)
		}
	}
	return nil
}
