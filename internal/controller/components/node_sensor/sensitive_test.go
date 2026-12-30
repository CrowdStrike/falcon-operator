package node_sensor

import (
	"context"
	"errors"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const testProvisioningToken = "0123abcd"

func TestReconcile_ProvisioningTokenInSecretNotConfigMap(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{})
	n.cfg.Falcon.PToken = testProvisioningToken

	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: pkgcommon.ClusterGuardNodeSensorConfigMapName, Namespace: testNamespace}, cm); err != nil {
		t.Fatalf("Get ConfigMap: %v", err)
	}
	if v, ok := cm.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"]; ok {
		t.Errorf("ConfigMap contains FALCONCTL_OPT_PROVISIONING_TOKEN=%q, want it only in the Secret", v)
	}

	secretName := pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardNodeSensorConfigMapName)
	secret := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{Name: secretName, Namespace: testNamespace}, secret); err != nil {
		t.Fatalf("Get Secret %s: %v", secretName, err)
	}
	if got := string(secret.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"]); got != testProvisioningToken {
		t.Errorf("Secret FALCONCTL_OPT_PROVISIONING_TOKEN = %q, want %q", got, testProvisioningToken)
	}

	ds := &appsv1.DaemonSet{}
	if err := r.Get(ctx, types.NamespacedName{Name: pkgcommon.ClusterGuardNodeSensorDaemonSetName, Namespace: testNamespace}, ds); err != nil {
		t.Fatalf("Get DaemonSet: %v", err)
	}
	if !loadsSecret(ds.Spec.Template.Spec.Containers[0].EnvFrom, secretName) {
		t.Errorf("sensor container envFrom = %+v, want a secretRef to %s", ds.Spec.Template.Spec.Containers[0].EnvFrom, secretName)
	}
	for k, v := range ds.Spec.Template.Annotations {
		if strings.Contains(v, testProvisioningToken) {
			t.Errorf("pod template annotation %s contains the provisioning token", k)
		}
	}
}

// TestReconcile_SecretChangeRollsPods checks that a provisioning token change, which leaves the ConfigMap unchanged,
// still changes the pod template so the DaemonSet rolls out the new token.
func TestReconcile_SecretChangeRollsPods(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{})
	n.cfg.Falcon.PToken = testProvisioningToken
	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	before := getSensorDaemonSet(t, r)

	n.cfg.Falcon.PToken = "4567cdef"
	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	after := getSensorDaemonSet(t, r)

	if before.Spec.Template.Annotations["checksum/config"] == after.Spec.Template.Annotations["checksum/config"] {
		t.Errorf("checksum/config unchanged (%q) after the provisioning token changed, so the pods would keep the old token",
			after.Spec.Template.Annotations["checksum/config"])
	}
}

func getSensorDaemonSet(t *testing.T, r *fakeReconciler) *appsv1.DaemonSet {
	t.Helper()
	ds := &appsv1.DaemonSet{}
	if err := r.Get(context.Background(), types.NamespacedName{Name: pkgcommon.ClusterGuardNodeSensorDaemonSetName, Namespace: testNamespace}, ds); err != nil {
		t.Fatalf("Get DaemonSet: %v", err)
	}
	return ds
}

func loadsSecret(envFrom []corev1.EnvFromSource, name string) bool {
	for _, e := range envFrom {
		if e.SecretRef != nil && e.SecretRef.Name == name {
			return true
		}
	}
	return false
}

