// Command capturecheck rejects blank and startup-only native smoke screenshots.
package main

import (
	"fmt"
	"image/png"
	"os"
)

func screenshotReady(path string) (bool, error) {
	file, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer file.Close()
	frame, err := png.Decode(file)
	if err != nil {
		return false, err
	}
	bounds := frame.Bounds()
	// Ignore the desktop surround and window decorations; a title bar alone is not readiness.
	left, right := bounds.Min.X+bounds.Dx()/10, bounds.Max.X-bounds.Dx()/10
	top, bottom := bounds.Min.Y+bounds.Dy()/5, bounds.Max.Y-bounds.Dy()/5
	r, g, b, a := frame.At(left, top).RGBA()
	for y := top; y < bottom; y++ {
		for x := left; x < right; x++ {
			// The startup page has only centered text; require content outside it.
			if x >= bounds.Min.X+bounds.Dx()/3 && x < bounds.Max.X-bounds.Dx()/3 &&
				y >= bounds.Min.Y+bounds.Dy()/3 && y < bounds.Max.Y-bounds.Dy()/3 {
				continue
			}
			pr, pg, pb, pa := frame.At(x, y).RGBA()
			if pr != r || pg != g || pb != b || pa != a {
				return true, nil
			}
		}
	}
	return false, nil
}

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: capturecheck screenshot.png")
		os.Exit(1)
	}
	ready, err := screenshotReady(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if !ready {
		os.Exit(2)
	}
}
