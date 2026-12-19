package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
)

const defaultDesktopScreenMaxDimension = 1600

// bgraBufferToPNGDataURI converts raw top-down 32-bit BGRA pixels into a PNG
// data URI, downscaling cleanly when width or height exceeds maxDim.
func bgraBufferToPNGDataURI(bgra []byte, width, height, maxDim int) (string, error) {
	if width <= 0 || height <= 0 || len(bgra) < width*height*4 {
		return "", errors.New("invalid BGRA screen buffer")
	}
	src := image.NewNRGBA(image.Rect(0, 0, width, height))
	dstPix := src.Pix
	dstStride := src.Stride
	rowBytes := width * 4
	for y := range height {
		rowOffset := y * rowBytes
		dstRow := y * dstStride
		for x := range width {
			p := rowOffset + x*4
			d := dstRow + x*4
			// Top-down BGRA -> opaque RGBA.
			dstPix[d] = bgra[p+2]
			dstPix[d+1] = bgra[p+1]
			dstPix[d+2] = bgra[p]
			dstPix[d+3] = 255
		}
	}
	var out image.Image = src
	if maxDim > 0 && (width > maxDim || height > maxDim) {
		out = downscaleNRGBA(src, maxDim)
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, out); err != nil {
		return "", err
	}
	return "data:image/png;base64," + base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func downscaleNRGBA(src *image.NRGBA, maxDim int) *image.NRGBA {
	sb := src.Bounds()
	srcW := sb.Dx()
	srcH := sb.Dy()
	dstW, dstH := srcW, srcH
	if srcW >= srcH {
		dstW = maxDim
		dstH = max(1, (srcH*maxDim+srcW/2)/srcW)
	} else {
		dstH = maxDim
		dstW = max(1, (srcW*maxDim+srcH/2)/srcH)
	}
	dst := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	srcPix := src.Pix
	srcStride := src.Stride
	dstPix := dst.Pix
	dstStride := dst.Stride
	xScale := float64(max(1, srcW-1)) / float64(max(1, dstW-1))
	yScale := float64(max(1, srcH-1)) / float64(max(1, dstH-1))
	for dy := range dstH {
		sy := min(srcH-1, int(float64(dy)*yScale+0.5))
		srcRow := sy * srcStride
		dstRow := dy * dstStride
		for dx := range dstW {
			sx := min(srcW-1, int(float64(dx)*xScale+0.5))
			s := srcRow + sx*4
			d := dstRow + dx*4
			copy(dstPix[d:d+4], srcPix[s:s+4])
		}
	}
	return dst
}
