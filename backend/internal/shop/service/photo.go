package service

import (
	"context"
	"io"
)

// OpenPhoto открывает публичное фото. Поток закрывает вызывающий обработчик.
func (s *Service) OpenPhoto(ctx context.Context, key string) (io.ReadCloser, string, error) {
	return s.photos.Open(ctx, key)
}
