package controllers

import (
	"context"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const userSecretName = "falcon-clusterguard-secret"

// userSecret returns a falconSecret Secret in the install namespace with the keys the FalconClusterGuard reads.
func userSecret(name string, data map[string]string) *corev1.Secret {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: name, Namespace: cmNamespace}, Data: map[string][]byte{}}
	for k, v := range data {
		s.Data[k] = []byte(v)
	}
	return s
}

func inInstallNamespace(name string) func(*falconv1alpha1.FalconClusterGuardSpec) {
	return func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon.CID = ptr.To(firstCID)
		s.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: cmNamespace, SecretName: name}
	}
}

func fcgFailedCondition(t *testing.T, c client.Client) *metav1.Condition {
	t.Helper()
	fcg := &falconv1alpha1.FalconClusterGuard{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: "test-fcg"}, fcg); err != nil {
		t.Fatal(err)
	}
	return meta.FindStatusCondition(fcg.Status.Conditions, falconv1alpha1.ConditionFailed)
}

func sensorDaemonSet(t *testing.T, c client.Client) (*appsv1.DaemonSet, bool) {
	t.Helper()
	ds := &appsv1.DaemonSet{}
	err := c.Get(context.Background(), types.NamespacedName{Name: common.ClusterGuardNodeSensorDaemonSetName, Namespace: cmNamespace}, ds)
	return ds, err == nil
}

// Catches: reading the Secret from another namespace, which the pods cannot do.
func TestReconcile_FalconSecretInAnotherNamespaceBlocksComponents(t *testing.T) {
	secret := fullFalconSecret()
	secret.Namespace = "falcon-secrets"
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon.CID = ptr.To(firstCID)
		s.FalconSecret = enabledFalconSecret(secret)
	}, secret)
	rec := events.NewFakeRecorder(10)
	r.Recorder = rec

	reconcileFCG(t, r, c)
	reconcileFCG(t, r, c)

	if _, ok := sensorDaemonSet(t, c); ok {
		t.Error("the node sensor was deployed although its Secret is in another namespace")
	}
	cond := fcgFailedCondition(t, c)
	if cond == nil || cond.Reason != falconv1alpha1.ReasonFalconSecretNamespace {
		t.Fatalf("Failed condition = %+v, want reason %s", cond, falconv1alpha1.ReasonFalconSecretNamespace)
	}
	if len(rec.Events) != 1 {
		t.Errorf("%d events, want one Warning per generation", len(rec.Events))
	}
}

func TestReconcile_MissingFalconSecretBlocksComponents(t *testing.T) {
	r, c := newNodeSensorOnlyReconciler(t, inInstallNamespace(userSecretName))

	reconcileFCG(t, r, c)

	if _, ok := sensorDaemonSet(t, c); ok {
		t.Error("the node sensor was deployed without its Secret")
	}
	if cond := fcgFailedCondition(t, c); cond == nil || cond.Reason != falconv1alpha1.ReasonFalconSecretNotFound {
		t.Errorf("Failed condition = %+v, want reason %s", cond, falconv1alpha1.ReasonFalconSecretNotFound)
	}
}

// Catches: copying the token into an operator-owned Secret, and the sensor not reading the user's Secret.
func TestReconcile_FalconSecretNodeSensorReadsUserSecret(t *testing.T) {
	secret := userSecret("falcon-secret", map[string]string{"falcon-provisioning-token": testToken})
	r, c := newNodeSensorOnlyReconciler(t, inInstallNamespace("falcon-secret"), secret)

	reconcileFCG(t, r, c)

	ds, ok := sensorDaemonSet(t, c)
	if !ok {
		t.Fatal("node sensor DaemonSet missing")
	}
	var found bool
	for _, e := range ds.Spec.Template.Spec.Containers[0].Env {
		if e.Name == "FALCONCTL_OPT_PROVISIONING_TOKEN" && e.ValueFrom != nil && e.ValueFrom.SecretKeyRef != nil &&
			e.ValueFrom.SecretKeyRef.Name == "falcon-secret" && e.ValueFrom.SecretKeyRef.Key == "falcon-provisioning-token" {
			found = true
		}
	}
	if !found {
		t.Errorf("env = %+v, want the token read from the user's Secret", ds.Spec.Template.Spec.Containers[0].Env)
	}
	owned := types.NamespacedName{Name: common.SensitiveSecretName(common.ClusterGuardNodeSensorConfigMapName), Namespace: cmNamespace}
	if err := c.Get(context.Background(), owned, &corev1.Secret{}); err == nil {
		t.Error("an operator-owned Secret was created")
	}
}

