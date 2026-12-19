package main

import (
	"encoding/binary"
	"errors"
	"fmt"
	"image"
	"math/bits"
)

const (
	dibHeaderMinSize = 40
	dibMaxDimension  = 8192
)

type bitfieldChannel struct {
	mask  uint32
	shift uint8
	max   uint32
}

func makeBitfieldChannel(mask uint32) bitfieldChannel {
	if mask == 0 {
		return bitfieldChannel{}
	}
	shift := uint8(bits.TrailingZeros32(mask))
	return bitfieldChannel{
		mask:  mask,
		shift: shift,
		max:   mask >> shift,
	}
}

func (c bitfieldChannel) extract(pixel uint32) uint8 {
	if c.max == 0 {
		return 0
	}
	v := (pixel & c.mask) >> c.shift
	if c.max == 255 {
		return uint8(v)
	}
	return uint8((v*255 + c.max/2) / c.max)
}

// dibToPNGDataURI converts a raw CF_DIB (BITMAPINFOHEADER + BGR/BGRA or
// BI_BITFIELDS pixels) payload into a PNG data URI usable directly by the
// WebUI multimodal composer, fusing flip + channel decode + downscaling.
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
	var rCh, gCh, bCh, aCh bitfieldChannel
	useBitfields := false
	if compression == 3 && bpp == 32 {
		maskOffset := dibHeaderMinSize
		if headerSize == dibHeaderMinSize {
			pixelOffset += 12
		}
		if len(dib) < maskOffset+12 {
			return "", errors.New("clipboard DIB bitfield masks truncated")
		}
		rMask := binary.LittleEndian.Uint32(dib[maskOffset : maskOffset+4])
		gMask := binary.LittleEndian.Uint32(dib[maskOffset+4 : maskOffset+8])
		bMask := binary.LittleEndian.Uint32(dib[maskOffset+8 : maskOffset+12])
		var aMask uint32
		if headerSize >= 56 && len(dib) >= maskOffset+16 {
			aMask = binary.LittleEndian.Uint32(dib[maskOffset+12 : maskOffset+16])
		}
		if rMask != 0 || gMask != 0 || bMask != 0 {
			useBitfields = true
			rCh = makeBitfieldChannel(rMask)
			gCh = makeBitfieldChannel(gMask)
			bCh = makeBitfieldChannel(bMask)
			aCh = makeBitfieldChannel(aMask)
		}
	} else if compression == 3 && headerSize == dibHeaderMinSize {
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
	bytesPerPixel := bpp / 8
	dstW, dstH := computeScaledDims(width, height, defaultDesktopScreenMaxDimension)
	img := image.NewNRGBA(image.Rect(0, 0, dstW, dstH))
	dstPix := img.Pix
	dstStride := img.Stride

	sxTable := make([]int, dstW)
	if dstW == width {
		for dx := range dstW {
			sxTable[dx] = dx * bytesPerPixel
		}
	} else {
		xScale := float64(max(1, width-1)) / float64(max(1, dstW-1))
		for dx := range dstW {
			sxTable[dx] = min(width-1, int(float64(dx)*xScale+0.5)) * bytesPerPixel
		}
	}
	yScale := float64(max(1, height-1)) / float64(max(1, dstH-1))

	for dy := range dstH {
		row := dy
		if dstH != height {
			row = min(height-1, int(float64(dy)*yScale+0.5))
		}
		srcY := row
		if !topDown {
			srcY = height - 1 - row
		}
		rowStart := srcY * stride
		dstRow := dy * dstStride
		if useBitfields {
			for dx := range dstW {
				off := rowStart + sxTable[dx]
				px := binary.LittleEndian.Uint32(pixels[off : off+4])
				dOff := dstRow + dx*4
				dstPix[dOff] = rCh.extract(px)
				dstPix[dOff+1] = gCh.extract(px)
				dstPix[dOff+2] = bCh.extract(px)
				a := uint8(255)
				if aCh.max != 0 {
					if av := aCh.extract(px); av != 0 {
						a = av
					}
				}
				dstPix[dOff+3] = a
			}
		} else {
			for dx := range dstW {
				off := rowStart + sxTable[dx]
				dOff := dstRow + dx*4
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
	}
	return encodePNGDataURI(img)
}
