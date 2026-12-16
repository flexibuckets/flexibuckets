// Command icon regenerates the native tray and application icons.
package main

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
)

func main() {
	for _, dir := range []string{"assets", "packaging"} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			panic(err)
		}
	}
	makeIcon := func(template bool, size int) []byte {
		img := image.NewNRGBA(image.Rect(0, 0, size, size))
		for y := 0; y < size; y++ {
			for x := 0; x < size; x++ {
				px, py := (float64(x)+.5)*32/float64(size)-.5, (float64(y)+.5)*32/float64(size)-.5
				dx, dy := px-15.5, py-15.5
				tile := dx*dx+dy*dy < 230
				// An outlined bucket with an elliptical rim.
				rim := ((px-15.5)/9)*((px-15.5)/9) + ((py-10)/3)*((py-10)/3)
				body := py >= 10 && py <= 23 && px >= 7+(py-10)*.20 && px <= 24-(py-10)*.20
				edge := body && (px < 9+(py-10)*.20 || px > 22-(py-10)*.20 || py >= 22)
				mark := (rim >= .48 && rim <= 1.25) || edge
				if template {
					if mark {
						img.Set(x, y, color.Black)
					}
				} else if tile {
					c := color.NRGBA{R: 200, G: 85, B: 61, A: 255}
					if mark {
						c = color.NRGBA{R: 255, G: 255, B: 255, A: 255}
					}
					img.SetNRGBA(x, y, c)
				}
			}
		}
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			panic(err)
		}
		return b.Bytes()
	}
	for _, asset := range []struct {
		path     string
		template bool
		size     int
	}{
		{"assets/tray.png", true, 32}, {"assets/tray-color.png", false, 32}, {"packaging/icon.png", false, 1024},
	} {
		if err := os.WriteFile(asset.path, makeIcon(asset.template, asset.size), 0644); err != nil {
			panic(err)
		}
	}
}
