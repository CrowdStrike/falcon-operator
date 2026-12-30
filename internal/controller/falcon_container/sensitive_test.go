package falcon

import (
	"context"
	"errors"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/common/sensorversion"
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
	testInstallNamespace = "falcon-system"
	testProvisionToken   = "0123abcd"
	provisionTokenKey    = "FALCONCTL_OPT_PROVISIONING_TOKEN"
	injectorSecretName   = injectorConfigMapName + "-secret"
)

// newInjectorTest returns a reconciler backed by a fake client and a FalconContainer that reconciles without network
// access, since spec.image is set.
func newInjectorTest(t *testing.T) (*FalconContainerReconciler, *falconv1alpha1.FalconContainer) {
	t.Helper()
	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, falconv1alpha1.AddToScheme(scheme))

	cid := "1234567890ABCDEF1234567890ABCDEF-12"
	image := "example.com/falcon-sensor:1.2.3"
	port := int32(4433)
	fc := &falconv1alpha1.FalconContainer{
		ObjectMeta: metav1.ObjectMeta{Name: "test-falconcontainer", UID: "uid-test-falconcontainer"},
		Spec: falconv1alpha1.FalconContainerSpec{
			InstallNamespace: testInstallNamespace,
			Falcon:           falconv1alpha1.FalconSensor{CID: &cid, PToken: testProvisionToken},
			Image:            &image,
			Injector:         falconv1alpha1.FalconContainerInjectorSpec{ListenPort: &port},
		},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(fc).WithStatusSubresource(fc).Build()
	tracker, cancel := sensorversion.NewTestTracker()
	t.Cleanup(cancel)
	return &FalconContainerReconciler{Client: c, Reader: c, Scheme: scheme, tracker: tracker}, fc
}

// reconcileInjector runs a full reconcile pass. The pass ends by looking for a Ready injector pod, which a fake cluster
// never has, so it requeues rather than failing.
func reconcileInjector(t *testing.T, r *FalconContainerReconciler, fc *falconv1alpha1.FalconContainer) {
	t.Helper()
	_, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: fc.Name}})
	require.NoError(t, err)
}

func getInjectorConfigMap(t *testing.T, r *FalconContainerReconciler) *corev1.ConfigMap {
	t.Helper()
	cm := &corev1.ConfigMap{}
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: injectorConfigMapName, Namespace: testInstallNamespace}, cm))
	return cm
}

func getInjectorSecret(t *testing.T, r *FalconContainerReconciler) *corev1.Secret {
	t.Helper()
	secret := &corev1.Secret{}
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: injectorSecretName, Namespace: testInstallNamespace}, secret))
	return secret
}

