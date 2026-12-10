# Accelerator Metrics Collection in RHOAI

## Overview

This document describes the accelerator metrics collection feature implemented in Red Hat OpenShift AI (RHOAI) via the OpenTelemetry (otel) collector. This feature allows independent collection of hardware accelerator metrics (GPUs, NPUs, TPUs, etc.) into the RHOAI Prometheus instance when monitoring is enabled and properly configured.

## Architecture

The accelerator metrics collection integrates with the existing RHOAI monitoring infrastructure:

1. **Data Source**: NVIDIA DCGM Exporter (deployed by GPU Operator)
2. **Collection**: OpenTelemetry Collector with Prometheus receiver
3. **Storage**: RHOAI Prometheus instance
4. **Processing**: Metric normalization and relabeling for OCP compatibility

## Configuration Requirements

Accelerator metrics collection is enabled when:

1. `.spec.monitoring.managementState` is set to `managed`
2. `.spec.monitoring.metrics` configuration is present

When either condition is not met, accelerator metrics are not scraped.

## Implementation Details

### Template Data Configuration

The monitoring controller support (`monitoring_controller_support.go`) adds an `AcceleratorMetrics` flag to the template data:

```go
templateData["AcceleratorMetrics"] = monitoring.Spec.Metrics != nil
```

### OpenTelemetry Collector Configuration

The otel-collector template (`opentelemetry-collector.tmpl.yaml`) includes a conditional accelerator metrics scrape job:

```yaml
{{- if .AcceleratorMetrics }}
- job_name: 'dcgm-exporter-accelerator-metrics'
  # Scrapes from nvidia-gpu-operator namespace
  # Targets nvidia-dcgm-exporter pods on port 9400
  # Applies OCP normalization via relabeling rules
{{- end }}
```

### OCP Metric Normalization

The implementation applies OpenShift Container Platform (OCP) normalization patterns:

#### DCGM to OCP Metric Name Mapping

The scrape job matches both the legacy DCGM names and the names introduced by
dcgm-exporter 4.9.0, so the collector ingests either exporter version. Legacy
samples are renamed to unit-suffixed intermediate names in
`metric_relabel_configs` and converted by the `transform/dcgm_units` processor
before the final rename. A normalized name therefore never carries two scales,
and equivalent legacy and 4.9.0 samples produce equal values.

| Legacy DCGM Metric          | dcgm-exporter 4.9.0 Metric      | Normalized Name                       | Normalization                     |
| --------------------------- | ------------------------------- | ------------------------------------- | --------------------------------- |
| `DCGM_FI_DEV_GPU_TEMP`      | `DCGM_FI_DEV_GPU_TEMP_CELSIUS`  | `nvidia_gpu_temperature_celsius`      | none (Celsius)                    |
| `DCGM_FI_DEV_GPU_UTIL`      | `DCGM_FI_DEV_GPU_UTIL_RATIO`    | `nvidia_gpu_utilization_ratio`        | legacy percent / 100; 4.9.0 as-is |
| `DCGM_FI_DEV_MEM_COPY_UTIL` | `DCGM_FI_DEV_MEMORY_UTIL_RATIO` | `nvidia_gpu_memory_utilization_ratio` | legacy percent / 100; 4.9.0 as-is |
| `DCGM_FI_DEV_FB_USED`       | `DCGM_FI_DEV_FB_USED_BYTES`     | `nvidia_gpu_memory_used_bytes`        | legacy MiB * 1048576; 4.9.0 as-is |
| `DCGM_FI_DEV_FB_FREE`       | `DCGM_FI_DEV_FB_FREE_BYTES`     | `nvidia_gpu_memory_free_bytes`        | legacy MiB * 1048576; 4.9.0 as-is |
| `DCGM_FI_DEV_POWER_USAGE`   | `DCGM_FI_DEV_BOARD_POWER_WATTS` | `nvidia_gpu_power_usage_watts`        | none (watts)                      |
| `DCGM_FI_DEV_SM_CLOCK`      | `DCGM_FI_DEV_SM_CLOCK_HERTZ`    | `nvidia_gpu_sm_clock_mhz`             | see clock note below              |
| `DCGM_FI_DEV_MEM_CLOCK`     | `DCGM_FI_DEV_MEMORY_CLOCK_HERTZ` | `nvidia_gpu_memory_clock_mhz`        | see clock note below              |

