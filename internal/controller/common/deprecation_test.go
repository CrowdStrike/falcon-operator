package common

import (
	"strings"
	"testing"

	"github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
)

func inlineClusterGuardSpec() v1alpha1.FalconClusterGuardSpec {
	spec := v1alpha1.FalconClusterGuardSpec{
		FalconAPI: &v1alpha1.FalconClusterGuardFalconAPI{ClientId: "id-value", ClientSecret: "secret-value"},
		Falcon:    v1alpha1.FalconClusterGuardFalconSensor{PToken: "0000ffff"},
	}
	spec.ClusterGuardControllerConfig.Falcon.PToken = "1111eeee"
	spec.NodeSensor.Falcon.PToken = "2222dddd"
	return spec
}

func TestClusterGuardInlineSecretFields(t *testing.T) {
	spec := inlineClusterGuardSpec()
	got := ClusterGuardInlineSecretFields("spec", &spec)
	want := []string{
		"spec.falcon_api.client_id", "spec.falcon_api.client_secret", "spec.falcon.provisioning_token",
		"spec.controller.falcon.provisioning_token", "spec.nodeSensor.falcon.provisioning_token",
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("ClusterGuardInlineSecretFields() = %v, want %v", got, want)
	}

	if got := ClusterGuardInlineSecretFields("spec", &v1alpha1.FalconClusterGuardSpec{}); len(got) != 0 {
		t.Errorf("ClusterGuardInlineSecretFields() on an empty spec = %v, want none", got)
	}
}

func TestFalconDeploymentInlineSecretFields(t *testing.T) {
	spec := &v1alpha1.FalconDeploymentSpec{
		FalconAPI:          &v1alpha1.FalconDeploymentFalconAPI{ClientId: "id-value", ClientSecret: "secret-value"},
		FalconClusterGuard: v1alpha1.FalconClusterGuardSpec{Falcon: v1alpha1.FalconClusterGuardFalconSensor{PToken: "0000ffff"}},
	}

	// The top-level falcon_api reaches every component; falconClusterGuard only matters when it is deployed.
	got := FalconDeploymentInlineSecretFields(spec)
	want := []string{"spec.falcon_api.client_id", "spec.falcon_api.client_secret"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("fields without deployClusterGuard = %v, want %v", got, want)
	}

	spec.DeployClusterGuard = ptr.To(true)
	got = FalconDeploymentInlineSecretFields(spec)
	want = append(want, "spec.falconClusterGuard.falcon.provisioning_token")
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("fields with deployClusterGuard = %v, want %v", got, want)
	}

	if got := FalconDeploymentInlineSecretFields(&v1alpha1.FalconDeploymentSpec{}); len(got) != 0 {
		t.Errorf("fields on an empty spec = %v, want none", got)
	}
}

func newWarnedObject(uid types.UID, generation int64) *v1alpha1.FalconClusterGuard {
	return &v1alpha1.FalconClusterGuard{ObjectMeta: metav1.ObjectMeta{Name: "fcg", UID: uid, Generation: generation}}
}

func TestDeprecationWarner_OncePerGenerationNamingFieldsNotValues(t *testing.T) {
	var w DeprecationWarner
	recorder := events.NewFakeRecorder(10)
	spec := inlineClusterGuardSpec()
	fields := ClusterGuardInlineSecretFields("spec", &spec)

	if !w.Warn(recorder, newWarnedObject("a", 1), fields) {
		t.Error("Warn() = false on the first call, want true")
	}
	if w.Warn(recorder, newWarnedObject("a", 1), fields) {
		t.Error("Warn() = true again for the same generation, want false")
	}
	if !w.Warn(recorder, newWarnedObject("a", 2), fields) {
		t.Error("Warn() = false for a new generation, want true")
	}
	if !w.Warn(recorder, newWarnedObject("b", 1), fields) {
		t.Error("Warn() = false for another object, want true")
	}
	if n := len(recorder.Events); n != 3 {
		t.Fatalf("got %d events, want 3", n)
	}

	event := <-recorder.Events
	for _, want := range []string{"Warning", DeprecatedInlineValueReason, "will be deprecated", "plain text", "falconSecret", "spec.falcon_api.client_secret"} {
		if !strings.Contains(event, want) {
			t.Errorf("event %q does not contain %q", event, want)
		}
	}
	for _, value := range []string{"id-value", "secret-value", "0000ffff", "1111eeee", "2222dddd"} {
		if strings.Contains(event, value) {
			t.Errorf("event %q contains the value %q", event, value)
		}
	}
}

func TestDeprecationWarner_NoFieldsNoEvent(t *testing.T) {
	var w DeprecationWarner
	recorder := events.NewFakeRecorder(1)
	if w.Warn(recorder, newWarnedObject("a", 1), nil) {
		t.Error("Warn() = true without fields, want false")
	}
	if len(recorder.Events) != 0 {
		t.Error("an event was emitted without fields")
	}
}

func TestDeprecationWarner_NilRecorderStillReports(t *testing.T) {
	var w DeprecationWarner
	if !w.Warn(nil, newWarnedObject("a", 1), []string{"spec.falcon.provisioning_token"}) {
		t.Error("Warn() = false with a nil recorder, want true so the caller still logs")
	}
}

// The FalconDeployment warns about the values it passes to the FalconClusterGuard, so the FalconClusterGuard does not
// warn a second time about values the user did not write in it.
func TestDeprecationWarner_SkipsObjectsControlledByFalconDeployment(t *testing.T) {
	var w DeprecationWarner
	recorder := events.NewFakeRecorder(1)
	obj := newWarnedObject("a", 1)
	obj.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: v1alpha1.GroupVersion.String(), Kind: "FalconDeployment", Name: "fd", UID: "fd-uid", Controller: ptr.To(true),
	}}
	if w.Warn(recorder, obj, []string{"spec.falcon.provisioning_token"}) {
		t.Error("Warn() = true for an object a FalconDeployment controls, want false")
	}
	if len(recorder.Events) != 0 {
		t.Error("an event was emitted for an object a FalconDeployment controls")
	}
}
