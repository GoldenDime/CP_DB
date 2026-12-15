package photos

import (
	"bytes"
	"errors"
	"image"
	"image/png"
	"testing"

	model "github.com/goldendime/it_project/backend/internal/shop/model"
)

func TestFT17InvalidPhotoBeforeStorage(t *testing.T) {
	var buf bytes.Buffer
	if err := png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}

	// Заголовок читается, но у изображения отсутствует конец файла.
	damaged := buf.Bytes()[:buf.Len()-12]
	store := &Store{}
	for _, tc := range []struct {
		name string
		data []byte
		want error
	}{
		{"oversized", make([]byte, model.MaxPhotoSize+1), model.ErrLarge},
		{"invalid", []byte("image"), model.ErrPhoto},
		{"truncated png", damaged, model.ErrPhoto},
	} {
		t.Run(tc.name, func(t *testing.T) {
			key, err := store.Save(t.Context(), tc.data)
			if key != "" || !errors.Is(err, tc.want) {
				t.Fatal(key, err)
			}
		})
	}
}

func TestFT17PhotoKey(t *testing.T) {
	store := &Store{}
	for _, key := range []string{"../photo.png", "photo.svg", "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa.gif"} {
		if _, _, err := store.Open(t.Context(), key); !errors.Is(err, model.ErrProduct) {
			t.Fatal(key, err)
		}
	}
}
