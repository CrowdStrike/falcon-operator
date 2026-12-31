// Package secretwatch reconciles a FalconClusterGuard when the Secret its falconSecret names changes, using a
// metadata-only cache of all Secrets, since the manager cache only holds labeled Secrets.
package secretwatch

import (
	"context"
	"fmt"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"sigs.k8s.io/controller-runtime/pkg/cache"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	"sigs.k8s.io/controller-runtime/pkg/manager"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"
)

// New returns a cache of all Secrets, added to mgr. Use it only through Source: a typed Secret read would cache every
// Secret's data. Annotations are dropped because kubectl's last-applied-configuration holds a Secret's data.
func New(mgr manager.Manager) (cache.Cache, error) {
	c, err := cache.New(mgr.GetConfig(), cache.Options{
		Scheme: mgr.GetScheme(),
		Mapper: mgr.GetRESTMapper(),
		DefaultTransform: func(obj any) (any, error) {
			if m, ok := obj.(metav1.Object); ok {
				m.SetAnnotations(nil)
				m.SetManagedFields(nil)
			}
			return obj, nil
		},
		ReaderFailOnMissingInformer: true,
	})
	if err != nil {
		return nil, fmt.Errorf("creating the Secret metadata cache: %w", err)
	}
	if err := mgr.Add(c); err != nil {
		return nil, fmt.Errorf("adding the Secret metadata cache: %w", err)
	}
	return c, nil
}

// Source returns a watch of Secret metadata from c that enqueues the requests mapFn returns.
func Source(c cache.Cache, mapFn handler.MapFunc) source.Source {
	obj := &metav1.PartialObjectMetadata{}
	obj.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("Secret"))
	return source.Kind(c, client.Object(obj), handler.EnqueueRequestsFromMapFunc(mapFn))
}

// ClusterGuards maps a Secret to the FalconClusterGuards whose falconSecret names it.
func ClusterGuards(c client.Client) handler.MapFunc {
	return func(ctx context.Context, secret client.Object) []reconcile.Request {
		var list falconv1alpha1.FalconClusterGuardList
		if err := c.List(ctx, &list); err != nil {
			return nil
		}
		var reqs []reconcile.Request
		for i := range list.Items {
			fs := list.Items[i].Spec.FalconSecret
			if fs.Enabled && fs.SecretName == secret.GetName() && fs.Namespace == secret.GetNamespace() {
				reqs = append(reqs, reconcile.Request{NamespacedName: client.ObjectKeyFromObject(&list.Items[i])})
			}
		}
		return reqs
	}
}
