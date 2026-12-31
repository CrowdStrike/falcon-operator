package controllers

import (
	"context"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	commonctrl "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
)

const (
	firstCID  = "11111111111111111111111111111111-11"
	secondCID = "22222222222222222222222222222222-22"
)

// newNodeSensorOnlyReconciler returns a reconciler and its client for an FCG that deploys only the node sensor from a
// private registry, so a reconcile needs no CrowdStrike API call.
func newNodeSensorOnlyReconciler(t *testing.T, spec func(*falconv1alpha1.FalconClusterGuardSpec), objs ...client.Object) (*FalconClusterGuardReconciler, client.Client) {
	t.Helper()
	scheme := runtime.NewScheme()
	_ = clientgoscheme.AddToScheme(scheme)
	_ = falconv1alpha1.AddToScheme(scheme)
	fcg := &falconv1alpha1.FalconClusterGuard{
		ObjectMeta: metav1.ObjectMeta{Name: "test-fcg", UID: "uid-test-fcg"},
		Spec: falconv1alpha1.FalconClusterGuardSpec{
			InstallNamespace: cmNamespace,
			Image:            "registry.example.com/falcon-clusterguard:1.0",
			Registry:         falconv1alpha1.FalconClusterGuardRegistrySpec{Type: falconv1alpha1.RegistryTypeFalconClusterGuardPrivate},
			ClusterGuardControllerConfig: falconv1alpha1.FalconClusterGuardController{
				DisableClusterGuardController: falconv1alpha1.DisableClusterGuardControllerAck,
			},
		},
	}
	spec(&fcg.Spec)
	c := fake.NewClientBuilder().WithScheme(scheme).WithObjects(append(objs, fcg)...).WithStatusSubresource(fcg).Build()
	return &FalconClusterGuardReconciler{Client: c, Reader: c, RuntimeScheme: scheme, log: logr.Discard()}, c
}

func sensorCID(t *testing.T, c client.Client) string {
	t.Helper()
	cm := &corev1.ConfigMap{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: common.ClusterGuardNodeSensorConfigMapName, Namespace: cmNamespace}, cm); err != nil {
		t.Fatal(err)
	}
	return cm.Data["FALCONCTL_OPT_CID"]
}

func TestReconcile_NodeSensorFalconOverridesTopLevel(t *testing.T) {
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon = falconv1alpha1.FalconClusterGuardFalconSensor{CID: ptr.To(firstCID), Trace: "warn", Tags: []string{"top"}, Billing: "metered"}
		s.NodeSensor.Falcon = falconv1alpha1.FalconClusterGuardFalconOverrides{Trace: "debug", PToken: "abcd1234"}
		s.ClusterGuardControllerConfig.Falcon = falconv1alpha1.FalconClusterGuardFalconOverrides{Tags: []string{"controller"}}
	})
	reconcileFCG(t, r, c)

	cm := &corev1.ConfigMap{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: common.ClusterGuardNodeSensorConfigMapName, Namespace: cmNamespace}, cm); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"FALCONCTL_OPT_CID":     firstCID,
		"FALCONCTL_OPT_TRACE":   "debug",
		"FALCONCTL_OPT_TAGS":    "top",
		"FALCONCTL_OPT_BILLING": "metered",
	}
	for k, v := range want {
		if cm.Data[k] != v {
			t.Errorf("%s = %q, want %q", k, cm.Data[k], v)
		}
	}
	// The inline override still applies, from the Secret rather than the ConfigMap.
	if got := sensorSecretData(t, c)["FALCONCTL_OPT_PROVISIONING_TOKEN"]; string(got) != "abcd1234" {
		t.Errorf("FALCONCTL_OPT_PROVISIONING_TOKEN in the Secret = %q, want the nodeSensor.falcon override", got)
	}
}

// sensorSecretData returns the data of the Secret the node sensor loads its sensitive keys from.
func sensorSecretData(t *testing.T, c client.Client) map[string][]byte {
	t.Helper()
	secret := &corev1.Secret{}
	key := types.NamespacedName{Name: common.SensitiveSecretName(common.ClusterGuardNodeSensorConfigMapName), Namespace: cmNamespace}
	if err := c.Get(context.Background(), key, secret); err != nil {
		t.Fatal(err)
	}
	return secret.Data
}

func TestReconcile_UsesChangedSpecCID(t *testing.T) {
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon.CID = ptr.To(firstCID)
	})
	_, fcg := reconcileFCG(t, r, c)
	if got := sensorCID(t, c); got != firstCID {
		t.Fatalf("CID = %q, want %q", got, firstCID)
	}

	fcg.Spec.Falcon.CID = ptr.To(secondCID)
	if err := c.Update(context.Background(), fcg); err != nil {
		t.Fatal(err)
	}
	reconcileFCG(t, r, c)
	if got := sensorCID(t, c); got != secondCID {
		t.Errorf("CID after changing falcon.cid = %q, want %q", got, secondCID)
	}
}

