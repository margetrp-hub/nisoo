package main

import (
	_ "embed"
	"encoding/binary"
	"errors"
)

//go:embed assets/nisoo.ico
var embeddedTrayIcon []byte

// extractBestICOFrame selects the 32x32 frame (or the first valid frame) from an ICO container.
func extractBestICOFrame(ico []byte) ([]byte, error) {
	if len(ico) < 6 {
		return nil, errors.New("ico payload too short")
	}
	reserved := binary.LittleEndian.Uint16(ico[0:2])
	typ := binary.LittleEndian.Uint16(ico[2:4])
	count := int(binary.LittleEndian.Uint16(ico[4:6]))
	if reserved != 0 || typ != 1 || count <= 0 {
		return nil, errors.New("invalid ico header")
	}
	if len(ico) < 6+count*16 {
		return nil, errors.New("truncated ico directory")
	}
	var fallback []byte
	for i := 0; i < count; i++ {
		entry := ico[6+i*16 : 6+(i+1)*16]
		w := int(entry[0])
		h := int(entry[1])
		if w == 0 {
			w = 256
		}
		if h == 0 {
			h = 256
		}
		size := int(binary.LittleEndian.Uint32(entry[8:12]))
		offset := int(binary.LittleEndian.Uint32(entry[12:16]))
		if size <= 0 || offset < 6+count*16 || offset+size > len(ico) {
			continue
		}
		frame := ico[offset : offset+size]
		if fallback == nil {
			fallback = frame
		}
		if w == 32 && h == 32 {
			return frame, nil
		}
	}
	if fallback != nil {
		return fallback, nil
	}
	return nil, errors.New("no valid frame found in ico")
}
