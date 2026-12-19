package main

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image"
	"image/png"
)

const defaultDesktopScreenMaxDimension = 1600

func computeScaledDims(srcW, srcH, maxDim int) (int, int) {
	if maxDim <= 0 || (srcW <= maxDim && srcH <= maxDim) {
		return srcW, srcH
	}
	if srcW >= srcH {
		return maxDim, max(1, (srcH*maxDim+srcW/2)/srcW)
	}
	return max(1, (srcW*maxDim+srcH/2)/srcH), maxDim
}

func encodePNGDataURI(img image.Image) (string, error) {
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestSpeed}
	if err := enc.Encode(&buf, img); err != nil {
		return "", err
	}
	const prefix = "data:image/png;base64,"
	pngBytes := buf.Bytes()
	out := make([]byte, len(prefix)+base64.StdEncoding.EncodedLen(len(pngBytes)))
	copy(out, prefix)
	base64.StdEncoding.Encode(out[len(prefix):], pngBytes)
	return string(out), nil
}

// bgraBufferToPNGDataURI converts raw top-down 32-bit BGRA pixels into a PNG
// data URI, fusing BGRA->RGBA and downscaling in a single pass when width or
// height exceeds maxDim to avoid allocating a full-resolution intermediate image.
func bgraBufferToPNGDataURI(bgra []byte, width, height, maxDim int) (string, error) {
	if width <= 0 || height <= 0 || len(bgra) < width*height*4 {
		return "", errors.New("invalid BGRA screen buffer")
	}
	dstW, dstH := computeScaledDims(width, height, maxDim)
	dst := image.NewRGBA(image.Rect(0, 0, dstW, dstH))
	dstPix := dst.Pix
	dstStride := dst.Stride
	rowBytes := width * 4

	if dstW == width && dstH == height {
		for y := range height {
			rowOffset := y * rowBytes
			dstRow := y * dstStride
			for x := range width {
				p := rowOffset + x*4
				d := dstRow + x*4
				dstPix[d] = bgra[p+2]
				dstPix[d+1] = bgra[p+1]
				dstPix[d+2] = bgra[p]
				dstPix[d+3] = 255
			}
		}
	} else {
		xScale := float64(max(1, width-1)) / float64(max(1, dstW-1))
		yScale := float64(max(1, height-1)) / float64(max(1, dstH-1))
		sxTable := make([]int, dstW)
		for dx := range dstW {
			sxTable[dx] = min(width-1, int(float64(dx)*xScale+0.5)) * 4
		}
		for dy := range dstH {
			sy := min(height-1, int(float64(dy)*yScale+0.5))
			srcRow := sy * rowBytes
			dstRow := dy * dstStride
			for dx := range dstW {
				p := srcRow + sxTable[dx]
				d := dstRow + dx*4
				dstPix[d] = bgra[p+2]
				dstPix[d+1] = bgra[p+1]
				dstPix[d+2] = bgra[p]
				dstPix[d+3] = 255
			}
		}
	}
	return encodePNGDataURI(dst)
}
