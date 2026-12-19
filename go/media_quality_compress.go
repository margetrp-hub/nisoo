package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/jpeg"
	_ "image/png"
	"math"
	"strings"
	"sync"
)

const (
	defaultQualityMaxDimension = 768
	defaultQualityJPEGQuality  = 82
	smallJPEGPassThroughBytes  = 120 * 1024
	maxBoundedImagePixels      = 36_000_000
	maxQualityURICacheEntries  = 64
	maxQualityURICacheBytes    = 16 << 20
)

var errImageExceedsPixelLimit = errors.New("image dimensions exceed pixel safety limit")

// decodeImageBounded validates image dimensions via image.DecodeConfig before
// allocating the full decoded pixel buffer, preventing image decompression bombs.
func decodeImageBounded(raw []byte, maxPixels int) (image.Image, string, error) {
	if len(raw) == 0 {
		return nil, "", errors.New("empty image data")
	}
	if maxPixels <= 0 {
		maxPixels = maxBoundedImagePixels
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, "", err
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || int64(cfg.Width)*int64(cfg.Height) > int64(maxPixels) {
		return nil, "", errImageExceedsPixelLimit
	}
	return image.Decode(bytes.NewReader(raw))
}

func encodeBase64DataURI(mimeType string, raw []byte) string {
	prefixLen := len("data:") + len(mimeType) + len(";base64,")
	encLen := base64.StdEncoding.EncodedLen(len(raw))
	buf := make([]byte, prefixLen+encLen)
	n := copy(buf, "data:")
	n += copy(buf[n:], mimeType)
	n += copy(buf[n:], ";base64,")
	base64.StdEncoding.Encode(buf[n:], raw)
	return string(buf)
}

type qualityURICacheKey struct {
	sum         [32]byte
	maxDim      int
	jpegQuality int
}

type qualityURICacheEntry struct {
	uri      string
	lastUsed int64
}

var (
	qualityURICacheMu    sync.Mutex
	qualityURICache      = map[qualityURICacheKey]qualityURICacheEntry{}
	qualityURICacheBytes int
	qualityURICacheSeq   int64
)

// compressQualityImageBytes downscales and JPEG-compresses PNG/JPEG images for
// vision quality review without altering the original asset delivered to users.
func compressQualityImageBytes(data []byte, mimeType string, maxDim, jpegQuality int) (string, bool) {
	normMime := strings.ToLower(strings.TrimSpace(mimeType))
	if normMime == "" || (normMime != "image/png" && normMime != "image/jpeg" && normMime != "image/jpg") {
		return "", false
	}
	if len(data) == 0 {
		return "", false
	}
	if (normMime == "image/jpeg" || normMime == "image/jpg") && len(data) <= smallJPEGPassThroughBytes {
		return encodeBase64DataURI("image/jpeg", data), true
	}
	if maxDim <= 0 {
		maxDim = defaultQualityMaxDimension
	}
	if jpegQuality <= 0 || jpegQuality > 100 {
		jpegQuality = defaultQualityJPEGQuality
	}
	src, _, err := decodeImageBounded(data, maxBoundedImagePixels)
	if err != nil {
		return "", false
	}
	bounds := src.Bounds()
	srcW := bounds.Dx()
	srcH := bounds.Dy()
	if srcW <= 0 || srcH <= 0 {
		return "", false
	}
	dst := src
	if srcW > maxDim || srcH > maxDim {
		dstW, dstH := fitDimensions(srcW, srcH, maxDim)
		dst = resizeBilinearNRGBA(src, dstW, dstH)
	}
	var out bytes.Buffer
	if err := jpeg.Encode(&out, dst, &jpeg.Options{Quality: jpegQuality}); err != nil {
		return "", false
	}
	encoded := out.Bytes()
	if len(encoded) == 0 || len(encoded) >= len(data) {
		return "", false
	}
	return encodeBase64DataURI("image/jpeg", encoded), true
}

// compressQualityImageDataURI compacts PNG/JPEG data URIs for vision quality checks,
// falling back transparently to the original URI when compression is inapplicable.
func compressQualityImageDataURI(dataURI string, maxDim, jpegQuality int) string {
	trimmed := strings.TrimSpace(dataURI)
	header, payload, ok := strings.Cut(trimmed, ",")
	if !ok {
		return dataURI
	}
	lowerHeader := strings.ToLower(header)
	semiIdx := strings.Index(lowerHeader, ";base64")
	if !strings.HasPrefix(lowerHeader, "data:") || semiIdx < 0 {
		return dataURI
	}
	mimeType := lowerHeader[len("data:"):semiIdx]
	if mimeType != "image/png" && mimeType != "image/jpeg" && mimeType != "image/jpg" {
		return dataURI
	}
	// Fast-path small JPEGs without paying base64 decode + re-encode cost.
	if (mimeType == "image/jpeg" || mimeType == "image/jpg") && base64.StdEncoding.DecodedLen(len(payload)) <= smallJPEGPassThroughBytes {
		return trimmed
	}
	if maxDim <= 0 {
		maxDim = defaultQualityMaxDimension
	}
	if jpegQuality <= 0 || jpegQuality > 100 {
		jpegQuality = defaultQualityJPEGQuality
	}
	cacheKey := qualityURICacheKey{
		sum:         sha256.Sum256([]byte(trimmed)),
		maxDim:      maxDim,
		jpegQuality: jpegQuality,
	}
	qualityURICacheMu.Lock()
	if cached, found := qualityURICache[cacheKey]; found {
		qualityURICacheSeq++
		cached.lastUsed = qualityURICacheSeq
		qualityURICache[cacheKey] = cached
		qualityURICacheMu.Unlock()
		return cached.uri
	}
	qualityURICacheMu.Unlock()

	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return dataURI
	}
	result := dataURI
	if compressed, ok := compressQualityImageBytes(raw, mimeType, maxDim, jpegQuality); ok {
		result = compressed
	}
	if len(result) <= maxQualityURICacheBytes/4 {
		qualityURICacheMu.Lock()
		for len(qualityURICache) >= maxQualityURICacheEntries || (qualityURICacheBytes+len(result) > maxQualityURICacheBytes && len(qualityURICache) > 0) {
			var oldestKey qualityURICacheKey
			var oldestSeq int64
			first := true
			for k, v := range qualityURICache {
				if first || v.lastUsed < oldestSeq {
					oldestKey = k
					oldestSeq = v.lastUsed
					first = false
				}
			}
			qualityURICacheBytes -= len(qualityURICache[oldestKey].uri)
			delete(qualityURICache, oldestKey)
		}
		qualityURICacheSeq++
		qualityURICache[cacheKey] = qualityURICacheEntry{uri: result, lastUsed: qualityURICacheSeq}
		qualityURICacheBytes += len(result)
		qualityURICacheMu.Unlock()
	}
	return result
}

