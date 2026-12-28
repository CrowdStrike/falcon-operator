package node_sensor

import (
	"context"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/types"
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