func getInjectorDeployment(t *testing.T, r *FalconContainerReconciler) *appsv1.Deployment {
	t.Helper()
	dep := &appsv1.Deployment{}
	require.NoError(t, r.Get(context.Background(), types.NamespacedName{Name: injectorName, Namespace: testInstallNamespace}, dep))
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

func setProvisioningToken(t *testing.T, r *FalconContainerReconciler, fc *falconv1alpha1.FalconContainer, token string) {
	t.Helper()
	current := &falconv1alpha1.FalconContainer{}
	require.NoError(t, r.Get(context.Background(), client.ObjectKeyFromObject(fc), current))
	current.Spec.Falcon.PToken = token
	require.NoError(t, r.Client.Update(context.Background(), current))
}

// A provisioning token in the ConfigMap is readable by anyone who can read ConfigMaps in the namespace.
func TestReconcile_ProvisioningTokenInSecretNotConfigMap(t *testing.T) {
	r, fc := newInjectorTest(t)

	reconcileInjector(t, r, fc)

	cm := getInjectorConfigMap(t, r)
	assert.NotContains(t, cm.Data, provisionTokenKey, "ConfigMap must not carry the provisioning token")
	assert.Equal(t, "1234567890ABCDEF1234567890ABCDEF-12", cm.Data["FALCONCTL_OPT_CID"], "only the sensitive keys should move")

	secret := getInjectorSecret(t, r)
	assert.Equal(t, testProvisionToken, string(secret.Data[provisionTokenKey]))
	require.Len(t, secret.OwnerReferences, 1)
	assert.Equal(t, "FalconContainer", secret.OwnerReferences[0].Kind)
	assert.Equal(t, fc.Name, secret.OwnerReferences[0].Name)
	assert.True(t, *secret.OwnerReferences[0].Controller, "the CR must control the Secret so it is garbage collected with it")
}

// The split must run after the user's additional variables are merged in, which are uppercased into the same data.
func TestReconcile_AdditionalEnvProvisioningTokenInSecretNotConfigMap(t *testing.T) {
	r, fc := newInjectorTest(t)
	fc.Spec.Falcon.PToken = ""
	fc.Spec.Injector.AdditionalEnvironmentVariables = &map[string]string{"falconctl_opt_provisioning_token": "from-additional-env"}
	require.NoError(t, r.Client.Update(context.Background(), fc))

	reconcileInjector(t, r, fc)

	assert.NotContains(t, getInjectorConfigMap(t, r).Data, provisionTokenKey)
	assert.Equal(t, "from-additional-env", string(getInjectorSecret(t, r).Data[provisionTokenKey]))
}

// The workload requires the Secret, so it must exist even when there is nothing sensitive to store.
func TestReconcile_SecretCreatedWithoutProvisioningToken(t *testing.T) {
	r, fc := newInjectorTest(t)
	fc.Spec.Falcon.PToken = ""
	require.NoError(t, r.Client.Update(context.Background(), fc))

	reconcileInjector(t, r, fc)

	assert.Empty(t, getInjectorSecret(t, r).Data)
}

func TestReconcile_InjectorLoadsSensitiveSecret(t *testing.T) {
	r, fc := newInjectorTest(t)

	reconcileInjector(t, r, fc)

	envFrom := getInjectorDeployment(t, r).Spec.Template.Spec.Containers[0].EnvFrom
	assert.True(t, loadsSecret(envFrom, injectorSecretName), "envFrom = %+v, want a secretRef to %s", envFrom, injectorSecretName)
	require.NotNil(t, envFrom[0].ConfigMapRef, "the ConfigMap must still be loaded")
	assert.Equal(t, injectorConfigMapName, envFrom[0].ConfigMapRef.Name)
}

// Deployments created by an earlier operator version load only the ConfigMap, and are not recreated on upgrade.
func TestReconcile_ExistingDeploymentGainsSecretRef(t *testing.T) {
	r, fc := newInjectorTest(t)
	reconcileInjector(t, r, fc)

	old := getInjectorDeployment(t, r)
	old.Spec.Template.Spec.Containers[0].EnvFrom = old.Spec.Template.Spec.Containers[0].EnvFrom[:1]
	delete(old.Spec.Template.Annotations, k8sutils.SensitiveVersionAnnotation)
	require.NoError(t, r.Client.Update(context.Background(), old))

	reconcileInjector(t, r, fc)

	upgraded := getInjectorDeployment(t, r)
	envFrom := upgraded.Spec.Template.Spec.Containers[0].EnvFrom
	assert.True(t, loadsSecret(envFrom, injectorSecretName), "envFrom = %+v, want a secretRef to %s", envFrom, injectorSecretName)
	assert.NotEmpty(t, upgraded.Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation])
}

// Pods read their environment once at start, so a token rotation that leaves the ConfigMap alone must still change the
// pod template, or the running injector keeps the old token.
func TestReconcile_TokenChangeRollsPods(t *testing.T) {
	r, fc := newInjectorTest(t)
	reconcileInjector(t, r, fc)
	before := getInjectorDeployment(t, r)
	cmBefore := getInjectorConfigMap(t, r)

	const rotated = "4567cdef"
	setProvisioningToken(t, r, fc, rotated)
	reconcileInjector(t, r, fc)
	after := getInjectorDeployment(t, r)

	assert.Equal(t, cmBefore.Data, getInjectorConfigMap(t, r).Data, "the ConfigMap must be unaffected by the token")
	assert.Equal(t, rotated, string(getInjectorSecret(t, r).Data[provisionTokenKey]))
	assert.NotEmpty(t, after.Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation])
	assert.NotEqual(t, before.Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation], after.Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation],
		"the pod template must change when only the token changes")

	// A quiet reconcile must not keep rolling the pods.
	reconcileInjector(t, r, fc)
	assert.Equal(t, after.Spec.Template.Annotations, getInjectorDeployment(t, r).Spec.Template.Annotations)
}

