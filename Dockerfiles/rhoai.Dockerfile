# Build the manager binary
ARG GOLANG_VERSION=1.26

ARG BUILDPLATFORM
ARG TARGETPLATFORM
ARG BUILD_TYPE

################################################################################
FROM --platform=$BUILDPLATFORM registry.access.redhat.com/ubi9/go-toolset:$GOLANG_VERSION as manifest-tools-builder
USER root
WORKDIR /workspace
COPY cmd/manifest-tools/ cmd/manifest-tools/
COPY pkg/scoperules/ pkg/scoperules/
RUN cd cmd/manifest-tools && CGO_ENABLED=0 go build -ldflags="-s -w" -o /manifest-tools main.go

################################################################################
FROM --platform=$BUILDPLATFORM registry.access.redhat.com/ubi9/toolbox as manifests
ARG USE_LOCAL=false
ARG BUILD_TYPE=RELEASE
#Possible values of BUILD_TYPE: LOCAL - for playpen builds, RELEASE - for ODH release builds, CI - for ODH CI/Nightlies
ARG OVERWRITE_MANIFESTS=""
USER root
WORKDIR /
COPY opt/manifests/ /opt/manifests/
COPY opt/charts/ /opt/charts/
COPY --from=manifest-tools-builder /manifest-tools /usr/local/bin/manifest-tools
COPY manifests-config.yaml manifests-config.yaml
RUN if [[ "${BUILD_TYPE}" == "RELEASE" && "${USE_LOCAL}" != "true" ]]; then \
        rm -rf /opt/manifests/*; \
        manifest-tools download --config manifests-config.yaml --platform rhoai --manifests-dir /opt/manifests --charts-dir /opt/charts ${OVERWRITE_MANIFESTS}; \
    elif [ "${BUILD_TYPE}" == "CI" ]; then \
        rm -rf /opt/manifests/* /opt/charts/*; \
        ls -la /cachi2/prefetched-manifests /cachi2/prefetched-charts; \
        cp -r /cachi2/prefetched-manifests/* /opt/manifests/; \
        cp -r /cachi2/prefetched-charts/* /opt/charts/; \
    fi

# Clean up unwanted directories and files from manifests, and prune dangling
# top-level symlinks. opt/manifests is untracked locally and `make get-manifests`
# writes absolute symlinks, so dropping a component config dir (e.g. osd-configs)
# leaves a dangling link behind in USE_LOCAL builds
RUN rm -rf /opt/manifests/*/e2e /opt/manifests/*/scorecard /opt/manifests/*/test /opt/manifests/*/samples /opt/manifests/*/example-* \
    && find /opt/manifests -name "README.md" -delete \
    && find /opt/manifests -maxdepth 1 -xtype l -delete

# Copy hardwareprofiles removing any possibly pre-existing symlinks
RUN rm -f /opt/manifests/hardwareprofiles
COPY config/hardwareprofiles/ /opt/manifests/hardwareprofiles
# Copy connectionAPI removing any possibly pre-existing symlinks
RUN rm -f /opt/manifests/connectionAPI
COPY config/connectionAPI/ /opt/manifests/connectionAPI
# Copy segment.io config (dashboard telemetry dependency)
RUN rm -f /opt/manifests/segment
COPY config/segment/ /opt/manifests/segment

################################################################################
FROM --platform=$BUILDPLATFORM registry.access.redhat.com/ubi9/go-toolset:$GOLANG_VERSION as builder
ARG CGO_ENABLED=1
ARG TARGETARCH
USER root
WORKDIR /workspace
# Copy the Go Modules manifests
COPY go.mod go.mod
COPY go.sum go.sum
COPY pkg/clusterhealth/go.mod pkg/clusterhealth/go.mod
COPY pkg/clusterhealth/go.sum pkg/clusterhealth/go.sum
COPY pkg/failureclassifier/go.mod pkg/failureclassifier/go.mod
COPY pkg/failureclassifier/go.sum pkg/failureclassifier/go.sum
COPY pkg/scoperules/go.mod pkg/scoperules/go.mod
COPY pkg/scoperules/go.sum pkg/scoperules/go.sum
# cache deps before building and copying source so that we don't need to re-download as much
# and so that source changes don't invalidate our downloaded layer
RUN go mod download

# Copy the go source
COPY api/ api/
COPY internal/ internal/
COPY cmd/main.go cmd/main.go
COPY cmd/cloudmanager/ cmd/cloudmanager/
COPY pkg/ pkg/

# Build stripe out debug info to minimize binary size
RUN CGO_ENABLED=${CGO_ENABLED} GOOS=linux GOARCH=${TARGETARCH} go build -a -ldflags="-s -w" -tags strictfipsruntime,rhoai -o manager cmd/main.go

# Build cloudmanager binary
RUN CGO_ENABLED=${CGO_ENABLED} GOOS=linux GOARCH=${TARGETARCH} go build -a -ldflags="-s -w" -tags strictfipsruntime -o cloudmanager ./cmd/cloudmanager/

################################################################################
FROM --platform=$TARGETPLATFORM registry.access.redhat.com/ubi9/ubi-minimal:9.9@sha256:baafce2d34783a28b4a472779f304e97e00f9d35c99553bc53b068b14344d9a9
WORKDIR /
COPY --from=builder /workspace/manager .
COPY --from=builder /workspace/cloudmanager .
COPY --chown=1001:0 --from=manifests /opt/manifests /opt/manifests-template
COPY --chown=1001:0 --from=manifests /opt/charts /opt/charts

# tar installed to allow easy use of "oc cp" for component dev use cases.
# See hack/component-dev/README.md in the source repo for more info.
RUN microdnf install -y tar && microdnf clean all

# Recursive change all files
RUN chmod -R g=u /opt/manifests-template /opt/charts
USER 1001

ENTRYPOINT ["/manager"]
