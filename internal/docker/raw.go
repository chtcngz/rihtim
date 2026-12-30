package docker

import (
	"context"
	"io"
	"net/http"
)

// Send is DoRaw for a body that is no JSON: an archive, sent as it is read.
func (c *Client) Send(ctx context.Context, method, path, kind string, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, "http://docker"+path, body)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", kind)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 300 {
		data, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		_ = resp.Body.Close()
		return nil, apiError(method, path, resp, data)
	}
	return resp, nil
}