func TestReconcile_UsesChangedFalconSecretCID(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "falcon-secret", Namespace: "falcon-secrets"},
		Data:       map[string][]byte{"falcon-cid": []byte(firstCID)},
	}
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: secret.Namespace, SecretName: secret.Name}
	}, secret)
	reconcileFCG(t, r, c)
	if got := sensorCID(t, c); got != firstCID {
		t.Fatalf("CID = %q, want %q", got, firstCID)
	}

	secret.Data["falcon-cid"] = []byte(secondCID)
	if err := c.Update(context.Background(), secret); err != nil {
		t.Fatal(err)
	}
	reconcileFCG(t, r, c)
	if got := sensorCID(t, c); got != secondCID {
		t.Errorf("CID after rotating the FalconSecret = %q, want %q", got, secondCID)
	}
}

func TestReconcile_KeepsSpecCIDWhenFalconSecretHasNone(t *testing.T) {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "falcon-secret", Namespace: "falcon-secrets"},
		Data:       map[string][]byte{"falcon-provisioning-token": []byte("token")},
	}
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon.CID = ptr.To(firstCID)
		s.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: secret.Namespace, SecretName: secret.Name}
	}, secret)
	reconcileFCG(t, r, c)
	if got := sensorCID(t, c); got != firstCID {
		t.Errorf("CID = %q, want %q from falcon.cid", got, firstCID)
	}
}

// The fake credentials would fail an API lookup, so this passes only if the spec CID is used as is.
func TestReconcile_SpecCIDSkipsAPILookup(t *testing.T) {
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon.CID = ptr.To(firstCID)
		s.FalconAPI = &falconv1alpha1.FalconClusterGuardFalconAPI{HostOverride: "http://127.0.0.1:1",
			ClientId: "fake-id", ClientSecret: "fake-secret", CloudRegion: "us-1"}
	})
	reconcileFCG(t, r, c)
	if got := sensorCID(t, c); got != firstCID {
		t.Errorf("CID = %q, want %q", got, firstCID)
	}
}

func TestReconcile_CrowdStrikeRegistryWithoutCredentialsFails(t *testing.T) {
	r, _ := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon.CID = ptr.To(firstCID)
		s.Registry.Type = falconv1alpha1.RegistryTypeFalconClusterGuardCrowdStrike
	})
	_, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: types.NamespacedName{Name: "test-fcg"}})
	if err == nil || !strings.Contains(err.Error(), "requires Falcon API credentials") {
		t.Errorf("Reconcile() error = %v, want one saying registry.type crowdstrike requires Falcon API credentials", err)
	}
	if err != nil && !strings.Contains(err.Error(), "falconSecret") {
		t.Errorf("Reconcile() error = %v, want one naming falconSecret", err)
	}
}

// Catches: a missing falconSecret only failing the reconcile, without telling the user on the FalconClusterGuard.
func TestReconcile_MissingFalconSecretSetsCondition(t *testing.T) {
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-secrets", SecretName: "missing"}
	})

	_, fcg := reconcileFCG(t, r, c)

	cond := meta.FindStatusCondition(fcg.Status.Conditions, falconv1alpha1.ConditionFailed)
	if cond == nil || cond.Reason != falconv1alpha1.ReasonFalconSecretNotFound {
		t.Fatalf("Failed condition = %+v, want reason %s", cond, falconv1alpha1.ReasonFalconSecretNotFound)
	}
}

// Catches: a component's Secret name being taken by one the operator does not manage only reaching the operator log,
// and the condition staying after the user frees the name.
func TestReconcile_ComponentSecretConflictSetsConditionAndClears(t *testing.T) {
	theirs := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: common.ClusterGuardGKEAutoPilotSecretName, Namespace: cmNamespace}}
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon.CID = ptr.To(firstCID)
		s.NodeSensor.GKE.Enabled = ptr.To(true)
	}, theirs)

	result, fcg := reconcileFCG(t, r, c)

	cond := meta.FindStatusCondition(fcg.Status.Conditions, falconv1alpha1.ConditionFailed)
	if cond == nil || cond.Reason != falconv1alpha1.ReasonSecretConflict || !strings.Contains(cond.Message, theirs.Name) {
		t.Fatalf("Failed condition = %+v, want reason %s naming %s", cond, falconv1alpha1.ReasonSecretConflict, theirs.Name)
	}
	if result.RequeueAfter != commonctrl.SecretConflictRequeue {
		t.Errorf("RequeueAfter = %v, want %v, since no watch sees the user remove it", result.RequeueAfter, commonctrl.SecretConflictRequeue)
	}

	if err := c.Delete(context.Background(), theirs); err != nil {
		t.Fatal(err)
	}
	_, fcg = reconcileFCG(t, r, c)
	if commonctrl.HasFailedReason(fcg.Status.Conditions, falconv1alpha1.ReasonSecretConflict) {
		t.Errorf("SecretConflict still set after the name was freed: %+v", fcg.Status.Conditions)
	}
}
