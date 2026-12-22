# D41: official image pinned by digest + our self-built linux/amd64 binary.
#
# CLOUDFLARED_IMAGE must be passed explicitly as an immutable digest reference:
#   cloudflare/cloudflared@sha256:<64 lowercase hex>
# There is intentionally no default; resolve it for the selected upstream tag via
# scripts/image-identity.sh resolve-base-image (same helper used by CI).
ARG CLOUDFLARED_IMAGE
FROM ${CLOUDFLARED_IMAGE}

ARG CLOUDFLARED_IMAGE
ARG UPSTREAM_TAG=unknown
ARG UPSTREAM_SHA=unknown
ARG PROJECT_SHA=unknown
ARG PROJECT_VERSION=unknown
ARG PROJECT_SOURCE=unknown
ARG BUILD_MANIFEST_SHA256=unknown
ARG BINARY_SHA256=unknown

LABEL org.opencontainers.image.title="cloudflared-cache" \
      org.opencontainers.image.version="${PROJECT_VERSION}" \
      org.opencontainers.image.revision="${PROJECT_SHA}" \
      org.opencontainers.image.source="${PROJECT_SOURCE}" \
      io.cloudflared-cache.project.version="${PROJECT_VERSION}" \
      io.cloudflared-cache.upstream.image="${CLOUDFLARED_IMAGE}" \
      io.cloudflared-cache.upstream.source="https://github.com/cloudflare/cloudflared" \
      io.cloudflared-cache.upstream.tag="${UPSTREAM_TAG}" \
      io.cloudflared-cache.upstream.revision="${UPSTREAM_SHA}" \
      io.cloudflared-cache.project.revision="${PROJECT_SHA}" \
      io.cloudflared-cache.binary.sha256="${BINARY_SHA256}" \
      io.cloudflared-cache.build.manifest.sha256="${BUILD_MANIFEST_SHA256}"

COPY cloudflared-linux-amd64 /usr/local/bin/cloudflared
