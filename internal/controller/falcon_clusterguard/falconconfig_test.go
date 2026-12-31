package controllers

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	commonctrl "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/crowdstrike/gofalcon/falcon"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

const (
	testClientID     = "test-client-id-0123456789abcdef"
	testClientSecret = "test-client-secret-0123456789abcdef0123456789"
	testToken        = "abcd1234"
)

func newFalconSecret(data map[string]string) *corev1.Secret {
	secret := &corev1.Secret{
		ObjectMeta: metav1.ObjectMeta{Name: "falcon-secret", Namespace: "falcon-secrets"},
		Data:       map[string][]byte{},
	}
	for k, v := range data {
		secret.Data[k] = []byte(v)
	}
	return secret
}

func enabledFalconSecret(secret *corev1.Secret) falconv1alpha1.FalconSecret {
	return falconv1alpha1.FalconSecret{Enabled: true, Namespace: secret.Namespace, SecretName: secret.Name}
}

func fullFalconSecret() *corev1.Secret {
	return newFalconSecret(map[string]string{
		"falcon-client-id":          testClientID,
		"falcon-client-secret":      testClientSecret,
		"falcon-cid":                firstCID,
		"falcon-provisioning-token": testToken,
	})
}

func TestLoadCredentials_ReadsEveryKeyFromFalconSecret(t *testing.T) {
	secret := fullFalconSecret()
	secret.Data["falcon-client-id"] = []byte("  " + testClientID + "\n")
	r, _ := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.FalconSecret = enabledFalconSecret(secret)
	}, secret)

	creds, err := r.loadCredentials(context.Background(), &falconv1alpha1.FalconClusterGuardSpec{FalconSecret: enabledFalconSecret(secret)})
	if err != nil {
		t.Fatal(err)
	}
	if creds.ClientID != testClientID || creds.ClientSecret != testClientSecret || creds.ProvisioningToken != testToken {
		t.Errorf("credentials = %+v, want the client id (trimmed), client secret and provisioning token from the Secret", creds)
	}
	if creds.CID == nil || *creds.CID != firstCID {
		t.Errorf("CID = %v, want %q", creds.CID, firstCID)
	}
}