// Catches: the DaemonSet not rolling when only the user's Secret changes.
func TestReconcile_FalconSecretRotationRollsNodeSensor(t *testing.T) {
	secret := userSecret("falcon-secret", map[string]string{"falcon-provisioning-token": "tok-1"})
	r, c := newNodeSensorOnlyReconciler(t, inInstallNamespace("falcon-secret"), secret)
	reconcileFCG(t, r, c)
	ds, _ := sensorDaemonSet(t, c)
	before := ds.Spec.Template.Annotations["checksum/config"]

	reconcileFCG(t, r, c)
	ds, _ = sensorDaemonSet(t, c)
	if ds.Spec.Template.Annotations["checksum/config"] != before {
		t.Error("a quiet reconcile changed the checksum")
	}

	current := &corev1.Secret{}
	if err := c.Get(context.Background(), client.ObjectKeyFromObject(secret), current); err != nil {
		t.Fatal(err)
	}
	current.Data["falcon-provisioning-token"] = []byte("tok-2")
	if err := c.Update(context.Background(), current); err != nil {
		t.Fatal(err)
	}
	reconcileFCG(t, r, c)

	ds, _ = sensorDaemonSet(t, c)
	if ds.Spec.Template.Annotations["checksum/config"] == before {
		t.Error("rotating the user's Secret did not change the pod template")
	}
}

// The FalconClusterGuard that blocks on a bad Secret recovers once the Secret exists.
func TestReconcile_RecoversWhenFalconSecretAppears(t *testing.T) {
	r, c := newNodeSensorOnlyReconciler(t, inInstallNamespace("falcon-secret"))
	reconcileFCG(t, r, c)
	if _, ok := sensorDaemonSet(t, c); ok {
		t.Fatal("deployed without the Secret")
	}

	if err := c.Create(context.Background(), userSecret("falcon-secret", nil)); err != nil {
		t.Fatal(err)
	}
	reconcileFCG(t, r, c)

	if _, ok := sensorDaemonSet(t, c); !ok {
		t.Error("the node sensor was not deployed once the Secret existed")
	}
	if cond := fcgFailedCondition(t, c); cond != nil {
		t.Errorf("Failed condition = %+v, want it cleared", cond)
	}
}

// Catches: the Autopilot node sensor loading an operator-owned Secret or a name the allowlist does not list.
func TestReconcile_AutopilotRequiresAllowlistedSecretName(t *testing.T) {
	autopilot := func(name string) func(*falconv1alpha1.FalconClusterGuardSpec) {
		base := inInstallNamespace(name)
		return func(s *falconv1alpha1.FalconClusterGuardSpec) {
			base(s)
			s.NodeSensor.GKE.Enabled = ptr.To(true)
		}
	}

	r, c := newNodeSensorOnlyReconciler(t, autopilot("my-creds"), userSecret("my-creds", nil))
	reconcileFCG(t, r, c)
	if _, ok := sensorDaemonSet(t, c); ok {
		t.Error("deployed with a secret name the Autopilot allowlist rejects")
	}
	cond := fcgFailedCondition(t, c)
	if cond == nil || cond.Reason != falconv1alpha1.ReasonFalconSecretInvalid {
		t.Fatalf("Failed condition = %+v, want reason %s", cond, falconv1alpha1.ReasonFalconSecretInvalid)
	}
	for _, want := range []string{"falcon-clusterguard-secret", "falcon-node-sensor-secret"} {
		if !contains(cond.Message, want) {
			t.Errorf("message %q does not name the allowed value %s", cond.Message, want)
		}
	}

	for _, name := range []string{"falcon-clusterguard-secret", "falcon-node-sensor-secret"} {
		r, c = newNodeSensorOnlyReconciler(t, autopilot(name), userSecret(name, nil))
		reconcileFCG(t, r, c)
		ds, ok := sensorDaemonSet(t, c)
		if !ok {
			t.Errorf("%s: node sensor not deployed", name)
			continue
		}
		envFrom := ds.Spec.Template.Spec.Containers[0].EnvFrom
		if len(envFrom) != 2 || envFrom[0].ConfigMapRef == nil || envFrom[0].ConfigMapRef.Name != "falcon-sensor-config" ||
			envFrom[1].SecretRef == nil || envFrom[1].SecretRef.Name != name {
			t.Errorf("%s: envFrom = %+v, want [configMapRef falcon-sensor-config, secretRef %s]", name, envFrom, name)
		}
	}
}

func contains(s, sub string) bool {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return true
		}
	}
	return false
}
