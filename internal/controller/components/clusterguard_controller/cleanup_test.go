package clusterguard_controller

import (
	"context"
	"fmt"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/go-logr/logr"
	arv1 "k8s.io/api/admissionregistration/v1"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	rbacv1 "k8s.io/api/rbac/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const cleanupTestNamespace = "falcon-clusterguard"

type fakeReconciler struct {
	client.Client
}

func (f *fakeReconciler) GetK8sReader() client.Reader { return f.Client }
func (f *fakeReconciler) GetScheme() *runtime.Scheme  { return f.Client.Scheme() }
func (f *fakeReconciler) GetLog() logr.Logger         { return logr.Discard() }

func newCleanupTestController(t *testing.T, objs ...client.Object) (*fakeReconciler, *falconv1alpha1.FalconClusterGuard, *ClusterGuardController) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)

	owner := &falconv1alpha1.FalconClusterGuard{
		TypeMeta:   metav1.TypeMeta{APIVersion: falconv1alpha1.GroupVersion.String(), Kind: "FalconClusterGuard"},
		ObjectMeta: metav1.ObjectMeta{Name: "test-fcg", UID: "uid-test-fcg"},
	}
	r := &fakeReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(append(objs, owner)...).WithStatusSubresource(owner).Build()}
	clusterName := "test-cluster"
	return r, owner, New(r, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: cleanupTestNamespace,
			Image:            "quay.io/crowdstrike/falcon-clusterguard:latest",
			Cid:              "abc123-xx",
			Owner:            owner,
			Status:           &owner.Status,
			Request:          ctrl.Request{NamespacedName: types.NamespacedName{Name: owner.Name}},
		},
		ClusterName: &clusterName,
	})
}

// controlledBy lists every object of the kinds the clusterguard controller creates that is controlled by owner.
func controlledBy(t *testing.T, c client.Client, owner client.Object) []string {
	t.Helper()
	var names []string
	for _, obj := range controlledObjects(t, c, owner) {
		names = append(names, fmt.Sprintf("%T/%s", obj, obj.GetName()))
	}
	return names
}

// controlledObjects returns every object of the kinds the clusterguard controller creates that is controlled by owner.
func controlledObjects(t *testing.T, c client.Client, owner client.Object) []client.Object {
	t.Helper()
	lists := []client.ObjectList{
		&arv1.ValidatingWebhookConfigurationList{}, &appsv1.DeploymentList{}, &corev1.ServiceList{},
		&corev1.SecretList{}, &corev1.ConfigMapList{}, &corev1.ResourceQuotaList{}, &rbacv1.RoleBindingList{},
		&rbacv1.RoleList{}, &rbacv1.ClusterRoleBindingList{}, &corev1.ServiceAccountList{},
		&falconv1alpha1.InstallGuardOwnerList{},
	}
	var objs []client.Object
	for _, l := range lists {
		if err := c.List(context.Background(), l); err != nil {
			t.Fatal(err)
		}
		items, err := meta.ExtractList(l)
		if err != nil {
			t.Fatal(err)
		}
		for _, item := range items {
			obj := item.(client.Object)
			if metav1.IsControlledBy(obj, owner) {
				objs = append(objs, obj)
			}
		}
	}
	return objs
}

func TestCleanup_RemovesEverythingReconcileCreated(t *testing.T) {
	ctx := context.Background()
	r, owner, a := newCleanupTestController(t)
	trueVal := true
	a.cfg.ClusterGuardControllerConfig.AdmissionControlEnabled = &trueVal

	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	if len(controlledBy(t, r, owner)) == 0 {
		t.Fatal("expected Reconcile to create resources controlled by the FalconClusterGuard")
	}
	persisted := &falconv1alpha1.FalconClusterGuard{}
	if err := r.Get(ctx, types.NamespacedName{Name: owner.Name}, persisted); err != nil {
		t.Fatal(err)
	}
	if meta.FindStatusCondition(persisted.Status.Conditions, falconv1alpha1.ConditionClusterGuardControllerReady) == nil {
		t.Fatalf("expected %s condition to be persisted, got %v", falconv1alpha1.ConditionClusterGuardControllerReady, persisted.Status.Conditions)
	}

	// The second call verifies Cleanup is idempotent once everything is gone.
	for i := range 2 {
		if err := a.Cleanup(ctx); err != nil {
			t.Fatalf("call %d: Cleanup() error: %v", i+1, err)
		}
	}

	if left := controlledBy(t, r, owner); len(left) != 0 {
		t.Errorf("Cleanup left resources behind: %v", left)
	}
	if err := r.Get(ctx, types.NamespacedName{Name: owner.Name}, persisted); err != nil {
		t.Fatal(err)
	}
	if c := meta.FindStatusCondition(persisted.Status.Conditions, falconv1alpha1.ConditionClusterGuardControllerReady); c != nil {
		t.Errorf("expected %s condition to be removed, got %v", falconv1alpha1.ConditionClusterGuardControllerReady, c)
	}
}

