package image_analyzer

import (
	"context"
	"slices"
	"testing"
	"time"

	"fmt"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	cmmeta "github.com/cert-manager/cert-manager/pkg/apis/meta/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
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

// withCertManager switches ia to cert-manager mode with the Issuer named ca.
func withCertManager(ia *ImageAnalyzer) *ImageAnalyzer {
	ia.cfg.CertManagerInstalled = true
	ia.cfg.CertManager = falconv1alpha1.FalconClusterGuardCertManager{
		Enabled:   ptr.To(true),
		IssuerRef: &falconv1alpha1.FalconClusterGuardIssuerRef{Name: "ca", Kind: certv1.IssuerKind, Group: "cert-manager.io"},
	}
	return ia
}

func TestTLSCertificate(t *testing.T) {
	for _, tt := range []struct {
		name       string
		svc        falconv1alpha1.FalconImageAnalyzerAgentServiceSpec
		wantCN     string
		wantExpiry time.Duration
	}{
		{name: "defaults", wantCN: "iar-agent-service." + testNamespace + ".svc", wantExpiry: 3650 * 24 * time.Hour},
		{name: "domain and expiration", svc: falconv1alpha1.FalconImageAnalyzerAgentServiceSpec{DomainName: "testing.io", CertExpiration: 30},
			wantCN: "iar-agent-service." + testNamespace + ".svc.testing.io", wantExpiry: 30 * 24 * time.Hour},
	} {
		t.Run(tt.name, func(t *testing.T) {
			owner := ownerCR()
			ia := withCertManager(newTestIA(newFakeReconciler(owner), owner,
				falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{IARAgentService: tt.svc}))
			cert := ia.TLSCertificate()

			if cert.Spec.CommonName != tt.wantCN || !slices.Equal(cert.Spec.DNSNames, ia.iarDNSNames()) || len(cert.Spec.DNSNames) != 3 {
				t.Errorf("CommonName %q, DNSNames %v; want %q, %v", cert.Spec.CommonName, cert.Spec.DNSNames, tt.wantCN, ia.iarDNSNames())
			}
			if cert.Name != pkgcommon.FCGImageAnalyzerTLSSecretName || cert.Spec.SecretName != cert.Name {
				t.Errorf("name %q, secretName %q", cert.Name, cert.Spec.SecretName)
			}
			if cert.Spec.Duration == nil || cert.Spec.Duration.Duration != tt.wantExpiry {
				t.Errorf("Duration = %v, want %v", cert.Spec.Duration, tt.wantExpiry)
			}
			if want := (cmmeta.ObjectReference{Name: "ca", Kind: certv1.IssuerKind, Group: "cert-manager.io"}); cert.Spec.IssuerRef != want {
				t.Errorf("IssuerRef = %+v, want %+v", cert.Spec.IssuerRef, want)
			}
			if !slices.Contains(cert.Spec.Usages, certv1.UsageServerAuth) {
				t.Errorf("Usages = %v, want %s", cert.Spec.Usages, certv1.UsageServerAuth)
			}
			labels := cert.Spec.SecretTemplate.Labels
			if labels[pkgcommon.AppLabelKey] != pkgcommon.FalconImageAnalyzerAgentServiceApp ||
				labels[pkgcommon.KubernetesComponentKey] != pkgcommon.FalconImageAnalyzerComponentName {
				t.Errorf("secretTemplate labels %v lack the KAC lookup labels", labels)
			}
			if !k8sutils.IsCached(&corev1.Secret{ObjectMeta: metav1.ObjectMeta{Labels: labels}}) || !k8sutils.IsCached(cert) {
				t.Errorf("Certificate or its Secret is outside the manager cache")
			}
		})
	}
}

func TestCleanupRemovesCertManagerObjects(t *testing.T) {
	for _, installed := range []bool{true, false} {
		t.Run(fmt.Sprintf("installed=%v", installed), func(t *testing.T) {
			ctx := context.Background()
			scheme := runtime.NewScheme()
			_ = clientgoscheme.AddToScheme(scheme)
			_ = falconv1alpha1.AddToScheme(scheme)
			if installed {
				_ = certv1.AddToScheme(scheme)
			}
			owner := ownerCR()
			owner.UID = "uid-test-fcg"
			secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.FCGImageAnalyzerTLSSecretName, Namespace: testNamespace,
				Annotations: map[string]string{certv1.CertificateNameKey: pkgcommon.FCGImageAnalyzerTLSSecretName}}}
			objs := []client.Object{owner, secret}
			var cert *certv1.Certificate
			if installed {
				cert = &certv1.Certificate{ObjectMeta: metav1.ObjectMeta{Name: pkgcommon.FCGImageAnalyzerTLSSecretName, Namespace: testNamespace}}
				if err := ctrl.SetControllerReference(owner, cert, scheme); err != nil {
					t.Fatal(err)
				}
				objs = append(objs, cert)
			}
			r := &fakeReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).
				WithObjects(objs...).WithStatusSubresource(owner).Build()}
			ia := New(r, Config{BaseConfig: components.BaseConfig{
				InstallNamespace:     testNamespace,
				Owner:                owner,
				Status:               &owner.Status,
				Request:              ctrl.Request{NamespacedName: types.NamespacedName{Name: owner.Name}},
				CertManagerInstalled: installed,
			}})

			if err := ia.Cleanup(ctx); err != nil {
				t.Fatalf("Cleanup() error: %v", err)
			}
			if err := r.Get(ctx, client.ObjectKeyFromObject(secret), &corev1.Secret{}); !apierrors.IsNotFound(err) {
				t.Errorf("IAR Secret: Get error = %v, want NotFound", err)
			}
			if cert != nil {
				if err := r.Get(ctx, client.ObjectKeyFromObject(cert), &certv1.Certificate{}); !apierrors.IsNotFound(err) {
					t.Errorf("IAR Certificate: Get error = %v, want NotFound", err)
				}
			}
		})
	}
}

