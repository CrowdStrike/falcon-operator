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

const userSecretName = "user-creds"

func withFalconSecret(n *NodeSensor, name string) {
	n.cfg.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: testNamespace, SecretName: name}
	n.cfg.FalconSecretVersion = "77"
	// The controller holds the token in memory only; it must not reach any object.
	n.cfg.Falcon.PToken = testProvisioningToken
}

func sensorEnvVar(c corev1.Container, name string) *corev1.EnvVar {
	for i := range c.Env {
		if c.Env[i].Name == name {
			return &c.Env[i]
		}
	}
	return nil
}

// Catches: the provisioning token being copied into an operator-owned Secret or the ConfigMap, or the sensor not
// reading it from the user's Secret.
func TestReconcile_FalconSecretSensorReadsUserSecretDirectly(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{})
	withFalconSecret(n, userSecretName)

	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	c := getSensorDaemonSet(t, r).Spec.Template.Spec.Containers[0]
	tok := sensorEnvVar(c, "FALCONCTL_OPT_PROVISIONING_TOKEN")
	if tok == nil || tok.ValueFrom == nil || tok.ValueFrom.SecretKeyRef == nil {
		t.Fatalf("env = %+v, want a secretKeyRef for the provisioning token", c.Env)
	}
	ref := tok.ValueFrom.SecretKeyRef
	if ref.Name != userSecretName || ref.Key != "falcon-provisioning-token" || ref.Optional == nil || !*ref.Optional {
		t.Errorf("secretKeyRef = %+v, want optional falcon-provisioning-token of %s", ref, userSecretName)
	}
	for _, e := range c.EnvFrom {
		if e.SecretRef != nil {
			t.Errorf("envFrom = %+v, want the ConfigMap only", c.EnvFrom)
		}
	}
	ownedName := pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardNodeSensorConfigMapName)
	if err := r.Get(ctx, types.NamespacedName{Name: ownedName, Namespace: testNamespace}, &corev1.Secret{}); err == nil {
		t.Errorf("operator-owned Secret %s exists", ownedName)
	}
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: pkgcommon.ClusterGuardNodeSensorConfigMapName, Namespace: testNamespace}, cm); err != nil {
		t.Fatal(err)
	}
	for k, v := range cm.Data {
		if strings.Contains(v, testProvisioningToken) {
			t.Errorf("ConfigMap key %s holds the token", k)
		}
	}
}

// Catches: the checksum not following the user's Secret, so a rotation does not roll the pods, or it changing without one.
func TestReconcile_FalconSecretRotationChangesChecksum(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{})
	withFalconSecret(n, userSecretName)
	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	before := getSensorDaemonSet(t, r).Spec.Template.Annotations["checksum/config"]

	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := getSensorDaemonSet(t, r).Spec.Template.Annotations["checksum/config"]; got != before {
		t.Errorf("checksum changed on a quiet reconcile: %q -> %q", before, got)
	}

	n.cfg.FalconSecretVersion = "78"
	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := getSensorDaemonSet(t, r).Spec.Template.Annotations["checksum/config"]; got == before {
		t.Errorf("checksum unchanged (%q) after the user Secret's version changed", got)
	}
}

// Catches: leaving the earlier operator-owned Secret and its envFrom behind.
func TestReconcile_FalconSecretUpgradeRemovesOwnedSecret(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{})
	n.cfg.Falcon.PToken = testProvisioningToken
	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	ownedName := pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardNodeSensorConfigMapName)
	if err := r.Get(ctx, types.NamespacedName{Name: ownedName, Namespace: testNamespace}, &corev1.Secret{}); err != nil {
		t.Fatalf("expected the inline path to create %s: %v", ownedName, err)
	}

	withFalconSecret(n, userSecretName)
	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}

	if err := r.Get(ctx, types.NamespacedName{Name: ownedName, Namespace: testNamespace}, &corev1.Secret{}); err == nil {
		t.Error("the CR's own Secret survived the move to the user's Secret")
	}
	c := getSensorDaemonSet(t, r).Spec.Template.Spec.Containers[0]
	if loadsSecret(c.EnvFrom, ownedName) {
		t.Errorf("envFrom = %+v still loads the owned Secret", c.EnvFrom)
	}
	if sensorEnvVar(c, "FALCONCTL_OPT_PROVISIONING_TOKEN") == nil {
		t.Error("the token env was not added to the existing DaemonSet")
	}
}

// Catches: the Autopilot secretRef pointing at the operator-owned Secret.
func TestReconcile_AutopilotLoadsUserSecretAndConfigMapOnly(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{GKE: falconv1alpha1.FalconClusterGuardAutoPilot{Enabled: boolPtr(true)}})
	withFalconSecret(n, "falcon-clusterguard-secret")

	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	c := getSensorDaemonSet(t, r).Spec.Template.Spec.Containers[0]
	if len(c.EnvFrom) != 2 {
		t.Fatalf("envFrom = %+v, want exactly the ConfigMap and the user's Secret", c.EnvFrom)
	}
	if c.EnvFrom[0].ConfigMapRef == nil || c.EnvFrom[0].ConfigMapRef.Name != "falcon-sensor-config" {
		t.Errorf("envFrom[0] = %+v, want configMapRef falcon-sensor-config", c.EnvFrom[0])
	}
	if c.EnvFrom[1].SecretRef == nil || c.EnvFrom[1].SecretRef.Name != "falcon-clusterguard-secret" || c.EnvFrom[1].SecretRef.Optional != nil {
		t.Errorf("envFrom[1] = %+v, want a required secretRef falcon-clusterguard-secret", c.EnvFrom[1])
	}
	if sensorEnvVar(c, "FALCONCTL_OPT_PROVISIONING_TOKEN") != nil {
		t.Error("Autopilot must not get per-key secretKeyRef env")
	}
}

func TestReconcile_AutopilotWithoutFalconSecretLoadsConfigMapOnly(t *testing.T) {
	ctx := context.Background()
	r, _, n := newTestNodeSensor(t, falconv1alpha1.FalconClusterGuardNodeSpec{GKE: falconv1alpha1.FalconClusterGuardAutoPilot{Enabled: boolPtr(true)}})

	if _, err := n.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	c := getSensorDaemonSet(t, r).Spec.Template.Spec.Containers[0]
	if len(c.EnvFrom) != 1 || c.EnvFrom[0].ConfigMapRef == nil {
		t.Errorf("envFrom = %+v, want the ConfigMap only: an operator-owned Secret is not allowlisted", c.EnvFrom)
	}
}
