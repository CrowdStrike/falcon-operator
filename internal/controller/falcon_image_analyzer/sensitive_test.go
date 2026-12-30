package falcon

import (
	"context"
	"errors"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const (
	testAnalyzerName      = "test-falconimageanalyzer"
	testAnalyzerNamespace = "falcon-iar"
	testClientID          = "0123456789abcdef0123456789abcdef"
	testClientSecret      = "s3cr3t-client-secret-value"
	analyzerConfigMapName = testAnalyzerName + "-config"
	analyzerSecretName    = analyzerConfigMapName + "-secret"
	sensitiveVersionKey   = "falcon.sensitive.version"
)

// newAnalyzerTest returns a reconciler backed by a fake client and a FalconImageAnalyzer that reconciles without
// network access, since spec.image and the CID are set.
func newAnalyzerTest(t *testing.T) (*FalconImageAnalyzerReconciler, *falconv1alpha1.FalconImageAnalyzer) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, falconv1alpha1.AddToScheme(scheme))

	cid := "1234567890ABCDEF1234567890ABCDEF-12"
	fia := &falconv1alpha1.FalconImageAnalyzer{
		ObjectMeta: metav1.ObjectMeta{Name: testAnalyzerName, UID: "uid-test-falconimageanalyzer"},
		Spec: falconv1alpha1.FalconImageAnalyzerSpec{
			InstallNamespace: testAnalyzerNamespace,
			Image:            "example.com/falcon-imageanalyzer:1.2.3",
			FalconAPI: &falconv1alpha1.FalconAPI{
				CID:          &cid,
				CloudRegion:  "us-1",
				ClientId:     testClientID,
				ClientSecret: testClientSecret,
			},
		},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(fia).WithStatusSubresource(fia).Build()
	return &FalconImageAnalyzerReconciler{Client: c, Reader: c, Scheme: scheme}, fia
}

func reconcileAnalyzer(t *testing.T, r *FalconImageAnalyzerReconciler, fia *falconv1alpha1.FalconImageAnalyzer) {
	t.Helper()
	_, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: fia.Name}})
	require.NoError(t, err)
}

func getAnalyzerConfigMap(t *testing.T, r *FalconImageAnalyzerReconciler) *corev1.ConfigMap {
	t.Helper()
	cm := &corev1.ConfigMap{}
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: analyzerConfigMapName, Namespace: testAnalyzerNamespace}, cm))
	return cm
}

func getAnalyzerSecret(t *testing.T, r *FalconImageAnalyzerReconciler) *corev1.Secret {
	t.Helper()
	secret := &corev1.Secret{}
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: analyzerSecretName, Namespace: testAnalyzerNamespace}, secret))
	return secret
}

func getAnalyzerDeployment(t *testing.T, r *FalconImageAnalyzerReconciler) *appsv1.Deployment {
	t.Helper()
	dep := &appsv1.Deployment{}
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: testAnalyzerName, Namespace: testAnalyzerNamespace}, dep))
	return dep
}

func loadsSecret(envFrom []corev1.EnvFromSource, name string) bool {
	for _, e := range envFrom {
		if e.SecretRef != nil && e.SecretRef.Name == name {
			return true
		}
	}
	return false
}

func setClientSecret(t *testing.T, r *FalconImageAnalyzerReconciler, fia *falconv1alpha1.FalconImageAnalyzer, secret string) {
	t.Helper()
	current := &falconv1alpha1.FalconImageAnalyzer{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(fia), current))
	current.Spec.FalconAPI.ClientSecret = secret
	require.NoError(t, r.Update(context.Background(), current))
}

// Credentials in the ConfigMap are readable by anyone who can read ConfigMaps in the namespace.
func TestReconcile_ClientCredentialsInSecretNotConfigMap(t *testing.T) {
	r, fia := newAnalyzerTest(t)

	reconcileAnalyzer(t, r, fia)

	cm := getAnalyzerConfigMap(t, r)
	assert.NotContains(t, cm.Data, "AGENT_CLIENT_ID", "ConfigMap must not carry the client ID")
	assert.NotContains(t, cm.Data, "AGENT_CLIENT_SECRET", "ConfigMap must not carry the client secret")
	assert.Equal(t, "us-1", cm.Data["AGENT_REGION"], "only the credentials should move")

	secret := getAnalyzerSecret(t, r)
	assert.Equal(t, testClientID, string(secret.Data["AGENT_CLIENT_ID"]))
	assert.Equal(t, testClientSecret, string(secret.Data["AGENT_CLIENT_SECRET"]))
	require.Len(t, secret.OwnerReferences, 1)
	assert.Equal(t, "FalconImageAnalyzer", secret.OwnerReferences[0].Kind)
	assert.Equal(t, fia.Name, secret.OwnerReferences[0].Name)
	assert.True(t, *secret.OwnerReferences[0].Controller, "the CR must control the Secret so it is garbage collected with it")
}