func TestReconcileTLSSecretReplacesCertManagerSecret(t *testing.T) {
	ctx := context.Background()
	owner := ownerCR()
	owner.UID = "uid-test-fcg"
	r := newFakeReconciler(owner)
	ia := newTestIA(r, owner, falconv1alpha1.FalconClusterGuardImageAnalyzerSpec{})
	key := types.NamespacedName{Name: pkgcommon.FCGImageAnalyzerTLSSecretName, Namespace: testNamespace}
	issued := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: key.Name, Namespace: key.Namespace,
			Annotations: map[string]string{certv1.CertificateNameKey: key.Name},
			Labels:      map[string]string{certv1.PartOfCertManagerControllerLabelKey: "true"},
			OwnerReferences: []metav1.OwnerReference{{APIVersion: certv1.SchemeGroupVersion.String(),
				Kind: certv1.CertificateKind, Name: key.Name, UID: "uid-cert", Controller: ptr.To(true)}}},
		Type: corev1.SecretTypeTLS,
		Data: map[string][]byte{"tls.crt": []byte("issued"), "tls.key": []byte("issued")},
	}
	if err := r.Create(ctx, issued); err != nil {
		t.Fatal(err)
	}

	if err := ia.reconcileTLSSecret(ctx); err != nil {
		t.Fatalf("reconcileTLSSecret() error: %v", err)
	}
	got := &corev1.Secret{}
	if err := r.Get(ctx, key, got); err != nil {
		t.Fatal(err)
	}
	if string(got.Data["tls.crt"]) == "issued" || len(got.Data["ca.crt"]) == 0 {
		t.Error("IAR Secret written by cert-manager was not regenerated")
	}
	if components.IssuedByCertManager(got) || got.Labels[certv1.PartOfCertManagerControllerLabelKey] != "" {
		t.Errorf("cert-manager metadata kept: annotations %v, labels %v", got.Annotations, got.Labels)
	}
	if len(got.OwnerReferences) != 1 || !metav1.IsControlledBy(got, owner) {
		t.Errorf("owner references = %+v, want the FalconClusterGuard as the only controller", got.OwnerReferences)
	}
	assertKACDiscoveryLabels(t, got)

	// A self-signed Secret is reused.
	if err := ia.reconcileTLSSecret(ctx); err != nil {
		t.Fatal(err)
	}
	again := &corev1.Secret{}
	if err := r.Get(ctx, key, again); err != nil {
		t.Fatal(err)
	}
	if string(again.Data["tls.crt"]) != string(got.Data["tls.crt"]) {
		t.Error("self-signed IAR Secret was regenerated")
	}
}
