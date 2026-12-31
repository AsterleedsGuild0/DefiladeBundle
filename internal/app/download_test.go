package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/AsterleedsGuild0/DefiladeBundle/internal/storage"
)

type delayedAsset string

func (mode delayedAsset) RoundTrip(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	select {
	case <-time.After(700 * time.Millisecond):
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	if req.URL.Host == "github.com" {
		return &http.Response{Request: req, StatusCode: 302, Header: http.Header{"Location": {"https://release-assets.githubusercontent.com/file?token=secret"}}, Body: http.NoBody}, nil
	}
	if mode == "headers" {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	r, w := io.Pipe()
	go func() {
		defer w.Close()
		for _, b := range []byte("abc") {
			if mode == "body" && b == 'b' {
				<-ctx.Done()
				w.CloseWithError(ctx.Err())
				return
			}
			time.Sleep(600 * time.Millisecond)
			if _, err := w.Write([]byte{b}); err != nil {
				return
			}
		}
	}()
	return &http.Response{Request: req, StatusCode: 200, Header: http.Header{}, Body: r}, nil
}

type rangeOnly struct{ fakeServer }

func (s rangeOnly) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.Header.Get("Range") == "" {
		<-req.Context().Done()
		return nil, req.Context().Err()
	}
	return s.fakeServer.RoundTrip(req)
}

func TestSegmentedRelease(t *testing.T) {
	data := strings.Repeat("x", int(rangeSize)) + "last"
	a := candidate{URL: "https://github.com/example/release", Size: int64(len(data)), Hash: storage.Digest([]byte(data))}
	for _, changed := range []bool{false, true} {
		dir := t.TempDir()
		synctest.Test(t, func(t *testing.T) {
			cfg := defaultSettings()
			cfg.TimeoutSeconds = 1
			n, err := connect(cfg, func(string, float64) {})
			must(t, err)
			n.client.Transport = rangeOnly{func(req *http.Request) (int, http.Header, string) {
				start := int64(0)
				etag := `"first"`
				switch req.Header.Get("Range") {
				case "bytes=0-262143":
				case "bytes=262144-262147":
					start = rangeSize
					if req.Header.Get("If-Range") != etag {
						t.Fatal("missing validator")
					}
					if changed {
						etag = `"second"`
					}
				default:
					t.Fatal(req.Header)
				}
				end := min(start+rangeSize, a.Size)
				return 206, http.Header{"Etag": {etag}, "Content-Range": {fmt.Sprintf("bytes %d-%d/%d", start, end-1, a.Size)}}, data[start:end]
			}}
			err = n.transfer(t.Context(), a.URL, filepath.Join(dir, "asset"), a)
			if changed {
				if !errors.Is(err, badHash) {
					t.Fatal(err)
				}
				return
			}
			must(t, err)
			expect(t, dir, "asset", data)
		})
	}
}

func TestAssetTimeout(t *testing.T) {
	for _, mode := range []delayedAsset{"progress", "headers", "body"} {
		t.Run(string(mode), func(t *testing.T) {
			dir := t.TempDir()
			synctest.Test(t, func(t *testing.T) {
				cfg := defaultSettings()
				cfg.TimeoutSeconds = 1
				n, err := connect(cfg, func(string, float64) {})
				must(t, err)
				n.client.Transport = mode
				a := candidate{URL: "https://github.com/example/release", Size: 3, Hash: storage.Digest([]byte("abc"))}
				err = n.transfer(t.Context(), a.URL, filepath.Join(dir, "asset"), a)
				if mode == "progress" {
					must(t, err)
					expect(t, dir, "asset", "abc")
					return
				}
				if !errors.Is(err, context.DeadlineExceeded) || !strings.Contains(err.Error(), "release-assets.githubusercontent.com") || strings.Contains(err.Error(), "secret") {
					t.Fatal(err)
				}
			})
		})
	}
}
