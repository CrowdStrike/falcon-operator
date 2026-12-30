package secretwatch

import (
	"context"
	"path/filepath"
	"sync"
	"testing"
	"time"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	commonctrl "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/types"
	clientgoscheme "k8s.io/client-go/kubernetes/scheme"
	"k8s.io/client-go/util/workqueue"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/envtest"
	"sigs.k8s.io/controller-runtime/pkg/metrics/server"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
)

// TestWatchFiresForAnUnlabeledUserSecret runs a manager configured as the operator is, with the Secret cache limited to
// labeled Secrets, and checks that a Secret the user creates without any label still reconciles the resource that
// names it, and that the watch carries no Secret data.
func TestWatchFiresForAnUnlabeledUserSecret(t *testing.T) {
	env := &envtest.Environment{CRDDirectoryPaths: []string{filepath.Join("..", "..", "..", "config", "crd", "bases")}, ErrorIfCRDPathMissing: true}
	cfg, err := env.Start()
	require.NoError(t, err)
	t.Cleanup(func() { _ = env.Stop() })

	scheme := runtime.NewScheme()
	require.NoError(t, clientgoscheme.AddToScheme(scheme))
	require.NoError(t, falconv1alpha1.AddToScheme(scheme))

	// Exactly the operator's manager cache options: Secrets are limited to the crowdstrike.com/name=secret label.
	mgr, err := ctrl.NewManager(cfg, ctrl.Options{
		Scheme:  scheme,
		Metrics: server.Options{BindAddress: "0"},
		Cache:   cache.Options{ByObject: commonctrl.CacheObjects()},
	})
	require.NoError(t, err)

	var mu sync.Mutex
	reconciled := map[types.NamespacedName]int{}
	ctl, err := controller.NewUnmanaged("test", controller.Options{
		SkipNameValidation: ptrBool(true),
		Reconciler: reconcile.Func(func(_ context.Context, r reconcile.Request) (reconcile.Result, error) {
			mu.Lock()
			reconciled[r.NamespacedName]++
			mu.Unlock()
			return reconcile.Result{}, nil
		}),
		RateLimiter: workqueue.NewTypedItemExponentialFailureRateLimiter[reconcile.Request](time.Millisecond, time.Second),
	})
	require.NoError(t, err)

	secrets, err := New(mgr)
	require.NoError(t, err)
	require.NoError(t, ctl.Watch(Source(secrets, NodeSensors(mgr.GetClient()))))
	require.NoError(t, mgr.Add(ctl))

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	go func() { _ = mgr.Start(ctx) }()
	require.True(t, mgr.GetCache().WaitForCacheSync(ctx))

	c, err := client.New(cfg, client.Options{Scheme: scheme})
	require.NoError(t, err)
	// The user's Secret is outside the install namespace, which the operator copies the values from.
	require.NoError(t, c.Create(ctx, &corev1.Namespace{ObjectMeta: metav1.ObjectMeta{Name: "falcon-secrets"}}))
	require.NoError(t, c.Create(ctx, &falconv1alpha1.FalconNodeSensor{ObjectMeta: metav1.ObjectMeta{Name: "sensor"},
		Spec: falconv1alpha1.FalconNodeSensorSpec{InstallNamespace: "falcon-system",
			FalconSecret: falconv1alpha1.FalconSecret{Enabled: true, Namespace: "falcon-secrets", SecretName: "falcon-creds"}}}))
	want := types.NamespacedName{Name: "sensor"}
	count := func() int { mu.Lock(); defer mu.Unlock(); return reconciled[want] }

	// No label of any kind on the Secret.
	secret := &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "falcon-creds", Namespace: "falcon-secrets"},
		StringData: map[string]string{"falcon-client-id": "x", "falcon-client-secret": "y"}}
	require.NoError(t, c.Create(ctx, secret))
	assert.Eventually(t, func() bool { return count() >= 1 }, 15*time.Second, 100*time.Millisecond, "creating the Secret reconciles the resource")

	// A Secret that no resource names does not.
	before := count()
	require.NoError(t, c.Create(ctx, &corev1.Secret{ObjectMeta: metav1.ObjectMeta{Name: "unrelated", Namespace: "falcon-secrets"}}))
	time.Sleep(time.Second)
	assert.Equal(t, before, count(), "an unrelated Secret does not reconcile the resource")

	// Rotation: a write to the Secret reconciles it again.
	require.NoError(t, c.Get(ctx, client.ObjectKeyFromObject(secret), secret))
	secret.Data["falcon-client-secret"] = []byte("rotated")
	require.NoError(t, c.Update(ctx, secret))
	assert.Eventually(t, func() bool { return count() > before }, 15*time.Second, 100*time.Millisecond, "updating the Secret reconciles the resource")

	// The informer holds metadata only.
	meta := &metav1.PartialObjectMetadata{}
	meta.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Secret"))
	require.NoError(t, secrets.Get(ctx, client.ObjectKeyFromObject(secret), meta))
	assert.Equal(t, secret.Name, meta.Name)
	assert.NotEmpty(t, meta.ResourceVersion)
}

func ptrBool(b bool) *bool { return &b }
