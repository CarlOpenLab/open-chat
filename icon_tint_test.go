package main

import (
	"bytes"
	"image/png"
	"testing"
)

func TestTintAppIconPNG(t *testing.T) {
	// Empty or default accent/white returns the original bytes unchanged.
	if got := tintAppIconPNG(trayIconPNG, ""); !bytes.Equal(got, trayIconPNG) {
		t.Fatal("expected empty color to return original icon bytes")
	}
	if got := tintAppIconPNG(trayIconPNG, "#4353FF"); !bytes.Equal(got, trayIconPNG) {
		t.Fatal("expected #4353FF to return original icon bytes")
	}
	if got := tintAppIconPNG(trayIconPNG, "#FFFFFF"); !bytes.Equal(got, trayIconPNG) {
		t.Fatal("expected #FFFFFF to return original icon bytes")
	}

	tinted := tintAppIconPNG(trayIconPNG, "#34d399")
	if bytes.Equal(tinted, trayIconPNG) {
		t.Fatal("expected #34d399 to produce tinted PNG bytes")
	}
	img, err := png.Decode(bytes.NewReader(tinted))
	if err != nil {
		t.Fatalf("failed to decode tinted PNG: %v", err)
	}
	if img.Bounds().Dx() != 1024 || img.Bounds().Dy() != 1024 {
		t.Fatalf("unexpected tinted icon size: %v", img.Bounds())
	}

	// Transparent corner stays transparent.
	_, _, _, a := img.At(10, 10).RGBA()
	if a != 0 {
		t.Fatalf("expected transparent corner, got alpha=%d", a)
	}

	// White squircle tile interior stays #ffffff.
	r, g, b, a := img.At(200, 200).RGBA()
	if r>>8 != 255 || g>>8 != 255 || b>>8 != 255 || a>>8 != 255 {
		t.Fatalf("expected white tile (255,255,255,255), got (%d,%d,%d,%d)", r>>8, g>>8, b>>8, a>>8)
	}

	// Dark pill stays untouched (26, 29, 37, 255).
	r, g, b, a = img.At(400, 400).RGBA()
	if r>>8 != 26 || g>>8 != 29 || b>>8 != 37 || a>>8 != 255 {
		t.Fatalf("expected dark pill (26,29,37,255), got (%d,%d,%d,%d)", r>>8, g>>8, b>>8, a>>8)
	}

	// Strong blue accent pixel (628, 379) is tinted to #34d399 (52, 211, 153).
	r, g, b, a = img.At(628, 379).RGBA()
	if r>>8 != 0x34 || g>>8 != 0xd3 || b>>8 != 0x99 || a>>8 != 255 {
		t.Fatalf("expected tinted accent (52,211,153,255), got (%d,%d,%d,%d)", r>>8, g>>8, b>>8, a>>8)
	}
}
