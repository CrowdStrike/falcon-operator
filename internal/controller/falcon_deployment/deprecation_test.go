package falcon

import (
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/tools/events"
)

func drainEvents(rec *events.FakeRecorder) []string {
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

func TestWarnDeprecatedFields_NamesChildSpecFields(t *testing.T) {
	const clientSecret = "fd-inline-client-secret"
	rec := events.NewFakeRecorder(10)
	r := &FalconDeploymentReconciler{Recorder: rec}
	fd := &falconv1alpha1.FalconDeployment{ObjectMeta: metav1.ObjectMeta{Name: "fd", UID: "fd-uid", Generation: 1}}
	fd.Spec.FalconAPI = &falconv1alpha1.FalconAPI{ClientId: "id", ClientSecret: clientSecret}
	fd.Spec.FalconNodeSensor.Falcon.PToken = "0123abcd"

	r.warnDeprecatedFields(fd)
	r.warnDeprecatedFields(fd)

	got := drainEvents(rec)
	if len(got) != 1 {
		t.Fatalf("events = %v, want exactly one", got)
	}
	for _, want := range []string{"Warning DeprecatedInlineSecret", "spec.falcon_api.client_secret", "spec.falconNodeSensor.falcon.provisioning_token", "falconSecret"} {
		if !strings.Contains(got[0], want) {
			t.Errorf("event %q does not contain %q", got[0], want)
		}
	}
	if strings.Contains(got[0], clientSecret) || strings.Contains(got[0], "0123abcd") {
		t.Errorf("event %q leaks a secret value", got[0])
	}
}

func TestWarnDeprecatedFields_FalconSecretOnlyNoEvent(t *testing.T) {
	rec := events.NewFakeRecorder(10)
	r := &FalconDeploymentReconciler{Recorder: rec}
	fd := &falconv1alpha1.FalconDeployment{ObjectMeta: metav1.ObjectMeta{Name: "fd", UID: "fd-uid", Generation: 1}}
	fd.Spec.FalconAPI = &falconv1alpha1.FalconAPI{CloudRegion: "us-1"}
	fd.Spec.FalconSecret = falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-secrets", SecretName: "falcon-secret"}

	r.warnDeprecatedFields(fd)

	if got := drainEvents(rec); len(got) != 0 {
		t.Errorf("events = %v, want none for a falconSecret-only FalconDeployment", got)
	}
}

func TestWarnDeprecatedFields_NilRecorder(t *testing.T) {
	fd := &falconv1alpha1.FalconDeployment{ObjectMeta: metav1.ObjectMeta{Name: "fd", UID: "fd-uid", Generation: 1}}
	fd.Spec.FalconAPI = &falconv1alpha1.FalconAPI{ClientSecret: "x"}
	(&FalconDeploymentReconciler{}).warnDeprecatedFields(fd)
}
