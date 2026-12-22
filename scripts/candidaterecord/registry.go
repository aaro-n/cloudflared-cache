package main

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os"

	"github.com/google/go-containerregistry/pkg/authn"
	"github.com/google/go-containerregistry/pkg/name"
	"github.com/google/go-containerregistry/pkg/v1/remote"
	"github.com/google/go-containerregistry/pkg/v1/remote/transport"
)

// remoteRegistry is the go-containerregistry implementation of
// ExactDigestRegistry frozen by O-3. It reads the raw top-level registry
// descriptor and reuses that descriptor for remote.Tag without rebuilding the
// image or reinterpreting an OCI index as a child manifest.
type remoteRegistry struct {
	options []remote.Option
}

func newRemoteRegistry() *remoteRegistry {
	return newRemoteRegistryWithOptions(
		remote.WithAuthFromKeychain(authn.DefaultKeychain),
		remote.WithUserAgent("cloudflared-cache-candidaterecord/1.0"),
	)
}

func newRemoteRegistryWithOptions(options ...remote.Option) *remoteRegistry {
	return &remoteRegistry{options: options}
}

func classifyRegistryError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) {
		return fmt.Errorf("registry timeout: %w", err)
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return fmt.Errorf("registry timeout: %w", err)
	}
	var terr *transport.Error
	if errors.As(err, &terr) {
		switch {
		case terr.StatusCode == http.StatusNotFound:
			return fmt.Errorf("%w: %v", ErrRegistryReferenceNotFound, err)
		case terr.StatusCode == http.StatusUnauthorized || terr.StatusCode == http.StatusForbidden:
			return fmt.Errorf("registry auth error (HTTP %d): %w", terr.StatusCode, err)
		case terr.StatusCode >= 500 && terr.StatusCode <= 599:
			return fmt.Errorf("registry server error (HTTP %d): %w", terr.StatusCode, err)
		default:
			return fmt.Errorf("registry HTTP %d: %w", terr.StatusCode, err)
		}
	}
	return err
}

func (r *remoteRegistry) ResolveDigest(reference string) (string, error) {
	ref, err := name.ParseReference(reference)
	if err != nil {
		return "", err
	}
	desc, err := remote.Get(ref, r.options...)
	if err != nil {
		return "", classifyRegistryError(err)
	}
	return desc.Digest.String(), nil
}

func (r *remoteRegistry) TagExactDigest(reference, digest string) error {
	target, err := name.ParseReference(reference)
	if err != nil {
		return err
	}
	targetTag, ok := target.(name.Tag)
	if !ok {
		return fmt.Errorf("target is not a tag reference: %s", reference)
	}
	source, err := name.ParseReference(targetTag.Context().Name() + "@" + digest)
	if err != nil {
		return err
	}
	desc, err := remote.Get(source, r.options...)
	if err != nil {
		return classifyRegistryError(err)
	}
	if desc.Digest.String() != digest {
		return fmt.Errorf("source digest %s does not equal requested digest %s", desc.Digest.String(), digest)
	}
	if err := remote.Tag(targetTag, desc, r.options...); err != nil {
		return classifyRegistryError(err)
	}
	return nil
}