// Catches: inline credentials no longer working for a resource that has not moved to falconSecret yet.
func TestLoadCredentials_DisabledFalconSecretUsesInlineValues(t *testing.T) {
	secret := fullFalconSecret()
	r, _ := newNodeSensorOnlyReconciler(t, func(*falconv1alpha1.FalconClusterGuardSpec) {}, secret)

	spec := &falconv1alpha1.FalconClusterGuardSpec{
		FalconSecret: falconv1alpha1.FalconSecret{Enabled: false, Namespace: secret.Namespace, SecretName: secret.Name},
		FalconAPI:    &falconv1alpha1.FalconClusterGuardFalconAPI{ClientId: "inline-id", ClientSecret: "inline-secret"},
		Falcon:       falconv1alpha1.FalconClusterGuardFalconSensor{PToken: "0000ffff"},
	}
	creds, err := r.loadCredentials(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	want := credentials{ClientID: "inline-id", ClientSecret: "inline-secret", ProvisioningToken: "0000ffff"}
	if creds != want {
		t.Errorf("credentials = %+v, want the inline values %+v while falconSecret is disabled", creds, want)
	}
}

// Catches: an inline value leaking through when falconSecret is enabled, which would let a stale inline token
// override the one the user rotated in the Secret.
func TestLoadCredentials_FalconSecretReplacesInlineValues(t *testing.T) {
	secret := fullFalconSecret()
	r, _ := newNodeSensorOnlyReconciler(t, func(*falconv1alpha1.FalconClusterGuardSpec) {}, secret)

	spec := &falconv1alpha1.FalconClusterGuardSpec{
		FalconSecret: enabledFalconSecret(secret),
		FalconAPI:    &falconv1alpha1.FalconClusterGuardFalconAPI{ClientId: "inline-id", ClientSecret: "inline-secret"},
		Falcon:       falconv1alpha1.FalconClusterGuardFalconSensor{PToken: "0000ffff"},
	}
	creds, err := r.loadCredentials(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if creds.ClientID != testClientID || creds.ClientSecret != testClientSecret || creds.ProvisioningToken != testToken {
		t.Errorf("credentials = %+v, want the falconSecret values over the inline ones", creds)
	}
}

func TestLoadCredentials_MissingSecretFails(t *testing.T) {
	r, _ := newNodeSensorOnlyReconciler(t, func(*falconv1alpha1.FalconClusterGuardSpec) {})
	spec := &falconv1alpha1.FalconClusterGuardSpec{
		FalconSecret: falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-secrets", SecretName: "absent"},
	}
	if _, err := r.loadCredentials(context.Background(), spec); err == nil {
		t.Error("loadCredentials() succeeded for a Secret that does not exist, want an error")
	}
}

func TestCredentials_APIConfig(t *testing.T) {
	creds := credentials{ClientID: testClientID, ClientSecret: testClientSecret}

	t.Run("uses the credentials, cloud region and host override", func(t *testing.T) {
		cfg := creds.apiConfig(&falconv1alpha1.FalconClusterGuardFalconAPI{CloudRegion: "us-2", HostOverride: "api.example.com"})
		if cfg == nil {
			t.Fatal("apiConfig() = nil, want a config")
		}
		if cfg.ClientId != testClientID || cfg.ClientSecret != testClientSecret {
			t.Errorf("ClientId/ClientSecret = %q/%q, want the Secret's values", cfg.ClientId, cfg.ClientSecret)
		}
		if cfg.Cloud != falcon.Cloud("us-2") {
			t.Errorf("Cloud = %v, want us-2", cfg.Cloud)
		}
		if cfg.Host() != "api.example.com" {
			t.Errorf("Host() = %q, want the host override api.example.com", cfg.Host())
		}
		if !strings.HasPrefix(cfg.UserAgentOverride, "falcon-operator/") {
			t.Errorf("UserAgentOverride = %q, want falcon-operator/<version>", cfg.UserAgentOverride)
		}
	})

	t.Run("works without a falcon_api section", func(t *testing.T) {
		if cfg := creds.apiConfig(nil); cfg == nil || cfg.ClientId != testClientID {
			t.Errorf("apiConfig(nil) = %+v, want a config with the Secret's client id", cfg)
		}
	})

	t.Run("is nil without a client id or secret", func(t *testing.T) {
		api := &falconv1alpha1.FalconClusterGuardFalconAPI{CloudRegion: "us-1", HostOverride: "api.example.com"}
		for name, c := range map[string]credentials{
			"none":          {},
			"id only":       {ClientID: testClientID},
			"secret only":   {ClientSecret: testClientSecret},
			"token and cid": {ProvisioningToken: testToken, CID: ptr.To(firstCID)},
		} {
			if cfg := c.apiConfig(api); cfg != nil {
				t.Errorf("%s: apiConfig() = %+v, want nil", name, cfg)
			}
		}
	})
}

func TestCredentials_SensorConfig(t *testing.T) {
	spec := falconv1alpha1.FalconClusterGuardFalconSensor{
		CID: ptr.To(secondCID), APD: ptr.To(true), APH: "proxy.example.com", APP: ptr.To(3128),
		Billing: "metered", Tags: []string{"a", "b"}, Trace: "debug",
	}

	t.Run("copies the spec and takes the provisioning token from the credentials", func(t *testing.T) {
		got := credentials{ProvisioningToken: testToken}.sensorConfig(spec)
		want := falconv1alpha1.FalconSensor{
			CID: ptr.To(secondCID), APD: ptr.To(true), APH: "proxy.example.com", APP: ptr.To(3128),
			Billing: "metered", Tags: []string{"a", "b"}, Trace: "debug", PToken: testToken,
		}
		if !equalSensor(got, want) {
			t.Errorf("sensorConfig() = %+v, want %+v", got, want)
		}
	})

	t.Run("a CID in the Secret wins over the spec", func(t *testing.T) {
		got := credentials{CID: ptr.To(firstCID)}.sensorConfig(spec)
		if got.CID == nil || *got.CID != firstCID {
			t.Errorf("CID = %v, want %q from the Secret", got.CID, firstCID)
		}
	})

	t.Run("keeps the spec CID when the Secret has none", func(t *testing.T) {
		got := credentials{ProvisioningToken: testToken}.sensorConfig(spec)
		if got.CID == nil || *got.CID != secondCID {
			t.Errorf("CID = %v, want %q from the spec", got.CID, secondCID)
		}
	})

	t.Run("no token without credentials", func(t *testing.T) {
		if got := (credentials{}).sensorConfig(spec); got.PToken != "" {
			t.Errorf("PToken = %q, want empty", got.PToken)
		}
	})
}

func TestCredentials_ComponentFalconAPI(t *testing.T) {
	creds := credentials{ClientID: testClientID, ClientSecret: testClientSecret}
	spec := &falconv1alpha1.FalconClusterGuardFalconAPI{CloudRegion: "eu-1", CID: ptr.To(secondCID), HostOverride: "api.example.com"}

	t.Run("combines the spec with the credentials", func(t *testing.T) {
		got := creds.componentFalconAPI(spec)
		if got == nil {
			t.Fatal("componentFalconAPI() = nil")
		}
		if got.CloudRegion != "eu-1" || got.HostOverride != "api.example.com" || got.ClientId != testClientID || got.ClientSecret != testClientSecret {
			t.Errorf("componentFalconAPI() = %+v", got)
		}
		if got.CID == nil || *got.CID != secondCID {
			t.Errorf("CID = %v, want %q from falcon_api", got.CID, secondCID)
		}
	})

	t.Run("a CID in the Secret wins over falcon_api", func(t *testing.T) {
		c := creds
		c.CID = ptr.To(firstCID)
		if got := c.componentFalconAPI(spec); got.CID == nil || *got.CID != firstCID {
			t.Errorf("CID = %v, want %q from the Secret", got.CID, firstCID)
		}
	})

	t.Run("does not alias the spec CID", func(t *testing.T) {
		got := creds.componentFalconAPI(spec)
		*got.CID = "changed"
		if *spec.CID != secondCID {
			t.Error("componentFalconAPI() returned a pointer into the spec")
		}
	})

	t.Run("nil when there is nothing to configure", func(t *testing.T) {
		if got := (credentials{}).componentFalconAPI(nil); got != nil {
			t.Errorf("componentFalconAPI() = %+v, want nil", got)
		}
	})

	t.Run("credentials alone are enough without a falcon_api section", func(t *testing.T) {
		if got := creds.componentFalconAPI(nil); got == nil || got.ClientId != testClientID {
			t.Errorf("componentFalconAPI() = %+v, want the Secret's client id", got)
		}
	})
}

func TestCredentials_ResolveCID(t *testing.T) {
	spec := &falconv1alpha1.FalconClusterGuardSpec{
		Falcon:    falconv1alpha1.FalconClusterGuardFalconSensor{CID: ptr.To(secondCID)},
		FalconAPI: &falconv1alpha1.FalconClusterGuardFalconAPI{CID: ptr.To("33333333333333333333333333333333-33")},
	}
	ctx := context.Background()

	if got, err := resolveCID(ctx, spec, credentials{CID: ptr.To(firstCID)}, nil); err != nil || got != firstCID {
		t.Errorf("resolveCID() = %q, %v, want the Secret's %q", got, err, firstCID)
	}
	if got, err := resolveCID(ctx, spec, credentials{}, nil); err != nil || got != secondCID {
		t.Errorf("resolveCID() = %q, %v, want falcon.cid %q", got, err, secondCID)
	}
	spec.Falcon.CID = nil
	if got, err := resolveCID(ctx, spec, credentials{}, nil); err != nil || got != "33333333333333333333333333333333-33" {
		t.Errorf("resolveCID() = %q, %v, want falcon_api.cid", got, err)
	}
	spec.FalconAPI = nil
	if _, err := resolveCID(ctx, spec, credentials{}, nil); err == nil || !strings.Contains(err.Error(), "cannot resolve CID") {
		t.Errorf("resolveCID() error = %v, want one saying the CID cannot be resolved", err)
	}
}

// A reconcile that reads the whole FalconSecret must leave none of its values on the stored object.
func TestReconcile_NeverWritesSecretsToTheFalconClusterGuard(t *testing.T) {
	secret := fullFalconSecret()
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.FalconSecret = enabledFalconSecret(secret)
		s.FalconAPI = &falconv1alpha1.FalconClusterGuardFalconAPI{CloudRegion: "us-1", HostOverride: "http://127.0.0.1:1"}
	}, secret)
	reconcileFCG(t, r, c)

	stored := &falconv1alpha1.FalconClusterGuard{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: "test-fcg"}, stored); err != nil {
		t.Fatal(err)
	}
	data, err := json.Marshal(stored)
	if err != nil {
		t.Fatal(err)
	}
	for name, value := range map[string]string{"client id": testClientID, "client secret": testClientSecret, "provisioning token": testToken} {
		if strings.Contains(string(data), value) {
			t.Errorf("the stored FalconClusterGuard contains the %s %q: %s", name, value, data)
		}
	}
}

