package components

import (
	"context"
	"strings"
	"testing"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const cmTestNamespace = "falcon-system"

func newCertManagerTest(t *testing.T, objs ...client.Object) (*fakeReconciler, BaseConfig) {
	t.Helper()
	o := owner("test-fcg")
	c := fake.NewClientBuilder().WithScheme(newScheme(t)).WithObjects(append(objs, o)...).
		WithStatusSubresource(o, &certv1.Certificate{}).Build()
	return &fakeReconciler{Client: c}, BaseConfig{
		Request:          ctrl.Request{NamespacedName: types.NamespacedName{Name: o.Name}},
		Owner:            o,
		Status:           &o.Status,
		InstallNamespace: cmTestNamespace,
	}
}

func testCertificate(dnsNames ...string) *certv1.Certificate {
	return &certv1.Certificate{
		TypeMeta:   metav1.TypeMeta{APIVersion: certv1.SchemeGroupVersion.String(), Kind: certv1.CertificateKind},
		ObjectMeta: metav1.ObjectMeta{Name: "falcon-api-tls", Namespace: cmTestNamespace, Labels: map[string]string{"a": "1"}},
		Spec: certv1.CertificateSpec{
			SecretName: "falcon-api-tls",
			DNSNames:   dnsNames,
			IssuerRef:  cmmeta.ObjectReference{Name: "ca", Kind: certv1.IssuerKind, Group: "cert-manager.io"},
		},
	}
}

func testIssuer(caSecret string) *certv1.Issuer {
	return &certv1.Issuer{
		TypeMeta:   metav1.TypeMeta{APIVersion: certv1.SchemeGroupVersion.String(), Kind: certv1.IssuerKind},
		ObjectMeta: metav1.ObjectMeta{Name: "falcon-grpc-ca-issuer", Namespace: cmTestNamespace, Labels: map[string]string{"a": "1"}},
		Spec: certv1.IssuerSpec{IssuerConfig: certv1.IssuerConfig{
			CA: &certv1.CAIssuer{SecretName: caSecret},
		}},
	}
}

func TestSyncCertificate(t *testing.T) {
	ctx := context.Background()
	r, cfg := newCertManagerTest(t)
	key := types.NamespacedName{Name: "falcon-api-tls", Namespace: cmTestNamespace}

	if err := SyncCertificate(ctx, r, cfg, testCertificate("a.svc")); err != nil {
		t.Fatalf("create: %v", err)
	}
	got := &certv1.Certificate{}
	if err := r.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if !metav1.IsControlledBy(got, cfg.Owner) {
		t.Fatal("created Certificate is not controlled by the FalconClusterGuard")
	}
	if got.Labels["a"] != "1" {
		t.Errorf("labels = %v, want a=1", got.Labels)
	}
	rv := got.ResourceVersion

	if err := SyncCertificate(ctx, r, cfg, testCertificate("a.svc")); err != nil {
		t.Fatalf("no-op sync: %v", err)
	}
	_ = r.Get(ctx, key, got)
	if got.ResourceVersion != rv {
		t.Error("an unchanged Certificate was updated")
	}

	got.Labels["extra"] = "kept"
	if err := r.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	if err := SyncCertificate(ctx, r, cfg, testCertificate("b.svc")); err != nil {
		t.Fatalf("drift sync: %v", err)
	}
	_ = r.Get(ctx, key, got)
	if len(got.Spec.DNSNames) != 1 || got.Spec.DNSNames[0] != "b.svc" {
		t.Errorf("DNSNames = %v, want [b.svc]", got.Spec.DNSNames)
	}
	if got.Labels["extra"] != "kept" || got.Labels["a"] != "1" {
		t.Errorf("labels = %v, want the desired labels plus extra=kept", got.Labels)
	}
}

func TestSyncCertificateRefusesNotOwnedCertificate(t *testing.T) {
	ctx := context.Background()
	notOwned := testCertificate("a.svc")
	r, cfg := newCertManagerTest(t, notOwned)
	err := SyncCertificate(ctx, r, cfg, testCertificate("b.svc"))
	if err == nil || !strings.Contains(err.Error(), "is not controlled by") {
		t.Fatalf("SyncCertificate() error = %v, want one containing %q", err, "is not controlled by")
	}
	got := &certv1.Certificate{}
	_ = r.Get(ctx, client.ObjectKeyFromObject(notOwned), got)
	if len(got.Spec.DNSNames) != 1 || got.Spec.DNSNames[0] != "a.svc" {
		t.Errorf("not-owned Certificate DNSNames = %v, want it unchanged at [a.svc]", got.Spec.DNSNames)
	}
}

func TestSyncIssuerFixesDrift(t *testing.T) {
	ctx := context.Background()
	r, cfg := newCertManagerTest(t)
	key := types.NamespacedName{Name: "falcon-grpc-ca-issuer", Namespace: cmTestNamespace}

	if err := SyncIssuer(ctx, r, cfg, testIssuer("ca-1")); err != nil {
		t.Fatalf("create: %v", err)
	}
	got := &certv1.Issuer{}
	if err := r.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	got.Labels["extra"] = "kept"
	if err := r.Update(ctx, got); err != nil {
		t.Fatal(err)
	}
	if err := SyncIssuer(ctx, r, cfg, testIssuer("ca-2")); err != nil {
		t.Fatalf("drift sync: %v", err)
	}
	_ = r.Get(ctx, key, got)
	if got.Spec.CA == nil || got.Spec.CA.SecretName != "ca-2" {
		t.Errorf("CA = %+v, want secretName ca-2", got.Spec.CA)
	}
	if got.Labels["extra"] != "kept" || got.Labels["a"] != "1" {
		t.Errorf("labels = %v, want the desired labels plus extra=kept", got.Labels)
	}
}

func TestDeleteCertManagerSecrets(t *testing.T) {
	o := owner("test-fcg")
	secret := func(name string, annotations map[string]string) *corev1.Secret {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cmTestNamespace, Annotations: annotations}}
	}
	owned := ownedBy(t, newScheme(t), o, secret("owned", nil))
	issued := secret("issued", map[string]string{certv1.CertificateNameKey: "issued"})
	plain := secret("plain", nil)
	other := secret("other", map[string]string{certv1.CertificateNameKey: "someone-else"})
	r, cfg := newCertManagerTest(t, owned, issued, plain, other)

	if err := DeleteCertManagerSecrets(context.Background(), r, cfg.Owner, cmTestNamespace,
		"owned", "issued", "plain", "other", "missing"); err != nil {
		t.Fatal(err)
	}
	for obj, want := range map[client.Object]bool{owned: false, issued: false, plain: true, other: true} {
		if got := exists(t, r, obj); got != want {
			t.Errorf("Secret %s exists = %v, want %v", obj.GetName(), got, want)
		}
	}
}

