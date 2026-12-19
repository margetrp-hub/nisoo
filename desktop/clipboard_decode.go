package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"image/png"
)

const (
	dibHeaderMinSize = 40
	dibMaxDimension  = 8192
)

// dibToPNGDataURI converts a raw CF_DIB (BITMAPINFOHEADER + BGR/BGRA pixels) payload
// into a PNG data URI usable directly by the WebUI multimodal composer.
func dibToPNGDataURI(dib []byte) (string, error) {
	if len(dib) < dibHeaderMinSize {
		return "", errors.New("clipboard DIB header is too short")
	}
	headerSize := int(binary.LittleEndian.Uint32(dib[0:4]))
	if headerSize < dibHeaderMinSize || headerSize > len(dib) {
		return "", fmt.Errorf("invalid DIB header size: %d", headerSize)
	}
	width := int(int32(binary.LittleEndian.Uint32(dib[4:8])))
	rawHeight := int(int32(binary.LittleEndian.Uint32(dib[8:12])))
	planes := int(binary.LittleEndian.Uint16(dib[12:14]))
	bpp := int(binary.LittleEndian.Uint16(dib[14:16]))
	compression := binary.LittleEndian.Uint32(dib[16:20])

	topDown := rawHeight < 0
	height := rawHeight
	if height < 0 {
		height = -height
	}
	if width <= 0 || height <= 0 || width > dibMaxDimension || height > dibMaxDimension {
		return "", fmt.Errorf("unsupported DIB dimensions: %dx%d", width, height)
	}
	if planes != 1 {
		return "", fmt.Errorf("unsupported DIB planes: %d", planes)
	}
	if bpp != 24 && bpp != 32 {
		return "", fmt.Errorf("unsupported DIB bit depth: %d", bpp)
	}
	if compression != 0 && compression != 3 { // BI_RGB (0) or BI_BITFIELDS (3)
		return "", fmt.Errorf("unsupported DIB compression: %d", compression)
	}

	pixelOffset := headerSize
	// For BI_BITFIELDS with BITMAPINFOHEADER (40 bytes), 3 DWORD masks (12 bytes) follow the header.
	if compression == 3 && headerSize == dibHeaderMinSize {
		pixelOffset += 12
	}
	if pixelOffset > len(dib) {
		return "", errors.New("clipboard DIB pixel offset out of range")
	}

	stride := ((width*bpp + 31) / 32) * 4
	neededBytes := stride * height
	if len(dib)-pixelOffset < neededBytes {
		return "", errors.New("clipboard DIB pixel data truncated")
	}

	pixels := dib[pixelOffset:]
	img := image.NewNRGBA(image.Rect(0, 0, width, height))
	dstPix := img.Pix
	dstStride := img.Stride
	bytesPerPixel := bpp / 8

	for row := 0; row < height; row++ {
		srcY := row
		if !topDown {
			srcY = height - 1 - row
		}
		rowStart := srcY * stride
		dstRow := row * dstStride
		for col := 0; col < width; col++ {
			off := rowStart + col*bytesPerPixel
			dOff := dstRow + col*4
			dstPix[dOff] = pixels[off+2]   // R
			dstPix[dOff+1] = pixels[off+1] // G
			dstPix[dOff+2] = pixels[off]   // B
			a := uint8(255)
			if bytesPerPixel == 4 && pixels[off+3] != 0 {
				a = pixels[off+3]
			}
			dstPix[dOff+3] = a
		}
	}

	var encoded image.Image = img
	if width > defaultDesktopScreenMaxDimension || height > defaultDesktopScreenMaxDimension {
		encoded = downscaleNRGBA(img, defaultDesktopScreenMaxDimension)
	}

	var out bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&out, encoded); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(out.Bytes()), nil
}
