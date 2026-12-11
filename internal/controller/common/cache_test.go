package common

import (
	"context"
	"testing"

	certv1 "github.com/cert-manager/cert-manager/pkg/apis/certmanager/v1"
	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

// A namespace created by ReconcileNamespace is in the manager cache, so the owner's Owns watch sees it.
func TestReconcileNamespaceCreatesCachedNamespace(t *testing.T) {
	ctx := context.Background()
	owner := &falconv1alpha1.FalconClusterGuard{
		TypeMeta:   metav1.TypeMeta{APIVersion: falconv1alpha1.GroupVersion.String(), Kind: "FalconClusterGuard"},
		ObjectMeta: metav1.ObjectMeta{Name: "test-fcg", UID: "uid-test-fcg"},
	}
	r := newReadinessReconciler(t, owner)
	req := ctrl.Request{NamespacedName: types.NamespacedName{Name: owner.Name}}

	if err := ReconcileNamespace(ctx, r, req, owner, &owner.Status, readinessNamespace, pkgcommon.ClusterGuardComponentName); err != nil {
		t.Fatalf("ReconcileNamespace() error: %v", err)
	}
	ns := &corev1.Namespace{}
	if err := r.Get(ctx, types.NamespacedName{Name: readinessNamespace}, ns); err != nil {
		t.Fatal(err)
	}
	if !IsCached(ns) {
		t.Errorf("namespace is outside the manager cache selectors, labels %v", ns.Labels)
	}
}

// Objects the legacy reconcilers create stay in the manager cache.
func TestLegacyObjectsAreCached(t *testing.T) {
	node := &falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: "falcon-node-sensor"}}
	node.Spec.InstallNamespace = "falcon-system"
	node.Spec.Node.GKE.Enabled = ptr.To(false)
	node.Spec.Node.Tolerations = &[]corev1.Toleration{}
	objs := map[string]client.Object{
		"FalconNodeSensor DaemonSet":         assets.Daemonset(node.Name, "image", "sa", node),
		"FalconNodeSensor cleanup DaemonSet": assets.RemoveNodeDirDaemonset(node.Name+"-cleanup", "image", "sa", node),
		"FalconAdmission ResourceQuota":      assets.ResourceQuota("falcon-kac", "falcon-kac", pkgcommon.FalconAdmissionController, "2"),
	}
	for name, obj := range objs {
		if !IsCached(obj) {
			t.Errorf("%s is outside the manager cache selectors, labels %v", name, obj.GetLabels())
		}
	}
}

// cert-manager objects are cached only with the provider label, so other teams' Certificates stay out of the cache.
func TestCertManagerObjectsCachedByProviderLabel(t *testing.T) {
	provider := map[string]string{pkgcommon.FalconProviderKey: pkgcommon.FalconProviderValue}
	tests := []struct {
		name string
		obj  client.Object
		want bool
	}{
		{name: "unlabeled Certificate", obj: &certv1.Certificate{}, want: false},
		{name: "labeled Certificate", obj: &certv1.Certificate{ObjectMeta: metav1.ObjectMeta{Labels: provider}}, want: true},
		{name: "unlabeled Issuer", obj: &certv1.Issuer{}, want: false},
		{name: "labeled Issuer", obj: &certv1.Issuer{ObjectMeta: metav1.ObjectMeta{Labels: provider}}, want: true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := IsCached(tt.obj); got != tt.want {
				t.Errorf("IsCached() = %v, want %v", got, tt.want)
			}
		})
	}
	for obj := range CacheObjects() {
		switch obj.(type) {
		case *certv1.Certificate, *certv1.Issuer:
			t.Error("CacheObjects() must not hold cert-manager kinds: the manager fails to start when their CRDs are missing")
		}
	}
}
