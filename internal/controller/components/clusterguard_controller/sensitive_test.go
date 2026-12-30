package clusterguard_controller

import (
	"context"
	"errors"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	pkgcommon "github.com/crowdstrike/falcon-operator/pkg/common"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/interceptor"
)

const testProvisioningToken = "0123abcd"

var sensitiveSecretKey = types.NamespacedName{
	Name:      pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardControllerConfigMapName),
	Namespace: testNamespace,
}

func loadsSecret(envFrom []corev1.EnvFromSource, name string) bool {
	for _, e := range envFrom {
		if e.SecretRef != nil && e.SecretRef.Name == name {
			return true
		}
	}
	return false
}

func loadsConfigMap(envFrom []corev1.EnvFromSource, name string) bool {
	for _, e := range envFrom {
		if e.ConfigMapRef != nil && e.ConfigMapRef.Name == name {
			return true
		}
	}
	return false
}

func TestReconcile_ProvisioningTokenInSecretNotConfigMap(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	a.cfg.Falcon.PToken = testProvisioningToken

	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, types.NamespacedName{Name: pkgcommon.ClusterGuardControllerConfigMapName, Namespace: testNamespace}, cm); err != nil {
		t.Fatalf("Get ConfigMap: %v", err)
	}
	if v, ok := cm.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"]; ok {
		t.Errorf("ConfigMap contains FALCONCTL_OPT_PROVISIONING_TOKEN=%q, want it only in the Secret", v)
	}

	secret := &corev1.Secret{}
	if err := r.Get(ctx, sensitiveSecretKey, secret); err != nil {
		t.Fatalf("Get Secret %s: %v", sensitiveSecretKey.Name, err)
	}
	if got := string(secret.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"]); got != testProvisioningToken {
		t.Errorf("Secret FALCONCTL_OPT_PROVISIONING_TOKEN = %q, want %q", got, testProvisioningToken)
	}
}

func TestReconcile_CreatesSecretWithoutSensitiveData(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)

	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	// The Deployment always loads the Secret, so it must exist even with nothing sensitive configured.
	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); err != nil {
		t.Errorf("expected Secret %s to exist: %v", sensitiveSecretKey.Name, err)
	}
}

func TestReconcile_ContainersLoadSecret(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	a.cfg.Falcon.PToken = testProvisioningToken

	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	dep := getTestDeployment(t, r)
	if len(dep.Spec.Template.Spec.Containers) != 3 {
		t.Fatalf("got %d containers, want 3", len(dep.Spec.Template.Spec.Containers))
	}
	for _, c := range dep.Spec.Template.Spec.Containers {
		if !loadsConfigMap(c.EnvFrom, pkgcommon.ClusterGuardControllerConfigMapName) {
			t.Errorf("container %s does not load the controller ConfigMap; envFrom = %+v", c.Name, c.EnvFrom)
		}
		if !loadsSecret(c.EnvFrom, sensitiveSecretKey.Name) {
			t.Errorf("container %s envFrom = %+v, want a secretRef to %s", c.Name, c.EnvFrom, sensitiveSecretKey.Name)
		}
	}
	for k, v := range dep.Spec.Template.Annotations {
		if strings.Contains(v, testProvisioningToken) {
			t.Errorf("pod template annotation %s contains the provisioning token", k)
		}
	}
}

// TestReconcile_SecretChangeRollsPods checks that a provisioning token change, which leaves the ConfigMap unchanged,
// still changes the pod template so the Deployment rolls out the new token.
func TestReconcile_SecretChangeRollsPods(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	a.cfg.Falcon.PToken = testProvisioningToken
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	before := getTestDeployment(t, r)

	a.cfg.Falcon.PToken = "4567cdef"
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	after := getTestDeployment(t, r)

	if before.Spec.Template.Annotations[configChecksumAnnotation] == after.Spec.Template.Annotations[configChecksumAnnotation] {
		t.Errorf("%s unchanged (%q) after the provisioning token changed, so the pods would keep the old token",
			configChecksumAnnotation, after.Spec.Template.Annotations[configChecksumAnnotation])
	}
}

