#!/bin/sh
# Rebuild and verify the image identity bundle after publishing an image.
set -eu
sha256sum cloudflared-linux-amd64 build-manifest.json image-identity.json > SHA256SUMS
./scripts/image-identity.sh verify-bundle \
	--manifest build-manifest.json \
	--manifest-sha256 "$BUILD_MANIFEST_SHA256" \
	--record image-identity.json \
	--binary cloudflared-linux-amd64 \
	--sums SHA256SUMS