// The pod template is readable by anyone who can read Deployments.
func TestReconcile_NoAnnotationHoldsToken(t *testing.T) {
	r, fc := newInjectorTest(t)
	reconcileInjector(t, r, fc)
	const rotated = "4567cdef"
	setProvisioningToken(t, r, fc, rotated)
	reconcileInjector(t, r, fc)

	dep := getInjectorDeployment(t, r)
	for _, annotations := range []map[string]string{dep.Annotations, dep.Spec.Template.Annotations} {
		for k, v := range annotations {
			for _, token := range []string{testProvisionToken, rotated} {
				assert.False(t, strings.Contains(v, token), "annotation %s contains a provisioning token", k)
			}
		}
	}
}

// TestReconcile_KeepsTokenInConfigMapWhenSecretWriteFails covers an upgrade from an operator that kept the token in the
// ConfigMap. Until the Secret is written, injector pods started from the old template only find the token in the
// ConfigMap, so a failed Secret write must leave it there.
func TestReconcile_KeepsTokenInConfigMapWhenSecretWriteFails(t *testing.T) {
	r, fc := newInjectorTest(t)
	reconcileInjector(t, r, fc)

	// Rewind to what an older operator left behind: the token in the ConfigMap and no Secret.
	ctx := context.Background()
	cm := getInjectorConfigMap(t, r)
	cm.Data[provisionTokenKey] = testProvisionToken
	require.NoError(t, r.Client.Update(ctx, cm))
	require.NoError(t, r.Client.Delete(ctx, getInjectorSecret(t, r)))

	errSecretWrite := errors.New("secret write refused")
	r.Client = interceptor.NewClient(r.Client.(client.WithWatch), interceptor.Funcs{
		Create: func(ctx context.Context, c client.WithWatch, obj client.Object, opts ...client.CreateOption) error {
			if _, ok := obj.(*corev1.Secret); ok && obj.GetName() == injectorSecretName {
				return errSecretWrite
			}
			return c.Create(ctx, obj, opts...)
		},
	})
	_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: types.NamespacedName{Name: fc.Name}})
	require.Error(t, err, "the reconcile must fail while the Secret cannot be written")

	assert.Equal(t, testProvisionToken, getInjectorConfigMap(t, r).Data[provisionTokenKey],
		"the ConfigMap lost the token before the Secret holding it was written")
}

// Catches: a missing falconSecret only failing the reconcile, without telling the user on the resource.
func TestReconcile_MissingFalconSecretSetsCondition(t *testing.T) {
	r, fc := newInjectorTest(t)
	ctx := context.Background()
	current := &falconv1alpha1.FalconContainer{}
	require.NoError(t, r.Client.Get(ctx, client.ObjectKeyFromObject(fc), current))
	current.Spec.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-secrets", SecretName: "missing"}
	require.NoError(t, r.Client.Update(ctx, current))

	_, err := r.Reconcile(ctx, ctrl.Request{NamespacedName: client.ObjectKeyFromObject(fc)})
	require.NoError(t, err, "a missing Secret is the user's to fix, so it is reported rather than retried")

	require.NoError(t, r.Client.Get(ctx, client.ObjectKeyFromObject(fc), current))
	cond := meta.FindStatusCondition(current.Status.Conditions, falconv1alpha1.ConditionFailed)
	require.NotNil(t, cond)
	assert.Equal(t, falconv1alpha1.ReasonFalconSecretNotFound, cond.Reason)
	assert.Contains(t, cond.Message, "falcon-secrets/missing")
}