// TestConfigChecksum_DoesNotHashSensitiveData checks the checksum follows the Secret's resourceVersion rather than its
// data: a short token hashed into a pod annotation could be brute-forced by anyone who can read the Deployment.
func TestConfigChecksum_DoesNotHashSensitiveData(t *testing.T) {
	_, _, a := newTestController(t)
	a.cfg.Falcon.PToken = testProvisioningToken
	before := a.configChecksum()

	a.cfg.Falcon.PToken = "4567cdef"
	if after := a.configChecksum(); after != before {
		t.Errorf("checksum changed with the token alone (%q -> %q), want it to depend on the Secret resourceVersion only", before, after)
	}

	a.sensitiveVersion = "42"
	if after := a.configChecksum(); after == before {
		t.Errorf("checksum %q unchanged after the Secret resourceVersion changed", after)
	}
}

// TestReconcile_AddsSecretRefToExistingDeployment covers a Deployment created before the Secret existed: its containers
// have no secretRef and the checksum is unchanged, so only the envFrom drift check can add it.
func TestReconcile_AddsSecretRefToExistingDeployment(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	dep := getTestDeployment(t, r)
	for i := range dep.Spec.Template.Spec.Containers {
		c := &dep.Spec.Template.Spec.Containers[i]
		c.EnvFrom = []corev1.EnvFromSource{{ConfigMapRef: &corev1.ConfigMapEnvSource{
			LocalObjectReference: corev1.LocalObjectReference{Name: pkgcommon.ClusterGuardControllerConfigMapName}}}}
	}
	if err := r.Update(ctx, dep); err != nil {
		t.Fatal(err)
	}

	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	for _, c := range getTestDeployment(t, r).Spec.Template.Spec.Containers {
		if !loadsSecret(c.EnvFrom, sensitiveSecretKey.Name) {
			t.Errorf("container %s envFrom = %+v, want a secretRef to %s", c.Name, c.EnvFrom, sensitiveSecretKey.Name)
		}
	}
}

func TestReconcileDeploymentDoesNotUpdateWhenEnvFromUnchanged(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	before := getTestDeployment(t, r)

	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	after := getTestDeployment(t, r)
	if before.ResourceVersion != after.ResourceVersion {
		t.Errorf("Deployment resourceVersion changed %s -> %s on an unchanged reconcile", before.ResourceVersion, after.ResourceVersion)
	}
}

func TestCleanup_DeletesSensitiveSecret(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	a.cfg.Falcon.PToken = testProvisioningToken
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}
	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); err != nil {
		t.Fatalf("expected Secret %s after Reconcile: %v", sensitiveSecretKey.Name, err)
	}

	if err := a.Cleanup(ctx); err != nil {
		t.Fatalf("Cleanup() error: %v", err)
	}
	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); !apierrors.IsNotFound(err) {
		t.Errorf("expected Secret %s to be deleted, got %v", sensitiveSecretKey.Name, err)
	}
}

