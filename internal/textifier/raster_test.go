package textifier

import "testing"

// A rasterised receipt is the one failure class no text parser can fix: the POS
// sent a bitmap, so the bytes must be recognised and kept for a vision/rendering
// path rather than fed to a text model.
func TestLooksRaster(t *testing.T) {
	textJob := []byte("\x1b@TABEZA CAFE\n1x Cappuccino 250.00\nTOTAL 250.00\n\x1dV\x00")
	if LooksRaster(textJob) {
		t.Error("plain ESC/POS text job must not be classified as raster")
	}

	rasterJob := []byte{
		0x1B, 0x40, // ESC @ reset
		0x1D, 0x76, 0x30, 0x00, // GS v 0 raster image
		0x40, 0x00, 0x40, 0x00, 0xFF, 0x00, 0xFF, 0x00,
	}
	if !LooksRaster(rasterJob) {
		t.Error("GS v 0 job must be classified as raster")
	}

	bitImage := []byte{0x1B, 0x2A, 0x00, 0x01, 0x00, 0xFF}
	if !LooksRaster(bitImage) {
		t.Error("ESC * bit-image job must be classified as raster")
	}

	// Mostly binary with no recognisable command still cannot be text.
	binary := make([]byte, 100)
	for i := range binary {
		binary[i] = 0x01
	}
	if !LooksRaster(binary) {
		t.Error("binary stream must be classified as raster")
	}

	if LooksRaster(nil) {
		t.Error("empty capture is not raster")
	}
}
