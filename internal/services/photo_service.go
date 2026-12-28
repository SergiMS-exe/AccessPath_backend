package services

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png" // register PNG decoder
	"strings"
	"time"

	"accesspath/pkg/limits"

	"github.com/minio/minio-go/v7"
)

var errPhotoTooLarge = errors.New("photo too large")

// PhotoServiceInterface define el contrato que SubmissionService consume del
// servicio de fotos. La implementacion (pgPhotoService) es privada y la usan
// los handlers y servicios en produccion; los tests pueden sustituirla.
type PhotoServiceInterface interface {
	Upload(ctx context.Context, data []byte) (url, objectKey string, err error)
}

// PhotoUpload es el resultado de subir una foto con su miniatura.
type PhotoUpload struct {
	URL, ObjectKey           string
	ThumbURL, ThumbObjectKey string
}

// thumbMaxSide es el lado mayor de la miniatura en pixeles.
const thumbMaxSide = 480

// PhotoService handles image validation, WebP conversion and MinIO upload.
// It does NOT write to the database; callers must persist the returned URL
// via PhotoRepository.SaveTx inside their own transaction.
type pgPhotoService struct {
	minio         *minio.Client
	bucket        string
	publicBaseURL string // resoluble desde el cliente; vacio => endpoint interno (dev)
}

// NewPhotoService conserva el nombre historico para no romper el wiring en
// app.go. Devuelve la interface PhotoServiceInterface.
func NewPhotoService(minioClient *minio.Client, bucket, publicBaseURL string) PhotoServiceInterface {
	return &pgPhotoService{minio: minioClient, bucket: bucket, publicBaseURL: publicBaseURL}
}

var _ PhotoServiceInterface = (*pgPhotoService)(nil)

// Validate comprueba el tamano y las dimensiones declaradas de la imagen antes
// de decodificarla por completo. Asi evitamos bombas de descompresion (un PNG
// pequeno que expande a dimensiones gigantes) y consumos de memoria excesivos.
func (s *pgPhotoService) Validate(data []byte) error {
	if len(data) == 0 {
		return errors.New("photo: empty image")
	}
	if len(data) > limits.MaxPhotoBytes {
		return errPhotoTooLarge
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return fmt.Errorf("photo: unsupported or invalid image: %w", err)
	}
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return errors.New("photo: invalid image dimensions")
	}
	if cfg.Width > limits.MaxPhotoDimension || cfg.Height > limits.MaxPhotoDimension ||
		int64(cfg.Width)*int64(cfg.Height) > limits.MaxPhotoPixels {
		return errPhotoTooLarge
	}
	return nil
}

// Delete elimina un objeto subido de MinIO. Se usa para limpiar huerfanos si
// la transaccion que iba a guardar la foto falla despues del upload.
func (s *pgPhotoService) Delete(ctx context.Context, objectKey string) error {
	if s.minio == nil || objectKey == "" {
		return nil
	}
	return s.minio.RemoveObject(ctx, s.bucket, objectKey, minio.RemoveObjectOptions{})
}

// Upload validates raw image bytes, re-encodes them as JPEG and uploads to MinIO.
// Returns the public object URL and the object key on success.
func (s *pgPhotoService) Upload(ctx context.Context, data []byte) (url, objectKey string, err error) {
	if err := s.Validate(data); err != nil {
		return "", "", err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", "", fmt.Errorf("photo: unsupported or invalid image: %w", err)
	}

	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		return "", "", fmt.Errorf("photo: jpeg encode: %w", err)
	}

	objectKey = fmt.Sprintf("submissions/%d.jpg", time.Now().UnixNano())
	_, err = s.minio.PutObject(ctx, s.bucket, objectKey, &buf, int64(buf.Len()),
		minio.PutObjectOptions{ContentType: "image/jpeg"})
	if err != nil {
		return "", "", fmt.Errorf("photo: minio upload: %w", err)
	}

	// Servir por URL publica resoluble desde el movil (B2). Si no se configura una
	// base publica, caer al endpoint interno de MinIO (solo desarrollo local).
	if s.publicBaseURL != "" {
		url = fmt.Sprintf("%s/%s/%s", strings.TrimRight(s.publicBaseURL, "/"), s.bucket, objectKey)
	} else {
		endpointURL := s.minio.EndpointURL()
		url = fmt.Sprintf("%s://%s/%s/%s", endpointURL.Scheme, endpointURL.Host, s.bucket, objectKey)
	}
	return url, objectKey, nil
}