func fitDimensions(width, height, maxDim int) (int, int) {
	if width >= height {
		scaledH := max(1, (height*maxDim+width/2)/width)
		return maxDim, scaledH
	}
	scaledW := max(1, (width*maxDim+height/2)/height)
	return scaledW, maxDim
}

type bilinearCoord struct {
	i0   int
	i1   int
	frac uint32
}

func unpremulRGBA8(r, g, b, a uint8) (uint8, uint8, uint8, uint8) {
	if a == 255 || a == 0 {
		return r, g, b, a
	}
	aa := uint32(a)
	rr := (uint32(r)*255 + aa/2) / aa
	if rr > 255 {
		rr = 255
	}
	gg := (uint32(g)*255 + aa/2) / aa
	if gg > 255 {
		gg = 255
	}
	bb := (uint32(b)*255 + aa/2) / aa
	if bb > 255 {
		bb = 255
	}
	return uint8(rr), uint8(gg), uint8(bb), a
}

func resizeBilinearNRGBA(src image.Image, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	if cropped, ok := src.(cropRectImage); ok {
		sb = cropped.rect.Intersect(cropped.img.Bounds())
		src = cropped.img
	}
	srcW := sb.Dx()
	srcH := sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW <= 0 || srcH <= 0 || dstW <= 0 || dstH <= 0 {
		return dst
	}
	if srcW == 1 && srcH == 1 {
		c := color.NRGBAModel.Convert(src.At(sb.Min.X, sb.Min.Y)).(color.NRGBA)
		pix := dst.Pix
		for i := 0; i < len(pix); i += 4 {
			pix[i] = c.R
			pix[i+1] = c.G
			pix[i+2] = c.B
			pix[i+3] = c.A
		}
		return dst
	}

	xScale := float64(srcW-1) / float64(max(1, dstW-1))
	yScale := float64(srcH-1) / float64(max(1, dstH-1))
	xs := make([]bilinearCoord, dstW)
	for dx := range dstW {
		sx := float64(dx) * xScale
		x0 := int(sx)
		x1 := min(x0+1, srcW-1)
		fx := uint32(math.Round((sx - float64(x0)) * 256))
		xs[dx] = bilinearCoord{i0: x0, i1: x1, frac: fx}
	}

	switch img := src.(type) {
	case *image.NRGBA:
		resizeBilinearFromNRGBA(img, sb, dst, dstW, dstH, yScale, xs)
		return dst
	case *image.RGBA:
		resizeBilinearFromRGBA(img, sb, dst, dstW, dstH, yScale, xs)
		return dst
	case *image.YCbCr:
		resizeBilinearFromYCbCr(img, sb, dst, dstW, dstH, yScale, xs)
		return dst
	default:
		nrgba := image.NewNRGBA(image.Rect(0, 0, srcW, srcH))
		draw.Draw(nrgba, nrgba.Bounds(), src, sb.Min, draw.Src)
		resizeBilinearFromNRGBA(nrgba, nrgba.Bounds(), dst, dstW, dstH, yScale, xs)
		return dst
	}
}