Utilization is exported as a 0-1 ratio and GPU memory as bytes for both
exporter generations. Clocks keep one series per unit: legacy MHz samples are
exported as `nvidia_gpu_*_clock_mhz`, and 4.9.0 hertz samples are exported as
`nvidia_gpu_*_clock_hertz`. The recording rules divide the hertz series by
`1e6` to keep the MHz names populated, so the conversion cannot apply twice to
legacy MHz samples.

`accelerator_gpu_utilization` is recorded as a percentage (ratio multiplied by
100) because the accelerator dashboards render it as percent.

dcgm-exporter selects the exported fields through its counters CSV. The CSV
shipped by the GPU Operator enables one naming generation per field, so a
scrape does not emit both spellings. A custom CSV that enables both a legacy
field and its 4.9.0 equivalent for the same device produces duplicate samples
that normalize to one name with identical labels; enable each field in only one
generation.

#### Additional Labels

- `component`: Set from pod app label
- `job`: Set to `rhoai-accelerator-metrics`
- `node`: Set from pod node name

### Recording Rules

The accelerator recording rules are defined in
`internal/controller/services/monitoring/resources/accelerator-recording-rules.tmpl.yaml`
and deployed as the `data-science-accelerator-recording-rules` PrometheusRule.
They expose the `accelerator_*` series consumed by the accelerator dashboards,
including the hertz-to-MHz clock projections. Consult the template for the
current rule set.

## Prerequisites

1. **NVIDIA GPU Operator**: Must be installed with DCGM Exporter enabled
2. **GPU Hardware**: Cluster nodes with NVIDIA GPUs
3. **RHOAI Monitoring**: Monitoring service deployed with metrics enabled

## Verification

### Check Accelerator Metrics Collection

1. Verify monitoring configuration:

```bash
oc get monitoring default-monitoring -o yaml
```

2. Check OpenTelemetry Collector logs:

```bash
oc logs -n <monitoring-namespace> deployment/data-science-collector
```

3. Query accelerator metrics from Prometheus:

```bash
# Access RHOAI Prometheus and query:
nvidia_gpu_utilization_ratio
nvidia_gpu_temperature_celsius
```

### Expected Behavior

- **When Enabled**: Accelerator metrics appear in RHOAI Prometheus with `job="rhoai-accelerator-metrics"`
- **When Disabled**: No accelerator metrics collection occurs, reducing overhead

## Troubleshooting

### Common Issues

1. **No accelerator metrics collected**:

   - Verify GPU Operator is installed with DCGM Exporter
   - Check monitoring management state is `managed`
   - Ensure metrics configuration is present

2. **DCGM Exporter not found**:

   - Verify DCGM Exporter pods are running in `nvidia-gpu-operator` namespace
   - Check service is exposing port 9400

3. **Metrics not normalized**:
   - Check relabeling rules are applied correctly
   - Verify metric names are transformed as expected

### Debug Commands

```bash
# Check DCGM Exporter status
oc get pods -n nvidia-gpu-operator -l app=nvidia-dcgm-exporter

# Check raw DCGM metrics
oc exec -n nvidia-gpu-operator <dcgm-pod> -- curl localhost:9400/metrics

# Check otel-collector configuration
oc get opentelemetrycollector data-science-collector -o yaml
```

## Related Components

- **GPU Operator**: Provides DCGM Exporter
- **OpenTelemetry Operator**: Manages otel-collector instances
- **Prometheus Operator**: Manages RHOAI Prometheus instance
- **Cluster Monitoring**: OCP platform monitoring integration
