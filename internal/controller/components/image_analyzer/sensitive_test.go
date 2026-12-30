package image_analyzer

import (
	"context"
	"errors"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/internal/controller/components"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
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
	testClientID     = "0123456789abcdef0123456789abcdef"
	testClientSecret = "s3cr3t-client-secret-value"
	configVersionKey = "falcon.config.version"
)

var sensitiveSecretKey = types.NamespacedName{
	Name:      pkgcommon.SensitiveSecretName(pkgcommon.FCGImageAnalyzerConfigMapName),
	Namespace: testNamespace,
}

func newReconcilingIA(t *testing.T) (*fakeReconciler, *falconv1alpha1.FalconClusterGuard, *ImageAnalyzer) {
	t.Helper()
	owner := ownerCR()
	owner.UID = "uid-test-fcg"
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)
	r := &fakeReconciler{Client: fake.NewClientBuilder().WithScheme(scheme).
		WithObjects(owner).WithStatusSubresource(owner).Build()}
	ia := New(r, Config{
		BaseConfig: components.BaseConfig{
			InstallNamespace: testNamespace,
			Image:            "quay.io/crowdstrike/falcon-clusterguard:latest",
			Cid:              "abc123-xx",
			Owner:            owner,
			Status:           &owner.Status,
			Request:          ctrl.Request{NamespacedName: types.NamespacedName{Name: owner.Name}},
		},
		FalconAPI: &falconv1alpha1.FalconAPI{ClientId: testClientID, ClientSecret: testClientSecret, CloudRegion: "us-1"},
	})
	return r, owner, ia
}

func loadsSecret(envFrom []corev1.EnvFromSource, name string) bool {
	for _, e := range envFrom {
		if e.SecretRef != nil && e.SecretRef.Name == name {
			return true
		}
	}
	return false
}

func TestBuildConfigMap_OmitsClientCredentials(t *testing.T) {
	_, _, ia := newReconcilingIA(t)

	cm, err := ia.buildConfigMap()
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"AGENT_CLIENT_ID", "AGENT_CLIENT_SECRET"} {
		if v, ok := cm.Data[k]; ok {
			t.Errorf("ConfigMap contains %s=%q, want it only in the Secret", k, v)
		}
	}
	if cm.Data["AGENT_REGION"] == "" {
		t.Error("AGENT_REGION missing from the ConfigMap, only the credentials should move")
	}
}

func TestSensitiveData_ReturnsClientCredentials(t *testing.T) {
	_, _, ia := newReconcilingIA(t)

	got := ia.sensitiveData()
	if string(got["AGENT_CLIENT_ID"]) != testClientID || string(got["AGENT_CLIENT_SECRET"]) != testClientSecret {
		t.Errorf("sensitiveData() = %v, want AGENT_CLIENT_ID and AGENT_CLIENT_SECRET", got)
	}
	if len(got) != 2 {
		t.Errorf("sensitiveData() has %d keys, want 2: %v", len(got), got)
	}
}

func TestReconcile_ClientSecretInSecretNotConfigMap(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)

	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: pkgcommon.FCGImageAnalyzerConfigMapName, Namespace: testNamespace}, cm); err != nil {
		t.Fatalf("Get ConfigMap: %v", err)
	}
	for k, v := range cm.Data {
		if strings.Contains(v, testClientSecret) || strings.Contains(v, testClientID) {
			t.Errorf("ConfigMap key %s holds a credential", k)
		}
	}

	secret := &corev1.Secret{}
	if err := r.Get(ctx, sensitiveSecretKey, secret); err != nil {
		t.Fatalf("Get Secret %s: %v", sensitiveSecretKey.Name, err)
	}
	if got := string(secret.Data["AGENT_CLIENT_SECRET"]); got != testClientSecret {
		t.Errorf("Secret AGENT_CLIENT_SECRET = %q, want %q", got, testClientSecret)
	}
	if got := string(secret.Data["AGENT_CLIENT_ID"]); got != testClientID {
		t.Errorf("Secret AGENT_CLIENT_ID = %q, want %q", got, testClientID)
	}
}

func TestReconcile_CreatesSecretWithoutCredentials(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)
	ia.cfg.FalconAPI = nil

	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	// The Deployment always loads the Secret, so it must exist even without credentials.
	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); err != nil {
		t.Errorf("expected Secret %s to exist: %v", sensitiveSecretKey.Name, err)
	}
}

func TestReconcile_ContainerLoadsSecretAndNoAnnotationLeaks(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)

	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	dep := getDeployment(t, r)
	envFrom := dep.Spec.Template.Spec.Containers[0].EnvFrom
	if !loadsSecret(envFrom, sensitiveSecretKey.Name) {
		t.Errorf("container envFrom = %+v, want a secretRef to %s", envFrom, sensitiveSecretKey.Name)
	}
	for k, v := range dep.Spec.Template.Annotations {
		if strings.Contains(v, testClientSecret) || strings.Contains(v, testClientID) {
			t.Errorf("pod template annotation %s contains a credential", k)
		}
	}
}