func resizeBilinearFromNRGBA(src *image.NRGBA, sb image.Rectangle, dst *image.NRGBA, dstW, dstH int, yScale float64, xs []bilinearCoord) {
	srcPix := src.Pix
	srcStride := src.Stride
	dstPix := dst.Pix
	dstStride := dst.Stride
	baseX := sb.Min.X - src.Rect.Min.X
	baseY := sb.Min.Y - src.Rect.Min.Y
	srcH := sb.Dy()

	for dy := range dstH {
		sy := float64(dy) * yScale
		y0 := int(sy)
		y1 := min(y0+1, srcH-1)
		fy := uint32(math.Round((sy - float64(y0)) * 256))
		ify := 256 - fy
		row0 := (baseY + y0) * srcStride
		row1 := (baseY + y1) * srcStride
		dstRow := dy * dstStride

		for dx := range dstW {
			xc := xs[dx]
			fx := xc.frac
			ifx := 256 - fx
			w00 := ifx * ify
			w10 := fx * ify
			w01 := ifx * fy
			w11 := fx * fy

			o00 := row0 + (baseX+xc.i0)*4
			o10 := row0 + (baseX+xc.i1)*4
			o01 := row1 + (baseX+xc.i0)*4
			o11 := row1 + (baseX+xc.i1)*4
			do := dstRow + dx*4

			dstPix[do] = uint8((uint32(srcPix[o00])*w00 + uint32(srcPix[o10])*w10 + uint32(srcPix[o01])*w01 + uint32(srcPix[o11])*w11 + 32768) >> 16)
			dstPix[do+1] = uint8((uint32(srcPix[o00+1])*w00 + uint32(srcPix[o10+1])*w10 + uint32(srcPix[o01+1])*w01 + uint32(srcPix[o11+1])*w11 + 32768) >> 16)
			dstPix[do+2] = uint8((uint32(srcPix[o00+2])*w00 + uint32(srcPix[o10+2])*w10 + uint32(srcPix[o01+2])*w01 + uint32(srcPix[o11+2])*w11 + 32768) >> 16)
			dstPix[do+3] = uint8((uint32(srcPix[o00+3])*w00 + uint32(srcPix[o10+3])*w10 + uint32(srcPix[o01+3])*w01 + uint32(srcPix[o11+3])*w11 + 32768) >> 16)
		}
	}
}

