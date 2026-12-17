package runner

import (
	"context"
	"io"

	"github.com/docker/docker/api/types/image"
	"github.com/docker/docker/client"
)

// ensureImage makes sure ref is present locally. It reports whether a pull was needed. A pull only
// fetches content-addressed layers; it shares no mutable state between tasks.
func ensureImage(ctx context.Context, c *client.Client, ref string) (pulled bool, err error) {
	if _, _, err = c.ImageInspectWithRaw(ctx, ref); err == nil {
		return false, nil
	} else if !client.IsErrNotFound(err) {
		return false, err
	}
	rc, err := c.ImagePull(ctx, ref, image.PullOptions{})
	if err != nil {
		return true, err
	}
	defer rc.Close()
	_, err = io.Copy(io.Discard, rc)
	return true, err
}

// PrePull makes the given images present before the first task needs them. Failures are returned per
// image and are not fatal: a task that needs a missing image will try to pull it itself.
func (r *Runner) PrePull(ctx context.Context, images ...string) map[string]error {
	out := map[string]error{}
	for _, ref := range images {
		if ref == "" {
			continue
		}
		if _, err := ensureImage(ctx, r.Docker, ref); err != nil {
			out[ref] = err
		}
	}
	return out
}
