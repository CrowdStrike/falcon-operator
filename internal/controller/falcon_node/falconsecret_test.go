package falcon

import (
	"context"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/common/sensorversion"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	fsNS         = "falcon-system"
	fsSensorName = "test-sensor"
	fsSecretName = "falcon-credentials"
	fsCID        = "1234567890ABCDEF1234567890ABCDEF-12"
)

func newFalconSecretTest(t *testing.T, mutate func(*falconv1alpha1.FalconNodeSensor), objs ...client.Object) (*FalconNodeSensorReconciler, *events.FakeRecorder) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, falconv1alpha1.AddToScheme(scheme))
	cid := fsCID
	sensor := &falconv1alpha1.FalconNodeSensor{
		ObjectMeta: metav1.ObjectMeta{Name: fsSensorName, UID: "uid-sensor", Generation: 1},
		Spec: falconv1alpha1.FalconNodeSensorSpec{
			InstallNamespace: fsNS,
			Falcon:           falconv1alpha1.FalconUnified{FalconSensor: falconv1alpha1.FalconSensor{CID: &cid}},
			Node:             falconv1alpha1.FalconNodeSensorConfig{Image: "example.com/falcon-sensor:1.2.3"},
			FalconSecret:     falconv1alpha1.FalconSecret{Enabled: true, Namespace: fsNS, SecretName: fsSecretName},
		},
	}
	// Defaulting the API server would do.
	sensor.Spec.Node.GKE.Enabled = ptr.To(false)
	sensor.Spec.Node.Tolerations = &[]corev1.Toleration{}
	sensor.Spec.Node.NodeCleanup = ptr.To(true)
	// An existing PriorityClass name skips creating one, which the fake client cannot treat as cluster scoped.
	sensor.Spec.Node.PriorityClass.Name = "existing-priority-class"
	if mutate != nil {
		mutate(sensor)
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(append(objs, sensor)...).WithStatusSubresource(sensor).Build()
	tracker, cancel := sensorversion.NewTestTracker()
	t.Cleanup(cancel)
	rec := events.NewFakeRecorder(20)
	return &FalconNodeSensorReconciler{Client: c, Reader: c, Scheme: scheme, tracker: tracker, Recorder: rec}, rec
}

func userSecretObj(ns string, data map[string]string) *corev1.Secret {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: fsSecretName, Namespace: ns}, Data: map[string][]byte{"falcon-cid": []byte(fsCID)}}
	for k, v := range data {
		s.Data[k] = []byte(v)
	}
	return s
}

func reconcileFS(t *testing.T, r *FalconNodeSensorReconciler, times int) {
	t.Helper()
	for range times {
		_, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: fsSensorName}})
		require.NoError(t, err)
	}
}

func fsDaemonSet(t *testing.T, r *FalconNodeSensorReconciler) (*appsv1.DaemonSet, bool) {
	t.Helper()
	ds := &appsv1.DaemonSet{}
	err := r.Get(context.Background(), types.NamespacedName{Name: fsSensorName, Namespace: fsNS}, ds)
	if err != nil {
		return nil, false
	}
	return ds, true
}

func fsSensorCondition(t *testing.T, r *FalconNodeSensorReconciler, condType string) *metav1.Condition {
	t.Helper()
	s := &falconv1alpha1.FalconNodeSensor{}
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: fsSensorName}, s))
	return meta.FindStatusCondition(s.Status.Conditions, condType)
}

func ownedSecretExists(t *testing.T, r *FalconNodeSensorReconciler, name string) bool {
	t.Helper()
	err := r.Get(context.Background(), types.NamespacedName{Name: name, Namespace: fsNS}, &corev1.Secret{})
	return err == nil
}

func envByName(c corev1.Container, name string) *corev1.EnvVar {
	for i := range c.Env {
		if c.Env[i].Name == name {
			return &c.Env[i]
		}
	}
	return nil
}

// Catches: the provisioning token being copied into the ConfigMap or an operator-owned Secret, and the DaemonSet
// reading anything but the user's Secret.
func TestFalconSecret_PodReadsUserSecretAndNothingIsCopied(t *testing.T) {
	r, _ := newFalconSecretTest(t, nil, userSecretObj(fsNS, map[string]string{
		"falcon-client-id": "id", "falcon-client-secret": "sec", "falcon-provisioning-token": "tok-value-123"}))

	reconcileFS(t, r, 5)

	ds, ok := fsDaemonSet(t, r)
	require.True(t, ok, "the DaemonSet must be created")
	c := ds.Spec.Template.Spec.Containers[0]
	tok := envByName(c, "FALCONCTL_OPT_PROVISIONING_TOKEN")
	require.NotNil(t, tok)
	assert.Equal(t, fsSecretName, tok.ValueFrom.SecretKeyRef.Name)
	assert.Equal(t, "falcon-provisioning-token", tok.ValueFrom.SecretKeyRef.Key)
	assert.True(t, *tok.ValueFrom.SecretKeyRef.Optional)
	for _, e := range c.EnvFrom {
		assert.Nil(t, e.SecretRef, "no secretRef: %+v", c.EnvFrom)
	}
	assert.False(t, ownedSecretExists(t, r, fsSensorName+"-config-secret"), "no operator-owned Secret")
	cm := &corev1.ConfigMap{}
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: fsSensorName + "-config", Namespace: fsNS}, cm))
	assert.NotContains(t, cm.Data, "FALCONCTL_OPT_PROVISIONING_TOKEN")
	for k, v := range cm.Data {
		assert.NotContains(t, v, "tok-value-123", k)
	}
	for k, v := range ds.Spec.Template.Annotations {
		assert.NotContains(t, v, "tok-value-123", k)
	}
}

