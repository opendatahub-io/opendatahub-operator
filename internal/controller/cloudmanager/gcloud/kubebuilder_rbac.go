package gcloud

// +kubebuilder:rbac:groups=infrastructure.opendatahub.io,resources=googlekubernetesengines,verbs=get;list;watch;create;update;patch;delete
// +kubebuilder:rbac:groups=infrastructure.opendatahub.io,resources=googlekubernetesengines/status,verbs=get;update;patch
// +kubebuilder:rbac:groups=infrastructure.opendatahub.io,resources=googlekubernetesengines/finalizers,verbs=update
