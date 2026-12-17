package controllers

import (
	"context"
	"crypto/x509"
	"encoding/pem"
	"slices"
	"strings"
	"testing"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/crowdstrike/falcon-operator/pkg/tls"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func TestReconcileAPITLSSecretsKeepsPKIConsistent(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)
	const namespace = "falcon-clusterguard"

	fcg := &falconv1alpha1.FalconClusterGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "test-fcg", UID: "uid-test-fcg"},
		Spec:       falconv1alpha1.FalconClusterGuardSpec{InstallNamespace: namespace},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(fcg).WithStatusSubresource(fcg).Build()
	r := &FalconClusterGuardReconciler{Client: c, Reader: c, RuntimeScheme: scheme, log: logr.Discard()}
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: fcg.Name}}

	get := func(name string) *corev1.Secret {
		t.Helper()
		s := &corev1.Secret{}
		if err := c.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, s); err != nil {
			t.Fatalf("get Secret %s: %v", name, err)
		}
		return s
	}
	reconcile := func() []byte {
		t.Helper()
		if err := r.reconcileAPITLSSecrets(ctx, req, fcg); err != nil {
			t.Fatalf("reconcileAPITLSSecrets() error: %v", err)
		}
		ca := get(common.ClusterGuardControllerAPICASecretName).Data["ca.crt"]
		for _, name := range []string{common.ClusterGuardControllerAPITLSSecretName, common.ClusterGuardNodeSensorTLSSecretName} {
			if err := tls.FCGCheckSignedBy(get(name).Data["tls.crt"], ca); err != nil {
				t.Fatalf("%s is not signed by the CA: %v", name, err)
			}
		}
		return ca
	}

	ca := reconcile()

	block, _ := pem.Decode(get(common.ClusterGuardControllerAPITLSSecretName).Data["tls.crt"])
	if block == nil {
		t.Fatal("failed to decode the API server tls.crt")
	}
	serverCert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		t.Fatal(err)
	}
	wantDNSNames := []string{
		"api.falcon-clusterguard.svc",
		"api.falcon-clusterguard.svc.cluster.local",
		"api.falcon-clusterguard",
		"api",
	}
	if !slices.Equal(serverCert.DNSNames, wantDNSNames) {
		t.Errorf("API server DNSNames = %v, want %v", serverCert.DNSNames, wantDNSNames)
	}

	if got := reconcile(); string(got) != string(ca) {
		t.Error("a consistent set of secrets was regenerated")
	}

	if err := c.Delete(ctx, get(common.ClusterGuardNodeSensorTLSSecretName)); err != nil {
		t.Fatal(err)
	}
	got := reconcile()
	if string(got) == string(ca) {
		t.Error("a missing leaf secret did not regenerate the CA")
	}
	ca = got

	otherCA, _, err := tls.FCGGenerateCA("other-ca", 1)
	if err != nil {
		t.Fatal(err)
	}
	caSecret := get(common.ClusterGuardControllerAPICASecretName)
	caSecret.Data["ca.crt"] = otherCA
	if err := c.Update(ctx, caSecret); err != nil {
		t.Fatal(err)
	}
	if got := reconcile(); string(got) == string(ca) || string(got) == string(otherCA) {
		t.Error("a CA that did not sign the leaves was not regenerated")
	}
}