// Catches: the annotation not following the user's Secret, so a rotation does not roll the pods; and an annotation that
// changes without a rotation, which would roll them forever.
func TestFalconSecret_RotationChangesAnnotationAndNothingElseDoes(t *testing.T) {
	secret := userSecretObj(fsNS, map[string]string{"falcon-client-id": "id", "falcon-client-secret": "sec", "falcon-provisioning-token": "tok1"})
	r, _ := newFalconSecretTest(t, nil, secret)
	reconcileFS(t, r, 5)
	ds, _ := fsDaemonSet(t, r)
	first := ds.Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation]
	require.NotEmpty(t, first)

	reconcileFS(t, r, 2)
	ds, _ = fsDaemonSet(t, r)
	assert.Equal(t, first, ds.Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation], "an untouched Secret must not roll the pods")

	current := &corev1.Secret{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(secret), current))
	current.Data["falcon-provisioning-token"] = []byte("tok2")
	require.NoError(t, r.Update(context.Background(), current))
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(secret), current))

	reconcileFS(t, r, 1)
	ds, _ = fsDaemonSet(t, r)
	assert.Equal(t, current.ResourceVersion, ds.Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation], "the annotation is the user Secret's resourceVersion")
	assert.NotEqual(t, first, current.ResourceVersion)
}

func TestFalconSecret_NamespaceMismatchBlocksWorkload(t *testing.T) {
	r, rec := newFalconSecretTest(t, func(s *falconv1alpha1.FalconNodeSensor) { s.Spec.FalconSecret.Namespace = "falcon-secrets" },
		userSecretObj("falcon-secrets", map[string]string{"falcon-client-id": "id"}))

	reconcileFS(t, r, 5)
	reconcileFS(t, r, 2)

	_, ok := fsDaemonSet(t, r)
	assert.False(t, ok, "no DaemonSet while the Secret is in another namespace")
	cond := fsSensorCondition(t, r, falconv1alpha1.ConditionFailed)
	require.NotNil(t, cond)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretNamespace, cond.Reason)
	assert.Contains(t, cond.Message, "falcon-secrets")
	assert.Contains(t, cond.Message, fsNS)
	assert.Len(t, rec.Events, 1, "one Warning per generation, not per reconcile")
	assert.Contains(t, <-rec.Events, falconv1alpha1.ReasonFalconSecretNamespace)
}

func TestFalconSecret_MissingSecretBlocksWorkloadAndRecovers(t *testing.T) {
	r, _ := newFalconSecretTest(t, nil)
	reconcileFS(t, r, 5)

	_, ok := fsDaemonSet(t, r)
	assert.False(t, ok)
	cond := fsSensorCondition(t, r, falconv1alpha1.ConditionFailed)
	require.NotNil(t, cond)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretNotFound, cond.Reason)
	assert.Contains(t, cond.Message, fsNS+"/"+fsSecretName)

	require.NoError(t, r.Create(context.Background(), userSecretObj(fsNS, map[string]string{"falcon-client-id": "id", "falcon-client-secret": "s"})))
	reconcileFS(t, r, 5)

	_, ok = fsDaemonSet(t, r)
	assert.True(t, ok, "the Secret appearing lets the install continue")
	assert.Nil(t, fsSensorCondition(t, r, falconv1alpha1.ConditionFailed), "the problem condition is cleared")
}

// Catches: leaving the operator-owned Secret (and its envFrom) behind when moving to the user's Secret.
func TestFalconSecret_UpgradeRemovesOperatorOwnedSecretAndEnvFrom(t *testing.T) {
	r, _ := newFalconSecretTest(t, nil, userSecretObj(fsNS, map[string]string{"falcon-client-id": "id", "falcon-client-secret": "s", "falcon-provisioning-token": "t"}))
	reconcileFS(t, r, 5)

	sensor := &falconv1alpha1.FalconNodeSensor{}
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: fsSensorName}, sensor))
	owned := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: fsSensorName + "-config-secret", Namespace: fsNS,
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(sensor, falconv1alpha1.GroupVersion.WithKind("FalconNodeSensor"))}},
		Data: map[string][]byte{"FALCONCTL_OPT_PROVISIONING_TOKEN": []byte("old")}}
	require.NoError(t, r.Create(context.Background(), owned))
	ds, _ := fsDaemonSet(t, r)
	ds.Spec.Template.Spec.Containers[0].EnvFrom = append(ds.Spec.Template.Spec.Containers[0].EnvFrom, common.SensitiveEnvFrom(fsSensorName+"-config"))
	ds.Spec.Template.Spec.Containers[0].Env = nil
	require.NoError(t, r.Update(context.Background(), ds))

	reconcileFS(t, r, 2)

	assert.False(t, ownedSecretExists(t, r, owned.Name), "the CR's own Secret is deleted")
	ds, _ = fsDaemonSet(t, r)
	c := ds.Spec.Template.Spec.Containers[0]
	for _, e := range c.EnvFrom {
		assert.Nil(t, e.SecretRef, "old secretRef dropped: %+v", c.EnvFrom)
	}
	assert.NotNil(t, envByName(c, "FALCONCTL_OPT_PROVISIONING_TOKEN"), "env restored")
}

