package aws

import (
	"errors"
	"io"
	"net/http"
)

type boundedHTTPClient struct{ client *http.Client }

func newBoundedHTTPClient() boundedHTTPClient {
	return boundedHTTPClient{client: &http.Client{
		Timeout: requestTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}}
}

func (c boundedHTTPClient) Do(req *http.Request) (*http.Response, error) {
	response, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	if response.ContentLength > maxPageBytes {
		_ = response.Body.Close()
		return nil, errors.New("AWS response exceeds the local byte limit")
	}
	response.Body = &boundedBody{ReadCloser: response.Body, remaining: maxPageBytes}
	return response, nil
}

type boundedBody struct {
	io.ReadCloser
	remaining int64
}

func (b *boundedBody) Read(p []byte) (int, error) {
	if b.remaining == 0 {
		var extra [1]byte
		n, err := b.ReadCloser.Read(extra[:])
		if n > 0 {
			return 0, errors.New("AWS response exceeds the local byte limit")
		}
		return 0, err
	}
	n, err := b.ReadCloser.Read(p[:min(int64(len(p)), b.remaining)])
	b.remaining -= int64(n)
	return n, err
}