// The workload requires the Secret, so it must exist even when there is nothing sensitive to store.
func TestReconcile_SecretCreatedWithoutClientCredentials(t *testing.T) {
	r, fia := newAnalyzerTest(t)
	fia.Spec.FalconAPI.ClientId = ""
	fia.Spec.FalconAPI.ClientSecret = ""
	require.NoError(t, r.Client.Update(context.Background(), fia))

	reconcileAnalyzer(t, r, fia)

	assert.Empty(t, getAnalyzerSecret(t, r).Data)
}

func TestReconcile_AnalyzerLoadsSensitiveSecret(t *testing.T) {
	r, fia := newAnalyzerTest(t)

	reconcileAnalyzer(t, r, fia)

	envFrom := getAnalyzerDeployment(t, r).Spec.Template.Spec.Containers[0].EnvFrom
	assert.True(t, loadsSecret(envFrom, analyzerSecretName), "envFrom = %+v, want a secretRef to %s", envFrom, analyzerSecretName)
	require.NotNil(t, envFrom[0].ConfigMapRef, "the ConfigMap must still be loaded")
	assert.Equal(t, analyzerConfigMapName, envFrom[0].ConfigMapRef.Name)
}

// Deployments created by an earlier operator version load only the ConfigMap, and are not recreated on upgrade.
func TestReconcile_ExistingDeploymentGainsSecretRef(t *testing.T) {
	r, fia := newAnalyzerTest(t)
	reconcileAnalyzer(t, r, fia)

	old := getAnalyzerDeployment(t, r)
	old.Spec.Template.Spec.Containers[0].EnvFrom = old.Spec.Template.Spec.Containers[0].EnvFrom[:1]
	delete(old.Spec.Template.Annotations, sensitiveVersionKey)
	require.NoError(t, r.Client.Update(context.Background(), old))

	reconcileAnalyzer(t, r, fia)

	upgraded := getAnalyzerDeployment(t, r)
	envFrom := upgraded.Spec.Template.Spec.Containers[0].EnvFrom
	assert.True(t, loadsSecret(envFrom, analyzerSecretName), "envFrom = %+v, want a secretRef to %s", envFrom, analyzerSecretName)
	assert.NotEmpty(t, upgraded.Spec.Template.Annotations[sensitiveVersionKey])
}

// Pods read their environment once at start, so a credential rotation that leaves the ConfigMap alone must still change
// the pod template, or the running pods keep the old credentials.
func TestReconcile_ClientSecretChangeRollsPods(t *testing.T) {
	r, fia := newAnalyzerTest(t)
	reconcileAnalyzer(t, r, fia)
	before := getAnalyzerDeployment(t, r)
	cmBefore := getAnalyzerConfigMap(t, r)

	const rotated = "rotated-client-secret"
	setClientSecret(t, r, fia, rotated)
	reconcileAnalyzer(t, r, fia)
	after := getAnalyzerDeployment(t, r)

	assert.Equal(t, cmBefore.Data, getAnalyzerConfigMap(t, r).Data, "the ConfigMap must be unaffected by the credentials")
	assert.Equal(t, rotated, string(getAnalyzerSecret(t, r).Data["AGENT_CLIENT_SECRET"]))
	assert.NotEmpty(t, after.Spec.Template.Annotations[sensitiveVersionKey])
	assert.NotEqual(t, before.Spec.Template.Annotations[sensitiveVersionKey], after.Spec.Template.Annotations[sensitiveVersionKey],
		"the pod template must change when only the credentials change")

	// A quiet reconcile must not keep rolling the pods.
	reconcileAnalyzer(t, r, fia)
	assert.Equal(t, after.Spec.Template.Annotations, getAnalyzerDeployment(t, r).Spec.Template.Annotations)
}

// The pod template is readable by anyone who can read Deployments.
func TestReconcile_NoAnnotationHoldsCredentials(t *testing.T) {
	r, fia := newAnalyzerTest(t)
	reconcileAnalyzer(t, r, fia)
	const rotated = "rotated-client-secret"
	setClientSecret(t, r, fia, rotated)
	reconcileAnalyzer(t, r, fia)

	dep := getAnalyzerDeployment(t, r)
	for _, annotations := range []map[string]string{dep.Annotations, dep.Spec.Template.Annotations} {
		for k, v := range annotations {
			for _, sensitive := range []string{testClientID, testClientSecret, rotated} {
				assert.False(t, strings.Contains(v, sensitive), "annotation %s contains a credential", k)
			}
		}
	}
}

