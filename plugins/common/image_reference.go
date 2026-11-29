package common

import (
	"fmt"
	"strings"

	"github.com/distribution/reference"
)

// ImageReference is a fully-qualified docker image reference
type ImageReference struct {
	// Repository is the fully-qualified repository, such as docker.io/library/alpine
	Repository string

	// Tag is the tag of the reference, if any
	Tag string

	// Digest is the digest of the reference, if any
	Digest string
}

// String returns the fully-qualified reference
func (r ImageReference) String() string {
	value := r.Repository
	if r.Tag != "" {
		value = value + ":" + r.Tag
	}
	if r.Digest != "" {
		value = value + "@" + r.Digest
	}
	return value
}

// NormalizeImageReference parses an image reference into its fully-qualified form,
// defaulting the tag to latest when neither a tag nor a digest is specified
func NormalizeImageReference(image string) (ImageReference, error) {
	named, err := reference.ParseNormalizedNamed(strings.TrimSpace(image))
	if err != nil {
		return ImageReference{}, fmt.Errorf("Invalid image reference %q: %w", image, err)
	}

	ref := ImageReference{Repository: named.Name()}
	if tagged, ok := named.(reference.Tagged); ok {
		ref.Tag = tagged.Tag()
	}
	if digested, ok := named.(reference.Digested); ok {
		ref.Digest = digested.Digest().String()
	}
	if ref.Tag == "" && ref.Digest == "" {
		ref.Tag = "latest"
	}

	return ref, nil
}

// NormalizeImageRepository returns the fully-qualified repository of an image
// reference, dropping any tag or digest
func NormalizeImageRepository(image string) (string, error) {
	ref, err := NormalizeImageReference(image)
	if err != nil {
		return "", err
	}
	return ref.Repository, nil
}
