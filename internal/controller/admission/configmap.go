package controllers

import (
	"context"
	"fmt"
	"reflect"
	"strconv"

	falconv1alpha1 "github.com/crowdstrike/falcon-operator/api/falcon/v1alpha1"
	"github.com/crowdstrike/falcon-operator/internal/controller/assets"
	k8sutils "github.com/crowdstrike/falcon-operator/internal/controller/common"
	"github.com/crowdstrike/falcon-operator/pkg/common"
	"github.com/crowdstrike/falcon-operator/pkg/falcon_api"
	"github.com/go-logr/logr"
	corev1 "k8s.io/api/core/v1"
	apierrors "k8s.io/apimachinery/pkg/api/errors"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime/schema"
	types "k8s.io/apimachinery/pkg/types"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
)

func (r *FalconAdmissionReconciler) reconcileRegistryCABundleConfigMap(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) (bool, error) {
	return r.reconcileGenericConfigMap(falconAdmission.Name+"-registry-certs", r.newCABundleConfigMap, ctx, req, log, falconAdmission)
}

func (r *FalconAdmissionReconciler) reconcileConfigMap(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) (bool, error) {
	return r.reconcileGenericConfigMap(falconAdmission.Name+"-config", r.newConfigMap, ctx, req, log, falconAdmission)
}

func (r *FalconAdmissionReconciler) reconcileGenericConfigMap(name string, genFunc func(context.Context, string, *falconv1alpha1.FalconAdmission) (*corev1.ConfigMap, error), ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) (bool, error) {
	cm, err := genFunc(ctx, name, falconAdmission)
	if err != nil {
		return false, err
	}

	existingCM := &corev1.ConfigMap{}
	err = common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: name, Namespace: falconAdmission.Spec.InstallNamespace}, existingCM)

	if err != nil && apierrors.IsNotFound(err) {
		err = k8sutils.Create(r.Client, r.Scheme, ctx, req, log, falconAdmission, &falconAdmission.Status, cm)
		if err != nil {
			return false, err
		}

		return false, nil
	} else if err != nil {
		log.Error(err, "Failed to get FalconAdmission ConfigMap")
		return false, err
	}

	// TODO: Remove this check once we confirm SetGroupVersionKind before update is sufficient
	if !isOwnedByKacController(existingCM) {
		existingCM.TypeMeta = metav1.TypeMeta{
			APIVersion: corev1.SchemeGroupVersion.String(),
			Kind:       "ConfigMap",
		}
	}

	if !reflect.DeepEqual(cm.Data, existingCM.Data) {
		existingCM.Data = cm.Data
		existingCM.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("ConfigMap"))
		if err := k8sutils.Update(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, existingCM); err != nil {
			return false, err
		}
		return true, nil
	}

	return false, nil
}

func (r *FalconAdmissionReconciler) newCABundleConfigMap(ctx context.Context, name string, falconAdmission *falconv1alpha1.FalconAdmission) (*corev1.ConfigMap, error) {
	data := make(map[string]string)
	if falconAdmission.Spec.Registry.TLS.CACertificate != "" {
		data["tls.crt"] = string(common.DecodeBase64Interface(falconAdmission.Spec.Registry.TLS.CACertificate))

		return assets.SensorConfigMap(name, falconAdmission.Spec.InstallNamespace, common.FalconSidecarSensor, data), nil
	}
	return &corev1.ConfigMap{}, fmt.Errorf("unable to determine contents of Registry TLS CACertificate attribute")
}

// sensitiveData returns the sensitive keys of the sensor configuration, which are kept in a Secret rather than the ConfigMap.
func (r *FalconAdmissionReconciler) sensitiveData(falconAdmission *falconv1alpha1.FalconAdmission) map[string][]byte {
	return common.SplitSensitiveEnv(common.MakeSensorEnvMap(falconAdmission.Spec.Falcon))
}

// reconcileSensitiveSecret syncs the Secret holding the sensitive keys of the ConfigMap. It reports whether the data of
// an existing Secret changed, so the pods can be restarted to load it.
func (r *FalconAdmissionReconciler) reconcileSensitiveSecret(ctx context.Context, falconAdmission *falconv1alpha1.FalconAdmission) (bool, error) {
	cmName := falconAdmission.Name + "-config"
	data := r.sensitiveData(falconAdmission)

	existing := &corev1.Secret{}
	err := common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: common.SensitiveSecretName(cmName), Namespace: falconAdmission.Spec.InstallNamespace}, existing)
	if err != nil && !apierrors.IsNotFound(err) {
		return false, err
	}
	// A new Secret is not a change to running pods; only an existing Secret whose data differs is.
	changed := err == nil && !(len(existing.Data) == 0 && len(data) == 0) && !reflect.DeepEqual(existing.Data, data)

	_, err = k8sutils.SyncSensitiveSecret(ctx, r.Client, r.Reader, r.Scheme, falconAdmission, cmName, falconAdmission.Spec.InstallNamespace, common.FalconAdmissionController, data)
	return changed, err
}