func TestAdoptCertManagerSecret(t *testing.T) {
	o := owner("test-fcg")
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{
		Name: "falcon-api-tls", Namespace: cmTestNamespace,
		Annotations: map[string]string{
			certv1.CertificateNameKey:      "falcon-api-tls",
			certv1.IssuerNameAnnotationKey: "falcon-grpc-ca-issuer",
			"example.com/keep":             "yes",
		},
		Labels: map[string]string{certv1.PartOfCertManagerControllerLabelKey: "true", "app": "x"},
		OwnerReferences: []metav1.OwnerReference{{APIVersion: certv1.SchemeGroupVersion.String(), Kind: certv1.CertificateKind,
			Name: "falcon-api-tls", UID: "uid-cert", Controller: ptr.To(true)}},
	}}

	for range 2 { // The second call covers a Secret the FCG already controls.
		if err := AdoptCertManagerSecret(newScheme(t), o, s); err != nil {
			t.Fatalf("AdoptCertManagerSecret() error: %v", err)
		}
	}
	if len(s.Annotations) != 1 || s.Annotations["example.com/keep"] != "yes" {
		t.Errorf("annotations = %v, want only example.com/keep", s.Annotations)
	}
	if len(s.Labels) != 1 || s.Labels["app"] != "x" {
		t.Errorf("labels = %v, want only app=x", s.Labels)
	}
	if len(s.OwnerReferences) != 1 || !metav1.IsControlledBy(s, o) {
		t.Errorf("owner references = %+v, want the FalconClusterGuard as the only controller", s.OwnerReferences)
	}
}

func TestDeleteSelfSignedSecrets(t *testing.T) {
	o := owner("test-fcg")
	scheme := newScheme(t)
	secret := func(name string, annotations map[string]string) *corev1.Secret {
		return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cmTestNamespace, Annotations: annotations}}
	}
	owned := ownedBy(t, scheme, o, secret("owned", nil))
	ownedIssued := ownedBy(t, scheme, o, secret("owned-issued", map[string]string{certv1.CertificateNameKey: "owned-issued"}))
	plain := secret("plain", nil)
	r, cfg := newCertManagerTest(t, owned, ownedIssued, plain)

	if err := DeleteSelfSignedSecrets(context.Background(), r, cfg.Owner, cmTestNamespace,
		"owned", "owned-issued", "plain", "missing"); err != nil {
		t.Fatal(err)
	}
	for obj, want := range map[client.Object]bool{owned: false, ownedIssued: true, plain: true} {
		if got := exists(t, r, obj); got != want {
			t.Errorf("Secret %s exists = %v, want %v", obj.GetName(), got, want)
		}
	}
}
