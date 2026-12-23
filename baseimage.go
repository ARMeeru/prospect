package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"regexp"
	"time"
)

// baseImageTag is the image every task builds from. mine pins it to a digest,
// so that a suite keeps building from the same image when the tag moves.
const baseImageTag = "golang:1.26-alpine"

// resolveBaseImage returns baseImageTag pinned to a digest. It is a variable so
// that tests run without the network.
var resolveBaseImage = func() (string, error) { return lookupBaseImage(15 * time.Second) }

// The media types of a manifest that lists one image per platform. The digest
// of a single-platform manifest would build on one architecture only.
const (
	ociIndexType   = "application/vnd.oci.image.index.v1+json"
	dockerListType = "application/vnd.docker.distribution.manifest.list.v2+json"
)

// lookupBaseImage asks Docker Hub which image baseImageTag names now. The
// requests are anonymous and carry nothing about the user or the repository
// being mined. timeout covers both of them together.
func lookupBaseImage(timeout time.Duration) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	resp, err := registryRequest(ctx, http.MethodGet, "https://auth.docker.io/token?service=registry.docker.io&scope=repository:library/golang:pull", nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	var auth struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 64<<10)).Decode(&auth); err != nil {
		return "", fmt.Errorf("read the registry token: %w", err)
	}
	if auth.Token == "" {
		return "", fmt.Errorf("the registry answered with no token")
	}

	man, err := registryRequest(ctx, http.MethodHead, "https://registry-1.docker.io/v2/library/golang/manifests/1.26-alpine", map[string]string{
		"Authorization": "Bearer " + auth.Token,
		"Accept":        ociIndexType + ", " + dockerListType,
	})
	if err != nil {
		return "", err
	}
	man.Body.Close()
	contentType := man.Header.Get("Content-Type")
	if t, _, _ := mime.ParseMediaType(contentType); t != ociIndexType && t != dockerListType {
		return "", fmt.Errorf("the registry answered with media type %.100q, not a multi-platform manifest", contentType)
	}
	digest := man.Header.Get("Docker-Content-Digest")
	if !isImageDigest(digest) {
		return "", fmt.Errorf("the registry answered with a missing or malformed digest %.100q", digest)
	}
	return baseImageTag + "@" + digest, nil
}

// registryRequest returns the response only when its status is 200.
func registryRequest(ctx context.Context, method, url string, header map[string]string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("%s %s: %d %s", method, url, resp.StatusCode, http.StatusText(resp.StatusCode))
	}
	return resp, nil
}

var imageDigestRe = regexp.MustCompile(`^sha256:[0-9a-f]{64}$`)

// isImageDigest reports whether s is a sha256 digest and nothing else. It goes
// into a Dockerfile's FROM line, and the registry's answer and the
// --base-image-digest flag are both untrusted.
func isImageDigest(s string) bool { return imageDigestRe.MatchString(s) }