func resizeBilinearFromRGBA(src *image.RGBA, sb image.Rectangle, dst *image.NRGBA, dstW, dstH int, yScale float64, xs []bilinearCoord) {
	srcPix := src.Pix
	srcStride := src.Stride
	dstPix := dst.Pix
	dstStride := dst.Stride
	baseX := sb.Min.X - src.Rect.Min.X
	baseY := sb.Min.Y - src.Rect.Min.Y
	srcH := sb.Dy()

	for dy := range dstH {
		sy := float64(dy) * yScale
		y0 := int(sy)
		y1 := min(y0+1, srcH-1)
		fy := uint32(math.Round((sy - float64(y0)) * 256))
		ify := 256 - fy
		row0 := (baseY + y0) * srcStride
		row1 := (baseY + y1) * srcStride
		dstRow := dy * dstStride

		for dx := range dstW {
			xc := xs[dx]
			fx := xc.frac
			ifx := 256 - fx
			w00 := ifx * ify
			w10 := fx * ify
			w01 := ifx * fy
			w11 := fx * fy

			o00 := row0 + (baseX+xc.i0)*4
			o10 := row0 + (baseX+xc.i1)*4
			o01 := row1 + (baseX+xc.i0)*4
			o11 := row1 + (baseX+xc.i1)*4
			r00, g00, b00, a00 := unpremulRGBA8(srcPix[o00], srcPix[o00+1], srcPix[o00+2], srcPix[o00+3])
			r10, g10, b10, a10 := unpremulRGBA8(srcPix[o10], srcPix[o10+1], srcPix[o10+2], srcPix[o10+3])
			r01, g01, b01, a01 := unpremulRGBA8(srcPix[o01], srcPix[o01+1], srcPix[o01+2], srcPix[o01+3])
			r11, g11, b11, a11 := unpremulRGBA8(srcPix[o11], srcPix[o11+1], srcPix[o11+2], srcPix[o11+3])
			do := dstRow + dx*4

			dstPix[do] = uint8((uint32(r00)*w00 + uint32(r10)*w10 + uint32(r01)*w01 + uint32(r11)*w11 + 32768) >> 16)
			dstPix[do+1] = uint8((uint32(g00)*w00 + uint32(g10)*w10 + uint32(g01)*w01 + uint32(g11)*w11 + 32768) >> 16)
			dstPix[do+2] = uint8((uint32(b00)*w00 + uint32(b10)*w10 + uint32(b01)*w01 + uint32(b11)*w11 + 32768) >> 16)
			dstPix[do+3] = uint8((uint32(a00)*w00 + uint32(a10)*w10 + uint32(a01)*w01 + uint32(a11)*w11 + 32768) >> 16)
		}
	}
}

func resizeBilinearFromYCbCr(src *image.YCbCr, sb image.Rectangle, dst *image.NRGBA, dstW, dstH int, yScale float64, xs []bilinearCoord) {
	dstPix := dst.Pix
	dstStride := dst.Stride
	minX := sb.Min.X
	minY := sb.Min.Y
	srcH := sb.Dy()

	for dy := range dstH {
		sy := float64(dy) * yScale
		y0 := int(sy)
		y1 := min(y0+1, srcH-1)
		fy := uint32(math.Round((sy - float64(y0)) * 256))
		ify := 256 - fy
		py0 := minY + y0
		py1 := minY + y1
		dstRow := dy * dstStride

		for dx := range dstW {
			xc := xs[dx]
			fx := xc.frac
			ifx := 256 - fx
			w00 := ifx * ify
			w10 := fx * ify
			w01 := ifx * fy
			w11 := fx * fy

			px0 := minX + xc.i0
			px1 := minX + xc.i1

			yi00 := src.YOffset(px0, py0)
			ci00 := src.COffset(px0, py0)
			r00, g00, b00 := color.YCbCrToRGB(src.Y[yi00], src.Cb[ci00], src.Cr[ci00])

			yi10 := src.YOffset(px1, py0)
			ci10 := src.COffset(px1, py0)
			r10, g10, b10 := color.YCbCrToRGB(src.Y[yi10], src.Cb[ci10], src.Cr[ci10])

			yi01 := src.YOffset(px0, py1)
			ci01 := src.COffset(px0, py1)
			r01, g01, b01 := color.YCbCrToRGB(src.Y[yi01], src.Cb[ci01], src.Cr[ci01])

			yi11 := src.YOffset(px1, py1)
			ci11 := src.COffset(px1, py1)
			r11, g11, b11 := color.YCbCrToRGB(src.Y[yi11], src.Cb[ci11], src.Cr[ci11])

			do := dstRow + dx*4
			dstPix[do] = uint8((uint32(r00)*w00 + uint32(r10)*w10 + uint32(r01)*w01 + uint32(r11)*w11 + 32768) >> 16)
			dstPix[do+1] = uint8((uint32(g00)*w00 + uint32(g10)*w10 + uint32(g01)*w01 + uint32(g11)*w11 + 32768) >> 16)
			dstPix[do+2] = uint8((uint32(b00)*w00 + uint32(b10)*w10 + uint32(b01)*w01 + uint32(b11)*w11 + 32768) >> 16)
			dstPix[do+3] = 255
		}
	}
}