// TestReconcile_KeepsProvisioningTokenInConfigMapWhenSecretWriteFails covers an upgrade from an operator that kept the
// provisioning token in the ConfigMap. Until the Secret is written, pods started from the old template only find it in
// the ConfigMap, so a failed Secret write must leave it there.
func TestReconcile_KeepsProvisioningTokenInConfigMapWhenSecretWriteFails(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	a.cfg.Falcon.PToken = testProvisioningToken
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	// Rewind to what an older operator left behind: the provisioning token in the ConfigMap and no Secret.
	cmKey := types.NamespacedName{Name: pkgcommon.ClusterGuardControllerConfigMapName, Namespace: testNamespace}
	cm := &corev1.ConfigMap{}
	if err := r.Get(ctx, cmKey, cm); err != nil {
		t.Fatal(err)
	}
	cm.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"] = testProvisioningToken
	if err := r.Update(ctx, cm); err != nil {
		t.Fatal(err)
	}
	secretName := pkgcommon.SensitiveSecretName(pkgcommon.ClusterGuardControllerConfigMapName)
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
	if _, err := a.Reconcile(ctx); err == nil {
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

func useFalconSecret(a *ClusterGuardController) {
	a.cfg.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: testNamespace, SecretName: userSecretName}
	a.cfg.FalconSecretVersion = "77"
	// The controller holds the token in memory only; it must not reach any object.
	a.cfg.Falcon.PToken = testProvisioningToken
}

// Catches: a container that keeps loading the operator-owned Secret, or reads the token from another Secret, key, or
// as a required value.
func TestReconcile_FalconSecretContainersReadUserSecretDirectly(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	useFalconSecret(a)

	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatalf("Reconcile() error: %v", err)
	}

	dep := getTestDeployment(t, r)
	if len(dep.Spec.Template.Spec.Containers) != 3 {
		t.Fatalf("got %d containers, want 3", len(dep.Spec.Template.Spec.Containers))
	}
	for _, c := range dep.Spec.Template.Spec.Containers {
		var tok *corev1.EnvVar
		for i := range c.Env {
			if c.Env[i].Name == "FALCONCTL_OPT_PROVISIONING_TOKEN" {
				tok = &c.Env[i]
			}
		}
		if tok == nil || tok.ValueFrom == nil || tok.ValueFrom.SecretKeyRef == nil {
			t.Errorf("container %s env has no secretKeyRef for the provisioning token: %+v", c.Name, c.Env)
			continue
		}
		ref := tok.ValueFrom.SecretKeyRef
		if ref.Name != userSecretName || ref.Key != "falcon-provisioning-token" || ref.Optional == nil || !*ref.Optional {
			t.Errorf("container %s secretKeyRef = %+v, want optional falcon-provisioning-token of %s", c.Name, ref, userSecretName)
		}
		if loadsSecret(c.EnvFrom, sensitiveSecretKey.Name) {
			t.Errorf("container %s still loads the operator-owned Secret: %+v", c.Name, c.EnvFrom)
		}
	}
	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); err == nil {
		t.Errorf("operator-owned Secret %s exists", sensitiveSecretKey.Name)
	}
}

// Catches: the checksum ignoring the user's Secret version, or changing without a rotation.
func TestReconcile_FalconSecretRotationChangesChecksum(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	useFalconSecret(a)
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	before := getTestDeployment(t, r).Spec.Template.Annotations[configChecksumAnnotation]

	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := getTestDeployment(t, r).Spec.Template.Annotations[configChecksumAnnotation]; got != before {
		t.Errorf("checksum changed on a quiet reconcile: %q -> %q", before, got)
	}

	a.cfg.FalconSecretVersion = "78"
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if got := getTestDeployment(t, r).Spec.Template.Annotations[configChecksumAnnotation]; got == before {
		t.Errorf("checksum unchanged (%q) after the user Secret's version changed", got)
	}
}

// Catches: leaving the earlier operator-owned Secret and its envFrom behind.
func TestReconcile_FalconSecretUpgradeRemovesOwnedSecret(t *testing.T) {
	ctx := context.Background()
	r, _, a := newTestController(t)
	a.cfg.Falcon.PToken = testProvisioningToken
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); err != nil {
		t.Fatalf("expected the inline path to create the Secret: %v", err)
	}

	useFalconSecret(a)
	if _, err := a.Reconcile(ctx); err != nil {
		t.Fatal(err)
	}

	if err := r.Get(ctx, sensitiveSecretKey, &corev1.Secret{}); err == nil {
		t.Error("the CR's own Secret survived the move to the user's Secret")
	}
	for _, c := range getTestDeployment(t, r).Spec.Template.Spec.Containers {
		if loadsSecret(c.EnvFrom, sensitiveSecretKey.Name) {
			t.Errorf("container %s envFrom = %+v still loads the owned Secret", c.Name, c.EnvFrom)
		}
	}
}
