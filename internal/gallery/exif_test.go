package gallery

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/jpeg"
	"testing"
	"time"
)

func TestClassifyMedia(t *testing.T) {
	cases := []struct {
		mime string
		name string
		want MediaType
		ok   bool
	}{
		{"image/jpeg", "holiday.jpg", MediaTypePhoto, true},
		{"image/heic", "IMG_001.HEIC", MediaTypePhoto, true},
		{"image/svg+xml", "icon.svg", "", false},
		{"video/mp4", "beach.mp4", MediaTypeVideo, true},
		{"application/octet-stream", "clip.MOV", MediaTypeVideo, true},
		{"application/pdf", "ticket.pdf", "", false},
	}
	for _, tc := range cases {
		got, ok := ClassifyMedia(tc.mime, tc.name)
		if ok != tc.ok || got != tc.want {
			t.Fatalf("ClassifyMedia(%q, %q) = (%q, %v), want (%q, %v)", tc.mime, tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

func TestExtractPhotoMetadataJPEGAndEXIF(t *testing.T) {
	// Generate a valid 16x10 JPEG, then inject a minimal EXIF APP1 header with
	// Orientation=6 (rotate 90 -> 10x16), Make="Sony", Model="A7C", DateTimeOriginal.
	img := image.NewRGBA(image.Rect(0, 0, 16, 10))
	img.Set(0, 0, color.RGBA{R: 255, A: 255})
	var rawJPEG bytes.Buffer
	if err := jpeg.Encode(&rawJPEG, img, nil); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	jpgBytes := rawJPEG.Bytes()

	exifPayload := buildMinimalExif("Sony", "A7C", "2025:08:17 09:30:45", 6)
	var withExif bytes.Buffer
	withExif.Write(jpgBytes[:2]) // SOI
	withExif.Write([]byte{0xFF, 0xE1})
	segLen := uint16(len(exifPayload) + 2)
	_ = binary.Write(&withExif, binary.BigEndian, segLen)
	withExif.Write(exifPayload)
	withExif.Write(jpgBytes[2:])

	meta := ExtractPhotoMetadata(withExif.Bytes())
	// Orientation=6 swaps 16x10 -> 10x16
	if meta.Width != 10 || meta.Height != 16 {
		t.Fatalf("dimensions = %dx%d, want 10x16", meta.Width, meta.Height)
	}
	if meta.CameraMake != "Sony" || meta.CameraModel != "A7C" {
		t.Fatalf("camera = %q / %q, want Sony / A7C", meta.CameraMake, meta.CameraModel)
	}
	wantTime := time.Date(2025, 8, 17, 9, 30, 45, 0, time.UTC)
	if meta.TakenAt == nil || !meta.TakenAt.Equal(wantTime) {
		t.Fatalf("takenAt = %v, want %v", meta.TakenAt, wantTime)
	}
}

func buildMinimalExif(makeStr, modelStr, dtOriginal string, orientation uint16) []byte {
	var tiff bytes.Buffer
	// Little endian TIFF header (8 bytes)
	tiff.WriteString("II")
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(42))
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(8)) // IFD0 offset

	// IFD0: 4 entries (Make, Model, Orientation, ExifIFDPointer) -> 2 + 4*12 + 4 = 54 bytes
	// So ExifIFD starts at 8 + 54 = 62
	// ExifIFD: 1 entry (DateTimeOriginal) -> 2 + 12 + 4 = 18 bytes -> strings start at 80
	makeBytes := append([]byte(makeStr), 0)   // > 4 bytes -> stored at offset
	dtBytes := append([]byte(dtOriginal), 0)  // > 4 bytes -> stored at offset

	makeOff := uint32(80)
	dtOff := makeOff + uint32(len(makeBytes))

	// Model <= 4 bytes including NUL -> stored inline per TIFF/EXIF spec
	var modelInline [4]byte
	copy(modelInline[:], modelStr)
	modelVal := binary.LittleEndian.Uint32(modelInline[:])

	_ = binary.Write(&tiff, binary.LittleEndian, uint16(4))
	// Make (0x010F)
	writeIFDEntry(&tiff, 0x010F, 2, uint32(len(makeBytes)), makeOff)
	// Model (0x0110)
	writeIFDEntry(&tiff, 0x0110, 2, uint32(len(modelStr)+1), modelVal)
	// Orientation (0x0112)
	writeIFDEntry(&tiff, 0x0112, 3, 1, uint32(orientation))
	// ExifIFDPointer (0x8769)
	writeIFDEntry(&tiff, 0x8769, 4, 1, 62)
	// Next IFD = 0
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(0))

	// ExifIFD at offset 62
	_ = binary.Write(&tiff, binary.LittleEndian, uint16(1))
	writeIFDEntry(&tiff, 0x9003, 2, uint32(len(dtBytes)), dtOff)
	_ = binary.Write(&tiff, binary.LittleEndian, uint32(0))

	// Strings at offset 80
	tiff.Write(makeBytes)
	tiff.Write(dtBytes)

	out := append([]byte("Exif\x00\x00"), tiff.Bytes()...)
	return out
}

func writeIFDEntry(buf *bytes.Buffer, tag, typ uint16, count, valOrOff uint32) {
	_ = binary.Write(buf, binary.LittleEndian, tag)
	_ = binary.Write(buf, binary.LittleEndian, typ)
	_ = binary.Write(buf, binary.LittleEndian, count)
	_ = binary.Write(buf, binary.LittleEndian, valOrOff)
}
