package photos

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"regexp"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
	"github.com/minio/minio-go/v7"
	"github.com/minio/minio-go/v7/pkg/credentials"
)

type Config struct {
	Endpoint, Bucket, AccessKey, SecretKey string
	Secure                                 bool
}

type Store struct {
	client *minio.Client
	bucket string
}

// New подключает хранилище фотографий товаров.
func New(c Config) (*Store, error) {
	client, err := minio.New(c.Endpoint, &minio.Options{Creds: credentials.NewStaticV4(c.AccessKey, c.SecretKey, ""), Secure: c.Secure, Region: "us-east-1"})
	if err != nil {
		return nil, err
	}

	return &Store{client, c.Bucket}, nil
}

var validKey = regexp.MustCompile(`^[a-f0-9]{32}\.(jpeg|png)$`)

// Save проверяет размер, формат и целостность фото до отправки в S3.
func (s *Store) Save(ctx context.Context, data []byte) (string, error) {
	if len(data) > model.MaxPhotoSize {
		return "", model.ErrLarge
	}

	config, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || (format != "jpeg" && format != "png") || int64(config.Width)*int64(config.Height) > 24_000_000 {
		return "", model.ErrPhoto
	}

	if _, _, err = image.Decode(bytes.NewReader(data)); err != nil {
		return "", model.ErrPhoto
	}

	var id [16]byte
	if _, err = rand.Read(id[:]); err != nil {
		return "", err
	}

	key := hex.EncodeToString(id[:]) + "." + format
	_, err = s.client.PutObject(ctx, s.bucket, key, bytes.NewReader(data), int64(len(data)), minio.PutObjectOptions{ContentType: "image/" + format})
	if err != nil {
		return "", fmt.Errorf("store photo: %w", err)
	}

	return key, nil
}

// Open открывает только объекты с ключами, созданными магазином.
func (s *Store) Open(ctx context.Context, key string) (io.ReadCloser, string, error) {
	if !validKey.MatchString(key) {
		return nil, "", model.ErrProduct
	}

	obj, err := s.client.GetObject(ctx, s.bucket, key, minio.GetObjectOptions{})
	if err != nil {
		return nil, "", err
	}

	info, err := obj.Stat()
	if err != nil {
		_ = obj.Close()
		if minio.ToErrorResponse(err).Code == "NoSuchKey" {
			return nil, "", model.ErrProduct
		}

		return nil, "", err
	}

	return obj, info.ContentType, nil
}
