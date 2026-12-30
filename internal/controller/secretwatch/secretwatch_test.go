package secretwatch

import (
	"context"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/client/fake"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

func secretMeta(ns, name string) *metav1.PartialObjectMetadata {
	m := &metav1.PartialObjectMetadata{ObjectMeta: metav1.ObjectMeta{Namespace: ns, Name: name}}
	m.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Secret"))
	return m
}

func newClient(t *testing.T, objs ...client.Object) client.Client {
	t.Helper()
	s := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(s))
	require.NoError(t, falconv1alpha1.AddToScheme(s))
	return fake.NewClientBuilder().WithScheme(s).WithObjects(objs...).Build()
}

func fs(ns, name string) falconv1alpha1.FalconSecret {
	return falconv1alpha1.FalconSecret{Enabled: true, Namespace: ns, SecretName: name}
}

func req(name string) reconcile.Request {
	return reconcile.Request{NamespacedName: types.NamespacedName{Name: name}}
}

// Catches: matching on name alone, matching the install namespace instead of the one falconSecret names, or ignoring
// a disabled falconSecret. The user's Secret may be in any namespace, since the operator copies the values it uses.
func TestNodeSensors_MatchesTheNamedSecretOnly(t *testing.T) {
	c := newClient(t,
		&falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: "uses-it"},
			Spec: falconv1alpha1.FalconNodeSensorSpec{InstallNamespace: "falcon-system", FalconSecret: fs("falcon-secrets", "creds")}},
		&falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: "other-namespace"},
			Spec: falconv1alpha1.FalconNodeSensorSpec{InstallNamespace: "falcon-secrets", FalconSecret: fs("elsewhere", "creds")}},
		&falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: "other-secret"},
			Spec: falconv1alpha1.FalconNodeSensorSpec{InstallNamespace: "falcon-system", FalconSecret: fs("falcon-secrets", "different")}},
		&falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: "disabled"},
			Spec: falconv1alpha1.FalconNodeSensorSpec{InstallNamespace: "falcon-system", FalconSecret: falconv1alpha1.FalconSecret{Namespace: "falcon-secrets", SecretName: "creds"}}},
	)
	m := NodeSensors(c)

	assert.Equal(t, []reconcile.Request{req("uses-it")}, m(context.Background(), secretMeta("falcon-secrets", "creds")))
	assert.Empty(t, m(context.Background(), secretMeta("falcon-system", "creds")), "the install namespace is not the one falconSecret names")
}

func TestEveryKind(t *testing.T) {
	c := newClient(t,
		&falconv1alpha1.FalconAdmission{ObjectMeta: metav1.ObjectMeta{Name: "kac", Namespace: "n"}, Spec: falconv1alpha1.FalconAdmissionSpec{InstallNamespace: "ns", FalconSecret: fs("ns", "creds")}},
		&falconv1alpha1.FalconImageAnalyzer{ObjectMeta: metav1.ObjectMeta{Name: "iar", Namespace: "n"}, Spec: falconv1alpha1.FalconImageAnalyzerSpec{InstallNamespace: "ns", FalconSecret: fs("ns", "creds")}},
		&falconv1alpha1.FalconContainer{ObjectMeta: metav1.ObjectMeta{Name: "fc"}, Spec: falconv1alpha1.FalconContainerSpec{InstallNamespace: "ns", FalconSecret: fs("ns", "creds")}},
		&falconv1alpha1.FalconClusterGuard{ObjectMeta: metav1.ObjectMeta{Name: "fcg"}, Spec: falconv1alpha1.FalconClusterGuardSpec{InstallNamespace: "ns", FalconSecret: fs("ns", "creds")}},
	)
	ctx := context.Background()
	obj := secretMeta("ns", "creds")

	assert.Equal(t, []reconcile.Request{{NamespacedName: types.NamespacedName{Name: "kac", Namespace: "n"}}}, Admissions(c)(ctx, obj))
	assert.Equal(t, []reconcile.Request{{NamespacedName: types.NamespacedName{Name: "iar", Namespace: "n"}}}, ImageAnalyzers(c)(ctx, obj))
	assert.Equal(t, []reconcile.Request{req("fc")}, Containers(c)(ctx, obj))
	assert.Equal(t, []reconcile.Request{req("fcg")}, ClusterGuards(c)(ctx, obj))
}
