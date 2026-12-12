package gallery

import (
	"bytes"
	"encoding/binary"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"strings"
	"time"
)

// PhotoMetadata holds lightweight metadata extracted from the header bytes of an image.
type PhotoMetadata struct {
	Width       int
	Height      int
	Orientation int
	TakenAt     *time.Time
	CameraMake  string
	CameraModel string
}

// ExtractPhotoMetadata parses image dimensions and EXIF tags (DateTimeOriginal,
// Make, Model, Orientation) from the initial bytes of an image without decoding
// the full pixel buffer, keeping memory usage minimal on low-RAM VPS hosts.
func ExtractPhotoMetadata(data []byte) PhotoMetadata {
	var meta PhotoMetadata

	// 1. Try standard Go image config (JPEG, PNG, GIF).
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(data)); err == nil && cfg.Width > 0 && cfg.Height > 0 {
		meta.Width = cfg.Width
		meta.Height = cfg.Height
	}

	// 2. Try WebP header dimensions if not decoded above.
	if meta.Width == 0 || meta.Height == 0 {
		if w, h, ok := parseWebPDimensions(data); ok {
			meta.Width = w
			meta.Height = h
		}
	}

	// 3. Parse EXIF APP1 block from JPEG streams.
	if len(data) > 4 && data[0] == 0xFF && data[1] == 0xD8 {
		parseJPEGExif(data, &meta)
	}

	// 4. Swap width/height if EXIF orientation rotates 90 or 270 degrees.
	if meta.Orientation >= 5 && meta.Orientation <= 8 && meta.Width > 0 && meta.Height > 0 {
		meta.Width, meta.Height = meta.Height, meta.Width
	}

	return meta
}

func parseWebPDimensions(data []byte) (int, int, bool) {
	if len(data) < 30 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return 0, 0, false
	}
	chunk := string(data[12:16])
	switch chunk {
	case "VP8X":
		if len(data) < 30 {
			return 0, 0, false
		}
		w := int(data[24]) | int(data[25])<<8 | int(data[26])<<16
		h := int(data[27]) | int(data[28])<<8 | int(data[29])<<16
		return w + 1, h + 1, true
	case "VP8 ":
		if len(data) < 30 || data[23] != 0x9D || data[24] != 0x01 || data[25] != 0x2A {
			return 0, 0, false
		}
		w := int(binary.LittleEndian.Uint16(data[26:28])) & 0x3FFF
		h := int(binary.LittleEndian.Uint16(data[28:30])) & 0x3FFF
		return w, h, w > 0 && h > 0
	case "VP8L":
		if len(data) < 25 || data[20] != 0x2F {
			return 0, 0, false
		}
		bits := binary.LittleEndian.Uint32(data[21:25])
		w := int(bits&0x3FFF) + 1
		h := int((bits>>14)&0x3FFF) + 1
		return w, h, true
	}
	return 0, 0, false
}

func parseJPEGExif(data []byte, meta *PhotoMetadata) {
	pos := 2
	for pos+4 <= len(data) {
		if data[pos] != 0xFF {
			break
		}
		// Skip fill 0xFF bytes.
		for pos < len(data) && data[pos] == 0xFF {
			pos++
		}
		if pos >= len(data) {
			break
		}
		marker := data[pos]
		pos++
		// SOS or EOI stops header scan.
		if marker == 0xDA || marker == 0xD9 {
			break
		}
		// Standalone markers without length.
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			continue
		}
		if pos+2 > len(data) {
			break
		}
		segLen := int(binary.BigEndian.Uint16(data[pos : pos+2]))
		if segLen < 2 || pos+segLen > len(data) {
			break
		}
		payload := data[pos+2 : pos+segLen]
		if marker == 0xE1 && len(payload) > 6 && string(payload[0:6]) == "Exif\x00\x00" {
			parseTIFF(payload[6:], meta)
			return
		}
		pos += segLen
	}
}