// The credentials leave the reconciler only through the Secrets the components own.
func TestReconcile_ProvisioningTokenFromFalconSecretReachesNodeSensorSecret(t *testing.T) {
	secret := fullFalconSecret()
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.FalconSecret = enabledFalconSecret(secret)
		s.NodeSensor.Falcon = falconv1alpha1.FalconClusterGuardFalconOverrides{Trace: "debug"}
	}, secret)
	reconcileFCG(t, r, c)

	got := &corev1.Secret{}
	if err := c.Get(context.Background(), types.NamespacedName{Name: common.SensitiveSecretName(common.ClusterGuardNodeSensorConfigMapName), Namespace: cmNamespace}, got); err != nil {
		t.Fatal(err)
	}
	if v := string(got.Data["FALCONCTL_OPT_PROVISIONING_TOKEN"]); v != testToken {
		t.Errorf("node sensor Secret FALCONCTL_OPT_PROVISIONING_TOKEN = %q, want %q", v, testToken)
	}
	if sensorCID(t, c) != firstCID {
		t.Errorf("sensor CID = %q, want the Secret's %q", sensorCID(t, c), firstCID)
	}
}

// With no falcon.cid anywhere, the CID is looked up with the Secret's credentials, so the lookup is attempted
// (and fails to connect) instead of stopping at "cannot resolve CID".
func TestReconcile_LooksUpCIDWithFalconSecretCredentials(t *testing.T) {
	secret := newFalconSecret(map[string]string{"falcon-client-id": testClientID, "falcon-client-secret": testClientSecret})
	r, _ := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.FalconSecret = enabledFalconSecret(secret)
		s.FalconAPI = &falconv1alpha1.FalconClusterGuardFalconAPI{CloudRegion: "us-1", HostOverride: "http://127.0.0.1:1"}
	}, secret)

	_, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKey{Name: "test-fcg"}})
	if err == nil {
		t.Fatal("Reconcile() succeeded, want the CID lookup against the unreachable host to fail")
	}
	if strings.Contains(err.Error(), "cannot resolve CID") {
		t.Errorf("Reconcile() error = %v, want the credentials from the FalconSecret to be used for the lookup", err)
	}
}

