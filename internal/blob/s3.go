// Package blob owns the private S3 bucket. Only the broker receives credentials.
package blob

import (
	"bytes"
	"context"
	"errors"
	"io"
	"time"

	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

const MaxSize = 1 << 20
const bucket = "tessora-evidence"

type Bucket struct{ client *minio.Client }

// Existing opens an independently provisioned evidence bucket without
// creating or modifying it during verification.
func Existing(addr, key, secret string, tls bool) (*Bucket, error) {
	if addr == "" || key == "" || secret == "" {
		return nil, errors.New("missing object store configuration")
	}
	c, err := minio.New(addr, &minio.Options{Creds: credentials.NewStaticV4(key, secret, ""), Secure: tls, Region: "us-east-1", BucketLookup: minio.BucketLookupPath})
	if err != nil {
		return nil, err
	}
	return &Bucket{c}, nil
}

func Open(ctx context.Context, addr, key, secret string, tls bool) (*Bucket, error) {
	b, err := Existing(addr, key, secret, tls)
	if err != nil {
		return nil, err
	}
	c := b.client
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	for {
		ok, err := c.BucketExists(ctx, bucket)
		if err == nil && ok {
			return &Bucket{c}, nil
		}
		if err == nil {
			if err = c.MakeBucket(ctx, bucket, minio.MakeBucketOptions{}); err == nil {
				return &Bucket{c}, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}
func (b *Bucket) Put(ctx context.Context, version string, data []byte) error {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_, err := b.client.PutObject(ctx, bucket, version, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: "text/plain", DisableMultipart: true})
	return err
}
func (b *Bucket) Read(ctx context.Context, version string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	obj, err := b.client.GetObject(ctx, bucket, version, minio.GetObjectOptions{})
	if err != nil {
		return nil, err
	}
	defer obj.Close()
	return io.ReadAll(io.LimitReader(obj, MaxSize+1))
}
func (b *Bucket) Exists(ctx context.Context, version string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	_, err := b.client.StatObject(ctx, bucket, version, minio.StatObjectOptions{})
	if minio.ToErrorResponse(err).Code == "NoSuchKey" {
		return false, nil
	}
	return err == nil, err
}
func (b *Bucket) Delete(ctx context.Context, version string) error {
	return b.client.RemoveObject(ctx, bucket, version, minio.RemoveObjectOptions{})
}