// The clusterguard controller owner-refs the install guard VWC to the InstallGuardOwner, so Cleanup must remove
// it for the VWC to be garbage-collected.
func TestReconcile_ManagesInstallGuardOwner(t *testing.T) {
	ctx := context.Background()
	r, owner, a := newCleanupTestController(t)
	key := types.NamespacedName{Name: pkgcommon.ClusterGuardInstallGuardOwnerName}

	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	igo := &falconv1alpha1.InstallGuardOwner{}
	if err := r.Get(ctx, key, igo); err != nil {
		t.Fatalf("expected InstallGuardOwner %q: %v", key.Name, err)
	}
	if !metav1.IsControlledBy(igo, owner) {
		t.Errorf("expected InstallGuardOwner to be controlled by the FalconClusterGuard, got %v", igo.OwnerReferences)
	}

	if err := a.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup() error: %v", err)
	}
	if err := r.Get(ctx, key, &falconv1alpha1.InstallGuardOwner{}); !apierrors.IsNotFound(err) {
		t.Errorf("expected InstallGuardOwner to be deleted, got %v", err)
	}
}

func TestReconcile_ReportsDeploymentReadiness(t *testing.T) {
	ctx := context.Background()
	r, owner, a := newCleanupTestController(t)
	reconcileCondition := func() *metav1.Condition {
		t.Helper()
		if _, err := a.Reconcile(ctx); err != nil {
			t.Fatalf("Reconcile() error: %v", err)
		}
		persisted := &falconv1alpha1.FalconClusterGuard{}
		if err := r.Get(ctx, types.NamespacedName{Name: owner.Name}, persisted); err != nil {
			t.Fatal(err)
		}
		return meta.FindStatusCondition(persisted.Status.Conditions, falconv1alpha1.ConditionClusterGuardControllerReady)
	}

	if c := reconcileCondition(); c.Status != metav1.ConditionFalse || c.Reason != falconv1alpha1.ReasonProgressing {
		t.Errorf("before rollout: got %s/%s, want False/%s", c.Status, c.Reason, falconv1alpha1.ReasonProgressing)
	}

	dep := &appsv1.Deployment{}
	if err := r.Get(ctx, types.NamespacedName{Name: pkgcommon.ClusterGuardControllerDeploymentName, Namespace: cleanupTestNamespace}, dep); err != nil {
		t.Fatal(err)
	}
	replicas := int32(1)
	if dep.Spec.Replicas != nil {
		replicas = *dep.Spec.Replicas
	}
	dep.Status = appsv1.DeploymentStatus{ObservedGeneration: dep.Generation, Replicas: replicas, UpdatedReplicas: replicas, AvailableReplicas: replicas}
	if err := r.Status().Update(ctx, dep); err != nil {
		t.Fatal(err)
	}
	if c := reconcileCondition(); c.Status != metav1.ConditionTrue {
		t.Errorf("after rollout: got %s/%s %q, want True", c.Status, c.Reason, c.Message)
	}
}

// The ValidatingWebhookConfiguration exists only while admission control is enabled. The webhook Service is kept
// either way.
func TestReconcile_AdmissionControlTogglesWebhook(t *testing.T) {
	ctx := context.Background()
	r, _, a := newCleanupTestController(t)
	webhookKey := types.NamespacedName{Name: pkgcommon.ClusterGuardControllerValidatingWebhookName}
	serviceKey := types.NamespacedName{Name: pkgcommon.ClusterGuardControllerWebhookServiceName, Namespace: cleanupTestNamespace}
	reconcile := func(enabled bool) {
		t.Helper()
		a.cfg.ClusterGuardControllerConfig.AdmissionControlEnabled = &enabled
		if _, err := a.Reconcile(ctx); err != nil {
			t.Fatalf("Reconcile() error: %v", err)
		}
		if err := r.Get(ctx, serviceKey, &corev1.Service{}); err != nil {
			t.Errorf("admissionControlEnabled=%t: expected the webhook Service to exist: %v", enabled, err)
		}
	}

	reconcile(false)
	if err := r.Get(ctx, webhookKey, &arv1.ValidatingWebhookConfiguration{}); !apierrors.IsNotFound(err) {
		t.Errorf("disabled: expected no ValidatingWebhookConfiguration, got %v", err)
	}

	reconcile(true)
	if err := r.Get(ctx, webhookKey, &arv1.ValidatingWebhookConfiguration{}); err != nil {
		t.Errorf("enabled: expected the ValidatingWebhookConfiguration to exist: %v", err)
	}

	reconcile(false)
	if err := r.Get(ctx, webhookKey, &arv1.ValidatingWebhookConfiguration{}); !apierrors.IsNotFound(err) {
		t.Errorf("disabled again: expected the ValidatingWebhookConfiguration to be deleted, got %v", err)
	}
}

