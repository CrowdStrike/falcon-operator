package clusterguard_controller

import (
	"context"
	"slices"
	"testing"
	"time"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/crowdstrike/falcon-operator/pkg/tls"
	arv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

// enableCertManager switches a test controller to cert-manager mode with a ClusterIssuer named ca.
func enableCertManager(a *ClusterGuardController) {
	a.cfg.CertManagerInstalled = true
	a.cfg.CertManager = falconv1alpha1.FalconClusterGuardCertManager{
		Enabled:   ptr.To(true),
		IssuerRef: &falconv1alpha1.FalconClusterGuardIssuerRef{Name: "ca", Kind: certv1.ClusterIssuerKind, Group: "cert-manager.io"},
	}
}

func TestWebhookCertificate(t *testing.T) {
	for _, tt := range []struct {
		name     string
		validity *int
		want     time.Duration
	}{
		{name: "default validity", want: 3650 * 24 * time.Hour},
		{name: "custom validity", validity: ptr.To(30), want: 30 * 24 * time.Hour},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, _, a := newTestController(t)
			enableCertManager(a)
			a.cfg.ClusterGuardControllerConfig.TLS.Validity = tt.validity
			cert := a.WebhookCertificate()

			wantRef := cmmeta.ObjectReference{Name: "ca", Kind: certv1.ClusterIssuerKind, Group: "cert-manager.io"}
			if cert.Spec.IssuerRef != wantRef {
				t.Errorf("IssuerRef = %+v, want %+v", cert.Spec.IssuerRef, wantRef)
			}
			dns := a.webhookDNSNames()
			if cert.Spec.CommonName != dns[0] || !slices.Equal(cert.Spec.DNSNames, dns) {
				t.Errorf("CommonName %q, DNSNames %v; want %q, %v", cert.Spec.CommonName, cert.Spec.DNSNames, dns[0], dns)
			}
			if cert.Name != pkgcommon.ClusterGuardControllerTLSSecretName || cert.Spec.SecretName != cert.Name {
				t.Errorf("name %q, secretName %q", cert.Name, cert.Spec.SecretName)
			}
			if cert.Namespace != testNamespace {
				t.Errorf("namespace %q, want %q", cert.Namespace, testNamespace)
			}
			if cert.Spec.Duration == nil || cert.Spec.Duration.Duration != tt.want {
				t.Errorf("Duration = %v, want %v", cert.Spec.Duration, tt.want)
			}
			if !slices.Contains(cert.Spec.Usages, certv1.UsageServerAuth) || cert.Spec.IsCA {
				t.Errorf("Usages = %v, IsCA = %v; want %s, false", cert.Spec.Usages, cert.Spec.IsCA, certv1.UsageServerAuth)
			}
			if cert.Spec.SecretTemplate == nil {
				t.Fatal("SecretTemplate is nil")
			}
			labels := cert.Spec.SecretTemplate.Labels
			if labels["app"] != pkgcommon.FalconAdmissionServiceApp {
				t.Errorf("secretTemplate labels %v lack app=%s", labels, pkgcommon.FalconAdmissionServiceApp)
			}
			if !k8sutils.IsCached(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Labels: labels}}) {
				t.Errorf("a Secret with secretTemplate labels %v is outside the manager cache", labels)
			}
			if !k8sutils.IsCached(cert) {
				t.Errorf("Certificate labels %v are outside the manager cache", cert.Labels)
			}
		})
	}
}