// TestReconcile_SecretChangeRollsPods checks that a client secret change, which leaves the ConfigMap unchanged, still
// rolls the Deployment so the pods pick up the new value.
func TestReconcile_SecretChangeRollsPods(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	before := getDeployment(t, r).Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation]
	if before == "" {
		t.Fatalf("%s unset after the first reconcile, want the Secret resourceVersion", k8sutils.SensitiveVersionAnnotation)
	}

	ia.cfg.FalconAPI.ClientSecret = "rotated-client-secret"
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	dep := getDeployment(t, r)
	secret := &corev1.Secret{}
	if err := r.Get(ctx, sensitiveSecretKey, secret); err != nil {
		t.Fatal(err)
	}
	if got := dep.Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation]; got == before || got != secret.ResourceVersion {
		t.Errorf("%s = %q after the client secret changed, want the new Secret resourceVersion %q (was %q)",
			k8sutils.SensitiveVersionAnnotation, got, secret.ResourceVersion, before)
	}
	for k, v := range dep.Spec.Template.Annotations {
		if strings.Contains(v, "rotated-client-secret") {
			t.Errorf("pod template annotation %s contains the client secret", k)
		}
	}
}

// TestReconcile_SecretChangeRollsPodsAfterFailedRollout covers a reconcile that writes the new Secret and then fails
// before it rolls the Deployment. The next reconcile finds the Secret already up to date, so the rollout must follow
// from the version recorded on the Deployment rather than from a change seen in the failed reconcile.
func TestReconcile_SecretChangeRollsPodsAfterFailedRollout(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	before := getDeployment(t, r).Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation]

	// The failed reconcile: the Secret is written, the Deployment is not.
	ia.cfg.FalconAPI.ClientSecret = "rotated-client-secret"
	if _, err := ia.reconcileSensitiveSecret(ctx); err != nil {
		t.Fatalf("reconcileSensitiveSecret() error: %v", err)
	}

	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	if got := getDeployment(t, r).Spec.Template.Annotations[k8sutils.SensitiveVersionAnnotation]; got == before {
		t.Errorf("%s still %q, want the pods rolled for the Secret written by the failed reconcile",
			k8sutils.SensitiveVersionAnnotation, got)
	}
}

func TestReconcile_UnchangedSecretDoesNotRollPods(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	first := getDeployment(t, r).Spec.Template
	for range 2 {
		if _, err := ia.Reconcile(ctx); err != nil {
			t.Fatalf("Reconcile() error: %v", err)
		}
	}
	last := getDeployment(t, r).Spec.Template
	if got, want := last.Annotations[k8sutils.SensitiveVersionAnnotation], first.Annotations[k8sutils.SensitiveVersionAnnotation]; got != want {
		t.Errorf("%s changed from %q to %q with unchanged config", k8sutils.SensitiveVersionAnnotation, want, got)
	}
	if got := last.Annotations[configVersionKey]; got != "" {
		t.Errorf("%s = %q with unchanged config, want unset", configVersionKey, got)
	}
}

// TestReconcile_AddsSecretRefToExistingDeployment covers a Deployment created before the Secret existed: its container
// has no secretRef, so only the envFrom drift check can add it.
func TestReconcile_AddsSecretRefToExistingDeployment(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	dep := getDeployment(t, r)
	dep.Spec.Template.Spec.Containers[0].EnvFrom = []corev1.EnvFromSource{{ConfigMapRef: &corev1.ConfigMapEnvSource{
		LocalObjectReference: corev1.LocalObjectReference{Name: pkgcommon.FCGImageAnalyzerConfigMapName}}}}
	if err := r.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}

	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	envFrom := getDeployment(t, r).Spec.Template.Spec.Containers[0].EnvFrom
	if !loadsSecret(envFrom, sensitiveSecretKey.Name) {
		t.Errorf("container envFrom = %+v, want a secretRef to %s", envFrom, sensitiveSecretKey.Name)
	}
}

func TestCleanup_DeletesSensitiveSecret(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); err != nil {
		t.Fatalf("expected Secret %s after Reconcile: %v", sensitiveSecretKey.Name, err)
	}

	if err := ia.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup() error: %v", err)
	}
	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); !apierrors.IsNotFound(err) {
		t.Errorf("expected Secret %s to be deleted, got %v", sensitiveSecretKey.Name, err)
	}
}

