package main

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/jpeg"
	_ "image/png"
	"strings"
)

const (
	defaultQualityMaxDimension  = 768
	defaultQualityJPEGQuality   = 82
	smallJPEGPassThroughBytes   = 120 * 1024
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
		return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(data), true
	}
	if maxDim <= 0 {
		maxDim = defaultQualityMaxDimension
	}
	if jpegQuality <= 0 || jpegQuality > 100 {
		jpegQuality = defaultQualityJPEGQuality
	}
	src, _, err := image.Decode(bytes.NewReader(data))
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
	return "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(encoded), true
}

// compressQualityImageDataURI compacts PNG/JPEG data URIs for vision quality checks,
// falling back transparently to the original URI when compression is inapplicable.
func compressQualityImageDataURI(dataURI string, maxDim, jpegQuality int) string {
	header, payload, ok := strings.Cut(strings.TrimSpace(dataURI), ",")
	if !ok || !strings.HasPrefix(strings.ToLower(header), "data:") || !strings.Contains(strings.ToLower(header), ";base64") {
		return dataURI
	}
	mimeType := strings.TrimPrefix(header[:strings.Index(strings.ToLower(header), ";base64")], "data:")
	raw, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		return dataURI
	}
	if compressed, ok := compressQualityImageBytes(raw, mimeType, maxDim, jpegQuality); ok {
		return compressed
	}
	return dataURI
}

func fitDimensions(width, height, maxDim int) (int, int) {
	if width >= height {
		scaledH := max(1, (height*maxDim+width/2)/width)
		return maxDim, scaledH
	}
	scaledW := max(1, (width*maxDim+height/2)/height)
	return scaledW, maxDim
}

func resizeBilinearNRGBA(src image.Image, dstW, dstH int) *image.NRGBA {
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	if srcW == 1 && srcH == 1 {
		c := color.NRGBAModel.Convert(src.At(sb.Min.X, sb.Min.Y)).(color.NRGBA)
		for y := range dstH {
			for x := range dstW {
				dst.SetNRGBA(x, y, c)
			}
		}
		return dst
	}
	xScale := float64(srcW-1) / float64(max(1, dstW-1))
	yScale := float64(srcH-1) / float64(max(1, dstH-1))
	for dy := range dstH {
		sy := float64(dy) * yScale
		y0 := int(sy)
		y1 := min(y0+1, srcH-1)
		fy := sy - float64(y0)
		for dx := range dstW {
			sx := float64(dx) * xScale
			x0 := int(sx)
			x1 := min(x0+1, srcW-1)
			fx := sx - float64(x0)

			c00 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y0)).(color.NRGBA)
			c10 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y0)).(color.NRGBA)
			c01 := color.NRGBAModel.Convert(src.At(sb.Min.X+x0, sb.Min.Y+y1)).(color.NRGBA)
			c11 := color.NRGBAModel.Convert(src.At(sb.Min.X+x1, sb.Min.Y+y1)).(color.NRGBA)

			w00 := (1 - fx) * (1 - fy)
			w10 := fx * (1 - fy)
			w01 := (1 - fx) * fy
			w11 := fx * fy

			r := uint8(float64(c00.R)*w00 + float64(c10.R)*w10 + float64(c01.R)*w01 + float64(c11.R)*w11 + 0.5)
			g := uint8(float64(c00.G)*w00 + float64(c10.G)*w10 + float64(c01.G)*w01 + float64(c11.G)*w11 + 0.5)
			b := uint8(float64(c00.B)*w00 + float64(c10.B)*w10 + float64(c01.B)*w01 + float64(c11.B)*w11 + 0.5)
			a := uint8(float64(c00.A)*w00 + float64(c10.A)*w10 + float64(c01.A)*w01 + float64(c11.A)*w11 + 0.5)
			dst.SetNRGBA(dx, dy, color.NRGBA{R: r, G: g, B: b, A: a})
		}
	}
	return dst
}