func TestReconcileValidatingWebhookInCertManagerMode(t *testing.T) {
	ctx := context.Background()
	injected := []byte("injected")
	getVWC := func(t *testing.T, r *fakeReconciler) *arv1.ValidatingWebhookConfiguration {
		t.Helper()
		vwc := &arv1.ValidatingWebhookConfiguration{}
		if err := r.Get(ctx, types.NamespacedName{Name: pkgcommon.ClusterGuardControllerValidatingWebhookName}, vwc); err != nil {
			t.Fatal(err)
		}
		return vwc
	}
	// inject plays cainjector: it writes the caBundle into every webhook.
	inject := func(t *testing.T, r *fakeReconciler) {
		t.Helper()
		vwc := getVWC(t, r)
		for i := range vwc.Webhooks {
			vwc.Webhooks[i].ClientConfig.CABundle = injected
		}
		if err := r.Update(ctx, vwc); err != nil {
			t.Fatal(err)
		}
	}
	newController := func(t *testing.T) (*fakeReconciler, *ClusterGuardController) {
		r, _, a := newTestController(t)
		a.cfg.ClusterGuardControllerConfig.AdmissionControlEnabled = ptr.To(true)
		return r, a
	}
	wantInjectFrom := testNamespace + "/" + pkgcommon.ClusterGuardControllerTLSSecretName

	t.Run("annotation and no caBundle", func(t *testing.T) {
		_, a := newController(t)
		enableCertManager(a)
		vwc := a.ValidatingWebhook(nil)
		if got := vwc.Annotations[certv1.WantInjectAnnotation]; got != wantInjectFrom {
			t.Errorf("inject-ca-from = %q, want %q", got, wantInjectFrom)
		}
		for _, w := range vwc.Webhooks {
			if len(w.ClientConfig.CABundle) != 0 {
				t.Errorf("webhook %s caBundle = %q, want empty", w.Name, w.ClientConfig.CABundle)
			}
		}
	})

	t.Run("injected caBundle is not drift", func(t *testing.T) {
		r, a := newController(t)
		enableCertManager(a)
		if _, err := a.reconcileValidatingWebhook(ctx, nil); err != nil {
			t.Fatal(err)
		}
		inject(t, r)
		updated, err := a.reconcileValidatingWebhook(ctx, nil)
		if err != nil || updated {
			t.Fatalf("reconcileValidatingWebhook() = %v, %v; want false, nil", updated, err)
		}
		a.cfg.ClusterGuardControllerConfig.AdmissionControlTimeoutSeconds = ptr.To(int32(20))
		if updated, err := a.reconcileValidatingWebhook(ctx, nil); err != nil || !updated {
			t.Fatalf("after a timeout change: %v, %v; want true, nil", updated, err)
		}
		for _, w := range getVWC(t, r).Webhooks {
			if string(w.ClientConfig.CABundle) != string(injected) {
				t.Errorf("webhook %s caBundle = %q, want the injected one kept", w.Name, w.ClientConfig.CABundle)
			}
		}
	})

	t.Run("switching modes", func(t *testing.T) {
		r, a := newController(t)
		if _, err := a.reconcileValidatingWebhook(ctx, []byte("self")); err != nil {
			t.Fatal(err)
		}
		enableCertManager(a)
		if updated, err := a.reconcileValidatingWebhook(ctx, nil); err != nil || !updated {
			t.Fatalf("to cert-manager: %v, %v; want true, nil", updated, err)
		}
		if got := getVWC(t, r).Annotations[certv1.WantInjectAnnotation]; got != wantInjectFrom {
			t.Errorf("inject-ca-from after switching on = %q", got)
		}
		inject(t, r)

		a.cfg.CertManager.Enabled = ptr.To(false)
		if updated, err := a.reconcileValidatingWebhook(ctx, []byte("self")); err != nil || !updated {
			t.Fatalf("to self-signed: %v, %v; want true, nil", updated, err)
		}
		vwc := getVWC(t, r)
		if _, ok := vwc.Annotations[certv1.WantInjectAnnotation]; ok {
			t.Error("inject-ca-from kept after switching off")
		}
		for _, w := range vwc.Webhooks {
			if string(w.ClientConfig.CABundle) != "self" {
				t.Errorf("webhook %s caBundle = %q, want %q", w.Name, w.ClientConfig.CABundle, "self")
			}
		}
	})
}

func TestReconcileDeploymentUpdatesVolumes(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	key := types.NamespacedName{Name: pkgcommon.ClusterGuardControllerDeploymentName, Namespace: testNamespace}
	if err := a.reconcileDeployment(ctx); err != nil {
		t.Fatal(err)
	}
	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, key, dep); err != nil {
		t.Fatal(err)
	}
	if err := a.reconcileDeployment(ctx); err != nil {
		t.Fatal(err)
	}
	unchanged := &appsv1.Deployment{}
	if err := r.Get(ctx, key, unchanged); err != nil {
		t.Fatal(err)
	}
	if unchanged.ResourceVersion != dep.ResourceVersion {
		t.Errorf("no-op reconcile updated the Deployment: %s -> %s", dep.ResourceVersion, unchanged.ResourceVersion)
	}

	enableCertManager(a)
	if err := a.reconcileDeployment(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, key, dep); err != nil {
		t.Fatal(err)
	}
	for _, v := range dep.Spec.Template.Spec.Volumes {
		if v.Name == "falcon-api-ca" && v.Secret.SecretName != pkgcommon.ClusterGuardControllerAPITLSSecretName {
			t.Errorf("falcon-api-ca reads %s after the switch, want %s", v.Secret.SecretName, pkgcommon.ClusterGuardControllerAPITLSSecretName)
		}
	}
}

// issuedSecret returns a Secret as cert-manager writes it for the Certificate of the same name: annotated, with no
// owner reference.
func issuedSecret(name string) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace,
		Annotations: map[string]string{certv1.CertificateNameKey: name}}}
}

