# Secrets generator controller

Uploading secrets in plain text to git repositories is a common security issue
in public repositories. Kustomize doesn't have a proper way of generating
secrets on-demand, this controller adds the capability of generating random
secrets in Openshift that can be used by other apps.

## Basic usage

Create a Kubernetes secret with the `secret-generator.opendatahub.io/name`
annotation, for example:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: example
  annotations:
    secret-generator.opendatahub.io/name: "password"
    secret-generator.opendatahub.io/type: "random"
    secret-generator.opendatahub.io/complexity: "16"
type: Opaque
```

The controller will generate a new secret, with the same name and appending the
suffix `-generated`, including the generated random value in the `.data` field:

```yaml
apiVersion: v1
kind: Secret
metadata:
  name: example-generated
data:
  password: jgKGv6grDaLEMo6r
type: Opaque
```

## Secret types

Generate different secret types based on the
`secret-generator.opendatahub.io/type` annotation:

- **random**: Generate a random string of the length specified in the complexity
  annotation. For example, `jgKGv6grDaLEMo6r` (complexity 16).
- **oauth**: Generate an OAuth cookie secret. For example
  `dURVM2VrQVI5cnZmK0ZkZXFsNDQrdz09` (complexity 16).

## Namespace and ownership restrictions

The controller only honors annotated Secrets in the operator's applications
namespace, resolved the same way the operator's Secret cache is configured:
the single namespace labeled `opendatahub.io/application-namespace=true`, or
`redhat-ods-applications` (the `opendatahub` namespace for community ODH) when
no namespace carries the label. Annotated Secrets in any other namespace are
ignored. OAuthClients created by the controller are labeled
`platform.opendatahub.io/part-of=secretgenerator` and only labeled clients are
deleted when their annotated Secret goes away; clients minted by earlier
operator versions are relabeled once at startup.

The label-based rule applies to self-managed installs. On the managed service
platform the controller always uses `redhat-ods-applications` and never reads
the label. Moving the label to a different namespace is only picked up by the
Secret cache after an operator restart; until then the controller keeps
watching the previously resolved namespace.