func TestReconcile_CrowdStrikeRegistryErrorNamesOnlyFalconSecret(t *testing.T) {
	r, _ := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon.CID = ptr.To(firstCID)
		s.Registry.Type = falconv1alpha1.RegistryTypeFalconClusterGuardCrowdStrike
	})
	_, err := r.Reconcile(context.Background(), ctrl.Request{NamespacedName: client.ObjectKey{Name: "test-fcg"}})
	if err == nil {
		t.Fatal("Reconcile() succeeded, want an error")
	}
	// The inline fields still work but are no longer advertised.
	for _, hidden := range []string{"client_id", "client_secret"} {
		if strings.Contains(err.Error(), hidden) {
			t.Errorf("error %q advertises the inline field %s", err, hidden)
		}
	}
	if !strings.Contains(err.Error(), "falconSecret") {
		t.Errorf("error %q does not name falconSecret", err)
	}
}

func equalSensor(a, b falconv1alpha1.FalconSensor) bool {
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	return string(aj) == string(bj)
}

// Catches: inline credentials being written to a ConfigMap, where anyone who can read ConfigMaps in the install
// namespace would see them. They must reach the pods only through the Secrets the components own.
func TestReconcile_InlineCredentialsNeverReachAConfigMap(t *testing.T) {
	const inlineToken = "0000ffff"
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon = falconv1alpha1.FalconClusterGuardFalconSensor{CID: ptr.To(firstCID), PToken: inlineToken}
		s.FalconAPI = &falconv1alpha1.FalconClusterGuardFalconAPI{CloudRegion: "us-1", ClientId: testClientID, ClientSecret: testClientSecret}
	})
	reconcileFCG(t, r, c)

	cms := &corev1.ConfigMapList{}
	if err := c.List(context.Background(), cms); err != nil {
		t.Fatal(err)
	}
	if len(cms.Items) == 0 {
		t.Fatal("no ConfigMaps were written; the test would pass vacuously")
	}
	for _, cm := range cms.Items {
		data, _ := json.Marshal(cm.Data)
		for name, value := range map[string]string{"client id": testClientID, "client secret": testClientSecret, "provisioning token": inlineToken} {
			if strings.Contains(string(data), value) {
				t.Errorf("ConfigMap %s/%s contains the inline %s", cm.Namespace, cm.Name, name)
			}
		}
	}
	if got := string(sensorSecretData(t, c)["FALCONCTL_OPT_PROVISIONING_TOKEN"]); got != inlineToken {
		t.Errorf("node sensor Secret FALCONCTL_OPT_PROVISIONING_TOKEN = %q, want the inline token", got)
	}
}