func TestCleanupRemovesCertManagerObjects(t *testing.T) {
	ctx := context.Background()
	r, owner, a := newTestController(t)
	enableCertManager(a)
	owned := func(obj client.Object) client.Object {
		if err := ctrl.SetControllerReference(owner, obj, r.Scheme()); err != nil {
			t.Fatal(err)
		}
		return obj
	}
	var objs []client.Object
	for _, name := range []string{pkgcommon.ClusterGuardControllerTLSSecretName, pkgcommon.ClusterGuardGRPCCACertificateName,
		pkgcommon.ClusterGuardControllerAPITLSSecretName, pkgcommon.ClusterGuardNodeSensorTLSSecretName} {
		objs = append(objs, owned(&certv1.Certificate{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace}}),
			issuedSecret(name))
	}
	for _, name := range []string{pkgcommon.ClusterGuardGRPCCAIssuerName, pkgcommon.ClusterGuardGRPCSelfSignedIssuerName} {
		objs = append(objs, owned(&certv1.Issuer{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: testNamespace}}))
	}
	user := issuedSecret("user-tls")
	for _, obj := range append(objs, user) {
		if err := r.Create(ctx, obj); err != nil {
			t.Fatal(err)
		}
	}

	if err := a.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup() error: %v", err)
	}
	for _, obj := range objs {
		if err := r.Get(ctx, client.ObjectKeyFromObject(obj), obj); !apierrors.IsNotFound(err) {
			t.Errorf("%T %s: Get error = %v, want NotFound", obj, obj.GetName(), err)
		}
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(user), &corev1.Secret{}); err != nil {
		t.Errorf("Secret user-tls, not written for an FCG Certificate, was not kept: %v", err)
	}
}

func TestCleanupWithoutCertManagerSkipsItsKinds(t *testing.T) {
	ctx := context.Background()
	// No certv1 in the scheme, so a Get of a cert-manager kind fails, as it does on a cluster without the CRDs.
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)
	owner := &falconv1alpha1.FalconClusterGuard{
		TypeMeta:   metav1.TypeMeta{APIVersion: falconv1alpha1.GroupVersion.String(), Kind: "FalconClusterGuard"},
		ObjectMeta: metav1.ObjectMeta{Name: "test-fcg", UID: "uid-test-fcg"},
	}
	leftover := issuedSecret(pkgcommon.ClusterGuardControllerTLSSecretName)
	r := &fakeReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(owner, leftover).WithStatusSubresource(owner).Build()}
	a := New(r, Config{BaseConfig: components.BaseConfig{
		InstallNamespace: testNamespace,
		Owner:            owner,
		Status:           &owner.Status,
		Request:          ctrl.Request{NamespacedName: types.NamespacedName{Name: owner.Name}},
	}})

	if err := a.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup() error = %v, want nil when cert-manager is not installed", err)
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(leftover), &corev1.Secret{}); !apierrors.IsNotFound(err) {
		t.Errorf("leftover cert-manager Secret: Get error = %v, want NotFound", err)
	}
}

func TestReconcileTLSSecretReplacesCertManagerSecret(t *testing.T) {
	tests := []struct {
		name   string
		issued bool // written by cert-manager: annotated, fao label, controlled by its Certificate
		caCrt  bool
	}{
		{name: "issued by cert-manager with ca.crt", issued: true, caCrt: true},
		{name: "self-signed without ca.crt", issued: false, caCrt: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			r, owner, a := newTestController(t)
			dnsNames := a.webhookDNSNames()
			// Matching DNS names, so only the cert-manager metadata or the missing ca.crt can trigger regeneration.
			cert, key, ca, err := tls.CertSetup(testNamespace, 1, tls.CertInfo{CommonName: dnsNames[0], DNSNames: dnsNames})
			if err != nil {
				t.Fatal(err)
			}
			data := map[string][]byte{"tls.crt": cert, "tls.key": key}
			if tt.caCrt {
				data["ca.crt"] = ca
			}
			s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.ClusterGuardControllerTLSSecretName,
				Namespace: testNamespace, Labels: a.tlsSecretLabels()}, Type: corev1.SecretTypeTLS, Data: data}
			if tt.issued {
				s.Annotations = map[string]string{certv1.CertificateNameKey: s.Name}
				s.Labels[certv1.PartOfCertManagerControllerLabelKey] = "true"
				s.OwnerReferences = []metav1.OwnerReference{{APIVersion: certv1.SchemeGroupVersion.String(),
					Kind: certv1.CertificateKind, Name: s.Name, UID: "uid-cert", Controller: ptr.To(true)}}
			} else if err := ctrl.SetControllerReference(owner, s, r.Scheme()); err != nil {
				t.Fatal(err)
			}
			if err := r.Create(ctx, s); err != nil {
				t.Fatal(err)
			}

			if _, err := a.reconcileTLSSecret(ctx); err != nil {
				t.Fatalf("reconcileTLSSecret() error: %v", err)
			}
			got := &corev1.Secret{}
			if err := r.Get(ctx, client.ObjectKeyFromObject(s), got); err != nil {
				t.Fatal(err)
			}
			if string(got.Data["tls.crt"]) == string(cert) || len(got.Data["ca.crt"]) == 0 {
				t.Error("webhook Secret was not regenerated with a ca.crt")
			}
			if _, ok := got.Annotations[certv1.CertificateNameKey]; ok || got.Labels[certv1.PartOfCertManagerControllerLabelKey] != "" {
				t.Errorf("cert-manager metadata kept: annotations %v, labels %v", got.Annotations, got.Labels)
			}
			if len(got.OwnerReferences) != 1 || !metav1.IsControlledBy(got, owner) {
				t.Errorf("owner references = %+v, want the FalconClusterGuard as the only controller", got.OwnerReferences)
			}
		})
	}
}
