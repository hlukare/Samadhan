// Package storage is a thin, reusable MinIO client wrapper.
//
// It owns the lazy bucket-bootstrap pattern (mirroring the Python
// ai-service `_ensure_bucket` helper used by Annexure-A) so callers don't
// need to think about whether the bucket exists. Methods accept io.Readers
// and an explicit content-length — no in-memory buffering — so the package
// scales from a 67-byte PNG to a multi-MB scanned PDF.
//
// The package is deliberately small. New behaviour (presigned URLs, server-
// side encryption, multipart upload) belongs here, not scattered across
// callers.
package storage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

// Config carries the four env-driven knobs every service shares.
//
// FromEnv loads the canonical names; tests build Config directly.
type Config struct {
	Endpoint  string // host:port, no scheme (matches MINIO_ENDPOINT)
	AccessKey string
	SecretKey string
	Bucket    string
	Secure    bool // true when MINIO_SECURE=1 / endpoint speaks TLS
}

// FromEnv reads the canonical MINIO_* env vars. Missing required values
// return an error rather than a half-built client.
func FromEnv() (Config, error) {
	cfg := Config{
		Endpoint:  os.Getenv("MINIO_ENDPOINT"),
		AccessKey: os.Getenv("MINIO_ACCESS_KEY"),
		SecretKey: os.Getenv("MINIO_SECRET_KEY"),
		Bucket:    os.Getenv("MINIO_BUCKET"),
		Secure:    os.Getenv("MINIO_SECURE") == "1",
	}
	if cfg.Endpoint == "" {
		return cfg, errors.New("MINIO_ENDPOINT not set")
	}
	if cfg.AccessKey == "" || cfg.SecretKey == "" {
		return cfg, errors.New("MINIO_ACCESS_KEY and MINIO_SECRET_KEY must be set")
	}
	if cfg.Bucket == "" {
		cfg.Bucket = "samadhan"
	}
	return cfg, nil
}

// Client is the long-lived MinIO handle. Safe for concurrent use.
type Client struct {
	mc     *minio.Client
	bucket string

	bucketOnce sync.Once
	bucketErr  error
}

// New builds a Client. The TCP connection is lazy — first I/O call triggers
// it. Bucket existence is verified on first use, not at construction time.
func New(cfg Config) (*Client, error) {
	mc, err := minio.New(cfg.Endpoint, &minio.Options{
		Creds:  credentials.NewStaticV4(cfg.AccessKey, cfg.SecretKey, ""),
		Secure: cfg.Secure,
	})
	if err != nil {
		return nil, fmt.Errorf("minio client: %w", err)
	}
	return &Client{mc: mc, bucket: cfg.Bucket}, nil
}

// Bucket returns the bucket name. Callers building URIs use this to keep
// the wire shape consistent.
func (c *Client) Bucket() string { return c.bucket }

// ensureBucket creates the bucket on first call. Subsequent callers reuse
// the memoised result (including memoised errors — a flaky bucket-create
// shouldn't trip every later I/O call).
func (c *Client) ensureBucket(ctx context.Context) error {
	c.bucketOnce.Do(func() {
		exists, err := c.mc.BucketExists(ctx, c.bucket)
		if err != nil {
			c.bucketErr = fmt.Errorf("bucket exists check: %w", err)
			return
		}
		if exists {
			return
		}
		if err := c.mc.MakeBucket(ctx, c.bucket, minio.MakeBucketOptions{}); err != nil {
			c.bucketErr = fmt.Errorf("make bucket %q: %w", c.bucket, err)
		}
	})
	return c.bucketErr
}

// PutOptions tunes a single Put call. Empty values inherit MinIO defaults.
type PutOptions struct {
	ContentType string
	UserMetadata map[string]string // X-Amz-Meta-* keys (no PII; redact-safe values only)
}