// Catches: a user relying on inline credentials getting no notice that they are stored in plain text and will be
// deprecated, or the notice leaking the values themselves.
func TestReconcile_InlineCredentialsEmitDeprecationWarning(t *testing.T) {
	const inlineToken = "0000ffff"
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.Falcon = falconv1alpha1.FalconClusterGuardFalconSensor{CID: ptr.To(firstCID), PToken: inlineToken}
		s.FalconAPI = &falconv1alpha1.FalconClusterGuardFalconAPI{ClientId: testClientID, ClientSecret: testClientSecret}
		s.NodeSensor.Falcon.PToken = inlineToken
	})
	recorder := events.NewFakeRecorder(10)
	r.Recorder = recorder

	reconcileFCG(t, r, c)
	reconcileFCG(t, r, c)

	if n := len(recorder.Events); n != 1 {
		t.Fatalf("got %d events, want exactly one for the generation", n)
	}
	event := <-recorder.Events
	for _, want := range []string{"Warning", commonctrl.DeprecatedInlineValueReason, "will be deprecated", "falconSecret",
		"spec.falcon_api.client_id", "spec.falcon_api.client_secret", "spec.falcon.provisioning_token", "spec.nodeSensor.falcon.provisioning_token"} {
		if !strings.Contains(event, want) {
			t.Errorf("event %q does not contain %q", event, want)
		}
	}
	for _, value := range []string{testClientID, testClientSecret, inlineToken} {
		if strings.Contains(event, value) {
			t.Errorf("event %q contains a credential value", event)
		}
	}
}

func TestReconcile_FalconSecretOnlyEmitsNoDeprecationWarning(t *testing.T) {
	secret := fullFalconSecret()
	r, c := newNodeSensorOnlyReconciler(t, func(s *falconv1alpha1.FalconClusterGuardSpec) {
		s.FalconSecret = enabledFalconSecret(secret)
	}, secret)
	recorder := events.NewFakeRecorder(10)
	r.Recorder = recorder

	reconcileFCG(t, r, c)

	if n := len(recorder.Events); n != 0 {
		t.Errorf("got %d events, want none without inline credentials: %v", n, <-recorder.Events)
	}
}
