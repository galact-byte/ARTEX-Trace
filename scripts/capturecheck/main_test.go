package main

import (
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"os"
	"path/filepath"
	"testing"
)

func TestScreenshotContent(t *testing.T) {
	for _, test := range []struct {
		name     string
		base     color.Color
		content  bool
		centered bool
		want     bool
	}{
		{"white window with title bar", color.White, false, false, false},
		{"black window with title bar", color.Black, false, false, false},
		{"rendered light interface", color.White, true, false, true},
		{"rendered dark interface", color.Black, true, false, true},
		{"centered light startup page", color.White, true, true, false},
		{"centered dark startup page", color.Black, true, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			frame := image.NewRGBA(image.Rect(0, 0, 200, 160))
			draw.Draw(frame, frame.Bounds(), image.NewUniform(test.base), image.Point{}, draw.Src)
			draw.Draw(frame, image.Rect(0, 0, 200, 20), image.NewUniform(color.RGBA{30, 90, 180, 255}), image.Point{}, draw.Src)
			if test.content {
				content := image.Rect(40, 50, 70, 80)
				if test.centered {
					content = image.Rect(84, 72, 116, 88)
				}
				draw.Draw(frame, content, image.NewUniform(color.RGBA{80, 80, 80, 255}), image.Point{}, draw.Src)
			}
			path := filepath.Join(t.TempDir(), "capture.png")
			file, err := os.Create(path)
			if err != nil {
				t.Fatal(err)
			}
			if err := png.Encode(file, frame); err != nil {
				t.Fatal(err)
			}
			if err := file.Close(); err != nil {
				t.Fatal(err)
			}
			got, err := screenshotReady(path)
			if err != nil || got != test.want {
				t.Fatalf("screenshotReady = %v, %v; want %v", got, err, test.want)
			}
		})
	}
}

func TestUnreadableScreenshotIsAnError(t *testing.T) {
	if _, err := screenshotReady(filepath.Join(t.TempDir(), "missing.png")); err == nil {
		t.Fatal("missing screenshot accepted")
	}
	path := filepath.Join(t.TempDir(), "corrupt.png")
	if err := os.WriteFile(path, []byte("not a PNG"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := screenshotReady(path); err == nil {
		t.Fatal("corrupt screenshot accepted")
	}
}
