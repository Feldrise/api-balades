// Package images shrinks the uploaded images, so that the app downloads them
// at the size it shows them.
package images

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	_ "image/gif" // Decodes the GIF images.
	"image/jpeg"
	_ "image/png" // Decodes the PNG images.
	"os"
	"path/filepath"

	"golang.org/x/image/draw"
	_ "golang.org/x/image/webp" // Decodes the WebP images.
)

const (
	// CoverMaxWidth is the largest width of a ramble's cover.
	CoverMaxWidth = 1600
	// AvatarMaxWidth is the largest width of a guide's avatar.
	AvatarMaxWidth = 400

	jpegQuality = 80
)

// Shrink decodes an image and encodes it as a JPEG of at most maxWidth pixels
// wide, keeping its proportions. A narrower image is not enlarged. Transparent
// areas become white.
func Shrink(data []byte, maxWidth int) ([]byte, error) {
	source, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("decoding image: %w", err)
	}

	bounds := source.Bounds()
	width, height := bounds.Dx(), bounds.Dy()
	if width > maxWidth {
		height = max(1, height*maxWidth/width)
		width = maxWidth
	}

	shrunk := image.NewRGBA(image.Rect(0, 0, width, height))
	draw.Draw(shrunk, shrunk.Bounds(), image.NewUniform(color.White), image.Point{}, draw.Src)
	draw.CatmullRom.Scale(shrunk, shrunk.Bounds(), source, bounds, draw.Over, nil)

	var encoded bytes.Buffer
	if err := jpeg.Encode(&encoded, shrunk, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return nil, fmt.Errorf("encoding JPEG: %w", err)
	}
	return encoded.Bytes(), nil
}

// Width is the width of an encoded image, read from its header only.
func Width(data []byte) (int, error) {
	config, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return 0, fmt.Errorf("decoding image header: %w", err)
	}
	return config.Width, nil
}

// WriteShrunk shrinks an image as Shrink does and writes it in directory, which
// it creates if missing, as name followed by ".jpg". It returns the file name.
func WriteShrunk(data []byte, maxWidth int, directory string, name string) (string, error) {
	shrunk, err := Shrink(data, maxWidth)
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(directory, os.ModePerm); err != nil {
		return "", fmt.Errorf("failed to create upload directory: %v", err)
	}

	filename := name + ".jpg"
	if err := os.WriteFile(filepath.Join(directory, filename), shrunk, 0644); err != nil {
		return "", fmt.Errorf("failed to write image file: %v", err)
	}
	return filename, nil
}