func TestReconcileAPICertManagerObjects(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)
	_ = certv1.AddToScheme(scheme)
	const namespace = "falcon-system"
	fcg := &falconv1alpha1.FalconClusterGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "test-fcg", UID: "uid-test-fcg"},
		Spec:       falconv1alpha1.FalconClusterGuardSpec{InstallNamespace: namespace},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(fcg).WithStatusSubresource(fcg).Build()
	r := &FalconClusterGuardReconciler{Client: c, Reader: c, RuntimeScheme: scheme, log: logr.Discard()}
	base := components.BaseConfig{
		Request:          ctrl.Request{NamespacedName: types.NamespacedName{Name: fcg.Name}},
		Owner:            fcg,
		Status:           &fcg.Status,
		InstallNamespace: namespace,
	}
	getCert := func(t *testing.T, r *FalconClusterGuardReconciler, name string) *certv1.Certificate {
		t.Helper()
		cert := &certv1.Certificate{}
		if err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, cert); err != nil {
			t.Fatalf("get Certificate %s: %v", name, err)
		}
		return cert
	}

	if err := r.reconcileAPICertManagerObjects(ctx, base); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]func(*certv1.Issuer) bool{
		common.ClusterGuardGRPCSelfSignedIssuerName: func(i *certv1.Issuer) bool { return i.Spec.SelfSigned != nil },
		common.ClusterGuardGRPCCAIssuerName: func(i *certv1.Issuer) bool {
			return i.Spec.CA != nil && i.Spec.CA.SecretName == common.ClusterGuardGRPCCACertificateName
		},
	} {
		iss := &certv1.Issuer{}
		if err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, iss); err != nil {
			t.Fatalf("get Issuer %s: %v", name, err)
		}
		if !metav1.IsControlledBy(iss, base.Owner) {
			t.Errorf("Issuer %s is not controlled by the FCG", name)
		}
		if !want(iss) {
			t.Errorf("Issuer %s spec = %+v", name, iss.Spec)
		}
	}
	ca := getCert(t, r, common.ClusterGuardGRPCCACertificateName)
	if !ca.Spec.IsCA || ca.Spec.IssuerRef.Name != common.ClusterGuardGRPCSelfSignedIssuerName ||
		!slices.Contains(ca.Spec.Usages, certv1.UsageCertSign) {
		t.Errorf("CA Certificate spec = %+v", ca.Spec)
	}
	api := getCert(t, r, common.ClusterGuardControllerAPITLSSecretName)
	if api.Spec.IssuerRef.Name != common.ClusterGuardGRPCCAIssuerName ||
		!slices.Contains(api.Spec.Usages, certv1.UsageServerAuth) {
		t.Errorf("API Certificate spec = %+v", api.Spec)
	}
	sensor := getCert(t, r, common.ClusterGuardNodeSensorTLSSecretName)
	wantURI := "spiffe://cluster.local/ns/" + namespace + "/sa/falcon-sensor"
	if !slices.Equal(sensor.Spec.URIs, []string{wantURI}) || sensor.Spec.IssuerRef.Name != common.ClusterGuardGRPCCAIssuerName ||
		!slices.Contains(sensor.Spec.Usages, certv1.UsageClientAuth) {
		t.Errorf("node sensor Certificate spec = %+v", sensor.Spec)
	}
	for _, cert := range []*certv1.Certificate{ca, api, sensor} {
		if !metav1.IsControlledBy(cert, base.Owner) {
			t.Errorf("Certificate %s is not controlled by the FCG", cert.Name)
		}
		if cert.Spec.SecretName != cert.Name {
			t.Errorf("Certificate %s secretName = %q, want its own name", cert.Name, cert.Spec.SecretName)
		}
		if !k8sutils.IsCached(cert) {
			t.Errorf("Certificate %s labels are outside the manager cache", cert.Name)
		}
		if cert.Spec.SecretTemplate == nil ||
			!k8sutils.IsCached(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Labels: cert.Spec.SecretTemplate.Labels}}) {
			t.Errorf("Certificate %s secretTemplate labels are outside the manager cache", cert.Name)
		}
	}

	// A second reconcile with no changes must not update anything.
	issuerRV := func(name string) string {
		iss := &certv1.Issuer{}
		if err := r.Get(ctx, types.NamespacedName{Name: name, Namespace: namespace}, iss); err != nil {
			t.Fatal(err)
		}
		return iss.ResourceVersion
	}
	caIssuerBefore := issuerRV(common.ClusterGuardGRPCCAIssuerName)
	if err := r.reconcileAPICertManagerObjects(ctx, base); err != nil {
		t.Fatal(err)
	}
	for _, cert := range []*certv1.Certificate{ca, api, sensor} {
		if after := getCert(t, r, cert.Name).ResourceVersion; after != cert.ResourceVersion {
			t.Errorf("Certificate %s ResourceVersion changed %s -> %s on a no-op reconcile", cert.Name, cert.ResourceVersion, after)
		}
	}
	if after := issuerRV(common.ClusterGuardGRPCCAIssuerName); after != caIssuerBefore {
		t.Errorf("Issuer ResourceVersion changed %s -> %s on a no-op reconcile", caIssuerBefore, after)
	}
}

func TestAPITLSSecretsConsistentRejectsCertManagerSecret(t *testing.T) {
	ctx := context.Background()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)
	fcg := &falconv1alpha1.FalconClusterGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "test-fcg", UID: "uid-test-fcg"},
		Spec:       falconv1alpha1.FalconClusterGuardSpec{InstallNamespace: "falcon-clusterguard"},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(fcg).WithStatusSubresource(fcg).Build()
	r := &FalconClusterGuardReconciler{Client: c, Reader: c, RuntimeScheme: scheme, log: logr.Discard()}
	if err := r.reconcileAPITLSSecrets(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: fcg.Name}}, fcg); err != nil {
		t.Fatal(err)
	}
	existing := map[string]*corev1.Secret{}
	for _, name := range []string{common.ClusterGuardControllerAPICASecretName, common.ClusterGuardControllerAPITLSSecretName,
		common.ClusterGuardNodeSensorTLSSecretName} {
		s := &corev1.Secret{}
		if err := c.Get(ctx, types.NamespacedName{Name: name, Namespace: "falcon-clusterguard"}, s); err != nil {
			t.Fatal(err)
		}
		existing[name] = s
	}
	if err := apiTLSSecretsConsistent(existing); err != nil {
		t.Fatalf("a freshly written set is inconsistent: %v", err)
	}
	existing[common.ClusterGuardNodeSensorTLSSecretName].Annotations = map[string]string{certv1.CertificateNameKey: "x"}
	if err := apiTLSSecretsConsistent(existing); err == nil || !strings.Contains(err.Error(), "issued by cert-manager") {
		t.Errorf("apiTLSSecretsConsistent() error = %v, want one containing %q", err, "issued by cert-manager")
	}
}
