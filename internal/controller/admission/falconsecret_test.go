package controllers

import (
	"context"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/tools/events"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	fsAdmissionNS   = "falcon-kac"
	fsAdmissionName = "falcon-kac"
)

func newAdmissionFalconSecretTest(t *testing.T, fs falconv1alpha1.FalconSecret, objs ...client.Object) (*FalconAdmissionReconciler, *events.FakeRecorder, *falconv1alpha1.FalconAdmission) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, falconv1alpha1.AddToScheme(scheme))
	fa := &falconv1alpha1.FalconAdmission{
		ObjectMeta: metav1.ObjectMeta{Name: fsAdmissionName, UID: "uid-kac", Generation: 1},
		Spec:       falconv1alpha1.FalconAdmissionSpec{InstallNamespace: fsAdmissionNS, FalconSecret: fs},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(append(objs, fa)...).WithStatusSubresource(fa).Build()
	rec := events.NewFakeRecorder(10)
	return &FalconAdmissionReconciler{Client: c, Reader: c, Scheme: scheme, Recorder: rec}, rec, fa
}

func admissionCondition(t *testing.T, r *FalconAdmissionReconciler) *metav1.Condition {
	t.Helper()
	got := &falconv1alpha1.FalconAdmission{}
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: fsAdmissionName}, got))
	return meta.FindStatusCondition(got.Status.Conditions, falconv1alpha1.ConditionFailed)
}

func admissionReq() ctrl.Request {
	return ctrl.Request{NamespacedName: types.NamespacedName{Name: fsAdmissionName}}
}

func TestPrepareFalconSecret_NamespaceMismatchReportsAndBlocks(t *testing.T) {
	fs := falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-secrets", SecretName: "creds"}
	r, rec, fa := newAdmissionFalconSecretTest(t, fs, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "creds", Namespace: "falcon-secrets"}})

	for range 3 {
		version, ok, err := r.prepareFalconSecret(context.Background(), admissionReq(), fa)
		require.NoError(t, err)
		assert.False(t, ok, "the reconcile must stop")
		assert.Empty(t, version)
	}

	cond := admissionCondition(t, r)
	require.NotNil(t, cond)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretNamespace, cond.Reason)
	assert.Contains(t, cond.Message, "falcon-secrets")
	assert.Contains(t, cond.Message, fsAdmissionNS)
	assert.Len(t, rec.Events, 1, "one Warning per generation")
}

func TestPrepareFalconSecret_MissingSecret(t *testing.T) {
	fs := falconv1alpha1.FalconSecret{Enabled: true, Namespace: fsAdmissionNS, SecretName: "creds"}
	r, _, fa := newAdmissionFalconSecretTest(t, fs)

	_, ok, err := r.prepareFalconSecret(context.Background(), admissionReq(), fa)

	require.NoError(t, err)
	assert.False(t, ok)
	cond := admissionCondition(t, r)
	require.NotNil(t, cond)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretNotFound, cond.Reason)
}

// Catches: a stale Failed condition surviving once the Secret exists, and the owned Secret surviving the move to the
// user's Secret.
func TestPrepareFalconSecret_UsableSecretClearsConditionAndRemovesOwnedSecret(t *testing.T) {
	fs := falconv1alpha1.FalconSecret{Enabled: true, Namespace: fsAdmissionNS, SecretName: "creds"}
	user := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "creds", Namespace: fsAdmissionNS}, Data: map[string][]byte{"falcon-cid": []byte("x")}}
	r, _, fa := newAdmissionFalconSecretTest(t, fs)
	_, ok, err := r.prepareFalconSecret(context.Background(), admissionReq(), fa)
	require.NoError(t, err)
	require.False(t, ok)
	require.NotNil(t, admissionCondition(t, r))

	require.NoError(t, r.Create(context.Background(), user))
	owned := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: fsAdmissionName + "-config-secret", Namespace: fsAdmissionNS,
		OwnerReferences: []metav1.OwnerReference{*metav1.NewControllerRef(fa, falconv1alpha1.GroupVersion.WithKind("FalconAdmission"))}}}
	require.NoError(t, r.Create(context.Background(), owned))
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: fsAdmissionName}, fa))

	version, ok, err := r.prepareFalconSecret(context.Background(), admissionReq(), fa)

	require.NoError(t, err)
	assert.True(t, ok)
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(user), user))
	assert.Equal(t, user.ResourceVersion, version, "the user Secret's resourceVersion rolls the pods")
	assert.Nil(t, admissionCondition(t, r))
	err = r.Get(context.Background(), client.ObjectKeyFromObject(owned), &corev1.Secret{})
	assert.Error(t, err, "the CR's own Secret is deleted")
}

func TestPrepareFalconSecret_DisabledDoesNothing(t *testing.T) {
	r, rec, fa := newAdmissionFalconSecretTest(t, falconv1alpha1.FalconSecret{})

	version, ok, err := r.prepareFalconSecret(context.Background(), admissionReq(), fa)

	require.NoError(t, err)
	assert.True(t, ok)
	assert.Empty(t, version)
	assert.Empty(t, rec.Events)
}
