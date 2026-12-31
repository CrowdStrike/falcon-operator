package common

import (
	"context"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

func sensitiveSecretTestClient(t *testing.T, objs ...client.Object) (client.Client, *runtime.Scheme, *falconv1alpha1.FalconNodeSensor) {
	t.Helper()
	scheme := runtime.NewScheme()
	if err := corev1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	if err := falconv1alpha1.AddToScheme(scheme); err != nil {
		t.Fatal(err)
	}
	owner := &falconv1alpha1.FalconNodeSensor{
		TypeMeta:   metav1.TypeMeta{APIVersion: falconv1alpha1.GroupVersion.String(), Kind: "FalconNodeSensor"},
		ObjectMeta: metav1.ObjectMeta{Name: "owner", UID: "owner-uid"},
	}
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(append(objs, owner)...).Build()
	return c, scheme, owner
}

func TestSyncSecret_CreatesOwnedSecret(t *testing.T) {
	ctx := context.Background()
	c, scheme, owner := sensitiveSecretTestClient(t)
	data := map[string][]byte{"FALCONCTL_OPT_PROVISIONING_TOKEN": []byte("0123abcd")}

	version, err := SyncSecret(ctx, c, c, scheme, owner, "falcon-config-secret", "falcon-system", "test-component", data)
	if err != nil {
		t.Fatalf("SyncSecret() error: %v", err)
	}

	got := &corev1.Secret{}
	if err := c.Get(ctx, types.NamespacedName{Name: "falcon-config-secret", Namespace: "falcon-system"}, got); err != nil {
		t.Fatalf("Get Secret: %v", err)
	}
	if string(got.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"]) != "0123abcd" {
		t.Errorf("Secret data = %v, want the provisioning token", got.Data)
	}
	if got.Type != corev1.SecretTypeOpaque {
		t.Errorf("Secret type = %q, want %q", got.Type, corev1.SecretTypeOpaque)
	}
	if !metav1.IsControlledBy(got, owner) {
		t.Errorf("Secret owner references = %+v, want controlled by %s", got.OwnerReferences, owner.Name)
	}
	if version == "" || version != got.ResourceVersion {
		t.Errorf("SyncSecret() version = %q, want the Secret resourceVersion %q", version, got.ResourceVersion)
	}
}

func TestSyncSecret_UpdatesChangedData(t *testing.T) {
	ctx := context.Background()
	c, scheme, owner := sensitiveSecretTestClient(t)
	first, err := SyncSecret(ctx, c, c, scheme, owner, "falcon-config-secret", "falcon-system", "test-component",
		map[string][]byte{"FALCONCTL_OPT_PROVISIONING_TOKEN": []byte("0123abcd")})
	if err != nil {
		t.Fatalf("SyncSecret() error: %v", err)
	}

	second, err := SyncSecret(ctx, c, c, scheme, owner, "falcon-config-secret", "falcon-system", "test-component",
		map[string][]byte{"FALCONCTL_OPT_PROVISIONING_TOKEN": []byte("4567cdef")})
	if err != nil {
		t.Fatalf("SyncSecret() error: %v", err)
	}

	if first == second {
		t.Errorf("version unchanged (%q) after the data changed", second)
	}
	got := &corev1.Secret{}
	if err := c.Get(ctx, types.NamespacedName{Name: "falcon-config-secret", Namespace: "falcon-system"}, got); err != nil {
		t.Fatalf("Get Secret: %v", err)
	}
	if string(got.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"]) != "4567cdef" {
		t.Errorf("Secret data = %v, want the new provisioning token", got.Data)
	}
}

func TestSyncSecret_RefusesSecretNotControlledByOwner(t *testing.T) {
	ctx := context.Background()
	foreign := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "falcon-config-secret", Namespace: "falcon-system"},
		Data:       map[string][]byte{"user-key": []byte("user-value")},
	}
	c, scheme, owner := sensitiveSecretTestClient(t, foreign)

	_, err := SyncSecret(ctx, c, c, scheme, owner, "falcon-config-secret", "falcon-system", "test-component",
		map[string][]byte{"FALCONCTL_OPT_PROVISIONING_TOKEN": []byte("0123abcd")})
	if err == nil {
		t.Fatal("SyncSecret() error = nil, want an error for a Secret the owner does not control")
	}
	if problem := AsFalconSecretProblem(err); problem == nil || problem.Reason != falconv1alpha1.ReasonSecretConflict {
		t.Errorf("SyncSecret() error = %v, want a %s problem", err, falconv1alpha1.ReasonSecretConflict)
	}

	got := &corev1.Secret{}
	if err := c.Get(ctx, types.NamespacedName{Name: "falcon-config-secret", Namespace: "falcon-system"}, got); err != nil {
		t.Fatalf("Get Secret: %v", err)
	}
	if string(got.Data["user-key"]) != "user-value" || len(got.Data) != 1 {
		t.Errorf("Secret data = %v, want the user's data left unchanged", got.Data)
	}
	if len(got.OwnerReferences) != 0 {
		t.Errorf("Secret owner references = %+v, want none added", got.OwnerReferences)
	}
}

func TestSyncSecret_RestoresLabelsOnUpdate(t *testing.T) {
	ctx := context.Background()
	c, scheme, owner := sensitiveSecretTestClient(t)
	data := map[string][]byte{"FALCONCTL_OPT_PROVISIONING_TOKEN": []byte("0123abcd")}
	if _, err := SyncSecret(ctx, c, c, scheme, owner, "falcon-config-secret", "falcon-system", "test-component", data); err != nil {
		t.Fatalf("SyncSecret() error: %v", err)
	}

	existing := &corev1.Secret{}
	if err := c.Get(ctx, types.NamespacedName{Name: "falcon-config-secret", Namespace: "falcon-system"}, existing); err != nil {
		t.Fatalf("Get Secret: %v", err)
	}
	existing.Labels = nil
	if err := c.Update(ctx, existing); err != nil {
		t.Fatalf("Update Secret: %v", err)
	}

	if _, err := SyncSecret(ctx, c, c, scheme, owner, "falcon-config-secret", "falcon-system", "test-component", data); err != nil {
		t.Fatalf("SyncSecret() error: %v", err)
	}

	got := &corev1.Secret{}
	if err := c.Get(ctx, types.NamespacedName{Name: "falcon-config-secret", Namespace: "falcon-system"}, got); err != nil {
		t.Fatalf("Get Secret: %v", err)
	}
	if !IsCached(got) {
		t.Errorf("Secret labels = %v, want the labels that put it in the manager cache", got.Labels)
	}
}