func parseTIFF(tiff []byte, meta *PhotoMetadata) {
	if len(tiff) < 8 {
		return
	}
	var bo binary.ByteOrder
	switch string(tiff[0:2]) {
	case "II":
		bo = binary.LittleEndian
	case "MM":
		bo = binary.BigEndian
	default:
		return
	}
	if bo.Uint16(tiff[2:4]) != 42 {
		return
	}
	ifd0Offset := int(bo.Uint32(tiff[4:8]))
	if ifd0Offset <= 0 || ifd0Offset+2 > len(tiff) {
		return
	}

	var exifIFDOffset int
	var fallbackDate *time.Time

	walkIFD(tiff, bo, ifd0Offset, func(tag uint16, typ uint16, count uint32, valBytes []byte, rawOffset uint32) {
		switch tag {
		case 0x010F: // Make
			if s := readExifString(tiff, typ, count, valBytes, rawOffset); s != "" {
				meta.CameraMake = s
			}
		case 0x0110: // Model
			if s := readExifString(tiff, typ, count, valBytes, rawOffset); s != "" {
				meta.CameraModel = s
			}
		case 0x0112: // Orientation
			if typ == 3 && count >= 1 && len(valBytes) >= 2 {
				meta.Orientation = int(bo.Uint16(valBytes[0:2]))
			}
		case 0x0132: // DateTime
			if s := readExifString(tiff, typ, count, valBytes, rawOffset); s != "" {
				if parsed, ok := parseExifTime(s); ok {
					fallbackDate = &parsed
				}
			}
		case 0x8769: // ExifIFDPointer
			if count == 1 && (typ == 4 || typ == 13) {
				exifIFDOffset = int(rawOffset)
			}
		}
	})

	if exifIFDOffset > 0 && exifIFDOffset+2 <= len(tiff) {
		var digitized *time.Time
		walkIFD(tiff, bo, exifIFDOffset, func(tag uint16, typ uint16, count uint32, valBytes []byte, rawOffset uint32) {
			switch tag {
			case 0x9003: // DateTimeOriginal
				if s := readExifString(tiff, typ, count, valBytes, rawOffset); s != "" {
					if parsed, ok := parseExifTime(s); ok {
						meta.TakenAt = &parsed
					}
				}
			case 0x9004: // DateTimeDigitized
				if s := readExifString(tiff, typ, count, valBytes, rawOffset); s != "" {
					if parsed, ok := parseExifTime(s); ok {
						digitized = &parsed
					}
				}
			}
		})
		if meta.TakenAt == nil && digitized != nil {
			meta.TakenAt = digitized
		}
	}

	if meta.TakenAt == nil && fallbackDate != nil {
		meta.TakenAt = fallbackDate
	}
}

func walkIFD(tiff []byte, bo binary.ByteOrder, offset int, fn func(tag, typ uint16, count uint32, valBytes []byte, rawOffset uint32)) {
	if offset < 0 || offset+2 > len(tiff) {
		return
	}
	entries := int(bo.Uint16(tiff[offset : offset+2]))
	if entries > 256 {
		entries = 256
	}
	base := offset + 2
	for i := 0; i < entries; i++ {
		e := base + i*12
		if e+12 > len(tiff) {
			break
		}
		tag := bo.Uint16(tiff[e : e+2])
		typ := bo.Uint16(tiff[e+2 : e+4])
		count := bo.Uint32(tiff[e+4 : e+8])
		valBytes := tiff[e+8 : e+12]
		rawOffset := bo.Uint32(valBytes)
		fn(tag, typ, count, valBytes, rawOffset)
	}
}

func readExifString(tiff []byte, typ uint16, count uint32, valBytes []byte, rawOffset uint32) string {
	if typ != 2 || count == 0 || count > 256 {
		return ""
	}
	var raw []byte
	if count <= 4 {
		raw = valBytes[:count]
	} else {
		start := int(rawOffset)
		end := start + int(count)
		if start < 0 || end > len(tiff) {
			return ""
		}
		raw = tiff[start:end]
	}
	return strings.TrimSpace(strings.TrimRight(string(raw), "\x00"))
}

func parseExifTime(value string) (time.Time, bool) {
	value = strings.TrimSpace(value)
	if value == "" || strings.HasPrefix(value, "0000:00:00") {
		return time.Time{}, false
	}
	for _, layout := range []string{
		"2006:01:02 15:04:05",
		"2006-01-02 15:04:05",
		time.RFC3339,
	} {
		if parsed, err := time.ParseInLocation(layout, value, time.UTC); err == nil {
			if parsed.Year() >= 1970 && parsed.Year() <= 2100 {
				return parsed.UTC(), true
			}
		}
	}
	return time.Time{}, false
}

// ReadBoundedHeader reads up to limit bytes from r without over-allocating.
func ReadBoundedHeader(r io.Reader, limit int64) ([]byte, error) {
	if limit <= 0 {
		limit = 256 << 10
	}
	return io.ReadAll(io.LimitReader(r, limit))
}
