package main

// Apple TV icons are layers that move as you look around. Apple also packs a flat copy of each icon into the app's
// Assets.car, which is what the TV shows before it's selected. This finds the best of those flat copies.

import (
	"archive/zip"
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"io"
	"regexp"
	"strings"
)

var assetFile = regexp.MustCompile(`^Payload/[^/]+\.app/Assets\.car$`)

const maxAssets = 300 << 20

func tvIcon(z *zip.ReadCloser) image.Image {
	for _, f := range z.File {
		if !assetFile.MatchString(f.Name) || f.UncompressedSize64 > maxAssets {
			continue
		}
		r, err := f.Open()
		if err != nil {
			return nil
		}
		b, err := io.ReadAll(io.LimitReader(r, maxAssets))
		r.Close()
		if err != nil {
			return nil
		}
		return flatIcon(b)
	}
	return nil
}

// flatIcon looks for the icon closest to 800 by 480. Wider pictures are for the shelf at the top of the TV.
func flatIcon(b []byte) (best image.Image) {
	type found struct{ at, w, h int }
	var all []found
	for at := 0; ; {
		i := bytes.Index(b[at:], []byte("ISTC"))
		if i < 0 {
			break
		}
		at += i + 4
		h := b[at-4:]
		if len(h) < 184 || string(h[24:28]) != "BGRA" || !strings.HasPrefix(string(h[40:168]), "ZZZZFlattenedImage") {
			continue
		}
		w, t := int(binary.LittleEndian.Uint32(h[12:])), int(binary.LittleEndian.Uint32(h[16:]))
		if w >= 200 && w <= 1280 && t >= 120 && t <= 768 && w*3 == t*5 {
			all = append(all, found{at - 4, w, t})
		}
	}
	for _, want := range []int{800, 400, 1280} {
		for _, f := range all {
			if f.w == want {
				if m := unpackPicture(b[f.at:], f.w, f.h); m != nil {
					return m
				}
			}
		}
	}
	return nil
}

func unpackPicture(b []byte, w, h int) (m image.Image) {
	defer func() {
		if recover() != nil { // a damaged file only means there's no icon
			m = nil
		}
	}()
	u32 := func(at int) int { return int(binary.LittleEndian.Uint32(b[at:])) }
	size := u32(180)
	b = b[184+u32(168):]
	b = b[:size]
	if string(b[:4]) != "MLEC" || u32(8) != 4 { // 4 is LZFSE
		return nil
	}
	var raw []byte
	limit := (w + 64) * h * 4
	if string(b[16:20]) == "KCBC" { // in strips, from the top down
		for b = b[16:]; len(b) >= 20 && string(b[:4]) == "KCBC"; {
			n := u32(16)
			part, err := unlzfse(b[20:20+n], limit-len(raw))
			if err != nil {
				return nil
			}
			raw, b = append(raw, part...), b[20+n:]
		}
	} else {
		var err error
		if raw, err = unlzfse(b[16:], limit); err != nil {
			return nil
		}
	}
	stride := len(raw) / h
	if stride < w*4 {
		return nil
	}
	p := image.NewRGBA(image.Rect(0, 0, w, h)) // blue, green, red, with the transparency already multiplied in
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			c := raw[y*stride+x*4:]
			p.SetRGBA(x, y, color.RGBA{c[2], c[1], c[0], c[3]})
		}
	}
	return p
}