// TestReconcile_KeepsCredentialsInConfigMapWhenSecretWriteFails covers an upgrade from an operator that kept the client
// credentials in the ConfigMap. Until the Secret is written, pods started from the old template only find them in the
// ConfigMap, so a failed Secret write must leave them there.
func TestReconcile_KeepsCredentialsInConfigMapWhenSecretWriteFails(t *testing.T) {
	r, fia := newAnalyzerTest(t)
	reconcileAnalyzer(t, r, fia)

	// Rewind to what an older operator left behind: the client secret in the ConfigMap and no Secret.
	ctx := context.Background()
	cm := getAnalyzerConfigMap(t, r)
	cm.Data["AGENT_CLIENT_SECRET"] = testClientSecret
	require.NoError(t, r.Update(ctx, cm))
	require.NoError(t, r.Delete(ctx, getAnalyzerSecret(t, r)))

	r.Client = interceptor.NewClient(r.Client.(client.WithWatch), interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, ok := obj.(*corev1.Secret); ok && obj.GetName() == analyzerSecretName {
				return errors.New("secret write refused")
			}
			return c.Create(ctx, obj, opts...)
		},
	})
	_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: fia.Name}})
	require.Error(t, err, "the reconcile must fail while the Secret cannot be written")

	assert.Equal(t, testClientSecret, getAnalyzerConfigMap(t, r).Data["AGENT_CLIENT_SECRET"],
		"the ConfigMap lost the client secret before the Secret holding it was written")
}

const analyzerUserSecret = "user-creds"

// useAnalyzerFalconSecret moves the analyzer from inline credentials to a falconSecret in namespace. CloudRegion and
// CID stay set so the reconcile needs no network access.
func useAnalyzerFalconSecret(t *testing.T, r *FalconImageAnalyzerReconciler, fia *falconv1alpha1.FalconImageAnalyzer, namespace string, secret *corev1.Secret) {
	t.Helper()
	ctx := context.Background()
	if secret != nil {
		require.NoError(t, r.Client.Create(ctx, secret))
	}
	current := &falconv1alpha1.FalconImageAnalyzer{}
	require.NoError(t, r.Get(ctx, client.ObjectKeyFromObject(fia), current))
	current.Spec.FalconAPI.ClientId, current.Spec.FalconAPI.ClientSecret = "", ""
	current.Spec.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: namespace, SecretName: analyzerUserSecret}
	require.NoError(t, r.Client.Update(ctx, current))
}

func analyzerUserSecretObj(data map[string]string) *corev1.Secret {
	s := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: analyzerUserSecret, Namespace: testAnalyzerNamespace},
		Data: map[string][]byte{"falcon-cid": []byte("1234567890ABCDEF1234567890ABCDEF-12")}}
	for k, v := range data {
		s.Data[k] = []byte(v)
	}
	return s
}

func analyzerEnv(c corev1.Container, name string) *corev1.EnvVar {
	for i := range c.Env {
		if c.Env[i].Name == name {
			return &c.Env[i]
		}
	}
	return nil
}

// Catches: copying the user's client credentials into the ConfigMap or an operator-owned Secret, a pod reading them
// from anywhere but the user's Secret, or marking the required credentials optional.
func TestReconcile_FalconSecretPodReadsUserSecretDirectly(t *testing.T) {
	r, fia := newAnalyzerTest(t)
	useAnalyzerFalconSecret(t, r, fia, testAnalyzerNamespace, analyzerUserSecretObj(map[string]string{
		"falcon-client-id": "user-id", "falcon-client-secret": "user-secret"}))

	reconcileAnalyzer(t, r, fia)

	c := getAnalyzerDeployment(t, r).Spec.Template.Spec.Containers[0]
	for env, key := range map[string]string{"AGENT_CLIENT_ID": "falcon-client-id", "AGENT_CLIENT_SECRET": "falcon-client-secret"} {
		e := analyzerEnv(c, env)
		require.NotNil(t, e, "env %s missing: %+v", env, c.Env)
		assert.Equal(t, analyzerUserSecret, e.ValueFrom.SecretKeyRef.Name)
		assert.Equal(t, key, e.ValueFrom.SecretKeyRef.Key)
		assert.False(t, *e.ValueFrom.SecretKeyRef.Optional, "the credentials are required")
	}
	assert.False(t, loadsSecret(c.EnvFrom, analyzerSecretName))
	cm := getAnalyzerConfigMap(t, r)
	assert.NotContains(t, cm.Data, "AGENT_CLIENT_ID")
	assert.NotContains(t, cm.Data, "AGENT_CLIENT_SECRET")
	err := r.Get(context.Background(), types.NamespacedName{Name: analyzerSecretName, Namespace: testAnalyzerNamespace}, &corev1.Secret{})
	assert.Error(t, err, "no operator-owned Secret")
}

