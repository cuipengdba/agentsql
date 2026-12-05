# syntax=docker/dockerfile:1@sha256:4edf897a3ffa55b89f906fc8cc78afdb3f1834cc9c7083565e611a8a7d5fe99e
FROM ghcr.io/cuipengdba/agentsql@sha256:c66f112f7ec55edb8fb704c362fb54fd948235c17ac7d41e719432d98a792e59
ARG TARGETARCH
ARG VERSION
ARG REVISION
LABEL org.opencontainers.image.version="${VERSION}" org.opencontainers.image.revision="${REVISION}"
COPY --chmod=0755 inputs/${TARGETARCH}/agentsql /usr/local/bin/agentsql
COPY --chmod=0755 inputs/${TARGETARCH}/agentsqlctl /usr/local/bin/agentsqlctl
COPY inputs/${TARGETARCH}/lib/ /opt/yashandb-client/lib/
COPY config.yaml /etc/agentsql/config.yaml
COPY LICENSE /usr/share/licenses/agentsql/LICENSE
