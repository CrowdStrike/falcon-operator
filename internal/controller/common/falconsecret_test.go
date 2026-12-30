package common

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/go-logr/logr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func falconSecretTestClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	return fake.NewClientBuilder().WithScheme(scheme).WithObjects(objs...).Build()
}

func userSecret(ns string, data map[string][]byte) *corev1.Secret {
	return &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "falcon-secret", Namespace: ns}, Data: data}
}

// The operator copies the values into a Secret it manages, so the user's Secret may be in any namespace.
func TestCheckFalconSecret_AcceptsAnyNamespace(t *testing.T) {
	c := falconSecretTestClient(t, userSecret("falcon-secrets", map[string][]byte{"falcon-client-id": []byte("id")}))
	spec := userSpec
	spec.Namespace = "falcon-secrets"

	version, problem, err := CheckFalconSecret(context.Background(), c, c, spec, "falcon-client-id")

	require.NoError(t, err)
	assert.Nil(t, problem)
	assert.NotEmpty(t, version)
}

func TestAsFalconSecretProblem(t *testing.T) {
	problem := &FalconSecretProblem{Reason: falconv1alpha1.ReasonSecretConflict, Message: "taken"}
	assert.Same(t, problem, AsFalconSecretProblem(fmt.Errorf("syncing: %w", problem)), "a wrapped problem is found")
	assert.Nil(t, AsFalconSecretProblem(errors.New("other")))
	assert.Nil(t, AsFalconSecretProblem(nil))
}

var userSpec = falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-system", SecretName: "falcon-secret"}

func TestCheckFalconSecret_MissingSecret(t *testing.T) {
	c := falconSecretTestClient(t)

	_, problem, err := CheckFalconSecret(context.Background(), c, c, userSpec)

	require.NoError(t, err)
	require.NotNil(t, problem)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretNotFound, problem.Reason)
	assert.Contains(t, problem.Message, "falcon-system/falcon-secret")
}

func TestCheckFalconSecret_MissingRequiredKeyNamesKeyNotValue(t *testing.T) {
	c := falconSecretTestClient(t, userSecret("falcon-system", map[string][]byte{"falcon-client-id": []byte("super-value")}))

	_, problem, err := CheckFalconSecret(context.Background(), c, c, userSpec, "falcon-client-id", "falcon-client-secret")

	require.NoError(t, err)
	require.NotNil(t, problem)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretInvalid, problem.Reason)
	assert.Contains(t, problem.Message, "falcon-client-secret")
	assert.NotContains(t, problem.Message, "falcon-client-id", "only the missing key is named")
	assert.False(t, strings.Contains(problem.Message, "super-value"))
}

func TestCheckFalconSecret_BlankRequiredKeyIsMissing(t *testing.T) {
	c := falconSecretTestClient(t, userSecret("falcon-system", map[string][]byte{"falcon-client-id": []byte("  \n")}))

	_, problem, _ := CheckFalconSecret(context.Background(), c, c, userSpec, "falcon-client-id")

	require.NotNil(t, problem)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretInvalid, problem.Reason)
}

func TestCheckFalconSecret_ReturnsResourceVersionThatChangesOnRotation(t *testing.T) {
	secret := userSecret("falcon-system", map[string][]byte{"falcon-client-id": []byte("id")})
	c := falconSecretTestClient(t, secret)

	first, problem, err := CheckFalconSecret(context.Background(), c, c, userSpec, "falcon-client-id")
	require.NoError(t, err)
	require.Nil(t, problem)
	assert.NotEmpty(t, first)

	again, _, _ := CheckFalconSecret(context.Background(), c, c, userSpec, "falcon-client-id")
	assert.Equal(t, first, again, "an untouched Secret keeps its version")

	current := &corev1.Secret{}
	require.NoError(t, c.Get(context.Background(), client.ObjectKeyFromObject(secret), current))
	current.Data["falcon-client-id"] = []byte("rotated")
	require.NoError(t, c.Update(context.Background(), current))

	rotated, _, _ := CheckFalconSecret(context.Background(), c, c, userSpec, "falcon-client-id")
	assert.NotEqual(t, first, rotated)
}
func TestFalconSecretWarner_OneEventPerGenerationAndProblem(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	obj := &falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: "n", UID: "u1", Generation: 1}}
	problem := &FalconSecretProblem{Reason: falconv1alpha1.ReasonFalconSecretNotFound, Message: "falconSecret a/b was not found"}
	var w FalconSecretWarner

	w.Warn(rec, obj, problem)
	w.Warn(rec, obj, problem)
	assert.Len(t, rec.Events, 1, "a requeue must not repeat the event")

	obj.Generation = 2
	w.Warn(rec, obj, problem)
	assert.Len(t, rec.Events, 2, "an edit of the spec warns again")

	w.Warn(rec, obj, &FalconSecretProblem{Reason: falconv1alpha1.ReasonFalconSecretInvalid, Message: "other"})
	assert.Len(t, rec.Events, 3, "a different problem warns again")

	w.Warn(nil, obj, problem)
	w.Warn(rec, obj, nil)
	assert.Len(t, rec.Events, 3)
	ev := <-rec.Events
	assert.Contains(t, ev, "Warning")
	assert.Contains(t, ev, falconv1alpha1.ReasonFalconSecretNotFound)
}
func statusTestObject(t *testing.T) (client.Client, *falconv1alpha1.FalconNodeSensor, ctrl.Request) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, corev1.AddToScheme(scheme))
	require.NoError(t, falconv1alpha1.AddToScheme(scheme))
	obj := &falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: "n", Generation: 3}}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(obj).WithStatusSubresource(obj).Build()
	return c, obj, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(obj)}
}