// Catches: deleting a Secret of the same name that the user owns.
func TestFalconSecret_KeepsSecretTheCRDoesNotControl(t *testing.T) {
	foreign := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: fsSensorName + "-config-secret", Namespace: fsNS}, Data: map[string][]byte{"x": []byte("y")}}
	r, _ := newFalconSecretTest(t, nil, foreign, userSecretObj(fsNS, map[string]string{"falcon-client-id": "id"}))

	reconcileFS(t, r, 5)

	assert.True(t, ownedSecretExists(t, r, foreign.Name))
}

// Inline values keep the operator-owned Secret path.
func TestInline_KeepsOperatorOwnedSecret(t *testing.T) {
	r, _ := newFalconSecretTest(t, func(s *falconv1alpha1.FalconNodeSensor) {
		s.Spec.FalconSecret = falconv1alpha1.FalconSecret{}
		s.Spec.Falcon.PToken = "inline-token"
	})
	reconcileFS(t, r, 5)

	assert.True(t, ownedSecretExists(t, r, fsSensorName+"-config-secret"))
	ds, ok := fsDaemonSet(t, r)
	require.True(t, ok)
	assert.Equal(t, fsSensorName+"-config-secret", ds.Spec.Template.Spec.Containers[0].EnvFrom[1].SecretRef.Name)
	assert.Nil(t, envByName(ds.Spec.Template.Spec.Containers[0], "FALCONCTL_OPT_PROVISIONING_TOKEN"))
}

// Catches: the Autopilot DaemonSet loading anything other than the user's Secret.
func TestAutopilot_EnvFromIsConfigMapAndUserSecret(t *testing.T) {
	r, _ := newFalconSecretTest(t, func(s *falconv1alpha1.FalconNodeSensor) {
		s.Spec.Node.GKE.Enabled = ptr.To(true)
		s.Spec.FalconSecret.SecretName = "falcon-node-sensor-secret"
	}, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "falcon-node-sensor-secret", Namespace: fsNS},
		Data: map[string][]byte{"falcon-cid": []byte(fsCID), "FALCONCTL_OPT_PROVISIONING_TOKEN": []byte("t"), "falcon-client-id": []byte("id"), "falcon-client-secret": []byte("s")}})

	reconcileFS(t, r, 5)

	ds, ok := fsDaemonSet(t, r)
	require.True(t, ok)
	c := ds.Spec.Template.Spec.Containers[0]
	require.Len(t, c.EnvFrom, 2)
	assert.Equal(t, "falcon-node-sensor-config", c.EnvFrom[0].ConfigMapRef.Name)
	assert.Equal(t, "falcon-node-sensor-secret", c.EnvFrom[1].SecretRef.Name)
	assert.False(t, ownedSecretExists(t, r, "falcon-node-sensor-config-secret"))
}

func TestAutopilot_WrongSecretNameBlocksWorkload(t *testing.T) {
	r, rec := newFalconSecretTest(t, func(s *falconv1alpha1.FalconNodeSensor) { s.Spec.Node.GKE.Enabled = ptr.To(true) },
		userSecretObj(fsNS, map[string]string{"falcon-client-id": "id"}))

	reconcileFS(t, r, 5)

	_, ok := fsDaemonSet(t, r)
	assert.False(t, ok)
	cond := fsSensorCondition(t, r, falconv1alpha1.ConditionFailed)
	require.NotNil(t, cond)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretInvalid, cond.Reason)
	assert.Contains(t, cond.Message, "falcon-node-sensor-secret")
	assert.Len(t, rec.Events, 1)
}

func TestAutopilot_InlineProvisioningTokenNeedsFalconSecret(t *testing.T) {
	r, _ := newFalconSecretTest(t, func(s *falconv1alpha1.FalconNodeSensor) {
		s.Spec.Node.GKE.Enabled = ptr.To(true)
		s.Spec.FalconSecret = falconv1alpha1.FalconSecret{}
		s.Spec.Falcon.PToken = "inline"
	})

	reconcileFS(t, r, 5)

	_, ok := fsDaemonSet(t, r)
	assert.False(t, ok, "an operator-owned Secret is not allowlisted, so the token has nowhere to go")
	cond := fsSensorCondition(t, r, falconv1alpha1.ConditionFailed)
	require.NotNil(t, cond)
	assert.Contains(t, cond.Message, "falcon-node-sensor-secret")
	assert.NotContains(t, cond.Message, "inline")
}
