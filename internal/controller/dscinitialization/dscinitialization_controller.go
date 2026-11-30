/*
Copyright 2023.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

    http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

// Package dscinitialization contains controller logic of CRD DSCInitialization.
package dscinitialization

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	operatorv1 "github.com/openshift/api/operator/v1"
	corev1 "k8s.io/api/core/v1"
	k8serr "k8s.io/apimachinery/pkg/api/errors"
	"k8s.io/apimachinery/pkg/api/meta"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/apis/meta/v1/unstructured"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/runtime/schema"
	"k8s.io/apimachinery/pkg/types"
	"k8s.io/client-go/tools/events"
	"k8s.io/client-go/util/retry"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/builder"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/handler"
	logf "sigs.k8s.io/controller-runtime/pkg/log"
	"sigs.k8s.io/controller-runtime/pkg/predicate"
	"sigs.k8s.io/controller-runtime/pkg/reconcile"
	"sigs.k8s.io/controller-runtime/pkg/source"

	"github.com/opendatahub-io/opendatahub-operator/v2/api/common"
	dsciv2 "github.com/opendatahub-io/opendatahub-operator/v2/api/dscinitialization/v2"
	infrav1 "github.com/opendatahub-io/opendatahub-operator/v2/api/infrastructure/v1"
	serviceApi "github.com/opendatahub-io/opendatahub-operator/v2/api/services/v1alpha1"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules"
	monitoringmodule "github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/modules/monitoring"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/services/gateway"
	"github.com/opendatahub-io/opendatahub-operator/v2/internal/controller/status"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/cluster/gvk"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/monitor"
	rp "github.com/opendatahub-io/opendatahub-operator/v2/pkg/controller/predicates/resources"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/logger"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/operatorconfig"
	"github.com/opendatahub-io/opendatahub-operator/v2/pkg/resources"
)

const (
	finalizerName = "dscinitialization.opendatahub.io/finalizer"
	fieldManager  = "dscinitialization.opendatahub.io"
)

// DSCInitializationReconciler reconciles a DSCInitialization object.
type DSCInitializationReconciler struct {
	Client           client.Client
	Scheme           *runtime.Scheme
	Recorder         events.EventRecorder
	OperatorSettings operatorconfig.OperatorSettings

	ctrl                 controller.Controller
	mgr                  ctrl.Manager
	monitoringWatchMu    sync.Mutex
	monitoringWatchAdded bool
}

type DSCInitializationCondition struct {
	Type         string
	ReadyReason  string
	ReadyMessage string
	ReadyStatus  metav1.ConditionStatus
}

func isUninstallInProgress(conditions []common.Condition) bool {
	for i := range conditions {
		condition := &conditions[i]
		if condition.Type == status.ConditionTypeReady &&
			condition.Status == metav1.ConditionFalse &&
			condition.Reason == status.UninstallInProgressReason {
			return true
		}
	}

	return false
}

// Reconcile contains controller logic specific to DSCInitialization instance updates.
func (r *DSCInitializationReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) { //nolint:funlen
	log := logf.FromContext(ctx).WithName("DSCInitialization")
	log.Info("Reconciling DSCInitialization.")

	currentOperatorRelease := cluster.GetRelease()
	// Set platform
	platform := currentOperatorRelease.Name

	instance, err := cluster.GetDSCI(ctx, r.Client)
	switch {
	case k8serr.IsNotFound(err):
		return ctrl.Result{}, nil
	case err != nil:
		log.Error(err, "Failed to retrieve resource.", "resourceKind", "DSCInitialization", "name", req.Name)

		ref := &corev1.ObjectReference{Name: req.Name, Namespace: req.Namespace}
		ref.SetGroupVersionKind(gvk.DSCInitialization)

		r.Recorder.Eventf(ref, nil, corev1.EventTypeWarning, "DSCInitializationReconcileError", "Reconcile",
			"Failed to retrieve DSCInitialization instance: %v", err)

		return ctrl.Result{}, err
	}

	if instance.Spec.DevFlags != nil {
		level := instance.Spec.DevFlags.LogLevel
		log.V(1).Info("Setting log level", "level", level)
		if err := logger.SetLevel(level); err != nil {
			log.Error(err, "Failed to set log level", "level", level)
		}
	}

	r.ensureMonitoringWatch(ctx)

	if instance.DeletionTimestamp.IsZero() {
		if !controllerutil.ContainsFinalizer(instance, finalizerName) {
			log.Info("Adding finalizer for DSCInitialization", "finalizer", finalizerName)
			controllerutil.AddFinalizer(instance, finalizerName)
			if err := r.Client.Update(ctx, instance); err != nil {
				return ctrl.Result{}, err
			}
		}
	} else {
		log.Info("Finalization DSCInitialization start deleting instance", "finalizer", finalizerName)

		err := retry.RetryOnConflict(retry.DefaultRetry, func() error {
			newInstance := &dsciv2.DSCInitialization{}
			if err := r.Client.Get(ctx, client.ObjectKeyFromObject(instance), newInstance); err != nil {
				return err
			}
			if controllerutil.ContainsFinalizer(newInstance, finalizerName) {
				controllerutil.RemoveFinalizer(newInstance, finalizerName)
				if err := r.Client.Update(ctx, newInstance); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			log.Error(err, "Failed to remove finalizer")
			return ctrl.Result{}, err
		}

		return ctrl.Result{}, nil
	}

	if isUninstallInProgress(instance.Status.Conditions) {
		return ctrl.Result{}, nil
	}

	// Start reconciling
	if instance.Status.Conditions == nil {
		reason := status.ReconcileInit
		message := "Initializing DSCInitialization resource"
		instance, err := status.UpdateWithRetry(ctx, r.Client, instance, func(saved *dsciv2.DSCInitialization) {
			status.SetProgressingCondition(&saved.Status.Conditions, reason, message)
			saved.Status.Phase = status.PhaseProgressing
			saved.Status.Release = currentOperatorRelease
		})
		if err != nil {
			log.Error(err, "Failed to add conditions to status of resource.")
			r.Recorder.Eventf(instance, nil, corev1.EventTypeWarning, "DSCInitializationReconcileError", "Reconcile",
				"%s for instance %s: %v", message, instance.Name, err)

			return reconcile.Result{}, err
		}
	}

	// upgrade case to update release version in status
	if !instance.Status.Release.Version.Equals(currentOperatorRelease.Version.Version) {
		message := "Updating DSCInitialization status"
		instance, err := status.UpdateWithRetry(ctx, r.Client, instance, func(saved *dsciv2.DSCInitialization) {
			saved.Status.Release = currentOperatorRelease
		})
		if err != nil {
			log.Error(err, "Failed to update release version for resource.")
			r.Recorder.Eventf(instance, nil, corev1.EventTypeWarning, "DSCInitializationReconcileError", "Reconcile",
				"%s for instance %s: %v", message, instance.Name, err)
			return reconcile.Result{}, err
		}
	}

	// Deal with application namespace, configmap, networpolicy etc
	if err := r.createOperatorResource(ctx, instance, platform); err != nil {
		if updateErr := r.recordOperatorResourceFailure(ctx, instance, err); updateErr != nil {
			log.Error(updateErr, "Failed to update conditions")

			r.Recorder.Eventf(instance, nil, corev1.EventTypeWarning, "DSCInitializationReconcileError", "Reconcile",
				"%s for instance %s", updateErr.Error(), instance.Name)
		}

		// no need to log error as it was already logged in createOperatorResource
		r.Recorder.Eventf(instance, nil, corev1.EventTypeWarning, "DSCInitializationReconcileError", "Reconcile",
			"failed to create operator resources for instance %s: %s", instance.Name, err.Error())

		return reconcile.Result{}, err
	}

	if platform == cluster.SelfManagedRhoai {
		if err = r.configureSegmentIO(ctx, instance); err != nil {
			return r.provisioningErrorWithGPUPrerequisite(ctx, instance, err)
		}
	}

	// Create Auth
	if err = r.CreateAuth(ctx, platform); err != nil {
		log.Info("failed to create Auth")
		return r.provisioningErrorWithGPUPrerequisite(ctx, instance, err)
	}

	// Create GatewayConfig, always have one in the cluster but up to user to config.
	if err = r.CreateGatewayConfig(ctx, instance); err != nil {
		log.Info("failed to create GatewayConfig")
		return r.provisioningErrorWithGPUPrerequisite(ctx, instance, err)
	}

	// Create default HWProfile CR
	if err = r.ManageDefaultAndCustomHWProfileCR(ctx, instance, platform); err != nil {
		log.Info("failed to manage default and custom HardwareProfile CR")
		return r.provisioningErrorWithGPUPrerequisite(ctx, instance, err)
	}

	// Create/Update Platform CR and DSCI-configured module CRs
	if err = r.reconcileDSCIModules(ctx, instance); err != nil {
		log.Error(err, "failed to reconcile DSCI-configured modules")
		return r.provisioningErrorWithGPUPrerequisite(ctx, instance, err)
	}

	// Finish reconciling. recordReady writes MonitoringReady and the GPU
	// Operator prerequisite together, and returns the GPU status so a transient
	// ClusterPolicy read can requeue.
	gpuStatus, err := r.recordReady(ctx, instance)
	if err != nil {
		log.Error(err, "failed to update status after reconciliation")
		r.Recorder.Eventf(instance, nil, corev1.EventTypeWarning, "DSCInitializationReconcileError", "Reconcile",
			"Failed to update DSCInitialization status: %v", err)
		return ctrl.Result{}, err
	}

	return requeueAfterGPUOperatorPrerequisite(gpuStatus), nil
}

func getObject(gvk schema.GroupVersionKind) client.Object {
	return resources.GvkToUnstructured(gvk)
}

// SetupWithManager sets up the controller with the Manager.
func (r *DSCInitializationReconciler) SetupWithManager(ctx context.Context, mgr ctrl.Manager) error {
	c, err := ctrl.NewControllerManagedBy(mgr).
		// add predicates prevents meaningless reconciliations from being triggered
		// not use WithEventFilter() because it conflict with secret and configmap predicate
		For(
			getObject(gvk.DSCInitialization),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{})),
		).
		Owns(
			getObject(gvk.Namespace),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.Secret),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.ConfigMap),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.NetworkPolicy),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.Role),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.RoleBinding),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.ClusterRole),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.ClusterRoleBinding),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.Deployment),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.ServiceAccount),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.Service),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.Route),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns(
			getObject(gvk.PersistentVolumeClaim),
			builder.WithPredicates(predicate.Or(predicate.GenerationChangedPredicate{}, predicate.LabelChangedPredicate{}))).
		Owns( // ensure always have default one for AcceleratorProfile/HardwareProfile blocking
			getObject(gvk.ValidatingAdmissionPolicy),
		).
		Owns( // ensure always have default one for AcceleratorProfile/HardwareProfile blocking
			getObject(gvk.ValidatingAdmissionPolicyBinding),
		).
		Owns( // ensure always have one platform's HardwareProfile in the cluster.
			getObject(gvk.HardwareProfile),
			builder.WithPredicates(rp.Deleted())).
		Watches(
			getObject(gvk.Auth),
			handler.EnqueueRequestsFromMapFunc(r.watchAuthResource),
		).
		Watches(
			getObject(gvk.GatewayConfig),
			handler.EnqueueRequestsFromMapFunc(r.watchGatewayConfigResource),
		).
		Watches( // HWP: temporary for VAP/VAPB, should be removed in v3.3.
			getObject(gvk.CustomResourceDefinition),
			handler.EnqueueRequestsFromMapFunc(r.reconcileOnCRDChange),
			builder.WithPredicates(predicate.Or(
				rp.CreatedOrUpdatedName("acceleratorprofiles.dashboard.opendatahub.io"),
				rp.CreatedOrUpdatedName("hardwareprofiles.dashboard.opendatahub.io"),
				rp.CreatedOrUpdatedName(serviceApi.MonitoringCRDName),
				// Recompute MonitoringReady when cert-manager CRDs appear or disappear,
				// so DependenciesNotReady is set and cleared without waiting for a resync.
				rp.CreatedOrUpdatedOrDeletedNamed(gvk.CertManagerIssuerCRDName),
				rp.CreatedOrUpdatedOrDeletedNamed(gvk.CertManagerCertificateCRDName),
				// Recompute the GPU Operator prerequisite when its CRD is installed or
				// removed, including when the condition is already True or False.
				rp.CreatedOrUpdatedOrDeletedNamed(gvk.GPUOperatorClusterPolicyCRDName),
			)),
		).
		Build(r)
	if err != nil {
		return err
	}

	r.ctrl = c
	r.mgr = mgr
	return nil
}

// ensureMonitoringWatch registers a watch on Monitoring CRs once the CRD
// exists. The CRD is installed by the odh-observability chart, not this
// operator, so the watch cannot be static at manager setup. Called at the
// start of each reconcile; no-ops after the watch is added.
func (r *DSCInitializationReconciler) ensureMonitoringWatch(ctx context.Context) {
	if r.ctrl == nil || r.mgr == nil {
		return
	}

	r.monitoringWatchMu.Lock()
	defer r.monitoringWatchMu.Unlock()
	if r.monitoringWatchAdded {
		return
	}

	hasCRD, err := cluster.HasCRD(ctx, r.Client, gvk.Monitoring)
	if err != nil || !hasCRD {
		return
	}

	if err := r.ctrl.Watch(source.Kind(
		r.mgr.GetCache(),
		getObject(gvk.Monitoring),
		handler.EnqueueRequestsFromMapFunc(r.watchMonitoringResource),
	)); err != nil {
		logf.Log.Error(err, "failed to watch Monitoring CR")
		return
	}
	r.monitoringWatchAdded = true
}

func (r *DSCInitializationReconciler) watchAuthResource(ctx context.Context, a client.Object) []reconcile.Request {
	log := logf.FromContext(ctx)
	instanceList := &serviceApi.AuthList{}
	if err := r.Client.List(ctx, instanceList); err != nil {
		// do not handle if cannot get list
		log.Error(err, "Failed to get AuthList", "resourceKind", "Auth")
		return nil
	}
	if len(instanceList.Items) == 0 {
		log.Info("Found no Auth instance in cluster, reconciling to recreate")

		return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: "auth"}}}
	}

	return nil
}

func (r *DSCInitializationReconciler) watchGatewayConfigResource(ctx context.Context, a client.Object) []reconcile.Request {
	log := logf.FromContext(ctx)
	instanceList := &serviceApi.GatewayConfigList{}
	if err := r.Client.List(ctx, instanceList); err != nil {
		// do not handle if cannot get list
		log.Error(err, "Failed to get GatewayConfigList", "resourceKind", "GatewayConfig")
		return nil
	}
	if len(instanceList.Items) == 0 {
		log.Info("Found no GatewayConfig instance in cluster, reconciling to recreate one")

		return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: serviceApi.GatewayConfigName}}}
	}

	return nil
}

func (r *DSCInitializationReconciler) watchMonitoringResource(ctx context.Context, _ client.Object) []reconcile.Request {
	log := logf.FromContext(ctx)
	dsci, err := cluster.GetDSCI(ctx, r.Client)
	if err != nil {
		log.V(1).Info("no DSCI found, triggering default-dsci reconciliation as fallback")
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: "default-dsci"}}}
	}

	return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: dsci.Name}}}
}

// certManagerCRDNotReadyMessage is the remediation when cert-manager CRDs are
// confirmed absent. Other CheckRequiredAPIs outcomes must not use it.
const certManagerCRDNotReadyMessage = "cert-manager is required by the monitoring stack but its CRDs " +
	"(issuers.cert-manager.io, certificates.cert-manager.io) are not installed. Install the cert-manager " +
	"Operator for Red Hat OpenShift, or set spec.monitoring.managementState to Removed."

// certManagerAPIUnservedMessage is the remediation when the CRDs exist but do
// not serve the version the monitoring chart requires.
const certManagerAPIUnservedMessage = "cert-manager CRDs are installed but do not serve the API version required " +
	"by the monitoring stack. Upgrade cert-manager so issuers.cert-manager.io and certificates.cert-manager.io " +
	"serve v1, or set spec.monitoring.managementState to Removed."

// certManagerRequiredAPIs are the cert-manager APIs the monitoring module
// declares. The DSCI condition uses the handler's list so the two cannot drift.
func certManagerRequiredAPIs() []monitor.RequiredAPI {
	return monitoringmodule.NewHandler().GetRequiredAPIs()
}

// certManagerPrerequisiteCondition maps a non-True CheckRequiredAPIs result onto
// MonitoringReady. Installation guidance is used only when a CRD is confirmed
// absent. An unserved version gets upgrade guidance. Unknown (for example a CRD
// that is not yet Established) says the APIs are not ready and keeps the check
// diagnostic.
func certManagerPrerequisiteCondition(result monitor.CheckResult) DSCInitializationCondition {
	condStatus := metav1.ConditionFalse
	msg := "cert-manager APIs required by the monitoring stack are unavailable"
	switch {
	case result.ConditionStatus() == metav1.ConditionUnknown:
		condStatus = metav1.ConditionUnknown
		msg = "cert-manager APIs required by the monitoring stack are not ready"
	case strings.Contains(result.Message, "CRD not found"):
		msg = certManagerCRDNotReadyMessage
	case strings.Contains(result.Message, "does not serve version"):
		msg = certManagerAPIUnservedMessage
	}
	if result.Message != "" {
		msg += ": " + result.Message
	}
	return DSCInitializationCondition{
		Type:         status.ConditionMonitoringReady,
		ReadyReason:  status.DependenciesNotReadyReason,
		ReadyMessage: msg,
		ReadyStatus:  condStatus,
	}
}

func (r *DSCInitializationReconciler) GetMonitoringReadyCondition(ctx context.Context, instance *dsciv2.DSCInitialization) ([]DSCInitializationCondition, error) {
	// cert-manager is a hard prerequisite for the monitoring stack: the
	// odh-observability chart (which also installs the Monitoring CRD) creates
	// cert-manager Issuer/Certificate resources, and the operator Deployment
	// mounts the Secret cert-manager issues. When cert-manager is absent the
	// chart is never deployed, so neither the Monitoring CRD nor its CR exist —
	// which would otherwise surface below as a misleading "Monitoring is not
	// enabled" (absent CR) or "initializing" (empty CR). Driven off the DSCI
	// spec rather than the CR's existence so it reports correctly on a clean
	// cluster. Report the missing prerequisite explicitly and actionably.
	if instance != nil && instance.Spec.Monitoring.ManagementState == operatorv1.Managed {
		prereq, depErr := monitor.CheckRequiredAPIs(ctx, r.Client, certManagerRequiredAPIs())
		if depErr != nil {
			return nil, fmt.Errorf("checking cert-manager prerequisite: %w", depErr)
		}
		if prereq.ConditionStatus() != metav1.ConditionTrue {
			return []DSCInitializationCondition{certManagerPrerequisiteCondition(prereq)}, nil
		}
	}

	monitoring := &unstructured.Unstructured{}
	monitoring.SetGroupVersionKind(gvk.Monitoring)
	monitoring.SetName(serviceApi.MonitoringInstanceName)
	err := r.Client.Get(ctx, client.ObjectKeyFromObject(monitoring), monitoring)
	if err != nil {
		if k8serr.IsNotFound(err) || meta.IsNoMatchError(err) {
			return []DSCInitializationCondition{{status.ConditionMonitoringReady, status.RemovedReason, "Monitoring is not enabled", metav1.ConditionFalse}}, nil
		}
		return []DSCInitializationCondition{{status.ConditionMonitoringReady, status.NotReadyReason,
			fmt.Sprintf("Failed to retrieve Monitoring CR status: %v", err), metav1.ConditionUnknown}}, nil
	}

	monitoringConditions, err := modules.ParseConditions(monitoring)
	if err != nil {
		return []DSCInitializationCondition{{status.ConditionMonitoringReady, status.NotReadyReason,
			fmt.Sprintf("Failed to parse Monitoring CR status: %v", err), metav1.ConditionUnknown}}, nil
	}

	conditions := make([]DSCInitializationCondition, 0, len(monitoringConditions)+1)

	for _, c := range monitoringConditions {
		switch c.Type {
		case status.ConditionTypeReady,
			status.ConditionTypeProvisioningSucceeded,
			status.ConditionMonitoringDependenciesReady,
			status.ConditionMonitoringStackAvailable,
			status.ConditionThanosQuerierAvailable,
			status.ConditionOpenTelemetryCollectorAvailable,
			status.ConditionTempoAvailable,
			status.ConditionPersesAvailable,
			status.ConditionAlertingAvailable,
			status.ConditionNodeMetricsEndpointAvailable,
			status.ConditionLokiStackAvailable,
			status.ConditionClusterLogForwarderAvailable,
			status.ConditionUsageLogsCollectorAvailable:
			conditions = append(conditions, DSCInitializationCondition{
				Type:         c.Type,
				ReadyReason:  c.Reason,
				ReadyMessage: c.Message,
				ReadyStatus:  c.Status,
			})
		}
	}

	if len(conditions) == 0 {
		return []DSCInitializationCondition{{status.ConditionMonitoringReady, status.NotReadyReason, "Monitoring stack is initializing", metav1.ConditionUnknown}}, nil
	}

	// MonitoringReady signals that the odh-observability operator is up and
	// reporting; the granular whitelisted conditions above carry the detail and
	// are mirrored independently (a False among them does not gate MonitoringReady,
	// matching the submodule-condition convention elsewhere).
	conditions = append(conditions, DSCInitializationCondition{
		Type:         status.ConditionMonitoringReady,
		ReadyReason:  status.ReadyReason,
		ReadyMessage: "Monitoring stack is initialized",
		ReadyStatus:  metav1.ConditionTrue,
	})

	return conditions, nil
}

// CreateGatewayConfig creates a default GatewayConfig if it doesn't exist.
// Parameters:
//   - ctx: context for the operation
//   - instance: DSCInitialization instance
//
// Returns:
//   - error: nil on success, error if GatewayConfig creation fails
func (r *DSCInitializationReconciler) CreateGatewayConfig(ctx context.Context, instance *dsciv2.DSCInitialization) error {
	gatewayConfig := &serviceApi.GatewayConfig{}
	err := r.Client.Get(ctx, client.ObjectKey{Name: serviceApi.GatewayConfigName}, gatewayConfig)
	if err == nil {
		return nil
	}

	if !k8serr.IsNotFound(err) {
		return err
	}

	// GatewayConfig CR isn't found, create default GatewayConfig CR.
	// Pick a platform-appropriate certificate type: OpenshiftDefaultIngress relies on the
	// cluster's default ingress certificate and only exists on OpenShift, so on XKS (vanilla
	// Kubernetes) default to SelfSigned, which is issued by the required cert-manager dependency.
	certType := infrav1.OpenshiftDefaultIngress
	if cluster.GetClusterInfo().Type == cluster.ClusterTypeKubernetes {
		certType = infrav1.SelfSigned
	}
	defaultGateway := &serviceApi.GatewayConfig{
		TypeMeta: metav1.TypeMeta{
			Kind:       serviceApi.GatewayConfigKind,
			APIVersion: serviceApi.GroupVersion.String(),
		},
		ObjectMeta: metav1.ObjectMeta{
			Name: serviceApi.GatewayConfigName,
		},
		Spec: serviceApi.GatewayConfigSpec{
			Certificate: &infrav1.CertificateSpec{
				Type:       certType,
				SecretName: gateway.DefaultGatewayTLSSecretName,
			},
			Cookie: serviceApi.CookieConfig{
				Expire:  metav1.Duration{Duration: 24 * time.Hour},
				Refresh: metav1.Duration{Duration: 1 * time.Hour},
			},
			AuthProxyTimeout: metav1.Duration{Duration: 5 * time.Second},
		},
	}

	// Set the DSCInitialization instance as the owner of the GatewayConfig
	if err := ctrl.SetControllerReference(instance, defaultGateway, r.Scheme); err != nil {
		return err
	}

	if err := r.Client.Create(ctx, defaultGateway); err != nil && !k8serr.IsAlreadyExists(err) {
		return err
	}
	return nil
}

// recordOperatorResourceFailure writes ReconcileFailed and the GPU condition in
// one status update. The ClusterPolicy read stays outside the conflict retry.
func (r *DSCInitializationReconciler) recordOperatorResourceFailure(ctx context.Context, instance *dsciv2.DSCInitialization, provErr error) error {
	gpuStatus, gpuReason, gpuMessage := status.GPUOperatorPrerequisite(ctx, r.Client)
	_, updateErr := status.UpdateWithRetry(ctx, r.Client, instance, func(saved *dsciv2.DSCInitialization) {
		status.SetProgressingCondition(&saved.Status.Conditions, status.ReconcileFailed, provErr.Error())
		saved.Status.Phase = status.PhaseError
		applyGPUOperatorPrerequisite(&saved.Status.Conditions, gpuStatus, gpuReason, gpuMessage)
	})
	return updateErr
}

// recordReady writes the completed DSCI status, including the GPU condition.
// The ClusterPolicy read stays outside the conflict retry. The returned status
// is the one written, so the caller can requeue a transient read.
func (r *DSCInitializationReconciler) recordReady(ctx context.Context, instance *dsciv2.DSCInitialization) (metav1.ConditionStatus, error) {
	monitoringConditions, err := r.GetMonitoringReadyCondition(ctx, instance)
	if err != nil {
		return "", fmt.Errorf("checking monitoring prerequisites: %w", err)
	}
	gpuStatus, gpuReason, gpuMessage := status.GPUOperatorPrerequisite(ctx, r.Client)
	_, err = status.UpdateWithRetry(ctx, r.Client, instance, func(saved *dsciv2.DSCInitialization) {
		status.SetCompleteCondition(&saved.Status.Conditions, status.ReconcileCompleted, status.ReconcileCompletedMessage)
		for _, c := range monitoringConditions {
			status.SetCondition(&saved.Status.Conditions, c.Type, c.ReadyReason, c.ReadyMessage, c.ReadyStatus)
		}
		applyGPUOperatorPrerequisite(&saved.Status.Conditions, gpuStatus, gpuReason, gpuMessage)
		saved.Status.Phase = status.PhaseReady
	})
	return gpuStatus, err
}

// provisioningErrorWithGPUPrerequisite records the GPU condition, then returns
// the provisioning error unchanged. Deletion and uninstall paths do not use it.
// The ClusterPolicy read happens once, outside the status retry. A failed
// condition write is logged so it does not hide the provisioning error.
func (r *DSCInitializationReconciler) provisioningErrorWithGPUPrerequisite(ctx context.Context, instance *dsciv2.DSCInitialization, provErr error) (ctrl.Result, error) {
	gpuStatus, gpuReason, gpuMessage := status.GPUOperatorPrerequisite(ctx, r.Client)
	if _, err := status.UpdateWithRetry(ctx, r.Client, instance, func(saved *dsciv2.DSCInitialization) {
		applyGPUOperatorPrerequisite(&saved.Status.Conditions, gpuStatus, gpuReason, gpuMessage)
	}); err != nil {
		logf.FromContext(ctx).Error(err, "failed to record GPU Operator prerequisite")
	}
	return ctrl.Result{}, provErr
}

// requeueAfterGPUOperatorPrerequisite delays the next DSCI reconcile when the
// ClusterPolicy lookup failed. The error stays nil so a successful status write
// is still success. Confirmed absence and a met prerequisite do not delay.
func requeueAfterGPUOperatorPrerequisite(condStatus metav1.ConditionStatus) ctrl.Result {
	if condStatus == metav1.ConditionUnknown {
		return ctrl.Result{RequeueAfter: status.GPUOperatorPrerequisiteRequeueAfter}
	}
	return ctrl.Result{}
}

// applyGPUOperatorPrerequisite records a precomputed ClusterPolicy result.
// Callers read the CRD before UpdateWithRetry so a conflict retry does not
// repeat the GET. SetCompleteCondition merges by type, so this must run in
// the same status update. A result other than True is severity Info so it
// does not surface as a degradation. True replaces the condition and clears
// any previous severity.
func applyGPUOperatorPrerequisite(conditions *[]common.Condition, condStatus metav1.ConditionStatus, reason, message string) {
	status.SetCondition(conditions, status.ConditionGPUOperatorPrerequisiteAvailable, reason, message, condStatus)

	// A missing/unknown prerequisite is informational, not an error: mark it
	// Info so it does not surface as a degradation. Mirrors the DSC path in
	// datasciencecluster_controller_actions.go.
	if condStatus != metav1.ConditionTrue {
		for i := range *conditions {
			if (*conditions)[i].Type == status.ConditionGPUOperatorPrerequisiteAvailable {
				(*conditions)[i].Severity = common.ConditionSeverityInfo
			}
		}
	}
}

// reconcileOnCRDChange maps optional CRD events to a DSCI reconcile. The
// Monitoring CRD comes from the odh-observability chart; Dashboard
// AcceleratorProfile/HWProfile CRDs come from the dashboard module (VAP/VAPB).
// The NVIDIA GPU Operator ClusterPolicy CRD updates the prerequisite condition.
// TODO: the HWP/AcceleratorProfile portion is temporary for VAP/VAPB and should be removed in v3.3.
func (r *DSCInitializationReconciler) reconcileOnCRDChange(ctx context.Context, a client.Object) []reconcile.Request {
	log := logf.FromContext(ctx)
	log.V(1).Info("optional CRD change detected, triggering DSCI reconciliation", "CRD", a.GetName())

	dsci, err := cluster.GetDSCI(ctx, r.Client)
	if err != nil {
		log.V(1).Info("no DSCI found, triggering default-dsci reconciliation as fallback")
		return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: "default-dsci"}}}
	}

	return []reconcile.Request{{NamespacedName: types.NamespacedName{Name: dsci.Name}}}
}

// reconcileDSCIModules creates/updates DSCI-owned fields on the Platform CR
// and provisions module CRs whose configuration comes from the DSCI spec
// (e.g. Monitoring). SSA apply only includes ConfigFromDSCI fields so DSC-owned
// modules are not overwritten. Platform ownership is merged separately because
// the Platform is shared with the DSC controller.
func (r *DSCInitializationReconciler) reconcileDSCIModules(ctx context.Context, instance *dsciv2.DSCInitialization) error {
	log := logf.FromContext(ctx)

	dscCtx := &modules.DSCContext{
		DSCI: instance,
	}

	platform := modules.NewPlatformCR(dscCtx, modules.ConfigFromDSCI)
	if err := resources.Apply(ctx, r.Client, platform, client.FieldOwner(fieldManager), client.ForceOwnership); err != nil {
		return fmt.Errorf("failed to apply Platform CR: %w", err)
	}
	if err := modules.EnsurePlatformOwnerReference(ctx, r.Client, instance, r.Scheme); err != nil {
		return fmt.Errorf("failed to update Platform owner reference: %w", err)
	}

	return modules.ForConfigSource(modules.ConfigFromDSCI, func(handler modules.ModuleHandler, _ bool) error {
		if !handler.IsEnabled(&platform.Spec.Modules) {
			log.V(1).Info("deleting disabled module CR", "module", handler.GetName())
			return handler.DeleteModuleCR(ctx, r.Client)
		}

		moduleCR, err := handler.BuildModuleCR(ctx, r.Client, dscCtx, nil)
		if err != nil {
			return fmt.Errorf("BuildModuleCR failed for module %s: %w", handler.GetName(), err)
		}

		if moduleCR == nil {
			return nil
		}

		if err := controllerutil.SetControllerReference(instance, moduleCR, r.Scheme); err != nil {
			return fmt.Errorf("failed to set owner reference for module %s: %w", handler.GetName(), err)
		}

		if err := resources.Apply(ctx, r.Client, moduleCR, client.FieldOwner(fieldManager), client.ForceOwnership); err != nil {
			if meta.IsNoMatchError(err) || k8serr.IsNotFound(err) {
				log.V(1).Info("module CRD not installed yet, will retry when CRD appears", "module", handler.GetName())
				return nil
			}
			return fmt.Errorf("failed to apply module CR %s: %w", handler.GetName(), err)
		}

		log.V(1).Info("provisioned DSCI-configured module CR", "module", handler.GetName())
		return nil
	})
}
