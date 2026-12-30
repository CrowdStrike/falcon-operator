package common

import (
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
)

const (
	testClientSecret = "super-secret-client-value"
	testToken        = "0123abcd"
)

func deprecationTestSensor(generation int64) *falconv1alpha1.FalconNodeSensor {
	return &falconv1alpha1.FalconNodeSensor{
		ObjectMeta: metav1.ObjectMeta{Name: "sensor", UID: types.UID("uid-1"), Generation: generation},
	}
}

// drain returns every event currently buffered on the fake recorder.
func drain(rec *events.FakeRecorder) []string {
	var got []string
	for {
		select {
		case e := <-rec.Events:
			got = append(got, e)
		default:
			return got
		}
	}
}

func TestInlineSecretFields(t *testing.T) {
	tests := []struct {
		name   string
		api    *falconv1alpha1.FalconAPI
		sensor *falconv1alpha1.FalconSensor
		want   []string
	}{
		{name: "nothing set", api: &falconv1alpha1.FalconAPI{CloudRegion: "us-1"}, sensor: &falconv1alpha1.FalconSensor{}},
		{name: "nil inputs"},
		{
			name: "client id and secret",
			api:  &falconv1alpha1.FalconAPI{ClientId: "id", ClientSecret: testClientSecret},
			want: []string{"spec.falcon_api.client_id", "spec.falcon_api.client_secret"},
		},
		{
			name:   "provisioning token",
			sensor: &falconv1alpha1.FalconSensor{PToken: testToken},
			want:   []string{"spec.falcon.provisioning_token"},
		},
		{
			name:   "all",
			api:    &falconv1alpha1.FalconAPI{ClientId: "id", ClientSecret: testClientSecret},
			sensor: &falconv1alpha1.FalconSensor{PToken: testToken},
			want:   []string{"spec.falcon_api.client_id", "spec.falcon_api.client_secret", "spec.falcon.provisioning_token"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := InlineSecretFields(tt.api, tt.sensor)
			if strings.Join(got, ",") != strings.Join(tt.want, ",") {
				t.Errorf("InlineSecretFields() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestAITapInlineSecretFields(t *testing.T) {
	if got := AITapInlineSecretFields(falconv1alpha1.AITapSpec{UseExistingSecret: true}); len(got) != 0 {
		t.Errorf("AITapInlineSecretFields() with no token = %v, want none", got)
	}
	got := AITapInlineSecretFields(falconv1alpha1.AITapSpec{AidrCollectorApiToken: testToken})
	if len(got) != 1 || got[0] != "spec.injector.aitap.aidrCollectorApiToken" {
		t.Errorf("AITapInlineSecretFields() = %v, want the aidrCollectorApiToken path", got)
	}
}

func TestDeprecationWarner_WarnsOnceNamingFieldsWithoutValues(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	var w DeprecationWarner
	obj := deprecationTestSensor(1)
	fields := InlineSecretFields(&falconv1alpha1.FalconAPI{ClientId: "id", ClientSecret: testClientSecret}, &falconv1alpha1.FalconSensor{PToken: testToken})

	w.Warn(rec, obj, fields)

	got := drain(rec)
	if len(got) != 1 {
		t.Fatalf("got %d events, want exactly 1: %v", len(got), got)
	}
	for _, want := range []string{"Warning", DeprecatedInlineValueReason, "spec.falcon_api.client_secret", "spec.falcon.provisioning_token", "falconSecret"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("event %q does not contain %q", got[0], want)
		}
	}
	if want := "will be deprecated in an upcoming release; use falconSecret instead"; !strings.Contains(got[0], want) {
		t.Errorf("event %q does not contain %q", got[0], want)
	}
	for _, leaked := range []string{testClientSecret, testToken} {
		if strings.Contains(got[0], leaked) {
			t.Errorf("event %q leaks secret value %q", got[0], leaked)
		}
	}
	if strings.Contains(got[0], "useExistingSecret") {
		t.Errorf("event %q advises useExistingSecret but no AI-DR token is set", got[0])
	}
}

func TestDeprecationWarner_AIDRTokenAdvisesUseExistingSecret(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	var w DeprecationWarner

	w.Warn(rec, deprecationTestSensor(1), []string{"spec.injector.aitap.aidrCollectorApiToken"})

	got := drain(rec)
	if len(got) != 1 {
		t.Fatalf("got %d events, want 1: %v", len(got), got)
	}
	for _, want := range []string{"spec.injector.aitap.aidrCollectorApiToken", "useExistingSecret"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("event %q does not contain %q", got[0], want)
		}
	}
	if strings.Contains(got[0], "falconSecret") {
		t.Errorf("event %q advises falconSecret for the AI-DR token", got[0])
	}
}

func TestDeprecationWarner_NoFieldsNoEvent(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	var w DeprecationWarner

	w.Warn(rec, deprecationTestSensor(1), nil)

	if got := drain(rec); len(got) != 0 {
		t.Errorf("got events %v for an object without inline secrets, want none", got)
	}
}

func TestDeprecationWarner_SameGenerationWarnsOnce(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	var w DeprecationWarner
	fields := []string{"spec.falcon_api.client_secret"}

	w.Warn(rec, deprecationTestSensor(3), fields)
	w.Warn(rec, deprecationTestSensor(3), fields)

	if got := drain(rec); len(got) != 1 {
		t.Errorf("got %d events for two reconciles of the same generation, want 1: %v", len(got), got)
	}
}

func TestDeprecationWarner_NewGenerationWarnsAgain(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	var w DeprecationWarner
	fields := []string{"spec.falcon_api.client_secret"}

	w.Warn(rec, deprecationTestSensor(3), fields)
	w.Warn(rec, deprecationTestSensor(4), fields)

	if got := drain(rec); len(got) != 2 {
		t.Errorf("got %d events across two generations, want 2: %v", len(got), got)
	}
}

func TestDeprecationWarner_TracksObjectsByUID(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	var w DeprecationWarner
	fields := []string{"spec.falcon_api.client_secret"}
	other := deprecationTestSensor(1)
	other.UID = "uid-2"

	w.Warn(rec, deprecationTestSensor(1), fields)
	w.Warn(rec, other, fields)

	if got := drain(rec); len(got) != 2 {
		t.Errorf("got %d events for two distinct objects at the same generation, want 2: %v", len(got), got)
	}
}

func TestDeprecationWarner_NilRecorderDoesNotPanic(t *testing.T) {
	var w DeprecationWarner
	w.Warn(nil, deprecationTestSensor(1), []string{"spec.falcon_api.client_secret"})
}

func TestDeprecationWarner_SkipsObjectsControlledByFalconDeployment(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	var w DeprecationWarner
	obj := deprecationTestSensor(1)
	obj.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: falconv1alpha1.GroupVersion.String(),
		Kind:       "FalconDeployment",
		Name:       "deployment",
		UID:        "owner-uid",
		Controller: ptr.To(true),
	}}

	w.Warn(rec, obj, []string{"spec.falcon_api.client_secret"})

	if got := drain(rec); len(got) != 0 {
		t.Errorf("got events %v for a FalconDeployment-owned object, want none", got)
	}
}

func TestDeprecationWarner_WarnsWhenControlledBySomethingElse(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	var w DeprecationWarner
	obj := deprecationTestSensor(1)
	obj.OwnerReferences = []metav1.OwnerReference{{
		APIVersion: "example.com/v1",
		Kind:       "FalconDeployment",
		Name:       "impostor",
		UID:        "owner-uid",
		Controller: ptr.To(true),
	}}

	w.Warn(rec, obj, []string{"spec.falcon_api.client_secret"})

	if got := drain(rec); len(got) != 1 {
		t.Errorf("got %d events for an object controlled by a foreign FalconDeployment kind, want 1: %v", len(got), got)
	}
}

func TestFalconDeploymentInlineSecretFields(t *testing.T) {
	t.Run("none set", func(t *testing.T) {
		if got := FalconDeploymentInlineSecretFields(&falconv1alpha1.FalconDeploymentSpec{}); len(got) != 0 {
			t.Errorf("FalconDeploymentInlineSecretFields() = %v, want none", got)
		}
	})

	t.Run("every location is named with its full path", func(t *testing.T) {
		api := &falconv1alpha1.FalconAPI{ClientId: "id", ClientSecret: testClientSecret}
		spec := &falconv1alpha1.FalconDeploymentSpec{FalconAPI: api}
		spec.FalconAdmission.FalconAPI = api
		spec.FalconAdmission.Falcon.PToken = testToken
		spec.FalconNodeSensor.FalconAPI = api
		spec.FalconNodeSensor.Falcon.PToken = testToken
		spec.FalconImageAnalyzer.FalconAPI = api
		spec.FalconContainerSensor.FalconAPI = api
		spec.FalconContainerSensor.Falcon.PToken = testToken
		spec.FalconContainerSensor.Injector.AITap.AidrCollectorApiToken = "aidr-token"

		want := []string{
			"spec.falcon_api.client_id",
			"spec.falcon_api.client_secret",
			"spec.falconAdmission.falcon_api.client_id",
			"spec.falconAdmission.falcon_api.client_secret",
			"spec.falconAdmission.falcon.provisioning_token",
			"spec.falconNodeSensor.falcon_api.client_id",
			"spec.falconNodeSensor.falcon_api.client_secret",
			"spec.falconNodeSensor.falcon.provisioning_token",
			"spec.falconImageAnalyzer.falcon_api.client_id",
			"spec.falconImageAnalyzer.falcon_api.client_secret",
			"spec.falconContainerSensor.falcon_api.client_id",
			"spec.falconContainerSensor.falcon_api.client_secret",
			"spec.falconContainerSensor.falcon.provisioning_token",
			"spec.falconContainerSensor.injector.aitap.aidrCollectorApiToken",
		}
		got := FalconDeploymentInlineSecretFields(spec)
		if strings.Join(got, "\n") != strings.Join(want, "\n") {
			t.Errorf("FalconDeploymentInlineSecretFields() =\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		for _, f := range got {
			if strings.Contains(f, testClientSecret) || strings.Contains(f, testToken) {
				t.Errorf("field %q contains a secret value", f)
			}
		}
	})
}

func TestDeprecationWarner_FalconDeploymentAITapPathAdvisesUseExistingSecret(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	fd := &falconv1alpha1.FalconDeployment{ObjectMeta: metav1.ObjectMeta{Name: "fd", UID: "fd-uid", Generation: 1}}

	var w DeprecationWarner
	w.Warn(rec, fd, []string{"spec.falconContainerSensor.injector.aitap.aidrCollectorApiToken"})

	got := drain(rec)
	if len(got) != 1 || !strings.Contains(got[0], "aitap.useExistingSecret") || strings.Contains(got[0], "use falconSecret") {
		t.Errorf("events = %v, want one advising aitap.useExistingSecret only", got)
	}
}