func TestReconcile_FalconSecretRotationRollsPods(t *testing.T) {
	r, fia := newAnalyzerTest(t)
	secret := analyzerUserSecretObj(map[string]string{"falcon-client-id": "user-id", "falcon-client-secret": "user-secret"})
	useAnalyzerFalconSecret(t, r, fia, testAnalyzerNamespace, secret)
	reconcileAnalyzer(t, r, fia)
	first := getAnalyzerDeployment(t, r).Spec.Template.Annotations[sensitiveVersionKey]
	require.NotEmpty(t, first)

	reconcileAnalyzer(t, r, fia)
	assert.Equal(t, first, getAnalyzerDeployment(t, r).Spec.Template.Annotations[sensitiveVersionKey])

	current := &corev1.Secret{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(secret), current))
	current.Data["falcon-client-secret"] = []byte("rotated")
	require.NoError(t, r.Client.Update(context.Background(), current))
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(secret), current))

	reconcileAnalyzer(t, r, fia)
	assert.Equal(t, current.ResourceVersion, getAnalyzerDeployment(t, r).Spec.Template.Annotations[sensitiveVersionKey])
}

func TestReconcile_FalconSecretMissingKeyBlocksDeploymentNamingTheKey(t *testing.T) {
	r, fia := newAnalyzerTest(t)
	useAnalyzerFalconSecret(t, r, fia, testAnalyzerNamespace, analyzerUserSecretObj(map[string]string{"falcon-client-id": "user-id"}))

	reconcileAnalyzer(t, r, fia)

	err := r.Get(context.Background(), types.NamespacedName{Name: testAnalyzerName, Namespace: testAnalyzerNamespace}, &appsv1.Deployment{})
	assert.Error(t, err)
	current := &falconv1alpha1.FalconImageAnalyzer{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(fia), current))
	cond := meta.FindStatusCondition(current.Status.Conditions, falconv1alpha1.ConditionFailed)
	require.NotNil(t, cond)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretInvalid, cond.Reason)
	assert.Contains(t, cond.Message, "falcon-client-secret")
	assert.NotContains(t, cond.Message, "user-id")
}

func TestReconcile_FalconSecretInAnotherNamespaceBlocksDeployment(t *testing.T) {
	r, fia := newAnalyzerTest(t)
	useAnalyzerFalconSecret(t, r, fia, "falcon-secrets", nil)

	reconcileAnalyzer(t, r, fia)

	err := r.Get(context.Background(), types.NamespacedName{Name: testAnalyzerName, Namespace: testAnalyzerNamespace}, &appsv1.Deployment{})
	assert.Error(t, err)
	current := &falconv1alpha1.FalconImageAnalyzer{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(fia), current))
	cond := meta.FindStatusCondition(current.Status.Conditions, falconv1alpha1.ConditionFailed)
	require.NotNil(t, cond)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretNamespace, cond.Reason)
}

func TestReconcile_FalconSecretUpgradeRemovesOwnedSecretAndEnvFrom(t *testing.T) {
	r, fia := newAnalyzerTest(t)
	reconcileAnalyzer(t, r, fia)
	require.NotNil(t, getAnalyzerSecret(t, r))

	useAnalyzerFalconSecret(t, r, fia, testAnalyzerNamespace, analyzerUserSecretObj(map[string]string{
		"falcon-client-id": "user-id", "falcon-client-secret": "user-secret"}))
	reconcileAnalyzer(t, r, fia)

	err := r.Get(context.Background(), types.NamespacedName{Name: analyzerSecretName, Namespace: testAnalyzerNamespace}, &corev1.Secret{})
	assert.Error(t, err, "the CR's own Secret is deleted")
	c := getAnalyzerDeployment(t, r).Spec.Template.Spec.Containers[0]
	assert.False(t, loadsSecret(c.EnvFrom, analyzerSecretName))
	assert.NotNil(t, analyzerEnv(c, "AGENT_CLIENT_ID"))
}