// Changing admissionControlTimeoutSeconds updates every entry of an existing ValidatingWebhookConfiguration and reports
// the update, so the controller pods are restarted.
func TestReconcileValidatingWebhook_UpdatesTimeoutSeconds(t *testing.T) {
	ctx := context.Background()
	r, _, a := newCleanupTestController(t)
	enabled := true
	a.cfg.ClusterGuardControllerConfig.AdmissionControlEnabled = &enabled
	if _, err := a.reconcileValidatingWebhook(ctx, nil); err != nil {
		t.Fatalf("reconcileValidatingWebhook() error: %v", err)
	}

	timeout := int32(25)
	a.cfg.ClusterGuardControllerConfig.AdmissionControlTimeoutSeconds = &timeout
	updated, err := a.reconcileValidatingWebhook(ctx, nil)
	if err != nil {
		t.Fatalf("reconcileValidatingWebhook() error: %v", err)
	}
	if !updated {
		t.Error("expected a timeoutSeconds change to report the webhook as updated")
	}
	webhook := &arv1.ValidatingWebhookConfiguration{}
	if err := r.Get(ctx, types.NamespacedName{Name: pkgcommon.ClusterGuardControllerValidatingWebhookName}, webhook); err != nil {
		t.Fatal(err)
	}
	for _, w := range webhook.Webhooks {
		if got := ptr.Deref(w.TimeoutSeconds, 0); got != timeout {
			t.Errorf("%s: expected timeoutSeconds %d, got %d", w.Name, timeout, got)
		}
	}

	if updated, err := a.reconcileValidatingWebhook(ctx, nil); err != nil || updated {
		t.Errorf("reconcileValidatingWebhook() = %t, %v; want no update once the timeout matches", updated, err)
	}
}

func TestCleanup_KeepsSharedResources(t *testing.T) {
	ctx := context.Background()
	// falcon-kac-meta is also written by a standalone FalconAdmission.
	standaloneMeta := &corev1.ConfigMap{ObjectMeta: metav1.ObjectMeta{
		Name: pkgcommon.FalconAdmissionClusterNameConfigMapName, Namespace: cleanupTestNamespace}}
	r, _, a := newCleanupTestController(t, standaloneMeta)

	if err := a.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup() error: %v", err)
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(standaloneMeta), &corev1.ConfigMap{}); err != nil {
		t.Errorf("expected ConfigMap not controlled by the FalconClusterGuard to be kept: %v", err)
	}
}

// The API mTLS secrets are created by the FalconClusterGuard controller rather than Reconcile, but are only
// used while the clusterguard controller is enabled, so its Cleanup removes them.
func TestCleanup_RemovesAPITLSSecrets(t *testing.T) {
	ctx := context.Background()
	r, owner, a := newCleanupTestController(t)
	var secrets []*corev1.Secret
	for _, name := range []string{
		pkgcommon.ClusterGuardControllerAPITLSSecretName,
		pkgcommon.ClusterGuardControllerAPICASecretName,
		pkgcommon.ClusterGuardNodeSensorTLSSecretName,
	} {
		s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cleanupTestNamespace}}
		if err := ctrl.SetControllerReference(owner, s, r.Scheme()); err != nil {
			t.Fatal(err)
		}
		if err := r.Create(ctx, s); err != nil {
			t.Fatal(err)
		}
		secrets = append(secrets, s)
	}

	if err := a.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup() error: %v", err)
	}
	for _, s := range secrets {
		if err := r.Get(ctx, client.ObjectKeyFromObject(s), &corev1.Secret{}); !apierrors.IsNotFound(err) {
			t.Errorf("expected secret %q to be deleted, got %v", s.Name, err)
		}
	}
}