// Put streams body into the bucket at key. ContentLength must be exact —
// MinIO uses it to size the upload buffer and verify the wire.
//
// NB: do not put PII (phone numbers, names, emails) into UserMetadata.
// Object metadata is harder to redact than body bytes (the M6 sweep would
// have to rewrite metadata) so we keep it to non-PII tags like the channel.
func (c *Client) Put(
	ctx context.Context, key string, body io.Reader, size int64, opts PutOptions,
) error {
	if err := c.ensureBucket(ctx); err != nil {
		return err
	}
	put := minio.PutObjectOptions{ContentType: opts.ContentType}
	if len(opts.UserMetadata) > 0 {
		put.UserMetadata = opts.UserMetadata
	}
	if _, err := c.mc.PutObject(ctx, c.bucket, key, body, size, put); err != nil {
		return fmt.Errorf("put %q: %w", key, err)
	}
	return nil
}

// Get returns the object body. Caller closes the ReadCloser.
func (c *Client) Get(ctx context.Context, key string) (io.ReadCloser, error) {
	if err := c.ensureBucket(ctx); err != nil {
		return nil, err
	}
	obj, err := c.mc.GetObject(ctx, c.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, fmt.Errorf("get %q: %w", key, err)
	}
	return obj, nil
}

// Stat returns the size + content-type for an object. Used by the gateway
// staging-promote path to verify the multipart upload landed before the
// ingestion adapter takes over.
func (c *Client) Stat(ctx context.Context, key string) (size int64, contentType string, err error) {
	if err := c.ensureBucket(ctx); err != nil {
		return 0, "", err
	}
	info, err := c.mc.StatObject(ctx, c.bucket, key, minio.StatObjectOptions{})
	if err != nil {
		return 0, "", fmt.Errorf("stat %q: %w", key, err)
	}
	return info.Size, info.ContentType, nil
}

// Delete removes a single object. Returns nil when the object is already
// gone (the redaction-job calls this repeatedly and idempotently).
func (c *Client) Delete(ctx context.Context, key string) error {
	if err := c.ensureBucket(ctx); err != nil {
		return err
	}
	err := c.mc.RemoveObject(ctx, c.bucket, key, minio.RemoveObjectOptions{})
	if err != nil {
		// minio-go surfaces "key does not exist" as a typed error; treat as
		// idempotent success so retries are safe.
		var resp minio.ErrorResponse
		if errors.As(err, &resp) && resp.Code == "NoSuchKey" {
			return nil
		}
		return fmt.Errorf("delete %q: %w", key, err)
	}
	return nil
}

// ObjectURI returns the canonical s3:// URI used on Kafka envelopes. Callers
// must persist this exact shape so the redaction-job can parse it back.
func (c *Client) ObjectURI(key string) string {
	return "s3://" + c.bucket + "/" + key
}

// ParseObjectURI extracts (bucket, key) from an s3://... URI. Returns an
// error when the scheme or shape is wrong; callers MUST handle the error
// and skip the row rather than risk deleting the wrong object.
func ParseObjectURI(uri string) (bucket, key string, err error) {
	u, err := url.Parse(uri)
	if err != nil {
		return "", "", fmt.Errorf("parse %q: %w", uri, err)
	}
	if u.Scheme != "s3" {
		return "", "", fmt.Errorf("unsupported scheme %q in %q", u.Scheme, uri)
	}
	if u.Host == "" {
		return "", "", fmt.Errorf("missing bucket in %q", uri)
	}
	key = strings.TrimPrefix(u.Path, "/")
	if key == "" {
		return "", "", fmt.Errorf("missing key in %q", uri)
	}
	return u.Host, key, nil
}

// WaitReady polls BucketExists until it succeeds or the context expires.
// Useful from service main() so a slow MinIO start doesn't 502 the first
// inbound request.
func (c *Client) WaitReady(ctx context.Context, every time.Duration) error {
	if every <= 0 {
		every = time.Second
	}
	for {
		if _, err := c.mc.BucketExists(ctx, c.bucket); err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(every):
		}
	}
}
