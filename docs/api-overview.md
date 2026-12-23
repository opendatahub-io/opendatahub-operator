# API Reference

## Packages
- [components.platform.opendatahub.io/v1alpha1](#componentsplatformopendatahubiov1alpha1)
- [config.opendatahub.io/v1alpha1](#configopendatahubiov1alpha1)
- [config.opendatahub.io/v1alpha2](#configopendatahubiov1alpha2)
- [datasciencecluster.opendatahub.io/v2](#datascienceclusteropendatahubiov2)
- [datasciencecluster.opendatahub.io/v3](#datascienceclusteropendatahubiov3)
- [dscinitialization.opendatahub.io/v1](#dscinitializationopendatahubiov1)
- [dscinitialization.opendatahub.io/v2](#dscinitializationopendatahubiov2)
- [infrastructure.opendatahub.io/v1](#infrastructureopendatahubiov1)
- [infrastructure.opendatahub.io/v1alpha1](#infrastructureopendatahubiov1alpha1)
- [services.platform.opendatahub.io/v1alpha1](#servicesplatformopendatahubiov1alpha1)


## components.platform.opendatahub.io/v1alpha1

Package v1 contains API Schema definitions for the components v1 API group

### Resource Types
- [Kueue](#kueue)



#### AIGatewayAIGridSpec



AIGatewayAIGridSpec configures the AI Grid lifecycle: the grid CRDs and the grid operator.



_Appears in:_
- [AIGatewayCommonSpec](#aigatewaycommonspec)
- [DSCAIGateway](#dscaigateway)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ |  |  | Enum: [Managed Removed] <br /> |


#### AIGatewayBatchGatewaySpec



AIGatewayBatchGatewaySpec configures the batch-gateway operator lifecycle.



_Appears in:_
- [AIGatewayCommonSpec](#aigatewaycommonspec)
- [DSCAIGateway](#dscaigateway)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ |  |  | Enum: [Managed Removed] <br /> |


#### AIGatewayCommonSpec



AIGatewayCommonSpec defines the user-facing configuration for AIGateway,
shared between DSC and the AIGateway CR.



_Appears in:_
- [DSCAIGateway](#dscaigateway)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `modelsAsAService` _[DSCModelsAsServiceSpec](#dscmodelsasservicespec)_ | ModelsAsAService controls the Models as a Service sub-component.<br />Note: the field uses "AsA" (modelsAsAService) intentionally — this matches the<br />ai-gateway-operator CRD field name (spec.modelsAsAService). The type name<br />DSCModelsAsServiceSpec is shared with the deprecated kserve.modelsAsService field<br />and predates the rename; the JSON tag is the authoritative API surface. |  |  |
| `batchGateway` _[AIGatewayBatchGatewaySpec](#aigatewaybatchgatewayspec)_ | BatchGateway controls the batch-gateway operator sub-component. |  |  |
| `aiGrid` _[AIGatewayAIGridSpec](#aigatewayaigridspec)_ | AIGrid controls the AI Grid sub-component. |  |  |


#### AIGatewayCommonStatus







_Appears in:_
- [DSCAIGatewayStatus](#dscaigatewaystatus)



#### AIHubCommonSpec



AIHubCommonSpec defines the public v3 AI Hub configuration.



_Appears in:_
- [DSCAIHub](#dscaihub)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `instancesNamespace` _string_ | Namespace for AI Hub registries and the model catalog service.<br />Defaults to "odh-model-registries" when omitted, or when empty and Managed.<br />It may equal the platform applications namespace. A non-empty namespace<br />cannot change while AI Hub remains Managed; set Removed before changing it. | odh-model-registries | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |


#### AIHubCommonStatus



AIHubCommonStatus defines the observed state shared by the public v3 AI Hub
component.



_Appears in:_
- [DSCAIHubStatus](#dscaihubstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `instancesNamespace` _string_ | Effective namespace projected into the AI Hub module CR; empty when Removed. |  |  |


#### ArgoWorkflowsControllersSpec







_Appears in:_
- [DSCDataSciencePipelines](#dscdatasciencepipelines)
- [DataSciencePipelinesCommonSpec](#datasciencepipelinescommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the bundled Argo Workflows controllers.<br />              It will only upgrade the Argo Workflows controllers if it is safe to do so. This is the default<br />              behavior.<br />- "Removed" : the operator is not managing the bundled Argo Workflows controllers and will not install it.<br />              If it is installed, the operator will remove it but will not remove other Argo Workflows<br />              installations. | Managed | Enum: [Managed Removed] <br /> |


#### AuditProfile

_Underlying type:_ _string_

AuditProfile selects the audit logging profile for InferenceService and
LLMInferenceService traffic.

_Validation:_
- MaxLength: 8

_Appears in:_
- [DSCKserve](#dsckserve)
- [KserveCommonSpec](#kservecommonspec)

| Field | Description |
| --- | --- |
| `Removed` | AuditProfileRemoved disables audit events.<br /> |
| `Metadata` | AuditProfileMetadata records request and response metadata without bodies.<br /> |


#### ConfidentialContainersConfig



ConfidentialContainersConfig supplies installation defaults for confidential
model serving. Storage is supplied separately through each model's PVC.



_Appears in:_
- [DSCKserve](#dsckserve)
- [KserveCommonSpec](#kservecommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `luksResourceId` _string_ | LUKSResourceID identifies the disk passphrase in Trustee/KBS, not the<br />passphrase itself. It must match the key used to encrypt the supplied disk.<br />A service's format-disk LUKS_RESOURCE_ID environment variable overrides it.<br />Repository, type, and tag path segments must not be "." or "..". | kbs:///default/kserve-luks-password/key | MaxLength: 2048 <br />Pattern: `^kbs:///[^/\s?#]+/[^/\s?#]+/[^/\s?#]+$` <br /> |
| `initData` _string_ | InitData is gzip-compressed, base64-encoded initdata.toml for the confidential<br />guest. A model's explicit cc_init_data annotation overrides this default.<br />When empty, the runtime's global init data is used. |  | MaxLength: 8192 <br /> |


#### DSCAIGateway



DSCAIGateway contains all the configuration exposed in DSC instance for AIGateway component.



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `modelsAsAService` _[DSCModelsAsServiceSpec](#dscmodelsasservicespec)_ | ModelsAsAService controls the Models as a Service sub-component.<br />Note: the field uses "AsA" (modelsAsAService) intentionally — this matches the<br />ai-gateway-operator CRD field name (spec.modelsAsAService). The type name<br />DSCModelsAsServiceSpec is shared with the deprecated kserve.modelsAsService field<br />and predates the rename; the JSON tag is the authoritative API surface. |  |  |
| `batchGateway` _[AIGatewayBatchGatewaySpec](#aigatewaybatchgatewayspec)_ | BatchGateway controls the batch-gateway operator sub-component. |  |  |
| `aiGrid` _[AIGatewayAIGridSpec](#aigatewayaigridspec)_ | AIGrid controls the AI Grid sub-component. |  |  |


#### DSCAIGatewayStatus



DSCAIGatewayStatus struct holds the status for the AIGateway component exposed in the DSC.



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCAIGridStatus



DSCAIGridStatus contains the observed state of the AIGrid submodule exposed
in the DSC instance.



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCAIHub



DSCAIHub contains the public v3 AI Hub configuration exposed in the DSC.



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `instancesNamespace` _string_ | Namespace for AI Hub registries and the model catalog service.<br />Defaults to "odh-model-registries" when omitted, or when empty and Managed.<br />It may equal the platform applications namespace. A non-empty namespace<br />cannot change while AI Hub remains Managed; set Removed before changing it. | odh-model-registries | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |


#### DSCAIHubStatus



DSCAIHubStatus contains the public v3 AI Hub status exposed in the DSC.



_Appears in:_
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCBatchGatewayStatus



DSCBatchGatewayStatus contains the observed state of the BatchGateway
submodule exposed in the DSC instance.



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCDashboard



DSCDashboard contains the v3 Dashboard configuration exposed in a DSC.



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `standard` _[DashboardStandardSpec](#dashboardstandardspec)_ | Standard controls the core Dashboard. |  |  |
| `maasPortal` _[DashboardMaaSPortalSpec](#dashboardmaasportalspec)_ | MaaSPortal controls the MaaS Consumer Portal independently of the core Dashboard. |  |  |


#### DSCDashboardStatus



DSCDashboardStatus contains the observed state of the Dashboard exposed in the DSC instance



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCDashboardV2



DSCDashboardV2 contains the legacy v2 Dashboard configuration exposed in a DSC.



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `maasConsumerPortal` _[MaaSConsumerPortalSpec](#maasconsumerportalspec)_ | MaaSConsumerPortal controls the MaaS Consumer Portal submodule, shipped in<br />the dashboard-operator. It is managed independently of the core Dashboard. |  |  |


#### DSCData



DSCData defines the independent data-related component configurations
exposed in the v3 DSC.



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `featureStore` _[DSCFeatureStore](#dscfeaturestore)_ |  |  |  |
| `dataRegistry` _[DSCDataRegistry](#dscdataregistry)_ |  |  |  |
| `dataConnectHub` _[DSCDataConnectHub](#dscdataconnecthub)_ | DataConnectHub is installed by the existing Data module operator. An<br />omitted managementState is treated as Removed. |  |  |


#### DSCDataConnectHub



DSCDataConnectHub configures DCH within the shared Data module.



_Appears in:_
- [DSCData](#dscdata)
- [DSCDataV2](#dscdatav2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `namespace` _string_ | Namespace contains the DCH services, not the module/controller.<br />Defaults to "odh-dch-infra" when omitted, or when empty and Managed.<br />A non-empty namespace cannot change while DCH remains Managed;<br />set Removed before changing it. | odh-dch-infra | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |
| `gateway` _[DataConnectHubGateway](#dataconnecthubgateway)_ | Gateway overrides the platform-discovered Gateway. |  |  |
| `tokenReviewAudiences` _string array_ | TokenReviewAudiences overrides platform-discovered service-account audiences.<br />Omitted or empty means use platform discovery. |  | MaxItems: 32 <br />items:MaxLength: 256 <br />items:MinLength: 1 <br /> |


#### DSCDataRegistry



DSCDataRegistry defines the Data Registry configuration exposed in a DSC.



_Appears in:_
- [DSCData](#dscdata)
- [DSCFeastOperator](#dscfeastoperator)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCDataSciencePipelines



DSCDataSciencePipelines contains all the configuration exposed in DSC instance for DataSciencePipelines component



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `argoWorkflowsControllers` _[ArgoWorkflowsControllersSpec](#argoworkflowscontrollersspec)_ |  |  |  |


#### DSCDataSciencePipelinesStatus



DSCDataSciencePipelinesStatus contains the observed state of the DataSciencePipelines exposed in the DSC instance



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCDataStatus



DSCDataStatus contains the public v3 Data status exposed in the DSC.



_Appears in:_
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCDataV2



DSCDataV2 exposes DCH at the same components.data.dataConnectHub path as v3.
Feature Store and Data Registry retain their existing v2 configuration under
components.feastoperator; they are not duplicated in this compatibility stanza.



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `dataConnectHub` _[DSCDataConnectHub](#dscdataconnecthub)_ | DataConnectHub configures DCH within the shared Data module. An omitted<br />managementState is treated as Removed. |  |  |


#### DSCDatabaseService



DSCDatabaseService is the configuration exposed on DataScienceCluster.



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCDatabaseServiceStatus



DSCDatabaseServiceStatus is the observed state exposed on DataScienceCluster.



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCFeastOperator



DSCFeastOperator defines the configuration exposed in the DSC instance for FeastOperator



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `dataRegistry` _[DSCDataRegistry](#dscdataregistry)_ | DataRegistry configures the independent Data Registry lifecycle in the<br />legacy v2 layout. |  |  |


#### DSCFeastOperatorStatus



DSCFeastOperatorStatus struct holds the status for the FeastOperator component exposed in the DSC



_Appears in:_
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCFeatureStore



DSCFeatureStore defines the Feature Store configuration exposed in a DSC.



_Appears in:_
- [DSCData](#dscdata)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCKserve



DSCKserve contains the current KServe configuration exposed in DSC.



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `rawDeploymentServiceConfig` _[RawServiceConfig](#rawserviceconfig)_ | Configures the type of service that is created for InferenceServices using RawDeployment.<br />The values for RawDeploymentServiceConfig can be "Headless" (default value) or "Headed".<br />Headless: to set "ServiceClusterIPNone = true" in the 'inferenceservice-config' configmap for Kserve.<br />Headed: to set "ServiceClusterIPNone = false" in the 'inferenceservice-config' configmap for Kserve. | Headless | Enum: [Headless Headed] <br /> |
| `oauthProxy` _[OAuthProxyConfig](#oauthproxyconfig)_ | Configures the OAuth proxy sidecar container resources in the<br />'inferenceservice-config' ConfigMap for KServe. Only non-nil fields<br />override the defaults shipped with the operator manifests. |  |  |
| `confidentialContainers` _[ConfidentialContainersConfig](#confidentialcontainersconfig)_ | ConfidentialContainers configures the disk-key reference and default guest<br />init data for confidential model serving. |  |  |
| `nim` _[NimSpec](#nimspec)_ | Configures and enables NVIDIA NIM integration | \{  \} |  |
| `modelExpress` _[ModelExpressSpec](#modelexpressspec)_ | Configures and enables the ModelExpress operator, a model cache and<br />GPU-to-GPU weight transfer service for distributed model serving | \{  \} |  |
| `enableLLMInferenceServiceTLS` _boolean_ | Enables TLS for LLMInferenceService deployments.<br />When unset, the KServe default (TLS enabled) is preserved. |  |  |
| `enableLLMInferenceServiceConsoleDashboards` _boolean_ | Enables OpenShift Developer Console dashboards for LLMInferenceService.<br />Enabled by default. |  |  |
| `auditLoggingProfile` _[AuditProfile](#auditprofile)_ | AuditLoggingProfile selects the audit logging profile for InferenceService and<br />LLMInferenceService traffic. Removed disables audit events; Metadata records<br />request and response metadata without bodies. | Removed | Enum: [Removed Metadata] <br />MaxLength: 8 <br /> |
| `enableLLMInferenceServiceStrictNetworkPolicy` _boolean_ | Enables the strict per-LLMInferenceService NetworkPolicies that restrict<br />traffic between the workload, scheduler and tokenizer Pods to what each<br />service needs. When unset or false, KServe creates a single allow-all<br />NetworkPolicy per service instead, which keeps the open behaviour of<br />releases that did not restrict Pod traffic across upgrades. |  |  |
| `modelCache` _[ModelCacheSpec](#modelcachespec)_ | Configures and enables Model Cache integration |  |  |


#### DSCKserveStatus



DSCKserveStatus contains the observed state of the Kserve exposed in the DSC instance



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCKserveV2



DSCKserveV2 contains the legacy v2 KServe configuration exposed in DSC.



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `rawDeploymentServiceConfig` _[RawServiceConfig](#rawserviceconfig)_ | Configures the type of service that is created for InferenceServices using RawDeployment.<br />The values for RawDeploymentServiceConfig can be "Headless" (default value) or "Headed".<br />Headless: to set "ServiceClusterIPNone = true" in the 'inferenceservice-config' configmap for Kserve.<br />Headed: to set "ServiceClusterIPNone = false" in the 'inferenceservice-config' configmap for Kserve. | Headless | Enum: [Headless Headed] <br /> |
| `oauthProxy` _[OAuthProxyConfig](#oauthproxyconfig)_ | Configures the OAuth proxy sidecar container resources in the<br />'inferenceservice-config' ConfigMap for KServe. Only non-nil fields<br />override the defaults shipped with the operator manifests. |  |  |
| `nim` _[NimSpec](#nimspec)_ | Configures and enables NVIDIA NIM integration | \{  \} |  |
| `modelsAsService` _[DSCModelsAsServiceSpec](#dscmodelsasservicespec)_ | Deprecated: ModelsAsService is preserved for backward compatibility at least through 3.6.<br />MaaS is now configured via spec.components.aigateway.modelsAsAService.<br />Existing Managed values are still respected by the operator.<br />One-directional CEL: Managed→Removed (cleanup) is allowed; Removed→Managed is blocked. | \{ managementState:Removed \} |  |
| `wva` _[WVASpec](#wvaspec)_ | WVA is retained for v2 compatibility and is always treated as Removed. | \{  \} |  |
| `enableLLMInferenceServiceTLS` _boolean_ | Enables TLS for LLMInferenceService deployments.<br />When unset, the KServe default (TLS enabled) is preserved. |  |  |
| `enableLLMInferenceServiceConsoleDashboards` _boolean_ | Enables OpenShift Developer Console dashboards for LLMInferenceService.<br />Enabled by default. |  |  |
| `modelCache` _[ModelCacheSpec](#modelcachespec)_ | Configures and enables Model Cache integration |  |  |


#### DSCKueue



DSCKueue contains all the configuration exposed in DSC instance for Kueue component



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed"   : present for backwards compatibility with OLM upgrades, but not supported at runtime.<br />                The operator will reject this value. Use "Unmanaged" or "Removed" instead.<br />- "Unmanaged" : the operator will not deploy or manage the component's lifecycle, but may create supporting configuration resources.<br />- "Removed"   : the operator is actively managing the component and will not install it,<br />                or if it is installed, the operator will try to remove it |  | Enum: [Managed Unmanaged Removed] <br /> |
| `autoCreateQueues` _boolean_ | AutoCreateQueues controls whether the operator automatically creates default<br />ClusterQueue, LocalQueue and ResourceFlavor resources in managed namespaces.<br />When false (the default), the operator skips queue creation entirely, allowing<br />administrators to manage queues via GitOps or other external tooling.<br />HardwareProfiles of type "Queue" continue to reference externally-managed<br />LocalQueues without change.<br />This flag does not affect the Kueue config CR, which is always created. | false |  |
| `defaultLocalQueueName` _string_ | Configures the automatically created, in the managed namespaces, local queue name.<br />Only used when autoCreateQueues is true. | default |  |
| `defaultClusterQueueName` _string_ | Configures the automatically created cluster queue name.<br />Only used when autoCreateQueues is true. | default |  |


#### DSCKueueStatus



DSCKueueStatus contains the observed state of the Kueue exposed in the DSC instance



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed"   : present for backwards compatibility with OLM upgrades, but not supported at runtime.<br />                The operator will reject this value. Use "Unmanaged" or "Removed" instead.<br />- "Unmanaged" : the operator will not deploy or manage the component's lifecycle, but may create supporting configuration resources.<br />- "Removed"   : the operator is actively managing the component and will not install it,<br />                or if it is installed, the operator will try to remove it |  | Enum: [Managed Unmanaged Removed] <br /> |


#### DSCLlamaStackOperator



DSCLlamaStackOperator contains all the configuration exposed in DSC instance for LlamaStackOperator component



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCLlamaStackOperatorStatus



DSCLlamaStackOperatorStatus struct holds the status for the LlamaStackOperator component exposed in the DSC



_Appears in:_
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCMCPLifecycleOperator



DSCMCPLifecycleOperator contains all the configuration exposed in DSC instance for MCPLifecycleOperator component.



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCMCPLifecycleOperatorStatus



DSCMCPLifecycleOperatorStatus struct holds the status for the MCPLifecycleOperator component exposed in the DSC.



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCMLflowOperator







_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `gateway` _[GatewaySpec](#gatewayspec)_ | Gateway configuration for MLflow ingress (synced from GatewayConfig by the DSC controller<br />when creating the MLflowOperator CR). |  |  |
| `gatewayName` _string_ | GatewayName is the gateway resource name projected into the MLflowOperator singleton CR. |  |  |
| `sectionTitle` _string_ | SectionTitle is the console section title projected into the MLflowOperator singleton CR. |  |  |


#### DSCMLflowOperatorStatus



DSCMLflowOperatorStatus contains the observed state of the MLflowOperator exposed in the DSC instance



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCMaaSConsumerPortalStatus



DSCMaaSConsumerPortalStatus contains the observed state of the MaaS Consumer
Portal submodule (submodule of Dashboard) exposed in the DSC instance.



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCModelRegistry



DSCModelRegistry contains all the configuration exposed in DSC instance for ModelRegistry component



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `registriesNamespace` _string_ | Namespace for model registries to be installed, configurable only once when model registry is enabled, defaults to "odh-model-registries" | odh-model-registries | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |


#### DSCModelRegistryStatus



DSCModelRegistryStatus struct holds the status for the ModelRegistry component exposed in the DSC



_Appears in:_
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCModelsAsServiceSpec



DSCModelsAsServiceSpec enables ModelsAsService integration



_Appears in:_
- [AIGatewayCommonSpec](#aigatewaycommonspec)
- [DSCAIGateway](#dscaigateway)
- [DSCKserveV2](#dsckservev2)
- [KserveCommonSpecV2](#kservecommonspecv2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ |  | Removed | Enum: [Managed Removed] <br /> |


#### DSCModelsAsServiceStatus



DSCModelsAsServiceStatus contains the observed state of the ModelsAsService exposed in the DSC instance



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCOGX







_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCOGXStatus







_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCRay



DSCRay contains all the configuration exposed in DSC instance for Ray component



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCRayStatus



DSCRayStatus struct holds the status for the Ray component exposed in the DSC



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCSparkOperator



DSCSparkOperator contains all the configuration exposed in DSC instance



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCSparkOperatorStatus



DSCSparkOperatorStatus contains the observed state exposed in the DSC



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCTrainer



DSCTrainer contains all the configuration exposed in DSC instance for Trainer component



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCTrainerStatus



DSCTrainerStatus struct holds the status for the Trainer component exposed in the DSC



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCTrainingOperator



DSCTrainingOperator contains all the configuration exposed in DSC instance for TrainingOperator component.
Its retirement validation is handled by the DataScienceCluster v2 validating webhook.



_Appears in:_
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCTrainingOperatorStatus



DSCTrainingOperatorStatus struct holds the status for the TrainingOperator component exposed in the DSC



_Appears in:_
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCTrainingService



DSCTrainingService is the configuration exposed on DataScienceCluster.



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCTrainingServiceStatus



DSCTrainingServiceStatus is the observed state exposed on DataScienceCluster.



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCTrustyAI



DSCTrustyAI contains all the configuration exposed in DSC instance for TrustyAI component



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `eval` _[TrustyAIEvalSpec](#trustyaievalspec)_ | Eval configuration for TrustyAI evaluations |  |  |
| `mcpGuardrailsMode` _boolean_ | MCPGuardrailsMode enables the mcp-guardrails overlay when set to true | false |  |


#### DSCTrustyAIStatus



DSCTrustyAIStatus struct holds the status for the TrustyAI component exposed in the DSC



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCWorkbenches



DSCWorkbenches contains all the configuration exposed in DSC instance for Workbenches component



_Appears in:_
- [Components](#components)
- [Components](#components)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `workbenchNamespace` _string_ | Legacy JupyterHub-era notebooks namespace. Immutable after creation; defaults to "opendatahub".<br />Notebook-controller operands are deployed into DSCI ApplicationsNamespace, not this field. | opendatahub | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |
| `workbenchesV2` _[WorkbenchesV2Spec](#workbenchesv2spec)_ | WorkbenchesV2 controls the workbenches-v2 sub-component. |  |  |


#### DSCWorkbenchesStatus



DSCWorkbenchesStatus struct holds the status for the Workbenches component exposed in the DSC



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DSCWorkbenchesV2Status



DSCWorkbenchesV2Status contains the observed state of the WorkbenchesV2 submodule.



_Appears in:_
- [ComponentsStatus](#componentsstatus)
- [ComponentsStatus](#componentsstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DashboardCommonSpec



DashboardCommonSpec defines the v3 Dashboard configuration exposed in DSC.



_Appears in:_
- [DSCDashboard](#dscdashboard)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `standard` _[DashboardStandardSpec](#dashboardstandardspec)_ | Standard controls the core Dashboard. |  |  |
| `maasPortal` _[DashboardMaaSPortalSpec](#dashboardmaasportalspec)_ | MaaSPortal controls the MaaS Consumer Portal independently of the core Dashboard. |  |  |


#### DashboardCommonSpecV2



DashboardCommonSpecV2 defines the legacy v2 Dashboard configuration.



_Appears in:_
- [DSCDashboardV2](#dscdashboardv2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `maasConsumerPortal` _[MaaSConsumerPortalSpec](#maasconsumerportalspec)_ | MaaSConsumerPortal controls the MaaS Consumer Portal submodule, shipped in<br />the dashboard-operator. It is managed independently of the core Dashboard. |  |  |


#### DashboardCommonStatus



DashboardCommonStatus defines the shared observed state of Dashboard.
Releases is filled from the Dashboard module CR so the Info dialog can
show the upstream component link and version.



_Appears in:_
- [DSCDashboardStatus](#dscdashboardstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `url` _string_ | URL is the externally reachable dashboard URL. |  |  |


#### DashboardMaaSPortalSpec



DashboardMaaSPortalSpec configures the MaaS Consumer Portal lifecycle.



_Appears in:_
- [DSCDashboard](#dscdashboard)
- [DashboardCommonSpec](#dashboardcommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DashboardStandardSpec



DashboardStandardSpec configures the core Dashboard lifecycle.



_Appears in:_
- [DSCDashboard](#dscdashboard)
- [DashboardCommonSpec](#dashboardcommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### DataCommonStatus



DataCommonStatus defines the observed state shared by the Data module.



_Appears in:_
- [DSCDataStatus](#dscdatastatus)



#### DataConnectHubCommonSpec



DataConnectHubCommonSpec defines the public DCH namespace configuration.



_Appears in:_
- [DSCDataConnectHub](#dscdataconnecthub)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `namespace` _string_ | Namespace contains the DCH services, not the module/controller.<br />Defaults to "odh-dch-infra" when omitted, or when empty and Managed.<br />A non-empty namespace cannot change while DCH remains Managed;<br />set Removed before changing it. | odh-dch-infra | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |


#### DataConnectHubGateway



DataConnectHubGateway identifies the platform Gateway used by DCH.



_Appears in:_
- [DSCDataConnectHub](#dscdataconnecthub)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the Gateway resource name. |  | MaxLength: 253 <br />MinLength: 1 <br /> |
| `namespace` _string_ | Namespace contains the Gateway resource. |  | MaxLength: 63 <br />MinLength: 1 <br /> |


#### DataSciencePipelinesCommonSpec







_Appears in:_
- [DSCDataSciencePipelines](#dscdatasciencepipelines)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `argoWorkflowsControllers` _[ArgoWorkflowsControllersSpec](#argoworkflowscontrollersspec)_ |  |  |  |


#### DataSciencePipelinesCommonStatus



DataSciencePipelinesCommonStatus defines the shared observed state of DataSciencePipelines



_Appears in:_
- [DSCDataSciencePipelinesStatus](#dscdatasciencepipelinesstatus)



#### DatabaseServiceCommonSpec



DatabaseServiceCommonSpec is empty: the DatabaseService module CR has no
configurable desired state. Do not add DSC-only fields here.



_Appears in:_
- [DSCDatabaseService](#dscdatabaseservice)



#### DatabaseServiceCommonStatus



DatabaseServiceCommonStatus is the shared observed state mirrored onto DSC.



_Appears in:_
- [DSCDatabaseServiceStatus](#dscdatabaseservicestatus)



#### FeastOperatorCommonSpec



FeastOperatorCommonSpec defines the common spec shared across APIs for FeastOperator



_Appears in:_
- [DSCFeastOperator](#dscfeastoperator)



#### FeastOperatorCommonStatus



FeastOperatorCommonStatus defines the shared observed state of FeastOperator



_Appears in:_
- [DSCFeastOperatorStatus](#dscfeastoperatorstatus)



#### KserveCommonSpec



KserveCommonSpec defines the current KServe configuration exposed in DSC.



_Appears in:_
- [DSCKserve](#dsckserve)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `rawDeploymentServiceConfig` _[RawServiceConfig](#rawserviceconfig)_ | Configures the type of service that is created for InferenceServices using RawDeployment.<br />The values for RawDeploymentServiceConfig can be "Headless" (default value) or "Headed".<br />Headless: to set "ServiceClusterIPNone = true" in the 'inferenceservice-config' configmap for Kserve.<br />Headed: to set "ServiceClusterIPNone = false" in the 'inferenceservice-config' configmap for Kserve. | Headless | Enum: [Headless Headed] <br /> |
| `oauthProxy` _[OAuthProxyConfig](#oauthproxyconfig)_ | Configures the OAuth proxy sidecar container resources in the<br />'inferenceservice-config' ConfigMap for KServe. Only non-nil fields<br />override the defaults shipped with the operator manifests. |  |  |
| `confidentialContainers` _[ConfidentialContainersConfig](#confidentialcontainersconfig)_ | ConfidentialContainers configures the disk-key reference and default guest<br />init data for confidential model serving. |  |  |
| `nim` _[NimSpec](#nimspec)_ | Configures and enables NVIDIA NIM integration | \{  \} |  |
| `modelExpress` _[ModelExpressSpec](#modelexpressspec)_ | Configures and enables the ModelExpress operator, a model cache and<br />GPU-to-GPU weight transfer service for distributed model serving | \{  \} |  |
| `enableLLMInferenceServiceTLS` _boolean_ | Enables TLS for LLMInferenceService deployments.<br />When unset, the KServe default (TLS enabled) is preserved. |  |  |
| `enableLLMInferenceServiceConsoleDashboards` _boolean_ | Enables OpenShift Developer Console dashboards for LLMInferenceService.<br />Enabled by default. |  |  |
| `auditLoggingProfile` _[AuditProfile](#auditprofile)_ | AuditLoggingProfile selects the audit logging profile for InferenceService and<br />LLMInferenceService traffic. Removed disables audit events; Metadata records<br />request and response metadata without bodies. | Removed | Enum: [Removed Metadata] <br />MaxLength: 8 <br /> |
| `enableLLMInferenceServiceStrictNetworkPolicy` _boolean_ | Enables the strict per-LLMInferenceService NetworkPolicies that restrict<br />traffic between the workload, scheduler and tokenizer Pods to what each<br />service needs. When unset or false, KServe creates a single allow-all<br />NetworkPolicy per service instead, which keeps the open behaviour of<br />releases that did not restrict Pod traffic across upgrades. |  |  |
| `modelCache` _[ModelCacheSpec](#modelcachespec)_ | Configures and enables Model Cache integration |  |  |


#### KserveCommonSpecV2



KserveCommonSpecV2 defines the legacy DSC v2 KServe configuration.
Keep its fields independent of KserveCommonSpec so future additions to the
current API do not also change the v2 API.



_Appears in:_
- [DSCKserveV2](#dsckservev2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `rawDeploymentServiceConfig` _[RawServiceConfig](#rawserviceconfig)_ | Configures the type of service that is created for InferenceServices using RawDeployment.<br />The values for RawDeploymentServiceConfig can be "Headless" (default value) or "Headed".<br />Headless: to set "ServiceClusterIPNone = true" in the 'inferenceservice-config' configmap for Kserve.<br />Headed: to set "ServiceClusterIPNone = false" in the 'inferenceservice-config' configmap for Kserve. | Headless | Enum: [Headless Headed] <br /> |
| `oauthProxy` _[OAuthProxyConfig](#oauthproxyconfig)_ | Configures the OAuth proxy sidecar container resources in the<br />'inferenceservice-config' ConfigMap for KServe. Only non-nil fields<br />override the defaults shipped with the operator manifests. |  |  |
| `nim` _[NimSpec](#nimspec)_ | Configures and enables NVIDIA NIM integration | \{  \} |  |
| `modelsAsService` _[DSCModelsAsServiceSpec](#dscmodelsasservicespec)_ | Deprecated: ModelsAsService is preserved for backward compatibility at least through 3.6.<br />MaaS is now configured via spec.components.aigateway.modelsAsAService.<br />Existing Managed values are still respected by the operator.<br />One-directional CEL: Managed→Removed (cleanup) is allowed; Removed→Managed is blocked. | \{ managementState:Removed \} |  |
| `wva` _[WVASpec](#wvaspec)_ | WVA is retained for v2 compatibility and is always treated as Removed. | \{  \} |  |
| `enableLLMInferenceServiceTLS` _boolean_ | Enables TLS for LLMInferenceService deployments.<br />When unset, the KServe default (TLS enabled) is preserved. |  |  |
| `enableLLMInferenceServiceConsoleDashboards` _boolean_ | Enables OpenShift Developer Console dashboards for LLMInferenceService.<br />Enabled by default. |  |  |
| `modelCache` _[ModelCacheSpec](#modelcachespec)_ | Configures and enables Model Cache integration |  |  |


#### KserveCommonStatus



KserveCommonStatus defines the shared observed state of Kserve



_Appears in:_
- [DSCKserveStatus](#dsckservestatus)



#### Kueue



Kueue is the Schema for the kueues API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `components.platform.opendatahub.io/v1alpha1` | | |
| `kind` _string_ | `Kueue` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[KueueSpec](#kueuespec)_ |  |  |  |
| `status` _[KueueStatus](#kueuestatus)_ |  |  |  |


#### KueueCommonSpec







_Appears in:_
- [DSCKueue](#dsckueue)
- [KueueSpec](#kueuespec)



#### KueueCommonStatus



KueueCommonStatus defines the shared observed state of Kueue



_Appears in:_
- [DSCKueueStatus](#dsckueuestatus)
- [KueueStatus](#kueuestatus)



#### KueueDefaultQueueSpec







_Appears in:_
- [DSCKueue](#dsckueue)
- [KueueSpec](#kueuespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `autoCreateQueues` _boolean_ | AutoCreateQueues controls whether the operator automatically creates default<br />ClusterQueue, LocalQueue and ResourceFlavor resources in managed namespaces.<br />When false (the default), the operator skips queue creation entirely, allowing<br />administrators to manage queues via GitOps or other external tooling.<br />HardwareProfiles of type "Queue" continue to reference externally-managed<br />LocalQueues without change.<br />This flag does not affect the Kueue config CR, which is always created. | false |  |
| `defaultLocalQueueName` _string_ | Configures the automatically created, in the managed namespaces, local queue name.<br />Only used when autoCreateQueues is true. | default |  |
| `defaultClusterQueueName` _string_ | Configures the automatically created cluster queue name.<br />Only used when autoCreateQueues is true. | default |  |


#### KueueManagementSpec



KueueManagementSpec struct defines the component's management configuration.



_Appears in:_
- [DSCKueue](#dsckueue)
- [DSCKueueStatus](#dsckueuestatus)
- [KueueSpec](#kueuespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed"   : present for backwards compatibility with OLM upgrades, but not supported at runtime.<br />                The operator will reject this value. Use "Unmanaged" or "Removed" instead.<br />- "Unmanaged" : the operator will not deploy or manage the component's lifecycle, but may create supporting configuration resources.<br />- "Removed"   : the operator is actively managing the component and will not install it,<br />                or if it is installed, the operator will try to remove it |  | Enum: [Managed Unmanaged Removed] <br /> |


#### KueueSpec



KueueSpec defines the desired state of Kueue



_Appears in:_
- [Kueue](#kueue)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed"   : present for backwards compatibility with OLM upgrades, but not supported at runtime.<br />                The operator will reject this value. Use "Unmanaged" or "Removed" instead.<br />- "Unmanaged" : the operator will not deploy or manage the component's lifecycle, but may create supporting configuration resources.<br />- "Removed"   : the operator is actively managing the component and will not install it,<br />                or if it is installed, the operator will try to remove it |  | Enum: [Managed Unmanaged Removed] <br /> |
| `autoCreateQueues` _boolean_ | AutoCreateQueues controls whether the operator automatically creates default<br />ClusterQueue, LocalQueue and ResourceFlavor resources in managed namespaces.<br />When false (the default), the operator skips queue creation entirely, allowing<br />administrators to manage queues via GitOps or other external tooling.<br />HardwareProfiles of type "Queue" continue to reference externally-managed<br />LocalQueues without change.<br />This flag does not affect the Kueue config CR, which is always created. | false |  |
| `defaultLocalQueueName` _string_ | Configures the automatically created, in the managed namespaces, local queue name.<br />Only used when autoCreateQueues is true. | default |  |
| `defaultClusterQueueName` _string_ | Configures the automatically created cluster queue name.<br />Only used when autoCreateQueues is true. | default |  |


#### KueueStatus



KueueStatus defines the observed state of Kueue



_Appears in:_
- [Kueue](#kueue)



#### LlamaStackOperatorCommonSpec







_Appears in:_
- [DSCLlamaStackOperator](#dscllamastackoperator)



#### LlamaStackOperatorCommonStatus



LlamaStackOperatorCommonStatus defines the shared observed state of LlamaStackOperator



_Appears in:_
- [DSCLlamaStackOperatorStatus](#dscllamastackoperatorstatus)
- [LlamaStackOperatorStatus](#llamastackoperatorstatus)





#### MCPLifecycleOperatorCommonSpec



MCPLifecycleOperatorCommonSpec holds config fields shared between the
standalone CRD (owned by the module operator) and the DSC embedding.



_Appears in:_
- [DSCMCPLifecycleOperator](#dscmcplifecycleoperator)



#### MCPLifecycleOperatorCommonStatus



MCPLifecycleOperatorCommonStatus defines the shared observed state of MCPLifecycleOperator.



_Appears in:_
- [DSCMCPLifecycleOperatorStatus](#dscmcplifecycleoperatorstatus)



#### MLflowOperatorCommonSpec







_Appears in:_
- [DSCMLflowOperator](#dscmlflowoperator)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `gateway` _[GatewaySpec](#gatewayspec)_ | Gateway configuration for MLflow ingress (synced from GatewayConfig by the DSC controller<br />when creating the MLflowOperator CR). |  |  |
| `gatewayName` _string_ | GatewayName is the gateway resource name projected into the MLflowOperator singleton CR. |  |  |
| `sectionTitle` _string_ | SectionTitle is the console section title projected into the MLflowOperator singleton CR. |  |  |


#### MLflowOperatorCommonStatus



MLflowOperatorCommonStatus defines the shared observed state of MLflowOperator



_Appears in:_
- [DSCMLflowOperatorStatus](#dscmlflowoperatorstatus)



#### MaaSConsumerPortalSpec



MaaSConsumerPortalSpec configures the MaaS Consumer Portal submodule lifecycle.



_Appears in:_
- [DSCDashboardV2](#dscdashboardv2)
- [DashboardCommonSpecV2](#dashboardcommonspecv2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |


#### ModelCacheSpec



ModelCacheSpec enables Model Cache integration



_Appears in:_
- [DSCKserve](#dsckserve)
- [DSCKserveV2](#dsckservev2)
- [KserveCommonSpec](#kservecommonspec)
- [KserveCommonSpecV2](#kservecommonspecv2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ |  | Removed | Enum: [Managed Removed] <br /> |
| `cacheSize` _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#quantity-resource-api)_ | CacheSize specifies the storage capacity for the model cache PersistentVolume<br />and PersistentVolumeClaim (e.g., "100Gi", "500Gi", "1Ti"). |  |  |
| `nodeNames` _string array_ | NodeNames is a list of specific node names to enable model caching on.<br />The operator will label these nodes with kserve/localmodel=worker.<br />Mutually exclusive with NodeSelector. |  | MinItems: 1 <br />Optional: \{\} <br /> |
| `nodeSelector` _[LabelSelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#labelselector-v1-meta)_ | NodeSelector is a label selector that identifies nodes for model caching<br />using pre-existing node labels (e.g., nvidia.com/gpu).<br />The operator will label matching nodes with kserve/localmodel=worker.<br />Mutually exclusive with NodeNames. |  | Optional: \{\} <br /> |


#### ModelExpressSpec



ModelExpressSpec enables the ModelExpress operator



_Appears in:_
- [DSCKserve](#dsckserve)
- [KserveCommonSpec](#kservecommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ |  | Removed | Enum: [Managed Removed] <br /> |


#### ModelRegistryCommonSpec



ModelRegistryCommonSpec spec defines the shared desired state of ModelRegistry (used in DSC and ModelRegistry CR).



_Appears in:_
- [DSCModelRegistry](#dscmodelregistry)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `registriesNamespace` _string_ | Namespace for model registries to be installed, configurable only once when model registry is enabled, defaults to "odh-model-registries" | odh-model-registries | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |


#### ModelRegistryCommonStatus



ModelRegistryCommonStatus defines the shared observed state of ModelRegistry



_Appears in:_
- [DSCModelRegistryStatus](#dscmodelregistrystatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `registriesNamespace` _string_ |  |  |  |


#### NimSpec



nimSpec enables NVIDIA NIM integration



_Appears in:_
- [DSCKserve](#dsckserve)
- [DSCKserveV2](#dsckservev2)
- [KserveCommonSpec](#kservecommonspec)
- [KserveCommonSpecV2](#kservecommonspecv2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ |  | Managed | Enum: [Managed Removed] <br /> |
| `airGapped` _boolean_ | When true, NIM integration assumes an air-gapped cluster. External API calls<br />and the NIM model list ConfigMap creation are skipped, while status conditions<br />are marked successful with an air-gapped message. | false | Optional: \{\} <br /> |


#### OAuthProxyConfig



OAuthProxyConfig configures the OAuth proxy sidecar container in the
'inferenceservice-config' ConfigMap for KServe.



_Appears in:_
- [DSCKserve](#dsckserve)
- [DSCKserveV2](#dsckservev2)
- [KserveCommonSpec](#kservecommonspec)
- [KserveCommonSpecV2](#kservecommonspecv2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `resources` _[OAuthProxyResourceRequirements](#oauthproxyresourcerequirements)_ | Resources describes the compute resource requirements for the OAuth proxy sidecar container. |  |  |


#### OAuthProxyResourceRequirements



OAuthProxyResourceRequirements describes the resource requirements
for the OAuth proxy sidecar container.



_Appears in:_
- [OAuthProxyConfig](#oauthproxyconfig)



#### OGXCommonSpec







_Appears in:_
- [DSCOGX](#dscogx)



#### OGXCommonStatus







_Appears in:_
- [DSCOGXStatus](#dscogxstatus)



#### RawServiceConfig

_Underlying type:_ _string_



_Validation:_
- Enum: [Headless Headed]

_Appears in:_
- [DSCKserve](#dsckserve)
- [DSCKserveV2](#dsckservev2)
- [KserveCommonSpec](#kservecommonspec)
- [KserveCommonSpecV2](#kservecommonspecv2)

| Field | Description |
| --- | --- |
| `Headless` |  |
| `Headed` |  |


#### RayCommonSpec







_Appears in:_
- [DSCRay](#dscray)



#### RayCommonStatus



RayCommonStatus defines the shared observed state of Ray



_Appears in:_
- [DSCRayStatus](#dscraystatus)



#### SparkOperatorCommonSpec







_Appears in:_
- [DSCSparkOperator](#dscsparkoperator)



#### SparkOperatorCommonStatus



SparkOperatorCommonStatus defines the shared observed state



_Appears in:_
- [DSCSparkOperatorStatus](#dscsparkoperatorstatus)



#### TrainerCommonSpec







_Appears in:_
- [DSCTrainer](#dsctrainer)



#### TrainerCommonStatus



TrainerCommonStatus defines the shared observed state of Trainer



_Appears in:_
- [DSCTrainerStatus](#dsctrainerstatus)



#### TrainingOperatorCommonSpec







_Appears in:_
- [DSCTrainingOperator](#dsctrainingoperator)



#### TrainingOperatorCommonStatus



TrainingOperatorCommonStatus defines the shared observed state of TrainingOperator



_Appears in:_
- [DSCTrainingOperatorStatus](#dsctrainingoperatorstatus)



#### TrainingServiceCommonSpec



TrainingServiceCommonSpec is the configuration shared between the DSC stanza
and the TrainingService module CR. It is empty for now: the module CR fields
(featureGates, service resources, exposure) are not yet exposed on the DSC.



_Appears in:_
- [DSCTrainingService](#dsctrainingservice)



#### TrainingServiceCommonStatus



TrainingServiceCommonStatus is the shared observed state mirrored onto DSC.



_Appears in:_
- [DSCTrainingServiceStatus](#dsctrainingservicestatus)



#### TrustyAICommonSpec







_Appears in:_
- [DSCTrustyAI](#dsctrustyai)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `eval` _[TrustyAIEvalSpec](#trustyaievalspec)_ | Eval configuration for TrustyAI evaluations |  |  |
| `mcpGuardrailsMode` _boolean_ | MCPGuardrailsMode enables the mcp-guardrails overlay when set to true | false |  |


#### TrustyAICommonStatus



TrustyAICommonStatus defines the shared observed state of TrustyAI



_Appears in:_
- [DSCTrustyAIStatus](#dsctrustyaistatus)



#### TrustyAIEvalSpec



TrustyAIEvalSpec defines evaluation configuration for TrustyAI



_Appears in:_
- [DSCTrustyAI](#dsctrustyai)
- [TrustyAICommonSpec](#trustyaicommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `lmeval` _[TrustyAILMEvalSpec](#trustyailmevalspec)_ | LMEval configuration for model evaluations |  |  |


#### TrustyAILMEvalSpec



TrustyAILMEvalSpec defines configuration for LMEval evaluations



_Appears in:_
- [TrustyAIEvalSpec](#trustyaievalspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `permitCodeExecution` _string_ | PermitCodeExecution controls whether code execution is allowed during evaluations | deny | Enum: [allow deny] <br /> |
| `permitOnline` _string_ | PermitOnline controls whether online access is allowed during evaluations | deny | Enum: [allow deny] <br /> |


#### WVASpec



WVASpec preserves the legacy WVA management state for v2 compatibility.
Only Removed is supported.



_Appears in:_
- [DSCKserveV2](#dsckservev2)
- [KserveCommonSpecV2](#kservecommonspecv2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ |  | Removed | Enum: [Removed] <br /> |


#### WorkbenchesCommonSpec







_Appears in:_
- [DSCWorkbenches](#dscworkbenches)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `workbenchNamespace` _string_ | Legacy JupyterHub-era notebooks namespace. Immutable after creation; defaults to "opendatahub".<br />Notebook-controller operands are deployed into DSCI ApplicationsNamespace, not this field. | opendatahub | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |
| `workbenchesV2` _[WorkbenchesV2Spec](#workbenchesv2spec)_ | WorkbenchesV2 controls the workbenches-v2 sub-component. |  |  |


#### WorkbenchesCommonStatus



WorkbenchesCommonStatus defines the shared observed state of Workbenches.
On the module CR, status.applicationsNamespace is the operand deploy target and
status.workbenchNamespace echoes the legacy DSC notebooks namespace.



_Appears in:_
- [DSCWorkbenchesStatus](#dscworkbenchesstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `workbenchNamespace` _string_ |  |  |  |


#### WorkbenchesV2Spec



WorkbenchesV2Spec configures the workbenches-v2 sub-component lifecycle.



_Appears in:_
- [DSCWorkbenches](#dscworkbenches)
- [WorkbenchesCommonSpec](#workbenchescommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ |  | Removed | Enum: [Managed Removed] <br /> |



## config.opendatahub.io/v1alpha1

Package v1alpha1 contains API Schema definitions for the config v1alpha1 API group

### Resource Types
- [Platform](#platform)



#### Platform



Platform is the Schema for the platforms API. It serves as the primary
reconcile trigger for the module reconciler on clusters where
DataScienceCluster is not installed (xKS / vanilla Kubernetes).





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `config.opendatahub.io/v1alpha1` | | |
| `kind` _string_ | `Platform` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[PlatformSpec](#platformspec)_ |  |  |  |
| `status` _[PlatformStatus](#platformstatus)_ |  |  |  |


#### PlatformDAGStatus



PlatformDAGStatus is the durable, versioned checkpoint for module DAG
orchestration. Conditions remain the human-readable progress surface;
this status is the machine-readable gate for PlatformModule controllers.



_Appears in:_
- [PlatformStatus](#platformstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `release` _[Release](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#Release)_ | Release identifies the platform release currently being orchestrated. |  |  |
| `clearedRunlevel` _integer_ | ClearedRunlevel is the highest runlevel the Platform controller has<br />opened for deployment. |  |  |


#### PlatformModules



PlatformModules declares per-module management state for Platform mode.
Each field maps to a registered module handler by name. Add new module
fields here when onboarding additional modules.



_Appears in:_
- [PlatformSpec](#platformspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `aipipelines` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | AIPipelines controls the AI Pipelines module operator lifecycle. |  |  |
| `aigateway` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | AIGateway controls the ai-gateway-operator module lifecycle. |  |  |
| `mlflowoperator` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | MLflowOperator controls the MLflow module operator lifecycle. |  |  |
| `monitoring` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Monitoring controls the monitoring module operator lifecycle. |  |  |
| `mcplifecycleoperator` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | MCPLifecycleOperator controls the MCP Lifecycle Operator module lifecycle. |  |  |
| `kserve` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Kserve controls the kserve module operator lifecycle. |  |  |
| `trainer` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Trainer controls the Trainer module operator lifecycle. |  |  |
| `workbenches` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Workbenches controls the workbenches module operator lifecycle. |  |  |
| `ogx` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | OGX controls the OGX module operator lifecycle. |  |  |
| `feastoperator` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | FeastOperator controls the Feast module operator lifecycle. |  |  |
| `dashboard` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Dashboard controls the Dashboard module operator lifecycle. |  |  |
| `sparkoperator` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | SparkOperator controls the Spark Operator module lifecycle. |  |  |
| `ray` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Ray controls the Ray module lifecycle. |  |  |
| `modelregistry` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | ModelRegistry controls the model-registry (AIHub) module operator lifecycle. |  |  |
| `trustyai` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | TrustyAI controls the TrustyAI module operator lifecycle. |  |  |
| `databaseservice` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | DatabaseService controls the shared database module operator lifecycle. |  |  |
| `trainingservice` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | TrainingService controls the Training Service module operator lifecycle. |  |  |


#### PlatformSpec



PlatformSpec defines the desired state of Platform.



_Appears in:_
- [Platform](#platform)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `modules` _[PlatformModules](#platformmodules)_ | Modules declares the set of modules managed by this Platform instance.<br />Each field corresponds to a registered module handler. Modules follow<br />the same Managed/Removed/empty convention as DSC components: Managed<br />deploys the module, Removed tears it down, empty means not managed. |  |  |


#### PlatformStatus



PlatformStatus defines the observed state of Platform.



_Appears in:_
- [Platform](#platform)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `dag` _[PlatformDAGStatus](#platformdagstatus)_ | DAG records the versioned deployment checkpoint managed by the Platform<br />controller. PlatformModule controllers use it to determine whether their<br />runlevel has been opened for the active release. |  |  |



## config.opendatahub.io/v1alpha2

Package v1alpha2 contains API Schema definitions for the config v1alpha2 API group.

### Resource Types
- [Platform](#platform-v1alpha2)
- [PlatformModule](#platformmodule)



#### Platform (v1alpha2)



Platform is the Schema for the platforms API. It serves as the primary
reconcile trigger for the module reconciler on clusters where
DataScienceCluster is not installed (xKS / vanilla Kubernetes).





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `config.opendatahub.io/v1alpha2` | | |
| `kind` _string_ | `Platform` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[PlatformSpec](#platformspec-v1alpha2)_ |  |  |  |
| `status` _[PlatformStatus](#platformstatus-v1alpha2)_ |  |  |  |


#### PlatformDAGStatus (v1alpha2)



PlatformDAGStatus is the durable, versioned checkpoint for module DAG
orchestration. Conditions remain the human-readable progress surface;
this status is the machine-readable gate for PlatformModule controllers.



_Appears in:_
- [PlatformStatus](#platformstatus-v1alpha2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `release` _[Release](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#Release)_ | Release identifies the platform release currently being orchestrated. |  |  |
| `clearedRunlevel` _integer_ | ClearedRunlevel is the highest runlevel the Platform controller has<br />opened for deployment. |  |  |


#### PlatformModule



PlatformModule tracks the deployment lifecycle of a single module's
operator. It is a pure status tracker: the desired state (whether the
module is enabled) lives on the Platform CR, and this CR's presence on the
cluster is the deploy signal for the PlatformModule controller.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `config.opendatahub.io/v1alpha2` | | |
| `kind` _string_ | `PlatformModule` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[PlatformModuleSpec](#platformmodulespec)_ |  |  |  |
| `status` _[PlatformModuleStatus](#platformmodulestatus)_ |  |  |  |


#### PlatformModuleSpec



PlatformModuleSpec defines the desired state of PlatformModule.
Empty: the presence of a PlatformModule CR indicates the module should be
deployed. Desired configuration lives in Platform.Spec.Modules[name], while
ordering comes from the unified provision registry.



_Appears in:_
- [PlatformModule](#platformmodule)



#### PlatformModuleStatus



PlatformModuleStatus defines the observed state of PlatformModule.



_Appears in:_
- [PlatformModule](#platformmodule)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `release` _[Release](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#Release)_ | Release identifies the platform version whose operator resources were<br />successfully applied and tracker-owned cleanup completed for this inventory. |  |  |
| `resources` _[ResourceRef](#resourceref) array_ | Resources is the operator-resource inventory driving stale cleanup and<br />finalizer deletion. The desired set of each deployment attempt is<br />merged into it before deploy, so an interrupted deployment cannot<br />orphan what it applied; entries are pruned only after a fully<br />successful apply and stale cleanup, together with the Release commit.<br />Runtime readiness is reported separately in conditions. CRDs,<br />Namespaces, and Leases can appear in inventory but are never deleted. |  |  |


#### PlatformModules (v1alpha2)



PlatformModules declares per-module management state for Platform mode.
Add new module fields here when onboarding additional modules.



_Appears in:_
- [PlatformSpec](#platformspec-v1alpha2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `aipipelines` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | AIPipelines controls the AI Pipelines module operator lifecycle. |  |  |
| `aigateway` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | AIGateway controls the ai-gateway-operator module lifecycle. |  |  |
| `mlflowoperator` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | MLflowOperator controls the MLflow module operator lifecycle. |  |  |
| `monitoring` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Monitoring controls the monitoring module operator lifecycle. |  |  |
| `mcplifecycleoperator` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | MCPLifecycleOperator controls the MCP Lifecycle Operator module lifecycle. |  |  |
| `databaseservice` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | DatabaseService controls the shared database module operator lifecycle. |  |  |
| `trainingservice` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | TrainingService controls the Training Service module operator lifecycle. |  |  |
| `kserve` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Kserve controls the kserve module operator lifecycle. |  |  |
| `trainer` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Trainer controls the Trainer module operator lifecycle. |  |  |
| `workbenches` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Workbenches controls the workbenches module operator lifecycle. |  |  |
| `ogx` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | OGX controls the OGX module operator lifecycle. |  |  |
| `data` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Data controls the Data module operator lifecycle. |  |  |
| `dashboard` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Dashboard controls the Dashboard module operator lifecycle. |  |  |
| `sparkoperator` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | SparkOperator controls the Spark Operator module lifecycle. |  |  |
| `ray` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | Ray controls the Ray module lifecycle. |  |  |
| `trustyai` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | TrustyAI controls the TrustyAI module operator lifecycle. |  |  |
| `aihub` _[ManagementSpec](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#ManagementSpec)_ | AIHub controls the AI Hub module operator lifecycle. |  |  |


#### PlatformSpec (v1alpha2)



PlatformSpec defines the desired state of Platform.



_Appears in:_
- [Platform](#platform-v1alpha2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `modules` _[PlatformModules](#platformmodules-v1alpha2)_ | Modules declares the set of modules managed by this Platform instance.<br />Each field corresponds to a registered module handler. Modules follow<br />the same Managed/Removed/empty convention as DSC components: Managed<br />deploys the module, Removed tears it down, empty means not managed. |  |  |


#### PlatformStatus (v1alpha2)



PlatformStatus defines the observed state of Platform.



_Appears in:_
- [Platform](#platform-v1alpha2)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `dag` _[PlatformDAGStatus](#platformdagstatus-v1alpha2)_ | DAG records the versioned deployment checkpoint managed by the Platform<br />controller. PlatformModule controllers use it to determine whether their<br />runlevel has been opened for the active release. |  |  |


#### ResourceRef



ResourceRef identifies a Kubernetes resource deployed by a module operator.
Used to track deployed resources for status reporting and cleanup.



_Appears in:_
- [PlatformModuleStatus](#platformmodulestatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `group` _string_ | Group of the resource (empty for the core API group). |  | MaxLength: 253 <br /> |
| `version` _string_ | Version of the resource. |  | MaxLength: 64 <br />MinLength: 1 <br /> |
| `kind` _string_ | Kind of the resource (e.g. Deployment, Service, ClusterRole). |  | MaxLength: 253 <br />MinLength: 1 <br /> |
| `namespace` _string_ | Namespace of the resource (empty for cluster-scoped resources). |  | MaxLength: 63 <br /> |
| `name` _string_ | Name of the resource. |  | MaxLength: 253 <br />MinLength: 1 <br /> |



## datasciencecluster.opendatahub.io/components







## datasciencecluster.opendatahub.io/v2

Package v2 contains API Schema definitions for the datasciencecluster v2 API group.

### Resource Types
- [DataScienceCluster](#datasciencecluster)



#### Components



TrainingOperator and LlamaStackOperator retirement is enforced by the DSC v2 validating webhook.



_Appears in:_
- [DataScienceClusterSpec](#datascienceclusterspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `dashboard` _[DSCDashboardV2](#dscdashboardv2)_ | Dashboard component configuration. |  |  |
| `workbenches` _[DSCWorkbenches](#dscworkbenches)_ | Workbenches component configuration. |  |  |
| `aipipelines` _[DSCDataSciencePipelines](#dscdatasciencepipelines)_ | AIPipelines component configuration. |  |  |
| `kserve` _[DSCKserveV2](#dsckservev2)_ | Kserve component configuration.<br />Only RawDeployment mode is supported. |  |  |
| `kueue` _[DSCKueue](#dsckueue)_ | Kueue component configuration. |  |  |
| `ray` _[DSCRay](#dscray)_ | Ray component configuration. |  |  |
| `trustyai` _[DSCTrustyAI](#dsctrustyai)_ | TrustyAI component configuration. |  |  |
| `modelregistry` _[DSCModelRegistry](#dscmodelregistry)_ | ModelRegistry component configuration. |  |  |
| `trainingoperator` _[DSCTrainingOperator](#dsctrainingoperator)_ | Training Operator component configuration.<br />Deprecated: Training Operator v1 is obsolete in RHOAI 3.6. Use Trainer v2 instead.<br />This field is kept for backward compatibility only. |  |  |
| `feastoperator` _[DSCFeastOperator](#dscfeastoperator)_ | Feast Operator component configuration. |  |  |
| `data` _[DSCDataV2](#dscdatav2)_ | Data exposes DCH at its canonical v3 path. Feature Store and Data Registry<br />remain configured through feastoperator for v2 compatibility. |  |  |
| `llamastackoperator` _[DSCLlamaStackOperator](#dscllamastackoperator)_ | LlamaStack Operator component configuration.<br />Deprecated: Use OGX instead. This field is kept for backward compatibility only. |  |  |
| `ogx` _[DSCOGX](#dscogx)_ | OGX component configuration. |  |  |
| `mlflowoperator` _[DSCMLflowOperator](#dscmlflowoperator)_ | MLflow Operator component configuration. |  |  |
| `trainer` _[DSCTrainer](#dsctrainer)_ | Trainer component configuration. |  |  |
| `sparkoperator` _[DSCSparkOperator](#dscsparkoperator)_ | SparkOperator component configuration. |  |  |
| `aigateway` _[DSCAIGateway](#dscaigateway)_ | AIGateway component configuration. |  |  |
| `mcplifecycleoperator` _[DSCMCPLifecycleOperator](#dscmcplifecycleoperator)_ | MCPLifecycleOperator component configuration. |  |  |
| `databaseservice` _[DSCDatabaseService](#dscdatabaseservice)_ | DatabaseService module configuration. |  |  |
| `trainingservice` _[DSCTrainingService](#dsctrainingservice)_ | TrainingService module configuration. |  |  |


#### ComponentsStatus



ComponentsStatus defines the custom status of DataScienceCluster components.



_Appears in:_
- [DataScienceClusterStatus](#datascienceclusterstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `dashboard` _[DSCDashboardStatus](#dscdashboardstatus)_ | Dashboard component status. |  |  |
| `maasConsumerPortal` _[DSCMaaSConsumerPortalStatus](#dscmaasconsumerportalstatus)_ | MaaSConsumerPortal submodule status (submodule of Dashboard). |  |  |
| `workbenches` _[DSCWorkbenchesStatus](#dscworkbenchesstatus)_ | Workbenches component status. |  |  |
| `workbenchesV2` _[DSCWorkbenchesV2Status](#dscworkbenchesv2status)_ | WorkbenchesV2 submodule status (submodule of Workbenches). |  |  |
| `aipipelines` _[DSCDataSciencePipelinesStatus](#dscdatasciencepipelinesstatus)_ | AIPipelines component status. |  |  |
| `kserve` _[DSCKserveStatus](#dsckservestatus)_ | Kserve component status. |  |  |
| `kueue` _[DSCKueueStatus](#dsckueuestatus)_ | Kueue component status. |  |  |
| `ray` _[DSCRayStatus](#dscraystatus)_ | Ray component status. |  |  |
| `trustyai` _[DSCTrustyAIStatus](#dsctrustyaistatus)_ | TrustyAI component status. |  |  |
| `modelregistry` _[DSCModelRegistryStatus](#dscmodelregistrystatus)_ | ModelRegistry component status. |  |  |
| `trainingoperator` _[DSCTrainingOperatorStatus](#dsctrainingoperatorstatus)_ | Training Operator component status.<br />Deprecated: Training Operator v1 is obsolete in RHOAI 3.6. Use Trainer v2 instead. |  |  |
| `feastoperator` _[DSCFeastOperatorStatus](#dscfeastoperatorstatus)_ | Feast Operator component status. |  |  |
| `llamastackoperator` _[DSCLlamaStackOperatorStatus](#dscllamastackoperatorstatus)_ | LlamaStack Operator component status.<br />Deprecated: Use OGX instead. This field is kept for backward compatibility only. |  |  |
| `ogx` _[DSCOGXStatus](#dscogxstatus)_ | OGX component status. |  |  |
| `mlflowoperator` _[DSCMLflowOperatorStatus](#dscmlflowoperatorstatus)_ | MLflow Operator component status. |  |  |
| `trainer` _[DSCTrainerStatus](#dsctrainerstatus)_ | Trainer component status. |  |  |
| `sparkoperator` _[DSCSparkOperatorStatus](#dscsparkoperatorstatus)_ | SparkOperator component status. |  |  |
| `aigateway` _[DSCAIGatewayStatus](#dscaigatewaystatus)_ | AIGateway component status. |  |  |
| `modelsAsAService` _[DSCModelsAsServiceStatus](#dscmodelsasservicestatus)_ | ModelsAsAService submodule status (submodule of AIGateway). |  |  |
| `batchGateway` _[DSCBatchGatewayStatus](#dscbatchgatewaystatus)_ | BatchGateway submodule status (submodule of AIGateway). |  |  |
| `aiGrid` _[DSCAIGridStatus](#dscaigridstatus)_ | AIGrid submodule status (submodule of AIGateway). |  |  |
| `mcplifecycleoperator` _[DSCMCPLifecycleOperatorStatus](#dscmcplifecycleoperatorstatus)_ | MCPLifecycleOperator component status. |  |  |
| `databaseservice` _[DSCDatabaseServiceStatus](#dscdatabaseservicestatus)_ | DatabaseService module status.<br />Field name must match GVK.Kind so WriteDSCComponentStatus can find it. |  |  |
| `trainingservice` _[DSCTrainingServiceStatus](#dsctrainingservicestatus)_ | TrainingService module status.<br />Field name must match GVK.Kind so WriteDSCComponentStatus can find it. |  |  |


#### DataScienceCluster



DataScienceCluster is the Schema for the datascienceclusters API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `datasciencecluster.opendatahub.io/v2` | | |
| `kind` _string_ | `DataScienceCluster` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[DataScienceClusterSpec](#datascienceclusterspec)_ |  |  |  |
| `status` _[DataScienceClusterStatus](#datascienceclusterstatus)_ |  |  |  |


#### DataScienceClusterSpec



DataScienceClusterSpec defines the desired state of the cluster.



_Appears in:_
- [DataScienceCluster](#datasciencecluster)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `components` _[Components](#components)_ | Override and fine tune specific component configurations. |  |  |


#### DataScienceClusterStatus



DataScienceClusterStatus defines the observed state of DataScienceCluster.



_Appears in:_
- [DataScienceCluster](#datasciencecluster)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `relatedObjects` _[ObjectReference](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectreference-v1-core) array_ | RelatedObjects is a list of objects created and maintained by this operator.<br />Object references will be added to this list after they have been created AND found in the cluster. |  |  |
| `errorMessage` _string_ |  |  |  |
| `components` _[ComponentsStatus](#componentsstatus)_ | Expose component's specific status |  |  |
| `release` _[Release](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#Release)_ | Version and release type |  |  |



## datasciencecluster.opendatahub.io/v3

Package v3 contains API Schema definitions for the datasciencecluster v3 API group.

### Resource Types
- [DataScienceCluster](#datasciencecluster-v3)



#### Components (v3)







_Appears in:_
- [DataScienceClusterSpec](#datascienceclusterspec-v3)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `dashboard` _[DSCDashboard](#dscdashboard)_ | Dashboard component configuration. |  |  |
| `workbenches` _[DSCWorkbenches](#dscworkbenches)_ | Workbenches component configuration. |  |  |
| `aipipelines` _[DSCDataSciencePipelines](#dscdatasciencepipelines)_ | AIPipelines component configuration. |  |  |
| `kserve` _[DSCKserve](#dsckserve)_ | Kserve component configuration.<br />Only RawDeployment mode is supported. |  |  |
| `kueue` _[DSCKueue](#dsckueue)_ | Kueue component configuration. |  |  |
| `ray` _[DSCRay](#dscray)_ | Ray component configuration. |  |  |
| `trustyai` _[DSCTrustyAI](#dsctrustyai)_ | TrustyAI component configuration. |  |  |
| `aiHub` _[DSCAIHub](#dscaihub)_ | AIHub component configuration. |  |  |
| `data` _[DSCData](#dscdata)_ | Data component configuration. |  |  |
| `ogx` _[DSCOGX](#dscogx)_ | OGX component configuration. |  |  |
| `mlflowoperator` _[DSCMLflowOperator](#dscmlflowoperator)_ | MLflow Operator component configuration. |  |  |
| `trainer` _[DSCTrainer](#dsctrainer)_ | Trainer component configuration. |  |  |
| `sparkoperator` _[DSCSparkOperator](#dscsparkoperator)_ | SparkOperator component configuration. |  |  |
| `aigateway` _[DSCAIGateway](#dscaigateway)_ | AIGateway component configuration. |  |  |
| `mcplifecycleoperator` _[DSCMCPLifecycleOperator](#dscmcplifecycleoperator)_ | MCPLifecycleOperator component configuration. |  |  |
| `databaseservice` _[DSCDatabaseService](#dscdatabaseservice)_ | DatabaseService module configuration. |  |  |
| `trainingservice` _[DSCTrainingService](#dsctrainingservice)_ | TrainingService module configuration. |  |  |


#### ComponentsStatus (v3)



ComponentsStatus defines the custom status of DataScienceCluster components.



_Appears in:_
- [DataScienceClusterStatus](#datascienceclusterstatus-v3)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `dashboard` _[DSCDashboardStatus](#dscdashboardstatus)_ | Dashboard component status. |  |  |
| `maasPortal` _[DSCMaaSConsumerPortalStatus](#dscmaasconsumerportalstatus)_ | MaaSPortal submodule status (submodule of Dashboard). |  |  |
| `workbenches` _[DSCWorkbenchesStatus](#dscworkbenchesstatus)_ | Workbenches component status. |  |  |
| `workbenchesV2` _[DSCWorkbenchesV2Status](#dscworkbenchesv2status)_ | WorkbenchesV2 submodule status (submodule of Workbenches). |  |  |
| `aipipelines` _[DSCDataSciencePipelinesStatus](#dscdatasciencepipelinesstatus)_ | AIPipelines component status. |  |  |
| `kserve` _[DSCKserveStatus](#dsckservestatus)_ | Kserve component status. |  |  |
| `kueue` _[DSCKueueStatus](#dsckueuestatus)_ | Kueue component status. |  |  |
| `ray` _[DSCRayStatus](#dscraystatus)_ | Ray component status. |  |  |
| `trustyai` _[DSCTrustyAIStatus](#dsctrustyaistatus)_ | TrustyAI component status. |  |  |
| `aiHub` _[DSCAIHubStatus](#dscaihubstatus)_ | AIHub component status. |  |  |
| `data` _[DSCDataStatus](#dscdatastatus)_ | Data component status. |  |  |
| `ogx` _[DSCOGXStatus](#dscogxstatus)_ | OGX component status. |  |  |
| `mlflowoperator` _[DSCMLflowOperatorStatus](#dscmlflowoperatorstatus)_ | MLflow Operator component status. |  |  |
| `trainer` _[DSCTrainerStatus](#dsctrainerstatus)_ | Trainer component status. |  |  |
| `sparkoperator` _[DSCSparkOperatorStatus](#dscsparkoperatorstatus)_ | SparkOperator component status. |  |  |
| `aigateway` _[DSCAIGatewayStatus](#dscaigatewaystatus)_ | AIGateway component status. |  |  |
| `modelsAsAService` _[DSCModelsAsServiceStatus](#dscmodelsasservicestatus)_ | ModelsAsAService submodule status (submodule of AIGateway). |  |  |
| `batchGateway` _[DSCBatchGatewayStatus](#dscbatchgatewaystatus)_ | BatchGateway submodule status (submodule of AIGateway). |  |  |
| `aiGrid` _[DSCAIGridStatus](#dscaigridstatus)_ | AIGrid submodule status (submodule of AIGateway). |  |  |
| `mcplifecycleoperator` _[DSCMCPLifecycleOperatorStatus](#dscmcplifecycleoperatorstatus)_ | MCPLifecycleOperator component status. |  |  |
| `databaseservice` _[DSCDatabaseServiceStatus](#dscdatabaseservicestatus)_ | DatabaseService module status. |  |  |
| `trainingservice` _[DSCTrainingServiceStatus](#dsctrainingservicestatus)_ | TrainingService module status. |  |  |


#### DataScienceCluster (v3)



DataScienceCluster is the Schema for the datascienceclusters API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `datasciencecluster.opendatahub.io/v3` | | |
| `kind` _string_ | `DataScienceCluster` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[DataScienceClusterSpec](#datascienceclusterspec-v3)_ |  |  |  |
| `status` _[DataScienceClusterStatus](#datascienceclusterstatus-v3)_ |  |  |  |


#### DataScienceClusterSpec (v3)



DataScienceClusterSpec defines the desired state of the cluster.



_Appears in:_
- [DataScienceCluster](#datasciencecluster-v3)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `components` _[Components](#components-v3)_ | Override and fine tune specific component configurations. |  |  |


#### DataScienceClusterStatus (v3)



DataScienceClusterStatus defines the observed state of DataScienceCluster.



_Appears in:_
- [DataScienceCluster](#datasciencecluster-v3)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `relatedObjects` _[ObjectReference](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectreference-v1-core) array_ | RelatedObjects is a list of objects created and maintained by this operator.<br />Object references will be added to this list after they have been created AND found in the cluster. |  |  |
| `errorMessage` _string_ |  |  |  |
| `components` _[ComponentsStatus](#componentsstatus-v3)_ | Expose component's specific status |  |  |
| `release` _[Release](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#Release)_ | Version and release type |  |  |



## dscinitialization.opendatahub.io/services







## dscinitialization.opendatahub.io/v1

Package v1 contains API Schema definitions for the dscinitialization v1 API group

### Resource Types
- [DSCInitialization](#dscinitialization)



#### DSCInitialization



DSCInitialization is the Schema for the dscinitializations API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `dscinitialization.opendatahub.io/v1` | | |
| `kind` _string_ | `DSCInitialization` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[DSCInitializationSpec](#dscinitializationspec)_ |  |  |  |
| `status` _[DSCInitializationStatus](#dscinitializationstatus)_ |  |  |  |


#### DSCInitializationSpec



DSCInitializationSpec defines the desired state of DSCInitialization.



_Appears in:_
- [DSCInitialization](#dscinitialization)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `applicationsNamespace` _string_ | Namespace for applications to be installed, non-configurable, default to "opendatahub" | opendatahub | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |
| `monitoring` _[DSCIMonitoring](#dscimonitoring)_ | Enable monitoring on specified namespace |  |  |
| `trustedCABundle` _[TrustedCABundleSpec](#trustedcabundlespec)_ | When set to `Managed`, adds odh-trusted-ca-bundle Configmap to all namespaces that includes<br />cluster-wide Trusted CA Bundle in .data["ca-bundle.crt"].<br />Additionally, this fields allows admins to add custom CA bundles to the configmap using the .CustomCABundle field. |  |  |
| `devFlags` _[DevFlags](#devflags)_ | Internal development useful field to test customizations.<br />This is not recommended to be used in production environment. |  |  |


#### DSCInitializationStatus



DSCInitializationStatus defines the observed state of DSCInitialization.



_Appears in:_
- [DSCInitialization](#dscinitialization)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `phase` _string_ | Phase describes the Phase of DSCInitializationStatus<br />This is used by OLM UI to provide status information to the user |  |  |
| `conditions` _Condition array_ | Conditions describes the state of the DSCInitializationStatus resource |  |  |
| `relatedObjects` _[ObjectReference](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectreference-v1-core) array_ | RelatedObjects is a list of objects created and maintained by this operator.<br />Object references will be added to this list after they have been created AND found in the cluster |  |  |
| `errorMessage` _string_ |  |  |  |
| `release` _[Release](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#Release)_ | Version and release type |  |  |


#### DevFlags



DevFlags defines list of fields that can be used by developers to test customizations. This is not recommended
to be used in production environment.



_Appears in:_
- [DSCInitializationSpec](#dscinitializationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `manifestsUri` _string_ | ## DEPRECATED ## : ManifestsUri set on DSCI is not maintained.<br />Custom manifests uri for odh-manifests |  |  |
| `logmode` _string_ | ## DEPRECATED ##: Ignored, use LogLevel instead | production | Enum: [devel development prod production default] <br /> |
| `logLevel` _string_ | Override Zap log level. Can be "debug", "info", "error" or a number (more verbose). |  |  |


#### TrustedCABundleSpec







_Appears in:_
- [DSCInitializationSpec](#dscinitializationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | managementState indicates whether and how the operator should manage customized CA bundle | Removed | Enum: [Managed Removed Unmanaged] <br /> |
| `customCABundle` _string_ | A custom CA bundle that will be available for  all  components in the<br />Data Science Cluster(DSC). This bundle will be stored in odh-trusted-ca-bundle<br />ConfigMap .data.odh-ca-bundle.crt . |  |  |



## dscinitialization.opendatahub.io/v2

Package v2 contains API Schema definitions for the dscinitialization v2 API group.

### Resource Types
- [DSCInitialization](#dscinitialization)



#### DSCInitialization



DSCInitialization is the Schema for the dscinitializations API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `dscinitialization.opendatahub.io/v2` | | |
| `kind` _string_ | `DSCInitialization` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[DSCInitializationSpec](#dscinitializationspec)_ |  |  |  |
| `status` _[DSCInitializationStatus](#dscinitializationstatus)_ |  |  |  |


#### DSCInitializationSpec



DSCInitializationSpec defines the desired state of DSCInitialization.



_Appears in:_
- [DSCInitialization](#dscinitialization)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `applicationsNamespace` _string_ | Namespace for applications to be installed, non-configurable, default to "opendatahub" | opendatahub | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |
| `monitoring` _[DSCIMonitoring](#dscimonitoring)_ | Enable monitoring on specified namespace |  |  |
| `trustedCABundle` _[TrustedCABundleSpec](#trustedcabundlespec)_ | When set to `Managed`, adds odh-trusted-ca-bundle Configmap to all namespaces that includes<br />cluster-wide Trusted CA Bundle in .data["ca-bundle.crt"].<br />Additionally, this fields allows admins to add custom CA bundles to the configmap using the .CustomCABundle field. |  |  |
| `devFlags` _[DevFlags](#devflags)_ | Internal development useful field to test customizations.<br />This is not recommended to be used in production environment. |  |  |


#### DSCInitializationStatus



DSCInitializationStatus defines the observed state of DSCInitialization.



_Appears in:_
- [DSCInitialization](#dscinitialization)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `phase` _string_ | Phase describes the Phase of DSCInitializationStatus<br />This is used by OLM UI to provide status information to the user |  |  |
| `conditions` _Condition array_ | Conditions describes the state of the DSCInitializationStatus resource |  |  |
| `relatedObjects` _[ObjectReference](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectreference-v1-core) array_ | RelatedObjects is a list of objects created and maintained by this operator.<br />Object references will be added to this list after they have been created AND found in the cluster |  |  |
| `errorMessage` _string_ |  |  |  |
| `release` _[Release](https://pkg.go.dev/github.com/opendatahub-io/opendatahub-operator/v2/api/common#Release)_ | Version and release type |  |  |


#### DevFlags



DevFlags defines list of fields that can be used by developers to test customizations. This is not recommended
to be used in production environment.



_Appears in:_
- [DSCInitializationSpec](#dscinitializationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `logLevel` _string_ | Override Zap log level. Can be "debug", "info", "error" or a number (more verbose). |  |  |


#### TrustedCABundleSpec







_Appears in:_
- [DSCInitializationSpec](#dscinitializationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | managementState indicates whether and how the operator should manage customized CA bundle | Removed | Enum: [Managed Removed Unmanaged] <br /> |
| `customCABundle` _string_ | A custom CA bundle that will be available for  all  components in the<br />Data Science Cluster(DSC). This bundle will be stored in odh-trusted-ca-bundle<br />ConfigMap .data.odh-ca-bundle.crt . |  |  |



## infrastructure.opendatahub.io/v1


### Resource Types
- [HardwareProfile](#hardwareprofile)





#### CertType

_Underlying type:_ _string_





_Appears in:_
- [CertificateSpec](#certificatespec)

| Field | Description |
| --- | --- |
| `SelfSigned` | SelfSigned requests an automatically issued TLS certificate. On XKS, the required<br />cert-manager dependency issues and renews the certificate using the resolved issuer<br />(see IssuerRef). On OpenShift, the operator generates a self-signed certificate.<br /> |
| `Provided` |  |
| `OpenshiftDefaultIngress` | OpenshiftDefaultIngress uses the cluster's default ingress certificate (OpenShift only).<br /> |


#### CertificateSpec



CertificateSpec represents the specification of the certificate securing communications of
an Istio Gateway.



_Appears in:_
- [GatewayConfigSpec](#gatewayconfigspec)
- [GatewaySpec](#gatewayspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `secretName` _string_ | SecretName specifies the name of the Kubernetes Secret resource that contains a<br />TLS certificate secure HTTP communications for the KNative network. |  |  |
| `type` _[CertType](#certtype)_ | Type specifies if the TLS certificate should be generated automatically, or if the certificate<br />is provided by the user. Allowed values are:<br />* SelfSigned: A certificate is generated automatically; on XKS, cert-manager issues it.<br />* Provided: Pre-existence of the TLS Secret (see SecretName) with a valid certificate is assumed.<br />* OpenshiftDefaultIngress: Uses the cluster's default ingress certificate (OpenShift only).<br />When unset, the operator selects a platform-appropriate default: OpenshiftDefaultIngress on<br />OpenShift and SelfSigned on XKS (vanilla Kubernetes), where cert-manager issues the<br />certificate. A static CRD default is intentionally omitted so this platform-aware selection<br />can apply; see handleCertificates. |  | Enum: [SelfSigned Provided OpenshiftDefaultIngress] <br /> |
| `issuerRef` _[IssuerRef](#issuerref)_ | IssuerRef optionally overrides the cert-manager issuer used on XKS. The gateway TLS certificate<br />uses it when Type=SelfSigned; the kube-auth-proxy TLS certificate uses it whenever the auth proxy<br />is enabled. This field is ignored on OpenShift. |  |  |




#### DRASpec



DRASpec defines the Dynamic Resource Allocation configuration for a HardwareProfile.



_Appears in:_
- [HardwareProfileSpec](#hardwareprofilespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `resourceClaimTemplateName` _string_ | ResourceClaimTemplateName names a pre-existing ResourceClaimTemplate in the workload's<br />namespace. The consuming module validates that the object exists at admission time. |  | MaxLength: 253 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` <br />Required: \{\} <br /> |


#### GatewaySpec



GatewaySpec represents the configuration of the Ingress Gateways.



_Appears in:_
- [ServingSpec](#servingspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `domain` _string_ | Domain specifies the host name for intercepting incoming requests.<br />Most likely, you will want to use a wildcard name, like *.example.com.<br />If not set, the domain of the OpenShift Ingress is used.<br />If you choose to generate a certificate, this is the domain used for the certificate request. |  |  |
| `certificate` _[CertificateSpec](#certificatespec)_ | Certificate specifies configuration of the TLS certificate securing communication<br />for the gateway. |  |  |


#### HardwareIdentifier







_Appears in:_
- [HardwareProfileSpec](#hardwareprofilespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `displayName` _string_ | The display name of identifier. |  |  |
| `identifier` _string_ | The resource identifier of the hardware device. |  |  |
| `minCount` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#intorstring-intstr-util)_ | The minimum count can be an integer or a string. |  |  |
| `maxCount` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#intorstring-intstr-util)_ | The maximum count can be an integer or a string. |  |  |
| `defaultCount` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#intorstring-intstr-util)_ | The default count can be an integer or a string. |  |  |
| `resourceType` _string_ | The type of identifier. could be "CPU", "Memory", or "Accelerator". Leave it undefined for the other types. |  | Enum: [CPU Memory Accelerator] <br /> |


#### HardwareProfile



HardwareProfile is the Schema for the hardwareprofiles API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `infrastructure.opendatahub.io/v1` | | |
| `kind` _string_ | `HardwareProfile` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HardwareProfileSpec](#hardwareprofilespec)_ |  |  |  |
| `status` _[HardwareProfileStatus](#hardwareprofilestatus)_ |  |  |  |


#### HardwareProfileSpec



HardwareProfileSpec defines the desired state of HardwareProfile.



_Appears in:_
- [HardwareProfile](#hardwareprofile)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `identifiers` _[HardwareIdentifier](#hardwareidentifier) array_ | The array of identifiers |  |  |
| `scheduling` _[SchedulingSpec](#schedulingspec)_ | SchedulingSpec specifies how workloads using this hardware profile should be scheduled. |  |  |
| `dra` _[DRASpec](#draspec)_ | DRA references an existing Dynamic Resource Allocation ResourceClaimTemplate that workloads<br />using this hardware profile should attach. The referenced object must already exist in the<br />workload's namespace and is not created, owned, or cleaned up by the operator. |  |  |


#### HardwareProfileStatus



HardwareProfileStatus defines the observed state of HardwareProfile.



_Appears in:_
- [HardwareProfile](#hardwareprofile)



#### IssuerRef



IssuerRef configures an optional cert-manager issuer override for XKS certificates created by
the gateway service. When unset (or with empty fields), the platform default issuer is used,
resolved from the operator's RHAI_ISSUER_REF_* environment variables (e.g. rhai-ca-issuer on RHOAI).



_Appears in:_
- [CertificateSpec](#certificatespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name of the cert-manager issuer. When empty, the platform default issuer name is used. |  | MaxLength: 253 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` <br /> |
| `kind` _string_ | Kind of the cert-manager issuer.<br />When empty, the operator environment is used, falling back to ClusterIssuer. |  | Enum: [Issuer ClusterIssuer] <br /> |


#### KueueSchedulingSpec



KueueSchedulingSpec defines queue-based scheduling configuration.



_Appears in:_
- [SchedulingSpec](#schedulingspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `localQueueName` _string_ | LocalQueueName specifies the name of the local queue to use for workload scheduling.<br />When specified, workloads using this hardware profile will be submitted to the<br />specified queue and the queue's configuration will determine the actual node<br />placement and tolerations. |  | MinLength: 1 <br />Required: \{\} <br /> |
| `priorityClass` _string_ | PriorityClass specifies the name of the WorkloadPriorityClass associated with the HardwareProfile. |  |  |


#### NodeSchedulingSpec



NodeSchedulingSpec defines direct node scheduling configuration.



_Appears in:_
- [SchedulingSpec](#schedulingspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `nodeSelector` _object (keys:string, values:string)_ | NodeSelector specifies the node selector to use for direct node scheduling.<br />Workloads will be scheduled only on nodes that match all the specified labels. |  |  |
| `tolerations` _[Toleration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#toleration-v1-core) array_ | Tolerations specifies the tolerations to apply to workloads for direct node scheduling.<br />These tolerations allow workloads to be scheduled on nodes with matching taints. |  |  |


#### SchedulingSpec



SchedulingSpec allows for specifying either kueue-based scheduling or direct node scheduling.
CEL Rule 1: If schedulingType is "Queue", the 'kueue' field (with a non-empty localQueueName) must be set, and the 'node' field must not be set.
CEL Rule 2: If schedulingType is "Node", the 'node' field must be set, and the 'kueue' field must not be set.



_Appears in:_
- [HardwareProfileSpec](#hardwareprofilespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _[SchedulingType](#schedulingtype)_ | SchedulingType is the scheduling method discriminator.<br />Users must set this value to indicate which scheduling method to use.<br />The value of this field should match exactly one configured scheduling method.<br />Valid values are "Queue" and "Node". |  | Enum: [Queue Node] <br />Required: \{\} <br /> |
| `kueue` _[KueueSchedulingSpec](#kueueschedulingspec)_ | Kueue specifies queue-based scheduling configuration.<br />This field is only valid when schedulingType is "Queue". |  |  |
| `node` _[NodeSchedulingSpec](#nodeschedulingspec)_ | node specifies direct node scheduling configuration.<br />This field is only valid when schedulingType is "Node". |  |  |


#### SchedulingType

_Underlying type:_ _string_

SchedulingType defines the scheduling method for the hardware profile.



_Appears in:_
- [SchedulingSpec](#schedulingspec)

| Field | Description |
| --- | --- |
| `Queue` | QueueScheduling indicates that workloads should be scheduled through a queue.<br /> |
| `Node` | NodeScheduling indicates that workloads should be scheduled directly to nodes.<br /> |





## infrastructure.opendatahub.io/v1alpha1

Package v1alpha1 contains API Schema definitions for the infrastructure v1alpha1 API group.

### Resource Types
- [HardwareProfile](#hardwareprofile)



#### DRASpec



DRASpec defines the Dynamic Resource Allocation configuration for a HardwareProfile.



_Appears in:_
- [HardwareProfileSpec](#hardwareprofilespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `resourceClaimTemplateName` _string_ | ResourceClaimTemplateName names a pre-existing ResourceClaimTemplate in the workload's<br />namespace. The consuming module validates that the object exists at admission time. |  | MaxLength: 253 <br />MinLength: 1 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` <br />Required: \{\} <br /> |


#### HardwareIdentifier







_Appears in:_
- [HardwareProfileSpec](#hardwareprofilespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `displayName` _string_ | The display name of identifier. |  |  |
| `identifier` _string_ | The resource identifier of the hardware device. |  |  |
| `minCount` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#intorstring-intstr-util)_ | The minimum count can be an integer or a string. |  |  |
| `maxCount` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#intorstring-intstr-util)_ | The maximum count can be an integer or a string. |  |  |
| `defaultCount` _[IntOrString](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#intorstring-intstr-util)_ | The default count can be an integer or a string. |  |  |
| `resourceType` _string_ | The type of identifier. could be "CPU", "Memory", or "Accelerator". Leave it undefined for the other types. |  | Enum: [CPU Memory Accelerator] <br /> |


#### HardwareProfile



HardwareProfile is the Schema for the hardwareprofiles API.





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `infrastructure.opendatahub.io/v1alpha1` | | |
| `kind` _string_ | `HardwareProfile` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[HardwareProfileSpec](#hardwareprofilespec)_ |  |  |  |
| `status` _[HardwareProfileStatus](#hardwareprofilestatus)_ |  |  |  |


#### HardwareProfileSpec



HardwareProfileSpec defines the desired state of HardwareProfile.



_Appears in:_
- [HardwareProfile](#hardwareprofile)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `identifiers` _[HardwareIdentifier](#hardwareidentifier) array_ | The array of identifiers |  |  |
| `scheduling` _[SchedulingSpec](#schedulingspec)_ | SchedulingSpec specifies how workloads using this hardware profile should be scheduled. |  |  |
| `dra` _[DRASpec](#draspec)_ | DRA is mirrored here to preserve the field during conversion to and from v1.<br />It is not consumed by any v1alpha1 code path. |  |  |


#### HardwareProfileStatus



HardwareProfileStatus defines the observed state of HardwareProfile.



_Appears in:_
- [HardwareProfile](#hardwareprofile)



#### KueueSchedulingSpec



KueueSchedulingSpec defines queue-based scheduling configuration.



_Appears in:_
- [SchedulingSpec](#schedulingspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `localQueueName` _string_ | LocalQueueName specifies the name of the local queue to use for workload scheduling.<br />When specified, workloads using this hardware profile will be submitted to the<br />specified queue and the queue's configuration will determine the actual node<br />placement and tolerations. |  | MinLength: 1 <br />Required: \{\} <br /> |
| `priorityClass` _string_ | PriorityClass specifies the name of the WorkloadPriorityClass associated with the HardwareProfile. |  |  |


#### NodeSchedulingSpec



NodeSchedulingSpec defines direct node scheduling configuration.



_Appears in:_
- [SchedulingSpec](#schedulingspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `nodeSelector` _object (keys:string, values:string)_ | NodeSelector specifies the node selector to use for direct node scheduling.<br />Workloads will be scheduled only on nodes that match all the specified labels. |  |  |
| `tolerations` _[Toleration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#toleration-v1-core) array_ | Tolerations specifies the tolerations to apply to workloads for direct node scheduling.<br />These tolerations allow workloads to be scheduled on nodes with matching taints. |  |  |


#### SchedulingSpec



SchedulingSpec allows for specifying either kueue-based scheduling or direct node scheduling.
CEL Rule 1: If schedulingType is "Queue", the 'kueue' field (with a non-empty localQueueName) must be set, and the 'node' field must not be set.
CEL Rule 2: If schedulingType is "Node", the 'node' field must be set, and the 'kueue' field must not be set.



_Appears in:_
- [HardwareProfileSpec](#hardwareprofilespec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _[SchedulingType](#schedulingtype)_ | SchedulingType is the scheduling method discriminator.<br />Users must set this value to indicate which scheduling method to use.<br />The value of this field should match exactly one configured scheduling method.<br />Valid values are "Queue" and "Node". |  | Enum: [Queue Node] <br />Required: \{\} <br /> |
| `kueue` _[KueueSchedulingSpec](#kueueschedulingspec)_ | Kueue specifies queue-based scheduling configuration.<br />This field is only valid when schedulingType is "Queue". |  |  |
| `node` _[NodeSchedulingSpec](#nodeschedulingspec)_ | node specifies direct node scheduling configuration.<br />This field is only valid when schedulingType is "Node". |  |  |


#### SchedulingType

_Underlying type:_ _string_

SchedulingType defines the scheduling method for the hardware profile.



_Appears in:_
- [SchedulingSpec](#schedulingspec)

| Field | Description |
| --- | --- |
| `Queue` | QueueScheduling indicates that workloads should be scheduled through a queue.<br /> |
| `Node` | NodeScheduling indicates that workloads should be scheduled directly to nodes.<br /> |



## services.platform.opendatahub.io/v1alpha1

Package v1 contains API Schema definitions for the services v1 API group

### Resource Types
- [Auth](#auth)
- [GatewayConfig](#gatewayconfig)



#### AdditionalIngress



AdditionalIngress defines an additional Gateway.



_Appears in:_
- [AdditionalIngresses](#additionalingresses)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the Gateway name and stable identity of this ingress.<br />The 36-character limit keeps Istio's <Gateway>-<GatewayClass> Service name within 63 characters. |  | MaxLength: 36 <br />Pattern: `^[a-z]([-a-z0-9]*[a-z0-9])?$` <br />Required: \{\} <br /> |
| `hostname` _string_ | Hostname is the externally visible hostname for this ingress. |  | MaxLength: 253 <br />Pattern: `^([a-z0-9]([-a-z0-9]\{0,61\}[a-z0-9])?)(\.([a-z0-9]([-a-z0-9]\{0,61\}[a-z0-9])?))*$` <br />Required: \{\} <br /> |
| `ingressControllerName` _string_ | IngressControllerName is the IngressController whose Route admission is used for readiness. |  | MaxLength: 63 <br />Pattern: `^[a-z]([-a-z0-9]*[a-z0-9])?$` <br />Required: \{\} <br /> |
| `routeLabels` _object (keys:string, values:string)_ | RouteLabels are applied to the bridge Route and can match the target<br />IngressController route selector. They do not prevent other matching<br />IngressControllers from admitting the Route. |  | MinProperties: 1 <br />Required: \{\} <br /> |
| `auth` _[AdditionalIngressAuth](#additionalingressauth)_ | Auth configures this ingress's client credentials and auth proxy capacity.<br />Authentication mode and provider settings are inherited from the default gateway. | \{  \} |  |


#### AdditionalIngressAuth



AdditionalIngressAuth defines authentication configuration for an additional ingress.



_Appears in:_
- [AdditionalIngress](#additionalingress)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `oidc` _[AdditionalIngressOIDCConfig](#additionalingressoidcconfig)_ | OIDC supplies this ingress's distinct client identity in OIDC mode.<br />Required in OIDC mode; omit in integrated OpenShift OAuth mode, where the<br />operator generates a distinct OAuthClient. The issuer comes from spec.oidc. |  |  |
| `maxReplicas` _integer_ | MaxReplicas is the maximum number of replicas for this ingress's auth proxy.<br />The minimum remains fixed at 2. This does not configure the default proxy.<br />A value of 2 fixes the HPA minimum and maximum at two replicas. | 10 | Maximum: 10 <br />Minimum: 2 <br /> |


#### AdditionalIngressOIDCConfig



AdditionalIngressOIDCConfig defines client credentials without provider overrides.



_Appears in:_
- [AdditionalIngressAuth](#additionalingressauth)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `clientID` _string_ | ClientID is distinct from the default ingress and sibling ingress client IDs. |  | MinLength: 1 <br />Required: \{\} <br /> |
| `clientSecretRef` _[SecretKeySelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#secretkeyselector-v1-core)_ | ClientSecretRef references an administrator-managed Secret containing the client secret.<br />Each ingress must reference a distinct Secret, including from the default ingress.<br />The operator must not own or delete this source Secret.<br />Name and key must be nonempty; optional must be omitted or false. |  | Required: \{\} <br /> |
| `secretNamespace` _string_ | SecretNamespace is the source Secret's namespace; defaults to the gateway namespace. |  | MaxLength: 63 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br /> |


#### AdditionalIngressStatus



AdditionalIngressStatus reports readiness for one additional ingress.



_Appears in:_
- [GatewayConfigStatus](#gatewayconfigstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the stable identity of the configured ingress. |  |  |
| `hostname` _string_ | Hostname is the configured externally visible hostname. |  |  |
| `gatewayRef` _[GatewayReference](#gatewayreference)_ | GatewayRef identifies the operator-managed Gateway for component HTTPRoute parentRefs.<br />The reference remains published while the ingress is configured, regardless of readiness. |  |  |
| `conditions` _Condition array_ | Conditions report Gateway, Route, authentication, and aggregate readiness. |  |  |


#### AdditionalIngresses

_Underlying type:_ _[AdditionalIngress](#additionalingress)_

AdditionalIngresses is the collection of additional Gateway definitions.



_Appears in:_
- [GatewayConfigSpec](#gatewayconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the Gateway name and stable identity of this ingress.<br />The 36-character limit keeps Istio's <Gateway>-<GatewayClass> Service name within 63 characters. |  | MaxLength: 36 <br />Pattern: `^[a-z]([-a-z0-9]*[a-z0-9])?$` <br />Required: \{\} <br /> |
| `hostname` _string_ | Hostname is the externally visible hostname for this ingress. |  | MaxLength: 253 <br />Pattern: `^([a-z0-9]([-a-z0-9]\{0,61\}[a-z0-9])?)(\.([a-z0-9]([-a-z0-9]\{0,61\}[a-z0-9])?))*$` <br />Required: \{\} <br /> |
| `ingressControllerName` _string_ | IngressControllerName is the IngressController whose Route admission is used for readiness. |  | MaxLength: 63 <br />Pattern: `^[a-z]([-a-z0-9]*[a-z0-9])?$` <br />Required: \{\} <br /> |
| `routeLabels` _object (keys:string, values:string)_ | RouteLabels are applied to the bridge Route and can match the target<br />IngressController route selector. They do not prevent other matching<br />IngressControllers from admitting the Route. |  | MinProperties: 1 <br />Required: \{\} <br /> |
| `auth` _[AdditionalIngressAuth](#additionalingressauth)_ | Auth configures this ingress's client credentials and auth proxy capacity.<br />Authentication mode and provider settings are inherited from the default gateway. | \{  \} |  |


#### Alerting



Alerting configuration for Prometheus



_Appears in:_
- [DSCIMonitoring](#dscimonitoring)
- [MonitoringCommonSpec](#monitoringcommonspec)



#### Auth



Auth is the Schema for the auths API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `services.platform.opendatahub.io/v1alpha1` | | |
| `kind` _string_ | `Auth` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[AuthSpec](#authspec)_ |  |  |  |
| `status` _[AuthStatus](#authstatus)_ |  |  |  |


#### AuthSpec



AuthSpec defines the desired state of Auth



_Appears in:_
- [Auth](#auth)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `adminGroups` _string array_ | AdminGroups cannot contain 'system:authenticated' (security risk) or empty strings, and must not be empty |  |  |
| `allowedGroups` _string array_ | AllowedGroups cannot contain empty strings, but 'system:authenticated' is allowed for general access |  |  |


#### AuthStatus



AuthStatus defines the observed state of Auth



_Appears in:_
- [Auth](#auth)



#### CookieConfig



CookieConfig defines cookie settings for OAuth2 proxy



_Appears in:_
- [GatewayConfigSpec](#gatewayconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `expire` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#duration-v1-meta)_ | Expire duration for OAuth2 proxy session cookie (e.g., "24h", "8h")<br />This controls how long the session cookie is valid before requiring re-authentication. | 24h |  |
| `refresh` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#duration-v1-meta)_ | Refresh duration for OAuth2 proxy to refresh access tokens (e.g., "2h", "1h", "30m")<br />This must be LESS than the OIDC provider's Access Token Lifespan to avoid token expiration.<br />For example, if Keycloak Access Token Lifespan is 1 hour, set this to "30m" or "45m". | 1h |  |


#### DSCIMonitoring







_Appears in:_
- [DSCInitializationSpec](#dscinitializationspec)
- [DSCInitializationSpec](#dscinitializationspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `managementState` _[ManagementState](https://pkg.go.dev/github.com/openshift/api/operator/v1#ManagementState)_ | Set to one of the following values:<br />- "Managed" : the operator is actively managing the component and trying to keep it active.<br />              It will only upgrade the component if it is safe to do so<br />- "Removed" : the operator is actively managing the component and will not install it,<br />              or if it is installed, the operator will try to remove it |  | Enum: [Managed Removed] <br /> |
| `namespace` _string_ | monitoring spec exposed to DSCI api<br />Namespace for monitoring if it is enabled | opendatahub | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |
| `metrics` _[Metrics](#metrics)_ | metrics collection |  |  |
| `traces` _[Traces](#traces)_ | Tracing configuration for OpenTelemetry instrumentation |  |  |
| `alerting` _[Alerting](#alerting)_ | Alerting configuration for Prometheus |  |  |
| `logs` _[Logs](#logs)_ | Logs configures cluster log forwarding via the ClusterLogForwarder operator. |  |  |
| `usageLogs` _[UsageLogs](#usagelogs)_ | UsageLogs configures usage log collection and forwarding to Loki. |  |  |
| `collectorReplicas` _integer_ | CollectorReplicas specifies the number of replicas in opentelemetry-collector. If not set, it defaults<br />to 1 on single-node clusters and 2 on multi-node clusters. |  |  |


#### GatewayConfig



GatewayConfig is the Schema for the gatewayconfigs API





| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `apiVersion` _string_ | `services.platform.opendatahub.io/v1alpha1` | | |
| `kind` _string_ | `GatewayConfig` | | |
| `kind` _string_ | Kind is a string value representing the REST resource this object represents.<br />Servers may infer this from the endpoint the client submits requests to.<br />Cannot be updated.<br />In CamelCase.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#types-kinds |  |  |
| `apiVersion` _string_ | APIVersion defines the versioned schema of this representation of an object.<br />Servers should convert recognized schemas to the latest internal value, and<br />may reject unrecognized values.<br />More info: https://git.k8s.io/community/contributors/devel/sig-architecture/api-conventions.md#resources |  |  |
| `metadata` _[ObjectMeta](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#objectmeta-v1-meta)_ | Refer to Kubernetes API documentation for fields of `metadata`. |  |  |
| `spec` _[GatewayConfigSpec](#gatewayconfigspec)_ |  |  |  |
| `status` _[GatewayConfigStatus](#gatewayconfigstatus)_ |  |  |  |


#### GatewayConfigSpec



GatewayConfigSpec defines the desired state of GatewayConfig



_Appears in:_
- [GatewayConfig](#gatewayconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ingressMode` _[IngressMode](#ingressmode)_ | IngressMode specifies how the Gateway is exposed externally.<br />"OcpRoute" uses ClusterIP with OpenShift Routes (OpenShift only).<br />"LoadBalancer" uses a LoadBalancer service type (requires cloud or MetalLB). |  | Enum: [OcpRoute LoadBalancer] <br /> |
| `ocpRoute` _[OCPRouteConfig](#ocprouteconfig)_ | OCPRoute configures the OpenShift Route exposing the default shared Gateway.<br />These settings are only valid in OcpRoute mode and do not configure an external load balancer.<br />Remove this field when switching to LoadBalancer mode. |  |  |
| `oidc` _[OIDCConfig](#oidcconfig)_ | OIDC configuration (used when cluster is in OIDC authentication mode) |  |  |
| `certificate` _[CertificateSpec](#certificatespec)_ | Certificate specifies configuration of the TLS certificate securing communication for the gateway. |  |  |
| `domain` _string_ | Domain specifies the host name for intercepting incoming requests.<br />Most likely, you will want to use a wildcard name, like *.example.com.<br />If not set, the cluster's default ingress domain is used (when available).<br />On Kubernetes clusters without a discoverable ingress domain, this field is required.<br />If you choose to generate a certificate, this is the domain used for the certificate request.<br />Example: *.example.com, example.com, apps.example.com |  | Pattern: `^(\*\.)?([a-z0-9]([-a-z0-9]*[a-z0-9])?\.)*[a-z0-9]([-a-z0-9]*[a-z0-9])?$` <br /> |
| `subdomain` _string_ | Subdomain configuration for the GatewayConfig<br />Example: my-gateway, custom-gateway |  | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)$` <br /> |
| `cookie` _[CookieConfig](#cookieconfig)_ | Cookie configuration (applies to both OIDC and OpenShift OAuth) |  |  |
| `authTimeout` _string_ | AuthTimeout is the duration Envoy waits for auth proxy responses.<br />Requests timeout with 403 if exceeded.<br />Deprecated: Use AuthProxyTimeout instead. |  | Pattern: `^([0-9]+(\.[0-9]+)?(ns\|us\|µs\|ms\|s\|m\|h))+$` <br /> |
| `authProxyTimeout` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#duration-v1-meta)_ | AuthProxyTimeout defines the timeout for external authorization service calls (e.g., "5s", "10s")<br />This controls how long Envoy waits for a response from the authentication proxy before timing out 403 response. |  |  |
| `authProxyMaxReplicas` _integer_ | AuthProxyMaxReplicas is the maximum number of replicas for the default gateway's auth proxy.<br />The HPA minimum is fixed at 2; setting the maximum to 2 fixes the replica count.<br />Additional ingress proxies are configured independently through their auth.maxReplicas. | 10 | Maximum: 10 <br />Minimum: 2 <br /> |
| `networkPolicy` _[NetworkPolicyConfig](#networkpolicyconfig)_ | NetworkPolicy configures NetworkPolicy behavior for kube-auth-proxy.<br />It is retained for backward compatibility and has no effect; the operator<br />always manages the kube-auth-proxy NetworkPolicy.<br />Deprecated: This setting is ignored and will be removed in a future API version. |  |  |
| `providerCASecretName` _string_ | ProviderCASecretName is the name of the secret containing the CA certificate for the authentication provider.<br />Used when the OAuth/OIDC provider uses a self-signed or custom CA certificate.<br />Secret must exist in the gateway namespace and contain a 'ca.crt' key with the PEM-encoded CA certificate. |  |  |
| `verifyProviderCertificate` _boolean_ | VerifyProviderCertificate controls TLS certificate verification for the authentication provider.<br />When true (default), certificates are verified against the system trust store and providerCASecretName.<br />When false, certificate verification is disabled (development/testing only).<br />WARNING: Setting this to false disables security and should only be used in non-production environments.<br />For production use with self-signed certificates, use ProviderCASecretName instead. | true |  |
| `enableK8sTokenValidation` _boolean_ | EnableK8sTokenValidation enables Kubernetes service account token validation via TokenReview API.<br />When enabled, kube-auth-proxy validates bearer tokens as service account tokens alongside OAuth/OIDC authentication.<br />This allows service accounts to authenticate via bearer tokens while human users authenticate via OAuth/OIDC. | true |  |
| `tokenReview` _[TokenReviewConfig](#tokenreviewconfig)_ | TokenReview configures the rate limiting and caching behavior of Kubernetes TokenReview API calls<br />used for service account token validation.<br />If not set, kube-auth-proxy uses built-in defaults (QPS=50, Burst=100, CacheTTL=10s).<br />These settings only take effect when EnableK8sTokenValidation is true. |  |  |
| `additionalIngresses` _[AdditionalIngresses](#additionalingresses)_ | AdditionalIngresses defines additional Gateways managed by GatewayConfig.<br />Component controllers manage the HTTPRoutes attached to these Gateways. |  |  |


#### GatewayConfigStatus



GatewayConfigStatus defines the observed state of GatewayConfig



_Appears in:_
- [GatewayConfig](#gatewayconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `domain` _string_ | Domain is the computed gateway domain (subdomain + cluster domain or default)<br />This is the single source of truth for the gateway domain used by all components |  |  |
| `additionalIngresses` _[AdditionalIngressStatus](#additionalingressstatus) array_ | AdditionalIngresses contains configured additional ingresses, including entries that are not ready.<br />Their GatewayReady conditions feed the top-level AdditionalGatewaysReady condition. |  |  |


#### GatewayReference



GatewayReference identifies an operator-managed Gateway by name and namespace.



_Appears in:_
- [AdditionalIngressStatus](#additionalingressstatus)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `name` _string_ | Name is the Gateway name. |  |  |
| `namespace` _string_ | Namespace is the namespace containing the Gateway. |  |  |


#### IngressMode

_Underlying type:_ _string_

IngressMode defines how the Gateway exposes its endpoints externally.

_Validation:_
- Enum: [OcpRoute LoadBalancer]

_Appears in:_
- [GatewayConfigSpec](#gatewayconfigspec)

| Field | Description |
| --- | --- |
| `OcpRoute` | IngressModeOcpRoute uses ClusterIP service with OpenShift Routes (OpenShift only).<br /> |
| `LoadBalancer` | IngressModeLoadBalancer uses a LoadBalancer service type.<br />This requires a load balancer provider (cloud or MetalLB).<br /> |


#### IngressPolicyConfig



IngressPolicyConfig is retained only for backward compatibility.

Deprecated: This configuration is ignored. The operator always manages the
kube-auth-proxy NetworkPolicy.



_Appears in:_
- [NetworkPolicyConfig](#networkpolicyconfig)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled is retained for backward compatibility and has no effect.<br />Deprecated: This setting is ignored. |  | Required: \{\} <br /> |


#### Logs



Logs defines the configuration for cluster log forwarding via the ClusterLogForwarder operator.



_Appears in:_
- [DSCIMonitoring](#dscimonitoring)
- [MonitoringCommonSpec](#monitoringcommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `storage` _[LokiStorageConfig](#lokistorageconfig)_ | Storage configures the LokiStack storage backend for log forwarding.<br />Required: the operator deploys a shared LokiStack used by both log forwarding and usage logs. |  | Required: \{\} <br /> |
| `inferenceNamespaces` _string array_ | InferenceNamespaces lists the namespaces whose application logs should be forwarded to Loki. |  | items:MaxLength: 63 <br />items:Pattern: ^[a-z0-9]([a-z0-9\-]\{0,61\}[a-z0-9])?$ <br /> |


#### LokiStorageConfig



LokiStorageConfig defines storage configuration for LokiStack.



_Appears in:_
- [Logs](#logs)
- [UsageLogs](#usagelogs)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `type` _string_ | Type specifies the storage backend: "s3". |  | Enum: [s3] <br />Required: \{\} <br /> |
| `secretName` _string_ | SecretName is the name of the Secret containing storage credentials.<br />For S3: must contain keys: access_key_id, access_key_secret, bucketnames, endpoint, region, insecure, s3ForcePathStyle |  | MaxLength: 253 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` <br />Required: \{\} <br /> |
| `credentialMode` _string_ | CredentialMode specifies how credentials are provided to LokiStack.<br />Valid values: "static", "token", "token-cco". | static | Enum: [static token token-cco] <br /> |
| `storageClassName` _string_ | StorageClassName specifies the storage class for LokiStack PVCs. | gp3-csi | MaxLength: 253 <br /> |


#### Metrics



Metrics defines the desired state of metrics for the monitoring service



_Appears in:_
- [DSCIMonitoring](#dscimonitoring)
- [MonitoringCommonSpec](#monitoringcommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `storage` _[MetricsStorage](#metricsstorage)_ |  |  |  |
| `builtinDCGMScrapeEnabled` _boolean_ | BuiltinDCGMScrapeEnabled controls the built-in HTTP scrape for DCGM exporter metrics.<br />It defaults to enabled; set false when collecting DCGM through a ServiceMonitor or PodMonitor instead. |  |  |
| `replicas` _integer_ | Replicas specifies the number of replicas in monitoringstack. If not set, it defaults<br />to 1 on single-node clusters and 2 on multi-node clusters. |  | Minimum: 0 <br /> |
| `exporters` _object (keys:string, values:[RawExtension](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#rawextension-runtime-pkg))_ | Exporters defines custom metrics exporters for sending metrics to external observability tools.<br />Each key represents the exporter name, and the value contains the exporter configuration.<br />The configuration follows the OpenTelemetry Collector exporter format.<br />Reserved names 'prometheus' and 'otlp/tempo' cannot be used as they conflict with built-in exporters.<br />Maximum 10 exporters allowed, each config must be less than 10KB (enforced at reconciliation time). |  |  |


#### MetricsStorage



MetricsStorage defines the storage configuration for the monitoring service



_Appears in:_
- [Metrics](#metrics)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `size` _[Quantity](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#quantity-resource-api)_ | Size specifies the storage size for the MonitoringStack (e.g, "5Gi", "10Mi") |  |  |
| `retention` _string_ | Retention specifies how long metrics data should be retained (e.g., "1d", "2w") |  |  |


#### MonitoringCommonSpec



MonitoringCommonSpec spec defines the shared desired state of Monitoring



_Appears in:_
- [DSCIMonitoring](#dscimonitoring)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `namespace` _string_ | monitoring spec exposed to DSCI api<br />Namespace for monitoring if it is enabled | opendatahub | MaxLength: 63 <br />Pattern: `^([a-z0-9]([-a-z0-9]*[a-z0-9])?)?$` <br /> |
| `metrics` _[Metrics](#metrics)_ | metrics collection |  |  |
| `traces` _[Traces](#traces)_ | Tracing configuration for OpenTelemetry instrumentation |  |  |
| `alerting` _[Alerting](#alerting)_ | Alerting configuration for Prometheus |  |  |
| `logs` _[Logs](#logs)_ | Logs configures cluster log forwarding via the ClusterLogForwarder operator. |  |  |
| `usageLogs` _[UsageLogs](#usagelogs)_ | UsageLogs configures usage log collection and forwarding to Loki. |  |  |
| `collectorReplicas` _integer_ | CollectorReplicas specifies the number of replicas in opentelemetry-collector. If not set, it defaults<br />to 1 on single-node clusters and 2 on multi-node clusters. |  |  |


#### NetworkPolicyConfig



NetworkPolicyConfig is retained only for backward compatibility.

Deprecated: This configuration is ignored. The operator always manages the
kube-auth-proxy NetworkPolicy.



_Appears in:_
- [GatewayConfigSpec](#gatewayconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `ingress` _[IngressPolicyConfig](#ingresspolicyconfig)_ | Ingress is retained for backward compatibility and has no effect.<br />Deprecated: This setting is ignored. |  |  |


#### OCPRouteConfig



OCPRouteConfig configures the default shared Gateway's OpenShift Route.



_Appears in:_
- [GatewayConfigSpec](#gatewayconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `serverTimeout` _string_ | ServerTimeout is the maximum server-side inactivity interval enforced by the OpenShift router.<br />It applies to all traffic using the default shared Gateway Route, independently of HTTPRoute timeouts<br />and AuthProxyTimeout. It does not apply to additional ingress Routes or upgraded connections.<br />Specify a positive integer without leading zeros and with a unit of ms, s, m, or h (for example, "330s").<br />The maximum is 2147483647ms, matching HAProxy's supported timeout range.<br />When omitted, the operator sets a 60s Route timeout if the default IngressController's<br />server timeout is below 60s (OpenShift uses 30s when that field is unset).<br />Otherwise, or if the default IngressController is missing or its API is unsupported,<br />no timeout annotation is set. Other lookup errors, including permission and connection<br />failures, fail reconciliation.<br />Automatic behavior reads openshift-ingress-operator/default.<br />Removing this field restores automatic behavior; automatic values are not written to GatewayConfig. |  | MaxLength: 16 <br />Pattern: `^[1-9][0-9]*(ms\|s\|m\|h)$` <br /> |


#### OIDCConfig



OIDCConfig defines OIDC provider configuration



_Appears in:_
- [GatewayConfigSpec](#gatewayconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `issuerURL` _string_ | OIDC issuer URL. Must be an https URL with a non-empty host and no query or<br />fragment component (an OIDC issuer identifier has neither). |  | Format: uri <br />MaxLength: 2048 <br />MinLength: 1 <br />Pattern: `^https://[^?#\s]+$` <br />Required: \{\} <br /> |
| `clientID` _string_ | OIDC client ID |  | Required: \{\} <br /> |
| `clientSecretRef` _[SecretKeySelector](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#secretkeyselector-v1-core)_ | Reference to secret containing client secret |  | Required: \{\} <br /> |
| `secretNamespace` _string_ | Namespace where the client secret is located.<br />If unset, defaults to the gateway namespace. |  |  |
| `scope` _string_ | Scope is a complete replacement for kube-auth-proxy's default OIDC scope<br />("openid email profile"). When set, kube-auth-proxy requests exactly this<br />space-separated scope list instead of the default. Some identity<br />providers (e.g. Azure AD/AKS) require a resource-specific scope, such as<br />"openid APP_ID/.default", to mint an access token for a<br />particular audience.<br />If unset, kube-auth-proxy uses its default scope.<br />When set, scope must include "openid" and use space-separated OAuth scope tokens. |  | MaxLength: 1024 <br />Pattern: `^$\|^([\x21\x23-\x5B\x5D-\x7E]+ )*openid( [\x21\x23-\x5B\x5D-\x7E]+)*$` <br /> |
| `passAccessToken` _boolean_ | PassAccessToken controls whether kube-auth-proxy forwards the raw OIDC<br />access token to the Gateway (via the x-auth-request-access-token header)<br />for downstream services, in addition to the ID token.<br />If unset (false), only the ID token is forwarded, preserving existing<br />GatewayConfig behavior. |  |  |
| `skipClaimsFromProfileURL` _boolean_ | SkipClaimsFromProfileURL disables querying the IdP profile/userinfo URL for missing claims.<br />Set to true when the access token is scoped to an external resource (e.g. AKS)<br />rather than the IdP's userinfo endpoint. |  |  |


#### TokenReviewConfig



TokenReviewConfig defines rate limiting and caching settings for TokenReview API calls.



_Appears in:_
- [GatewayConfigSpec](#gatewayconfigspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `qps` _integer_ | QPS is the maximum queries per second to the Kubernetes API for TokenReview calls.<br />Higher values allow more concurrent token validation requests.<br />If not set, kube-auth-proxy uses its built-in default (50). |  | Minimum: 1 <br /> |
| `burst` _integer_ | Burst is the maximum burst of requests to the Kubernetes API for TokenReview calls.<br />Should be equal to or greater than QPS.<br />If not set, kube-auth-proxy uses its built-in default (100). |  | Minimum: 1 <br /> |
| `cacheTTL` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#duration-v1-meta)_ | CacheTTL is how long validated token results are cached before re-validation (e.g., "10s", "30s").<br />If not set, kube-auth-proxy uses its built-in default (10s). |  |  |


#### Traces



Traces enables and defines the configuration for traces collection.
Built-in Tempo requires storage; exporters-only configs (external backends) omit storage.



_Appears in:_
- [DSCIMonitoring](#dscimonitoring)
- [MonitoringCommonSpec](#monitoringcommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `storage` _[TracesStorage](#tracesstorage)_ | Storage configures the built-in Tempo backend. Omit when using exporters only (external observability). |  |  |
| `sampleRatio` _string_ | SampleRatio determines the sampling rate for traces<br />Value should be between 0.0 (no sampling) and 1.0 (sample all traces) |  | Pattern: `^(0(\.[0-9]+)?\|1(\.0+)?)$` <br /> |
| `tls` _[TracesTLS](#tracestls)_ | TLS configuration for Tempo gRPC connections |  |  |
| `exporters` _object (keys:string, values:[RawExtension](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#rawextension-runtime-pkg))_ | Exporters defines custom trace exporters for sending traces to external observability tools.<br />Each key represents the exporter name, and the value contains the exporter configuration.<br />The configuration follows the OpenTelemetry Collector exporter format. |  |  |


#### TracesStorage



TracesStorage defines the storage configuration for tracing



_Appears in:_
- [Traces](#traces)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `backend` _string_ | Backend defines the storage backend type.<br />Valid values are "pv", "s3", and "gcs". |  | Enum: [pv s3 gcs] <br /> |
| `size` _string_ | Size specifies the size of the storage.<br />This field is optional. |  |  |
| `secret` _string_ | Secret specifies the secret name for storage credentials.<br />This field is required when the backend is not "pv". |  |  |
| `retention` _[Duration](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#duration-v1-meta)_ | Retention specifies how long trace data should be retained globally (e.g., "60m", "10h") |  |  |


#### TracesTLS



TracesTLS defines TLS configuration for trace ingestion and query APIs



_Appears in:_
- [Traces](#traces)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `enabled` _boolean_ | Enabled enables TLS for Tempo OTLP ingestion (gRPC/HTTP) and query APIs (HTTP)<br />TLS is disabled by default to maintain backward compatibility |  |  |
| `certificateSecret` _string_ | CertificateSecret specifies the name of the secret containing TLS certificates<br />If not specified, OpenShift service serving certificates will be used |  |  |
| `caConfigMap` _string_ | CAConfigMap specifies the name of the ConfigMap containing the CA certificate<br />Required for mutual TLS authentication |  |  |


#### UsageLogs



UsageLogs defines the configuration for usage log collection.
A cluster-local store requires storage; forwarding-only configs (a fleet hub) omit storage.



_Appears in:_
- [DSCIMonitoring](#dscimonitoring)
- [MonitoringCommonSpec](#monitoringcommonspec)

| Field | Description | Default | Validation |
| --- | --- | --- | --- |
| `storage` _[LokiStorageConfig](#lokistorageconfig)_ | Storage configures the LokiStack storage backend (S3).<br />When configured, the operator deploys a LokiStack instance and auto-configures the collector endpoint.<br />Omit when forwarding only: no LokiStack is deployed and no object storage is needed. |  |  |
| `size` _string_ | Size selects the LokiStack t-shirt size for the usage-log store. The default<br />reserves 2 CPU and 8Gi per ingester, which does not schedule on smaller<br />clusters; the LokiStack then never reports Ready and the usage-logs collector<br />is never deployed. Ignored when storage is omitted, since no LokiStack is<br />deployed. | 1x.extra-small | Enum: [1x.demo 1x.pico 1x.extra-small 1x.small 1x.medium] <br /> |
| `exporters` _object (keys:string, values:[RawExtension](https://kubernetes.io/docs/reference/generated/kubernetes-api/v1.25/#rawextension-runtime-pkg))_ | Exporters defines additional usage-log exporters, for forwarding a copy of every<br />usage record to an observability backend outside this cluster — typically a<br />LokiStack on an ACM hub that aggregates a fleet. The configuration follows the<br />OpenTelemetry Collector exporter format. The local write is left untouched,<br />making it a dual-write rather than a redirect; with storage omitted they are the<br />only destination and nothing is written locally.<br />Reserved name 'otlphttp/loki' cannot be used.<br />Maximum 10 exporters allowed. |  |  |
| `credentialSecret` _string_ | CredentialSecret names a Secret in the monitoring namespace holding a bearer<br />token under the key 'token', for authenticating to the Exporters' endpoint. It is<br />mounted as a file and read through a 'bearertokenauth/remote' extension, which an<br />exporter selects with auth: \{authenticator: bearertokenauth/remote\}. The token is<br />never written into the collector object, and because the extension re-reads the<br />file, rotating the Secret reaches a running collector. |  | MaxLength: 253 <br />Pattern: `^[a-z0-9]([-a-z0-9]*[a-z0-9])?(\.[a-z0-9]([-a-z0-9]*[a-z0-9])?)*$` <br /> |
| `attributes` _object (keys:string, values:string)_ | Attributes are resource attributes stamped onto records sent to Exporters only,<br />so a cluster identity added here cannot disturb the spoke-local pipeline. Set<br />cluster_name and cluster_id here to attribute records to the cluster that<br />produced them. |  | MaxProperties: 20 <br /> |


