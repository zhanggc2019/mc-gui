package main

import (
	"bytes"
	"image"
	"image/png"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

// TestPreviewDecoders checks raster preview and multibyte text at the range cutoff.
func TestPreviewDecoders(t *testing.T) {
	var pngData bytes.Buffer
	if err := png.Encode(&pngData, image.NewNRGBA(image.Rect(0, 0, 32, 20))); err != nil {
		t.Fatal(err)
	}
	preview := decodePreviewImage(pngData.Bytes())
	if w, h := ui.ImageSize(preview.image); w != 32 || h != 20 {
		t.Fatalf("unexpected raster preview: %g×%g, %s", w, h, preview.note)
	}
	text := strings.Repeat("x", maxPreviewText-1) + "中"
	preview = decodePreviewText([]byte(text), true)
	if len(preview.text) != maxPreviewText-1 || preview.note == "" {
		t.Fatal("text preview must retain complete characters and label truncated content")
	}
	preview = decodePreviewText([]byte{0xff, 0xfe, 'A', 0, 0x00, 0xd8}, true)
	if preview.text != "A" {
		t.Fatalf("unexpected UTF-16 preview %q", preview.text)
	}
	if preview := decodePreviewText([]byte{0, 1, 2}, false); preview.text != "" || preview.note == "" {
		t.Fatal("binary contents must show a meaningful fallback")
	}
}

// TestObjectURL verifies nested keys, percent encoding and separation from credentials.
func TestObjectURL(t *testing.T) {
	endpoint, err := parseEndpoint("https://minio.example.test:9001")
	if err != nil {
		t.Fatal(err)
	}
	store := &Storage{session: &storageSession{endpoint: endpoint, access: "test-access", secret: "test-secret", bucket: "demo"}}
	got, err := store.ObjectURL("demo", "xhs//中文 #?.jpg")
	want := "https://minio.example.test:9001/demo/xhs//%E4%B8%AD%E6%96%87%20%23%3F.jpg"
	if err != nil || got != want {
		t.Fatalf("unexpected unsigned address %q, %v", got, err)
	}
	if _, err := store.ObjectURL("outside-scope", "example.txt"); err == nil {
		t.Fatal("should reject a URL outside the selected Bucket")
	}
}