// TestReconcile_KeepsClientSecretInConfigMapWhenSecretWriteFails covers an upgrade from an operator that kept the
// client secret in the ConfigMap. Until the Secret is written, pods started from the old template only find it in the
// ConfigMap, so a failed Secret write must leave it there.
func TestReconcile_KeepsClientSecretInConfigMapWhenSecretWriteFails(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	// Rewind to what an older operator left behind: the client secret in the ConfigMap and no Secret.
	cmKey := types.NamespacedName{Name: pkgcommon.FCGImageAnalyzerConfigMapName, Namespace: testNamespace}
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, cmKey, cm); err != nil {
		t.Fatal(err)
	}
	cm.Data["AGENT_CLIENT_SECRET"] = testClientSecret
	if err := r.Update(ctx, cm); err != nil {
		t.Fatal(err)
	}
	secretName := pkgcommon.SensitiveSecretName(pkgcommon.FCGImageAnalyzerConfigMapName)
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
	if _, err := ia.Reconcile(ctx); err == nil {
		t.Fatal("Reconcile() succeeded, want an error while the Secret cannot be written")
	}

	if err := r.Get(ctx, cmKey, cm); err != nil {
		t.Fatal(err)
	}
	if got := cm.Data["AGENT_CLIENT_SECRET"]; got != testClientSecret {
		t.Errorf("ConfigMap AGENT_CLIENT_SECRET = %q, want it kept until the Secret holding it is written", got)
	}
}

const userSecretName = "user-creds"

// useFalconSecret switches the analyzer from inline credentials to the user's Secret. The controller keeps the values
// in memory for its own API calls, so cfg.FalconAPI still carries them; none may reach an object.
func useFalconSecret(ia *ImageAnalyzer) {
	ia.cfg.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: testNamespace, SecretName: userSecretName}
	ia.cfg.FalconSecretVersion = "77"
}

func iaEnv(c corev1.Container, name string) *corev1.EnvVar {
	for i := range c.Env {
		if c.Env[i].Name == name {
			return &c.Env[i]
		}
	}
	return nil
}

// Catches: copying the user's credentials into the ConfigMap or an operator-owned Secret, and required credentials
// being optional.
func TestReconcile_FalconSecretPodReadsUserSecretDirectly(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)
	useFalconSecret(ia)

	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	c := getDeployment(t, r).Spec.Template.Spec.Containers[0]
	for env, key := range map[string]string{"AGENT_CLIENT_ID": "falcon-client-id", "AGENT_CLIENT_SECRET": "falcon-client-secret"} {
		e := iaEnv(c, env)
		if e == nil || e.ValueFrom == nil || e.ValueFrom.SecretKeyRef == nil {
			t.Fatalf("env %s = %+v, want a secretKeyRef", env, e)
		}
		ref := e.ValueFrom.SecretKeyRef
		if ref.Name != userSecretName || ref.Key != key || ref.Optional == nil || *ref.Optional {
			t.Errorf("env %s secretKeyRef = %+v, want required %s of %s", env, ref, key, userSecretName)
		}
	}
	if loadsSecret(c.EnvFrom, sensitiveSecretKey.Name) {
		t.Errorf("envFrom = %+v still loads the operator-owned Secret", c.EnvFrom)
	}
	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); err == nil {
		t.Error("an operator-owned Secret was created")
	}
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: pkgcommon.FCGImageAnalyzerConfigMapName, Namespace: testNamespace}, cm); err != nil {
		t.Fatal(err)
	}
	for k, v := range cm.Data {
		if strings.Contains(v, testClientSecret) || strings.Contains(v, testClientID) {
			t.Errorf("ConfigMap key %s holds a credential", k)
		}
	}
}

// Catches: the annotation not following the user's Secret, or changing without a rotation.
func TestReconcile_FalconSecretRotationChangesAnnotation(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)
	useFalconSecret(ia)
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	before := getDeployment(t, r).Spec.Template.Annotations["falcon.sensitive.version"]
	if before != "77" {
		t.Fatalf("annotation = %q, want the user Secret's version 77", before)
	}

	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := getDeployment(t, r).Spec.Template.Annotations["falcon.sensitive.version"]; got != before {
		t.Errorf("annotation changed on a quiet reconcile: %q -> %q", before, got)
	}

	ia.cfg.FalconSecretVersion = "78"
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := getDeployment(t, r).Spec.Template.Annotations["falcon.sensitive.version"]; got != "78" {
		t.Errorf("annotation = %q after rotation, want 78", got)
	}
}

// Catches: leaving the earlier operator-owned Secret and its envFrom behind.
func TestReconcile_FalconSecretUpgradeRemovesOwnedSecret(t *testing.T) {
	ctx := context.Background()
	r, _, ia := newReconcilingIA(t)
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); err != nil {
		t.Fatalf("expected the inline path to create the Secret: %v", err)
	}

	useFalconSecret(ia)
	if _, err := ia.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}

	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); err == nil {
		t.Error("the CR's own Secret survived the move to the user's Secret")
	}
	c := getDeployment(t, r).Spec.Template.Spec.Containers[0]
	if loadsSecret(c.EnvFrom, sensitiveSecretKey.Name) {
		t.Errorf("envFrom = %+v still loads the owned Secret", c.EnvFrom)
	}
	if iaEnv(c, "AGENT_CLIENT_ID") == nil {
		t.Error("the credential env was not added to the existing Deployment")
	}
}