func TestSetFalconSecretCondition_ReportsAndClears(t *testing.T) {
	ctx := context.Background()
	c, obj, req := statusTestObject(t)
	problem := &FalconSecretProblem{Reason: falconv1alpha1.ReasonFalconSecretNotFound, Message: "not found"}

	require.NoError(t, SetFalconSecretCondition(c, ctx, req, logr.Discard(), obj, &obj.Status.Conditions, 3, problem))

	got := &falconv1alpha1.FalconNodeSensor{}
	require.NoError(t, c.Get(ctx, req.NamespacedName, got))
	cond := meta.FindStatusCondition(got.Status.Conditions, falconv1alpha1.ConditionFailed)
	require.NotNil(t, cond)
	assert.Equal(t, metav1.ConditionFalse, cond.Status)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretNotFound, cond.Reason)
	assert.Equal(t, "not found", cond.Message)
	assert.EqualValues(t, 3, cond.ObservedGeneration)

	// Fixed: the condition goes away.
	require.NoError(t, SetFalconSecretCondition(c, ctx, req, logr.Discard(), got, &got.Status.Conditions, 3, nil, FalconSecretReasons...))
	require.NoError(t, c.Get(ctx, req.NamespacedName, got))
	assert.Nil(t, meta.FindStatusCondition(got.Status.Conditions, falconv1alpha1.ConditionFailed))
}

// Catches: clearing a Failed condition some other step set.
func TestSetFalconSecretCondition_KeepsUnrelatedFailure(t *testing.T) {
	ctx := context.Background()
	c, obj, req := statusTestObject(t)
	meta.SetStatusCondition(&obj.Status.Conditions, metav1.Condition{Type: falconv1alpha1.ConditionFailed, Status: metav1.ConditionFalse,
		Reason: falconv1alpha1.ReasonInstallFailed, Message: "DaemonSet failed"})
	require.NoError(t, c.Status().Update(ctx, obj))

	require.NoError(t, SetFalconSecretCondition(c, ctx, req, logr.Discard(), obj, &obj.Status.Conditions, 3, nil, FalconSecretReasons...))

	got := &falconv1alpha1.FalconNodeSensor{}
	require.NoError(t, c.Get(ctx, req.NamespacedName, got))
	cond := meta.FindStatusCondition(got.Status.Conditions, falconv1alpha1.ConditionFailed)
	require.NotNil(t, cond)
	assert.Equal(t, falconv1alpha1.ReasonInstallFailed, cond.Reason)
}

// Catches: a reconcile that reads the falconSecret clearing the SecretConflict that only writing the operator's own
// Secret resolves, so the condition would flip on every requeue.
func TestSetFalconSecretCondition_ClearsOnlyTheGivenReasons(t *testing.T) {
	ctx := context.Background()
	c, obj, req := statusTestObject(t)
	conflict := &FalconSecretProblem{Reason: falconv1alpha1.ReasonSecretConflict, Message: "taken"}
	require.NoError(t, SetFalconSecretCondition(c, ctx, req, logr.Discard(), obj, &obj.Status.Conditions, 3, conflict))

	got := &falconv1alpha1.FalconNodeSensor{}
	require.NoError(t, c.Get(ctx, req.NamespacedName, got))
	require.NoError(t, SetFalconSecretCondition(c, ctx, req, logr.Discard(), got, &got.Status.Conditions, 3, nil, FalconSecretReasons...))
	require.NoError(t, c.Get(ctx, req.NamespacedName, got))
	assert.True(t, HasFailedReason(got.Status.Conditions, falconv1alpha1.ReasonSecretConflict), "reading the falconSecret leaves the conflict")

	require.NoError(t, SetFalconSecretCondition(c, ctx, req, logr.Discard(), got, &got.Status.Conditions, 3, nil, SecretConflictReasons...))
	require.NoError(t, c.Get(ctx, req.NamespacedName, got))
	assert.False(t, HasFailedReason(got.Status.Conditions, falconv1alpha1.ReasonSecretConflict), "writing the Secret clears it")
}
