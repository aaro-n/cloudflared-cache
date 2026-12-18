# D41: official image pinned by digest + our self-built linux/amd64 binary.
#
# CLOUDFLARED_IMAGE is resolved at build time from the LATEST published
# Cloudflare release tag (not main/latest source code) and pinned by digest.
# The build records the upstream tag/commit/image and this project's SHA.
ARG CLOUDFLARED_IMAGE=cloudflare/cloudflared:2026.12.0@sha256:cfe98613e211b393c5dd7dfd7adc4d302a16d87d7601b5f193edf343cc1e0254
FROM ${CLOUDFLARED_IMAGE}

ARG CLOUDFLARED_IMAGE
ARG UPSTREAM_TAG=unknown
ARG UPSTREAM_SHA=unknown
ARG PROJECT_SHA=unknown
ARG PROJECT_SOURCE=unknown
ARG VERSION=unknown
ARG BUILD_MANIFEST_SHA256=unknown
ARG BINARY_SHA256=unknown

LABEL org.opencontainers.image.title="cloudflared-cache" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${PROJECT_SHA}" \
      org.opencontainers.image.source="${PROJECT_SOURCE}" \
      io.cloudflared-cache.upstream.image="${CLOUDFLARED_IMAGE}" \
      io.cloudflared-cache.upstream.source="https://github.com/cloudflare/cloudflared" \
      io.cloudflared-cache.upstream.tag="${UPSTREAM_TAG}" \
      io.cloudflared-cache.upstream.revision="${UPSTREAM_SHA}" \
      io.cloudflared-cache.project.revision="${PROJECT_SHA}" \
      io.cloudflared-cache.binary.sha256="${BINARY_SHA256}" \
      io.cloudflared-cache.build.manifest.sha256="${BUILD_MANIFEST_SHA256}"

COPY cloudflared-linux-amd64 /usr/local/bin/cloudflared
