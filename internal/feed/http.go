// SPDX-License-Identifier: GPL-3.0-only
package feed

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"
)

type Download struct {
	Data      []byte
	Received  time.Time
	Modified  *time.Time
	ETag      string
	Unchanged bool
}

// Fetch downloads a bounded response. It never trusts a Content-Length alone;
// both ordinary and automatically decompressed responses are limited.
func Fetch(ctx context.Context, client *http.Client, url string, maxBytes int64, etag string, modified *time.Time) (Download, error) {
	var out Download
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return out, err
	}
	req.Header.Set("User-Agent", "Motus/1.0 (Vilnius public transport observatory)")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	if modified != nil {
		req.Header.Set("If-Modified-Since", modified.UTC().Format(http.TimeFormat))
	}
	res, err := client.Do(req)
	if err != nil {
		return out, err
	}
	defer res.Body.Close()
	out.Received = time.Now().UTC()
	out.ETag = res.Header.Get("ETag")
	if m, err := http.ParseTime(res.Header.Get("Last-Modified")); err == nil {
		t := m.UTC()
		out.Modified = &t
	}
	if res.StatusCode == http.StatusNotModified {
		out.Unchanged = true
		return out, nil
	}
	if res.StatusCode != http.StatusOK {
		return out, fmt.Errorf("upstream HTTP %d", res.StatusCode)
	}
	if res.ContentLength > maxBytes {
		return out, fmt.Errorf("upstream body exceeds %d bytes", maxBytes)
	}
	out.Data, err = io.ReadAll(io.LimitReader(res.Body, maxBytes+1))
	if err != nil {
		return out, err
	}
	if int64(len(out.Data)) > maxBytes {
		return out, fmt.Errorf("upstream body exceeds %d bytes", maxBytes)
	}
	if len(out.Data) == 0 {
		return out, fmt.Errorf("upstream returned an empty body")
	}
	return out, nil
}