func (r *FalconAdmissionReconciler) newConfigMap(ctx context.Context, name string, falconAdmission *falconv1alpha1.FalconAdmission) (*corev1.ConfigMap, error) {
	var err error
	data := common.MakeSensorEnvMap(falconAdmission.Spec.Falcon)
	common.SplitSensitiveEnv(data)
	admissionControlEnabled := falconAdmission.GetAdmissionControlEnabled()

	data["__CS_SNAPSHOTS_ENABLED"] = strconv.FormatBool(falconAdmission.Spec.AdmissionConfig.GetSnapshotsEnabled())
	data["__CS_SNAPSHOT_INTERVAL"] = falconAdmission.Spec.AdmissionConfig.GetSnapshotsInterval().String()
	data["__CS_WATCH_EVENTS_ENABLED"] = strconv.FormatBool(falconAdmission.Spec.AdmissionConfig.GetWatcherEnabled())
	data["__CS_VISIBILITY_CONFIGMAPS_ENABLED"] = strconv.FormatBool(falconAdmission.Spec.AdmissionConfig.GetConfigMapWatcherEnabled())

	cid := ""
	if falconAdmission.Spec.Falcon.CID != nil {
		cid = *falconAdmission.Spec.Falcon.CID
	}

	if cid == "" && falconAdmission.Spec.FalconAPI != nil {
		cid, err = falcon_api.FalconCID(ctx, falconAdmission.Spec.FalconAPI.CID, falconAdmission.Spec.FalconAPI.ApiConfig())
		if err != nil {
			return &corev1.ConfigMap{}, err
		}
	}
	data["FALCONCTL_OPT_CID"] = cid
	data["__CS_ADMISSION_CONTROL_ENABLED"] = strconv.FormatBool(admissionControlEnabled)

	return assets.SensorConfigMap(name, falconAdmission.Spec.InstallNamespace, common.FalconAdmissionController, data), nil
}

func (r *FalconAdmissionReconciler) reconcileClusterNameConfigMap(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) (bool, error) {
	if falconAdmission.Spec.ClusterName == nil {
		changed, err := r.removeClusterNameConfigMapData(ctx, req, log, falconAdmission)
		return changed, err
	}
	return r.reconcileGenericConfigMap(common.FalconAdmissionClusterNameConfigMapName, r.newClusterNameConfigMap, ctx, req, log, falconAdmission)
}

func (r *FalconAdmissionReconciler) newClusterNameConfigMap(ctx context.Context, name string, falconAdmission *falconv1alpha1.FalconAdmission) (*corev1.ConfigMap, error) {
	return assets.SensorConfigMap(name, falconAdmission.Spec.InstallNamespace, common.FalconAdmissionController, map[string]string{"ClusterName": *falconAdmission.Spec.ClusterName}), nil
}

func (r *FalconAdmissionReconciler) removeClusterNameConfigMapData(ctx context.Context, req ctrl.Request, log logr.Logger, falconAdmission *falconv1alpha1.FalconAdmission) (bool, error) {
	existingCM := &corev1.ConfigMap{}
	err := common.GetNamespacedObject(ctx, r.Client, r.Reader, types.NamespacedName{Name: common.FalconAdmissionClusterNameConfigMapName, Namespace: falconAdmission.Spec.InstallNamespace}, existingCM)
	if err != nil {
		return false, nil
	}

	if !isOwnedByKacController(existingCM) {
		if _, exists := existingCM.Data["ClusterName"]; exists {
			delete(existingCM.Data, "ClusterName")
			existingCM.SetGroupVersionKind(corev1.SchemeGroupVersion.WithKind("ConfigMap"))
			if err := k8sutils.Update(r.Client, ctx, req, log, falconAdmission, &falconAdmission.Status, existingCM); err != nil {
				return false, err
			}
			return true, nil
		}
	}

	return false, nil
}

func isOwnedByKacController(obj client.Object) bool {
	gvk := schema.GroupVersionKind{
		Group:   "falcon.crowdstrike.com",
		Version: "v1alpha1",
		Kind:    "FalconAdmission",
	}

	for _, ref := range obj.GetOwnerReferences() {
		if ref.APIVersion == gvk.GroupVersion().String() &&
			ref.Kind == gvk.Kind &&
			ref.Controller != nil && *ref.Controller {
			return true
		}
	}
	return false
}
