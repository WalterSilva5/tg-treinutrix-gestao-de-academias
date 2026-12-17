package app

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// Fotos ficam em disco (não no JSON da pessoa), validadas por assinatura.
var (
	extByMime      = map[string]string{"image/jpeg": "jpg", "image/png": "png", "image/webp": "webp"}
	mimeByExt      = map[string]string{"jpg": "image/jpeg", "png": "image/png", "webp": "image/webp"}
	photoDataURLRE = regexp.MustCompile(`(?is)^data:(image/(?:jpeg|png|webp));base64,([\s\S]+)$`)
	photoBase64RE  = regexp.MustCompile(`^[A-Za-z0-9+/]+={0,2}$`)
)

type parsedPhoto struct {
	mime string
	buf  []byte
}

func parsePhoto(input any) (*parsedPhoto, error) {
	raw := strings.TrimSpace(anyToString(input))
	if raw == "" {
		return nil, errors.New("foto vazia")
	}
	mime := "image/jpeg"
	b64 := raw
	if m := photoDataURLRE.FindStringSubmatch(raw); m != nil {
		mime = strings.ToLower(m[1])
		b64 = m[2]
	}
	b64 = strings.Join(strings.Fields(b64), "")
	if !photoBase64RE.MatchString(b64) {
		return nil, errors.New("foto inválida")
	}
	buf, err := base64.StdEncoding.DecodeString(b64)
	if err != nil {
		return nil, errors.New("foto inválida")
	}
	return &parsedPhoto{mime: mime, buf: buf}, nil
}

// validatePhoto confere tamanho e assinatura real do arquivo.
func validatePhoto(p *parsedPhoto, maxBytes int) (mime, ext string, err error) {
	if p == nil || len(p.buf) == 0 {
		return "", "", fmt.Errorf("foto vazia")
	}
	if len(p.buf) > maxBytes {
		return "", "", fmt.Errorf("foto maior que %d KB", maxBytes/1024)
	}
	b := p.buf
	isJpeg := len(b) >= 3 && b[0] == 0xff && b[1] == 0xd8 && b[2] == 0xff
	isPng := len(b) >= 4 && b[0] == 0x89 && b[1] == 0x50 && b[2] == 0x4e && b[3] == 0x47
	isWebp := len(b) >= 12 && string(b[0:4]) == "RIFF" && string(b[8:12]) == "WEBP"
	switch {
	case isJpeg:
		return "image/jpeg", "jpg", nil
	case isPng:
		return "image/png", "png", nil
	case isWebp:
		return "image/webp", "webp", nil
	}
	return "", "", errors.New("formato inválido (use JPEG, PNG ou WebP)")
}

func safePhotoID(id string) (string, error) {
	clean := regexp.MustCompile(`[^A-Za-z0-9_-]`).ReplaceAllString(id, "")
	if id == "" || clean != id || len(clean) > 64 {
		return "", errors.New("id inválido")
	}
	return clean, nil
}

func (a *App) savePhoto(id string, buf []byte, ext string) (string, error) {
	base, err := safePhotoID(id)
	if err != nil {
		return "", err
	}
	if err := os.MkdirAll(a.cfg.PhotoDir, 0o755); err != nil {
		return "", err
	}
	for e := range mimeByExt {
		p := filepath.Join(a.cfg.PhotoDir, base+"."+e)
		if _, err := os.Stat(p); err == nil {
			_ = os.Remove(p)
		}
	}
	dest := filepath.Join(a.cfg.PhotoDir, base+"."+ext)
	if err := os.WriteFile(dest, buf, 0o644); err != nil {
		return "", err
	}
	return base + "." + ext, nil
}

func (a *App) readPhoto(id, ext string) ([]byte, string, bool) {
	if _, ok := mimeByExt[ext]; !ok {
		return nil, "", false
	}
	base, err := safePhotoID(id)
	if err != nil {
		return nil, "", false
	}
	b, err := os.ReadFile(filepath.Join(a.cfg.PhotoDir, base+"."+ext))
	if err != nil {
		return nil, "", false
	}
	return b, mimeByExt[ext], true
}

func (a *App) deletePhoto(id string) {
	base, err := safePhotoID(id)
	if err != nil {
		return
	}
	for e := range mimeByExt {
		_ = os.Remove(filepath.Join(a.cfg.PhotoDir, base+"."+e))
	}
}

func (a *App) photoCount() int {
	entries, err := os.ReadDir(a.cfg.PhotoDir)
	if err != nil {
		return 0
	}
	n := 0
	for _, e := range entries {
		low := strings.ToLower(e.Name())
		if strings.HasSuffix(low, ".jpg") || strings.HasSuffix(low, ".png") || strings.HasSuffix(low, ".webp") {
			n++
		}
	}
	return n
}
