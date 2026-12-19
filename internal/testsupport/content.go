package testsupport

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"path"
	"strings"
)

// Sample is the smallest genuine file of the kind ext names (".png", ".pdf",
// ".mp4"...), as the server's upload content check reads one: a real 1x1
// picture, a real media container header, a real PDF header. It is nil for an
// extension that is not shown in place and so is never checked.
func Sample(ext string) []byte {
	switch strings.ToLower(ext) {
	case ".png":
		return encoded(func(b *bytes.Buffer, img image.Image) error { return png.Encode(b, img) })
	case ".jpg", ".jpeg":
		return encoded(func(b *bytes.Buffer, img image.Image) error { return jpeg.Encode(b, img, nil) })
	case ".gif":
		return encoded(func(b *bytes.Buffer, img image.Image) error { return gif.Encode(b, img, nil) })
	case ".bmp":
		return bmp1x1()
	case ".webp":
		// A lossless 1x1 WebP.
		return riff("WEBP", []byte("VP8L\x0a\x00\x00\x00\x2f\x00\x00\x00\x10\x07\x10\x11\x11\x88\x88\xfe\x07\x00"))
	case ".avif":
		return ftypBox("avif", "avif", "mif1", "miaf")
	case ".mp4", ".m4v":
		return ftypBox("isom", "isom", "iso2", "avc1", "mp41")
	case ".mov":
		return ftypBox("qt  ", "qt  ")
	case ".m4a":
		return ftypBox("M4A ", "M4A ", "mp42", "isom")
	case ".webm":
		// An EBML header whose DocType is webm.
		return []byte("\x1a\x45\xdf\xa3\x9f\x42\x86\x81\x01\x42\xf7\x81\x01\x42\xf2\x81\x04\x42\xf3\x81\x08\x42\x82\x84webm\x42\x87\x81\x04\x42\x85\x81\x02")
	case ".ogg", ".oga", ".opus":
		return oggPage([]byte("OpusHead\x01\x01\x38\x01\x80\xbb\x00\x00\x00\x00\x00"))
	case ".ogv":
		return oggPage([]byte("\x80theora\x03\x02\x01\x00\x01\x00\x01"))
	case ".mp3":
		// An ID3v2.4 tag holding one empty padding run, then an MPEG frame header.
		return append([]byte("ID3\x04\x00\x00\x00\x00\x00\x0a"), append(make([]byte, 10), 0xff, 0xfb, 0x90, 0x64)...)
	case ".aac":
		// One ADTS frame header (AAC LC, 44.1 kHz, stereo).
		return []byte{0xff, 0xf1, 0x50, 0x80, 0x01, 0x1f, 0xfc}
	case ".wav":
		fmtChunk := []byte("fmt \x10\x00\x00\x00\x01\x00\x01\x00\x44\xac\x00\x00\x88\x58\x01\x00\x02\x00\x10\x00")
		return riff("WAVE", append(fmtChunk, []byte("data\x00\x00\x00\x00")...))
	case ".flac":
		return append([]byte("fLaC\x00\x00\x00\x22"), make([]byte, 34)...)
	case ".pdf":
		return []byte("%PDF-1.4\n%\xe2\xe3\xcf\xd3\n")
	}
	return nil
}

// Signature is the fewest first bytes that make a file of the kind ext names
// pass the server's upload content check: what a test whose file is only a
// few bytes long can carry. Nil for an extension that is never checked.
func Signature(ext string) []byte {
	switch strings.ToLower(ext) {
	case ".png":
		return []byte("\x89PNG\r\n\x1a\n")
	case ".jpg", ".jpeg":
		return []byte{0xff, 0xd8, 0xff}
	case ".gif":
		return []byte("GIF89a")
	case ".pdf":
		return []byte("%PDF-")
	case ".aac":
		return []byte{0xff, 0xf1}
	case ".flac":
		return []byte("fLaC\x00\x00\x00\x22")
	case ".ogg", ".oga", ".ogv", ".opus":
		return []byte("OggS\x00")
	}
	return Sample(ext)
}

// Genuine is n bytes that really are what a file named name says they are:
// its kind's Sample (or, when n is too small for that, its Signature), then
// filler. A name of a kind that is never checked gets filler alone. It
// panics when n cannot hold even the signature, since a test asking for that
// is asking for a file that cannot exist.
func Genuine(name string, n int) []byte {
	return MakeGenuine(name, bytes.Repeat([]byte("d"), n))
}

// MakeGenuine writes name's kind's Sample, or Signature when body is too
// short for the sample, over the start of body, in place, and answers body:
// its length, and the rest of what it holds, stay as they were, so a test
// comparing a download against body still can.
func MakeGenuine(name string, body []byte) []byte {
	ext := path.Ext(name)
	head := Sample(ext)
	if len(head) > len(body) {
		head = Signature(ext)
	}
	if len(head) > len(body) {
		panic(fmt.Sprintf("testsupport: %d bytes cannot hold a real %s; it needs at least %d", len(body), ext, len(head)))
	}
	copy(body, head)
	return body
}

func encoded(enc func(*bytes.Buffer, image.Image) error) []byte {
	img := image.NewPaletted(image.Rect(0, 0, 1, 1), color.Palette{color.White, color.Black})
	var b bytes.Buffer
	if err := enc(&b, img); err != nil {
		panic(err)
	}
	return b.Bytes()
}

func bmp1x1() []byte {
	b := make([]byte, 58)
	copy(b, "BM")
	binary.LittleEndian.PutUint32(b[2:], 58)  // file size
	binary.LittleEndian.PutUint32(b[10:], 54) // pixels start
	binary.LittleEndian.PutUint32(b[14:], 40) // BITMAPINFOHEADER
	binary.LittleEndian.PutUint32(b[18:], 1)  // width
	binary.LittleEndian.PutUint32(b[22:], 1)  // height
	binary.LittleEndian.PutUint16(b[26:], 1)  // planes
	binary.LittleEndian.PutUint16(b[28:], 24) // bits per pixel
	binary.LittleEndian.PutUint32(b[34:], 4)  // pixel bytes
	return b
}

func riff(form string, body []byte) []byte {
	out := make([]byte, 12, 12+len(body))
	copy(out, "RIFF")
	binary.LittleEndian.PutUint32(out[4:], uint32(4+len(body)))
	copy(out[8:], form)
	return append(out, body...)
}

func ftypBox(major string, compatible ...string) []byte {
	out := make([]byte, 16, 16+4*len(compatible))
	binary.BigEndian.PutUint32(out, uint32(16+4*len(compatible)))
	copy(out[4:], "ftyp")
	copy(out[8:], major)
	binary.BigEndian.PutUint32(out[12:], 0x200)
	for _, c := range compatible {
		out = append(out, c...)
	}
	return out
}

// oggPage is the first page of an Ogg stream carrying one packet.
func oggPage(packet []byte) []byte {
	out := []byte("OggS\x00\x02")
	out = append(out, make([]byte, 8)...)   // granule position
	out = append(out, 1, 0, 0, 0)           // stream serial
	out = append(out, 0, 0, 0, 0)           // page sequence
	out = append(out, 0, 0, 0, 0)           // checksum
	out = append(out, 1, byte(len(packet))) // one segment
	return append(out, packet...)
}