// TestReconcile_KeepsProvisioningTokenInConfigMapWhenSecretWriteFails covers an upgrade from an operator that kept the
// provisioning token in the ConfigMap. Until the Secret is written, pods started from the old template only find it in
// the ConfigMap, so a failed Secret write must leave it there.
func TestReconcile_KeepsProvisioningTokenInConfigMapWhenSecretWriteFails(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{})
	n.cfg.Falcon.PToken = testProvisioningToken
	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	// Rewind to what an older operator left behind: the provisioning token in the ConfigMap and no Secret.
	cmKey := types.NamespacedName{Name: pkgcommon.ClusterGuardNodeSensorConfigMapName, Namespace: testNamespace}
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, cmKey, cm); err != nil {
		t.Fatal(err)
	}
	cm.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"] = testProvisioningToken
	if err := r.Update(ctx, cm); err != nil {
		t.Fatal(err)
	}
	secretName := pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardNodeSensorConfigMapName)
	if err := r.Delete(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: secretName, Namespace: testNamespace}}); err != nil {
		t.Fatal(err)
	}

	r.Client = interceptor.NewClient(r.Client.(client.WithWatch), interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, ok := obj.(*corev1.Secret); ok && obj.GetName() == secretName {
				return errors.New("secret write refused")
			}
			return c.Create(ctx, obj, opts...)
		},
	})
	if _, err := n.Reconcile(ctx); err == nil {
		t.Fatal("Reconcile() succeeded, want an error while the Secret cannot be written")
	}

	if err := r.Get(ctx, cmKey, cm); err != nil {
		t.Fatal(err)
	}
	if got := cm.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"]; got != testProvisioningToken {
		t.Errorf("ConfigMap FALCONCTL_OPT_PROVISIONING_TOKEN = %q, want it kept until the Secret holding it is written", got)
	}
}

// Catches: the Autopilot sensor container loading a Secret the WorkloadAllowlist does not list, such as one named
// after the ConfigMap, or the token not reaching the Secret it does list.
func TestReconcile_AutopilotWritesAndLoadsTheAllowlistedSecret(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{GKE: falconv1alpha1.FalconClusterGuardAutoPilot{Enabled: boolPtr(true)}})
	n.cfg.Falcon.PToken = testProvisioningToken

	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	secret := &corev1.Secret{}
	if err := r.Get(ctx, types.NamespacedName{Name: "falcon-clusterguard-secret", Namespace: testNamespace}, secret); err != nil {
		t.Fatalf("Get Secret falcon-clusterguard-secret: %v", err)
	}
	if got := string(secret.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"]); got != testProvisioningToken {
		t.Errorf("Secret FALCONCTL_OPT_PROVISIONING_TOKEN = %q, want %q", got, testProvisioningToken)
	}
	derived := pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardNodeSensorConfigMapName)
	if err := r.Get(ctx, types.NamespacedName{Name: derived, Namespace: testNamespace}, &corev1.Secret{}); err == nil {
		t.Errorf("Secret %s exists on Autopilot, which the WorkloadAllowlist does not list", derived)
	}

	envFrom := getSensorDaemonSet(t, r).Spec.Template.Spec.Containers[0].EnvFrom
	if len(envFrom) != 2 || envFrom[0].ConfigMapRef == nil || envFrom[0].ConfigMapRef.Name != pkgcommon.ClusterGuardNodeSensorConfigMapName ||
		!loadsSecret(envFrom, "falcon-clusterguard-secret") {
		t.Errorf("sensor container envFrom = %+v, want the ConfigMap and falcon-clusterguard-secret", envFrom)
	}
}

// Catches: disabling the node sensor after it ran on Autopilot leaving its Secret, which holds the provisioning token.
func TestCleanup_DeletesTheAutopilotSecret(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{
		GKE:            falconv1alpha1.FalconClusterGuardAutoPilot{Enabled: boolPtr(true)},
		DisableCleanup: boolPtr(true),
	})
	n.cfg.Falcon.PToken = testProvisioningToken
	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	if _, err := n.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup() error: %v", err)
	}
	if err := r.Get(ctx, types.NamespacedName{Name: "falcon-clusterguard-secret", Namespace: testNamespace}, &corev1.Secret{}); !apierrors.IsNotFound(err) {
		t.Errorf("Secret falcon-clusterguard-secret after Cleanup: err = %v, want not found", err)
	}
}

// Catches: Cleanup deleting a Secret of the Autopilot name that the user created, which it does not control.
func TestCleanup_KeepsAUserSecretOfTheAutopilotName(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{DisableCleanup: boolPtr(true)})
	user := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "falcon-clusterguard-secret", Namespace: testNamespace}}
	if err := r.Create(ctx, user); err != nil {
		t.Fatal(err)
	}

	if _, err := n.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup() error: %v", err)
	}
	if err := r.Get(ctx, client.ObjectKeyFromObject(user), &corev1.Secret{}); err != nil {
		t.Errorf("the user's Secret falcon-clusterguard-secret was removed: %v", err)
	}
}