// UploadWithThumb valida y sube la foto (re-codificada como JPEG, lo que elimina
// EXIF y GPS) y una miniatura. Si falla la miniatura se borra la foto principal.
func (s *pgPhotoService) UploadWithThumb(ctx context.Context, data []byte) (*PhotoUpload, error) {
	if err := s.Validate(data); err != nil {
		return nil, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("photo: unsupported or invalid image: %w", err)
	}
	// Se pinta sobre un lienzo propio: ningun metadato del original sobrevive.
	clean := toRGBA(img)

	var full, thumb bytes.Buffer
	if err := jpeg.Encode(&full, clean, &jpeg.Options{Quality: 80}); err != nil {
		return nil, fmt.Errorf("photo: jpeg encode: %w", err)
	}
	if err := jpeg.Encode(&thumb, resizeMax(clean, thumbMaxSide), &jpeg.Options{Quality: 75}); err != nil {
		return nil, fmt.Errorf("photo: thumb encode: %w", err)
	}

	id, err := randomID()
	if err != nil {
		return nil, err
	}
	key := fmt.Sprintf("submissions/%s.jpg", id)
	thumbKey := fmt.Sprintf("submissions/%s_thumb.jpg", id)

	if _, err := s.minio.PutObject(ctx, s.bucket, key, &full, int64(full.Len()),
		minio.PutObjectOptions{ContentType: "image/jpeg"}); err != nil {
		return nil, fmt.Errorf("photo: minio upload: %w", err)
	}
	if _, err := s.minio.PutObject(ctx, s.bucket, thumbKey, &thumb, int64(thumb.Len()),
		minio.PutObjectOptions{ContentType: "image/jpeg"}); err != nil {
		_ = s.Delete(ctx, key)
		return nil, fmt.Errorf("photo: minio upload thumb: %w", err)
	}
	return &PhotoUpload{
		URL: s.publicURL(key), ObjectKey: key,
		ThumbURL: s.publicURL(thumbKey), ThumbObjectKey: thumbKey,
	}, nil
}

func (s *pgPhotoService) publicURL(key string) string {
	if s.publicBaseURL != "" {
		return fmt.Sprintf("%s/%s/%s", strings.TrimRight(s.publicBaseURL, "/"), s.bucket, key)
	}
	u := s.minio.EndpointURL()
	return fmt.Sprintf("%s://%s/%s/%s", u.Scheme, u.Host, s.bucket, key)
}

func randomID() (string, error) {
	b := make([]byte, 12)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("photo: random id: %w", err)
	}
	return fmt.Sprintf("%d-%s", time.Now().UnixNano(), hex.EncodeToString(b)), nil
}

func toRGBA(src image.Image) *image.RGBA {
	b := src.Bounds()
	dst := image.NewRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	// Fondo blanco para PNG con transparencia (JPEG no tiene alfa).
	draw.Draw(dst, dst.Bounds(), &image.Uniform{C: color.White}, image.Point{}, draw.Src)
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Over)
	return dst
}

// resizeMax reduce la imagen para que su lado mayor sea max (promedio por
// areas); si ya cabe la devuelve igual.
func resizeMax(src *image.RGBA, max int) *image.RGBA {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	if w <= max && h <= max {
		return src
	}
	nw, nh := max, h*max/w
	if h > w {
		nw, nh = w*max/h, max
	}
	if nw < 1 {
		nw = 1
	}
	if nh < 1 {
		nh = 1
	}
	dst := image.NewRGBA(image.Rect(0, 0, nw, nh))
	for y := 0; y < nh; y++ {
		y0, y1 := y*h/nh, (y+1)*h/nh
		if y1 <= y0 {
			y1 = y0 + 1
		}
		for x := 0; x < nw; x++ {
			x0, x1 := x*w/nw, (x+1)*w/nw
			if x1 <= x0 {
				x1 = x0 + 1
			}
			var r, g, bl, n uint32
			for yy := y0; yy < y1; yy++ {
				row := src.Pix[yy*src.Stride:]
				for xx := x0; xx < x1; xx++ {
					p := row[xx*4:]
					r += uint32(p[0])
					g += uint32(p[1])
					bl += uint32(p[2])
					n++
				}
			}
			o := dst.PixOffset(x, y)
			dst.Pix[o], dst.Pix[o+1], dst.Pix[o+2], dst.Pix[o+3] = uint8(r/n), uint8(g/n), uint8(bl/n), 255 //nolint:gosec // promedio de bytes: cabe en uint8
		}
	}
	return dst
}
