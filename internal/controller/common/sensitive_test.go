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

func TestSyncSensitiveSecret_CreatesOwnedSecret(t *testing.T) {
	ctx := context.Background()
	c, scheme, owner := sensitiveSecretTestClient(t)
	data := map[string][]byte{"FALCONCTL_OPT_PROVISIONING_TOKEN": []byte("0123abcd")}

	version, err := SyncSensitiveSecret(ctx, c, c, scheme, owner, "falcon-config", "falcon-system", "test-component", data)
	if err != nil {
		t.Fatalf("SyncSensitiveSecret() error: %v", err)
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
		t.Errorf("SyncSensitiveSecret() version = %q, want the Secret resourceVersion %q", version, got.ResourceVersion)
	}
}

func TestSyncSensitiveSecret_UpdatesChangedData(t *testing.T) {
	ctx := context.Background()
	c, scheme, owner := sensitiveSecretTestClient(t)
	first, err := SyncSensitiveSecret(ctx, c, c, scheme, owner, "falcon-config", "falcon-system", "test-component",
		map[string][]byte{"FALCONCTL_OPT_PROVISIONING_TOKEN": []byte("0123abcd")})
	if err != nil {
		t.Fatalf("SyncSensitiveSecret() error: %v", err)
	}

	second, err := SyncSensitiveSecret(ctx, c, c, scheme, owner, "falcon-config", "falcon-system", "test-component",
		map[string][]byte{"FALCONCTL_OPT_PROVISIONING_TOKEN": []byte("4567cdef")})
	if err != nil {
		t.Fatalf("SyncSensitiveSecret() error: %v", err)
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

func TestSyncSensitiveSecret_UnchangedDataKeepsVersion(t *testing.T) {
	ctx := context.Background()
	c, scheme, owner := sensitiveSecretTestClient(t)
	data := map[string][]byte{"AGENT_CLIENT_SECRET": []byte("secret")}
	first, err := SyncSensitiveSecret(ctx, c, c, scheme, owner, "falcon-config", "falcon-system", "test-component", data)
	if err != nil {
		t.Fatalf("SyncSensitiveSecret() error: %v", err)
	}

	second, err := SyncSensitiveSecret(ctx, c, c, scheme, owner, "falcon-config", "falcon-system", "test-component", data)
	if err != nil {
		t.Fatalf("SyncSensitiveSecret() error: %v", err)
	}

	if first != second {
		t.Errorf("version changed from %q to %q without a data change, which would roll the pods on every reconcile", first, second)
	}
}

func TestSyncSensitiveSecret_EmptyDataCreatesEmptySecret(t *testing.T) {
	ctx := context.Background()
	c, scheme, owner := sensitiveSecretTestClient(t)

	if _, err := SyncSensitiveSecret(ctx, c, c, scheme, owner, "falcon-config", "falcon-system", "test-component", map[string][]byte{}); err != nil {
		t.Fatalf("SyncSensitiveSecret() error: %v", err)
	}

	// The workloads reference the Secret unconditionally, so it must exist even without sensitive keys.
	got := &corev1.Secret{}
	if err := c.Get(ctx, types.NamespacedName{Name: "falcon-config-secret", Namespace: "falcon-system"}, got); err != nil {
		t.Fatalf("Get Secret: %v", err)
	}
	if len(got.Data) != 0 {
		t.Errorf("Secret data = %v, want empty", got.Data)
	}
}

func TestSensitiveEnvFrom(t *testing.T) {
	got := SensitiveEnvFrom("falcon-config")
	if got.SecretRef == nil || got.SecretRef.Name != "falcon-config-secret" {
		t.Fatalf("SensitiveEnvFrom() = %+v, want a secretRef to falcon-config-secret", got)
	}
	if got.SecretRef.Optional != nil && *got.SecretRef.Optional {
		t.Errorf("SensitiveEnvFrom() Optional = true, want required like the configMapRef, so a missing Secret blocks the pod instead of starting the sensor without its credentials")
	}
}
