# Data Connect Hub in DSC v2 and v3

DCH uses the same configuration path in both served DSC versions:

```yaml
apiVersion: datasciencecluster.opendatahub.io/v2 # or /v3
kind: DataScienceCluster
metadata:
  name: default-dsc
spec:
  components:
    data:
      dataConnectHub:
        managementState: Managed
```

The optional v2 `data` stanza exposes **DCH only**. Existing v2 Feature Store and
Data Registry fields are unchanged; there is no second competing configuration
path for those capabilities:

| Capability | DSC v2 | DSC v3 |
| --- | --- | --- |
| Feature Store | `components.feastoperator.managementState` | `components.data.featureStore.managementState` |
| Data Registry | `components.feastoperator.dataRegistry` | `components.data.dataRegistry` |
| DCH | `components.data.dataConnectHub` | `components.data.dataConnectHub` |

The platform conversion copies DCH management state, namespace, Gateway, and
TokenReview audiences directly between the two representations. It does not
carry DCH configuration in annotations or block v2 writes because DCH is enabled.
Existing Feast/DR and aggregate status/condition conversions remain unchanged.
The Feast module operator continues to receive the same canonical capability
projection regardless of which DSC version the administrator uses.

Both schemas use the shared DCH type, including platform-specific namespace
defaults, field validation, and the namespace transition rule. A namespace cannot
change while DCH remains Managed; set Removed before relocating. The existing
defaulting hooks also resolve an explicitly empty Managed namespace consistently
in both versions. V3 remains the storage version.

This is an additive API extension, not protection against every outdated client.
A client performing a full-object PUT must retain the new `data` stanza. An old
typed client that discards unknown fields can omit them on replacement; the
server does not automatically reject that omission. Use a client that represents
the updated schema, or a narrowly scoped patch that preserves untouched fields.
